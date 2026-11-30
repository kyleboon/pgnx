package main

import (
	"errors"
	"iter"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/kyleboon/pgnx/pipeline"
	"github.com/spf13/cobra"
)

// windowPerJob is how many games per worker may be staged and not yet
// emitted under --jobs: enough slack that one long game at the head of
// the line does not idle the other workers, small enough that the games
// held stay a handful per worker (ADR 0003: memory is bounded by the
// game, never by the input).
const windowPerJob = 8

// addJobsFlag registers --jobs on the commands whose pipeline holds no
// cross-game state (convert and filter; dedupe --same-setup must
// Process in game order, pipeline.Config.Criteria).
func addJobsFlag(cmd *cobra.Command) {
	cmd.Flags().Int("jobs", 1, "replay and judge games on N goroutines, at most one per CPU; the output, the diagnostics and the exit code are those of --jobs 1")
}

// jobsOption reads --jobs; a command without the flag runs one job. A
// run never uses more jobs than the machine has CPUs: past that the
// workers only take turns, and each job costs a window of games.
func jobsOption(cmd *cobra.Command) (int, error) {
	if cmd.Flags().Lookup("jobs") == nil {
		return 1, nil
	}
	jobs, _ := cmd.Flags().GetInt("jobs")
	if jobs < 1 {
		return 0, errors.New("--jobs must be at least 1")
	}
	return min(jobs, runtime.NumCPU()), nil
}

// jobsGCPercent is the collector's target under --jobs unless GOGC says
// otherwise. A run's live heap is a few games, so at the default target
// the collector runs every 4 MB allocated, and several workers
// allocating at once spend their time starting and assisting
// collections: on the ADR 0003 slice --jobs 4 took 3.4 s at 100 and
// 2.2 s at 400, for a heap some 12 MB larger.
const jobsGCPercent = 400

// relaxGC applies jobsGCPercent, leaving an explicit GOGC alone, and
// returns the function that puts the previous target back.
func relaxGC() (restore func()) {
	if os.Getenv("GOGC") != "" {
		return func() {}
	}
	old := debug.SetGCPercent(jobsGCPercent)
	return func() { debug.SetGCPercent(old) }
}

// staged is one item of the games iterator with what the order-free
// half of the per-game sequence (run.stage) made of it; run.emit, the
// ordered half, consumes it.
type staged struct {
	it Item
	// names are the game's tag names as parsed, in order: what the tag
	// registry must observe, taken before the pipeline adds tags of its
	// own. The slice is reused from game to game.
	names []string
	o     pipeline.Outcome
	// ready receives once the item is staged (ahead only).
	ready chan struct{}
}

// ahead is the parallel form of the per-game sequence: it reads seq on a
// goroutine of its own, runs stage on jobs worker goroutines and calls
// emit on the caller's goroutine for every item in seq's order, until
// seq ends or emit returns false. Err items skip stage. An item rides
// in one of window slots from the moment it is read until it has been
// emitted, so at most window items are in flight: while emit blocks (a
// slow destination) the reader runs out of free slots, holds the one
// item it has read and reads no further. The queues between the three sides are buffered to the
// window, so no side parks on another while games flow. When emit stops
// the run the items in flight are dropped and nobody is waited for: the
// reader may be blocked on its input, and the workers end when it does.
func ahead(seq iter.Seq[Item], jobs, window int, stage func(*staged), emit func(*staged) bool) {
	// free holds the slots not in flight; inOrder the items read, in
	// input order; work those of them to stage.
	free := make(chan *staged, window)
	for range window {
		free <- &staged{ready: make(chan struct{}, 1)}
	}
	inOrder := make(chan *staged, window)
	work := make(chan *staged, window)
	quit := make(chan struct{})
	defer close(quit)

	go func() {
		defer close(inOrder)
		defer close(work)
		for it := range seq {
			var s *staged
			select {
			case <-quit:
				return
			default:
			}
			select {
			case s = <-free:
			case <-quit:
				return
			}
			s.it = it
			inOrder <- s
			if it.Err != nil {
				s.ready <- struct{}{}
			} else {
				work <- s
			}
		}
	}()
	for range jobs {
		go func() {
			for s := range work {
				stage(s)
				s.ready <- struct{}{}
			}
		}()
	}

	for s := range inOrder {
		<-s.ready
		if !emit(s) {
			return
		}
		// Let go of the game before the slot waits for its next one.
		s.it, s.o = Item{}, pipeline.Outcome{}
		free <- s
	}
}

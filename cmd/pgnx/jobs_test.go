package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyleboon/pgnx/output"
	"github.com/kyleboon/pgnx/pgn"
	"github.com/kyleboon/pgnx/pipeline"
	"github.com/spf13/cobra"
)

// TestJobsOutputIdenticalOverGoldenInputs pins --jobs as invisible in
// everything a run produces: for each file under testdata/golden/infiles
// (PGN or not), convert and filter with --jobs 4 must give the output,
// the diagnostics and the exit code of --jobs 1, byte for byte. The
// variants cover the Broken route, a replay-dependent format, a
// stop-after (games in flight when the run stops must leave no trace)
// and an unmatched side destination on the shared stdout.
func TestJobsOutputIdenticalOverGoldenInputs(t *testing.T) {
	dir := filepath.Join("testdata", "golden", "infiles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("no golden input files in %s", dir)
	}
	for _, variant := range []struct {
		name string
		args []string
	}{
		{"convert", []string{"convert"}},
		{"convert-keep-broken", []string{"convert", "--keep-broken"}},
		{"convert-uci", []string{"convert", "-f", "uci"}},
		{"filter", []string{"filter"}},
		{"filter-stop-after", []string{"filter", "--stop-after", "3"}},
		{"filter-unmatched", []string{"filter", "--result", "1-0", "--unmatched", "-"}},
		{"convert-split-variants", []string{"convert", "--split-variants", "--ply-count"}},
		{"convert-eco", []string{"convert", "--eco-file", goldenECO}},
	} {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			path := filepath.Join(dir, e.Name())
			t.Run(variant.name+"/"+e.Name(), func(t *testing.T) {
				run := func(jobs string) (string, string, int) {
					args := append(append([]string{}, variant.args...), "--jobs", jobs, path)
					return runCLI(t, "", args...)
				}
				out1, err1, code1 := run("1")
				if code1 == 1 {
					t.Fatalf("usage error at --jobs 1:\n%s", err1)
				}
				out4, err4, code4 := run("4")
				if code1 != code4 {
					t.Errorf("exit code: --jobs 1 %d, --jobs 4 %d\n--jobs 1 stderr:\n%s\n--jobs 4 stderr:\n%s", code1, code4, err1, err4)
				}
				if out1 != out4 {
					t.Errorf("output differs\n--- first divergence ---\n%s", firstDiff([]byte(out4), []byte(out1)))
				}
				if err1 != err4 {
					t.Errorf("diagnostics differ\n--jobs 1:\n%s\n--jobs 4:\n%s", indent(err1), indent(err4))
				}
			})
		}
	}
}

// gameReader hands out one game per Read and counts the games handed
// out, so the count is how far the run has read into its input.
type gameReader struct {
	left int
	read atomic.Int64
}

func (g *gameReader) Read(p []byte) (int, error) {
	if g.left == 0 {
		return 0, io.EOF
	}
	g.left--
	g.read.Add(1)
	return copy(p, "[Event \"e\"]\n\n1. e4 e5 1-0\n\n"), nil
}

// gatedDestination is a destination that cannot be written to until its
// gate is closed: a stalled disk or a full pipe.
type gatedDestination struct {
	destination
	gate chan struct{}
}

func (d gatedDestination) writerFor(g *pgn.Game) (*output.Writer, error) {
	<-d.gate
	return d.destination.writerFor(g)
}

// TestJobsReadAheadIsBoundedByABlockedDestination: under --jobs the
// games in flight are bounded (ADR 0003), so while the destination is blocked the
// run stops reading its input a window past the game being written,
// however much input is waiting; once the destination moves again every
// game is written, in order.
func TestJobsReadAheadIsBoundedByABlockedDestination(t *testing.T) {
	const total, jobs = 5000, 2
	in := &gameReader{left: total}
	cmd := &cobra.Command{}
	cmd.SetIn(in)
	var out, log bytes.Buffer
	gate := make(chan struct{})
	r := &run{
		cmd:    cmd,
		logW:   &log,
		tags:   output.NewTagRegistry(),
		pipe:   pipeline.New(pipeline.Config{}),
		route:  routeAll,
		output: gatedDestination{newBufferedDestination(&out, nil, output.Options{}), gate},
		jobs:   jobs,
	}
	r.closers = append(r.closers, r.output)
	done := make(chan error)
	go func() { done <- r.exec(nil) }()

	// The run settles once it has read all it will: the count stops
	// moving.
	read, still := int64(-1), 0
	for still < 20 {
		time.Sleep(5 * time.Millisecond)
		if now := in.read.Load(); now == read && now > 0 {
			still++
		} else {
			read, still = now, 0
		}
	}
	// The window of games in flight, the one the reader holds while it
	// waits for a free slot and the one its scanner may have begun.
	if limit := int64(windowPerJob*jobs + 2); read > limit {
		t.Errorf("read %d games ahead of a blocked writer, want at most %d", read, limit)
	}

	close(gate)
	if err := <-done; err != nil {
		t.Fatalf("exec = %v\n%s", err, log.String())
	}
	if want := fmt.Sprintf("%d games matched out of %d.\n", total, total); log.String() != want {
		t.Errorf("log = %q, want %q", log.String(), want)
	}
	if got := strings.Count(out.String(), "[Event \"e\"]"); got != total {
		t.Errorf("%d games written, want %d", got, total)
	}
	r.close()
}

// TestJobsMustBePositive: --jobs 0 is a usage error (exit 1), not a
// request for a default.
func TestJobsMustBePositive(t *testing.T) {
	_, stderr, code := runCLI(t, fools, "convert", "--jobs", "0")
	if code != 1 || !strings.Contains(stderr, "--jobs must be at least 1") {
		t.Errorf("exit %d, stderr %q; want exit 1 naming --jobs", code, stderr)
	}
}

// TestJobsAreCappedAtTheCPUs: a run never uses more jobs than the
// machine has CPUs, whatever --jobs asks for.
func TestJobsAreCappedAtTheCPUs(t *testing.T) {
	cmd := newConvertCmd()
	if err := cmd.Flags().Set("jobs", "1000000"); err != nil {
		t.Fatal(err)
	}
	jobs, err := jobsOption(cmd)
	if err != nil || jobs != runtime.NumCPU() {
		t.Errorf("jobsOption = %d, %v; want %d", jobs, err, runtime.NumCPU())
	}
	if out, _, code := runCLI(t, fools, "convert", "--quiet", "--jobs", "1000000"); code != 0 || !strings.Contains(out, "Qh4# 0-1") {
		t.Errorf("exit %d, output %q", code, out)
	}
}

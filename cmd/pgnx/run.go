package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/kyleboon/pgnx/filter"
	"github.com/kyleboon/pgnx/output"
	"github.com/kyleboon/pgnx/pipeline"
	"github.com/spf13/cobra"
)

// routeTarget names the destination a route sends a processed game to.
type routeTarget int

const (
	// nowhere: the game is not written (validate; a filter game the
	// Selector held back; a matched game under --suppress-matched).
	nowhere routeTarget = iota
	// toOutput: the run's main destination (--output, or the --eco-split
	// files).
	toOutput
	// toUnmatched: the run's unmatched destination (filter --unmatched);
	// nowhere when the run has none.
	toUnmatched
	// toDuplicates: the run's duplicates destination (dedupe
	// --duplicates); nowhere when the run has none.
	toDuplicates
)

// decision is a route's verdict on one game: where it is written, and
// whether the run stops after it. stop is the Selector's decision; it is
// returned alongside the pipeline's Outcome, never folded into it.
// comments are written before the game on the target's writer, one
// comment line each (dedupe's "From:" and "First found in:" lines,
// grammar.c deal_with_game); they are destination output, not part of
// the game.
type decision struct {
	target   routeTarget
	stop     bool
	comments []string
}

// route is a command's routing decision for one processed game that is
// not Rejected (a Rejected game goes nowhere, whatever the run was told,
// so routes never see one). it is the game's item from the games
// iterator: its 1-based number across all inputs and the source it came
// from.
type route func(it Item, o pipeline.Outcome) decision

// routeAll is convert's route: every game to the output, never stopping.
func routeAll(Item, pipeline.Outcome) decision { return decision{target: toOutput} }

// routeNowhere is validate's route: nothing is written; the game is only
// reported.
func routeNowhere(Item, pipeline.Outcome) decision { return decision{target: nowhere} }

// decideBySelector is the decision filter and dedupe share: the Selector
// records game n with its matched bit (grammar.c deal_with_game's
// first_game / select-only / skip-matching / stop-after bookkeeping);
// a game it emits goes to the output unless suppressMatched, the rest
// to --unmatched, and its stop-after decision ends the run. filter
// passes the outcome's Matched; dedupe folds the duplicate disposition
// in first.
func decideBySelector(sel *filter.Selector, suppressMatched bool, n int, matched bool) decision {
	d := sel.Decide(n, matched)
	switch {
	case d.Emit && !suppressMatched:
		return decision{target: toOutput, stop: d.Stop}
	case d.ToUnmatched:
		return decision{target: toUnmatched, stop: d.Stop}
	}
	return decision{target: nowhere, stop: d.Stop}
}

// run is one invocation of a command that sends games through the
// pipeline: the setup convert and filter share (newRun) and the per-game
// sequence Observe -> Process -> route -> write (game). The commands
// differ only in their route, their unmatched destination and how the
// summary line counts.
type run struct {
	cmd  *cobra.Command
	opts output.Options
	// tags orders unrecognised tags run-wide in first-seen order; every
	// parsed game is observed before anything is written.
	tags *output.TagRegistry
	pipe *pipeline.Pipeline
	// logW takes per-game diagnostics, I/O errors and the summary line.
	logW io.Writer
	// quiet suppresses the summary line.
	quiet bool
	// route decides where each processed game goes.
	route route
	// output is the main destination; unmatched is the --unmatched
	// destination and duplicates the --duplicates destination, each nil
	// when the command has none.
	output, unmatched, duplicates destination
	// stdout is the one destination every "-" flag resolves to, so that
	// games to --output and --unmatched, both "-", stay in input order
	// and, under --json, form one array; created on first use.
	stdout *bufferedDestination
	// matched counts the games the summary line reports as matched; nil
	// means the games that succeeded (convert). filter reports the
	// Selector's count instead.
	matched func() int
	// closers are the destinations, closed by closeDestinations last
	// opened first; logCloser is the --log file, closed after them by
	// close.
	closers   []io.Closer
	logCloser io.Closer
	// jobs is --jobs: above 1, exec stages games on that many goroutines
	// (ahead) and emits them in input order.
	jobs int
	// one is the staged game of the one-job sequence (game).
	one staged
}

// newRun does the setup shared by convert, filter and split from the
// flags addOutputFlags and addECOFlags register: output options,
// transform options, ECO options, --keep-broken, --quiet, the log writer,
// the tag registry (seeded with the tag names the criteria mention, as
// the C lexer registers them from -t files first), the main destination
// and the pipeline. criteria is nil for convert. Every error is a usage
// error (exit 1). The caller must close the run.
func newRun(cmd *cobra.Command, criteria *filter.Options) (*run, error) {
	return newRunTo(cmd, criteria, nil)
}

// newRunTo is newRun with the main destination opened by open, when not
// nil (split's numbered files), instead of by --output/--eco-split.
func newRunTo(cmd *cobra.Command, criteria *filter.Options, open func(*run) (destination, error)) (*run, error) {
	opts, err := outputOptions(cmd)
	if err != nil {
		return nil, err
	}
	transforms, err := transformOptions(cmd)
	if err != nil {
		return nil, err
	}
	ecoSet, err := ecoOptions(cmd)
	if err != nil {
		return nil, err
	}
	split, splitDepth, err := splitOptions(cmd)
	if err != nil {
		return nil, err
	}
	if opts.JSON && ecoSet.split > 0 {
		// main.c: the C tool warns and drops --json under -E.
		return nil, errors.New("--json cannot be combined with --eco-split")
	}
	flags := cmd.Flags()
	keepBroken, _ := flags.GetBool("keep-broken")
	allowNullMoves, _ := flags.GetBool("allow-null-moves")
	quiet, _ := flags.GetBool("quiet")
	jobs, err := jobsOption(cmd)
	if err != nil {
		return nil, err
	}

	if jobs > 1 && criteria != nil && criteria.SameSetup != nil {
		// pipeline.Config.Criteria: SameSetup remembers the games before
		// this one, so Process must then run in game order.
		return nil, errors.New("--jobs cannot be combined with --same-setup")
	}

	r := &run{cmd: cmd, quiet: quiet, route: routeAll, jobs: jobs}
	r.logW, r.logCloser, err = logWriter(cmd)
	if err != nil {
		return nil, err
	}
	if !quiet {
		ecoSet.logSkipped(r.logW)
	}

	// One registry shared by every writer, fed every parsed game (matched
	// or not) so that unrecognised tags are ordered as the C oracle
	// orders them: run-wide first-seen, criteria tag names first.
	opts.Tags = output.NewTagRegistry()
	for _, name := range criteria.TagNames() {
		opts.Tags.ObserveName(name)
	}
	if opts.SevenTagRoster && ecoSet.classifying() {
		opts.RosterExtras = ecoRosterExtras
	}
	r.opts, r.tags = opts, opts.Tags

	if open != nil {
		r.output, err = open(r)
	} else {
		r.output, err = r.openDestination("output", ecoSet.split)
	}
	if err != nil {
		r.close()
		return nil, err
	}
	r.closers = append(r.closers, r.output)

	r.pipe = pipeline.New(pipeline.Config{ECO: ecoSet.table, KeepBroken: keepBroken, AllowNullMoves: allowNullMoves, Criteria: criteria, Transform: transforms, SplitVariations: split, SplitDepth: splitDepth})
	return r, nil
}

// newReportOnlyRun is the run of a command that writes no games
// (validate): the pipeline has no ECO table, no criteria and does not
// keep broken games, so a game fails exactly where convert would fail
// on it (with the same null-move policy), and every game is routed
// nowhere. It has no destinations, no output options and no log of its
// own, so only game may be called on it (exec and close need the
// destinations and the log that newRun opens); the caller drives it
// through a runReport of its own. The tag registry is observed, as game
// requires, and never read.
func newReportOnlyRun(allowNullMoves bool) *run {
	return &run{
		tags:  output.NewTagRegistry(),
		pipe:  pipeline.New(pipeline.Config{AllowNullMoves: allowNullMoves}),
		route: routeNowhere,
	}
}

// openSide opens the file named by the string flag flagName as one of
// the run's side destinations, dst being &r.unmatched (filter
// --unmatched) or &r.duplicates (dedupe --duplicates). A side
// destination is one file, never divided by ECO: grammar.c
// select_output_file routes only matched games through -E, and
// deal_with_game replaces its choice with duplicate_file.
func (r *run) openSide(flagName string, dst *destination) error {
	w, err := r.openDestination(flagName, 0)
	if err != nil {
		return err
	}
	*dst = w
	r.closers = append(r.closers, w)
	return nil
}

// closeDestinations flushes and closes the destinations, last opened
// first, and returns their close errors joined. A destination that
// could not be written in full (a full disk shows up at the final
// flush) surfaces here even though every game was handed to its writer
// without error; exec reports it through the run report, so the run
// exits 2. A second call is a no-op.
func (r *run) closeDestinations() error {
	var errs []error
	for i := len(r.closers) - 1; i >= 0; i-- {
		if err := r.closers[i].Close(); err != nil {
			errs = append(errs, err)
		}
	}
	r.closers = nil
	return errors.Join(errs...)
}

// close closes the destinations (if exec has not already), then the
// log file. A destination close error is reported on the log writer
// and makes close return errProblems.
func (r *run) close() error {
	var err error
	if cerr := r.closeDestinations(); cerr != nil {
		fmt.Fprintf(r.logW, "%v\n", cerr)
		err = errProblems
	}
	if r.logCloser != nil {
		r.logCloser.Close()
		r.logCloser = nil
	}
	return err
}

// finish closes the run once exec has returned err, exec's verdict, and
// returns that verdict, or close's when exec had none.
func (r *run) finish(err error) error {
	if cerr := r.close(); err == nil {
		err = cerr
	}
	return err
}

// game is the per-game sequence: observe the game's tags (before anything
// is written, so unrecognised tags order as the oracle's do), run the
// pipeline, route the outcome, write. It is stage then emit, which a
// --jobs run calls apart (ahead).
func (r *run) game(it Item) gameVerdict {
	r.one.it = it
	r.stage(&r.one)
	return r.emit(&r.one)
}

// stage is the order-free half of the per-game sequence: it notes the
// tag names the registry is to observe, then runs the pipeline. It
// touches only s and read-only run state, so a --jobs run calls it on
// several goroutines at once.
func (r *run) stage(s *staged) {
	g := s.it.Game
	s.names = s.names[:0]
	for _, t := range g.Tags {
		s.names = append(s.names, t.Name)
	}
	s.o = r.pipe.Process(g)
}

// emit is the ordered half, called in game order from one goroutine:
// the registry observes the game's tags as parsed, at the point the
// one-job sequence observes them (after every earlier game was written,
// since writing a game registers the tags the pipeline gave it), then
// the outcome is routed and written. The verdict carries the outcome's
// faults (the reason a Rejected game is emitted nowhere; a Broken game's
// replay failure and any warnings of a game that was emitted) or the
// failure of writing it, and the route's stop.
func (r *run) emit(s *staged) gameVerdict {
	for _, name := range s.names {
		r.tags.ObserveName(name)
	}
	o := s.o
	if o.Status == pipeline.Rejected {
		return gameVerdict{Errors: o.Faults()}
	}
	d := r.route(s.it, o)
	if err := r.write(d, o); err != nil {
		return gameVerdict{Errors: []error{err}, Stop: d.stop}
	}
	return gameVerdict{Errors: o.Faults(), Stop: d.stop}
}

// write sends the games o is emitted as (one, or the main line and one
// game per variation under --split-variants) to the destination d
// names, after d's comment lines, each with the replay the outcome says
// to emit: none for a Broken game, which the writer then renders in
// Source format, the only format a broken game is emitted in
// (CONFORMANCE.md, --keep-broken).
func (r *run) write(d decision, o pipeline.Outcome) error {
	var dest destination
	switch d.target {
	case toOutput:
		dest = r.output
	case toUnmatched:
		dest = r.unmatched
	case toDuplicates:
		dest = r.duplicates
	}
	if dest == nil {
		return nil
	}
	// The destination's writer is chosen once per source game (grammar.c
	// select_output_file counts matched games, so a split game's parts
	// stay in one -# file; they share their ECO tag anyway).
	w, err := dest.writerFor(o.Game)
	if err != nil {
		return err
	}
	for _, c := range d.comments {
		if err := w.WriteComment(c); err != nil {
			return err
		}
	}
	for _, e := range o.Emissions() {
		if r.opts.Format == output.CM && !output.CMFromStart(e.Replay) {
			// output.c output_cm_game writes the game anyway; the message
			// is a log line, not a failure, there and here.
			fmt.Fprintln(r.logW, "Unable to output CM games other than from the starting position.")
		}
		if err := w.WriteGame(e.Game, e.Replay); err != nil {
			return err
		}
	}
	return nil
}

// exec reads every game from args (or stdin) through game (or, under
// --jobs, through stage on the workers and emit in input order), closes the
// destinations, prints the summary line and returns the report's exit
// decision: errProblems (exit 2) when any game failed, an input could
// not be read or a destination could not be closed (a buffered
// destination flushes at close, so a failed flush surfaces there).
func (r *run) exec(args []string) error {
	rep := newRunReport(r.logW, r.logW)
	rep.quiet = r.quiet
	seq := games(args, r.cmd.InOrStdin(), parserOptions(r.cmd))
	if r.jobs > 1 {
		defer relaxGC()()
		ahead(seq, r.jobs, windowPerJob*r.jobs, r.stage, func(s *staged) bool {
			return rep.step(s.it, func(Item) gameVerdict { return r.emit(s) })
		})
	} else {
		rep.each(seq, r.game)
	}
	if err := r.closeDestinations(); err != nil {
		rep.fail(err)
	}
	count := rep.succeeded()
	if r.matched != nil {
		count = r.matched()
	}
	rep.summary(r.logW, count)
	return rep.exit()
}

// openDestination opens the destination for games: with --eco-split a
// per-ECO-prefix set of files in the current directory, otherwise the
// file named by the string flag flagName, or stdout (through the run's
// shared stdout buffer). The returned Closer flushes and closes whatever
// was opened.
func (r *run) openDestination(flagName string, splitLevel int) (destination, error) {
	if splitLevel > 0 {
		return newECOSplitDestination(splitLevel, r.opts), nil
	}
	out, closer, err := openOutput(r.cmd, flagName)
	if err != nil {
		return nil, err
	}
	if closer == nil {
		// stdout: one destination, so one buffer and one writer, however
		// many flags name it. Closing it twice is harmless.
		if r.stdout == nil {
			r.stdout = newBufferedDestination(out, nil, r.opts)
		}
		return r.stdout, nil
	}
	return newBufferedDestination(out, closer, r.opts), nil
}

// plural returns "" when n == 1, else "s", matching the C oracle's
// "%lu game%s matched out of %lu.\n" wording (main.c).
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

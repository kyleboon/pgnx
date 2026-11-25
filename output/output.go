// Package output renders parsed PGN games (pgn.Game, optionally paired with
// replay.Result) back out in various textual formats.
package output

import (
	"fmt"
	"io"

	"github.com/kyleboon/pgnx/pgn"
	"github.com/kyleboon/pgnx/replay"
)

// Format selects the output representation for a game's movetext.
type Format int

const (
	SAN    Format = iota // standard algebraic notation, normalized
	Source               // SAN exactly as it appeared in the source
	LAlg                 // long algebraic, e.g. e2e4
	HAlg                 // hyphenated long algebraic, e.g. e2-e4
	ELAlg                // long algebraic with piece letter, e.g. Ng1f3
	XLAlg                // long algebraic with piece letter and capture marker, e.g. Ng1xf3
	UCI                  // UCI move format
	EPD                  // Extended Position Description
	FEN                  // Forsyth-Edwards Notation
	CM                   // ChessMaster: WHITE:/BLACK: header and fixed-width move columns
)

// String returns the canonical lowercase name for f, as accepted by
// ParseFormat.
func (f Format) String() string {
	switch f {
	case SAN:
		return "san"
	case Source:
		return "source"
	case LAlg:
		return "lalg"
	case HAlg:
		return "halg"
	case ELAlg:
		return "elalg"
	case XLAlg:
		return "xlalg"
	case UCI:
		return "uci"
	case EPD:
		return "epd"
	case FEN:
		return "fen"
	case CM:
		return "cm"
	default:
		return fmt.Sprintf("Format(%d)", int(f))
	}
}

// ParseFormat parses a format name ("san", "source", "lalg", "halg",
// "elalg", "xlalg", "uci", "epd", "fen", "cm") into a Format.
func ParseFormat(s string) (Format, error) {
	switch s {
	case "san":
		return SAN, nil
	case "source":
		return Source, nil
	case "lalg":
		return LAlg, nil
	case "halg":
		return HAlg, nil
	case "elalg":
		return ELAlg, nil
	case "xlalg":
		return XLAlg, nil
	case "uci":
		return UCI, nil
	case "epd":
		return EPD, nil
	case "fen":
		return FEN, nil
	case "cm":
		return CM, nil
	default:
		return 0, fmt.Errorf("output: unknown format %q", s)
	}
}

// sevenTagRoster is the fixed order and default value of the mandatory PGN
// header tags, per the STR (Seven Tag Roster).
var sevenTagRoster = [7]struct {
	name  string
	deflt string
}{
	{"Event", "?"},
	{"Site", "?"},
	{"Date", "????.??.??"},
	{"Round", "?"},
	{"White", "?"},
	{"Black", "?"},
	{"Result", "*"},
}

// wellKnownTagOrder is the fixed order (after the seven roster tags) in
// which the C oracle (pgn-extract's DefaultTagOrder, output.c) emits
// recognized non-roster tags when present, regardless of their appearance
// order in the source. Tags not in this list (truly unrecognized names)
// are emitted afterward in their original source appearance order.
var wellKnownTagOrder = []string{
	"WhiteTitle", "BlackTitle", "WhiteElo", "BlackElo",
	"WhiteUSCF", "BlackUSCF",
	"WhiteType", "BlackType",
	"WhiteNA", "BlackNA",
	"ECO", "NIC", "Opening", "Variation", "SubVariation",
	"LongECO",
	"TimeControl",
	"Annotator",
	"EventDate", "EventSponsor", "Section", "Stage", "Board",
	"Time", "UTCDate", "UTCTime",
	"Variant",
	"SetUp",
	"FEN",
	"Termination", "Mode", "PlyCount",
	"MaterialMatch",
}

// predefinedTrailingTags are the tag names pgn-extract knows (taglist.h)
// but leaves out of DefaultTagOrder. output.c emits leftover tags by tag
// index, so these fixed-index names come after the ordered list and
// before any tag first seen in the input, in this (enum) order.
var predefinedTrailingTags = []string{
	"BlackFideId", "HashCode", "MatchLabel", "TotalPlyCount", "WhiteFideId",
}

// TagRegistry records the order in which tag names not known to the C
// oracle were first seen during a run. pgn-extract assigns such a name a
// tag index the first time its lexer meets it — in any game, matched or
// not, or in a -t criteria file — and emits leftover tags by index, so
// their output order is run-wide first-seen order rather than each
// game's source order. A Writer orders unrecognised tags by the registry
// in its Options; callers that want exact parity Observe every parsed
// game (and criteria name) before writing, sharing one registry across
// all Writers of a run.
type TagRegistry struct {
	index map[string]int
}

// NewTagRegistry returns an empty registry.
func NewTagRegistry() *TagRegistry {
	return &TagRegistry{index: make(map[string]int)}
}

// ObserveName registers name if it has not been seen before.
func (r *TagRegistry) ObserveName(name string) {
	if r.index == nil {
		r.index = make(map[string]int)
	}
	if _, ok := r.index[name]; !ok {
		r.index[name] = len(r.index)
	}
}

// indexOf returns name's first-seen index, registering it first when it
// is new.
func (r *TagRegistry) indexOf(name string) int {
	r.ObserveName(name)
	return r.index[name]
}

// Observe registers every tag name of g, in order.
func (r *TagRegistry) Observe(g *pgn.Game) {
	for _, t := range g.Tags {
		r.ObserveName(t.Name)
	}
}

// Options controls how Writer renders games.
type Options struct {
	Format    Format
	LineWidth int // default 75 when 0

	// Tags orders tag names the C oracle does not know. When nil, the
	// Writer keeps a private registry that observes games as they are
	// written, which matches the oracle only when every game in the run
	// is written.
	Tags *TagRegistry

	SevenTagRoster bool     // emit only the seven roster tags
	Roster         []string // explicit tag list; overrides SevenTagRoster

	// RosterExtras names tags that are emitted after the seven roster
	// tags, in the listed order, when SevenTagRoster is set and the game
	// carries them. The CLI uses it for the ECO classification tags under
	// --seven-tag-roster (output.c:1531-1539). Ignored otherwise.
	RosterExtras []string

	NoComments    bool
	NoNAGs        bool
	NoVariations  bool
	NoMoveNumbers bool
	NoResults     bool

	// NoTags omits the tag section and the blank line after it
	// (--notags); EPD lines then carry no game comment.
	NoTags bool

	// NoChecks omits the + and # suffixes from emitted moves
	// (--nochecks).
	NoChecks bool

	// PieceLetters is the alphabet SAN, ELAlg and XLAlg spell pieces
	// with (-Wsan<letters>, --piece-letters); the zero value is the
	// English PNBRQK. The other formats ignore it, as the C tool does:
	// LAlg, HAlg and UCI promotions keep the English letter.
	PieceLetters PieceLetters

	// CommentLines puts every comment on a line of its own
	// (--commentlines).
	CommentLines bool

	// FENComments follows every move, in variations too, with a comment
	// holding the FEN of the position it reaches (--fencomments). It
	// implies FinalFEN off, as the C tool does.
	FENComments bool

	// HashComments follows every move with a comment holding the
	// Polyglot hash of the position it reaches, in hex (--hashcomments).
	HashComments bool

	// Evaluation follows every move with a comment holding a Shannon
	// evaluation of the position it reaches (--evaluation).
	Evaluation bool

	// FinalFEN follows the last main-line move with a comment holding
	// the quoted FEN of the final position (-F).
	FinalFEN bool

	// PlyLimit, when HasPlyLimit, is the highest ply number emitted
	// (--plylimit): moves past it are left out, in variations too, and a
	// cut main line ends with "*" rather than the game's result.
	PlyLimit    int
	HasPlyLimit bool

	// JSON renders each game as pgn-extract's --json object instead of
	// PGN: the tags as members, then a "Moves" array of one object per
	// main-line move holding the move as Format spells it and its NAGs
	// and generated fields (evaluation, FEN, HashCode). Comments,
	// variations, move numbers and the result token are never emitted,
	// as the C tool forces them off. The games a Writer writes form one
	// array: WriteGame opens it before the first game and separates the
	// games, and Close ends it. EPD and FEN output has no JSON form.
	JSON bool
}

// Writer renders games to an underlying io.Writer according to Options.
type Writer struct {
	w    io.Writer
	opts Options
	// games counts the games written to the open JSON array, so that
	// WriteGame knows whether to open it or separate the games and Close
	// whether to end it. Unused outside JSON output.
	games int
	// buf and rest are writeTags' scratch space, reused across games so
	// a game's tag section allocates nothing: buf holds the tag line
	// being built, rest the game's non-roster tags being ordered.
	buf  []byte
	rest []rankedTag
}

// NewWriter returns a Writer that writes rendered games to w according to
// opts. The Writer buffers nothing beyond one game: every tag line and
// every wrapped movetext line is one Write to w (a JSON game's "Moves"
// line is one Write too), so w should be buffered (a bufio.Writer the
// caller flushes when the run is done) when it is a file or a pipe.
func NewWriter(w io.Writer, opts Options) *Writer {
	if opts.Tags == nil {
		opts.Tags = NewTagRegistry()
	}
	return &Writer{w: w, opts: opts}
}

// WriteGame renders g to the Writer's underlying io.Writer, followed by
// a blank line. r is g's replay, the per-move detail every format but
// Source needs.
//
// When r is nil the game is rendered in Source format whatever
// opts.Format says, with the Writer's other options (line width, roster,
// stripping) unchanged. Source uses only the pgn.Game data (the SAN
// exactly as written) and never consults replay output, so it is the one
// format that can render a game without a replay; this is how a broken
// game, whose moves did not fully replay, is emitted.
func (w *Writer) WriteGame(g *pgn.Game, r *replay.Result) error {
	opts := w.opts
	if r == nil {
		opts.Format = Source
	}
	if opts.JSON {
		return w.writeJSONGame(g, r, opts)
	}
	switch opts.Format {
	case SAN, Source, LAlg, HAlg, ELAlg, XLAlg, UCI:
		return w.writeMovetextGame(g, r, opts)
	case EPD, FEN:
		return w.writePositionGame(g, r)
	case CM:
		return w.writeCMGame(g, r, opts)
	default:
		return fmt.Errorf("output: format %v not implemented", opts.Format)
	}
}

// WriteComment writes text as a comment on a line of its own, "{ text }"
// followed by a newline, the way grammar.c deal_with_game writes the
// "From:" and "First found in:" lines into the duplicates file through
// print_str and terminate_line. text is written verbatim. Under
// Options.JSON nothing is written: the C tool would write the comment
// raw into the array it is building and break it (CONFORMANCE.md).
// Whether comments are wanted at all (--no-comments) is the caller's
// decision.
func (w *Writer) WriteComment(text string) error {
	if w.opts.JSON {
		return nil
	}
	_, err := io.WriteString(w.w, "{ "+text+" }\n")
	return err
}

// writeMovetextGame renders the tag section, an optional prefix-comment
// block, and the movetext (via emitMovetext/renderMove) for every
// movetext-shaped format: SAN, Source, and the long-algebraic family
// (LAlg, HAlg, ELAlg, XLAlg, UCI). opts is w.opts with the format
// WriteGame settled on.
func (w *Writer) writeMovetextGame(g *pgn.Game, r *replay.Result, opts Options) error {
	if !opts.NoTags {
		if err := w.writeTags(g); err != nil {
			return err
		}
		if _, err := io.WriteString(w.w, "\n"); err != nil {
			return err
		}
	}
	if len(g.PrefixComments) > 0 && !opts.NoComments && !isUCI(opts.Format) {
		// Prefix comments go through the same word-splitting token
		// emission as move comments (emitComment), so their internal
		// whitespace is normalized to single spaces and they word-wrap at
		// the configured line width, matching the C oracle. Multiple
		// prefix comments share one token stream.
		pe := &emitter{lw: newLineWriter(w.w, opts.LineWidth), opts: opts}
		for _, c := range g.PrefixComments {
			pe.comment(c)
		}
		if err := pe.lw.Close(); err != nil {
			return err
		}
		if _, err := io.WriteString(w.w, "\n"); err != nil {
			return err
		}
	}

	lw := newLineWriter(w.w, opts.LineWidth)
	e := &emitter{lw: lw, opts: opts}
	e.movetext(g, r)
	if err := lw.Close(); err != nil {
		return err
	}
	_, err := io.WriteString(w.w, "\n")
	return err
}

// tagRank is the fixed emission rank of every tag name the C oracle
// knows: the seven roster tags first (in sevenTagRoster order), then
// wellKnownTagOrder, then predefinedTrailingTags. A name the oracle does
// not know ranks after all of them, by its TagRegistry index (see
// writeTags). Built once, so deciding a tag's place costs one lookup per
// tag per game and no per-game set.
var tagRank = func() map[string]int {
	m := make(map[string]int, len(sevenTagRoster)+len(wellKnownTagOrder)+len(predefinedTrailingTags))
	add := func(name string) {
		// writeTags relies on equal ranks meaning one name repeated, so
		// a name listed twice across the three tables is a bug here.
		if _, dup := m[name]; dup {
			panic("output: tag " + name + " ranked twice")
		}
		m[name] = len(m)
	}
	for _, rt := range sevenTagRoster {
		add(rt.name)
	}
	for _, name := range wellKnownTagOrder {
		add(name)
	}
	for _, name := range predefinedTrailingTags {
		add(name)
	}
	return m
}()

// unknownTagRank is the rank of the first tag name the oracle does not
// know; an unknown tag ranks unknownTagRank plus its registry index.
var unknownTagRank = len(tagRank)

// rosterFENTags are the tags a game with a FEN tag keeps under
// SevenTagRoster, in output.c print_algebraic_game's order.
var rosterFENTags = []string{"Variant", "SetUp", "FEN"}

// rankedTag is one non-roster tag of the game being written with its
// emission rank; writeTags sorts a game's rankedTags into output order.
type rankedTag struct {
	rank        int
	name, value string
}

// writeTag prints one tag line: a PGN tag pair, or under JSON output the
// tag as an object member, with the trailing comma the C tool writes
// after every one (output.c output_tag). It is the only place a tag
// reaches the output, so pgn-extract's quoting (see appendQuotedTagValue)
// applies everywhere. The line is built in the Writer's scratch buffer
// and reaches w in one Write.
func (w *Writer) writeTag(name, value string) error {
	b := w.buf[:0]
	if w.opts.JSON {
		b = append(b, '"')
		b = append(b, name...)
		b = append(b, `" : `...)
		b = appendQuotedTagValue(b, value)
		b = append(b, ",\n"...)
	} else {
		b = append(b, '[')
		b = append(b, name...)
		b = append(b, ' ')
		b = appendQuotedTagValue(b, value)
		b = append(b, "]\n"...)
	}
	w.buf = b
	_, err := w.w.Write(b)
	return err
}

// writeTags renders the tag section: the seven roster tags (using the
// game's value if present, else the standard default) in fixed order,
// then the oracle's well-known tags in its fixed order, then the oracle's
// remaining predefined tags, then any other tags in run-wide first-seen
// order (see TagRegistry). When
// opts.SevenTagRoster is set, only the seven roster tags are emitted,
// followed by any opts.RosterExtras tags the game carries, in listed order.
// When opts.Roster is set (and non-empty), it overrides SevenTagRoster and
// exactly that explicit tag list is emitted, in the order given, using the
// game's value when present (no default substitution for non-roster
// names).
//
// A tag name the game carries more than once is emitted once, with its
// last value, as pgn.Game.Tag reads it.
func (w *Writer) writeTags(g *pgn.Game) error {
	if len(w.opts.Roster) > 0 {
		for _, name := range w.opts.Roster {
			value, _ := g.Tag(name)
			if err := w.writeTag(name, value); err != nil {
				return err
			}
		}
		return nil
	}

	if w.opts.SevenTagRoster {
		for _, rt := range sevenTagRoster {
			value, ok := g.Tag(rt.name)
			if !ok {
				value = rt.deflt
			}
			if err := w.writeTag(rt.name, value); err != nil {
				return err
			}
		}
		// The C oracle appends the ECO tags after output_STR when
		// classification is on; a tag absent from the game is skipped.
		for _, name := range w.opts.RosterExtras {
			value, ok := g.Tag(name)
			if !ok {
				continue
			}
			if err := w.writeTag(name, value); err != nil {
				return err
			}
		}
		// output.c print_algebraic_game: a game with a FEN tag also gets
		// Variant, SetUp and FEN (in that order, each if present) so the
		// movetext stays replayable.
		if _, hasFEN := g.Tag("FEN"); hasFEN {
			for _, name := range rosterFENTags {
				value, ok := g.Tag(name)
				if !ok {
					continue
				}
				if err := w.writeTag(name, value); err != nil {
					return err
				}
			}
		}
		return nil
	}

	// One pass over the game's tags places each by rank: a roster tag
	// into its fixed slot, every other tag into rest, where unknown names
	// take their run-wide first-seen index (output.c emits leftovers by
	// tag index, assigned on first sight). A later occurrence of a roster
	// name overwrites the slot, so the last value wins as in pgn.Game.Tag.
	var roster [len(sevenTagRoster)]struct {
		value string
		ok    bool
	}
	rest := w.rest[:0]
	for _, t := range g.Tags {
		rank, known := tagRank[t.Name]
		if known && rank < len(roster) {
			roster[rank].value, roster[rank].ok = t.Value, true
			continue
		}
		if !known {
			rank = unknownTagRank + w.opts.Tags.indexOf(t.Name)
		}
		rest = append(rest, rankedTag{rank: rank, name: t.Name, value: t.Value})
	}

	for i, rt := range sevenTagRoster {
		// A present-but-empty roster tag is preserved as ""; only a
		// genuinely missing tag gets the standard default. The Result
		// value is written as given: its normalisation is the
		// pipeline's job, before the game reaches the writer.
		value := rt.deflt
		if roster[i].ok {
			value = roster[i].value
		}
		if err := w.writeTag(rt.name, value); err != nil {
			return err
		}
	}

	// Stable insertion sort by rank: a game carries a handful of
	// non-roster tags, so a few swaps beat a library sort's setup and
	// allocate nothing. Equal ranks are one name repeated (tagRank's
	// builder guarantees it); the emission loop keeps the last of such a
	// run.
	for i := 1; i < len(rest); i++ {
		for j := i; j > 0 && rest[j-1].rank > rest[j].rank; j-- {
			rest[j-1], rest[j] = rest[j], rest[j-1]
		}
	}
	var err error
	for i, t := range rest {
		if i+1 < len(rest) && rest[i+1].rank == t.rank {
			continue
		}
		if err = w.writeTag(t.name, t.value); err != nil {
			break
		}
	}
	clear(rest)
	w.rest = rest[:0]
	return err
}

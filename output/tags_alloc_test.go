package output

import (
	"io"
	"os"
	"testing"

	"github.com/kyleboon/pgnx/pgn"
	"github.com/kyleboon/pgnx/replay"
)

// The tag section of a game costs no allocations once the Writer is warm
// (pgnx-perf.7): the tag lines are appended to a buffer the Writer keeps,
// roster membership is a fixed table, and a game is sorted only for the
// unknown tags it carries. Measured as the difference between writing the
// game with and without its tag section, so the movetext's own cost
// cancels out.
func TestTagSectionAllocatesNothing(t *testing.T) {
	src := "[Event \"Casual\"]\n[Site \"Some \\\"quoted\\\" place\"]\n[Date \"2020.01.01\"]\n" +
		"[Round \"1\"]\n[White \"A\"]\n[Black \"B\"]\n[Result \"0-1\"]\n" +
		"[WhiteElo \"2500\"]\n[ECO \"A00\"]\n[HashCode \"abc\"]\n" +
		"[Zeta \"z\"]\n[Alpha \"a\\\\b\"]\n\n1. f3 e5 2. g4 Qh4# 0-1\n"
	g := parseGame(t, src)

	allocs := func(opts Options) float64 {
		w := NewWriter(io.Discard, opts)
		return testing.AllocsPerRun(200, func() {
			if err := w.WriteGame(g, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, c := range []struct {
		name string
		opts Options
	}{
		{"source", Options{Format: Source}},
		{"json", Options{Format: Source, JSON: true}},
		{"seven-tag-roster", Options{Format: Source, SevenTagRoster: true, RosterExtras: []string{"ECO"}}},
		{"roster", Options{Format: Source, Roster: []string{"White", "Black", "Zeta"}}},
	} {
		withTags := allocs(c.opts)
		c.opts.NoTags = true
		without := allocs(c.opts)
		if d := withTags - without; d != 0 {
			t.Errorf("%s: tag section allocates %.1f/game (with tags %.1f, without %.1f)", c.name, d, withTags, without)
		}
	}
}

// BenchmarkWriteGame renders the replay bench corpus in SAN and reports
// allocs/game: the output stage's share of the per-game allocation budget
// (pgnx-perf.7).
func BenchmarkWriteGame(b *testing.B) {
	f, err := os.Open("../replay/testdata/bench.pgn")
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	var games []*pgn.Game
	var replays []*replay.Result
	s := pgn.NewScanner(f, pgn.ParserOptions{})
	for s.Next() {
		g := s.Game()
		r, err := replay.Game(g, replay.Options{})
		if err != nil {
			b.Fatal(err)
		}
		games = append(games, g)
		replays = append(replays, r)
	}
	if err := s.Err(); err != nil {
		b.Fatal(err)
	}
	if len(games) == 0 {
		b.Fatal("no games in bench corpus")
	}
	w := NewWriter(io.Discard, Options{Format: SAN})
	writeAll := func() {
		for j, g := range games {
			if err := w.WriteGame(g, replays[j]); err != nil {
				b.Fatal(err)
			}
		}
	}

	// Allocations per corpus pass, measured the way -benchmem measures
	// allocs/op (a runtime.MemStats delta), so allocs/game agrees with it.
	allocs := testing.AllocsPerRun(1, writeAll)

	b.ReportAllocs()
	for b.Loop() {
		writeAll()
	}
	nsPerPass := float64(b.Elapsed().Nanoseconds()) / float64(b.N)
	b.ReportMetric(float64(len(games)), "games/op")
	b.ReportMetric(nsPerPass/float64(len(games)), "ns/game")
	b.ReportMetric(allocs/float64(len(games)), "allocs/game")
}

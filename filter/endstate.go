package filter

import (
	"github.com/kyleboon/pgnx/chess"
	"github.com/kyleboon/pgnx/pgn"
	"github.com/kyleboon/pgnx/replay"
)

// markComment returns the text of a --markmatches comment for the
// position whose board is b: the literal mark, or b's FEN when the mark
// is "FEN" (apply.c create_match_comment). b is read only for a FEN
// mark, so a loop that may mark every ply passes the board of its
// markWalk, which is nil under any other mark.
func markComment(mark string, b *chess.Board) string {
	if mark == "FEN" {
		return b.FEN()
	}
	return mark
}

// markCommentAt is markComment for Positions[i] of r, for a caller that
// marks at most one position of a line and so walks no board. It is
// not markComment(mark, r.BoardAt(i)): BoardAt replays the line to i,
// a cost only a FEN mark should pay.
func markCommentAt(mark string, r *replay.Result, i int) string {
	if mark == "FEN" {
		return r.BoardAt(i).FEN()
	}
	return mark
}

// markWalk returns the board walk a loop over a line's positions
// advances, once per ply, for its FEN mark comments: a walk of r when
// mark is "FEN", else a walk with no boards, whose Next is nil.
func markWalk(mark string, r *replay.Result) replay.BoardWalk {
	if mark != "FEN" {
		return replay.BoardWalk{}
	}
	return r.WalkBoards()
}

// matchCheckmate reports whether any main-line move delivered mate
// (moves.c check_for_only_checkmate; in a legal game only the last move
// can).
func matchCheckmate(r *replay.Result) bool {
	for i := range r.Moves {
		if r.Moves[i].IsMate {
			return true
		}
	}
	return false
}

// matchStalemate reports whether the final position is stalemate
// (moves.c is_stalemate): the last move must not have given check and
// the side to move must have no legal move.
func matchStalemate(r *replay.Result) bool {
	if n := len(r.Moves); n > 0 && r.Moves[n-1].IsCheck {
		return false
	}
	b := r.FinalBoard()
	return b != nil && b.IsStalemate()
}

// matchInsufficient reports whether the final position has insufficient
// mating material by pgn-extract's definition.
func matchInsufficient(r *replay.Result) bool {
	b := r.FinalBoard()
	return b != nil && b.InsufficientMaterial()
}

// matchNMoveRule reports whether the N-move rule (N = 50 or 75) was
// available at any point in the main line: after some ply the halfmove
// clock reached 2N (apply.c play_moves). Only moves before index stop
// whose ply number is at least startPly are examined, as in the C walk.
// With a non-empty mark, a comment is appended to every qualifying ply's
// move, not just the first.
func matchNMoveRule(g *pgn.Game, r *replay.Result, n int, mark string, startPly, stop int) bool {
	matched := false
	p0 := firstPly(r)
	walk := markWalk(mark, r)
	for i := 0; i < stop && i < len(r.Moves); i++ {
		if i+1 >= len(r.Positions) || i >= len(g.Moves) {
			break
		}
		b := walk.Next()
		if p0+i < startPly {
			continue
		}
		pos := r.Positions[i+1]
		if int(pos.HalfmoveClock) >= 2*n {
			matched = true
			if mark != "" {
				g.Moves[i].AddComment(markComment(mark, b))
			}
		}
	}
	return matched
}

// firstPly is the ply number of the first move of r (1 for a game from
// the standard start), or 1 for an empty result.
func firstPly(r *replay.Result) int {
	if len(r.Positions) == 0 {
		return 1
	}
	return r.Positions[0].PlyNumber()
}

// matchRepetition reports whether some position occurs at least n times
// in the main line, counting the starting position (apply.c
// apply_move_list seeds the count list with the initial board). Only
// positions after moves before index stop whose ply number is at least
// startPly are counted (play_moves' check_for_match). Every ply at which
// a position's count reaches or exceeds n is marked.
//
// Position identity is the Polyglot Zobrist hash, which already folds
// in the side to move, castling rights, and the en passant file only
// when a capture is actually possible — exactly hashing.c's
// repetition_position_matches (board hash + to_move + castling rights +
// non-redundant ep square).
func matchRepetition(g *pgn.Game, r *replay.Result, n int, mark string, startPly, stop int) bool {
	if len(r.Positions) == 0 {
		return false
	}
	counts := make(map[uint64]int, len(r.Positions))
	counts[r.Positions[0].Zobrist]++
	matched := false
	p0 := firstPly(r)
	walk := markWalk(mark, r)
	for i := 0; i < stop && i < len(r.Moves); i++ {
		if i+1 >= len(r.Positions) || i >= len(g.Moves) {
			break
		}
		b := walk.Next()
		if p0+i < startPly {
			continue
		}
		pos := r.Positions[i+1]
		counts[pos.Zobrist]++
		if counts[pos.Zobrist] >= n {
			matched = true
			if mark != "" {
				g.Moves[i].AddComment(markComment(mark, b))
			}
		}
	}
	return matched
}

// matchUnderpromotion reports whether any main-line move before index
// stop, at a ply number of at least startPly, promoted to a piece other
// than a queen (apply.c play_moves).
func matchUnderpromotion(r *replay.Result, startPly, stop int) bool {
	p0 := firstPly(r)
	for i := 0; i < stop && i < len(r.Moves); i++ {
		if p0+i < startPly {
			continue
		}
		p := r.Moves[i].Move.Promotion
		if p != chess.NoPiece && p != chess.Queen {
			return true
		}
	}
	return false
}

// matchCommented reports whether the game has a prefix comment or, at any
// variation depth, a move with a leading comment (grammar.c
// check_for_comments, whose comments_in_move_list tests only each move's
// comment_list: a comment that follows a NAG or a variation does not
// count, and neither does a variation's prefix comment).
func matchCommented(g *pgn.Game) bool {
	if len(g.PrefixComments) > 0 {
		return true
	}
	return movesCommented(g.Moves)
}

func movesCommented(moves []*pgn.Move) bool {
	for _, m := range moves {
		if len(m.LeadingComments()) > 0 {
			return true
		}
		for _, v := range m.Variations() {
			if movesCommented(v.Moves) {
				return true
			}
		}
	}
	return false
}

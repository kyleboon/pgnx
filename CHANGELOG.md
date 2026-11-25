# Changelog

Release notes for pgnx. Each GitHub Release lists its commits (GoReleaser
builds that list from the commit titles); this file records what a commit
list does not show: changes to the Go library API that a consumer must act
on. Entries move from Unreleased into a version section when a maintainer
tags a release.

## Unreleased

### Breaking changes (library)

- `chess.Square` is `struct{ File, Rank int8 }` (was `int`), so a
  `chess.Move` is 7 bytes instead of 40 and a `replay.MoveInfo` 32 instead
  of 64. Code that mixes a square's `File` or `Rank` with an `int` (a loop
  index, a file from `chess.CastlingRights`, a delta table) now needs a
  conversion at that point; composite literals from `int` variables need
  an `int8(...)`. `replay.Position.HalfmoveClock` and `FullmoveNumber` are
  `int32` (were `int`), making a `Position` 32 bytes instead of 40;
  `chess.Board`'s clocks stay `int`. A replay allocates 35% fewer bytes
  per game, and a convert of ADR 0003's 232 MB slice 3.78 GB from 4.75 GB
  (pgnx-perf.10).

- `replay.Position` no longer has a `FEN` field. A position's FEN is built
  on demand: `Result.BoardAt(i).FEN()` for one position, or a
  `Result.WalkBoards()` cursor, one `Apply` per ply, when every ply's board
  is needed. The per-ply FEN text was the largest allocation of a replay
  and most consumers never read it (`d047c89`, pgnx-perf.1.5).

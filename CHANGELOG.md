# Changelog

Release notes for pgnx. Each GitHub Release lists its commits (GoReleaser
builds that list from the commit titles); this file records what a commit
list does not show: changes to the Go library API that a consumer must act
on. Entries move from Unreleased into a version section when a maintainer
tags a release.

## Unreleased

### Breaking changes (library)

- `replay.Position` no longer has a `FEN` field. A position's FEN is built
  on demand: `Result.BoardAt(i).FEN()` for one position, or a
  `Result.WalkBoards()` cursor, one `Apply` per ply, when every ply's board
  is needed. The per-ply FEN text was the largest allocation of a replay
  and most consumers never read it (`d047c89`, pgnx-perf.1.5).

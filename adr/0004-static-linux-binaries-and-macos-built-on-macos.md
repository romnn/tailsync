# 4. Static Linux binaries, and macOS binaries built on macOS

**Status:** accepted · **Date:** 2026-12-24

## Context

tailsync runs under launchd or systemd, on macOS and Linux.

Without cgo, Go builds static binaries for any platform from anywhere, and Syncthing uses a SQLite written in Go.
On macOS that build watches files with kqueue, which needs one open file per watched file.
FSEvents watches a whole directory tree, but Go reaches it only through cgo, and cgo needs Apple's SDK.

## Decision

- Supported platforms are Linux and macOS, each on x86-64 and arm64.
  Windows is not supported.
- Linux binaries are built without cgo.
- macOS binaries are built with cgo.
- goreleaser runs once, on a macOS runner, because that is the only place that can build all four.
- Tests run on Linux and macOS, each built the way it ships.

## Consequences

- `task build:goreleaser` and `task release` work only on macOS.
- The two platforms use different SQLite builds.
  A database never moves between devices, so they need not agree.
- Linting for macOS on Linux skips the code behind cgo, which only the macOS test job compiles.

## References

- `.goreleaser.yaml`, `taskfile.yaml`, `.github/workflows/test.yaml`, `.github/workflows/build.yaml`

# 1. One Go program with Syncthing as a library

**Status:** accepted · **Date:** 2026-12-24

## Context

tailsync needs a two-way sync engine that catches up after any outage.
Syncthing is one: on every connection, two devices exchange what changed since the last one, and it keeps conflict copies.
What it lacks is pairing without a manual exchange of device IDs.

tailsync must be one binary and one service, without child processes to supervise.
The first plan was a Rust program with Syncthing linked in as a Go c-archive.
A spike built it and found these problems:

- A static musl binary crashes before `main`.
  Go's runtime reads `argc` and `argv` in a library initializer, and musl does not pass them there ([golang/go#13492](https://github.com/golang/go/issues/13492), no fix planned).
- Linking for macOS from Linux fails, because Go needs a symbol from the macOS 12 SDK and the usual cross-build image has the 11.3 SDK.
- Every call crosses a C boundary between two runtimes, so configuration had to go through Syncthing's REST API, with a port and a key.

Syncthing and Tailscale's local client are both Go packages that other programs import.

## Decision

- tailsync is one Go program.
  It imports `lib/syncthing` from Syncthing and `client/local` from Tailscale.
- It supervises no child process.
  When the engine stops by itself, the process exits, and launchd or systemd restarts it.
- Syncthing's web interface and REST API are off.
  tailsync calls the engine directly.
- Syncthing is pinned to the commit of a release and never patched.
  The commit is needed because its module path lacks the `/v2` that Go requires for a `v2` version.
- `go.mod` repeats the `replace` line of Syncthing's that applies, because Go ignores those of a dependency.

## Consequences

- Neither library promises a stable API, so an upgrade can need code changes.
  Only `internal/engine` imports Syncthing outside of tests, and only `internal/tailnet` imports Tailscale.
- `go install` refuses a module with a `replace` line, so installing from source needs a checkout.
- Every build needs the tag `noassets`, because a published Syncthing module lacks its generated web files.
- Syncthing keeps its paths in global variables, so a process runs one engine, and tests with two devices start two processes.
- An upgrade changes the commit in `go.mod` and `syncthingVersion` in `internal/engine/engine.go` together.

## References

- `internal/engine/engine.go`, `go.mod`, `taskfile.yaml`
- `NOTICE.md` for Syncthing's license, MPL-2.0

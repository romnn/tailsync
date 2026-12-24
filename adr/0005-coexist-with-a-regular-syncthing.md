# 5. Coexist with a regular Syncthing

**Status:** accepted · **Date:** 2026-12-24

## Context

A user may run a regular Syncthing on the same device.
Two instances must not share a port, a state directory or a folder.

## Decision

- tailsync keeps its state in its own directory: `~/Library/Application Support/tailsync` on macOS and `~/.local/state/tailsync` on Linux.
  It locks that directory under the name that Syncthing uses, and refuses a state directory that a regular Syncthing made.
- It accepts sync connections on port 22100 of the tailnet address only.
  Syncthing's port 22000 stays free.
- Local discovery is off, which leaves UDP port 21027 free.
- tailsync does not look at the folders of a regular Syncthing.
  Such a check would miss an instance with another state directory, and a folder that is added later.

## Consequences

- Nothing stops a user from giving both programs the same folder.
  The README says not to.

## References

- `Port` and `Policy.config` in `internal/engine/policy.go`, `defaultStateDir` in `cmd/tailsync/main.go`

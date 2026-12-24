# 3. The engine package is the seam, and tailsync alone configures it

**Status:** accepted, the single folder superseded by [ADR 7](0007-folders-are-known-by-name.md) · **Date:** 2026-12-24

## Context

Three things can change independently: who the peers are, how files are synced, and what connects the two.
A native sync engine may replace Syncthing one day.

Syncthing has a configuration file of its own, so its state could have two owners.

## Decision

- `internal/tailnet` answers who the user's devices are and knows nothing about syncing.
- `internal/engine` keeps one folder in sync with given peers and knows nothing about Tailscale.
  No Syncthing type leaves it except the device ID.
- `internal/daemon` connects them: it looks at the tailnet, works out a policy and applies it.
- There is no engine interface, since one implementation needs none.
- tailsync is the only owner of Syncthing's configuration.
  Every round, `Policy.config` builds the whole configuration from Syncthing's defaults and applies it in one change.
  Nothing that is stored can widen it, which `TestStoredSettingsCannotWidenThePolicy` enforces.
- Applying the same policy twice changes nothing, because Syncthing restarts the folder on every difference.
  `TestPolicyIsStableAndReplacesPeers` enforces this.

## Consequences

- Edits to the `config.xml` in the state directory are overwritten.
- The devices in that file are the only memory of past pairings, each with the name its certificate carries, so there is no second state file.

## References

- `internal/engine/policy.go`, `internal/daemon/daemon.go`

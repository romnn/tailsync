# tailsync: build "option A" (Syncthing embedded, Tailscale as identity)

You are starting a new Rust project, **tailsync**, from an empty directory. This prompt holds every
decision made so far and why. Read it fully before planning. Then challenge the plan through the
adversarial-review skill before writing code, as the user's CLAUDE.md requires for non-trivial work.

## 1. The problem

The user works from a Mac over ssh (tmux on both ends, Alacritty locally, a phone hotspot on trains)
into Linux desktops on their tailnet, where Claude Code runs. They want a folder that is the same on
every one of their devices in the tailnet. The first use is screenshots: take one on the Mac and
paste its path into Claude Code on the Linux box. Claude Code reads image paths, and OSC 52 cannot
carry images.

Requirements, in the user's words and from the discussion:

- **Full two-way sync** between all of the user's tailnet devices, not one-way sending (Taildrop was
  considered and rejected because it only sends).
- **No pairing.** Being logged in to the same tailnet as the same user is the trust. Syncthing's
  manual device-ID exchange is exactly what tailsync removes.
- **Always catches up.** If a watcher misses an event, the daemon crashes, or a device is offline
  for a month, the next exchange fixes it. Correctness never depends on events being delivered.
- **Robust on bad networks.** Minutes-long dropouts are normal. No network mount (SMB, NFS, sshfs),
  because those hang their users when the link drops.
- **One binary, one service.** No supervisor of child processes. launchd (macOS) and systemd
  (Linux user service) are the only supervisors; a crash restarts the whole process.
- **Coexists with a regular Syncthing** the user may run later on the same machine.

## 2. The decision: option A with embedding

Two options were weighed:

- **Option A (chosen):** tailsync embeds Syncthing as its sync engine and adds what Syncthing lacks:
  discovery of peers through Tailscale and automatic pairing, authorized by Tailscale's identity.
- **Option B (later, maybe):** a native Rust sync engine that replaces Syncthing. The layout must
  make this swap possible, but nothing of option B is built now.

Option A embeds Syncthing **in process**: a small Go wrapper is compiled with
`go build -buildmode=c-archive` and statically linked into the Rust binary. It is not run as a child
process, because the user wants no process management. Not FFI to C++: there is no cxx; the
boundary is cgo's `//export` with a C ABI.

For context on option B, Syncthing's source was measured (Go code lines, tests and generated files
excluded, at the commit of 2026-12-21): about 58k lines outside the GUI. The sync core is about 20k:
`lib/model` 8.3k, `lib/fs` 4.2k, `internal/db` 4.0k, `lib/protocol` 3.4k, scanner, ignore and the
watch aggregator 1.7k. Its networking stack (connections, dialer, discovery, relays, UPnP, NAT, STUN,
PMP, beacon: 6.8k) is what Tailscale replaces. A scoped native engine was estimated at 7–9k lines of
Rust plus a test suite of at least that size. That is not this task.

## 3. Facts already verified (re-check the moving ones)

| Fact | How it was checked | Re-check |
|---|---|---|
| Latest Syncthing release is **v2.2.0** (2026-12-08). Pin it. | GitHub releases API | yes, and apply the cooldown policy |
| Syncthing's module path is `github.com/syncthing/syncthing` (no `/v2`), Go **1.26.2**. | `go.mod` on main | at the pinned tag |
| Syncthing is **MPL-2.0** (file-level copyleft). Static linking is fine; our code can be MIT. Unmodified upstream files need no changes; ship a license notice and point to the pinned upstream source. | `LICENSE` | — |
| The app entry points are in `lib/syncthing`: `syncthing.New(cfg config.Wrapper, sdb db.DB, evLogger events.Logger, cert tls.Certificate, opts Options) (*App, error)`, `(*App).Start`, `Stop(svcutil.ExitStatus)`, `Wait`, `Error`. `syncthing.LoadOrGenerateCertificate` creates the identity. | source on main | at the pinned tag |
| `cmd/syncthing/main.go`, `serveCmd.syncthingMain`, is the startup sequence to mirror: certificate, config load or generate, `sqlite.Open(locations.Get(locations.Database))`, `syncthing.New`, `Start`. | source on main | read it at the pinned tag |
| The database is `github.com/syncthing/syncthing/internal/db/sqlite`, an **`internal/` package**. Go only allows importing it from import paths under `github.com/syncthing/syncthing/`. | source | **spike** (§6, M0) |
| SQLite driver: with cgo (`//go:build cgo`) Syncthing uses `github.com/mattn/go-sqlite3`, which compiles SQLite's C code. Without cgo it uses `modernc.org/sqlite`. A c-archive always uses cgo, so **zig compiles SQLite's C amalgamation**. | `db_open_cgo.go`, `db_open_nocgo.go` | — |
| The Tailscale CLI is `/usr/local/bin/tailscale` on the Mac (the Tailscale app) and the Homebrew formula on Linux. `tailscale status --json` and `tailscale whois --json <addr>` work without root on both. The user is Tailscale's operator on Linux. | ran on the Mac | on Linux |

### The `internal/` import

The wrapper must import `internal/db/sqlite`. Go's internal rule is checked on import paths, and
gopls relies on that: it is a separate module, `golang.org/x/tools/gopls`, that imports
`golang.org/x/tools/internal/...`. So give the wrapper its own Go module whose path is under
Syncthing's, such as `github.com/syncthing/syncthing/tailsyncembed`, and have it `require`
`github.com/syncthing/syncthing v2.2.0`. Verify this first. If it does not build, the fallback is a
build step that copies the wrapper into a pristine copy of the pinned Syncthing source. Never patch
Syncthing's own files: that keeps the MPL obligations trivial.

## 4. Architecture

### One process

```
tailsync (Rust, tokio)
├── tailnet: runs the `tailscale` CLI (status, whois); serves and fetches peer device IDs
├── reconcile loop: desired Syncthing config from tailnet peers → diff → REST calls
└── embedded Syncthing (Go runtime, via c-archive)
    └── REST API on 127.0.0.1:<random port>, with a key tailsync generates
```

- **FFI surface: a handful of functions.** For example `ts_start(home, api_addr, api_key) -> error
  string or null`, `ts_stop()`, `ts_free(ptr)` for strings Go allocated. Status and configuration go
  through Syncthing's REST API, even in process. The REST API is Syncthing's documented, stable
  interface; its Go packages are not.
- **Only strings and integers cross the boundary.** Rust never keeps a pointer into Go memory (cgo's
  pointer rules). There is one Go runtime per process, so Syncthing starts at most once.
- **Signals:** Rust owns SIGTERM and SIGINT (tokio) and calls `ts_stop`. The Go wrapper must not call
  `signal.Notify`. Go installs its own handlers for faults and profiling in c-archive mode, chained
  with Rust's. Cover clean shutdown with an integration test that sends SIGTERM to the binary.
- **Logging:** Syncthing logs through `slog` to stderr, and launchd or systemd collects it. Prefix or
  structure it so tailsync's and Syncthing's lines stay distinguishable.
- **Syncthing global state:** `locations` holds process-global paths. Set the base directory once,
  before anything else, to tailsync's own home.

### Identity and pairing

1. **Peers:** `tailscale status --json`. Peers are entries with the same `UserID` as `Self`, excluding
   `Self`. Offline peers stay members: membership follows the tailnet, not current reachability.
2. **Device-ID exchange:** each tailsync serves a tiny HTTP endpoint on its **tailnet IP** only, for
   example `GET /v1/device` returning `{ "device_id": ..., "protocol": 1 }`.
   - **Server:** run `tailscale whois --json <remote addr>` and answer only if the caller's user is
     the same as `Self`'s. Otherwise return 403.
   - **Client:** connecting to the peer's tailnet IP is enough to authenticate it, because WireGuard
     binds the address to the node's key.
3. **Pairing** is the reconcile loop adding the peer's device ID to Syncthing and sharing the folder
   with it. Both sides do the same, so nothing waits for manual approval.

### Reconciliation: tailsync is the only owner of Syncthing's config

Every N seconds and at startup, tailsync computes the desired config and applies the difference
through REST. It is a pure function of (tailnet peers with their device IDs, tailsync config). Test it
as a pure function. Nobody edits this Syncthing's config by hand; there is no GUI to do it with.

Desired settings:
- **API:** listens on `127.0.0.1` with tailsync's key. The GUI is off, or bound to localhost and
  unused.
- **Off:** global discovery, local discovery (frees UDP 21027), relays, NAT traversal, usage
  reporting, crash reporting, auto-upgrade.
- **Sync listen address:** `tcp://<own tailnet IPv4>:22100`. Keep 22000 free for a regular
  Syncthing. Prefer TCP only: WireGuard already runs over UDP, and QUIC inside it adds nothing.
- **Devices:** each peer at `tcp://<peer MagicDNS name or tailnet IP>:22100`. Remove devices that
  left the tailnet.
- **One folder:** fixed ID `tailsync`, send-receive, watcher on with about a 1-second delay, and the
  default periodic rescan (the catch-up guarantee besides the full index exchange on connect). Its
  path comes from tailsync's config, with a sensible default such as `~/Tailsync`.
- **Tailscale not up yet, or the tailnet IP changes:** wait and retry, then re-apply. Do not exit.

### Coexistence with a regular Syncthing

- **Own home:** `~/Library/Application Support/tailsync` on macOS, the XDG state directory on Linux.
  Never the default Syncthing home.
- **Own ports:** sync port 22100, local discovery off, API on a random localhost port.
- **Never the same folder.** Two engines on one directory loop on each other's writes. Optional: if
  a regular Syncthing config exists at its default location, refuse to start when the tailsync
  folder overlaps one of its folders. Keep this only if it stays small.

### Services

- **macOS:** a launchd agent with `KeepAlive`.
- **Linux:** a systemd **user** unit with `Restart=on-failure`. It needs `loginctl enable-linger` to
  run while the user is logged out; say so in the README.
- **Shipping:** example unit files under `contrib/`, documented in the README. The user's dotfiles
  will install them. A `tailsync service install` command is not part of v1 unless it is clearly
  simpler.

## 5. Repository layout and tooling

Load the **rust-template** skill and follow it. Every project is a workspace with its crates under
`crates/`. This is a polyglot repo (Rust + Go + zig), so declare Go (1.26.x), zig, cargo-zigbuild,
goreleaser and the rest in `mise.toml` and commit `mise.lock`.

Proposed crates. The crate boundary is the seam for option B. Do not add an engine trait now: one
implementation needs no abstraction. Add it when a second engine exists.

- `crates/tailsync`: the binary. CLI (`daemon`, `status`, maybe `doctor`), config file, the
  reconcile loop, shutdown.
- `crates/tailsync-tailnet`: the `tailscale` CLI wrapper (status, whois as typed serde structs), the
  peer endpoint server and client. Engine-independent; it survives option B unchanged.
- `crates/tailsync-syncthing`: the embedded engine.
  - `go/`: the wrapper Go module (§3), with `go.mod` and `go.sum` committed.
  - `build.rs`: runs `go build -buildmode=c-archive` with `CGO_ENABLED=1`,
    `CC="zig cc -target <triple>"`, and `GOOS`/`GOARCH` mapped from Cargo's `TARGET`. Emits the link
    flags: `-framework CoreFoundation -framework Security` on macOS, the pthread/dl/resolv
    equivalents on Linux. Use the tags `netgo osusergo` so the static musl binary never calls libc's
    resolver. Fail with a clear message when the Go module cache is not populated, and populate it
    with a `task` (no network inside `build.rs`).
  - Safe Rust wrapper: `start`, `stop`, and a typed REST client for the few endpoints reconcile uses.
  - In option B this crate is deleted and replaced by native engine crates.
- Mark all crates `publish = false`. A Go build inside `build.rs` does not belong on crates.io. Ship
  the binary through goreleaser and the user's Homebrew tap, and ask the user before the first
  release.

### Platforms and the build

- **Targets: macOS (arm64, optionally x86_64) and Linux (x86_64, arm64).** No Windows, because there
  is no launchd or systemd and nobody needs it. Narrow cargo-fc's targets and record it in an ADR.
- **Linux:** static musl binaries with mimalloc as the template requires. The Go runtime manages its
  own heap independently.
- **The macOS cross-build is the template's biggest risk.** The template cross-compiles everything
  from Linux with cargo-zigbuild. Go's darwin cgo links Apple frameworks that zig does not ship.
  Spike it (M0). If it fails, build the darwin artifacts on a macOS runner and record the deviation
  in an ADR.
- **The test matrix is macOS and Linux.** CI installs Go and zig through mise for every job that
  builds the engine crate.

### ADRs to write in `adr/`

1. Embed Syncthing through a Go c-archive, not a child process: one process, launchd or systemd as
   the only supervisor, REST as the configuration interface, a pinned version.
2. Tailscale identity is the pairing: same-user peers, `whois` authorization, membership follows the
   tailnet.
3. Workspace layout, and the engine crate as the seam for a native engine.
4. Platforms and how macOS is built.
5. Coexistence with a regular Syncthing: own home, own ports, never the same folder.

## 6. Milestones (spikes first)

- **M0, spike, before any other code:**
  - The wrapper module under Syncthing's import path builds as a c-archive with zig for the host.
  - Rust links it, starts Syncthing in a temp home, gets an answer from `GET /rest/system/status`
    with the API key, and stops cleanly on SIGTERM.
  - Try the Linux → macOS cross-build and record the result.
  - Report the binary size.
  - If any of these fails, stop and bring the evidence and options to the user. Do not paper over it.
- **M1:** `tailsync-tailnet`, with typed status and whois, plus the peer endpoint.
  - Tests use a fake `tailscale` executable that prints JSON fixtures, selected through a config
    value or environment variable.
- **M2:** the reconcile loop and daemon, with the pure reconcile function covered thoroughly.
  - Integration tests start **two tailsync processes**, because there is one Go runtime per process,
    with different homes and ports and a fake tailnet on localhost.
  - Assert that a file created on one side appears on the other. Also kill one side, change files on
    both, restart it, and assert they converge and that concurrent edits leave a conflict copy.
- **M3:** CI, lint and release per rust-template, the README, `contrib/` units and the ADRs.
- **M4:** a manual end-to-end check on the user's real Mac and Linux box. Ask the user to run it.

## 7. Rules for this session

- Follow the user's global CLAUDE.md: commits only when asked, pushes only when asked and approved,
  ask before creating branches or the GitHub repository, adversarial review for plan and change, and
  the comments and rust-style skills.
- **License: MIT** for tailsync. Add Syncthing's MPL-2.0 notice for the embedded engine.
- Work in `~/dev/tailsync`. Ask before creating the GitHub repository; it will likely be public.
- **Nothing private goes into the repository.** No real hostnames, tailnet names, MagicDNS
  domains, IP addresses or usernames from the user's machines in code, tests, fixtures, docs or
  commits. Invent generic ones (`laptop`, `desktop`, `example-tailnet.ts.net`, 100.64.0.x).
- Keep it simple: no engine trait, no plugin system, no multi-folder support, no GUI in v1. Delete
  whatever does not pay for itself before calling a milestone done.
- Before M0 is green, do not write the reconcile loop or CI. The spike decides whether the design
  holds.

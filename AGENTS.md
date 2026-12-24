# Agent guidelines

## Architecture decision records

Before changing an area that a decision governs, read its architecture decision record in `adr/`.
A change that alters a recorded decision adds a new ADR that supersedes the old one and sets the old
one's status to `superseded by [ADR N](NNNN-….md)`.
An accepted ADR is otherwise a record: fix its facts and code pointers, never its decision.

## Building and testing

Use the tasks in `taskfile.yaml`, or set `GOFLAGS=-tags=noassets` as they do.
Syncthing does not compile without that tag.

`task test` starts several daemons on loopback addresses.
On macOS, run `task test:loopback` once after each boot to add those addresses.

Before calling a change done, run `task test`, `task lint`, `task unused`, `task typos` and
`task cooldown:check`.

## Private data

Use made-up names in code, tests and docs: `laptop`, `desktop`, addresses in `100.64.0.x`.
Never commit real host names, tailnet names, addresses or user names.

## Changelog

A pull request with a user-facing change adds one bullet under `## Unreleased` in `CHANGELOG.md`: a
bold one-line statement, optionally followed by one short sentence that names the command or flag.
CI, tooling, tests, refactors and dependency bumps get no entry.
A release moves these entries under a new `## vX.Y.Z` heading before the bump.

## Versioning

The version follows what users see.
A patch must keep working: the commands and flags, the default folder and state directory, the state
directory's contents, port 22100, and syncing with devices on an older version.
Anything that breaks one of these is a minor release, and projects stay at `0.x`.

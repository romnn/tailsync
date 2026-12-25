# 8. tailsync creates a folder once, when it is new

**Status:** accepted, the marker superseded by [ADR 9](0009-a-marker-belongs-to-one-directory.md) · **Date:** 2026-12-24 · **Supersedes:** who creates the folder and its marker in [ADR 6](0006-absence-never-deletes-files.md)

## Context

Syncthing stops a folder whose directory or `.stfolder` marker is missing, unless its index is empty.
Then it takes the folder for a new one and creates both.

An empty index does not mean that the folder is new, since a folder can stay empty for a long time.
If its disk is not mounted at the next start, files arrive in a second directory below the mount point.
Once the disk is back, its empty folder has a valid marker, and those files are deleted on every device.

## Decision

- A folder is new if the stored configuration does not name it.
  tailsync then creates its directory and marker, before it stores the configuration.
- After that, nothing creates the marker again.
  Syncthing creates one only under its default name, so tailsync configures the same marker as `./.stfolder`.
- If a new folder cannot be created, the process ends before the configuration names it.
  That can only happen after the user changed the folders, so an error is better than running without one of them.

## Consequences

- An empty folder that was deleted stays stopped until the device is reset, like one with files.
- Syncthing still creates the missing directory of an empty folder, but without the marker it puts nothing in it.
- A folder that is new while its disk is not mounted is created below the mount point.
  Once the disk is mounted, the folder stops, unless the disk has a marker at that place from before.

## References

- `mark` and `create` in `internal/engine/engine.go`
- `TestVanishedFolderDeletesNothingElsewhere`

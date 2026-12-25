# 9. A folder's marker belongs to one directory

**Status:** accepted · **Date:** 2026-12-25 · **Supersedes:** the marker in [ADR 6](0006-absence-never-deletes-files.md) and [ADR 8](0008-tailsync-creates-a-folder-once.md), and when the database opens in ADR 6

## Context

Syncthing stops a folder whose marker is missing, so the marker decides which directory counts as the folder.
`.stfolder` is the same on every device and after every reset, so it only says that a directory was a synced folder once.

A path can lead to two such directories: one on a disk, and one below its mount point that was created while the disk was not mounted.
The database describes only one of them.
Read against the other one, it takes every file that is missing there for a deletion, on all devices.

## Decision

- The marker is a file in `.stfolder` with a random name, which the database keeps for each folder.
- tailsync creates it together with a new folder, which is one that neither the stored configuration nor the database names.
  It never puts a missing marker back, since that would accept whichever directory is there.
- The database gets the markers only after all new folders exist.
  An attempt that fails before that leaves a marker behind that means nothing, and the next attempt creates another one.
- So the database opens before the configuration is stored.
  It describes no file until Syncthing starts, which is still after that.
- A folder without a marker in the database that is not new gets one that no directory has.
  Its database was lost, or it is from v0.1.0, and nothing says which directory is the right one.

Syncthing has a random ID for the index of each folder, which could name the marker as well.
It is not used, because an upgrade of Syncthing may replace it, and that would stop every folder.

## Consequences

- Every device with v0.1.0 needs one reset after the update.
- After a reset, the directory at the path gets another marker, and its files merge with the other devices' like those of a new device.
  Older markers stay in `.stfolder` and mean nothing to the new database.
- A folder stops when its state directory has lost Syncthing's main database, or has the one of another directory.
- A copy of the folder has the marker too.
  So a folder can move to a new disk at the same path, but the marker does not say that a copy is complete or current.
  Files that an unfinished or older copy lacks count as deleted, so tailsync has to be stopped until all files are there.

## References

- `mark` and `create` in `internal/engine/engine.go`, `Folder` in `internal/engine/policy.go`
- `TestOnlyTheDirectoryOfAFolderIsAccepted`, `TestDirectoryFromBeforeAResetDeletesNothing`

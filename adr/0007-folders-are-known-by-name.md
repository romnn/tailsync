# 7. Folders are known by name, and a state directory keeps its folders

**Status:** accepted · **Date:** 2026-12-24 · **Supersedes:** the single folder in [ADR 3](0003-the-engine-package-is-the-seam.md) and [ADR 6](0006-absence-never-deletes-files.md)

## Context

Users want several folders, each at its own place on each device, and not every device needs all of them.
Paths differ between macOS and Linux and between machines, so a path cannot tell the devices which folders belong together.

A device can also stop syncing a folder and later sync it again.
The database then holds what this device's identity did to every file in the folder, and neither half can go alone:

- Without that history, the same identity gives an old copy of a file a newer version than the one it once sent.
  The old copy replaces the newer file on every device, without a conflict copy.
- With that history, as in a paused folder, every file that was deleted locally in the meantime is deleted on every device.
  Syncthing also creates the directory of a paused folder at every start.

## Decision

- A folder is known by its name, which is its Syncthing folder ID.
  `--folder NAME=DIR` gives it, and a folder without one is called `tailsync`, as in every earlier version.
  The name is not taken from the directory, because renaming a directory would silently make it another folder.
- Names consist of lowercase letters, digits, `-` and `_`, so no two devices use names that differ only in case.
- Every folder is shared with every peer, and a device ignores the folders it was not given.
  So each device chooses its folders, and nothing has to be set up on the others.
- A state directory keeps its folders, each in one directory.
  A folder can be added at any time.
  tailsync refuses to start without a folder that the state directory has, or with that folder in another directory.
- Dropping or moving a folder takes a new state directory.
  Its new identity makes the device a new one, so its files merge with the others' by Syncthing's rules for a new device.
- Folders must not contain each other, since the inner one would be synced twice.

## Consequences

- Forgetting a `--folder` ends the process with an error and changes nothing.
- Dropping one folder makes all folders on that device join again, with the costs that ADR 6 describes.
- A folder with a missing directory stops alone.
  A symbolic link that leads nowhere ends the process, because its target cannot be told for certain.
  A damaged database stops all folders, because Syncthing opens the databases of all folders at once.
- When a peer connects with a folder that this device does not have, Syncthing logs a warning about it.

## References

- `parseFolder` in `cmd/tailsync/main.go`, `Open` and `separate` in `internal/engine/engine.go`, `Policy.config` in `internal/engine/policy.go`
- `TestParseFolder`, `TestStateDirectoryKeepsItsFolders`, `TestFoldersMustNotContainEachOther`
- `TestEveryDeviceChoosesItsFolders`, `TestVanishedFolderDeletesNothingElsewhere`

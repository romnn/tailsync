# 6. Absence never deletes files

**Status:** accepted, the single folder superseded by [ADR 7](0007-folders-are-known-by-name.md), who creates a folder by [ADR 8](0008-tailsync-creates-a-folder-once.md), its marker and when the database opens by [ADR 9](0009-a-marker-belongs-to-one-directory.md) · **Date:** 2026-12-24

## Context

A two-way sync passes deletions on, so mistaking an absence for a deletion destroys files on every device.
Several things can be absent: a device, a folder whose disk is not mounted, the files of another folder, and the memory of an old deletion.

## Decision

- Removing a peer ends the connection and touches no file.
- tailsync never creates the folder or its `.stfolder` marker itself.
  Syncthing creates both for a folder it has never indexed, and otherwise stops the folder when one is missing.
- A state directory belongs to one directory, which is the folder after its symbolic links are followed.
  With another one, the database would take every file missing there for a deletion.
  Syncthing is given that directory instead of the path, and tailsync refuses to open a state directory whose configuration names another one.
- The configuration is stored before the database is first opened.
  Syncthing stores it only seconds after a change, and a process that died in between would not know its folder.
- Deleted files are remembered forever.
  Syncthing's default forgets them after 15 months, and a device that returned later would bring them back.
- The state directory and the folder must not contain each other.
  The state directory holds the device's private key, which must not reach the peers.

## Consequences

- A user who deletes the whole folder has to act before it syncs again, and `tailsync status` says so.
- Moving the folder means deleting the state directory once, since the stored configuration names the directory of each folder.
  The files then meet their copies on the other devices again, and equal files are not sent twice.
- Deleting the state directory also deletes the memory of deletions.
  A file that was deleted on one device, while another device was offline or behind, can then come back.
- A directory that takes the folder's place at the same path, with the folder's marker in it, counts as the folder.
  When someone restores an older backup there, the files that it lacks count as deleted, as they do in Syncthing.
  The README says to copy single files into the folder instead.
  A reset would not help, because the restored files would then be those of a new device, and lose against the newer deletions and changes of the others.
- The database grows with every file that was ever deleted.

## References

- `deleteRetention`, `Open`, `Start` and `contains` in `internal/engine/engine.go`
- `TestVanishedFolderDeletesNothingElsewhere`, `TestStateDirectoryKeepsItsFolders`, `TestStateAndFolderMustNotContainEachOther`
- `TestFolderIsStoredBeforeSyncthingStarts`

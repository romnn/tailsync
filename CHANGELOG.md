# Changelog

## Unreleased

## v0.2.0

- **Tag your servers that have other accounts or public services.** Every account and program on an
  untagged device of yours can read and change all your folders, even without `tailsync` installed.
- **Breaking: reset every device once after the update.** Until then, its folders stay stopped, and
  `tailsync status` says `folder marker missing`. Take one device at a time: mount all its disks, stop
  `tailsync`, delete its state directory, start it again, and wait until its own folders are
  `up to date`. A device that is updated but not reset yet can stay at `receiving` until its turn.
- **A folder stops when another directory is at its path, instead of deleting files on all devices.** That
  happened when a device was set up or reset while the folder's disk was not mounted.
- **To get files back from a backup, copy them into the folder and do not reset the device.** The README
  said to reset it, which kept the deletion or the bad version.
- **A stopped folder continues within seconds after its disk is mounted.** Before, that could take more
  than an hour.
- **Finder's `.DS_Store` files are no longer synced.** `tailsync` lists them in a new `.stignore` file in
  each folder, unless the folder already has one.

## v0.1.0

- **One folder in sync across your own Tailscale devices, without pairing.** `tailsync daemon` syncs
  `~/Tailsync`, or the directory given with `--folder`.
- **Several folders, and each device chooses which ones it syncs.** Pass `--folder NAME=DIR` once for
  each folder.
- **`tailsync status` shows the folders and every device.**

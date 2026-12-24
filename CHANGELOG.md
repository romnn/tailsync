# Changelog

## Unreleased

- **Tag your servers that have other accounts or public services.** Every account and program on an
  untagged device of yours can read and change all your folders, even without `tailsync` installed.
- **Breaking: reset every device once after the update.** Until then, `tailsync status` says
  `folder marker missing` and the device syncs nothing. Mount all its disks, stop `tailsync`, delete its
  state directory and start it again. Do this on one device after the other, and wait for `up to date` in
  between.
- **A folder stops when another directory is at its path, instead of deleting files on all devices.** That
  happened when a device was set up or reset while the folder's disk was not mounted.

## v0.1.0

- **One folder in sync across your own Tailscale devices, without pairing.** `tailsync daemon` syncs
  `~/Tailsync`, or the directory given with `--folder`.
- **Several folders, and each device chooses which ones it syncs.** Pass `--folder NAME=DIR` once for
  each folder.
- **`tailsync status` shows the folders and every device.**

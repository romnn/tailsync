# Changelog

## Unreleased

- **Tag your servers that have other accounts or public services.** Every account and program on an
  untagged device of yours can read and change all your folders, even without `tailsync` installed.

## v0.1.0

- **One folder in sync across your own Tailscale devices, without pairing.** `tailsync daemon` syncs
  `~/Tailsync`, or the directory given with `--folder`.
- **Several folders, and each device chooses which ones it syncs.** Pass `--folder NAME=DIR` once for
  each folder.
- **`tailsync status` shows the folders and every device.**

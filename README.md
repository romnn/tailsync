<h1 align="center">tailsync</h1>

<p align="center">The same folders on all your Tailscale devices.</p>

<p align="center">
    <a href="#install">Install</a> · <a href="#example">Example</a> ·
    <a href="#run-it-as-a-service">Service</a> · <a href="#when-something-is-wrong">Troubleshooting</a>
</p>

<p align="center">
    <a href="https://github.com/romnn/tailsync/actions/workflows/build.yaml"
        ><img
            alt="build status"
            src="https://img.shields.io/github/actions/workflow/status/romnn/tailsync/build.yaml?branch=main&label=build"
    /></a>
    <a href="https://github.com/romnn/tailsync/actions/workflows/test.yaml"
        ><img
            alt="test status"
            src="https://img.shields.io/github/actions/workflow/status/romnn/tailsync/test.yaml?branch=main&label=test"
    /></a>
</p>

Save a file in `~/Tailsync` on one device, and it appears in `~/Tailsync` on the others. There is
nothing to pair: devices that are logged in to your tailnet as you find each other.
[Syncthing](https://syncthing.net) does the syncing, built into the one `tailsync` program.

**Good for**

- **Screenshots over ssh:** take one on the laptop, paste its path into a program on the desktop.
- **Bad connections:** a device that was offline for a minute or a month catches up.

**Not for**

- **Other people's devices, or tagged ones:** only your own devices take part.
- **Servers with other accounts or public services:** every account and program on one of your devices
  can read and change all your folders, even if you never installed `tailsync` there.
  [Tag](https://tailscale.com/docs/features/tags) such a server, and it takes no part.
- **Phones and Windows:** `tailsync` runs on macOS and Linux.
- **Backups:** a file you delete is deleted everywhere.

## Install

Pick one:

```bash
# With Homebrew
brew install --cask romnn/tap/tailsync

# From source, which needs Go and takes a few minutes
git clone https://github.com/romnn/tailsync && cd tailsync
go build -tags noassets -o ~/.local/bin/tailsync ./cmd/tailsync
```

It needs [Tailscale](https://tailscale.com/download) on every device. If your tailnet restricts
access between your devices, allow TCP port 22100.

## Example

1. Start it on two devices:

    ```bash
    tailsync daemon
    ```

2. Wait up to half a minute, then ask either of them:

    ```bash
    tailsync status
    ```

    ```text
    FOLDER    DIRECTORY           STATE
    tailsync  /home/ada/Tailsync  up to date

    DEVICE  ADDRESS     FOLDER    STATE
    laptop  100.64.0.1  tailsync  up to date
    server  100.64.0.3  -         offline
    phone   100.64.0.4  -         not supported on iOS
    ```

3. Put a file in the folder:

    ```bash
    cp shot.png ~/Tailsync/
    ```

    A few seconds later it is `~/Tailsync/shot.png` on the other device too.

To have macOS save its screenshots there:

```bash
defaults write com.apple.screencapture location ~/Tailsync
killall SystemUIServer
```

## Several folders

Name each folder, and give the same name on every device that should have it:

```bash
tailsync daemon --folder ~/Tailsync --folder notes=~/Documents/notes
```

- **Each device chooses:** it syncs the folders you pass there, wherever they are, and no others.
- **No name:** the folder is called `tailsync`, like the one you get without `--folder`.
- **Adding a folder** to a device works at any time. Leaving one out or moving it takes a
  [reset](#when-something-is-wrong) of that device.

## Run it as a service

**macOS**, with a launchd agent that starts at login:

```bash
name=io.github.romnn.tailsync.plist
agents=~/Library/LaunchAgents
contrib=https://raw.githubusercontent.com/romnn/tailsync/main/contrib

mkdir -p "$agents"
curl -fsSL "$contrib/$name" -o "$agents/$name"
binary=$(command -v tailsync)
sed -i '' "s|/opt/homebrew/bin/tailsync|$binary|" "$agents/$name"
sed -i '' "s|USERNAME|$USER|" "$agents/$name"
launchctl bootstrap "gui/$(id -u)" "$agents/$name"
```

**Linux**, with a systemd user unit:

```bash
units=~/.config/systemd/user
contrib=https://raw.githubusercontent.com/romnn/tailsync/main/contrib

mkdir -p "$units"
curl -fsSL "$contrib/tailsync.service" -o "$units/tailsync.service"
binary=$(command -v tailsync)
sed -i "s|^ExecStart=[^ ]*|ExecStart=$binary|" "$units/tailsync.service"
systemctl --user enable --now tailsync

# Keep it running while you are logged out
loginctl enable-linger
```

For [several folders](#several-folders), add the same `--folder` options after `daemon`: to `ExecStart`
in the systemd unit, or as one `<string>` each in the launchd agent.

## Options

- `--folder`: a directory to sync, as `DIR` or `NAME=DIR`. Without it, that is `~/Tailsync`.
- `--state-dir`: the identity and the database of this device.
    - macOS: `~/Library/Application Support/tailsync`
    - Linux: `~/.local/state/tailsync`

The `.stignore` file in each folder lists
[what is not synced](https://docs.syncthing.net/users/ignoring.html), and every device has its own.
`tailsync` creates it with Finder's `.DS_Store` in it, unless there is one already.

Never give `tailsync` a folder that a regular Syncthing syncs as well. Apart from that, both run side
by side.

## When something is wrong

- **You edited a file on two devices at once:** one version keeps the name, and the other is next to
  it as `NAME.sync-conflict-….EXT`.
- **`folder path missing` or `folder marker missing`:** the directory that this device synced is not
  there, and `tailsync` stopped instead of deleting its files everywhere.
    - Its disk is not mounted: mount it, and the folder continues by itself.
    - You deleted the folder, or want to sync the directory that is there now: reset the device.
    - You updated from v0.1.0: reset the device while all its disks are mounted.
- **`belongs to another Tailscale device or account`:** the state directory was made for another
  Tailscale device than this one is now, and `tailsync` shares nothing until that changes.
    - You switched Tailscale accounts: switch back, and `tailsync` continues by itself. A reset would
      share the folder with the devices of the account you are logged in to.
    - You copied or restored the state directory from another device: reset this device.
    - You removed this device from your tailnet and added it again: reset this device.
- **`belongs to the folder`:** this device synced that folder, or had it in another directory. Start
  `tailsync` with the folders it had, or change them as described below.
- **You want files back from a backup:** restore them somewhere else. When `tailsync status` says
  `up to date`, copy the ones you need into the folder, which brings them back on every device:

    ```bash
    cp ~/restored/report.txt ~/Tailsync/
    ```

    - Use plain `cp`: with their old modification times, deleted files can lose against the deletion.
    - Do not reset the device: the other devices would keep the deletion or the bad version.
    - Do not replace the whole folder: files that the backup lacks would be deleted everywhere.
- **You want a folder somewhere else:** stop `tailsync`, move the folder, reset the device, and start
  with the new `--folder`.
- **You want to move a folder to another disk, but keep its path:** stop `tailsync` before you copy it,
  and start it once all files are there. Files that are still missing would be deleted everywhere.
- **You no longer want a folder on this device:** stop `tailsync`, reset the device, and start with the
  `--folder` options of the other folders, or not at all if it was the only one. Delete its files only
  after that, or they are deleted everywhere.

To reset a device, stop `tailsync`, delete its state directory and start it again. Your files stay,
and the device pairs again by itself.

A reset forgets which files were deleted. A file you deleted shortly before, or while another device
was offline, can come back from that device.

## License

MIT

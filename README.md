<h1 align="center">tailsync</h1>

<p align="center">One folder, the same on all your Tailscale devices.</p>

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
- **Phones and Windows:** `tailsync` runs on macOS and Linux.
- **Several folders, or a different selection per device:** use Syncthing itself.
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
    FOLDER              STATE
    /home/ada/Tailsync  up to date

    DEVICE  ADDRESS     STATE
    laptop  100.64.0.1  up to date
    server  100.64.0.3  offline
    phone   100.64.0.4  not supported on iOS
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

## Options

- `--folder`: the directory to sync, `~/Tailsync` by default.
- `--state-dir`: the identity and the database of this device.
    - macOS: `~/Library/Application Support/tailsync`
    - Linux: `~/.local/state/tailsync`

Never give `tailsync` a folder that a regular Syncthing syncs as well. Apart from that, both run side
by side.

## When something is wrong

- **You edited a file on two devices at once:** one version keeps the name, and the other is next to
  it as `NAME.sync-conflict-….EXT`.
- **`folder path missing` or `folder marker missing`:** the folder is gone, and `tailsync` stopped
  instead of deleting its files everywhere.
    - Its disk is not mounted: mount it.
    - You deleted the folder: reset the device to get it back.
- **`belongs to another Tailscale device or account`:** the state directory was made for another
  Tailscale device than this one is now, and `tailsync` shares nothing until that changes.
    - You switched Tailscale accounts: switch back, and `tailsync` continues by itself. A reset would
      share the folder with the devices of the account you are logged in to.
    - You copied or restored the state directory from another device: reset this device.
    - You removed this device from your tailnet and added it again: reset this device.
- **`belongs to the folder`:** the state directory was made for another folder. Start `tailsync` with
  that folder, or move the folder as described below.
- **You want to restore the folder from a backup:** stop `tailsync`, restore the files, and reset the
  device. Without the reset, files that the backup lacks are deleted everywhere.
- **You want the folder somewhere else:** stop `tailsync`, move the folder, reset the device, and
  start with the new `--folder`.

To reset a device, stop `tailsync`, delete its state directory and start it again. Your files stay,
and the device pairs again by itself.

A reset forgets which files were deleted. A file you deleted shortly before, or while another device
was offline, can come back from that device.

## License

MIT

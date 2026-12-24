// Command tailsync keeps folders in sync across your Tailscale devices.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/romnn/tailsync/internal/daemon"
	"github.com/romnn/tailsync/internal/engine"
)

const usage = `Keeps folders in sync across your Tailscale devices.

Usage:
  tailsync daemon [--folder [NAME=]DIR]... [--state-dir DIR]   sync until stopped
  tailsync status [--state-dir DIR]                            show the folders and the devices
  tailsync version                                             print the version

Without --folder, the daemon syncs ~/Tailsync.
Devices sync the folders that have the same name.
`

// defaultFolder is the name of a folder that --folder gives none.
// Devices recognize each other's folders by name, so it must never change.
const defaultFolder = "tailsync"

// Names are in lower case, so that no two devices use names that differ in nothing but case.
var folderName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tailsync:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"help"}
	}

	flags := flag.NewFlagSet("tailsync "+args[0], flag.ExitOnError)
	stateDir := flags.String("state-dir", defaultStateDir(home), "directory for the identity and the database")

	switch args[0] {
	case "daemon":
		var folders []engine.Folder
		flags.Func("folder", "`[NAME=]DIR` to keep in sync, once for each folder (default ~/Tailsync)", func(value string) error {
			folder, err := parseFolder(value, home)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(folders, func(other engine.Folder) bool { return other.Name == folder.Name }) {
				return fmt.Errorf("another folder is named %s too", folder.Name)
			}
			folders = append(folders, folder)
			return nil
		})
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		if len(folders) == 0 {
			folders = []engine.Folder{{Name: defaultFolder, Path: filepath.Join(home, "Tailsync")}}
		}
		return runDaemon(*stateDir, folders)
	case "status":
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		return daemon.PrintStatus(os.Stdout, *stateDir)
	case "version", "--version":
		fmt.Println(version())
		return nil
	case "help", "--help", "-h":
		fmt.Print(usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
	}
}

func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return nil
}

// parseFolder reads the value of --folder, which is `NAME=DIR` or `DIR`.
func parseFolder(value, home string) (engine.Folder, error) {
	name, path, named := strings.Cut(value, "=")
	if !named || strings.Contains(name, "/") {
		name, path = defaultFolder, value
	}
	if !folderName.MatchString(name) {
		return engine.Folder{}, fmt.Errorf("the folder name %q must consist of lowercase letters, digits, - and _", name)
	}
	if path == "" {
		return engine.Folder{}, errors.New("the directory is missing")
	}
	// zsh, systemd and launchd pass on the `~` in `NAME=~/DIR`.
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[1:])
	}
	path, err := filepath.Abs(path)
	return engine.Folder{Name: name, Path: path}, err
}

func runDaemon(stateDir string, folders []engine.Folder) error {
	stateDir, err := filepath.Abs(stateDir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second signal ends the process at once.
	context.AfterFunc(ctx, stop)
	return daemon.Run(ctx, daemon.Options{StateDir: stateDir, Folders: folders, Interval: daemon.Interval})
}

func defaultStateDir(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "tailsync")
	}
	if state := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(state) {
		return filepath.Join(state, "tailsync")
	}
	return filepath.Join(home, ".local", "state", "tailsync")
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return info.Main.Version
}

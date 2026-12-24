// Command tailsync keeps one folder in sync across your Tailscale devices.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"

	"github.com/romnn/tailsync/internal/daemon"
)

const usage = `Keeps one folder in sync across your Tailscale devices.

Usage:
  tailsync daemon [--folder DIR] [--state-dir DIR]   sync until stopped
  tailsync status [--state-dir DIR]                  show the folder and the devices
  tailsync version                                   print the version
`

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
		folder := flags.String("folder", filepath.Join(home, "Tailsync"), "directory to keep in sync")
		if err := parse(flags, args[1:]); err != nil {
			return err
		}
		return runDaemon(*stateDir, *folder)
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

func runDaemon(stateDir, folder string) error {
	stateDir, err := filepath.Abs(stateDir)
	if err != nil {
		return err
	}
	folder, err = filepath.Abs(folder)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second signal ends the process at once.
	context.AfterFunc(ctx, stop)
	return daemon.Run(ctx, daemon.Options{StateDir: stateDir, Folder: folder, Interval: daemon.Interval})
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

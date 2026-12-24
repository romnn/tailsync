package daemon

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/romnn/tailsync/internal/engine"
)

func socketPath(stateDir string) string {
	return filepath.Join(stateDir, "status.sock")
}

// PrintStatus writes the status of the daemon that uses stateDir.
func PrintStatus(output io.Writer, stateDir string) error {
	conn, err := net.DialTimeout("unix", socketPath(stateDir), 5*time.Second)
	if err != nil {
		return fmt.Errorf("tailsync is not running: %w", err)
	}
	defer conn.Close()
	_, err = io.Copy(output, conn)
	return err
}

// serveStatus writes the status to everyone who connects to the socket in the state directory.
// The daemon holds that directory's lock, so a socket left there belongs to a dead process.
func (d *daemon) serveStatus() (io.Closer, error) {
	path := socketPath(d.options.StateDir)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("open the status socket: %w", err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if err := d.writeStatus(conn); err != nil {
					slog.Debug("Failed to send the status", "error", err)
				}
			}()
		}
	}()
	return listener, nil
}

func (d *daemon) writeStatus(output io.Writer) error {
	// The view is read first, because one without a problem is only shown once the engine exists.
	view, syncthing := d.view.Load(), d.engine.Load()
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	if syncthing != nil {
		fmt.Fprintf(table, "FOLDER\tDIRECTORY\tSTATE\n")
		for _, folder := range d.options.Folders {
			fmt.Fprintf(table, "%s\t%s\t%s\n", folder.Name, folder.Path, syncthing.FolderState(folder.Name))
		}
		fmt.Fprintln(table)
	}
	if view.problem != "" {
		fmt.Fprintf(table, "Not looking for devices: %s\n", view.problem)
		return table.Flush()
	}
	ids := make(map[string]engine.DeviceID)
	for _, peer := range syncthing.Peers() {
		ids[peer.Owner] = peer.ID
	}
	fmt.Fprintf(table, "DEVICE\tADDRESS\tFOLDER\tSTATE\n")
	for _, peer := range view.network.Peers {
		id, paired := ids[peer.Node]
		if paired && syncthing.Connected(id) {
			for _, folder := range d.options.Folders {
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", peer.Name, peer.Addr, folder.Name, syncthing.PeerState(id, folder.Name))
			}
			continue
		}
		state := "connecting"
		switch {
		case !supported(peer):
			state = "not supported on " + peer.OS
		case !peer.Online:
			state = "offline"
		case !paired:
			state = "tailsync not found"
		}
		fmt.Fprintf(table, "%s\t%s\t-\t%s\n", peer.Name, peer.Addr, state)
	}
	return table.Flush()
}

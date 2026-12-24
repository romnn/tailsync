// Package tailnettest fakes the local Tailscale daemon.
package tailnettest

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"

	"tailscale.com/ipn/ipnstate"
)

// SocketDir returns a directory for sockets that lives until the test ends.
// The path of a socket is limited to about 100 bytes, which the test's own directory exceeds on macOS.
func SocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tailsync-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// Serve answers status requests on a Unix socket until the test ends.
func Serve(t *testing.T, socket string, status func() *ipnstate.Status) {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /localapi/v0/status", func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(status()); err != nil {
			t.Errorf("encode the status: %v", err)
		}
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
}

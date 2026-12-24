package tailnet

import (
	"encoding/json"
	"net/netip"
	"path/filepath"
	"reflect"
	"testing"

	"tailscale.com/ipn/ipnstate"

	"github.com/romnn/tailsync/internal/tailnet/tailnettest"
)

// A tailnet as `tailscale status --json` prints it, reduced to the fields that matter here.
const statusJSON = `{
  "BackendState": "Running",
  "TailscaleIPs": ["100.64.0.1", "fd7a:115c:a1e0::1"],
  "Self": {"ID": "nLaptop", "HostName": "laptop", "UserID": 1, "OS": "macOS", "Online": true},
  "Peer": {
    "nodekey:0000000000000000000000000000000000000000000000000000000000000001":
      {"ID": "nServer", "HostName": "server", "UserID": 1, "OS": "linux", "TailscaleIPs": ["100.64.0.3"], "Online": false},
    "nodekey:0000000000000000000000000000000000000000000000000000000000000002":
      {"ID": "nDesktop", "HostName": "desktop", "UserID": 1, "OS": "linux", "TailscaleIPs": ["100.64.0.2"], "Online": true},
    "nodekey:0000000000000000000000000000000000000000000000000000000000000003":
      {"HostName": "colleague", "UserID": 2, "OS": "linux", "TailscaleIPs": ["100.64.0.4"], "Online": true},
    "nodekey:0000000000000000000000000000000000000000000000000000000000000004":
      {"HostName": "ci", "UserID": 1, "Tags": ["tag:ci"], "OS": "linux", "TailscaleIPs": ["100.64.0.5"], "Online": true}
  }
}`

func parse(t *testing.T, text string) *ipnstate.Status {
	t.Helper()
	var status ipnstate.Status
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatal(err)
	}
	return &status
}

func TestNetworkHoldsOnlyTheUsersOwnDevices(t *testing.T) {
	socket := filepath.Join(tailnettest.SocketDir(t), "ts.sock")
	tailnettest.Serve(t, socket, func() *ipnstate.Status { return parse(t, statusJSON) })

	network, err := NewClient(socket).Network(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// The other user's device and the tagged one are missing, and the offline one is present.
	want := Network{
		Node: "nLaptop",
		Self: netip.MustParseAddr("100.64.0.1"),
		Peers: []Peer{
			{Node: "nDesktop", Name: "desktop", Addr: netip.MustParseAddr("100.64.0.2"), OS: "linux", Online: true},
			{Node: "nServer", Name: "server", Addr: netip.MustParseAddr("100.64.0.3"), OS: "linux", Online: false},
		},
	}
	if !reflect.DeepEqual(network, want) {
		t.Errorf("got %+v, want %+v", network, want)
	}
}

// All tagged devices have the same made-up user, so comparing users would pair every one of them.
func TestTaggedDeviceHasNoPeers(t *testing.T) {
	network, err := networkFrom(parse(t, `{
	  "BackendState": "Running",
	  "TailscaleIPs": ["100.64.0.1"],
	  "Self": {"ID": "nServer", "UserID": 9, "Tags": ["tag:server"]},
	  "Peer": {"nodekey:0000000000000000000000000000000000000000000000000000000000000001":
	    {"UserID": 9, "OS": "linux", "TailscaleIPs": ["100.64.0.2"]}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if !network.Tagged || len(network.Peers) != 0 {
		t.Errorf("got %+v, want a tagged network without peers", network)
	}
}

func TestDisconnectedTailscaleIsAnError(t *testing.T) {
	for _, text := range []string{
		`{"BackendState": "Stopped", "TailscaleIPs": ["100.64.0.1"], "Self": {"ID": "nLaptop", "UserID": 1}}`,
		`{"BackendState": "NeedsLogin"}`,
		`{"BackendState": "Running", "Self": {"ID": "nLaptop", "UserID": 1}}`,
		`{"BackendState": "Running", "TailscaleIPs": ["100.64.0.1"], "Self": {"UserID": 1}}`,
	} {
		if network, err := networkFrom(parse(t, text)); err == nil {
			t.Errorf("%s: got %+v, want an error", text, network)
		}
	}
}

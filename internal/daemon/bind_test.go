package daemon

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/syncthing/syncthing/lib/protocol"

	"github.com/romnn/tailsync/internal/engine"
	"github.com/romnn/tailsync/internal/tailnet"
)

func TestBind(t *testing.T) {
	id := func(name string) engine.DeviceID { return protocol.NewDeviceID([]byte(name)) }
	first, second := netip.MustParseAddr("100.64.0.2"), netip.MustParseAddr("100.64.0.3")
	both := []tailnet.Peer{
		{Node: "desktop-node", Name: "desktop", Addr: first},
		{Node: "server-node", Name: "server", Addr: second},
	}
	desktop := engine.Peer{ID: id("desktop"), Owner: "desktop-node", Name: "desktop", Addr: first}
	server := engine.Peer{ID: id("server"), Owner: "server-node", Name: "server", Addr: second}

	for _, test := range []struct {
		name    string
		network []tailnet.Peer
		known   []engine.Peer
		probed  map[string]engine.DeviceID
		want    []engine.Peer
	}{
		{name: "a peer without tailsync is left out", network: both},
		{
			name: "a peer that answers joins", network: both,
			probed: map[string]engine.DeviceID{"desktop-node": desktop.ID},
			want:   []engine.Peer{desktop},
		},
		{
			name: "a peer that does not answer stays", network: both,
			known: []engine.Peer{desktop, server},
			want:  []engine.Peer{desktop, server},
		},
		{
			name: "a peer that left the tailnet goes", network: both[1:],
			known: []engine.Peer{desktop, server},
			want:  []engine.Peer{server},
		},
		{
			name: "a peer with a new identity is replaced", network: both[:1],
			known:  []engine.Peer{desktop},
			probed: map[string]engine.DeviceID{"desktop-node": id("reinstalled")},
			want:   []engine.Peer{{ID: id("reinstalled"), Owner: "desktop-node", Name: "desktop", Addr: first}},
		},
		{
			name:    "a pairing follows its node to a new name and address",
			network: []tailnet.Peer{{Node: "desktop-node", Name: "tower", Addr: second}},
			known:   []engine.Peer{desktop},
			want:    []engine.Peer{{ID: desktop.ID, Owner: "desktop-node", Name: "tower", Addr: second}},
		},
		{
			// The desktop left, and another node of the user has its address now.
			name:    "a node that takes over an address inherits no pairing",
			network: []tailnet.Peer{{Node: "tablet-node", Name: "tablet", Addr: first}},
			known:   []engine.Peer{desktop},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := bind(test.network, test.known, test.probed)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"

	"github.com/syncthing/syncthing/lib/protocol"
)

// syncProtocol is the name that Syncthing negotiates for its protocol.
const syncProtocol = "bep/1.0"

// Probe asks the tailsync on a peer for its device ID, which must be made out to owner.
//
// The ID is the hash of the certificate that Syncthing presents on its sync port.
// Tailscale delivers traffic for a tailnet address only to the device that owns it, and the name in
// the certificate says that this device still runs the identity that was created on it.
func Probe(ctx context.Context, self, peer netip.Addr, owner string) (DeviceID, error) {
	dialer := tls.Dialer{
		// Without Tailscale this address does not exist and the dial fails.
		// An unbound socket would reach for the same address on the local network instead.
		NetDialer: &net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(self, 0))},
		Config: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // The tailnet address authenticates the peer.
			MinVersion:         tls.VersionTLS13,
			NextProtos:         []string{syncProtocol},
		},
	}
	conn, err := dialer.DialContext(ctx, "tcp", netip.AddrPortFrom(peer, Port).String())
	if err != nil {
		return DeviceID{}, err
	}
	defer conn.Close()

	secured, ok := conn.(*tls.Conn)
	if !ok {
		return DeviceID{}, errors.New("the connection is not secured")
	}
	state := secured.ConnectionState()
	if state.NegotiatedProtocol != syncProtocol || len(state.PeerCertificates) != 1 {
		return DeviceID{}, errors.New("the peer runs something else on the sync port")
	}
	certificate := state.PeerCertificates[0]
	if certificate.Subject.CommonName != owner {
		return DeviceID{}, errors.New("the peer's identity is made out to another device")
	}
	return protocol.NewDeviceID(certificate.Raw), nil
}

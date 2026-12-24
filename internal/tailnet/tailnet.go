// Package tailnet asks the local Tailscale daemon which devices belong to this user.
package tailnet

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
)

// Network is this user's part of the tailnet.
type Network struct {
	// Node identifies this device to Tailscale, and is never empty.
	// It changes when the device joins another tailnet or logs in as another user.
	Node string
	// Self is the tailnet address of this device.
	Self netip.Addr
	// Tagged reports that this device has a Tailscale tag.
	// A tag replaces the user as the owner of a device, so a tagged device has no peers.
	Tagged bool
	// Peers are the user's other devices, offline ones included, ordered by address.
	Peers []Peer
}

// Peer is another device of the same user.
type Peer struct {
	// Node identifies the device to Tailscale, and stays the same when its name or address changes.
	Node   string
	Name   string
	Addr   netip.Addr
	OS     string
	Online bool
}

// Client talks to the local Tailscale daemon.
type Client struct {
	local local.Client
}

// NewClient returns a client for the daemon behind socket, or for the default one if socket is empty.
func NewClient(socket string) *Client {
	return &Client{local: local.Client{Socket: socket, UseSocketOnly: socket != ""}}
}

// Network returns the current state of the tailnet, or an error while Tailscale is not connected.
func (c *Client) Network(ctx context.Context) (Network, error) {
	status, err := c.local.Status(ctx)
	if err != nil {
		return Network{}, fmt.Errorf("ask Tailscale for its status: %w", err)
	}
	return networkFrom(status)
}

func networkFrom(status *ipnstate.Status) (Network, error) {
	if status.BackendState != "Running" || status.Self == nil || status.Self.ID == "" || len(status.TailscaleIPs) == 0 {
		return Network{}, fmt.Errorf("tailscale is not connected (%s)", status.BackendState)
	}
	network := Network{Node: string(status.Self.ID), Self: status.TailscaleIPs[0], Tagged: status.Self.IsTagged()}
	if network.Tagged {
		return network, nil
	}
	for _, peer := range status.Peer {
		if peer.UserID != status.Self.UserID || peer.IsTagged() || len(peer.TailscaleIPs) == 0 {
			continue
		}
		network.Peers = append(network.Peers, Peer{
			Node:   string(peer.ID),
			Name:   peer.HostName,
			Addr:   peer.TailscaleIPs[0],
			OS:     peer.OS,
			Online: peer.Online,
		})
	}
	slices.SortFunc(network.Peers, func(a, b Peer) int {
		return cmp.Or(a.Addr.Compare(b.Addr), cmp.Compare(a.Name, b.Name))
	})
	return network, nil
}

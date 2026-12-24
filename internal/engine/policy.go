package engine

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/syncthing/syncthing/lib/config"
)

// Port is where every tailsync accepts sync connections.
// It leaves Syncthing's own port 22000 to a regular Syncthing on the same device.
const Port = 22100

const folderID = "tailsync"

// Peer is a device this one shares the folder with.
type Peer struct {
	ID DeviceID
	// Owner is the name that the peer's identity is made out to.
	// Syncthing refuses a connection whose certificate carries another name.
	Owner string
	Name  string
	Addr  netip.Addr
}

// Policy is everything about the engine's configuration that changes while it runs.
type Policy struct {
	// Listen is the address that accepts sync connections.
	Listen netip.Addr
	// Peers have distinct IDs, none of them this device's own.
	Peers []Peer
}

// config returns the complete configuration for the policy.
//
// It starts from Syncthing's defaults, so nothing that is stored can widen the policy.
// Syncthing restarts the folder on every difference to what it runs with, which is why the entries
// are in the order that Syncthing stores them in.
func (p Policy) config(self DeviceID, folderPath string, stored *config.Configuration) config.Configuration {
	cfg := config.New(self)

	// Nothing but the sync port listens, and nothing outside the tailnet is contacted.
	cfg.GUI.Enabled = false
	cfg.Options.RawListenAddresses = []string{syncAddress(p.Listen)}
	cfg.Options.GlobalAnnEnabled = false
	cfg.Options.LocalAnnEnabled = false
	cfg.Options.RelaysEnabled = false
	cfg.Options.NATEnabled = false
	cfg.Options.URAccepted = -1
	cfg.Options.CREnabled = false
	cfg.Options.AutoUpgradeIntervalH = 0
	// The default is random, and a new one every time would be a difference.
	cfg.GUI.APIKey = stored.GUI.APIKey

	folder := cfg.Defaults.Folder.Copy()
	folder.ID = folderID
	folder.Label = folderID
	folder.Path = folderPath
	folder.Type = config.FolderTypeSendReceive
	folder.FSWatcherEnabled = true
	folder.FSWatcherDelayS = 1
	folder.Devices = []config.FolderDeviceConfiguration{{DeviceID: self}}
	for _, peer := range p.Peers {
		device := cfg.Defaults.Device.Copy()
		device.DeviceID = peer.ID
		device.CertName = peer.Owner
		device.Name = peer.Name
		device.Addresses = []string{syncAddress(peer.Addr)}
		cfg.Devices = append(cfg.Devices, device)
		folder.Devices = append(folder.Devices, config.FolderDeviceConfiguration{DeviceID: peer.ID})
	}
	slices.SortFunc(cfg.Devices, func(a, b config.DeviceConfiguration) int { return a.DeviceID.Compare(b.DeviceID) })
	slices.SortFunc(folder.Devices, func(a, b config.FolderDeviceConfiguration) int { return a.DeviceID.Compare(b.DeviceID) })
	cfg.Folders = []config.FolderConfiguration{folder}
	return cfg
}

func syncAddress(addr netip.Addr) string {
	return "tcp://" + netip.AddrPortFrom(addr, Port).String()
}

// peers returns the peers that an earlier policy left in cfg.
func peers(cfg config.Configuration, self DeviceID) []Peer {
	var found []Peer
	for _, device := range cfg.Devices {
		if device.DeviceID == self || len(device.Addresses) == 0 {
			continue
		}
		addr, err := netip.ParseAddrPort(strings.TrimPrefix(device.Addresses[0], "tcp://"))
		if err != nil {
			continue
		}
		found = append(found, Peer{ID: device.DeviceID, Owner: device.CertName, Name: device.Name, Addr: addr.Addr()})
	}
	return found
}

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

// Folder is a directory to sync with the folder of the same name on every peer.
type Folder struct {
	// Name is how the devices recognize the folder, since its directory can differ on each of them.
	Name string
	// Path is the directory on this device.
	Path string

	// marker is a file in the directory, with a random name that no other directory has.
	// It is inside `.stfolder`, which Syncthing never syncs.
	// Syncthing stops the folder while it is missing, and never creates one with such a name.
	// Any other directory at Path would lack files that the database describes, which count as deleted.
	marker string
}

// Peer is a device this one shares its folders with.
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
// Syncthing restarts a folder on every difference to what it runs with, which is why the entries
// are in the order that Syncthing stores them in.
func (p Policy) config(self DeviceID, folders []Folder, stored *config.Configuration) config.Configuration {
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

	members := []config.FolderDeviceConfiguration{{DeviceID: self}}
	for _, peer := range p.Peers {
		device := cfg.Defaults.Device.Copy()
		device.DeviceID = peer.ID
		device.CertName = peer.Owner
		device.Name = peer.Name
		device.Addresses = []string{syncAddress(peer.Addr)}
		cfg.Devices = append(cfg.Devices, device)
		members = append(members, config.FolderDeviceConfiguration{DeviceID: peer.ID})
	}
	slices.SortFunc(cfg.Devices, func(a, b config.DeviceConfiguration) int { return a.DeviceID.Compare(b.DeviceID) })
	slices.SortFunc(members, func(a, b config.FolderDeviceConfiguration) int { return a.DeviceID.Compare(b.DeviceID) })

	// Every folder is shared with every peer, and a peer ignores the ones it does not have.
	for _, folder := range folders {
		shared := cfg.Defaults.Folder.Copy()
		shared.ID = folder.Name
		shared.Label = folder.Name
		shared.Path = folder.Path
		shared.MarkerName = folder.marker
		shared.Type = config.FolderTypeSendReceive
		shared.FSWatcherEnabled = true
		shared.FSWatcherDelayS = 1
		shared.Devices = slices.Clone(members)
		cfg.Folders = append(cfg.Folders, shared)
	}
	slices.SortFunc(cfg.Folders, func(a, b config.FolderConfiguration) int { return strings.Compare(a.ID, b.ID) })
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

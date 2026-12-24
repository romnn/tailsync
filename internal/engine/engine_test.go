package engine

import (
	"bytes"
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/syncthing/syncthing/lib/config"
	"github.com/syncthing/syncthing/lib/protocol"
	"github.com/syncthing/syncthing/lib/syncthing"
)

// oneFolder is a list of only the folder at path.
func oneFolder(path string) []Folder {
	return []Folder{{Name: "tailsync", Path: path}}
}

// open opens an engine with two folders that are not in the order that Syncthing stores them in.
func open(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	folders := []Folder{{Name: "tailsync", Path: filepath.Join(dir, "tailsync")}, {Name: "notes", Path: filepath.Join(dir, "notes")}}
	engine, err := Open(t.TempDir(), folders, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	return engine
}

func peer(name, addr string) Peer {
	return Peer{ID: protocol.NewDeviceID([]byte(name)), Owner: name + "-node", Name: name, Addr: netip.MustParseAddr(addr)}
}

func TestPolicyIsStableAndReplacesPeers(t *testing.T) {
	engine := open(t)
	self := netip.MustParseAddr("100.64.0.1")
	desktop, server := peer("desktop", "100.64.0.2"), peer("server", "fd7a:115c:a1e0::3")
	policy := Policy{Listen: self, Peers: []Peer{desktop, server}}
	if err := engine.Apply(policy); err != nil {
		t.Fatal(err)
	}

	// Syncthing restarts a folder on every difference, so repeating a policy must make none.
	stored := engine.cfg.RawCopy()
	repeated := policy.config(engine.ID, engine.folders, &stored)
	if !reflect.DeepEqual(repeated, stored) {
		t.Errorf("repeating the policy changed the configuration:\n%+v\n%+v", stored, repeated)
	}

	// Both peers share both folders and can be read back.
	for _, folder := range engine.folders {
		stored, _ := engine.cfg.Folder(folder.Name)
		if stored.Path != folder.Path || !stored.SharedWith(desktop.ID) || !stored.SharedWith(server.ID) {
			t.Errorf("the folder %s is stored as %+v", folder.Name, stored)
		}
	}
	got := engine.Peers()
	slices.SortFunc(got, func(a, b Peer) int { return a.Addr.Compare(b.Addr) })
	if want := []Peer{desktop, server}; !reflect.DeepEqual(got, want) {
		t.Errorf("got peers %v, want %v", got, want)
	}

	// A peer that left loses the connection and the folders.
	if err := engine.Apply(Policy{Listen: self, Peers: []Peer{server}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := engine.cfg.Device(desktop.ID); ok {
		t.Error("the removed peer can still connect")
	}
	for _, folder := range engine.cfg.FolderList() {
		if folder.SharedWith(desktop.ID) {
			t.Errorf("the removed peer still has the folder %s", folder.ID)
		}
	}
}

func TestPolicyStaysInsideTheTailnet(t *testing.T) {
	engine := open(t)
	if err := engine.Apply(Policy{Listen: netip.MustParseAddr("100.64.0.1")}); err != nil {
		t.Fatal(err)
	}

	options := engine.cfg.Options()
	if want := []string{"tcp://100.64.0.1:22100"}; !slices.Equal(options.ListenAddresses(), want) {
		t.Errorf("got listen addresses %v, want %v", options.ListenAddresses(), want)
	}
	if engine.cfg.GUI().Enabled || options.GlobalAnnEnabled || options.LocalAnnEnabled ||
		options.RelaysEnabled || options.NATEnabled || options.CREnabled || options.URAccepted > 0 {
		t.Errorf("a service outside the tailnet is on: %+v", options)
	}
}

// These settings would let a peer add devices or folders, or keep changes from arriving.
func TestStoredSettingsCannotWidenThePolicy(t *testing.T) {
	engine := open(t)
	desktop := peer("desktop", "100.64.0.2")
	policy := Policy{Listen: netip.MustParseAddr("100.64.0.1"), Peers: []Peer{desktop}}
	if err := engine.Apply(policy); err != nil {
		t.Fatal(err)
	}
	waiter, err := engine.cfg.Modify(func(cfg *config.Configuration) {
		device, i, _ := cfg.Device(desktop.ID)
		device.Introducer, device.AutoAcceptFolders = true, true
		cfg.Devices[i] = device
		cfg.Defaults.Device.AutoAcceptFolders = true
		cfg.Folders[0].Paused, cfg.Folders[0].IgnoreDelete, cfg.Folders[0].RescanIntervalS = true, true, 0
	})
	if err != nil {
		t.Fatal(err)
	}
	waiter.Wait()

	if err := engine.Apply(policy); err != nil {
		t.Fatal(err)
	}
	device, _ := engine.cfg.Device(desktop.ID)
	folder := engine.cfg.FolderList()[0]
	if device.Introducer || device.AutoAcceptFolders || engine.cfg.DefaultDevice().AutoAcceptFolders {
		t.Errorf("the peer can still add devices or folders: %+v", device)
	}
	if folder.Paused || folder.IgnoreDelete || folder.RescanIntervalS == 0 {
		t.Errorf("the folder still does not follow the peers: %+v", folder)
	}
}

// Read against another directory, the database would take every file that is missing there for a deletion.
// Without its history, a folder would come back with old files that this identity passes off as new ones.
func TestStateDirectoryKeepsItsFolders(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	at := func(name, path string) Folder { return Folder{Name: name, Path: filepath.Join(dir, path)} }
	for _, path := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"link-to-a": "a", "link-to-b": "b", "link-to-new": "new"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		folders []Folder
		opens   bool
	}{
		{[]Folder{at("tailsync", "a")}, true},
		{[]Folder{at("tailsync", "b")}, false},
		{[]Folder{at("tailsync", "link-to-a")}, true},
		{[]Folder{at("tailsync", "link-to-b")}, false},

		// A folder can be added, but not left out, renamed or swapped with another one.
		{[]Folder{at("tailsync", "a"), at("notes", "b")}, true},
		{[]Folder{at("tailsync", "a")}, false},
		{[]Folder{at("tailsync", "a"), at("archive", "b")}, false},
		{[]Folder{at("tailsync", "b"), at("notes", "a")}, false},

		// A folder that is missing, as on a disk that is not mounted, is still the same one.
		{[]Folder{at("tailsync", "a"), at("notes", "b"), at("new", "new")}, true},
		{[]Folder{at("tailsync", "a"), at("notes", "b"), at("new", "link-to-new")}, true},
	} {
		engine, err := Open(state, test.folders, "laptop")
		if (err == nil) != test.opens {
			t.Fatalf("opening %+v: %v, want success: %v", test.folders, err, test.opens)
		}
		if err != nil {
			continue
		}
		if err := engine.Apply(Policy{Listen: netip.MustParseAddr("100.64.0.1")}); err != nil {
			t.Fatal(err)
		}
		if err := engine.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Opened under another name, the identity has to stay recognizable as someone else's.
// A copy on another device, or another account on this one, must find the state unchanged when it goes back.
func TestStateOfAnotherOwnerIsLeftAlone(t *testing.T) {
	state, folders := t.TempDir(), oneFolder(filepath.Join(t.TempDir(), "folder"))
	engine, err := Open(state, folders, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	policy := Policy{Listen: netip.MustParseAddr("100.64.0.1"), Peers: []Peer{peer("desktop", "100.64.0.2")}}
	if err := engine.Apply(policy); err != nil {
		t.Fatal(err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(state, "config.xml")
	before, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Open(state, folders, "server"); !errors.Is(err, ErrOtherOwner) {
		t.Errorf("another owner opened the state directory: %v", err)
	}
	if after, err := os.ReadFile(configFile); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the configuration changed: %v", err)
	}

	// The first start can end after it stored the identity and before it stored the configuration.
	if err := os.Remove(configFile); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(state, folders, "server"); !errors.Is(err, ErrOtherOwner) {
		t.Errorf("another owner replaced an identity without a configuration: %v", err)
	}
	if err := os.WriteFile(configFile, before, 0o600); err != nil {
		t.Fatal(err)
	}

	// Without its key, the state must not get a new identity either, since that would name a new owner.
	keyFile := filepath.Join(state, "key.pem")
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(state, folders, "server"); err == nil {
		t.Error("the state directory got a new owner")
	}
	if _, err := os.Stat(keyFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the key was replaced: %v", err)
	}
}

// Syncthing stores its configuration only seconds after a change, and the process can die before.
func TestFolderIsStoredBeforeTheDatabaseOpens(t *testing.T) {
	engine := open(t)
	if err := engine.Apply(Policy{Listen: netip.MustParseAddr("100.64.0.1")}); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	reached := errors.New("the database would open now")
	engine.start = func() (*syncthing.App, error) {
		stored, _ = os.ReadFile(engine.cfg.ConfigPath())
		return nil, reached
	}
	if err := engine.Start(); !errors.Is(err, reached) {
		t.Fatal(err)
	}
	for _, folder := range engine.folders {
		if !bytes.Contains(stored, []byte(folder.Path)) {
			t.Errorf("the stored configuration does not name the folder %s:\n%s", folder.Name, stored)
		}
	}
}

func TestFoldersMustNotContainEachOther(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "old", "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		first, second string
		refused       bool
	}{
		{"old", "new", false},
		{"new", "new-too", false},
		{"old", "old", true},
		{"old", "link", true},
		{"old/inside", "old", true},
		{"link/inside", "old", true},
		// Directories that do not exist yet
		{"new", "new", true},
		{"new", "new/inside", true},
		{"new/inside", "new", true},
		{"new", "NEW", true},
	} {
		engine, err := Open(t.TempDir(), []Folder{
			{Name: "first", Path: filepath.Join(dir, test.first)},
			{Name: "second", Path: filepath.Join(dir, test.second)},
		}, "laptop")
		if (err != nil) != test.refused {
			t.Errorf("opening %s and %s: %v, want refused: %v", test.first, test.second, err, test.refused)
		}
		if err == nil {
			if err := engine.Close(); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestStateAndFolderMustNotContainEachOther(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("link/state/missing", filepath.Join(dir, "dangling-in-state")); err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(dir, "STATE"))
	ignoresCase := err == nil
	for _, test := range []struct {
		folder  string
		refused bool
	}{
		{"folder", false},
		{"state-folder", false},
		{"..folder", false},
		{"state", true},
		{"state/folder", true},
		{".", true},
		{"link", true},
		{"link/state/missing/folder", true},
		{"dangling", false},
		{"dangling/folder", false},
		{"dangling-in-state", true},
		{"dangling-in-state/folder", true},
		{"STATE/folder", ignoresCase},
	} {
		engine, err := Open(filepath.Join(dir, "state"), oneFolder(filepath.Join(dir, test.folder)), "laptop")
		if (err != nil) != test.refused {
			t.Errorf("opening with the folder %s: %v, want refused: %v", test.folder, err, test.refused)
		}
		if err == nil {
			if err := engine.Close(); err != nil {
				t.Error(err)
			}
		}
	}
}

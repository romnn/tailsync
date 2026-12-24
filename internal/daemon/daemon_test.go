package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/romnn/tailsync/internal/tailnet/tailnettest"
)

const optionsVariable = "TAILSYNC_TEST_OPTIONS"

// TestMain turns the test binary into a daemon when a test starts it as one.
// Syncthing allows one instance per process, so every device needs its own.
func TestMain(m *testing.M) {
	encoded := os.Getenv(optionsVariable)
	if encoded == "" {
		os.Exit(m.Run())
	}
	if err := runDevice(encoded); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runDevice(encoded string) error {
	var options Options
	if err := json.Unmarshal([]byte(encoded), &options); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	return Run(ctx, options)
}

// fakeTailnet connects devices whose addresses are loopback addresses.
type fakeTailnet struct {
	mutex   sync.Mutex
	devices map[netip.Addr]ipnstate.PeerStatus
	// disowned holds the devices that one device sees as another user's.
	disowned map[netip.Addr]netip.Addr
	// moved holds the devices that see themselves in another account, which no other device notices.
	moved map[netip.Addr]bool
}

func newFakeTailnet() *fakeTailnet {
	return &fakeTailnet{
		devices:  make(map[netip.Addr]ipnstate.PeerStatus),
		disowned: make(map[netip.Addr]netip.Addr),
		moved:    make(map[netip.Addr]bool),
	}
}

func (n *fakeTailnet) status(viewer netip.Addr) *ipnstate.Status {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	self := n.devices[viewer]
	if n.moved[viewer] {
		self.ID += "-in-another-account"
	}
	status := &ipnstate.Status{
		BackendState: "Running",
		TailscaleIPs: self.TailscaleIPs,
		Self:         &self,
		Peer:         make(map[key.NodePublic]*ipnstate.PeerStatus),
	}
	for addr, peer := range n.devices {
		if n.disowned[viewer] == addr {
			peer.UserID++
		}
		if addr != viewer {
			status.Peer[peer.PublicKey] = &peer
		}
	}
	return status
}

// add makes addr a device of user 1.
func (n *fakeTailnet) add(addr netip.Addr) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	n.devices[addr] = ipnstate.PeerStatus{
		ID:           tailcfg.StableNodeID("node-" + addr.String()),
		HostName:     "device-" + addr.String(),
		PublicKey:    key.NewNode().Public(),
		UserID:       1,
		OS:           "linux",
		TailscaleIPs: []netip.Addr{addr},
		Online:       true,
	}
}

// disown makes viewer see peer as another user's device, while peer still sees viewer as its own.
func (n *fakeTailnet) disown(viewer, peer netip.Addr) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	n.disowned[viewer] = peer
}

// move logs addr in to another account, or back in to the first one.
func (n *fakeTailnet) move(addr netip.Addr, away bool) {
	n.mutex.Lock()
	defer n.mutex.Unlock()
	n.moved[addr] = away
}

type device struct {
	t       *testing.T
	addr    netip.Addr
	options Options
	process *exec.Cmd
	output  *bytes.Buffer
}

// join adds a device to the tailnet and starts tailsync on it.
func (n *fakeTailnet) join(t *testing.T, addr string) *device {
	t.Helper()
	// The test's own temporary directory can be too long for a socket path on macOS.
	dir, err := os.MkdirTemp("/tmp", "tailsync-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	parsed := netip.MustParseAddr(addr)
	n.add(parsed)
	socket := filepath.Join(dir, "tailscale.sock")
	tailnettest.Serve(t, socket, func() *ipnstate.Status { return n.status(parsed) })
	d := &device{t: t, addr: parsed, options: Options{
		StateDir:        filepath.Join(dir, "state"),
		Folder:          filepath.Join(dir, "folder"),
		TailscaleSocket: socket,
		Interval:        200 * time.Millisecond,
	}}
	d.start()
	return d
}

func (d *device) start() {
	d.t.Helper()
	encoded, err := json.Marshal(d.options)
	if err != nil {
		d.t.Fatal(err)
	}
	output := &bytes.Buffer{}
	process := exec.Command(os.Args[0])
	process.Env = append(os.Environ(), optionsVariable+"="+string(encoded))
	process.Stdout, process.Stderr = output, output
	if err := process.Start(); err != nil {
		d.t.Fatal(err)
	}
	d.process, d.output = process, output
	d.t.Cleanup(func() {
		if process.ProcessState == nil {
			_ = process.Process.Kill()
			_ = process.Wait()
		}
		if d.t.Failed() {
			d.t.Logf("output of %s:\n%s", d.options.StateDir, output)
		}
	})
}

func (d *device) signal(signal syscall.Signal) error {
	d.t.Helper()
	if err := d.process.Process.Signal(signal); err != nil {
		d.t.Fatal(err)
	}
	return d.process.Wait()
}

func (d *device) write(name, content string) {
	d.t.Helper()
	if err := os.WriteFile(filepath.Join(d.options.Folder, name), []byte(content), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// files returns the content of every synced file by name.
func (d *device) files() map[string]string {
	files := make(map[string]string)
	_ = filepath.WalkDir(d.options.Folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // Files come and go while the engine works.
		}
		if entry.Name() == ".stfolder" {
			return fs.SkipDir
		}
		if !entry.IsDir() && !strings.HasPrefix(entry.Name(), ".syncthing.") {
			content, _ := os.ReadFile(path)
			files[entry.Name()] = string(content)
		}
		return nil
	})
	return files
}

func (d *device) status() string {
	var output bytes.Buffer
	if err := PrintStatus(&output, d.options.StateDir); err != nil {
		return err.Error()
	}
	return output.String()
}

// stateOf returns what the status of d says about peer, or nothing if it does not list peer.
func (d *device) stateOf(peer *device) string {
	for line := range strings.Lines(d.status()) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[1] == peer.addr.String() {
			return strings.Join(fields[2:], " ")
		}
	}
	return ""
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func inSync(devices ...*device) func() bool {
	return func() bool {
		for _, d := range devices {
			if strings.Count(d.status(), "up to date") != len(devices) {
				return false
			}
		}
		return true
	}
}

func TestDevicesSyncAndCatchUp(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.2"), network.join(t, "127.0.0.3")
	eventually(t, "the devices pair", inSync(laptop, desktop))

	// A file travels in either direction.
	laptop.write("shot.png", "pixels")
	desktop.write("notes.txt", "draft")
	want := map[string]string{"shot.png": "pixels", "notes.txt": "draft"}
	for _, d := range []*device{laptop, desktop} {
		eventually(t, "both files arrive", func() bool { return maps.Equal(d.files(), want) })
	}
	eventually(t, "both devices settle", inSync(laptop, desktop))

	// The desktop crashes, and both sides change files without it running.
	if err := desktop.signal(syscall.SIGKILL); err == nil {
		t.Fatal("the killed daemon reported success")
	}
	laptop.write("new.txt", "from the laptop")
	laptop.write("notes.txt", "laptop version")
	desktop.write("offline.txt", "from the desktop")
	desktop.write("notes.txt", "desktop version, longer")
	if err := os.Remove(filepath.Join(laptop.options.Folder, "shot.png")); err != nil {
		t.Fatal(err)
	}
	desktop.start()

	// Everything catches up, and the concurrent edit leaves the losing version as a conflict copy.
	eventually(t, "the devices converge", func() bool {
		files := laptop.files()
		return len(files) == 4 && maps.Equal(files, desktop.files())
	})
	files := laptop.files()
	if files["new.txt"] != "from the laptop" || files["offline.txt"] != "from the desktop" {
		t.Errorf("a change is missing: %v", files)
	}
	delete(files, "new.txt")
	delete(files, "offline.txt")
	versions := slices.Sorted(maps.Values(files))
	if !slices.Equal(versions, []string{"desktop version, longer", "laptop version"}) {
		t.Errorf("a version of the concurrent edit is lost: %v", files)
	}

	// A termination request ends the daemon cleanly.
	if err := laptop.signal(syscall.SIGTERM); err != nil {
		t.Errorf("the daemon failed on SIGTERM: %v", err)
	}
}

func TestDeviceThatLeavesTheUserGetsNothingNew(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop, server := network.join(t, "127.0.0.4"), network.join(t, "127.0.0.5"), network.join(t, "127.0.0.10")
	eventually(t, "the devices pair", inSync(laptop, desktop, server))
	laptop.write("before.txt", "shared")
	eventually(t, "the file arrives", func() bool { return desktop.files()["before.txt"] == "shared" })

	// The laptop and the server learn that the desktop now belongs to someone else.
	// The desktop keeps trying to sync, so nothing but their refusal protects the new file.
	network.disown(laptop.addr, desktop.addr)
	network.disown(server.addr, desktop.addr)
	eventually(t, "the desktop loses its connections", func() bool {
		return desktop.stateOf(laptop) == "connecting" && desktop.stateOf(server) == "connecting"
	})
	laptop.write("after.txt", "private")
	eventually(t, "the server receives the new file", func() bool { return server.files()["after.txt"] == "private" })

	if want := map[string]string{"before.txt": "shared"}; !maps.Equal(desktop.files(), want) {
		t.Errorf("got %v, want %v", desktop.files(), want)
	}
}

func TestAnotherTailscaleAccountDoesNotGetTheFolder(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop, server := network.join(t, "127.0.0.8"), network.join(t, "127.0.0.9"), network.join(t, "127.0.0.11")
	eventually(t, "the devices pair", inSync(laptop, desktop, server))

	// Only the laptop learns that it is in another account.
	// The others keep trying to sync with it, so nothing but its own refusal protects the folder.
	network.move(laptop.addr, true)
	eventually(t, "the laptop notices the account", func() bool {
		return strings.Contains(laptop.status(), "belongs to another Tailscale device or account")
	})
	eventually(t, "the others lose the laptop", func() bool {
		return desktop.stateOf(laptop) == "connecting" && server.stateOf(laptop) == "connecting"
	})

	// No device may receive the laptop's file, so a file between the other two shows that enough time passed.
	laptop.write("shot.png", "pixels")
	desktop.write("notes.txt", "draft")
	eventually(t, "the other devices still sync", func() bool { return server.files()["notes.txt"] == "draft" })
	for _, d := range []*device{desktop, server} {
		if _, received := d.files()["shot.png"]; received {
			t.Errorf("%s received the laptop's file", d.addr)
		}
	}
	if _, received := laptop.files()["notes.txt"]; received {
		t.Error("the laptop received a file")
	}

	// Back in the first account, it catches up without any help.
	network.move(laptop.addr, false)
	want := map[string]string{"shot.png": "pixels", "notes.txt": "draft"}
	for _, d := range []*device{laptop, desktop, server} {
		eventually(t, "both files arrive", func() bool { return maps.Equal(d.files(), want) })
	}
}

// runWithoutTailscale starts a daemon in this process, which never gets as far as opening an engine.
func runWithoutTailscale(t *testing.T) Options {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tailsync-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	options := Options{
		StateDir:        filepath.Join(dir, "state"),
		Folder:          filepath.Join(dir, "folder"),
		TailscaleSocket: filepath.Join(dir, "missing.sock"),
		Interval:        50 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, options) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	return options
}

// A state directory that is copied before Tailscale answered must not hold an identity that both devices would use.
func TestNoIdentityExistsBeforeTailscaleAnswers(t *testing.T) {
	t.Parallel()
	options := runWithoutTailscale(t)
	var status bytes.Buffer
	eventually(t, "the daemon reports that Tailscale is missing", func() bool {
		status.Reset()
		return PrintStatus(&status, options.StateDir) == nil && strings.Contains(status.String(), "missing.sock")
	})

	entries, err := os.ReadDir(options.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"status.sock", "syncthing.lock"}; !slices.Equal(names, want) {
		t.Errorf("the state directory holds %v, want %v", names, want)
	}
}

func TestStateDirectoryBelongsToOneDaemon(t *testing.T) {
	t.Parallel()
	options := runWithoutTailscale(t)
	eventually(t, "the daemon serves its status", func() bool { return PrintStatus(io.Discard, options.StateDir) == nil })

	if err := Run(t.Context(), options); err == nil || !strings.Contains(err.Error(), "another tailsync") {
		t.Errorf("a second daemon used the same state directory: %v", err)
	}
	if err := PrintStatus(io.Discard, options.StateDir); err != nil {
		t.Errorf("the second daemon took the status socket of the first: %v", err)
	}
}

// A folder can vanish without anyone deleting its files, such as when its disk is not mounted.
func TestVanishedFolderDeletesNothingElsewhere(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.6"), network.join(t, "127.0.0.7")
	eventually(t, "the devices pair", inSync(laptop, desktop))
	laptop.write("shot.png", "pixels")
	eventually(t, "the file arrives", func() bool { return desktop.files()["shot.png"] == "pixels" })
	eventually(t, "both devices settle", inSync(laptop, desktop))

	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(desktop.options.Folder, desktop.options.Folder+"-unmounted"); err != nil {
		t.Fatal(err)
	}
	desktop.start()

	// The desktop reports the problem instead of an empty folder.
	eventually(t, "the desktop stops the folder", func() bool { return strings.Contains(desktop.status(), "stopped: ") })
	time.Sleep(2 * time.Second)
	if want := map[string]string{"shot.png": "pixels"}; !maps.Equal(laptop.files(), want) {
		t.Errorf("got %v, want %v", laptop.files(), want)
	}
	if _, err := os.Stat(desktop.options.Folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder came back: %v", err)
	}
}

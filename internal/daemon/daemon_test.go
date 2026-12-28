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

	"github.com/romnn/tailsync/internal/engine"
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

// join adds a device to the tailnet and starts tailsync on it, with a folder for each name.
func (n *fakeTailnet) join(t *testing.T, addr string, names ...string) *device {
	t.Helper()
	dir := tailnettest.SocketDir(t)

	parsed := netip.MustParseAddr(addr)
	n.add(parsed)
	socket := filepath.Join(dir, "tailscale.sock")
	tailnettest.Serve(t, socket, func() *ipnstate.Status { return n.status(parsed) })
	d := &device{t: t, addr: parsed, options: Options{
		StateDir:        filepath.Join(dir, "state"),
		TailscaleSocket: socket,
		Interval:        200 * time.Millisecond,
	}}
	for _, name := range names {
		d.options.Folders = append(d.options.Folders, engine.Folder{Name: name, Path: filepath.Join(dir, name)})
	}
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

// write creates or replaces a file in the device's first folder.
func (d *device) write(name, content string) {
	d.t.Helper()
	writeIn(d.t, d.options.Folders[0].Path, name, content)
}

func writeIn(t *testing.T, folder, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// files returns the content of every file in the device's first folder by name.
func (d *device) files() map[string]string {
	return filesIn(d.options.Folders[0].Path)
}

func filesIn(folder string) map[string]string {
	files := make(map[string]string)
	_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // Files come and go while the engine works.
		}
		if entry.Name() == ".stfolder" {
			return fs.SkipDir
		}
		if !entry.IsDir() && entry.Name() != ".stignore" && !strings.HasPrefix(entry.Name(), ".syncthing.") {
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

// stateOf returns what the status of d says about a folder on peer, or nothing if it does not list that.
// The folder is `-` while the devices are not connected.
func (d *device) stateOf(peer *device, folder string) string {
	for line := range strings.Lines(d.status()) {
		if fields := strings.Fields(line); len(fields) > 3 && fields[1] == peer.addr.String() && fields[2] == folder {
			return strings.Join(fields[3:], " ")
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

// inSync reports whether all devices have all their folders in common, and the same files in them.
func inSync(devices ...*device) func() bool {
	return func() bool {
		for _, d := range devices {
			if strings.Count(d.status(), "up to date") != len(devices)*len(d.options.Folders) {
				return false
			}
		}
		return true
	}
}

func TestDevicesSyncAndCatchUp(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.2", "tailsync"), network.join(t, "127.0.0.3", "tailsync")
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
	if err := os.Remove(filepath.Join(laptop.options.Folders[0].Path, "shot.png")); err != nil {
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

func TestFinderFilesStayOnTheirDevice(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.19", "tailsync"), network.join(t, "127.0.0.20", "tailsync")
	eventually(t, "the devices pair", inSync(laptop, desktop))

	// Both devices open the same directory in Finder.
	album := filepath.Join(laptop.options.Folders[0].Path, "album")
	if err := os.Mkdir(album, 0o700); err != nil {
		t.Fatal(err)
	}
	writeIn(t, album, ".DS_Store", "laptop window")
	writeIn(t, album, "shot.png", "pixels")
	eventually(t, "the picture arrives", func() bool { return desktop.files()["shot.png"] == "pixels" })
	copied := filepath.Join(desktop.options.Folders[0].Path, "album")
	writeIn(t, copied, ".DS_Store", "desktop window")
	writeIn(t, copied, "notes.txt", "done")
	eventually(t, "the notes arrive", func() bool { return laptop.files()["notes.txt"] == "done" })
	eventually(t, "both devices settle", inSync(laptop, desktop))

	// Each device keeps its own file, without a conflict copy of the other one.
	for d, window := range map[*device]string{laptop: "laptop window", desktop: "desktop window"} {
		want := map[string]string{"shot.png": "pixels", "notes.txt": "done", ".DS_Store": window}
		if files := d.files(); !maps.Equal(files, want) {
			t.Errorf("got %v, want %v", files, want)
		}
	}

	// The laptop's own file does not keep a directory alive that the desktop deleted.
	if err := os.RemoveAll(copied); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the directory disappears", func() bool {
		_, err := os.Stat(album)
		return errors.Is(err, fs.ErrNotExist)
	})
}

func TestDeviceThatLeavesTheUserGetsNothingNew(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.4", "tailsync"), network.join(t, "127.0.0.5", "tailsync")
	server := network.join(t, "127.0.0.10", "tailsync")
	eventually(t, "the devices pair", inSync(laptop, desktop, server))
	laptop.write("before.txt", "shared")
	eventually(t, "the file arrives", func() bool { return desktop.files()["before.txt"] == "shared" })

	// The laptop and the server learn that the desktop now belongs to someone else.
	// The desktop keeps trying to sync, so nothing but their refusal protects the new file.
	network.disown(laptop.addr, desktop.addr)
	network.disown(server.addr, desktop.addr)
	eventually(t, "the desktop loses its connections", func() bool {
		return desktop.stateOf(laptop, "-") == "connecting" && desktop.stateOf(server, "-") == "connecting"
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
	laptop, desktop := network.join(t, "127.0.0.8", "tailsync"), network.join(t, "127.0.0.9", "tailsync")
	server := network.join(t, "127.0.0.11", "tailsync")
	eventually(t, "the devices pair", inSync(laptop, desktop, server))

	// Only the laptop learns that it is in another account.
	// The others keep trying to sync with it, so nothing but its own refusal protects the folder.
	network.move(laptop.addr, true)
	eventually(t, "the laptop notices the account", func() bool {
		return strings.Contains(laptop.status(), "belongs to another Tailscale device or account")
	})
	eventually(t, "the others lose the laptop", func() bool {
		return desktop.stateOf(laptop, "-") == "connecting" && server.stateOf(laptop, "-") == "connecting"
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
	dir := tailnettest.SocketDir(t)
	options := Options{
		StateDir:        filepath.Join(dir, "state"),
		Folders:         []engine.Folder{{Name: "tailsync", Path: filepath.Join(dir, "tailsync")}},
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
	names := []string{"tailsync", "notes", "empty"}
	laptop, desktop := network.join(t, "127.0.0.6", names...), network.join(t, "127.0.0.7", names...)
	eventually(t, "the devices pair", inSync(laptop, desktop))
	laptop.write("shot.png", "pixels")
	eventually(t, "the file arrives", func() bool { return desktop.files()["shot.png"] == "pixels" })
	eventually(t, "both devices settle", inSync(laptop, desktop))

	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	folder, empty := desktop.options.Folders[0].Path, desktop.options.Folders[2].Path
	for _, path := range []string{folder, empty} {
		if err := os.Rename(path, path+"-unmounted"); err != nil {
			t.Fatal(err)
		}
	}
	desktop.start()

	// The desktop reports the problem instead of an empty folder, and also for a folder that never held a file.
	eventually(t, "the desktop stops both folders", func() bool { return strings.Count(desktop.status(), "stopped: ") == 2 })
	writeIn(t, laptop.options.Folders[2].Path, "first.txt", "hello")
	// The other folder keeps syncing, which also gives a deletion the time to arrive.
	writeIn(t, laptop.options.Folders[1].Path, "todo.txt", "buy milk")
	eventually(t, "the other folder syncs", func() bool {
		return filesIn(desktop.options.Folders[1].Path)["todo.txt"] == "buy milk"
	})
	time.Sleep(2 * time.Second)
	if want := map[string]string{"shot.png": "pixels"}; !maps.Equal(laptop.files(), want) {
		t.Errorf("got %v, want %v", laptop.files(), want)
	}
	if _, err := os.Stat(folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder came back: %v", err)
	}

	// Once the disk is back, the folders continue where they were.
	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{folder, empty} {
		// This fails if a file arrived in the place of the folder.
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Error(err)
		}
		if err := os.Rename(path+"-unmounted", path); err != nil {
			t.Fatal(err)
		}
	}
	desktop.start()
	first := map[string]string{"first.txt": "hello"}
	eventually(t, "the file arrives in the empty folder", func() bool { return maps.Equal(filesIn(empty), first) })
	eventually(t, "both devices settle again", inSync(laptop, desktop))
	if got := filesIn(laptop.options.Folders[2].Path); !maps.Equal(got, first) {
		t.Errorf("got %v, want %v", got, first)
	}
}

// A reset while the disk of a folder is not mounted leaves two directories at the same path, and the disk hides one of them.
func TestDirectoryFromBeforeAResetDeletesNothing(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.15", "tailsync"), network.join(t, "127.0.0.16", "tailsync")
	eventually(t, "the devices pair", inSync(laptop, desktop))
	laptop.write("first.txt", "on the disk")
	eventually(t, "the file arrives", func() bool { return desktop.files()["first.txt"] == "on the disk" })
	eventually(t, "both devices settle", inSync(laptop, desktop))

	// Without the disk, the desktop is reset and gets everything again, in a new directory below the mount point.
	folder := desktop.options.Folders[0].Path
	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(folder, folder+"-unmounted"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(desktop.options.StateDir); err != nil {
		t.Fatal(err)
	}
	laptop.write("second.txt", "below the mount point")
	desktop.start()
	want := map[string]string{"first.txt": "on the disk", "second.txt": "below the mount point"}
	eventually(t, "both files arrive", func() bool { return maps.Equal(desktop.files(), want) })
	eventually(t, "both devices settle again", inSync(laptop, desktop))

	// The disk is back, and its directory lacks the second file.
	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(folder, folder+"-hidden"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(folder+"-unmounted", folder); err != nil {
		t.Fatal(err)
	}
	desktop.start()
	eventually(t, "the desktop stops the folder", func() bool { return strings.Contains(desktop.status(), "stopped: folder marker missing") })
	if !maps.Equal(laptop.files(), want) {
		t.Errorf("got %v, want %v", laptop.files(), want)
	}
}

// A disk is often mounted only after the service has started.
func TestStoppedFolderContinuesOnceItsDirectoryIsBack(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.17", "tailsync"), network.join(t, "127.0.0.18", "tailsync")
	eventually(t, "the devices pair", inSync(laptop, desktop))
	laptop.write("before.txt", "shared")
	eventually(t, "the file arrives", func() bool { return desktop.files()["before.txt"] == "shared" })
	eventually(t, "both devices settle", inSync(laptop, desktop))

	folder := desktop.options.Folders[0].Path
	if err := desktop.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(folder, folder+"-unmounted"); err != nil {
		t.Fatal(err)
	}
	desktop.start()
	eventually(t, "the desktop stops the folder", func() bool { return strings.Contains(desktop.status(), "stopped: folder path missing") })
	laptop.write("missed.txt", "from the laptop")
	eventually(t, "the desktop learns of the new file", func() bool { return strings.HasPrefix(laptop.stateOf(desktop, "tailsync"), "receiving") })

	// Syncthing receives a change after a second, and that attempt has to fail before the directory is back.
	// From then on, nothing gives the desktop a reason to look for it again.
	time.Sleep(3 * time.Second)
	if err := os.Rename(folder+"-unmounted", folder); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"before.txt": "shared", "missed.txt": "from the laptop"}
	eventually(t, "the missed file arrives", func() bool { return maps.Equal(desktop.files(), want) })

	// The desktop also notices new files again.
	desktop.write("after.txt", "from the desktop")
	eventually(t, "the desktop's file arrives", func() bool { return laptop.files()["after.txt"] == "from the desktop" })
}

func TestEveryDeviceChoosesItsFolders(t *testing.T) {
	t.Parallel()
	network := newFakeTailnet()
	laptop, desktop := network.join(t, "127.0.0.12", "tailsync", "notes"), network.join(t, "127.0.0.13", "notes", "tailsync")
	server := network.join(t, "127.0.0.14", "tailsync")
	eventually(t, "every device gets its folders", func() bool {
		return laptop.stateOf(desktop, "tailsync") == "up to date" && laptop.stateOf(desktop, "notes") == "up to date" &&
			laptop.stateOf(server, "tailsync") == "up to date" && laptop.stateOf(server, "notes") == "does not sync this folder"
	})

	// Each file reaches the folder of the same name, and no other one.
	laptop.write("shot.png", "pixels")
	writeIn(t, laptop.options.Folders[1].Path, "todo.txt", "buy milk")
	shots, notes := map[string]string{"shot.png": "pixels"}, map[string]string{"todo.txt": "buy milk"}
	eventually(t, "the files arrive", func() bool {
		return maps.Equal(filesIn(desktop.options.Folders[1].Path), shots) &&
			maps.Equal(filesIn(desktop.options.Folders[0].Path), notes) && maps.Equal(server.files(), shots)
	})

	// The server starts to sync the notes as well.
	if err := server.signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	added := filepath.Join(filepath.Dir(server.options.StateDir), "added")
	server.options.Folders = append(server.options.Folders, engine.Folder{Name: "notes", Path: added})
	server.start()
	eventually(t, "the server receives the notes", func() bool { return maps.Equal(filesIn(added), notes) })
}

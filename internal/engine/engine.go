// Package engine runs Syncthing inside this process and keeps folders in sync with given peers.
package engine

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/syncthing/syncthing/lib/build"
	"github.com/syncthing/syncthing/lib/config"
	"github.com/syncthing/syncthing/lib/events"
	"github.com/syncthing/syncthing/lib/locations"
	"github.com/syncthing/syncthing/lib/protocol"
	"github.com/syncthing/syncthing/lib/svcutil"
	"github.com/syncthing/syncthing/lib/syncthing"
	"github.com/syncthing/syncthing/lib/tlsutil"
	"github.com/thejerf/suture/v4"
)

const (
	// The release that go.mod pins by its commit.
	syncthingVersion = "v2.2.0"

	// Syncthing remembers deleted files forever.
	// A device that returns after that memory expired would bring them back.
	deleteRetention = 0

	// The default of `syncthing serve`.
	maintenanceInterval = 8 * time.Hour

	// The time between two looks for the missing directory of a folder.
	retryInterval = 15 * time.Second

	// The lifetime that Syncthing gives its own certificates.
	certificateLifetimeDays = 20 * 365

	// The database keeps the marker of every folder under this key and the folder's name.
	markerKey = "tailsync/marker/"

	// Finder writes a `.DS_Store` with the window's layout into every directory that it shows.
	// `(?d)` lets Syncthing delete a directory that still has one.
	// That would include everything in a directory of that name, which the first pattern keeps.
	ignorePatterns = ".DS_Store/**\n(?d).DS_Store\n"
)

// ErrOtherOwner reports a state directory whose identity was made out to someone else.
var ErrOtherOwner = errors.New("the state directory belongs to another Tailscale device or account")

// DeviceID identifies a device to Syncthing by the hash of its certificate.
type DeviceID = protocol.DeviceID

// Engine is the Syncthing in this process.
// Syncthing keeps its file locations in global variables, so a process has at most one.
type Engine struct {
	// ID identifies this device to its peers.
	ID DeviceID
	// Owner is the name that the identity is made out to.
	Owner string

	folders []Folder
	cfg     config.Wrapper
	start   func() (*syncthing.App, error)
	app     atomic.Pointer[syncthing.App]
	stopped chan error

	stopConfig    context.CancelFunc
	configStopped <-chan error
}

// Open loads the identity and configuration in stateDir, which exists and is used by this process alone.
// It opens no connection; that begins with Start.
//
// A new state directory gets an identity that is made out to owner.
// The name is part of the certificate, so there is never an identity without an owner, and the
// peers see the same name.
// With any other owner, Open changes nothing and returns ErrOtherOwner.
//
// The folders have distinct names.
// Open refuses a state directory that had another folder, or one of these in another directory.
func Open(stateDir string, folders []Folder, owner string) (*Engine, error) {
	stateDir, err := resolve(stateDir)
	if err != nil {
		return nil, fmt.Errorf("find the state directory: %w", err)
	}
	folders, err = separate(stateDir, folders)
	if err != nil {
		return nil, err
	}

	for _, dir := range []locations.BaseDirEnum{locations.ConfigBaseDir, locations.DataBaseDir} {
		if err := locations.SetBaseDir(dir, stateDir); err != nil {
			return nil, err
		}
	}
	build.Version = syncthingVersion
	build.LongVersion = build.LongVersionFor("syncthing")

	certFile, keyFile := locations.Get(locations.CertFile), locations.Get(locations.KeyFile)
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	// A state directory in use never gets a new identity, because that would change its owner.
	if _, unused := os.Stat(locations.Get(locations.ConfigFile)); err != nil && errors.Is(unused, fs.ErrNotExist) {
		certificate, err = tlsutil.NewCertificate(certFile, keyFile, owner, certificateLifetimeDays, false)
	}
	if err != nil {
		return nil, fmt.Errorf("load the identity: %w", err)
	}
	if certificate.Leaf.Subject.CommonName != owner {
		return nil, ErrOtherOwner
	}

	// Syncthing needs its event logger and configuration before it starts and until it has stopped.
	ctx, cancel := context.WithCancel(context.Background())
	services := suture.New("config", svcutil.SpecWithDebugLogger())
	configStopped := services.ServeBackground(ctx)
	eventLogger := events.NewLogger()
	services.Add(eventLogger)
	cfg, err := syncthing.LoadConfigAtStartup(locations.Get(locations.ConfigFile), certificate, eventLogger, false, true)
	if err != nil {
		cancel()
		return nil, err
	}
	// The database describes the files in these directories, as this identity knows them.
	// Read against another directory, it would take every missing file for a deletion.
	// Without it, the same identity would pass off an old copy of a file as its newest version.
	for _, stored := range cfg.FolderList() {
		if !slices.Contains(folders, Folder{Name: stored.ID, Path: stored.Path}) {
			cancel()
			return nil, fmt.Errorf("the state directory %s belongs to the folder %s at %s, which is not among the given ones",
				stateDir, stored.ID, stored.Path)
		}
	}
	if err := mark(folders, cfg); err != nil {
		cancel()
		return nil, err
	}
	services.Add(cfg)

	return &Engine{
		ID:      protocol.NewDeviceID(certificate.Certificate[0]),
		Owner:   owner,
		folders: folders,
		cfg:     cfg,
		start: func() (*syncthing.App, error) {
			database, err := syncthing.OpenDatabase(locations.Get(locations.Database), deleteRetention)
			if err != nil {
				return nil, fmt.Errorf("open the database: %w", err)
			}
			app, err := syncthing.New(cfg, database, eventLogger, certificate, syncthing.Options{
				NoUpgrade:             true,
				DBMaintenanceInterval: maintenanceInterval,
			})
			if err != nil {
				return nil, err
			}
			return app, app.Start()
		},
		stopped:       make(chan error, 1),
		stopConfig:    cancel,
		configStopped: configStopped,
	}, nil
}

// mark gives every folder the marker that the database has for it, and creates the folders that are new.
func mark(folders []Folder, cfg config.Wrapper) error {
	database, err := syncthing.OpenDatabase(locations.Get(locations.Database), deleteRetention)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer database.Close()
	described, err := database.ListFolders()
	if err != nil {
		return fmt.Errorf("list the folders in the database: %w", err)
	}

	for i := range folders {
		folder := &folders[i]
		marker, err := database.GetKV(markerKey + folder.Name)
		if err == nil {
			folder.marker = string(marker)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("find the marker of the folder %s: %w", folder.Name, err)
		}
		folder.marker = filepath.Join(config.DefaultMarkerName, rand.Text())
		// Only a folder that neither the configuration nor the database names is new.
		// Any other one lost its marker with the database, or is from v0.1.0, which had no such markers.
		// Nothing says that the directory at its path is still the right one, so the folder stays stopped.
		if _, known := cfg.Folder(folder.Name); known || slices.Contains(described, folder.Name) {
			continue
		}
		if err := create(*folder); err != nil {
			return fmt.Errorf("create the folder %s: %w", folder.Name, err)
		}
	}
	// The markers count once all folders exist, so an attempt that failed leaves nothing behind that a later one trusts.
	for _, folder := range folders {
		if err := database.PutKV(markerKey+folder.Name, []byte(folder.marker)); err != nil {
			return fmt.Errorf("store the marker of the folder %s: %w", folder.Name, err)
		}
	}
	return nil
}

// create makes the folder's directory, unless it exists, and the marker in it.
// It also lists what Syncthing leaves out, unless the user already did.
func create(folder Folder) error {
	marker := filepath.Join(folder.Path, folder.marker)
	if err := os.MkdirAll(filepath.Dir(marker), 0o777); err != nil { //nolint:gosec // The user's umask decides, as for any new directory.
		return err
	}
	ignores, err := os.OpenFile(filepath.Join(folder.Path, ".stignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = ignores.WriteString(ignorePatterns)
		err = errors.Join(err, ignores.Close())
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		slog.Warn("Finder's .DS_Store files will be synced", "folder", folder.Name, "error", err)
	}
	// Cleanup tools remove empty files.
	return os.WriteFile(marker, []byte("Do not delete this file. tailsync stops the folder without it.\n"), 0o600)
}

// Apply makes the engine follow the policy and returns once it does.
func (e *Engine) Apply(policy Policy) error {
	waiter, err := e.cfg.Modify(func(cfg *config.Configuration) {
		*cfg = policy.config(e.ID, e.folders, cfg)
	})
	if err != nil {
		return fmt.Errorf("configure Syncthing: %w", err)
	}
	waiter.Wait()
	return nil
}

// Peers returns the peers of the last applied policy, which outlives a restart.
func (e *Engine) Peers() []Peer {
	return peers(e.cfg.RawCopy(), e.ID)
}

// Start begins to sync under the applied policy.
// It does nothing if the engine is already running.
func (e *Engine) Start() error {
	if e.app.Load() != nil {
		return nil
	}
	// The configuration names the folders, and Syncthing stores it only seconds after a change.
	// Stored here, it names a folder before the database describes it, however soon the process dies.
	if err := e.cfg.Save(); err != nil {
		return fmt.Errorf("store the configuration: %w", err)
	}
	app, err := e.start()
	if err != nil {
		return fmt.Errorf("start Syncthing: %w", err)
	}
	e.app.Store(app)
	for _, folder := range e.cfg.FolderList() {
		go retry(app.Internals, folder)
	}
	go func() {
		app.Wait()
		e.stopped <- app.Error()
	}()
	return nil
}

// retry makes a stopped folder continue soon after its directory is back, and runs until the process ends.
// Syncthing itself looks for the directory only about once an hour, or when a peer changes a file.
func retry(internals *syncthing.Internals, folder config.FolderConfiguration) {
	for range time.Tick(retryInterval) {
		_, _, err := internals.FolderState(folder.ID)
		// A disk that hangs blocks this look at the directory.
		// Inside Syncthing, the same look would keep the folder from stopping, which the next policy waits for.
		if err != nil && folder.CheckPath() == nil {
			_ = internals.ScanFolderSubdirs(folder.ID, nil)
		}
	}
}

// Stopped delivers one value when a started engine stops, with the reason if it failed.
func (e *Engine) Stopped() <-chan error {
	return e.stopped
}

// Close stops the engine and writes its database and configuration.
func (e *Engine) Close() error {
	if app := e.app.Load(); app != nil {
		app.Stop(svcutil.ExitSuccess)
	}
	e.stopConfig()
	if err := <-e.configStopped; !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// Connected reports whether a sync connection to the peer is open.
func (e *Engine) Connected(peer DeviceID) bool {
	app := e.app.Load()
	return app != nil && app.Internals.IsConnectedTo(peer)
}

// FolderState describes this device's copy of a folder in a few words.
func (e *Engine) FolderState(name string) string {
	app := e.app.Load()
	if app == nil {
		return "not started"
	}
	state, _, err := app.Internals.FolderState(name)
	if err != nil {
		return "stopped: " + err.Error()
	}
	need, err := app.Internals.NeedSize(name, protocol.LocalDeviceID)
	switch {
	case err != nil:
		return state + ": " + err.Error()
	case need.TotalItems() > 0:
		return fmt.Sprintf("%s, %d items to receive", state, need.TotalItems())
	case state == "idle":
		return "up to date"
	default:
		return state
	}
}

// PeerState describes a connected peer's copy of a folder in a few words.
func (e *Engine) PeerState(peer DeviceID, name string) string {
	app := e.app.Load()
	if app == nil {
		return "not started"
	}
	completion, err := app.Internals.Completion(peer, name)
	switch {
	case err != nil:
		return err.Error()
	case completion.RemoteState.String() == "notSharing":
		return "does not sync this folder"
	case completion.RemoteState.String() != "valid":
		return "connecting"
	case completion.NeedItems+completion.NeedDeletes > 0:
		return fmt.Sprintf("receiving, %.0f%% done", completion.CompletionPct)
	default:
		return "up to date"
	}
}

// separate returns the folders with their directories resolved, which must not contain each other or
// the state directory.
//
// A folder inside another one would be synced twice, and the state directory holds this device's private key.
func separate(stateDir string, folders []Folder) ([]Folder, error) {
	resolved := make([]Folder, 0, len(folders))
	taken := []string{stateDir}
	for _, folder := range folders {
		// Syncthing gets the directory itself, so a symbolic link cannot lead it to another one later.
		path, err := resolve(folder.Path)
		if err != nil {
			return nil, fmt.Errorf("find the folder %s: %w", folder.Name, err)
		}
		for _, other := range taken {
			if contains(other, path) || contains(path, other) {
				return nil, fmt.Errorf("the folder %s at %s and the directory %s must not contain each other", folder.Name, path, other)
			}
		}
		taken = append(taken, path)
		resolved = append(resolved, Folder{Name: folder.Name, Path: path})
	}
	return resolved, nil
}

// resolve follows the symbolic links in a path whose last elements may not exist yet.
func resolve(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	// A link that leads nowhere, such as one to a disk that is not mounted, is not a new directory.
	if _, linkErr := os.Lstat(path); linkErr == nil {
		return "", err
	}
	parent, err := resolve(filepath.Dir(path))
	return filepath.Join(parent, filepath.Base(path)), err
}

// contains reports whether child is parent or inside it.
//
// It compares files instead of names, because macOS ignores upper and lower case in names.
// A parent that does not exist yet has only its name, so names that differ in nothing but case count as equal.
func contains(parent, child string) bool {
	wanted, missing := os.Stat(parent)
	for {
		if missing != nil && strings.EqualFold(child, parent) {
			return true
		}
		if info, err := os.Stat(child); err == nil && os.SameFile(info, wanted) {
			return true
		}
		next := filepath.Dir(child)
		if next == child {
			return false
		}
		child = next
	}
}

// Package daemon keeps the sync engine's peers equal to this user's devices in the tailnet.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"

	"github.com/romnn/tailsync/internal/engine"
	"github.com/romnn/tailsync/internal/tailnet"
)

// Interval is the usual time between two looks at the tailnet.
const Interval = 15 * time.Second

// roundTimeout bounds one look at the tailnet and the devices in it.
const roundTimeout = 10 * time.Second

// Options configure a daemon.
type Options struct {
	// StateDir holds the identity, the database, the lock and the status socket.
	StateDir string
	// Folders are the directories to keep in sync.
	// Their names are distinct.
	Folders []engine.Folder
	// TailscaleSocket is empty for the default Tailscale daemon.
	TailscaleSocket string
	// Interval is the time between two looks at the tailnet.
	Interval time.Duration
}

type daemon struct {
	options Options
	tailnet *tailnet.Client
	// engine is nil until Tailscale has said which node this device is.
	// The engine's identity is made out to that node, so none exists earlier.
	engine atomic.Pointer[engine.Engine]
	view   atomic.Pointer[view]
}

// view is the latest answer from Tailscale.
type view struct {
	network tailnet.Network
	// problem says why this device has no peers, and is empty if it may have some.
	problem string
}

// Run syncs until the context ends or the engine fails.
func Run(ctx context.Context, options Options) error {
	if err := os.MkdirAll(options.StateDir, 0o700); err != nil {
		return err
	}
	// A regular Syncthing locks its state directory with a file of this name.
	lock := flock.New(filepath.Join(options.StateDir, "syncthing.lock"))
	if locked, err := lock.TryLock(); err != nil {
		return fmt.Errorf("lock the state directory: %w", err)
	} else if !locked {
		return fmt.Errorf("another tailsync is using %s", options.StateDir)
	}
	defer lock.Close()

	d := &daemon{options: options, tailnet: tailnet.NewClient(options.TailscaleSocket)}
	d.view.Store(&view{problem: "Tailscale has not answered yet"})
	status, err := d.serveStatus()
	if err != nil {
		return err
	}
	defer status.Close()
	defer func() {
		if syncthing := d.engine.Load(); syncthing != nil {
			if err := syncthing.Close(); err != nil {
				slog.Error("Failed to stop the engine", "error", err)
			}
		}
	}()

	slog.Info("Started tailsync", "folders", options.Folders, "state", options.StateDir)
	for {
		if err := d.reconcile(ctx); err != nil {
			return err
		}
		var stopped <-chan error
		if syncthing := d.engine.Load(); syncthing != nil {
			stopped = syncthing.Stopped()
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-stopped:
			return fmt.Errorf("syncthing stopped unexpectedly: %w", err)
		case <-time.After(options.Interval):
		}
	}
}

// reconcile brings the engine in line with the tailnet once.
//
// It fails if the engine cannot open, refuses the policy or cannot start.
// The process then ends, because it must not go on with peers that are no longer allowed.
func (d *daemon) reconcile(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, roundTimeout)
	defer cancel()

	network, err := d.tailnet.Network(ctx)
	if err != nil {
		// This says nothing about who the peers are, so they stay.
		d.show(view{problem: err.Error()})
		return nil
	}
	problem, err := d.open(network)
	if err != nil {
		return err
	}
	d.show(view{network: network, problem: problem})
	syncthing := d.engine.Load()
	if problem != "" {
		if syncthing == nil {
			return nil
		}
		return apply(syncthing, engine.Policy{Listen: network.Self})
	}

	// Drop devices that left before anything slow happens.
	known := syncthing.Peers()
	if err := apply(syncthing, engine.Policy{Listen: network.Self, Peers: bind(network.Peers, known, nil)}); err != nil {
		return err
	}
	if err := syncthing.Start(); err != nil {
		return err
	}
	probed := probe(ctx, syncthing, network, known)
	return apply(syncthing, engine.Policy{Listen: network.Self, Peers: bind(network.Peers, known, probed)})
}

// show makes a view the one that the status reports, and logs a new problem.
func (d *daemon) show(next view) {
	previous := d.view.Swap(&next)
	if next.problem != "" && next.problem != previous.problem {
		slog.Warn("Not looking for devices", "reason", next.problem)
	}
}

// open opens the engine once, and says why the device must not share its folders with anyone in this network.
//
// The identity in the state directory is made out to one Tailscale node.
// On another device it is a copy, which would act as the same device with a different history.
// Under another Tailscale account it would hand the folders to that account's devices.
func (d *daemon) open(network tailnet.Network) (problem string, err error) {
	if network.Tagged {
		return "this device has a Tailscale tag, so it belongs to no user", nil
	}
	if syncthing := d.engine.Load(); syncthing != nil {
		if syncthing.Owner != network.Node {
			return engine.ErrOtherOwner.Error(), nil
		}
		return "", nil
	}
	syncthing, err := engine.Open(d.options.StateDir, d.options.Folders, network.Node)
	if errors.Is(err, engine.ErrOtherOwner) {
		return err.Error(), nil
	}
	if err != nil {
		return "", err
	}
	d.engine.Store(syncthing)
	return "", nil
}

// apply gives the engine a policy and logs which devices come and go.
func apply(syncthing *engine.Engine, policy engine.Policy) error {
	before := syncthing.Peers()
	if err := syncthing.Apply(policy); err != nil {
		return err
	}
	after := syncthing.Peers()
	logMissing("Paired with a device", after, before)
	logMissing("Removed a device", before, after)
	return nil
}

// logMissing logs the peers that others lacks.
func logMissing(message string, peers, others []engine.Peer) {
	for _, peer := range peers {
		if !slices.ContainsFunc(others, func(other engine.Peer) bool { return other.ID == peer.ID }) {
			slog.Info(message, "name", peer.Name, "address", peer.Addr, "device", peer.ID)
		}
	}
}

// probe asks every reachable peer without a sync connection for its device ID, by Tailscale node.
// That finds new peers, and peers whose identity was reset.
func probe(
	ctx context.Context, syncthing *engine.Engine, network tailnet.Network, known []engine.Peer,
) map[string]engine.DeviceID {
	connected := make(map[string]bool)
	for _, peer := range known {
		connected[peer.Owner] = syncthing.Connected(peer.ID)
	}

	var (
		mutex  sync.Mutex
		group  sync.WaitGroup
		probed = make(map[string]engine.DeviceID)
	)
	for _, peer := range network.Peers {
		if !peer.Online || !supported(peer) || connected[peer.Node] {
			continue
		}
		group.Go(func() {
			id, err := engine.Probe(ctx, network.Self, peer.Addr, peer.Node)
			if err != nil {
				slog.Debug("Found no tailsync on a device", "name", peer.Name, "error", err)
				return
			}
			mutex.Lock()
			defer mutex.Unlock()
			probed[peer.Node] = id
		})
	}
	group.Wait()
	return probed
}

// supported reports whether tailsync exists for the peer's operating system.
// Probing a phone every few seconds would only drain its battery.
func supported(peer tailnet.Peer) bool {
	return peer.OS == "linux" || peer.OS == "macOS"
}

// bind gives every peer in the tailnet its device ID, and leaves out peers without one.
//
// A device ID belongs to the Tailscale node whose certificate presented it.
// It follows that node to a new address, and no other node inherits it.
// An ID that a peer just presented wins over the one known from before.
func bind(network []tailnet.Peer, known []engine.Peer, probed map[string]engine.DeviceID) []engine.Peer {
	ids := make(map[string]engine.DeviceID)
	for _, peer := range known {
		ids[peer.Owner] = peer.ID
	}
	maps.Copy(ids, probed)

	var bound []engine.Peer
	for _, peer := range network {
		if id, ok := ids[peer.Node]; ok {
			bound = append(bound, engine.Peer{ID: id, Owner: peer.Node, Name: peer.Name, Addr: peer.Addr})
		}
	}
	return bound
}

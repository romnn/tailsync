# 2. The tailnet is the pairing

**Status:** accepted · **Date:** 2026-12-24

## Context

Syncthing trusts a device once its ID was entered by hand on both sides.
Tailscale already knows which devices belong to a user, and WireGuard ties every tailnet address to one device.

A separate HTTP endpoint could hand out device IDs and check its callers with `tailscale whois`.
It would add a server, a port and a protocol to keep compatible.
Syncthing's sync port already presents the certificate whose hash is the device ID.

## Decision

- A peer is a device in the tailnet with the same user as this device and without a tag.
  A tag replaces the user as the owner, so a tagged device has no peers and is nobody's peer.
- Offline devices stay peers.
  Membership follows the tailnet, not reachability.
- A device's identity belongs to its Tailscale node.
  tailsync creates the identity when Tailscale first says which node the device is, and makes the certificate out to that node's ID.
  Before that, the state directory holds no identity, and there is never one without an owner.
  A state directory in use never gets a second identity, even if the first one is damaged.
- A device has peers only while it is the node that its certificate names.
  As any other node, it does not even open its state.
  That covers a state directory copied to a second device, which would act as the same device with a different history.
  It also covers another Tailscale account on the same device, whose devices must not get the folder.
  Back as the first node, the device continues by itself.
- tailsync learns a peer's device ID from the TLS certificate on the peer's sync port, and takes it only if the certificate names the peer's node.
  It dials from its own tailnet address, so the connection fails instead of leaving the tailnet when Tailscale is down.
- A pairing is the device ID of one node.
  It lasts as long as that node is the user's device, follows the node to a new name or address, and never passes to another node.
- Both sides do this on their own, so nothing waits for an approval.
- A peer that is not connected is asked again every round, which also finds a device whose identity was reset.
  A peer that does not answer keeps its pairing.
- When Tailscale does not answer, the peers stay as they are, since that says nothing about who they are.
- When the engine refuses a policy, the process ends, so it never goes on with peers that are no longer allowed.

## Consequences

- Everyone who may reach a device's sync port can read its device ID and its node ID.
  Both are public by design, and Syncthing refuses devices it was not told about.
- Syncthing checks the name in the certificate on every connection too, because a peer's node ID is stored as the name its certificate must carry.
- Whoever controls a device that is logged in as the user gets the folder.
  That is every account and service on it, whether or not the user runs tailsync there.
  The tailnet address says which device answers on the sync port, but not which account on it does, and any account may use that port.
  Only a pairing step could tell them apart, so the README says to tag a server that others use.
- A removed device keeps the files it already has.
- A state directory that was copied or restored to another device has to be deleted there once.
- Under another Tailscale account, deleting the state directory shares the folder with that account's devices.
- A device that is deleted from the tailnet and added again gets a new node ID.
  Its state directory has to be deleted once.
- Devices use the first address that Tailscale lists, which is IPv4 unless the tailnet turns it off.
  A device without a tailnet IPv4 address cannot pair with one that has both.
- Tailnet access rules must allow TCP port 22100 between the user's devices.

## References

- `networkFrom` in `internal/tailnet/tailnet.go`, `Open` in `internal/engine/engine.go`, `Probe` in `internal/engine/probe.go`, `open` and `bind` in `internal/daemon/daemon.go`
- `TestTaggedDeviceHasNoPeers`, `TestStateOfAnotherOwnerIsLeftAlone`, `TestNoIdentityExistsBeforeTailscaleAnswers`, `TestBind`
- `TestDeviceThatLeavesTheUserGetsNothingNew`, `TestAnotherTailscaleAccountDoesNotGetTheFolder`

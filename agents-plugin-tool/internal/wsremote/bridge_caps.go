package wsremote

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"sort"
	"sync/atomic"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

type RoomOwnerSlot struct{ DeviceID, SlotID string }
type roomSlotSnapshot struct {
	account     map[string]bool
	owners      []RoomOwnerSlot
	attachments []RoomOwnerSlot
}
type bridgeRoomCapabilities struct {
	slots atomic.Pointer[roomSlotSnapshot]
	// certified is protected by BridgeStore.mu; advertised belongs to the
	// bridge actor. Message authorship and Store callbacks read only slots.
	certified  map[string][]byte
	advertised bool
}

func (b *Bridge) initRoomCapabilities() {
	s := b.opts.Store
	s.mu.Lock()
	s.capabilitiesChanged = b.publishOwnerSlotsLocked
	s.mu.Unlock()
	b.account.rosterChanged = b.roomRosterChanged
	b.roomRosterChanged(b.account.roster, s.accountState().State == "member")
}

// roomRosterChanged receives the account manager's already verified roster.
// Never evaluate signatures in admission, Store callbacks, or periodic reads.
func (b *Bridge) roomRosterChanged(r *account.Roster, member bool) {
	certified := map[string][]byte{}
	if member && r != nil {
		for _, sub := range r.Subjects() {
			if sub.Kind != "device" || !sub.Active || sub.Revoked {
				continue
			}
			ed, err := base64.RawURLEncoding.Strict().DecodeString(sub.Ed25519Pub)
			if err != nil {
				continue
			}
			key, err := base64.RawURLEncoding.Strict().DecodeString(sub.X25519Pub)
			if err != nil {
				continue
			}
			certified[account.AccountSlotID(ed)] = key
		}
	}
	s := b.opts.Store
	s.mu.Lock()
	b.room.certified = certified
	b.publishOwnerSlotsLocked()
	s.mu.Unlock()
}

// Called under BridgeStore.mu after committed device/capability mutations.
func (b *Bridge) publishOwnerSlotsLocked() {
	s := b.opts.Store
	v := &roomSlotSnapshot{account: map[string]bool{}, owners: []RoomOwnerSlot{}}
	for _, d := range s.devices {
		key, ok := b.room.certified[d.SlotID]
		if !ok || d.SlotID == LocalDrawerClientID || !bytes.Equal(key, d.PublicKey) {
			continue
		}
		v.account[d.SlotID] = true
		v.attachments = appendAttachmentOwner(v.attachments, d, s.deviceFeatures[d.SlotID])
		for _, f := range s.deviceFeatures[d.SlotID] {
			if f == "room_sync" {
				v.owners = append(v.owners, RoomOwnerSlot{d.DeviceID, d.SlotID})
				break
			}
		}
	}
	sort.Slice(v.owners, func(i, j int) bool { return v.owners[i].SlotID < v.owners[j].SlotID })
	b.room.slots.Store(v)
	signalBridge(b.wake)
}

func (b *Bridge) AccountOwnerSlot(slot string) bool {
	v := b.room.slots.Load()
	return v != nil && v.account[slot]
}
func (b *Bridge) RoomOwnerSlots() []RoomOwnerSlot {
	if v := b.room.slots.Load(); v != nil {
		return append([]RoomOwnerSlot{}, v.owners...)
	}
	return []RoomOwnerSlot{}
}
func (b *Bridge) admitDeviceCapabilities(d PairedDevice, raw []byte) bool {
	env, err := ParseDeviceCapabilities(raw)
	if err != nil {
		return true
	}
	gained, err := b.opts.Store.SetDeviceFeatures(d.SlotID, env.Features)
	if err != nil {
		return false
	}
	if gained && b.AccountOwnerSlot(d.SlotID) && b.onRoomSyncGained != nil {
		b.onRoomSyncGained(RoomOwnerSlot{d.DeviceID, d.SlotID})
	}
	return true
}
func (b *Bridge) daemonRoomFanout() bool {
	if b.mesh == nil {
		return false
	}
	v := b.mesh.Status()
	return v.Available && v.MeshEnabled
}

// Runs on the bridge actor. Connectivity does not participate in this flag.
func (b *Bridge) publishRoomCapability() {
	enabled := b.daemonRoomFanout()
	if enabled == b.room.advertised {
		return
	}
	b.room.advertised = enabled
	raw, _ := json.Marshal(RoomDirectoryDeltaEnvelope{DirectoryDeltaEnvelope{1, "directory_delta", []SessionDirectoryEntry{}, []string{}, stamp(b.opts.Now())}, &enabled})
	b.sendOnline(raw)
}

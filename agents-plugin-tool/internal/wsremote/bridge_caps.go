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
	binding     meshBinding
	devices     map[string]string
	account     map[string]bool
	owners      []RoomOwnerSlot
	attachments []RoomOwnerSlot
}
type bridgeRoomCapabilities struct {
	slots atomic.Pointer[roomSlotSnapshot]
	// certified is protected by BridgeStore.mu; advertised belongs to the
	// bridge actor. Message authorship and Store callbacks read only slots.
	certifiedBinding meshBinding
	certified        map[string][]byte
	advertised       bool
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
	binding := b.opts.Store.meshBinding()
	certified := map[string][]byte{}
	if member && r != nil && r.AccountID() == binding.AccountID {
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
	b.room.certifiedBinding = binding
	if s.account.State != "member" || r == nil || r.AccountID() != s.account.AccountID || r.Head() != s.account.Head {
		certified = map[string][]byte{}
	}
	b.room.certified = certified
	b.publishOwnerSlotsLocked()
	s.mu.Unlock()
}

// Called under BridgeStore.mu after committed device/capability mutations.
func (b *Bridge) publishOwnerSlotsLocked() {
	s := b.opts.Store
	v := &roomSlotSnapshot{binding: s.mesh.binding, account: map[string]bool{}, devices: map[string]string{}, owners: []RoomOwnerSlot{}}
	for _, d := range s.devices {
		key, ok := b.room.certified[d.SlotID]
		ok = ok && b.room.certifiedBinding == s.mesh.binding
		if !ok || d.SlotID == LocalDrawerClientID || !bytes.Equal(key, d.PublicKey) {
			continue
		}
		v.account[d.SlotID] = true
		v.attachments = appendAttachmentOwner(v.attachments, d, s.deviceFeatures[d.SlotID])
		v.devices[d.DeviceID] = d.SlotID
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
	return v != nil && v.binding == b.opts.Store.meshBinding() && v.account[slot]
}
func (b *Bridge) RoomOwnerSlots() []RoomOwnerSlot {
	if v := b.room.slots.Load(); v != nil && v.binding == b.opts.Store.meshBinding() {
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

// Certification and account binding are read from memory only.
func (b *Bridge) roomOwnerDevice(deviceID string) string {
	v := b.room.slots.Load()
	if v != nil && v.binding == b.opts.Store.meshBinding() {
		return v.devices[deviceID]
	}
	return ""
}

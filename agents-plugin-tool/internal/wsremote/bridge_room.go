package wsremote

import (
	"encoding/json"
	"errors"
	"time"
)

// Optional independently of MeshMailbox: same-host rooms also work through a
// browser-only adapter. Store callbacks below never enter the bridge actor.
type bridgeRoomMailbox interface {
	SetRoomContext(RoomContext)
	RoomManifest(string) (RoomManifest, bool)
	UpsertRoomManifest(string, RoomManifest) error
	ApplyRoomControl(string, RoomControl) error
	RoomHumanMessage(string, MessageEnvelope) error
	PendingRoomSync(string, int) ([]RoomSyncRow, error)
	RoomSyncAccepted(int64) error
	QueueRoomManifestsForSlot(RoomOwnerSlot) error
	SubscribeRoomSync() <-chan struct{}
	PruneRoomSync(map[string]bool) error
}

type bridgeRoomFlight struct {
	row    RoomSyncRow
	sentAt time.Time
}
type bridgeRoomSync struct {
	mailbox   bridgeRoomMailbox
	local     bridgeRoomLocalRetry
	flights   map[string]bridgeRoomFlight
	retries   map[int64]bridgeRetry
	pushed    map[int64]bool
	manifests map[string]RoomOwnerSlot
}

func (b *Bridge) initRoomSync() {
	m, ok := b.opts.Mailbox.(bridgeRoomMailbox)
	if !ok {
		b.initRoomLocalRetry()
		return
	}
	b.roomSync = bridgeRoomSync{mailbox: m, flights: map[string]bridgeRoomFlight{},
		retries: map[int64]bridgeRetry{}, pushed: map[int64]bool{}, manifests: map[string]RoomOwnerSlot{}}
	b.initRoomLocalRetry()
	c := RoomContext{HostID: b.opts.Store.HostIdentity().HostID, OwnerSlots: b.RoomOwnerSlots,
		Binding: b.opts.Store.meshBinding, OwnerDevice: b.roomOwnerDevice,
		PeerHasFeature: func(string, string) bool { return false },
		HostLabel:      func(host string) string { return host }, Notify: func() { signalBridge(b.wake) }}
	if b.mesh != nil {
		c.PeerHasFeature = b.mesh.PeerHasFeature
		c.HostLabel = b.mesh.roomHostLabel
	}
	m.SetRoomContext(c)
	b.onRoomSyncGained = func(slot RoomOwnerSlot) {
		// Keep failed queueing eligible for the actor's maintenance retry even
		// after device_capabilities itself has durably gained the feature.
		b.roomSync.manifests[slot.SlotID] = slot
		signalBridge(b.wake)
	}
	// Also recover a capability gain followed by a crash before queueing.
	for _, slot := range b.RoomOwnerSlots() {
		b.roomSync.manifests[slot.SlotID] = slot
	}
}

func (b *Bridge) subscribeRoomSync() <-chan struct{} {
	if b.roomSync.mailbox == nil {
		return nil
	}
	return b.roomSync.mailbox.SubscribeRoomSync()
}

// Refusals are final; storage/admission failures retain the relay cursor.
func (b *Bridge) roomAdmission(err error) bool {
	var refused *Error
	if errors.As(err, &refused) {
		b.warn("remote bridge refused a room envelope: " + string(refused.Code))
		return true
	}
	return err == nil
}

func (b *Bridge) admitRoomDevice(slot, kind string, raw []byte) bool {
	m := b.roomSync.mailbox
	if m == nil || !b.AccountOwnerSlot(slot) {
		return true
	}
	if kind == "room_manifest_upsert" {
		env, err := ParseRoomManifestUpsert(raw)
		if err != nil {
			return true
		}
		return b.roomAdmission(m.UpsertRoomManifest(slot, env.Manifest))
	}
	env, err := ParseRoomControlEnvelope(raw)
	if err != nil {
		return true
	}
	c := RoomControl{ConvID: env.ConvID, Action: env.Action, ControlID: env.ControlID}
	if env.Manifest != nil {
		c.Manifest = *env.Manifest
	}
	return b.roomAdmission(m.ApplyRoomControl(slot, c))
}

func (b *Bridge) admitRoomHuman(slot string, env MessageEnvelope) bool {
	m := b.roomSync.mailbox
	if m == nil || !b.AccountOwnerSlot(slot) {
		return true
	}
	if manifest, ok := m.RoomManifest(env.ConvID); ok && manifest.FanoutMode == RoomFanoutDaemon {
		return b.roomAdmission(m.RoomHumanMessage(slot, env))
	}
	return true
}

func (b *Bridge) retryRoomSync(seq int64) {
	r := b.roomSync.retries[seq]
	if r.delay == 0 {
		r.delay = b.opts.RetryInitial
	} else {
		r.delay = min(r.delay*2, b.opts.RetryMax)
	}
	r.next = b.opts.Now().Add(r.delay)
	b.roomSync.retries[seq] = r
}

func (b *Bridge) expireRoomFlights() {
	for key, f := range b.roomSync.flights {
		if b.opts.Now().Sub(f.sentAt) >= b.opts.AckTimeout {
			delete(b.roomSync.flights, key)
			b.retryRoomSync(f.row.Seq)
		}
	}
}

func (b *Bridge) roomSyncEvent(ev TransportEvent) {
	m := b.roomSync.mailbox
	if m == nil {
		return
	}
	switch ev.Kind {
	case TransportEventConnected, TransportEventDisconnected:
		b.roomSync.flights = map[string]bridgeRoomFlight{}
	case TransportEventAccepted:
		key := tuple(ev.SlotID, ev.EnvelopeID)
		if f, ok := b.roomSync.flights[key]; ok {
			if d, ok := b.deviceForSlot(ev.SlotID); ok {
				b.queueRoomPush(d, f.row)
			}
			if m.RoomSyncAccepted(f.row.Seq) == nil {
				delete(b.roomSync.flights, key)
				delete(b.roomSync.retries, f.row.Seq)
				delete(b.roomSync.pushed, f.row.Seq)
			}
		}
	case TransportEventError:
		for key, f := range b.roomSync.flights {
			if ev.SlotID != "" && ev.SlotID != f.row.SlotID ||
				ev.EnvelopeID != "" && ev.EnvelopeID != NormalizeWireEnvelopeID(f.row.EventID) {
				continue
			}
			delete(b.roomSync.flights, key)
			if ev.ErrorCode == "invalid_envelope_id" && ev.SlotID != "" && ev.EnvelopeID != "" {
				b.warn("remote bridge dropped a room-sync row rejected for invalid envelope ID")
				if m.RoomSyncAccepted(f.row.Seq) == nil {
					delete(b.roomSync.retries, f.row.Seq)
					delete(b.roomSync.pushed, f.row.Seq)
					continue
				}
			}
			b.retryRoomSync(f.row.Seq)
		}
	}
}

func (b *Bridge) roomSyncSlotPending(slotID string) bool {
	_, ok := b.roomSync.manifests[slotID]
	return ok
}

func (b *Bridge) drainRoomSync() {
	b.drainRoomLocal()
	m := b.roomSync.mailbox
	if m == nil {
		return
	}
	devices := b.opts.Store.ListDevices()
	live := make(map[string]bool, len(devices))
	for _, d := range devices {
		live[d.DeviceID] = true
	}
	if err := m.PruneRoomSync(live); err != nil {
		b.warn("remote room-sync pruning failed")
	}
	for slot, owner := range b.roomSync.manifests {
		if !live[owner.DeviceID] || !b.AccountOwnerSlot(slot) {
			delete(b.roomSync.manifests, slot)
		} else if m.QueueRoomManifestsForSlot(owner) == nil {
			delete(b.roomSync.manifests, slot)
		}
	}
	// Drop bookkeeping for pruned rows, including a device deleted while a
	// relay acceptance was in flight. Reads here use the Store RAM snapshot.
	pending := map[int64]bool{}
	for _, d := range devices {
		rows, err := m.PendingRoomSync(d.DeviceID, 0)
		if err != nil {
			continue
		}
		for _, row := range rows {
			if b.roomSyncSlotPending(d.SlotID) {
				continue
			}
			pending[row.Seq] = true
			if !b.roomSyncOwner(d, row) || !b.anyRemoteConnected() {
				continue
			}
			key := tuple(row.SlotID, NormalizeWireEnvelopeID(row.EventID))
			if _, ok := b.roomSync.flights[key]; ok {
				continue
			}
			if retry := b.roomSync.retries[row.Seq]; b.opts.Now().Before(retry.next) {
				continue
			}
			payload, err := b.roomAttachmentPayload(row)
			if err != nil {
				b.retryRoomSync(row.Seq)
				continue
			}
			if err := b.sendEncrypted(d, NormalizeWireEnvelopeID(row.EventID), payload); err != nil {
				b.retryRoomSync(row.Seq)
				continue
			}
			b.roomSync.flights[key] = bridgeRoomFlight{row, b.opts.Now()}
			b.queueRoomPush(d, row)
		}
	}
	for key, f := range b.roomSync.flights {
		if !pending[f.row.Seq] {
			delete(b.roomSync.flights, key)
		}
	}
	for seq := range b.roomSync.retries {
		if !pending[seq] {
			delete(b.roomSync.retries, seq)
		}
	}
	for seq := range b.roomSync.pushed {
		if !pending[seq] {
			delete(b.roomSync.pushed, seq)
		}
	}
}

func (b *Bridge) roomSyncOwner(d PairedDevice, row RoomSyncRow) bool {
	if d.SlotID != row.SlotID || row.Binding != b.opts.Store.meshBinding() {
		return false
	}
	owners := b.RoomOwnerSlots()
	if row.Kind == "transfer_approval_request" || row.Kind == "transfer_approval_status" {
		owners = b.AttachOwnerSlots()
	}
	for _, owner := range owners {
		if owner.DeviceID == d.DeviceID && owner.SlotID == d.SlotID {
			return true
		}
	}
	return false
}

func (b *Bridge) queueRoomPush(d PairedDevice, row RoomSyncRow) {
	if b.isOnline(d.SlotID) || d.Push == nil || b.roomSync.pushed[row.Seq] {
		return
	}
	var env RoomSyncEventEnvelope
	approval := row.Kind == "transfer_approval_request" || row.Kind == "transfer_approval_status"
	if !approval && (row.Kind != "room_sync_event" || json.Unmarshal(row.PayloadJSON, &env) != nil || env.Role != "agent") {
		return
	}
	// Share the existing push worker/subscription lifecycle, but never its
	// seq-indexed dedupe map: browser and room outbox sequences can collide.
	b.roomSync.pushed[row.Seq] = true
	req := webPushRequest{Kind: WebPushKindRemoteActivity, ConvID: row.ConvID, TS: row.CreatedAt}
	if !approval {
		req = b.roomPushRequest(row, env)
	} else if row.Kind == "transfer_approval_request" {
		req = b.approvalPushRequest(row)
	}
	b.enqueueWebPush(d, row.Seq, req)
}

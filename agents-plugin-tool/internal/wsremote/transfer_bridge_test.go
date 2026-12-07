package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTransferBridgeDecisionDrainAndOfflinePush(t *testing.T) {
	f := newTransferFixture(t)
	bf := newBridgeTestFixture(t, false)
	d, key := bf.seed("slot-a")
	d.Push = &DevicePushRecord{Endpoint: "https://push.example/subscription"}
	if err := bf.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.slots = []RoomOwnerSlot{{d.DeviceID, d.SlotID}}
	held := f.hold(t)
	if err := bf.mock.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := &Bridge{opts: BridgeOptions{Mailbox: f.s, Store: bf.store, Now: f.opts.Now}, ctx: context.Background(), remote: bf.mock, online: map[string]bool{}, roomSync: bridgeRoomSync{mailbox: f.s, flights: map[string]bridgeRoomFlight{}, retries: map[int64]bridgeRetry{}, pushed: map[int64]bool{}, manifests: map[string]RoomOwnerSlot{}}}
	b.room.slots.Store(&roomSlotSnapshot{attachments: f.slots})
	b.drainRoomSync()
	sent := bf.mock.take()
	if len(sent) != 1 || sent[0].SlotID != d.SlotID {
		t.Fatalf("drain: %+v", sent)
	}
	raw, err := OpenEnvelope(bf.keys(d, key).H2D, bf.store.HostIdentity().HostID, d.SlotID, DirectionH2D, sent[0].EnvelopeID, sent[0].Ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseTransferApprovalRequest(raw); err != nil {
		t.Fatal(err)
	}
	if len(b.pushPending) != 1 {
		t.Fatalf("offline approval push: %d", len(b.pushPending))
	}
	b.queueRoomPush(d, RoomSyncRow{Seq: b.pushPending[0].seq, Kind: "transfer_approval_request"})
	if len(b.pushPending) != 1 {
		t.Fatal("duplicate push queued")
	}
	decision := transferDecision(held, "deny")
	wireID := "approval-decision"
	ev := TransportEvent{SlotID: d.SlotID, EnvelopeID: wireID, Ciphertext: bf.sealed(d, key, wireID, decision)}
	// A paired device without attachment ownership cannot decide.
	b.room.slots.Store(&roomSlotSnapshot{})
	if !b.admitRemote(ev) || transferStatus(t, f.s, held.ID) != "pending_approval" {
		t.Fatal("guest decision bound")
	}
	b.room.slots.Store(&roomSlotSnapshot{attachments: f.slots})
	if !b.admitRemote(ev) || transferStatus(t, f.s, held.ID) != "denied" {
		t.Fatal("owner decision was not bound")
	}
	rows, _ := f.s.PendingRoomSync(d.DeviceID, 0)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	status, err := ParseTransferApprovalStatus(rows[1].PayloadJSON)
	if err != nil || status.Status != "denied" {
		t.Fatalf("%+v %v", status, err)
	}
	transferAssertPurged(t, f.s, held.ID)
}

type transferFaultNotices struct {
	meshEngineNotices
	failFinalize bool
	posts        int
}

func (n *transferFaultNotices) Post(key, session, text string, at time.Time) error {
	n.posts++
	return n.meshEngineNotices.Post(key, session, text, at)
}
func (n *transferFaultNotices) Finalize(key string) error {
	if n.failFinalize {
		return fmt.Errorf("temporary finalize failure")
	}
	return n.meshEngineNotices.Finalize(key)
}
func TestTransferNoticeCheckpointRestartAndDowngradeIsolation(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	if err := f.s.DecideTransfer("slot-a", transferDecision(held, "deny")); err != nil {
		t.Fatal(err)
	}
	if len(f.s.mesh.notices) != 0 {
		t.Fatal("transfer poisoned legacy mesh notice queue")
	}
	sink := &transferFaultNotices{failFinalize: true}
	b := &Bridge{opts: BridgeOptions{MeshNotices: sink}}
	if err := b.retryTransferNotices(f.s); err == nil {
		t.Fatal("finalize failure missing")
	}
	if sink.posts != 1 {
		t.Fatal(sink.posts)
	}
	f.reopen(t)
	f.configureTransfer()
	sink.failFinalize = false
	if err := b.retryTransferNotices(f.s); err != nil {
		t.Fatal(err)
	}
	if err := b.retryTransferNotices(f.s); err != nil {
		t.Fatal(err)
	}
	if sink.posts != 1 || len(f.s.pendingTransferNotices()) != 0 {
		t.Fatal("notice replay duplicated delivery")
	}
	if len(sink.matching("local", "[ws transfer "+held.ID+"] denied:")) != 1 {
		t.Fatal("terminal notice missing")
	}
	var version int
	if err := f.s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("schema changed: %d %v", version, err)
	}
}
func TestTransferTerminalStateAndNoticeAreAtomic(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	if _, err := f.s.conn.ExecContext(context.Background(), "CREATE TRIGGER reject_transfer_notice BEFORE INSERT ON remote_transfer_notices BEGIN SELECT RAISE(ABORT,'notice blocked'); END"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DecideTransfer("slot-a", transferDecision(held, "deny")); err == nil {
		t.Fatal("notice fault ignored")
	}
	if transferStatus(t, f.s, held.ID) != "pending_approval" {
		t.Fatal("terminal state committed without notice")
	}
	rows, _ := f.s.PendingRoomSync("device-a", 0)
	if len(rows) != 1 {
		t.Fatal("status escaped failed transaction")
	}
	if _, err := os.Stat(f.s.transferDir(held.ID)); err != nil {
		t.Fatal("failed commit purged snapshot")
	}
}
func TestTransferApprovalThumbnailBudget(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	for len(held.Attachments) < 8 {
		a := held.Attachments[0]
		a.AttachID = fmt.Sprintf("%016x", len(held.Attachments)+1)
		held.Attachments = append(held.Attachments, a)
	}
	for i := range held.Attachments {
		held.Attachments[i].ThumbB64 = strings.Repeat("x", 4096)
	}
	// A full room recipient list plus eight maximum-size thumbnails exceeds
	// the encrypted envelope budget; the metadata alone still fits.
	for len(held.Recipients) < 64 {
		held.Recipients = append(held.Recipients, TransferRecipient{HostID: fmt.Sprintf("host-%d", len(held.Recipients)), HostLabel: strings.Repeat("h", 128), SessionReplyID: fmt.Sprintf("session%d", len(held.Recipients)), SessionLabel: strings.Repeat("s", 128)})
	}
	f.s.mu.Lock()
	rows, err := f.s.transferRequestRows(held)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var e TransferApprovalRequest
	if err := json.Unmarshal(rows[0].PayloadJSON, &e); err != nil {
		t.Fatal(err)
	}
	for _, a := range e.Attachments {
		if a.ThumbB64 != "" {
			t.Fatal("oversize thumbnails retained")
		}
	}
}

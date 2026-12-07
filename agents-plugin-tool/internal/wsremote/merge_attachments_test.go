package wsremote

import (
	"context"
	"encoding/json"
	"testing"
)

// Transfer approvals share the account-scoped owner outbox even when no room
// has initialized that store's binding yet.
func TestTransferApprovalColdBindingAndRestart(t *testing.T) {
	f := newTransferFixture(t)
	bf := newBridgeTestFixture(t, false)
	if err := bf.store.saveAccount(accountStored{State: "member", AccountID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelayURL: "https://a.invalid"}, nil); err != nil {
		t.Fatal(err)
	}
	configure := func() {
		f.configureTransfer()
		f.s.mu.Lock()
		f.s.rooms.context.Binding = bf.store.meshBinding
		f.s.mu.Unlock()
	}
	configure()
	held := f.hold(t)
	binding := bf.store.meshBinding()
	b := &Bridge{opts: BridgeOptions{Store: bf.store}}
	b.room.slots.Store(&roomSlotSnapshot{binding: binding, attachments: f.slots})
	assertRows := func(kind string) {
		t.Helper()
		rows, err := f.s.PendingRoomSync("device-a", 0)
		if err != nil || len(rows) == 0 {
			t.Fatalf("approval rows: %+v %v", rows, err)
		}
		row := rows[len(rows)-1]
		if row.Kind != kind || row.Binding != binding || !b.roomSyncOwner(PairedDevice{DeviceID: "device-a", SlotID: "slot-a"}, row) {
			t.Fatalf("current attachment owner cannot drain %+v", row)
		}
	}
	assertRows("transfer_approval_request")
	f.reopen(t)
	configure()
	assertRows("transfer_approval_request")
	if err := f.s.DecideTransfer("slot-a", transferDecision(held, "deny")); err != nil {
		t.Fatal(err)
	}
	assertRows("transfer_approval_status")
	if err := bf.store.saveAccount(accountStored{State: "none"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(b.AttachOwnerSlots()) != 0 {
		t.Fatal("stale attachment owner snapshot crossed the account fence")
	}
}

func TestGuestAttachmentConversationCollisionKeepsDirectReply(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	guest := f.browserGroupHandle("guest-device", f.manifest.ConvID, "alpha", "guest-files", "guest input")
	f.ackAllOutbox("guest-device")
	req := f.req
	req.Handle = guest
	result, err := f.s.SendReplyAttachments(req)
	if err != nil || result.TransferID != "" {
		t.Fatalf("guest direct reply: %+v %v", result, err)
	}
	rows := pending(t, f.s, "guest-device")
	if len(rows) != 1 || rows[0].Kind != "reply" {
		t.Fatalf("guest lost reply: %+v", rows)
	}
	var reply struct{ Attachments []json.RawMessage }
	if err := json.Unmarshal(rows[0].PayloadJSON, &reply); err != nil || len(reply.Attachments) != 1 {
		t.Fatalf("guest lost descriptors: %+v %v", reply, err)
	}
	if len(f.roomMeshEvents(t)) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
		t.Fatal("guest attachment acquired daemon room authority")
	}
}

func TestRoomAttachmentReleaseRechecksOwnerHandle(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	held := f.hold(t)
	if err := f.s.DecideTransfer("slot-one", transferDecision(held, "approve")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetBinding("alpha", Unbound); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
		t.Fatal(err)
	}
	if transferStatus(t, f.s, held.ID) != "failed" || len(f.roomMeshEvents(t)) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
		t.Fatal("revoked room handle released attachments")
	}
}

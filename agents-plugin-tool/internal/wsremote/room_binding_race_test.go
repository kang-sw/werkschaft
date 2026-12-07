package wsremote

import (
	"context"
	"errors"
	"testing"
)

func TestOwnerDirectMessageNeverUsesRoomBinding(t *testing.T) {
	f := newRoomFanoutFixture(t)
	binding := meshBinding{1, "account-a", "https://a.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	f.bindAll("alpha")
	m := rfManifest("room:collision", "Room", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "beta", "Beta", false})
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	dm := admit(t, f.s, InboundRequest{ClientID: "dev-one", ConvID: m.ConvID, EventID: "dm-collision", SessionReplyID: "alpha", ConvKind: DirectMessage, Content: "DM"})
	f.ackAllOutbox("dev-one")
	if err := f.s.SendReply("alpha", dm.Handle, "private DM reply"); err != nil {
		t.Fatal(err)
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 {
		t.Fatal("DM was captured by a room conv_id")
	}
	binding = meshBinding{2, "account-b", "https://b.invalid"}
	// Browser outbox is the first operation to observe the account transition.
	rows := pending(t, f.s, "dev-one")
	if len(rows) != 1 || rows[0].Kind != "reply" {
		t.Fatalf("account cleanup erased a legacy DM: %+v", rows)
	}
	if err := f.s.SendReply("alpha", dm.Handle, "DM after transition"); err != nil {
		t.Fatal(err)
	}
	if len(pending(t, f.s, "dev-one")) != 2 {
		t.Fatal("DM lost direct routing after account transition")
	}
}

func TestReconcileFencesPreparedRoomAdmissionsBeforeSnapshot(t *testing.T) {
	for _, client := range []string{RoomClientID, "dev-one"} {
		t.Run(client, func(t *testing.T) {
			f := newRoomFanoutFixture(t)
			binding := meshBinding{1, "account-a", "https://a.invalid"}
			configure := func() {
				f.configure()
				f.s.mu.Lock()
				f.s.rooms.context.Binding = func() meshBinding { return binding }
				f.s.mu.Unlock()
			}
			configure()
			f.bindAll("alpha")
			m := rfManifest("room:prepared-a", "A", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false})
			if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
				t.Fatal(err)
			}
			f.mb.enqueueErr = func(Delivery) error { return errors.New("queue unavailable") }
			r := InboundRequest{ClientID: client, ConvID: m.ConvID, EventID: "prepared-a", SessionReplyID: "alpha", ConvKind: Group, Content: "private A message"}
			if client == RoomClientID {
				r.RoomBinding = binding
			}
			if _, err := f.s.AdmitInbound(context.Background(), r); err == nil {
				t.Fatal("fixture did not prepare failed delivery")
			}
			binding = meshBinding{3, "account-b", "https://b.invalid"}
			f.reopen(t)
			configure()
			f.mb.enqueueErr = nil
			if err := f.s.Reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(f.mb.deliveriesFor("alpha")) != 0 {
				t.Fatal("prepared A message re-admitted under B")
			}
		})
	}
}

func TestOwnerCertificationCannotBeRestampedByDeviceCapabilities(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	owner := owners[0]
	roomRuntimeCap(t, f, owner)
	f.command(func() {
		if !f.bridge.AccountOwnerSlot(owner.d.SlotID) {
			t.Error("fixture owner is not certified")
		}
		// Commit the binding first, then interleave a capability callback before
		// AccountManager publishes the next verified roster.
		if err := f.store.saveAccount(accountStored{State: "none"}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.SetDeviceFeatures(owner.d.SlotID, []string{}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.SetDeviceFeatures(owner.d.SlotID, []string{"room_sync"}); err != nil {
			t.Fatal(err)
		}
		if f.bridge.AccountOwnerSlot(owner.d.SlotID) || len(f.bridge.RoomOwnerSlots()) != 0 || f.bridge.roomOwnerDevice(owner.d.DeviceID) != "" {
			t.Error("capability callback restamped old certification with a new binding")
		}
	})
}

func TestRoomBindingTransitionDuringEnqueueFinalizesWitness(t *testing.T) {
	f := newRoomFanoutFixture(t)
	binding := meshBinding{1, "account-a", "https://a.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	f.bindAll("alpha")
	f.s.opts.Enqueue = func(ctx context.Context, d Delivery) (bool, error) {
		fresh, err := f.mb.enqueue(ctx, d)
		if err != nil {
			return fresh, err
		}
		binding = meshBinding{2, "account-b", "https://b.invalid"}
		if err := f.s.QueueRoomManifestsForSlot(f.owners[0]); err != nil {
			return fresh, err
		}
		return fresh, nil
	}
	_, err := f.s.AdmitInbound(context.Background(), InboundRequest{ClientID: "dev-one", ConvID: "room:transition", EventID: "event-a", SessionReplyID: "alpha", ConvKind: Group, Content: "A"})
	code(t, err, PeerUnavailable)
	f.mb.mu.Lock()
	defer f.mb.mu.Unlock()
	if len(f.mb.witnesses) != 0 || f.mb.finalized != 1 {
		t.Fatalf("orphaned mailbox witness: %+v finalized=%d", f.mb.witnesses, f.mb.finalized)
	}
}

func TestCapturedOwnerPreparedRequestCannotCrossBinding(t *testing.T) {
	f := newRoomFanoutFixture(t)
	binding := meshBinding{1, "account-a", "https://a.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	f.bindAll("alpha")
	f.mb.enqueueErr = func(Delivery) error { return errors.New("unavailable") }
	r := InboundRequest{ClientID: "dev-one", ConvID: "room:captured", EventID: "event-a", SessionReplyID: "alpha", ConvKind: Group, Content: "A"}
	if _, err := f.s.AdmitInbound(context.Background(), r); err == nil {
		t.Fatal("fixture did not prepare admission")
	}
	f.s.mu.Lock()
	captured := f.s.admissions[deliveryKey(r)].Request
	f.s.mu.Unlock()
	if captured.RoomBinding != binding {
		t.Fatal("prepared owner request lacks binding")
	}
	binding = meshBinding{2, "account-b", "https://b.invalid"}
	f.mb.enqueueErr = nil
	_, err := f.s.AdmitInbound(context.Background(), captured)
	code(t, err, PeerUnavailable)
	if len(f.mb.deliveriesFor("alpha")) != 0 {
		t.Fatal("captured A admission was delivered under B")
	}
}

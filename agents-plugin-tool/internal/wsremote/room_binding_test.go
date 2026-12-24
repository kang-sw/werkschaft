package wsremote

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRoomBindingLeaveRejoinFencesBothStores(t *testing.T) {
	for _, transition := range []string{"account-change", "same-account-rejoin"} {
		for _, crash := range []bool{false, true} {
			t.Run(transition+map[bool]string{false: "/live", true: "/restart"}[crash], func(t *testing.T) {
				f := newRoomFanoutFixture(t)
				path := filepath.Join(t.TempDir(), BridgeDBName)
				bridge, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = bridge.Close() })
				a := accountStored{State: "member", AccountID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelayURL: "https://account-a.invalid"}
				if err := bridge.saveAccount(a, nil); err != nil {
					t.Fatal(err)
				}
				configure := func() {
					f.configure()
					f.s.mu.Lock()
					f.s.rooms.context.Binding = bridge.meshBinding
					f.s.mu.Unlock()
				}
				configure()
				f.bindAll("alpha", "sibling")
				manifest := rfManifest("room:private-a", "Private A", 1, 12,
					RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostA, "sibling", "Sibling", false}, RoomMember{rfHostB, "beta", "Beta", false})
				if err := f.s.UpsertRoomManifest("slot-one", manifest); err != nil {
					t.Fatal(err)
				}
				owner := f.browserGroupHandle("dev-one", manifest.ConvID, "alpha", "human-a", "private human")
				// A real room event creates the reserved handle, plus owner/mesh rows.
				if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{OriginEventID: "peer-a", ConvID: manifest.ConvID,
					FromSession: "beta", FromLabel: "Beta", Text: "account A only", Hop: 1, Manifest: manifest}); err != nil {
					t.Fatal(err)
				}
				deliveries := f.mb.deliveriesFor("alpha")
				room := deliveries[len(deliveries)-1].Handle
				if err := f.s.SendReply("alpha", owner, "account A reply"); err != nil {
					t.Fatal(err)
				}
				f.s.mu.Lock()
				pendingEvent := roomEventRow{OriginEventID: "pending-a", ConvID: manifest.ConvID, Role: "agent", Status: "delivered",
					Pending: []InboundRequest{roomDelivery(manifest, "pending-a", "Alpha", "old pending", "sibling")}}
				if err := f.s.roomWrite(nil, &pendingEvent, nil, nil); err != nil {
					f.s.mu.Unlock()
					t.Fatal(err)
				}
				oldRequest := f.s.rooms.events["pending-a"].Pending[0]
				f.s.mu.Unlock()
				// Bridge DB commits leave/rejoin without letting the mailbox observe it.
				if err := bridge.saveAccount(accountStored{State: "none"}, nil); err != nil {
					t.Fatal(err)
				}
				b := a
				if transition == "account-change" {
					b.AccountID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
					b.RelayURL = "https://account-b.invalid"
				}
				if err := bridge.saveAccount(b, nil); err != nil {
					t.Fatal(err)
				}
				if crash {
					if err := bridge.Close(); err != nil {
						t.Fatal(err)
					}
					bridge, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
					if err != nil {
						t.Fatal(err)
					}
					f.reopen(t)
					configure()
				}
				// The same physical owner device may be an owner in both accounts.
				// Capability gain must produce neither old manifests nor old event copies.
				if err := f.s.QueueRoomManifestsForSlot(f.owners[0]); err != nil {
					t.Fatal(err)
				}
				for _, d := range f.owners {
					if rows := syncRows(t, f.s, d.DeviceID); len(rows) != 0 {
						t.Fatalf("A rows exposed to new binding: %+v", rows)
					}
				}
				if _, ok := f.s.RoomManifest(manifest.ConvID); ok {
					t.Fatal("A manifest survived binding transition")
				}
				code(t, f.s.SendReply("alpha", room, "stale room reply"), PeerUnavailable)
				code(t, f.s.SendReply("alpha", owner, "stale owner reply"), PeerUnavailable)
				if _, err := f.s.AdmitInbound(context.Background(), oldRequest); err == nil {
					t.Fatal("captured old local request crossed binding")
				}
				if err := f.s.Reconcile(context.Background()); err != nil {
					t.Fatal(err)
				}
				if got := f.mb.deliveriesFor("sibling"); len(got) != 2 {
					t.Fatalf("old pending work replayed after account change: %d deliveries", len(got))
				}
				if len(meshRows(t, f.s)) != 0 {
					t.Fatal("old room mesh rows survived")
				}
				f.reopen(t)
				configure()
				if err := f.s.QueueRoomManifestsForSlot(f.owners[0]); err != nil {
					t.Fatal(err)
				}
				code(t, f.s.SendReply("alpha", room, "after restart"), PeerUnavailable)
				if _, ok := f.s.RoomManifest(manifest.ConvID); ok || len(syncRows(t, f.s, "dev-one")) != 0 {
					t.Fatal("cleanup did not persist")
				}
			})
		}
	}
}

func TestRoomBindingCleanupFailureFencesUntilRetry(t *testing.T) {
	f := newRoomStoreFixture(t)
	binding := meshBinding{1, "account-a", "https://a.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	m := testRoomManifest("room:cleanup", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	meshSQL(t, f.s, "CREATE TRIGGER fail_room_cleanup BEFORE DELETE ON remote_room_manifests BEGIN SELECT RAISE(ABORT,'busy'); END")
	binding = meshBinding{2, "account-b", "https://b.invalid"}
	if _, ok := f.s.RoomManifest(m.ConvID); ok {
		t.Fatal("failed cleanup exposed old manifest")
	}
	if _, err := f.s.PendingRoomSync("dev-b", 0); err == nil {
		t.Fatal("failed cleanup exposed outbox")
	}
	meshSQL(t, f.s, "DROP TRIGGER fail_room_cleanup")
	if err := f.s.QueueRoomManifestsForSlot(f.slots[1]); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "dev-b")) != 0 {
		t.Fatal("cleanup retry exposed A rows")
	}
}

func TestGuestConversationIDNeverAcquiresRoomAuthority(t *testing.T) {
	for _, install := range []string{"before-guest", "after-guest"} {
		t.Run(install, func(t *testing.T) {
			f := newRoomFanoutFixture(t)
			f.bindAll("alpha", "sibling")
			m := rfManifest("room:known", "Room", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false},
				RoomMember{rfHostA, "sibling", "Sibling", false}, RoomMember{rfHostB, "beta", "Beta", false})
			upsert := func() {
				if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
					t.Fatal(err)
				}
			}
			if install == "before-guest" {
				upsert()
			}
			guest := f.browserGroupHandle("guest-device", m.ConvID, "alpha", "guest-event", "guest input")
			if install == "after-guest" {
				upsert()
			}
			f.reopen(t) // provenance must remain safe after restore, too.
			f.ackAllOutbox("guest-device")
			if err := f.s.SendReply("alpha", guest, "guest reply"); err != nil {
				t.Fatal(err)
			}
			rows := pending(t, f.s, "guest-device")
			if len(rows) != 1 || rows[0].Kind != "reply" {
				t.Fatalf("guest lost direct reply: %+v", rows)
			}
			if len(f.roomMeshEvents(t)[rfHostB]) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 || len(f.mb.deliveriesFor("sibling")) != 0 {
				t.Fatal("guest reply acquired daemon room authority")
			}
			// Positive control: the same conversation through a certified owner fans out.
			owner := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "owner-event", "owner input")
			if err := f.s.SendReply("alpha", owner, "owner reply"); err != nil {
				t.Fatal(err)
			}
			if len(f.roomMeshEvents(t)[rfHostB]) != 1 || len(f.roomSyncEvents(t, "dev-one")) != 1 || len(f.mb.deliveriesFor("sibling")) != 1 {
				t.Fatal("certified owner lost room routing")
			}
		})
	}
}

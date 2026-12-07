package wsremote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoomAttachmentTransportCapabilityRecheck(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	held := f.hold(t)
	f.approve(t, held)
	var row RoomSyncRow
	rows, _ := f.s.PendingRoomSync("dev-one", 0)
	for _, r := range rows {
		if r.Kind == "room_sync_event" {
			row = r
		}
	}
	bf := newBridgeTestFixture(t, false)
	bridge := &Bridge{opts: BridgeOptions{Store: bf.store}}
	bridge.room.slots.Store(&roomSlotSnapshot{attachments: f.attachSlots})
	raw, err := bridge.roomAttachmentPayload(row)
	if err != nil || !strings.Contains(string(raw), "\"attachments\"") {
		t.Fatalf("capable %s %v", raw, err)
	}
	bridge.room.slots.Store(&roomSlotSnapshot{})
	raw, err = bridge.roomAttachmentPayload(row)
	if err != nil || strings.Contains(string(raw), "\"attachments\"") || !strings.Contains(string(raw), "[attachment: shared.txt]") {
		t.Fatalf("downgraded %s %v", raw, err)
	}
	if !strings.Contains(string(row.PayloadJSON), "\"attachments\"") {
		t.Fatal("durable row mutated")
	}

	engine := &MeshEngine{}
	features := map[string]map[string]bool{rfHostB: {"attachments": true}, rfHostC: {"attachments": true}}
	engine.peerFeatures.Store(&features)
	for _, mesh := range meshRows(t, f.s) {
		if mesh.Kind != "room_event" {
			continue
		}
		if engine.roomAttachmentBlocked(mesh) {
			t.Fatal("capable peer blocked")
		}
		engine.peerFeatures.Store(&map[string]map[string]bool{})
		if !engine.roomAttachmentBlocked(mesh) {
			t.Fatal("downgraded peer got descriptors")
		}
		engine.peerFeatures.Store(&features)
	}
	plain := roomTestPayloads()[2]
	wire, err := EncodeMeshPayload(plain)
	if err != nil {
		t.Fatal(err)
	}
	engine.peerFeatures.Store(&map[string]map[string]bool{})
	if engine.roomAttachmentBlocked(MeshOutboxRow{Kind: "room_event", PayloadJSON: wire, PeerHostID: rfHostB}) {
		t.Fatal("plain room event blocked")
	}
}

func TestRoomHumanAttachmentCompletionPreservesOriginalDescriptors(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	bf := newBridgeTestFixture(t, false)
	bridge := &Bridge{opts: BridgeOptions{Store: bf.store}, roomSync: bridgeRoomSync{mailbox: f.s}}
	bridge.room.slots.Store(&roomSlotSnapshot{account: map[string]bool{"slot-two": true}})
	original := bridgeTestMessage("human-complete", f.manifest.ConvID, "alpha")
	original.ConvKind = Group
	original.Text = "original phone message"
	original.Attachments = append(original.Attachments, attachmentWireDescriptor())
	job := attachJob{Request: attachJobRequest{Device: original, SlotID: "slot-two", Text: "receiver path that must never echo"}}
	if err := bridge.completeDeviceAttachment(job, nil); err != nil {
		t.Fatal(err)
	}
	echoes := f.roomSyncEvents(t, "dev-one")
	if len(echoes) != 1 || len(echoes[0].Attachments) != 1 || !strings.HasPrefix(echoes[0].Text, original.Text+"\n") || strings.Contains(echoes[0].Text, job.Request.Text) {
		t.Fatalf("completion echo %+v", echoes)
	}
	want, _ := json.Marshal(original.Attachments)
	got, _ := json.Marshal(echoes[0].Attachments)
	if string(want) != string(got) {
		t.Fatal("opaque descriptors changed")
	}
	if f.blobs.count() != 0 {
		t.Fatal("human completion uploaded again")
	}
}

package wsremote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsattach"
)

type roomAttachFixture struct {
	*roomFanoutFixture
	blobs       *attachmentMemoryBlobs
	req         AttachSendRequest
	attachSlots []RoomOwnerSlot
	manifest    RoomManifest
}

func newRoomAttachFixture(t *testing.T, remote bool) *roomAttachFixture {
	t.Helper()
	f := &roomAttachFixture{roomFanoutFixture: newRoomFanoutFixture(t), blobs: &attachmentMemoryBlobs{blobs: map[string][]byte{}},
		attachSlots: []RoomOwnerSlot{{DeviceID: "dev-one", SlotID: "slot-one"}}}
	f.bindAll("alpha", "beta")
	members := []RoomMember{{rfHostA, "alpha", "Alpha", false}, {rfHostA, "beta", "Beta", false}}
	if remote {
		members = append(members, RoomMember{rfHostB, "gamma", "Gamma", false}, RoomMember{rfHostC, "delta", "Delta", false})
	}
	f.manifest = rfManifest("room:files", "Files", 1, 12, members...)
	if err := f.s.UpsertRoomManifest("slot-one", f.manifest); err != nil {
		t.Fatal(err)
	}
	f.drainMesh()
	f.req = AttachSendRequest{SessionReplyID: "alpha", Handle: f.browserGroupHandle("dev-one", f.manifest.ConvID, "alpha", "seed-files", "hi"), Roots: []string{t.TempDir()}}
	path := filepath.Join(f.req.Roots[0], "sample.txt")
	attachmentWrite(t, path, []byte("frozen room bytes"))
	f.req.Content = "room file " + attachmentTag(path)
	f.setFeature(rfHostB, "attachments", true)
	f.setFeature(rfHostC, "attachments", true)
	f.configureAttach()
	return f
}
func (f *roomAttachFixture) configureAttach() {
	f.s.SetAttachmentContext(AttachmentContext{BlobStore: f.blobs, Capable: func() bool { return true }, AttachOwnerSlots: func() []RoomOwnerSlot { return f.attachSlots }})
}
func (f *roomAttachFixture) hold(t *testing.T) transferRecord {
	t.Helper()
	result, err := f.s.SendReplyAttachments(f.req)
	if err != nil {
		t.Fatal(err)
	}
	if result.TransferID == "" || result.TransferStatus != "pending_approval" {
		t.Fatalf("hold: %+v", result)
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.transfers[result.TransferID]
}
func (f *roomAttachFixture) approve(t *testing.T, held transferRecord) {
	t.Helper()
	if err := f.s.DecideTransfer("slot-one", transferDecision(held, "approve")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
		t.Fatal(err)
	}
	if transferStatus(t, f.s, held.ID) != "delivered" {
		t.Fatal("not delivered")
	}
	transferAssertPurged(t, f.s, held.ID)
	transferAssertNotice(t, f.s, held.ID, "delivered")
}
func TestRoomAttachmentsSingleApprovalAndBoundRecipients(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	held := f.hold(t)
	if held.Route != "room" || len(held.Recipients) != 2 {
		t.Fatalf("recipients: %+v", held)
	}
	if len(f.roomMeshEvents(t)) != 0 || len(f.mb.deliveriesFor("beta")) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 {
		t.Fatal("hold leaked")
	}
	for _, device := range []string{"dev-one", "dev-two"} {
		rows, err := f.s.PendingRoomSync(device, 0)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, r := range rows {
			if r.Kind == "transfer_approval_request" {
				count++
				request, err := ParseTransferApprovalRequest(r.PayloadJSON)
				if err != nil || len(request.Recipients) != 2 || request.RoomTitle != "Files" {
					t.Fatalf("request: %+v %v", request, err)
				}
			}
		}
		want := 0
		if device == "dev-one" {
			want = 1
		}
		if count != want {
			t.Fatalf("requests %s: %d", device, count)
		}
	}
	// Add sessions both on a bound host and an entirely new host after approval request.
	f.manifest.ManifestRev++
	f.manifest.Members = append(f.manifest.Members, RoomMember{rfHostB, "newbeta", "New", false}, RoomMember{"host-new", "newhost", "NewHost", false})
	f.setFeature("host-new", "daemon_room_fanout", true)
	f.setFeature("host-new", "attachments", true)
	if err := f.s.UpsertRoomManifest("slot-one", f.manifest); err != nil {
		t.Fatal(err)
	}
	f.approve(t, held)
	events := f.roomMeshEvents(t)
	if len(events) != 2 || len(events["host-new"]) != 0 {
		t.Fatalf("widened hosts: %+v", events)
	}
	for host, list := range events {
		ev := list[0]
		if len(ev.Attachments) != 1 || len(ev.AttachmentRecipients) != 1 || ev.AttachmentRecipients[0].HostID != host || ev.AttachmentRecipients[0].SessionReplyID == "newbeta" {
			t.Fatalf("binding: %+v", ev)
		}
		if strings.Contains(ev.Text, f.req.Roots[0]) || wsattach.Parse(ev.Text)[0].ID != ev.Attachments[0].AttachID {
			t.Fatal("sender path or invalid wire tag")
		}
	}
	local := f.mb.deliveriesFor("beta")
	if len(local) != 1 || !strings.Contains(local[0].Envelope.Content, f.req.Content) {
		t.Fatalf("same-host text: %+v", local)
	}
	for _, device := range []string{"dev-one", "dev-two"} {
		echoes := f.roomSyncEvents(t, device)
		want := 0
		if device == "dev-one" {
			want = 1
		}
		if len(echoes) != 1 || len(echoes[0].Attachments) != want || echoes[0].Text != "room file [attachment: shared.txt]" {
			t.Fatalf("echo %s: %+v", device, echoes)
		}
	}
}
func TestRoomAttachmentsCapabilityFailureBeforeSnapshot(t *testing.T) {
	for _, which := range []string{"peer", "owner"} {
		t.Run(which, func(t *testing.T) {
			f := newRoomAttachFixture(t, true)
			if which == "peer" {
				f.setFeature(rfHostB, "attachments", false)
			} else {
				f.attachSlots = nil
			}
			// A missing source proves capability refusal preceded filesystem resolution.
			f.req.Content = attachmentTag(filepath.Join(f.req.Roots[0], "missing.txt"))
			_, err := f.s.SendReplyAttachments(f.req)
			code(t, err, AttachmentUnavailable)
			if len(f.s.transfers) != 0 || f.blobs.count() != 0 {
				t.Fatal("preflight wrote transfer")
			}
			if _, err := os.Stat(filepath.Join(f.dir, "transfers")); !os.IsNotExist(err) {
				t.Fatalf("snapshot happened: %v", err)
			}
		})
	}
}
func TestRoomAttachmentsGatedReleaseAndRestartStatus(t *testing.T) {
	for _, gate := range []string{"paused", "hop_limit", "loop_breaker", "incapable", "removed"} {
		t.Run(gate, func(t *testing.T) {
			f := newRoomAttachFixture(t, true)
			held := f.hold(t)
			expected := gate
			switch gate {
			case "paused":
				f.manifest.Paused = true
			case "hop_limit":
				f.manifest.HopBudget = 1
				f.s.mu.Lock()
				st := f.s.rooms.manifests[f.manifest.ConvID]
				st.HopCount = 1
				if err := f.s.roomWrite(&st, nil, nil, nil); err != nil {
					t.Fatal(err)
				}
				f.s.mu.Unlock()
			case "loop_breaker":
				f.s.mu.Lock()
				detector := f.s.roomLoop(f.manifest.ConvID)
				edge := f.s.roomEdge(rfHostA, "alpha", RoomMember{rfHostB, "gamma", "Gamma", false})
				for i := 0; i < 20; i++ {
					detector.Record(edge, held.Text)
				}
				f.s.mu.Unlock()
			case "incapable":
				f.setFeature(rfHostB, "attachments", false)
				f.setFeature(rfHostC, "attachments", false)
				expected = RoomStopPeerUnsupported
			case "removed":
				f.manifest.Members = f.manifest.Members[:2]
				expected = RoomStopPeerUnsupported
			}
			f.manifest.ManifestRev++
			if err := f.s.UpsertRoomManifest("slot-one", f.manifest); err != nil {
				t.Fatal(err)
			}
			f.approve(t, held)
			if len(f.roomMeshEvents(t)) != 0 || len(f.mb.deliveriesFor("beta")) != 1 {
				t.Fatal("gated delivery targets wrong")
			}
			if echoes := f.roomSyncEvents(t, "dev-one"); len(echoes) != 1 || echoes[0].StopReason != expected || !echoes[0].ForwardingStopped {
				t.Fatalf("stopped echo: %+v", echoes)
			}
			f.s.mu.Lock()
			notice := f.s.transferNotices["transfer-"+held.ID].Text
			f.s.mu.Unlock()
			if !strings.Contains(notice, "stop_reason="+expected) || !strings.Contains(notice, rfHostB+"/gamma") {
				t.Fatal(notice)
			}
			// Drain all status rows, then reopen: the original skipped list must survive.
			for _, device := range []string{"dev-one", "dev-two"} {
				rows, _ := f.s.PendingRoomSync(device, 0)
				for _, r := range rows {
					if err := f.s.RoomSyncAccepted(r.Seq); err != nil {
						t.Fatal(err)
					}
				}
			}
			f.reopen(t)
			f.configureAttach()
			if err := f.s.DecideTransfer("slot-one", transferDecision(held, "approve")); err != nil {
				t.Fatal(err)
			}
			rows, _ := f.s.PendingRoomSync("dev-one", 0)
			found := false
			for _, r := range rows {
				if r.Kind == "transfer_approval_status" {
					status, err := ParseTransferApprovalStatus(r.PayloadJSON)
					if err != nil || status.Status != "delivered" || status.Reason != expected || len(status.Skipped) != 2 {
						t.Fatalf("restored status %+v %v", status, err)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("no terminal status")
			}
		})
	}
}
func TestRoomAttachmentsDenyExpiryAndLocalOnly(t *testing.T) {
	for _, outcome := range []string{"deny", "expiry"} {
		t.Run(outcome, func(t *testing.T) {
			f := newRoomAttachFixture(t, true)
			held := f.hold(t)
			if outcome == "deny" {
				if err := f.s.DecideTransfer("slot-one", transferDecision(held, "deny")); err != nil {
					t.Fatal(err)
				}
			} else if err := f.s.ExpireTransfers(held.ExpiresAt); err != nil {
				t.Fatal(err)
			}
			if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
				t.Fatal(err)
			}
			if len(f.roomMeshEvents(t)) != 0 || len(f.mb.deliveriesFor("beta")) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 || f.blobs.count() != 0 {
				t.Fatal("denial leaked held message")
			}
			transferAssertPurged(t, f.s, held.ID)
			want := "denied"
			if outcome == "expiry" {
				want = "expired"
			}
			transferAssertNotice(t, f.s, held.ID, want)
		})
	}
	for _, upload := range []bool{false, true} {
		t.Run(map[bool]string{false: "local-no-owner", true: "local-owner"}[upload], func(t *testing.T) {
			f := newRoomAttachFixture(t, false)
			if !upload {
				f.attachSlots = nil
			}
			result, err := f.s.SendReplyAttachments(f.req)
			if err != nil || result.TransferID != "" || len(f.s.transfers) != 0 {
				t.Fatalf("local send %+v %v", result, err)
			}
			if len(f.mb.deliveriesFor("beta")) != 1 || !strings.Contains(f.mb.deliveriesFor("beta")[0].Envelope.Content, f.req.Content) {
				t.Fatal("same-PC text lost")
			}
			want := 0
			if upload {
				want = 1
			}
			if f.blobs.count() != want {
				t.Fatal("wrong upload count")
			}
			echoes := f.roomSyncEvents(t, "dev-one")
			if len(echoes) != 1 || len(echoes[0].Attachments) != want || echoes[0].Text != "room file [attachment: shared.txt]" {
				t.Fatalf("local echo %+v", echoes)
			}
		})
	}
}
func TestRoomHumanAttachmentsEchoWithoutUpload(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	// Sending owner is dev-two, attachment owner is dev-one.
	descriptor := attachmentWireDescriptor()
	message := MessageEnvelope{EventID: "human-files", ConvID: f.manifest.ConvID, ConvKind: Group, Sender: "Owner", Text: "from phone", Attachments: []wsattach.Descriptor{descriptor}}
	f.owners = append(f.owners, RoomOwnerSlot{"dev-old", "slot-old"})
	if err := f.s.RoomHumanMessage("slot-two", message); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RoomHumanMessage("slot-two", message); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"dev-one", "dev-old"} {
		echoes := f.roomSyncEvents(t, device)
		want := 0
		if device == "dev-one" {
			want = 1
		}
		if len(echoes) != 1 || len(echoes[0].Attachments) != want || echoes[0].Text != "from phone\n[attachment: note.txt]" || echoes[0].Role != "human" {
			t.Fatalf("%s echo %+v", device, echoes)
		}
	}
	if len(f.roomSyncEvents(t, "dev-two")) != 0 || f.blobs.count() != 0 || len(f.roomMeshEvents(t)) != 0 {
		t.Fatal("human echo reuploaded or reforwarded")
	}
	// Marshal check: old slots must not see even an empty attachments member.
	rows, _ := f.s.PendingRoomSync("dev-old", 0)
	for _, r := range rows {
		var raw map[string]json.RawMessage
		json.Unmarshal(r.PayloadJSON, &raw)
		if _, ok := raw["attachments"]; ok {
			t.Fatal("old slot descriptors")
		}
	}
}

func TestRoomAttachmentsReleaseTransactionRollback(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	held := f.hold(t)
	if err := f.s.DecideTransfer("slot-one", transferDecision(held, "approve")); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	_, err := f.s.conn.ExecContext(context.Background(), "CREATE TRIGGER reject_room_result BEFORE INSERT ON remote_room_transfer_results BEGIN SELECT RAISE(ABORT,'injected room result failure'); END")
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.roomMeshEvents(t)) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 || len(f.mb.deliveriesFor("beta")) != 0 {
		t.Fatal("rolled-back release published room delivery")
	}
	f.s.mu.Lock()
	state := f.s.rooms.manifests[f.manifest.ConvID]
	_, published := f.s.rooms.events[held.ID]
	f.s.mu.Unlock()
	if state.HopCount != 0 || published {
		t.Fatal("rolled-back release published room state")
	}
	if transferStatus(t, f.s, held.ID) != "failed" {
		t.Fatal("failed transaction outcome missing")
	}
	transferAssertPurged(t, f.s, held.ID)
	transferAssertNotice(t, f.s, held.ID, "failed")
}

func TestRoomAttachmentsPartialCapabilityRelease(t *testing.T) {
	f := newRoomAttachFixture(t, true)
	held := f.hold(t)
	f.setFeature(rfHostB, "attachments", false)
	f.approve(t, held)
	events := f.roomMeshEvents(t)
	if len(events) != 1 || len(events[rfHostC]) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
		t.Fatalf("partial release %+v", events)
	}
	echoes := f.roomSyncEvents(t, "dev-one")
	if len(echoes) != 1 || echoes[0].ForwardingStopped || echoes[0].StopReason != RoomStopPeerUnsupported || len(echoes[0].SkippedHosts) != 1 {
		t.Fatalf("partial echo %+v", echoes)
	}
	f.s.mu.Lock()
	skipped := f.s.transfers[held.ID].Skipped
	f.s.mu.Unlock()
	if len(skipped) != 1 || skipped[0].HostID != rfHostB {
		t.Fatalf("partial skipped %+v", skipped)
	}
}

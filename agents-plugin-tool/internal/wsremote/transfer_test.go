package wsremote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type transferFixture struct {
	*meshFixture
	blobs                *attachmentMemoryBlobs
	req                  AttachSendRequest
	slots                []RoomOwnerSlot
	capable, peerCapable bool
}

func newTransferFixture(t *testing.T) *transferFixture {
	t.Helper()
	f := &transferFixture{meshFixture: newMeshFixture(t, ManualPoll), blobs: &attachmentMemoryBlobs{blobs: map[string][]byte{}}, slots: []RoomOwnerSlot{{"device-a", "slot-a"}, {"device-b", "slot-b"}}, capable: true, peerCapable: true}
	f.req = AttachSendRequest{SessionReplyID: "local", Handle: f.s.MeshPeers("local")[0].Address, Roots: []string{t.TempDir()}}
	attachmentWrite(t, filepath.Join(f.req.Roots[0], "original.txt"), []byte("original frozen content"))
	f.req.Content = strings.Repeat("界", 300) + " " + attachmentTag(filepath.Join(f.req.Roots[0], "original.txt"))
	f.configureTransfer()
	return f
}
func (f *transferFixture) configureTransfer() {
	f.s.SetAttachmentContext(AttachmentContext{BlobStore: f.blobs, Capable: func() bool { return f.capable }, AttachOwnerSlots: func() []RoomOwnerSlot { return append([]RoomOwnerSlot(nil), f.slots...) }})
	f.s.SetRoomContext(RoomContext{HostID: "host-local", HostLabel: func(h string) string { return h }, PeerHasFeature: func(h, feature string) bool { return h == "host-peer" && feature == "attachments" && f.peerCapable }})
}
func (f *transferFixture) hold(t *testing.T) transferRecord {
	t.Helper()
	r, err := f.s.SendReplyAttachments(f.req)
	if err != nil {
		t.Fatal(err)
	}
	if r.TransferStatus != "pending_approval" || r.TransferID == "" {
		t.Fatalf("held result: %+v", r)
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.transfers[r.TransferID]
}
func transferDecision(t transferRecord, decision string) TransferApprovalDecision {
	d := TransferApprovalDecision{V: 1, Type: "transfer_approval_decision", TransferID: t.ID, Decision: decision, TS: stamp(t.CreatedAt)}
	for _, a := range t.Attachments {
		d.SHA256 = append(d.SHA256, a.SHA256)
	}
	for _, r := range t.Recipients {
		d.Recipients = append(d.Recipients, TransferDecisionRecipient{r.HostID, r.SessionReplyID})
	}
	return d
}
func transferStatus(t *testing.T, s *Store, id string) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transfers[id].Status
}
func transferAssertPurged(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := os.Stat(s.transferDir(id)); !os.IsNotExist(err) {
		t.Fatalf("snapshot retained: %v", err)
	}
}
func transferAssertNotice(t *testing.T, s *Store, id, status string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.transferNotices["transfer-"+id]
	text := n.Text
	if !ok || !strings.Contains(text, "[ws transfer "+id+"] "+status+":") || strings.Contains(text, s.dir) {
		t.Fatalf("notice: %+v", n)
	}
	if len(s.transferNotices) != 1 {
		t.Fatalf("notice count: %d", len(s.transferNotices))
	}
}
func TestTransferMeshSnapshotApprovalReleaseAndReceipt(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprint(remove), func(t *testing.T) {
			f := newTransferFixture(t)
			held := f.hold(t)
			source := filepath.Join(f.req.Roots[0], "original.txt")
			if remove {
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			} else {
				attachmentWrite(t, source, []byte("mutated"))
			}
			info, err := os.Stat(held.Attachments[0].SnapshotPath)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatalf("snapshot permissions: %v %v", info, err)
			}
			if err = f.s.DecideTransfer("slot-a", transferDecision(held, "approve")); err != nil {
				t.Fatal(err)
			}
			if err = f.s.DecideTransfer("slot-b", transferDecision(held, "deny")); err != nil {
				t.Fatal(err)
			}
			if got := transferStatus(t, f.s, held.ID); got != "approved" {
				t.Fatal(got)
			}
			rows, err := f.s.PendingRoomSync("device-b", 0)
			if err != nil {
				t.Fatal(err)
			}
			var echoed TransferApprovalStatus
			for _, r := range rows {
				if r.Kind == "transfer_approval_status" {
					echoed, err = ParseTransferApprovalStatus(r.PayloadJSON)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if echoed.Status != "approved" || echoed.DecidedBy != "slot-a" {
				t.Fatalf("second owner echo: %+v", echoed)
			}
			if err = f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
				t.Fatal(err)
			}
			if err = f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
				t.Fatal(err)
			}
			mesh := meshRows(t, f.s)
			if len(mesh) != 1 || mesh[0].Kind != "attach_mail" {
				t.Fatalf("mesh rows: %+v", mesh)
			}
			p := meshPayload(t, mesh[0])
			mail := p.AttachMail
			if mail.TransferID != held.ID || strings.Contains(mail.Text, source) || len(wsattach.Parse(mail.Text)) != 1 {
				t.Fatalf("wire: %+v", mail)
			}
			if strings.Contains(string(mesh[0].PayloadJSON), "snapshot_path") {
				t.Fatal("snapshot path on wire")
			}
			inbox := t.TempDir()
			staged, err := stageAttachment(context.Background(), f.blobs, inbox, "transfer-job", 1, mail.Attachments[0])
			if err != nil {
				t.Fatal(err)
			}
			tag := wsattach.Parse(staged)
			if len(tag) != 1 {
				t.Fatal(staged)
			}
			plain, err := os.ReadFile(tag[0].Path)
			if err != nil || !bytes.Equal(plain, []byte("original frozen content")) {
				t.Fatalf("staged bytes: %q %v", plain, err)
			}
			sum := sha256.Sum256(plain)
			if hex.EncodeToString(sum[:]) != held.Attachments[0].SHA256 {
				t.Fatal("SHA mismatch")
			}
			if got := transferStatus(t, f.s, held.ID); got != "delivered" {
				t.Fatal(got)
			}
			transferAssertPurged(t, f.s, held.ID)
			transferAssertNotice(t, f.s, held.ID, "delivered")
			if f.blobs.count() != 1 {
				t.Fatalf("duplicate uploads: %d", f.blobs.count())
			}
			if err = f.s.MeshAccepted(mesh[0].Seq); err != nil {
				t.Fatal(err)
			}
			f.s.mu.Lock()
			accepted := f.s.mesh.outbox[mesh[0].Seq]
			f.s.mu.Unlock()
			if accepted.State != "accepted" {
				t.Fatalf("attachment mail lost at acceptance: %+v", accepted)
			}
			f.reopen(t)
			f.configureTransfer()
			removed, err := f.s.MeshReceipt("host-peer", mail.MailID, "delivered", "")
			if err != nil || removed == nil {
				t.Fatalf("receipt after restart: %v %v", removed, err)
			}
			if rows := meshRows(t, f.s); len(rows) != 0 {
				t.Fatal(rows)
			}
		})
	}
}
func TestTransferImmediateRefusalBeforeSnapshot(t *testing.T) {
	for _, which := range []string{"peer", "owner", "relay"} {
		t.Run(which, func(t *testing.T) {
			f := newTransferFixture(t)
			switch which {
			case "peer":
				f.peerCapable = false
			case "owner":
				f.slots = nil
			case "relay":
				f.capable = false
			}
			_, err := f.s.SendReplyAttachments(f.req)
			var e *Error
			if !errors.As(err, &e) || e.Code != AttachmentUnavailable || strings.Contains(e.Detail, f.req.Roots[0]) {
				t.Fatalf("refusal: %v", err)
			}
			if len(f.s.transfers) != 0 {
				t.Fatal("row inserted")
			}
			if _, err = os.Stat(filepath.Join(f.dir, "transfers")); !os.IsNotExist(err) {
				t.Fatalf("snapshot dir created: %v", err)
			}
		})
	}
}
func TestTransferRequestBudgetAndAttachmentOwnerFilter(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	rows, err := f.s.PendingRoomSync("device-a", 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	env, err := ParseTransferApprovalRequest(rows[0].PayloadJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(env.TextPreview)) != 280 || env.TransferID != held.ID {
		t.Fatalf("preview: %+v", env)
	}
	for _, secret := range []string{"cek", "nonce", "snapshot_path", f.req.Roots[0]} {
		if strings.Contains(string(rows[0].PayloadJSON), secret) {
			t.Fatal("approval leaks " + secret)
		}
	}
	rows, err = f.s.PendingRoomSync("room-only-device", 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("non-attachment slot got request: %v %v", rows, err)
	}
	// Validate the bridge's actual owner filter with an attachments-only slot.
	bf := newBridgeTestFixture(t, false)
	b := &Bridge{opts: BridgeOptions{Store: bf.store}}
	b.room.slots.Store(&roomSlotSnapshot{attachments: f.slots})
	if !b.roomSyncOwner(PairedDevice{DeviceID: "device-a", SlotID: "slot-a"}, RoomSyncRow{SlotID: "slot-a", Kind: "transfer_approval_request"}) {
		t.Fatal("attachments-only owner omitted")
	}
}
func TestTransferBindingAndFirstDecision(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	d := transferDecision(held, "approve")
	if err := f.s.DecideTransfer("guest", d); err != nil {
		t.Fatal(err)
	}
	for _, which := range []string{"hash", "recipient"} {
		bad := transferDecision(held, "approve")
		if which == "hash" {
			bad.SHA256[0] = strings.Repeat("0", 64)
		} else {
			bad.Recipients[0].SessionReplyID = "other"
		}
		before, _ := f.s.PendingRoomSync("device-a", 0)
		if err := f.s.DecideTransfer("slot-a", bad); err != nil {
			t.Fatal(err)
		}
		after, _ := f.s.PendingRoomSync("device-a", 0)
		if len(after) != len(before)+1 || transferStatus(t, f.s, held.ID) != "pending_approval" {
			t.Fatal("mismatched decision bound")
		}
	}
	if err := f.s.DecideTransfer("slot-a", d); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DecideTransfer("slot-b", transferDecision(held, "deny")); err != nil {
		t.Fatal(err)
	}
	if transferStatus(t, f.s, held.ID) != "approved" {
		t.Fatal("later decision won")
	}
}
func TestTransferDenyExpiryFailureAndReleaseGate(t *testing.T) {
	for _, status := range []string{"denied", "expired", "failed-upload", "failed-gate"} {
		t.Run(status, func(t *testing.T) {
			f := newTransferFixture(t)
			held := f.hold(t)
			want := status
			switch status {
			case "denied":
				if err := f.s.DecideTransfer("slot-a", transferDecision(held, "deny")); err != nil {
					t.Fatal(err)
				}
			case "expired":
				if err := f.s.ExpireTransfers(held.ExpiresAt); err != nil {
					t.Fatal(err)
				}
				if err := f.s.DecideTransfer("slot-b", transferDecision(held, "approve")); err != nil {
					t.Fatal(err)
				}
			default:
				want = "failed"
				if err := f.s.DecideTransfer("slot-a", transferDecision(held, "approve")); err != nil {
					t.Fatal(err)
				}
				attempts := 0
				if status == "failed-upload" {
					f.blobs.beforePut = func() error { attempts++; return fmt.Errorf("private path %s", f.req.Roots[0]) }
				} else {
					f.gate.peerErr = refusal(PeerUnavailable, "gone")
				}
				if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
					t.Fatal(err)
				}
				if status == "failed-upload" && attempts != 3 {
					t.Fatalf("attempts %d", attempts)
				}
			}
			if got := transferStatus(t, f.s, held.ID); got != want {
				t.Fatal(got)
			}
			transferAssertPurged(t, f.s, held.ID)
			transferAssertNotice(t, f.s, held.ID, want)
			if err := f.s.ExpireTransfers(held.ExpiresAt.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			transferAssertNotice(t, f.s, held.ID, want)
		})
	}
}
func TestTransferRestartWorkerResumesAndExpires(t *testing.T) {
	for _, approved := range []bool{false, true} {
		t.Run(fmt.Sprint(approved), func(t *testing.T) {
			f := newTransferFixture(t)
			held := f.hold(t)
			if approved {
				if err := f.s.DecideTransfer("slot-a", transferDecision(held, "approve")); err != nil {
					t.Fatal(err)
				}
			} else {
				f.now = held.ExpiresAt
			}
			f.reopen(t)
			f.configureTransfer()
			ctx, cancel := context.WithCancel(context.Background())
			sink := &meshEngineNotices{}
			b := &Bridge{ctx: ctx, opts: BridgeOptions{Mailbox: f.s, Now: f.opts.Now, MeshNotices: sink}}
			done := make(chan struct{})
			go func() { defer close(done); b.transferWorker(f.s) }()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "transfer worker joined", done) })
			want := "expired"
			if approved {
				want = "delivered"
			}
			wstestutil.Wait(t, "recovered transfer terminal", func() (bool, string) { got := transferStatus(t, f.s, held.ID); return got == want, got })
			cancel()
			wstestutil.WaitSignal(t, "transfer worker stopped", done)
			transferAssertPurged(t, f.s, held.ID)
			if len(sink.matching("local", "[ws transfer "+held.ID+"] "+want+":")) != 1 {
				t.Fatal("terminal notice was not delivered once")
			}
		})
	}
}
func TestTransferConcurrentReleaseSingleUpload(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	if err := f.s.DecideTransfer("slot-a", transferDecision(held, "approve")); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.blobs.beforePut = func() error { once.Do(func() { close(entered) }); <-release; return nil }
	done := make(chan struct{})
	go func() { defer close(done); _ = f.s.ReleaseTransfer(context.Background(), held.ID) }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "release joined", done)
	})
	wstestutil.WaitSignal(t, "upload entered", entered)
	if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	wstestutil.WaitSignal(t, "release complete", done)
	if f.blobs.count() != 1 || len(meshRows(t, f.s)) != 1 {
		t.Fatal("release duplicated")
	}
}
func TestTransferRecipientSetOrder(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	held.Recipients = append(held.Recipients, TransferRecipient{"host-other", "Other", "other", "Other"})
	d := transferDecision(held, "approve")
	d.Recipients[0], d.Recipients[1] = d.Recipients[1], d.Recipients[0]
	if !transferBound(held, d) {
		t.Fatal("recipient ordering should not bind")
	}
	d.Recipients[1] = d.Recipients[0]
	if transferBound(held, d) {
		t.Fatal("duplicate recipients bound")
	}
}
func TestTransferStatusEnqueuedForEveryOwner(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	if err := f.s.DecideTransfer("slot-a", transferDecision(held, "deny")); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"device-a", "device-b"} {
		rows, _ := f.s.PendingRoomSync(device, 0)
		if len(rows) != 2 {
			t.Fatalf("status count %s: %d", device, len(rows))
		}
		var e TransferApprovalStatus
		if err := json.Unmarshal(rows[1].PayloadJSON, &e); err != nil || e.Status != "denied" || e.DecidedBy != "slot-a" {
			t.Fatalf("%+v %v", e, err)
		}
	}
}

func TestTransferRequestRevalidatesAfterSnapshot(t *testing.T) {
	f := newTransferFixture(t)
	target := TransferRecipient{"host-peer", "Peer", "remote", "Remote"}
	plan := transferRecord{Route: "mesh", SenderHost: "host-local", SenderSession: "local", Handle: f.req.Handle, ConvID: "remote", Recipients: []TransferRecipient{target}}
	validations := 0
	_, err := f.s.requestTransfer(f.req, plan, func() error {
		validations++
		if validations == 2 {
			return refusal(PeerUnavailable, "peer revoked")
		}
		return nil
	})
	code(t, err, PeerUnavailable)
	if validations != 2 || len(f.s.transfers) != 0 || f.blobs.count() != 0 {
		t.Fatal("revalidation did not fence request")
	}
	entries, err := os.ReadDir(filepath.Join(f.dir, "transfers"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("aborted request retained snapshots: %v %v", entries, err)
	}
}

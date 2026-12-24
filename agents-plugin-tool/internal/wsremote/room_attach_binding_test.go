package wsremote

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
)

func TestRoomAttachmentBindingTransition(t *testing.T) {
	for _, transition := range []string{"same-account-rejoin", "account-switch"} {
		for _, restart := range []bool{false, true} {
			for _, stage := range []string{"queued", "downloading", "prepared"} {
				name := transition + "/" + map[bool]string{false: "live", true: "restart"}[restart] + "/" + stage
				t.Run(name, func(t *testing.T) {
					f, ev := roomAttachmentInboundFixture(t)
					path := filepath.Join(t.TempDir(), BridgeDBName)
					account, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = account.Close() })
					a := accountStored{State: "member", AccountID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelayURL: "https://a.invalid"}
					if err := account.saveAccount(a, nil); err != nil {
						t.Fatal(err)
					}
					plain := []byte("old account file")
					d, sealed := inboundTestDescriptor(t, plain, 1)
					ev.Attachments = []wsattach.Descriptor{d}
					ev.Text = "old account text " + wsattach.WireTag(d.AttachID, d.Name)
					change := func() {
						if err := account.saveAccount(accountStored{State: "none"}, nil); err != nil {
							t.Fatal(err)
						}
						b := a
						if transition == "account-switch" {
							b.AccountID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
							b.RelayURL = "https://b.invalid"
						}
						if err := account.saveAccount(b, nil); err != nil {
							t.Fatal(err)
						}
					}
					changed := false
					blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
						if stage == "downloading" && !changed {
							change()
							changed = true
						}
						return io.NopCloser(bytes.NewReader(sealed)), nil
					}}
					configure := func() {
						f.s.mu.Lock()
						f.s.rooms.context.Binding = account.meshBinding
						f.s.mu.Unlock()
						f.s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, SessionInbox: func(session string) (string, bool) { return filepath.Join(f.dir, "inbox", session), true }})
					}
					configure()
					if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
						t.Fatal(err)
					}
					oldBinding := account.meshBinding()
					job, ok, _ := f.s.nextAttachJob()
					if !ok || job.Request.RoomBinding == nil || *job.Request.RoomBinding != oldBinding {
						t.Fatalf("missing binding: %+v", job)
					}
					if stage == "prepared" {
						job.Request.Ready = true
						job.Request.RoomText = map[string]string{"alpha": ev.Text, "beta": ev.Text}
						if err := f.s.saveAttachJob(job); err != nil {
							t.Fatal(err)
						}
					}
					if stage != "downloading" {
						change()
					}
					if restart {
						// Crash after the bridge committed the new binding but before
						// the mailbox observed it. Both stores must reconcile on reopen.
						if err := account.Close(); err != nil {
							t.Fatal(err)
						}
						account, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
						if err != nil {
							t.Fatal(err)
						}
						f.reopen(t)
						configure()
						job, ok, _ = f.s.nextAttachJob()
						if !ok || job.Request.RoomBinding == nil || *job.Request.RoomBinding != oldBinding {
							t.Fatalf("missing durable binding: %+v", job)
						}
					}
					bridge := &Bridge{ctx: context.Background(), opts: BridgeOptions{RetryInitial: time.Second, RetryMax: time.Minute}}
					if err := bridge.processAttachmentJob(f.s, job); err != nil {
						t.Fatal(err)
					}
					// Exercise the publication gate directly with a worker copy that passed
					// its earlier check, and an attempted late save after cleanup.
					if err := f.s.saveAttachJob(job); err != nil {
						t.Fatal(err)
					}
					if err := f.s.admitRoomEvent(context.Background(), rfHostB, ev, map[string]string{"alpha": ev.Text}, job.Request.RoomBinding); err != nil {
						t.Fatal(err)
					}
					if f.mb.totalEnqueues() != 0 || len(f.s.attachJobs) != 0 {
						t.Fatalf("stale work delivered or resurrected: deliveries=%d jobs=%d", f.mb.totalEnqueues(), len(f.s.attachJobs))
					}
					if _, ok := f.s.RoomManifest(ev.ConvID); ok {
						t.Fatal("old manifest recreated")
					}
					for _, owner := range f.owners {
						if err := f.s.QueueRoomManifestsForSlot(owner); err != nil {
							t.Fatal(err)
						}
						if len(syncRows(t, f.s, owner.DeviceID)) != 0 {
							t.Fatal("old room exposed to new account")
						}
					}
					f.reopen(t)
					configure()
					if len(f.s.attachJobs) != 0 {
						t.Fatal("cleanup did not persist")
					}
					if _, ok := f.s.RoomManifest(ev.ConvID); ok {
						t.Fatal("manifest survived restart")
					}
				})
			}
		}
	}
}

func TestRoomAttachmentLegacyUnscopedJobIsDropped(t *testing.T) {
	f, ev := roomAttachmentInboundFixture(t)
	binding := meshBinding{1, "account", "https://account.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	d, _ := inboundTestDescriptor(t, []byte("legacy"), 1)
	ev.Attachments = []wsattach.Descriptor{d}
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	job, _, _ := f.s.nextAttachJob()
	job.Request.RoomBinding = nil
	f.s.mu.Lock()
	err := f.s.saveAttachJobLocked(job, false)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	bridge := &Bridge{ctx: context.Background()}
	if err := bridge.processAttachmentJob(f.s, job); err != nil {
		t.Fatal(err)
	}
	if len(f.s.attachJobs) != 0 || f.mb.totalEnqueues() != 0 {
		t.Fatal("legacy job adopted current account")
	}
}

// Account transitions can admit a new job with the same remote event ID while
// the old worker still holds its copy. Finishing that copy must retain new work.
func TestRoomAttachmentStaleWorkerKeepsReplacement(t *testing.T) {
	f, ev := roomAttachmentInboundFixture(t)
	binding := meshBinding{1, "account-a", "https://a.invalid"}
	f.s.mu.Lock()
	f.s.rooms.context.Binding = func() meshBinding { return binding }
	f.s.mu.Unlock()
	d, _ := inboundTestDescriptor(t, []byte("replacement"), 1)
	ev.Attachments = []wsattach.Descriptor{d}
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	old, _, _ := f.s.nextAttachJob()
	binding = meshBinding{2, "account-b", "https://b.invalid"}
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	if err := f.s.deleteRoomAttachmentJob(old); err != nil {
		t.Fatal(err)
	}
	if err := f.s.saveAttachJob(old); err != nil {
		t.Fatal(err)
	}
	current, ok, _ := f.s.nextAttachJob()
	if !ok || current.Request.RoomBinding == nil || *current.Request.RoomBinding != binding {
		t.Fatalf("stale worker deleted or overwrote replacement: %+v", current)
	}
}

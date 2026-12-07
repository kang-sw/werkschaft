package wsremote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
)

func roomAttachmentInboundFixture(t *testing.T) (*roomFanoutFixture, RoomEvent) {
	t.Helper()
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "beta", "unbound")
	m := rfManifest("room:incoming", "Incoming", 1, 12, RoomMember{rfHostB, "gamma", "Gamma", false},
		RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostA, "beta", "Beta", false}, RoomMember{rfHostA, "unbound", "New member", false})
	return f, RoomEvent{OriginEventID: "origin-files", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Hop: 1, Manifest: m,
		AttachmentRecipients: []RoomAttachmentRecipient{{rfHostA, "alpha"}, {rfHostA, "beta"}}}
}

func TestRoomAttachmentStagingIsolationDedupeAndRestart(t *testing.T) {
	f, ev := roomAttachmentInboundFixture(t)
	d, sealed := inboundTestDescriptor(t, []byte("room incoming file"), 1)
	d2, sealed2 := inboundTestDescriptor(t, []byte("appended descriptor"), 2)
	ev.Attachments = []wsattach.Descriptor{d, d2}
	ev.Text = "incoming " + wsattach.WireTag(d.AttachID, d.Name)
	blobs := &inboundTestBlobs{get: func(_ context.Context, id string, _ int64) (io.ReadCloser, error) {
		data := sealed
		if id == d2.BlobID {
			data = sealed2
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}}
	configure := func() {
		f.s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, SessionInbox: func(session string) (string, bool) { return filepath.Join(f.dir, "inbox", session), true }})
	}
	configure()
	for i := 0; i < 2; i++ {
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
			t.Fatal(err)
		}
	}
	if blobs.calls.Load() != 0 || f.mb.totalEnqueues() != 0 || len(f.s.attachJobs) != 1 {
		t.Fatal("receive loop downloaded or admitted")
	}
	// Restart with the job still pending; it must retain its source and target list.
	f.reopen(t)
	configure()
	job, ok, _ := f.s.nextAttachJob()
	if !ok || job.ID != ev.OriginEventID || job.Source != attachJobRoom {
		t.Fatalf("restored job %+v", job)
	}
	bridge := &Bridge{ctx: context.Background(), opts: BridgeOptions{RetryInitial: time.Second, RetryMax: time.Minute}}
	if err := bridge.processAttachmentJob(f.s, job); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, session := range []string{"alpha", "beta"} {
		deliveries := f.mb.deliveriesFor(session)
		if len(deliveries) != 1 {
			t.Fatalf("%s: %+v", session, deliveries)
		}
		delivery := deliveries[0]
		if delivery.ConvID != ev.ConvID || delivery.ClientID != RoomClientID || !strings.Contains(delivery.Envelope.Content, "Host-B / Gamma") {
			t.Fatalf("lost provenance %+v", delivery)
		}
		for idx, plain := range [][]byte{[]byte("room incoming file"), []byte("appended descriptor")} {
			tag := inboundTestTag(t, filepath.Join(f.dir, "inbox", session), delivery, plain, idx+1)
			if paths[tag.Path] {
				t.Fatal("path shared across session inboxes")
			}
			paths[tag.Path] = true
		}
	}
	if len(f.mb.deliveriesFor("unbound")) != 0 || blobs.calls.Load() != 4 || len(f.s.attachJobs) != 0 {
		t.Fatal("binding, downloads or job completion wrong")
	}
	if len(f.roomSyncEvents(t, "dev-one")) != 0 {
		t.Fatal("receiver emitted owner copies")
	}
	for i := 0; i < 2; i++ {
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
			t.Fatal(err)
		}
	}
	f.reopen(t)
	configure()
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
		t.Fatal(err)
	}
	if len(f.s.attachJobs) != 0 || blobs.calls.Load() != 4 || len(f.mb.deliveriesFor("alpha")) != 1 {
		t.Fatal("replayed event downloaded/delivered twice")
	}
}

func TestRoomAttachmentFailuresDeliverOnce(t *testing.T) {
	for _, failure := range []string{"expired", "integrity", "transient"} {
		t.Run(failure, func(t *testing.T) {
			f, ev := roomAttachmentInboundFixture(t)
			d, sealed := inboundTestDescriptor(t, []byte("attachment bytes"), 1)
			ev.Attachments = []wsattach.Descriptor{d}
			ev.Text = wsattach.WireTag(d.AttachID, d.Name)
			blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
				switch failure {
				case "expired":
					return nil, wsblob.ErrBlobNotFound
				case "transient":
					return nil, errors.New("relay offline")
				default:
					corrupt := append([]byte(nil), sealed...)
					corrupt[0] ^= 1
					return io.NopCloser(bytes.NewReader(corrupt)), nil
				}
			}}
			f.s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, SessionInbox: func(session string) (string, bool) { return filepath.Join(f.dir, "inbox", session), true }})
			if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
				t.Fatal(err)
			}
			bridge := &Bridge{ctx: context.Background(), opts: BridgeOptions{RetryInitial: time.Second, RetryMax: time.Minute}}
			j, _, _ := f.s.nextAttachJob()
			if err := bridge.processAttachmentJob(f.s, j); err != nil {
				t.Fatal(err)
			}
			if failure == "transient" {
				if f.mb.totalEnqueues() != 0 {
					t.Fatal("retry prematurely delivered")
				}
				f.advance(attachJobLifetime)
				j, ok, _ := f.s.nextAttachJob()
				if !ok {
					t.Fatal("expiry retry not due")
				}
				if err := bridge.processAttachmentJob(f.s, j); err != nil {
					t.Fatal(err)
				}
			}
			want := "[attachment expired:"
			if failure == "integrity" {
				want = "[attachment rejected:"
			}
			if failure == "transient" {
				want = "[attachment unavailable:"
			}
			for _, session := range []string{"alpha", "beta"} {
				deliveries := f.mb.deliveriesFor(session)
				if len(deliveries) != 1 || !strings.Contains(deliveries[0].Envelope.Content, want) || wsattach.HasTags(deliveries[0].Envelope.Content) {
					t.Fatalf("failure delivery %+v", deliveries)
				}
			}
			if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
				t.Fatal(err)
			}
			if len(f.s.attachJobs) != 0 {
				t.Fatal("failed attachments were requeued")
			}
		})
	}
}

func TestRoomAttachmentBindingStrictWireAndLegacyIgnore(t *testing.T) {
	_, ev := roomAttachmentInboundFixture(t)
	ev.Attachments = []wsattach.Descriptor{attachmentWireDescriptor()}
	p := MeshPayload{V: 1, Kind: "room_event", SentAt: stamp(testTime), RoomEvent: &ev}
	wire, err := EncodeMeshPayload(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, disposition, err := decodePreRoomMeshPayload(wire); err != nil || disposition != MeshIgnore {
		t.Fatalf("frozen peer %v %v", disposition, err)
	}
	for _, mutate := range []func(*RoomEvent){
		func(e *RoomEvent) { e.AttachmentRecipients = nil },
		func(e *RoomEvent) { e.AttachmentRecipients = append(e.AttachmentRecipients, e.AttachmentRecipients[0]) },
		func(e *RoomEvent) { e.AttachmentRecipients = []RoomAttachmentRecipient{{rfHostA, "unknown"}} },
		func(e *RoomEvent) { e.Attachments = nil },
	} {
		copy := ev
		copy.AttachmentRecipients = append([]RoomAttachmentRecipient(nil), ev.AttachmentRecipients...)
		mutate(&copy)
		if copy.Validate() == nil {
			t.Fatalf("invalid binding accepted %+v", copy)
		}
	}
}

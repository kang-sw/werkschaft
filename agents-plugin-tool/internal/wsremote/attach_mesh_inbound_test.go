package wsremote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func inboundTestMeshMail(d wsattach.Descriptor, text string) MeshAttachMail {
	return MeshAttachMail{MailID: strings.Repeat("a", 32), FromSession: "session", FromLabel: "sender",
		ToSession: "session", Text: text, TransferID: strings.Repeat("b", 32), Hops: 1, Attachments: []wsattach.Descriptor{d}}
}

func TestAttachmentMeshWireTagsRewriteInPlaceAndReplay(t *testing.T) {
	a, b := newMeshEnginePair(t)
	plain := []byte("mesh attachment")
	d, sealed := inboundTestDescriptor(t, plain, 1)
	blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(sealed)), nil
	}}
	b.mailbox.SetAttachmentContext(inboundTestContext(b.bridgeTestFixture, blobs))
	wire := wsattach.WireTag(d.AttachID, d.Name)
	text := "before " + wire + " after\n`" + wire + "`\n```xml\n" + wire + "\n```"
	mail := inboundTestMeshMail(d, text)
	host := b.store.HostIdentity().HostID
	send := func() {
		t.Helper()
		if err := a.bridge.mesh.call(context.Background(), func(context.Context) error {
			return a.bridge.mesh.sendPayload(host, MeshPayload{Kind: "attach_mail", AttachMail: &mail})
		}); err != nil {
			t.Fatal(err)
		}
	}
	send()
	got := inboundTestDelivery(t, b.bridgeTestFixture)
	inbox, _ := inboundTestContext(b.bridgeTestFixture, blobs).SessionInbox("session")
	tags := wsattach.Parse(got.Envelope.Content)
	if len(tags) != 1 {
		t.Fatalf("unexpected tags: %s", got.Envelope.Content)
	}
	tag := inboundTestTag(t, inbox, got, plain, 1)
	receiver := wsattach.ReceiverTag(tag.Path, tag.Name, tag.Mime, tag.Size)
	if !strings.Contains(got.Envelope.Content, "before "+receiver+" after") ||
		!strings.Contains(got.Envelope.Content, "`"+wire+"`\n```xml\n"+wire+"\n```") {
		t.Fatal(got.Envelope.Content)
	}
	inboundTestEmpty(t, b.mailbox)
	// Send a new encrypted envelope carrying the same mail id. The receive loop
	// must reach it before asserting that it caused no additional blob work.
	send()
	if err := a.bridge.mesh.call(context.Background(), func(context.Context) error {
		probe := MeshMail{MailID: strings.Repeat("c", 32), FromSession: "session", FromLabel: "sender", ToSession: "session", Text: "ordered probe", Hops: 1}
		return a.bridge.mesh.sendPayload(host, MeshPayload{Kind: "mail", Mail: &probe})
	}); err != nil {
		t.Fatal(err)
	}
	probe := inboundTestDelivery(t, b.bridgeTestFixture)
	if probe.EventID == mail.MailID || !strings.HasSuffix(probe.Envelope.Content, "ordered probe") {
		t.Fatal(probe)
	}
	if blobs.calls.Load() != 1 {
		t.Fatalf("replay downloads: %d", blobs.calls.Load())
	}
	inboundTestEmpty(t, b.mailbox)
}

func TestAttachmentMeshUnknownTargetDoesNotDownloadAndReceipts(t *testing.T) {
	a, b := newMeshEnginePair(t)
	d, _ := inboundTestDescriptor(t, []byte("unused"), 1)
	blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
		t.Error("unknown target downloaded")
		return nil, errors.New("unexpected Get")
	}}
	b.mailbox.SetAttachmentContext(inboundTestContext(b.bridgeTestFixture, blobs))
	mail := inboundTestMeshMail(d, wsattach.WireTag(d.AttachID, d.Name))
	mail.ToSession = "unknown"
	if err := a.bridge.mesh.call(context.Background(), func(context.Context) error {
		return a.bridge.mesh.sendPayload(b.store.HostIdentity().HostID, MeshPayload{Kind: "attach_mail", AttachMail: &mail})
	}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "normal mesh refusal receipt", func() (bool, string) {
		a.mailbox.mu.Lock()
		defer a.mailbox.mu.Unlock()
		// Receiver's durable admission is the witness; a refused receipt is
		// independently drained by the mesh actor, just like ordinary mail.
		b.mailbox.mu.Lock()
		defer b.mailbox.mu.Unlock()
		for _, ad := range b.mailbox.mesh.admissions {
			if ad.Request.MailID == mail.MailID {
				return ad.Status == "refused" && ad.Reason == "not_remote_bound", fmt.Sprintf("%+v", ad.result(false))
			}
		}
		return false, "no refusal yet"
	})
	inboundTestEmpty(t, b.mailbox)
	if blobs.calls.Load() != 0 || len(b.deliveries) != 0 {
		t.Fatal("unknown target staged/delivered")
	}
	// Receipt JSON is built by the existing path, even if relay acceptance
	// has already removed its pending outbox row.
	b.mailbox.mu.Lock()
	var admission meshAdmission
	for _, ad := range b.mailbox.mesh.admissions {
		if ad.Request.MailID == mail.MailID {
			admission = ad
		}
	}
	row, err := b.mailbox.meshReceiptRow(admission)
	b.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	p := meshPayload(t, row)
	if p.Receipt.Status != "refused" || p.Receipt.MailID != mail.MailID {
		t.Fatal(p)
	}
}

func TestAttachmentResniffsMIMEAndSweepsOnlyWrittenInbox(t *testing.T) {
	plain := []byte("not really an image")
	d, sealed := inboundTestDescriptor(t, plain, 1)
	d.Mime, d.Kind = "image/png", "image"
	blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(sealed)), nil
	}}
	f := inboundTestStart(t, blobs)
	inbox, _ := f.opts.SessionInbox("session")
	dir := wsinbox.AttachmentsDir(inbox)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	expired := filepath.Join(dir, "0123456789abcdef-r8.bin")
	if err := os.WriteFile(expired, []byte("expired"), 0600); err != nil {
		t.Fatal(err)
	}
	old := f.now().Add(-wsinbox.StagedAttachmentMaxAge - time.Hour)
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(f.dir, "inbox", "sibling", "attachments")
	if err := os.MkdirAll(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(sibling, "0123456789abcdef-r8.bin")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(keep, old, old); err != nil {
		t.Fatal(err)
	}
	device, key := f.seed("mime-phone")
	m := bridgeTestMessage("mime", "conv", "session")
	m.Attachments = []wsattach.Descriptor{d}
	f.inbound(device, key, 1, "wire-mime", m)
	got := inboundTestDelivery(t, f)
	inboundTestTag(t, inbox, got, plain, 1)
	inboundTestEmpty(t, f.mailbox)
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired staged file retained: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("unrelated inbox swept: %v", err)
	}
}

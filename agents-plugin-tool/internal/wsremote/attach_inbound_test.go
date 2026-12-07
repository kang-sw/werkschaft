package wsremote

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type inboundTestBlobs struct {
	calls atomic.Int64
	get   func(context.Context, string, int64) (io.ReadCloser, error)
}

func (*inboundTestBlobs) Health(context.Context) (bool, int64, error) {
	return true, wsblob.MaxBlobBytes, nil
}
func (*inboundTestBlobs) Put(context.Context, string, io.ReaderAt, int64) error {
	return errors.New("unexpected Put")
}
func (b *inboundTestBlobs) Get(ctx context.Context, id string, size int64) (io.ReadCloser, error) {
	b.calls.Add(1)
	return b.get(ctx, id, size)
}

func inboundTestDescriptor(t *testing.T, plain []byte, idx int) (wsattach.Descriptor, []byte) {
	t.Helper()
	key, err := wsblob.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var sealed bytes.Buffer
	size, hash, err := wsblob.Seal(&sealed, bytes.NewReader(plain), key)
	if err != nil {
		t.Fatal(err)
	}
	mime := wsattach.Sniff(plain)
	return wsattach.Descriptor{AttachID: fmt.Sprintf("%016x", idx), BlobID: fmt.Sprintf("%032x", idx),
		CEK: wsblob.EncodeCEK(key.CEK), Nonce: wsblob.EncodeNonce(key.Nonce), SHA256: hex.EncodeToString(hash[:]),
		Name: wsattach.SanitizeName("../unsafe\u202efile.txt"), Mime: mime, Kind: wsattach.Kind(mime), Size: size}, sealed.Bytes()
}

func inboundTestContext(f *bridgeTestFixture, blobs *inboundTestBlobs) AttachmentContext {
	return AttachmentContext{BlobStore: blobs, Capable: func() bool { return true },
		SessionInbox: func(id string) (string, bool) { return filepath.Join(f.dir, "inbox", id), id == "session" }}
}
func inboundTestStart(t *testing.T, blobs *inboundTestBlobs) *bridgeTestFixture {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	f.opts.SessionInbox = func(id string) (string, bool) { return filepath.Join(f.dir, "inbox", id), id == "session" }
	f.start()
	f.mailbox.SetAttachmentContext(inboundTestContext(f, blobs))
	return f
}
func inboundTestDelivery(t *testing.T, f *bridgeTestFixture) Delivery {
	t.Helper()
	var d Delivery
	wstestutil.Wait(t, "attachment mailbox delivery", func() (bool, string) {
		select {
		case d = <-f.deliveries:
			return true, ""
		default:
			return false, "no delivery"
		}
	})
	return d
}
func inboundTestJobs(t *testing.T, s *Store, predicate func(map[string]attachJob) bool) {
	t.Helper()
	wstestutil.Wait(t, "attachment queue state", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return predicate(s.attachJobs), fmt.Sprintf("%d jobs", len(s.attachJobs))
	})
}
func inboundTestEmpty(t *testing.T, s *Store) {
	t.Helper()
	inboundTestJobs(t, s, func(jobs map[string]attachJob) bool { return len(jobs) == 0 })
}
func inboundTestTag(t *testing.T, inbox string, d Delivery, plain []byte, idx int) wsattach.Tag {
	t.Helper()
	tags := wsattach.Parse(d.Envelope.Content)
	if len(tags) < idx {
		t.Fatalf("missing receiver tags: %s", d.Envelope.Content)
	}
	tag := tags[idx-1]
	if filepath.Dir(tag.Path) != wsinbox.AttachmentsDir(inbox) || !strings.Contains(filepath.Base(tag.Path), fmt.Sprintf("-r%d.", idx)) {
		t.Fatalf("stage escaped inbox or name contract: %+v", tag)
	}
	got, err := os.ReadFile(tag.Path)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("staged bytes %q, %v", got, err)
	}
	if tag.Name != "unsafefile.txt" || tag.Mime != wsattach.Sniff(plain) || tag.Size != int64(len(plain)) {
		t.Fatalf("receiver metadata %+v", tag)
	}
	return tag
}

func TestAttachmentDeviceStagingAndDuplicateFrames(t *testing.T) {
	plain := []byte("attachment plaintext")
	d, sealed := inboundTestDescriptor(t, plain, 1)
	d2, sealed2 := inboundTestDescriptor(t, []byte("second"), 2)
	blobs := &inboundTestBlobs{get: func(_ context.Context, id string, size int64) (io.ReadCloser, error) {
		body := sealed
		if id == d2.BlobID {
			body = sealed2
		}
		if size != int64(len(body)) {
			t.Errorf("sealed size %d, want %d", size, len(body))
		}
		return io.NopCloser(bytes.NewReader(body)), nil
	}}
	f := inboundTestStart(t, blobs)
	device, key := f.seed("attach-phone")
	m := bridgeTestMessage("attachment-event", "conv", "session")
	m.Attachments = []wsattach.Descriptor{d, d2}
	f.inbound(device, key, 1, "wire1", m)
	got := inboundTestDelivery(t, f)
	inbox, _ := f.opts.SessionInbox("session")
	inboundTestTag(t, inbox, got, plain, 1)
	inboundTestTag(t, inbox, got, []byte("second"), 2)
	if !strings.Contains(got.Envelope.Content, m.Text+"\n<ws:attach") {
		t.Fatal(got.Envelope.Content)
	}
	inboundTestEmpty(t, f.mailbox)
	f.inbound(device, key, 2, "wire2", m)
	f.inbound(device, key, 3, "wire3", m)
	inboundTestEmpty(t, f.mailbox)
	if blobs.calls.Load() != 2 || len(f.deliveries) != 0 {
		t.Fatal("duplicate downloaded or delivered again")
	}
}

func TestAttachmentFailuresNeverStageUnverifiedBytes(t *testing.T) {
	plain := bytes.Repeat([]byte("abcdef"), wsblob.ChunkSize/2)
	for _, failure := range []string{"sha", "tamper", "truncated", "reordered", "extra", "404"} {
		t.Run(failure, func(t *testing.T) {
			d, sealed := inboundTestDescriptor(t, plain, 1)
			switch failure {
			case "sha":
				d.SHA256 = strings.Repeat("0", 64)
			case "tamper":
				sealed[len(sealed)-1] ^= 1
			case "truncated":
				sealed = sealed[:len(sealed)-1]
			case "reordered":
				n := wsblob.ChunkSize + wsblob.TagSize
				sealed = append(append(append([]byte(nil), sealed[n:2*n]...), sealed[:n]...), sealed[2*n:]...)
			case "extra":
				sealed = append(sealed, 0)
			}
			blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
				if failure == "404" {
					return nil, wsblob.ErrBlobNotFound
				}
				return io.NopCloser(bytes.NewReader(sealed)), nil
			}}
			f := inboundTestStart(t, blobs)
			device, key := f.seed("failure-phone")
			m := bridgeTestMessage("failure", "conv", "session")
			m.Attachments = []wsattach.Descriptor{d}
			f.inbound(device, key, 1, "wire-failure", m)
			got := inboundTestDelivery(t, f)
			notice := "[attachment rejected: unsafefile.txt (integrity check failed)]"
			if failure == "404" {
				notice = "[attachment expired: unsafefile.txt]"
			}
			if !strings.HasSuffix(got.Envelope.Content, m.Text+"\n"+notice) {
				t.Fatal(got.Envelope.Content)
			}
			inboundTestEmpty(t, f.mailbox)
			inbox, _ := f.opts.SessionInbox("session")
			files, err := filepath.Glob(filepath.Join(wsinbox.AttachmentsDir(inbox), "*"))
			if err != nil || len(files) != 0 {
				t.Fatalf("unverified staging: %v %v", files, err)
			}
		})
	}
}

func TestAttachmentTransientRetryAndExpiryUseInjectedClock(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(fmt.Sprint(expire), func(t *testing.T) {
			d, sealed := inboundTestDescriptor(t, []byte("retry body"), 1)
			var available atomic.Bool
			blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
				if !available.Load() {
					return nil, errors.New("transient relay outage")
				}
				return io.NopCloser(bytes.NewReader(sealed)), nil
			}}
			f := inboundTestStart(t, blobs)
			device, key := f.seed("retry-phone")
			m := bridgeTestMessage("retry", "conv", "session")
			m.Attachments = []wsattach.Descriptor{d}
			f.inbound(device, key, 1, "wire-retry", m)
			inboundTestJobs(t, f.mailbox, func(jobs map[string]attachJob) bool {
				for _, j := range jobs {
					return j.Attempts == 1 && j.NextAt.Equal(j.CreatedAt.Add(time.Hour))
				}
				return false
			})
			if len(f.deliveries) != 0 {
				t.Fatal("text escaped atomic attachment hold")
			}
			f.inbound(device, key, 2, "wire-replay", m)
			if blobs.calls.Load() != 1 {
				t.Fatal("duplicate bypassed backoff")
			}
			if expire {
				f.clock.Add(int64(attachJobLifetime))
			} else {
				available.Store(true)
				f.clock.Add(int64(time.Hour))
			}
			f.bridge.WakeAttachmentJobs()
			got := inboundTestDelivery(t, f)
			if expire && !strings.Contains(got.Envelope.Content, "[attachment unavailable: unsafefile.txt]") {
				t.Fatal(got.Envelope.Content)
			}
			if !expire {
				inbox, _ := f.opts.SessionInbox("session")
				inboundTestTag(t, inbox, got, []byte("retry body"), 1)
			}
			inboundTestEmpty(t, f.mailbox)
			if blobs.calls.Load() != 2 {
				t.Fatalf("attempts %d", blobs.calls.Load())
			}
		})
	}
}

func TestAttachmentDownloadDoesNotBlockBridgeActor(t *testing.T) {
	d, sealed := inboundTestDescriptor(t, []byte("held"), 1)
	entered, release := make(chan struct{}), make(chan struct{})
	blobs := &inboundTestBlobs{get: func(ctx context.Context, _ string, _ int64) (io.ReadCloser, error) {
		close(entered)
		select {
		case <-release:
			return io.NopCloser(bytes.NewReader(sealed)), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	f := inboundTestStart(t, blobs)
	device, key := f.seed("held-phone")
	m := bridgeTestMessage("held", "conv", "session")
	m.Attachments = []wsattach.Descriptor{d}
	f.inbound(device, key, 1, "wire-held", m)
	wstestutil.WaitSignal(t, "blob download entered", entered)
	// Get is now known to be held. A second frame must advance the relay
	// watermark and enter the mailbox before releasing the first download.
	next := bridgeTestMessage("unblocked", "conv", "session")
	f.inbound(device, key, 2, "wire-unblocked", next)
	got := inboundTestDelivery(t, f)
	if got.EventID != next.EventID || strings.Contains(got.Envelope.Content, "ws:attach") {
		t.Fatal(got)
	}
	if n := f.store.Watermark(bridgeWatermarkKey(f.store.ServeConfig())); n != 2 {
		t.Fatalf("watermark %d", n)
	}
	close(release)
	got = inboundTestDelivery(t, f)
	if got.EventID != m.EventID {
		t.Fatal(got)
	}
	inboundTestEmpty(t, f.mailbox)
}

func TestAttachmentRestartResumesPendingAndPreparedJobs(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(fmt.Sprint(prepared), func(t *testing.T) {
			d, sealed := inboundTestDescriptor(t, []byte("survive restart"), 1)
			entered := make(chan struct{}, 1)
			var hold atomic.Bool
			hold.Store(!prepared)
			blobs := &inboundTestBlobs{get: func(ctx context.Context, _ string, _ int64) (io.ReadCloser, error) {
				if hold.Load() {
					entered <- struct{}{}
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return io.NopCloser(bytes.NewReader(sealed)), nil
			}}
			f := inboundTestStart(t, blobs)
			device, key := f.seed("restart-phone")
			f.failAdmission.Store(prepared)
			m := bridgeTestMessage("restart", "conv", "session")
			m.Attachments = []wsattach.Descriptor{d}
			f.inbound(device, key, 1, "wire-restart", m)
			if prepared {
				wstestutil.WaitSignal(t, "prepared admission failed", f.failed)
			} else {
				wstestutil.WaitSignal(t, "pending download started", entered)
			}
			if err := f.bridge.Close(); err != nil {
				t.Fatal(err)
			}
			opts := f.mailbox.opts
			if err := f.mailbox.Close(); err != nil {
				t.Fatal(err)
			}
			var err error
			f.mailbox, err = Open(f.dir, opts)
			if err != nil {
				t.Fatal(err)
			}
			f.opts.Mailbox = f.mailbox
			hold.Store(false)
			f.failAdmission.Store(false)
			f.clock.Add(int64(time.Hour))
			f.bridge, err = NewBridge(f.opts)
			if err != nil {
				t.Fatal(err)
			}
			f.mailbox.SetAttachmentContext(inboundTestContext(f, blobs))
			if err := f.bridge.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := inboundTestDelivery(t, f)
			inbox, _ := f.opts.SessionInbox("session")
			inboundTestTag(t, inbox, got, []byte("survive restart"), 1)
			inboundTestEmpty(t, f.mailbox)
			f.inbound(device, key, 2, "wire-restart-duplicate", m)
			inboundTestEmpty(t, f.mailbox)
			wantCalls := int64(2)
			if prepared {
				wantCalls = 1
			}
			if blobs.calls.Load() != wantCalls || len(f.deliveries) != 0 {
				t.Fatal("restart duplicated download/delivery")
			}
		})
	}
}

func TestAttachmentInvalidDescriptorIsConsumed(t *testing.T) {
	blobs := &inboundTestBlobs{get: func(context.Context, string, int64) (io.ReadCloser, error) {
		t.Error("invalid descriptor downloaded")
		return nil, errors.New("unexpected")
	}}
	f := inboundTestStart(t, blobs)
	device, key := f.seed("invalid-phone")
	d, _ := inboundTestDescriptor(t, []byte("unused"), 1)
	d.Name = "../sender/path.txt"
	m := bridgeTestMessage("invalid", "conv", "session")
	m.Attachments = []wsattach.Descriptor{d}
	f.inbound(device, key, 1, "wire-invalid", m)
	if n := f.store.Watermark(bridgeWatermarkKey(f.store.ServeConfig())); n != 1 {
		t.Fatalf("invalid frame not consumed: %d", n)
	}
	found := false
	for _, env := range f.mock.take() {
		if env.Kind != TransportSendEnvelope {
			continue
		}
		raw := f.open(device, key, env)
		if raw["status"] == "rejected" && raw["reason"] == string(InvalidRequest) {
			found = true
		}
	}
	if !found || blobs.calls.Load() != 0 || len(f.deliveries) != 0 {
		t.Fatal("invalid descriptor did not reject cleanly")
	}
}

package wsremote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsblob"
)

// Exercise bridgeBlobStore and the real retrying client: the first PUT commits
// ciphertext but closes its connection before returning any response headers.
func attachmentLostResponseStore(t *testing.T, different bool) (AttachmentBlobStore, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var puts, gets atomic.Int32
	var mu sync.Mutex
	var stored []byte
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPut {
			data, err := io.ReadAll(r.Body)
			if err != nil || int64(len(data)) != r.ContentLength {
				t.Error("invalid upload", err)
			}
			if puts.Add(1) == 1 {
				stored, path = data, r.URL.Path
				if different {
					stored[len(stored)-1] ^= 1
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
				return
			}
			if r.URL.Path != path {
				t.Error("retry changed blob ID")
			}
			w.WriteHeader(http.StatusConflict)
			return
		}
		gets.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != path {
			t.Error("verification used another blob", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(stored)))
		_, _ = w.Write(stored)
	}))
	t.Cleanup(server.Close)
	client, err := wsblob.NewClient(server.URL, wsblob.Credentials{HostID: "host-local", Token: "token"}, wsblob.Options{
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	b := &Bridge{}
	b.attachment.client.Store(&bridgeAttachmentRelay{client: client})
	return bridgeBlobStore{b}, &puts, &gets
}

func TestTransferLostUploadResponse(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(strconv.FormatBool(different), func(t *testing.T) {
			f := newTransferFixture(t)
			blobs, puts, gets := attachmentLostResponseStore(t, different)
			f.s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, Capable: func() bool { return true }, AttachOwnerSlots: func() []RoomOwnerSlot { return f.slots }})
			held := f.hold(t)
			if err := f.s.DecideTransfer("slot-a", transferDecision(held, "approve")); err != nil {
				t.Fatal(err)
			}
			if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
				t.Fatal(err)
			}
			want, rows := "delivered", 1
			if different {
				want, rows = "failed", 0
			}
			if got := transferStatus(t, f.s, held.ID); got != want {
				t.Fatalf("status=%s want %s", got, want)
			}
			if got := meshRows(t, f.s); len(got) != rows {
				t.Fatalf("delivery rows: %+v", got)
			}
			transferAssertPurged(t, f.s, held.ID)
			transferAssertNotice(t, f.s, held.ID, want)
			if err := f.s.ReleaseTransfer(context.Background(), held.ID); err != nil {
				t.Fatal(err)
			}
			if puts.Load() != 2 || gets.Load() != 1 {
				t.Fatalf("repeated conflicting upload: PUT=%d GET=%d", puts.Load(), gets.Load())
			}
		})
	}
}

func TestAttachmentReplyLostUploadResponse(t *testing.T) {
	s, _, req := attachmentSendFixture(t, false)
	blobs, puts, gets := attachmentLostResponseStore(t, false)
	s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, Capable: func() bool { return true }})
	path := filepath.Join(req.Roots[0], "source.txt")
	attachmentWrite(t, path, []byte("owner reply"))
	req.Content = attachmentTag(path)
	if _, err := s.SendReplyAttachments(req); err != nil {
		t.Fatal(err)
	}
	rows := attachmentReplies(t, s)
	if len(rows) != 1 {
		t.Fatalf("reply count: %d", len(rows))
	}
	wire, err := encodeOutbox(rows[0], false)
	if err != nil {
		t.Fatal(err)
	}
	var env ReplyEnvelope
	if err := json.Unmarshal(wire, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Attachments) != 1 || env.Text != "[attachment: shared.txt]" {
		t.Fatalf("reply: %+v", env)
	}
	if puts.Load() != 2 || gets.Load() != 1 {
		t.Fatalf("PUT=%d GET=%d", puts.Load(), gets.Load())
	}
}

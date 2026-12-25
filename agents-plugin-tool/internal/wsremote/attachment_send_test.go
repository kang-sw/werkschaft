package wsremote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type attachmentMemoryBlobs struct {
	mu        sync.Mutex
	blobs     map[string][]byte
	beforePut func() error
}

func (b *attachmentMemoryBlobs) Health(context.Context) (bool, int64, error) {
	return true, wsblob.MaxBlobBytes, nil
}
func (b *attachmentMemoryBlobs) Put(_ context.Context, id string, src io.ReaderAt, n int64) error {
	if b.beforePut != nil {
		if err := b.beforePut(); err != nil {
			return err
		}
	}
	data, err := io.ReadAll(io.NewSectionReader(src, 0, n))
	if err != nil {
		return err
	}
	if int64(len(data)) != n {
		return io.ErrUnexpectedEOF
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.blobs[id] = data
	return nil
}
func (b *attachmentMemoryBlobs) Get(_ context.Context, id string, n int64) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.blobs[id]
	if !ok {
		return nil, wsblob.ErrBlobNotFound
	}
	if int64(len(data)) != n {
		return nil, wsblob.ErrLength
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (b *attachmentMemoryBlobs) count() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.blobs) }

func attachmentSendFixture(t *testing.T, local bool) (*Store, *attachmentMemoryBlobs, AttachSendRequest) {
	t.Helper()
	s := openTest(t, t.TempDir(), options(newMailbox()))
	bind(t, s, "alpha", RemoteBound)
	r := request("alpha", "conv", "inbound")
	if local {
		r.ClientID = LocalDrawerClientID
		r.TrustedLocal = true
	}
	a := admit(t, s, r)
	blobs := &attachmentMemoryBlobs{blobs: map[string][]byte{}}
	s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, Capable: func() bool { return true }})
	return s, blobs, AttachSendRequest{SessionReplyID: "alpha", Handle: a.Handle, Roots: []string{t.TempDir()}}
}
func attachmentWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func attachmentTag(path string) string {
	return fmt.Sprintf("<ws:attach path=%q name=\"shared.txt\"/>", filepath.ToSlash(path))
}
func attachmentReplies(t *testing.T, s *Store) []OutboxRow {
	t.Helper()
	rows := append(pending(t, s, "dev-test"), pending(t, s, LocalDrawerClientID)...)
	var replies []OutboxRow
	for _, r := range rows {
		if r.Kind == "reply" {
			replies = append(replies, r)
		}
	}
	return replies
}
func TestAttachmentSendEncryptedSnapshot(t *testing.T) {
	s, blobs, req := attachmentSendFixture(t, false)
	path := filepath.Join(req.Roots[0], "source-private.txt")
	original := []byte(strings.Repeat("snapshot bytes\n", 6000))
	attachmentWrite(t, path, original)
	blobs.beforePut = func() error { return os.WriteFile(path, []byte("changed after snapshot"), 0600) }
	req.Content = "Read " + attachmentTag(path)
	result, err := s.SendReplyAttachments(req)
	if err != nil || result != (AttachSendResult{}) {
		t.Fatalf("send: %+v %v", result, err)
	}
	rows := attachmentReplies(t, s)
	if len(rows) != 1 || blobs.count() != 1 {
		t.Fatalf("replies %d uploads %d", len(rows), blobs.count())
	}
	wire, err := encodeOutbox(rows[0], false)
	if err != nil {
		t.Fatal(err)
	}
	var env ReplyEnvelope
	if err = json.Unmarshal(wire, &env); err != nil {
		t.Fatal(err)
	}
	if env.Text != "Read [attachment: shared.txt]" || len(env.Attachments) != 1 {
		t.Fatalf("reply: %+v", env)
	}
	if bytes.Contains(wire, []byte(path)) || bytes.Contains(rows[0].PayloadJSON, []byte(req.Roots[0])) {
		t.Fatal("source path leaked")
	}
	d := env.Attachments[0]
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	cek, err := wsblob.DecodeCEK(d.CEK)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := wsblob.DecodeNonce(d.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	body, err := blobs.Get(context.Background(), d.BlobID, wsblob.SealedSize(d.Size))
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	var plain bytes.Buffer
	hash, err := wsblob.Open(&plain, body, wsblob.Key{CEK: cek, Nonce: nonce}, d.Size)
	expected := sha256.Sum256(original)
	if err != nil || !bytes.Equal(plain.Bytes(), original) || hash != expected || d.SHA256 != hex.EncodeToString(expected[:]) || d.Size != int64(len(original)) {
		t.Fatalf("snapshot mismatch %v", err)
	}
	leftovers, err := filepath.Glob(filepath.Join(s.dir, "attachments-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary snapshots remain: %v %v", leftovers, err)
	}
}
func TestAttachmentSendRejectsSources(t *testing.T) {
	for _, kind := range []string{"escape", "symlink", "protected", "nonregular", "large", "count"} {
		t.Run(kind, func(t *testing.T) {
			s, blobs, req := attachmentSendFixture(t, false)
			path := filepath.Join(req.Roots[0], "source")
			attachmentWrite(t, path, []byte("hello"))
			reason := ""
			switch kind {
			case "escape":
				path = filepath.Join(t.TempDir(), "outside")
				attachmentWrite(t, path, []byte("outside"))
				reason = "outside the allowed folders"
			case "symlink":
				outside := filepath.Join(t.TempDir(), "outside")
				attachmentWrite(t, outside, []byte("outside"))
				path = filepath.Join(req.Roots[0], "link")
				if err := os.Symlink(outside, path); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
				reason = "outside the allowed folders"
			case "protected":
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				if err := os.Mkdir(filepath.Join(home, ".ssh"), 0700); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(home, ".ssh", "key")
				attachmentWrite(t, path, []byte("secret"))
				req.Roots = []string{home}
				reason = "protected location"
			case "nonregular":
				path = req.Roots[0]
				reason = "not a regular file"
			case "large":
				f, err := os.OpenFile(path, os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = f.Truncate(wsblob.MaxPlaintext + 1)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
				reason = "too large"
			case "count":
				reason = "too many attachments"
			}
			req.Content = attachmentTag(path)
			if kind == "count" {
				req.Content = strings.Repeat(req.Content, 9)
			}
			_, err := s.SendReplyAttachments(req)
			code(t, err, AttachmentRejected)
			if !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), path) {
				t.Fatalf("unsafe/wrong error: %v", err)
			}
			if len(attachmentReplies(t, s)) != 0 || blobs.count() != 0 {
				t.Fatal("rejected send wrote reply or blob")
			}
		})
	}
}

// TestAttachmentSendScratchOutbox mirrors the MCP root shape (worktree first,
// a verified <session>/outbox last) through the real send path: only outbox
// contents attach, and scratch internals or links out of it stay refused.
func TestAttachmentSendScratchOutbox(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const outside = "outside the allowed folders"
	for _, tc := range []struct {
		name   string
		source func(t *testing.T, session, other string) string
		reason string // empty: the attachment is sent
	}{
		{"nested outbox file", func(t *testing.T, session, _ string) string {
			return filepath.Join(session, "outbox", "renders", "still.png")
		}, ""},
		{"session root", func(t *testing.T, session, _ string) string { return filepath.Join(session, "root.txt") }, outside},
		{"do-out", func(t *testing.T, session, _ string) string { return filepath.Join(session, "do-out", "spill.json") }, outside},
		{"agents", func(t *testing.T, session, _ string) string {
			return filepath.Join(session, "agents", "child", "handoff.md")
		}, outside},
		{"literal traversal", func(t *testing.T, session, _ string) string {
			sep := string(filepath.Separator)
			return filepath.Join(session, "outbox") + sep + ".." + sep + "do-out" + sep + "spill.json"
		}, outside},
		{"git component", func(t *testing.T, session, _ string) string {
			path := filepath.Join(session, "outbox", ".git", "config")
			attachmentMkdirWrite(t, path)
			return path
		}, "protected location"},
		{"hard link", func(t *testing.T, session, _ string) string {
			path := filepath.Join(session, "outbox", "linked.json")
			if err := os.Link(filepath.Join(session, "do-out", "spill.json"), path); err != nil {
				t.Skipf("hard link unavailable: %v", err)
			}
			return path
		}, "protected location"},
		{"symlink to sibling", func(t *testing.T, session, _ string) string {
			return attachmentSymlink(t, filepath.Join(session, "do-out", "spill.json"), filepath.Join(session, "outbox", "sibling-link.json"))
		}, outside},
		{"symlink to other session", func(t *testing.T, session, other string) string {
			return attachmentSymlink(t, filepath.Join(other, "outbox", "foreign.txt"), filepath.Join(session, "outbox", "foreign-link.txt"))
		}, outside},
		{"symlink to external secret", func(t *testing.T, session, _ string) string {
			secret := filepath.Join(home, ".ssh", "id_fixture")
			attachmentMkdirWrite(t, secret)
			return attachmentSymlink(t, secret, filepath.Join(session, "outbox", "secret-link"))
		}, "protected location"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, blobs, req := attachmentSendFixture(t, false)
			scratch := filepath.Join(t.TempDir(), "scratch")
			session, other := filepath.Join(scratch, "lead"), filepath.Join(scratch, "other")
			for _, p := range []string{"outbox/renders/still.png", "root.txt", "do-out/spill.json", "agents/child/handoff.md"} {
				attachmentMkdirWrite(t, filepath.Join(session, filepath.FromSlash(p)))
			}
			attachmentMkdirWrite(t, filepath.Join(other, "outbox", "foreign.txt"))
			req.Roots = append(req.Roots, filepath.Join(session, "outbox"))
			path := tc.source(t, session, other)
			req.Content = "See " + attachmentTag(path)
			_, err := s.SendReplyAttachments(req)
			if tc.reason == "" {
				if err != nil || len(attachmentReplies(t, s)) != 1 || blobs.count() != 1 {
					t.Fatalf("send: %v replies %d uploads %d", err, len(attachmentReplies(t, s)), blobs.count())
				}
				return
			}
			code(t, err, AttachmentRejected)
			// The sender's display name replaces the source name ahead of the
			// validator's reason, and no host path reaches the agent.
			msg := err.Error()
			if !strings.Contains(msg, "shared.txt: "+tc.reason) || strings.Contains(msg, filepath.Base(path)) {
				t.Fatalf("error %q, want display name with %q", msg, tc.reason)
			}
			if tc.reason == outside && (!strings.Contains(msg, "outbox/ folder in the session scratchpad") || !strings.Contains(msg, "absolute path")) {
				t.Fatalf("error lacks allowed-folder guidance: %q", msg)
			}
			for _, host := range []string{path, scratch, req.Roots[0], home} {
				if strings.Contains(msg, host) {
					t.Fatalf("error leaks %q: %q", host, msg)
				}
			}
			if len(attachmentReplies(t, s)) != 0 || blobs.count() != 0 {
				t.Fatal("rejected send wrote reply or blob")
			}
		})
	}
}
func attachmentMkdirWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	attachmentWrite(t, path, []byte("fixture"))
}
func attachmentSymlink(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	return path
}
func TestAttachmentSendCapabilityAndLocal(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprint(local), func(t *testing.T) {
			s, blobs, req := attachmentSendFixture(t, local)
			s.SetAttachmentContext(AttachmentContext{BlobStore: blobs, Capable: func() bool { return false }})
			req.Content = attachmentTag(filepath.Join(req.Roots[0], "does-not-exist"))
			_, err := s.SendReplyAttachments(req)
			rows := attachmentReplies(t, s)
			if !local {
				code(t, err, AttachmentUnavailable)
				if len(rows) != 0 {
					t.Fatal("incapable relay wrote reply")
				}
			} else {
				if err != nil || len(rows) != 1 {
					t.Fatalf("local send: %v rows %d", err, len(rows))
				}
				wire, err := encodeOutbox(rows[0], true)
				if err != nil {
					t.Fatal(err)
				}
				var env ReplyEnvelope
				json.Unmarshal(wire, &env)
				if env.Text != "[attachment: shared.txt]" || len(env.Attachments) != 0 {
					t.Fatalf("local reply: %+v", env)
				}
			}
			if blobs.count() != 0 {
				t.Fatal("local/incapable upload")
			}
		})
	}
}
func TestAttachmentSendRevalidatesAfterUpload(t *testing.T) {
	for _, action := range []string{"revoke", "unbind"} {
		t.Run(action, func(t *testing.T) {
			s, blobs, req := attachmentSendFixture(t, false)
			path := filepath.Join(req.Roots[0], "source")
			attachmentWrite(t, path, []byte("hello"))
			req.Content = attachmentTag(path)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var sendErr error
			blobs.beforePut = func() error { close(entered); <-release; return nil }
			go func() { defer close(done); _, sendErr = s.SendReplyAttachments(req) }()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "sender joined", done) })
			wstestutil.WaitSignal(t, "upload entered", entered)
			changed := make(chan struct{})
			var changeErr error
			go func() {
				defer close(changed)
				if action == "revoke" {
					changeErr = s.RevokePeer(req.Handle)
				} else {
					changeErr = s.SetBinding("alpha", Unbound)
				}
			}()
			// Completion while Put remains blocked proves upload holds no Store lock.
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "state changer joined", changed) })
			wstestutil.WaitSignal(t, "state change during blocked upload", changed)
			if changeErr != nil {
				t.Fatal(changeErr)
			}
			unblock()
			wstestutil.WaitSignal(t, "send completed", done)
			code(t, sendErr, PeerUnavailable)
			if len(attachmentReplies(t, s)) != 0 {
				t.Fatal("changed peer received reply")
			}
		})
	}
}
func TestAttachmentReplyBudget(t *testing.T) {
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, image.NewRGBA(image.Rect(0, 0, 80, 80)), nil); err != nil {
		t.Fatal(err)
	}
	descriptor := attachmentWireDescriptor()
	descriptor.Mime, descriptor.Kind, descriptor.ThumbB64 = "image/jpeg", "image", base64.StdEncoding.EncodeToString(thumb.Bytes())
	if err := wsattach.ValidateList([]wsattach.Descriptor{descriptor}); err != nil {
		t.Fatal(err)
	}
	s, _, req := attachmentSendFixture(t, false)
	peer, err := s.ValidatePeer(req.SessionReplyID, req.Handle)
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.outbound(peer, "reply", "", strings.Repeat("x", 100))
	if err != nil {
		t.Fatal(err)
	}
	row.CreatedAt = testTime
	baseline, err := encodeOutbox(row, false)
	if err != nil {
		t.Fatal(err)
	}
	// Find the exact plaintext boundary of the actual encryption budget.
	max := 0
	for envelopePayloadFits(max + 1) {
		max++
	}
	row, err = s.outbound(peer, "reply", "", strings.Repeat("x", 100+max-len(baseline)-600))
	if err != nil {
		t.Fatal(err)
	}
	row.CreatedAt = testTime
	ds := []wsattach.Descriptor{descriptor}
	if err := budgetReplyAttachments(&row, ds); err != nil {
		t.Fatalf("thumbnail-free envelope should fit: %v", err)
	}
	if ds[0].ThumbB64 != "" {
		t.Fatal("over-budget thumbnail retained")
	}
	wire, err := encodeOutbox(row, false)
	if err != nil || !envelopePayloadFits(len(wire)) {
		t.Fatalf("budgeted wire invalid: %v", err)
	}
	row, err = s.outbound(peer, "reply", "", strings.Repeat("x", wsremoterelay.DefaultMaxEnvelopeBytes))
	if err != nil {
		t.Fatal(err)
	}
	code(t, budgetReplyAttachments(&row, []wsattach.Descriptor{descriptor}), AttachmentRejected)
}

func TestAttachmentSendTooLarge(t *testing.T) {
	s, blobs, req := attachmentSendFixture(t, false)
	path := filepath.Join(req.Roots[0], "source")
	attachmentWrite(t, path, []byte("small file"))
	req.Content = strings.Repeat("x", wsremoterelay.DefaultMaxEnvelopeBytes) + attachmentTag(path)
	_, err := s.SendReplyAttachments(req)
	code(t, err, AttachmentRejected)
	if blobs.count() != 0 || len(attachmentReplies(t, s)) != 0 {
		t.Fatal("oversized envelope uploaded or queued")
	}
}

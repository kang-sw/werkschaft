package mockadapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOptionsValidation(t *testing.T) {
	for _, s := range Scenarios {
		if err := (Options{Scenario: s}).Validate(); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, o := range []Options{{Scenario: "unknown"}, {MaxTextBytes: -1}, {MaxAttachments: -1}, {MaxAttachmentBytes: -1}, {EphemeralIntervalMS: -1}, {DelayMS: -1}} {
		if o.Validate() == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}

type fixtureBlobSlot struct {
	path         string
	mail         bool
	mime         string
	extMsgID     string
	expectedSize *int64
	expectedSHA  string
}

type fixtureMailCommit struct {
	ExtMsgID  string
	SHA256    string
	SizeBytes int64
}

type fixtureHost struct {
	t              *testing.T
	c              net.Conn
	enc            *json.Encoder
	dec            *json.Decoder
	records        []wsext.CacheUpsertRecord
	next           int
	slots          map[string]*fixtureBlobSlot
	blobSeq        int
	mailPrepares   []wsext.MailArchiveBlobPrepareParams
	mailPreparePth []string
	mailCommits    []fixtureMailCommit
	legacyPrepares int
	// failLegacyPrepares fails that many upcoming blob/prepare calls.
	failLegacyPrepares int
	// order records reverse-call events (prepares and upserts) in arrival
	// order so tests can assert staging happens before the upsert that
	// first references the payload.
	order []string
}

func startFixture(t *testing.T, o Options) *fixtureHost {
	t.Helper()
	host, adapter := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	_ = host.SetDeadline(wstestutil.Deadline(t, 10*time.Second))
	go func() { done <- Run(ctx, adapter, adapter, o) }()
	t.Cleanup(func() {
		cancel()
		_ = host.Close()
		_ = adapter.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Logf("adapter cleanup: %v", err)
			}
		case <-time.After(time.Until(wstestutil.Deadline(t, 10*time.Second))):
			t.Error("adapter did not terminate")
		}
	})
	return &fixtureHost{t: t, c: host, enc: json.NewEncoder(host), dec: json.NewDecoder(host), slots: map[string]*fixtureBlobSlot{}}
}
func (h *fixtureHost) request(method string, params any) frame {
	h.t.Helper()
	h.next++
	id := h.next
	if err := h.enc.Encode(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		h.t.Fatal(err)
	}
	for {
		var f frame
		if err := h.dec.Decode(&f); err != nil {
			h.t.Fatal(err)
		}
		if f.Method != "" {
			if err := h.reverse(f); err != nil {
				h.t.Fatalf("reverse %s: %v", f.Method, err)
			}
			continue
		}
		var got int
		if err := json.Unmarshal(f.ID, &got); err != nil || got != id {
			h.t.Fatalf("response ID %s, expected %d", f.ID, id)
		}
		return f
	}
}
func (h *fixtureHost) ok(method string, params any) frame {
	h.t.Helper()
	f := h.request(method, params)
	if f.Error != nil {
		h.t.Fatal(f.Error)
	}
	return f
}

func (h *fixtureHost) replyResult(id json.RawMessage, result any) error {
	return h.enc.Encode(object{"jsonrpc": "2.0", "id": id, "result": result})
}

func (h *fixtureHost) replyError(id json.RawMessage, code int, message string) error {
	return h.enc.Encode(object{"jsonrpc": "2.0", "id": id, "error": object{"code": code, "message": message}})
}

func (h *fixtureHost) newSlot(mail bool) (*fixtureBlobSlot, string) {
	h.blobSeq++
	token := fmt.Sprintf("fixture-stg-%d", h.blobSeq)
	path := filepath.Join(h.t.TempDir(), token+".part")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		h.t.Fatal(err)
	}
	slot := &fixtureBlobSlot{path: path, mail: mail}
	h.slots[token] = slot
	return slot, token
}

func fixtureFileHash(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), n, err
}

// reverse serves adapter->host RPCs: cache upserts, the legacy capped blob
// staging pair, and the scoped mail-archive staging pair. Mail commits are
// hashed incrementally (never loaded whole) and recorded for assertions.
func (h *fixtureHost) reverse(f frame) error {
	switch f.Method {
	case "cache/upsert":
		var up wsext.CacheUpsertParams
		if err := json.Unmarshal(f.Params, &up); err != nil {
			return err
		}
		if up.Mode != "delta" {
			return fmt.Errorf("mode %s", up.Mode)
		}
		h.records = append(h.records, up.Records...)
		for _, r := range up.Records {
			h.order = append(h.order, fmt.Sprintf("upsert:%s:%v:%v", r.Type, r.Key["conv_id"], r.Key["ext_msg_id"]))
		}
		return h.replyResult(f.ID, wsext.CacheUpsertResult{Applied: len(up.Records)})
	case "blob/prepare":
		var params wsext.BlobPrepareParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return err
		}
		h.legacyPrepares++
		h.order = append(h.order, "blob/prepare:"+params.ExtRef)
		if h.failLegacyPrepares > 0 {
			h.failLegacyPrepares--
			return h.replyError(f.ID, -32603, "injected legacy prepare failure")
		}
		slot, token := h.newSlot(false)
		slot.mime = params.Mime
		return h.replyResult(f.ID, wsext.BlobPrepareResult{BlobToken: token, Path: slot.path, MaxSizeBytes: 1 << 40})
	case "blob/commit":
		var params wsext.BlobCommitParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return err
		}
		slot := h.slots[params.BlobToken]
		if slot == nil {
			return fmt.Errorf("unknown blob token")
		}
		sum, n, err := fixtureFileHash(slot.path)
		if err != nil {
			return err
		}
		if sum != params.SHA256 || n != params.SizeBytes {
			return fmt.Errorf("legacy commit mismatch sha=%s size=%d want %s/%d", sum, n, params.SHA256, params.SizeBytes)
		}
		delete(h.slots, params.BlobToken)
		_ = os.Remove(slot.path)
		return h.replyResult(f.ID, wsext.BlobCommitResult{BlobID: "fixtureblob" + sum[:16]})
	case "blob/abort":
		var params wsext.BlobAbortParams
		if err := json.Unmarshal(f.Params, &params); err == nil {
			if slot := h.slots[params.BlobToken]; slot != nil {
				_ = os.Remove(slot.path)
				delete(h.slots, params.BlobToken)
			}
		}
		return h.replyResult(f.ID, object{})
	case wsext.MethodMailArchiveBlobPrepare:
		var params wsext.MailArchiveBlobPrepareParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return err
		}
		h.mailPrepares = append(h.mailPrepares, params)
		h.order = append(h.order, "mail/prepare:"+params.ExtMsgID)
		slot, token := h.newSlot(true)
		slot.mime = params.MIME
		slot.extMsgID = params.ExtMsgID
		slot.expectedSize = params.ExpectedSizeBytes
		slot.expectedSHA = params.ExpectedSHA256
		h.mailPreparePth = append(h.mailPreparePth, slot.path)
		return h.replyResult(f.ID, wsext.MailArchiveBlobPrepareResult{BlobToken: token, Path: slot.path, ChunkSizeBytes: 32768})
	case wsext.MethodMailArchiveBlobCommit:
		var params wsext.MailArchiveBlobCommitParams
		if err := json.Unmarshal(f.Params, &params); err != nil {
			return err
		}
		slot := h.slots[params.BlobToken]
		if slot == nil {
			return fmt.Errorf("unknown mail blob token")
		}
		sum, n, err := fixtureFileHash(slot.path)
		if err != nil {
			return err
		}
		if slot.expectedSize != nil && *slot.expectedSize != n {
			return fmt.Errorf("mail commit size mismatch")
		}
		if slot.expectedSHA != "" && slot.expectedSHA != sum {
			return fmt.Errorf("mail commit sha mismatch")
		}
		if params.ExpectedSizeBytes != nil && *params.ExpectedSizeBytes != n {
			return fmt.Errorf("mail commit size expectation mismatch")
		}
		if params.ExpectedSHA256 != "" && params.ExpectedSHA256 != sum {
			return fmt.Errorf("mail commit sha expectation mismatch")
		}
		h.mailCommits = append(h.mailCommits, fixtureMailCommit{ExtMsgID: slot.extMsgID, SHA256: sum, SizeBytes: n})
		mime := slot.mime
		delete(h.slots, params.BlobToken)
		_ = os.Remove(slot.path)
		return h.replyResult(f.ID, wsext.MailArchiveBlobCommitResult{SHA256: sum, SizeBytes: n, MIME: mime})
	case wsext.MethodMailArchiveBlobAbort:
		var params wsext.MailArchiveBlobAbortParams
		if err := json.Unmarshal(f.Params, &params); err == nil {
			if slot := h.slots[params.BlobToken]; slot != nil {
				_ = os.Remove(slot.path)
				delete(h.slots, params.BlobToken)
			}
		}
		return h.replyResult(f.ID, object{})
	}
	return fmt.Errorf("unexpected reverse method %s", f.Method)
}
func TestSeedReproducibilityAndDeltaBarrier(t *testing.T) {
	snapshot := func(seed int64) []wsext.CacheUpsertRecord {
		h := startFixture(t, Options{Scenario: "lv4-chat-mail", Seed: seed})
		h.ok("ext/initialize", object{"protocol": wsext.ProtocolV1})
		h.ok("sync/now", object{})
		n := len(h.records)
		h.ok("sync/now", object{})
		if len(h.records) != n {
			t.Fatal("second sync rewrote cache")
		}
		h.ok("ext/shutdown", object{})
		return h.records
	}
	a, b, c := snapshot(42), snapshot(42), snapshot(43)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed changed fixture")
	}
	if reflect.DeepEqual(a, c) {
		t.Fatal("seed did not affect fixture")
	}
	roles := map[string]bool{}
	for _, r := range a {
		if r.Type == "chat.conversation" && r.Data["kind"] == "mail_folder" {
			roles[r.Data["folder_role"].(string)] = true
		}
	}
	for _, role := range []string{"inbox", "sent", "drafts", "trash", ""} {
		if !roles[role] {
			t.Errorf("missing folder role %q", role)
		}
	}
}
func TestSendLimitsAndIdempotency(t *testing.T) {
	h := startFixture(t, Options{Scenario: "fault-rate-limit", MaxTextBytes: 4, MaxAttachments: 1, MaxAttachmentBytes: 8})
	h.ok("ext/initialize", object{"protocol": wsext.ProtocolV1})
	send := func(client, text string, attachments []any) frame {
		return h.request("msg/send", object{"workspace_id": WorkspaceID, "conversation_ext_id": ConversationID, "client_msg_id": client, "text_md": text, "attachments": attachments})
	}
	check := func(f frame, code string) {
		t.Helper()
		if f.Error == nil {
			t.Fatalf("expected %s", code)
		}
		e, ok := f.Error.ExtError()
		if !ok || e.Code != code {
			t.Fatalf("expected %s: %v", code, f.Error)
		}
	}
	check(send("long", "ééé", nil), "MESSAGE_TOO_LONG")
	a := object{"blob_id": "test", "filename": "x", "mime": "text/plain", "size_bytes": 9}
	check(send("big", "", []any{a}), "ATTACHMENT_TOO_LARGE")
	check(send("many", "", []any{a, a}), "ATTACHMENT_TOO_LARGE")
	first := send("retry", "okay", nil)
	check(first, "RATE_LIMITED")
	e, _ := first.Error.ExtError()
	if e.RetryAfterMs <= 0 {
		t.Fatal("missing retry delay")
	}
	second := send("retry", "okay", nil)
	if second.Error != nil {
		t.Fatal(second.Error)
	}
	count := len(h.records)
	third := send("retry", "okay", nil)
	if third.Error != nil || string(third.Result) != string(second.Result) {
		t.Fatalf("retry result changed: %s %s", second.Result, third.Result)
	}
	if len(h.records) != count {
		t.Fatal("idempotent retry emitted another cache write")
	}
}
func TestFramingErrors(t *testing.T) {
	h := startFixture(t, Options{})
	for _, input := range []string{"{bad json}\n", `{"jsonrpc":"1.0","id":1,"method":"ext/ping"}` + "\n"} {
		if _, err := h.c.Write([]byte(input)); err != nil {
			t.Fatal(err)
		}
		var f frame
		if err := h.dec.Decode(&f); err != nil {
			t.Fatal(err)
		}
		if f.Error == nil {
			t.Fatal("invalid frame accepted")
		}
	}
	h.ok("ext/ping", object{})
	f := h.request("unknown/method", object{})
	if f.Error == nil || f.Error.Code != wsext.JSONRPCMethodNotFound {
		t.Fatalf("unknown method: %+v", f)
	}
}
func TestOversizedFrame(t *testing.T) {
	err := Run(context.Background(), strings.NewReader(strings.Repeat("x", wsext.MaxFrameBytes+1)+"\n"), &strings.Builder{}, Options{})
	if err == nil {
		t.Fatal("oversized frame accepted")
	}
}

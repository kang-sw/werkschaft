package mockadapter

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

type fixtureHost struct {
	t       *testing.T
	c       net.Conn
	enc     *json.Encoder
	dec     *json.Decoder
	records []wsext.CacheUpsertRecord
	next    int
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
	return &fixtureHost{t: t, c: host, enc: json.NewEncoder(host), dec: json.NewDecoder(host)}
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
			if f.Method != "cache/upsert" {
				h.t.Fatalf("unexpected reverse method %s", f.Method)
			}
			var up wsext.CacheUpsertParams
			if err := json.Unmarshal(f.Params, &up); err != nil {
				h.t.Fatal(err)
			}
			if up.Mode != "delta" {
				h.t.Fatalf("mode %s", up.Mode)
			}
			h.records = append(h.records, up.Records...)
			if err := h.enc.Encode(object{"jsonrpc": "2.0", "id": f.ID, "result": wsext.CacheUpsertResult{Applied: len(up.Records)}}); err != nil {
				h.t.Fatal(err)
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

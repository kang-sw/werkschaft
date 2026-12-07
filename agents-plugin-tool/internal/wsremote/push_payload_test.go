package wsremote

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPushPayloadDelivery(t *testing.T) {
	base := WebPushPayload{V: 1, Kind: WebPushKindReply, ConvID: "conv", RoomTitle: "방", SenderLabel: "sender", HostLabel: "host", Preview: "hello 👩‍💻", Quiet: true, TS: "2026-12-08"}
	for _, mode := range []PushPreviewMode{PushPreviewFull, PushPreviewSenderOnly, PushPreviewGeneric, "unknown"} {
		t.Run(string(mode), func(t *testing.T) {
			p := base.Redacted(mode)
			if p.ConvID != base.ConvID || !p.Quiet || p.TS != base.TS || p.V != 1 || p.Kind != base.Kind {
				t.Fatal("routing metadata lost")
			}
			if mode != PushPreviewFull && p.Preview != "" {
				t.Fatal("preview leaked")
			}
			if mode == PushPreviewSenderOnly && (p.RoomTitle != base.RoomTitle || p.SenderLabel != base.SenderLabel || p.HostLabel != base.HostLabel) {
				t.Fatal("labels lost")
			}
			if (mode == PushPreviewGeneric || mode == "unknown") && (p.RoomTitle != "" || p.SenderLabel != "" || p.HostLabel != "") {
				t.Fatal("labels leaked")
			}
			push, ua, _ := webPushFixture(t)
			requests := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				requests <- body
				w.WriteHeader(http.StatusCreated)
			}))
			defer server.Close()
			push.Endpoint = server.URL
			sender := WebPushSender{HTTPClient: server.Client()}
			if expired, err := sender.Send(context.Background(), push, p); expired || err != nil {
				t.Fatalf("Send: %v %v", expired, err)
			}
			body := <-requests
			if len(body) > 2300 {
				t.Fatalf("ciphertext too large: %d", len(body))
			}
			var got WebPushPayload
			if err := json.Unmarshal(decryptWebPush(t, body, ua, push.Auth), &got); err != nil || got != p {
				t.Fatalf("decrypt: %+v %v", got, err)
			}
		})
	}
	if base.Preview == "" {
		t.Fatal("redaction mutated original")
	}
}

func TestPushSanitize(t *testing.T) {
	tests := []struct{ input, want string }{
		{"<ws:attach path=\"/Users/x/secret.txt\"/>", "[attachment]"},
		{"<WS:ATTACH path=\"/Users/x/secret.txt\"></ws:attach>", "[attachment][attachment]"},
		{" <b>Hello</b>\n\t world\x00\x7f\u0080\u202e\u2066 ! ", "Hello world !"},
		{"1 < 2 > 0", "1 < 2 > 0"},
		{string([]byte{'a', 255, 'b'}), "a�b"},
	}
	for _, tt := range tests {
		if got := sanitizePushText(tt.input, 160); got != tt.want {
			t.Errorf("%q => %q want %q", tt.input, got, tt.want)
		}
		var p WebPushPayload
		if err := json.Unmarshal(marshalWebPushPayload(WebPushPayload{Preview: tt.input, RoomTitle: tt.input, SenderLabel: tt.input, HostLabel: tt.input}), &p); err != nil {
			t.Fatal(err)
		}
		if p.Preview != tt.want || p.RoomTitle != tt.want || p.SenderLabel != tt.want || p.HostLabel != tt.want {
			t.Fatalf("marshal bypassed sanitizer: %+v", p)
		}
	}
	for _, text := range []string{"한글입니다", "👩‍💻😀", "mixed 한글 👨‍👩‍👧‍👦"} {
		for n := 0; n < utf8.RuneCountInString(text); n++ {
			got := sanitizePushText(text, n)
			if !utf8.ValidString(got) || utf8.RuneCountInString(got) > n || (n > 0 && !strings.HasSuffix(got, "…")) {
				t.Fatalf("bad truncation %d: %q", n, got)
			}
		}
	}
}

func TestPushPayloadBounds(t *testing.T) {
	if got := marshalWebPushPayload(WebPushPayload{}); string(got) != "{\"v\":1,\"kind\":\"remote_activity\"}" {
		t.Fatalf("legacy: %s", got)
	}
	for _, text := range []string{strings.Repeat("한👩‍💻", 2000), strings.Repeat("&", 10000)} {
		p := WebPushPayload{V: 99, Kind: WebPushKindReply, Preview: text, RoomTitle: text, SenderLabel: text, HostLabel: text}
		b := marshalWebPushPayload(p)
		if len(b) > 2048 || !utf8.Valid(b) || !json.Valid(b) {
			t.Fatalf("invalid bounded JSON: %d", len(b))
		}
		var got WebPushPayload
		if err := json.Unmarshal(b, &got); err != nil || got.V != 1 {
			t.Fatalf("version: %+v %v", got, err)
		}
		push, ua, _ := webPushFixture(t)
		body, err := webPushBody(push, p)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) > 2300 {
			t.Fatalf("record too large: %d", len(body))
		}
		if !bytes.Equal(decryptWebPush(t, body, ua, push.Auth), b) {
			t.Fatal("oversized payload parity")
		}
	}
}

func TestPushAttachmentSerializedRedaction(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{`before <ws:attach name="a>b" path="/Users/alice/secret.txt"/> after`, "before [attachment] after"},
		{`<ws:attach name='a>b' path='/Users/alice/secret.txt'/> after`, "[attachment] after"},
		{`<WS:ATTACH name="a>b" path="/Users/alice/secret.txt"/> after`, "[attachment] after"},
		{`<ws:attach path="/Users/alice/secret.txt`, "[attachment]"},
		{`<ws:attach path='/Users/alice/secret.txt`, "[attachment]"},
		{`<ws:attach path=/Users/alice/secret.txt`, "[attachment]"},
		{`<WS:ATTACH path="/Users/alice/secret.txt"`, "[attachment]"},
		{`<ws:attach name="a>b" path="/Users/alice/secret.txt"/><ws:attach path='/Users/alice/secret.txt'/> tail`, "[attachment][attachment] tail"},
		{`<ws:attach path="/Users/alice/secret.txt"/></ws:attach> tail`, "[attachment][attachment] tail"},
		{`<span name="a>b" path="/Users/alice/secret.txt">after</span>`, "after"},
	} {
		b := marshalWebPushPayload(WebPushPayload{Preview: tt.input, RoomTitle: tt.input, SenderLabel: tt.input, HostLabel: tt.input})
		if bytes.Contains(b, []byte("/Users/alice/secret.txt")) {
			t.Fatalf("serialized path leak: %s", b)
		}
		var got WebPushPayload
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.Preview != tt.want || got.RoomTitle != tt.want || got.SenderLabel != tt.want || got.HostLabel != tt.want {
			t.Fatalf("%q: %+v, want %q", tt.input, got, tt.want)
		}
	}
}

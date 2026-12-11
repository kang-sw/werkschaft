package wsremote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

func transportValue[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case value, ok := <-ch:
		if !ok {
			t.Fatal("transport channel closed unexpectedly")
		}
		return value
	case <-timer.C:
		t.Fatal("transport value was not published")
		var zero T
		return zero
	}
}

func transportEvent(t *testing.T, transport RemoteTransport, kind TransportEventKind) TransportEvent {
	t.Helper()
	e := transportValue(t, transport.Frames())
	if e.Kind != kind {
		t.Fatalf("want event %s, got %+v", kind, e)
	}
	return e
}

func newTransportRelay(t *testing.T) (*wsremoterelay.MemoryStore, *httptest.Server) {
	t.Helper()
	store := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "host-secret", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(relay)
	t.Cleanup(func() { _ = relay.Close(); h.Close() })
	return store, h
}

func newTestRelayTransport(t *testing.T, opts RelayWSTransportOptions) *RelayWSTransport {
	t.Helper()
	if opts.HostID == "" {
		opts.HostID = "hostaaaa"
	}
	if opts.HostToken == "" {
		opts.HostToken = "host-secret"
	}
	transport, err := NewRelayWSTransport(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = transport.Close() })
	if err := transport.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return transport
}

func TestTransportRelayURL(t *testing.T) {
	for _, raw := range []string{"https://relay.example/", "wss://relay.example/base///", "http://127.0.0.1:8080", "ws://[::1]:9090", "http://127.20.30.40"} {
		if _, err := ValidateRelayURL(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{"", "relay.example", "https:///missing", "https://user:secret@relay.example", "http://localhost", "ws://relay.example", "http://192.168.1.1", "ws://0.0.0.0", "ws://[::]", "ftp://relay.example", "https://relay.example/?token=secret", "https://relay.example/#fragment"} {
		if _, err := ValidateRelayURL(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, row := range []struct{ raw, http, ws string }{
		{"wss://relay.example/base///", "https://relay.example/base", "wss://relay.example/base"},
		{"http://127.0.0.1:80/", "http://127.0.0.1:80", "ws://127.0.0.1:80"},
	} {
		if got, err := RelayHTTPBaseURL(row.raw); err != nil || got != row.http {
			t.Fatalf("http %q %v", got, err)
		}
		if got, err := RelayWSBaseURL(row.raw); err != nil || got != row.ws {
			t.Fatalf("ws %q %v", got, err)
		}
	}
	for _, opts := range []RelayWSTransportOptions{{RelayURL: "https://relay.example"}, {RelayURL: "https://relay.example", HostID: "hostaaaa"}, {RelayURL: "ws://example.com", HostID: "hostaaaa", HostToken: "secret"}} {
		if _, err := NewRelayWSTransport(opts); err == nil {
			t.Fatal("accepted invalid options")
		}
	}
}

func TestTransportRealRelayFlushReconnectAndNonfatalError(t *testing.T) {
	for _, protocolAuth := range []bool{false, true} {
		t.Run(fmt.Sprintf("protocolAuth=%t", protocolAuth), func(t *testing.T) {
			store, h := newTransportRelay(t)
			if err := store.SaveSlot("hostaaaa", wsremoterelay.Slot{SlotID: "phone", TokenHash: strings.Repeat("a", 64)}); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 3; i++ {
				if _, _, err := store.Append("hostaaaa", "phone", wsremoterelay.ToHost, fmt.Sprint("e", i), "YQ", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			var cursor atomic.Uint64
			cursor.Store(1)
			transport := newTestRelayTransport(t, RelayWSTransportOptions{RelayURL: h.URL, UseProtocolAuth: protocolAuth, AfterSeq: cursor.Load, InitialBackoff: time.Millisecond})
			transportEvent(t, transport, TransportEventConnected)
			for _, seq := range []uint64{2, 3} {
				e := transportEvent(t, transport, TransportEventEnvelope)
				if e.Seq != seq || e.SlotID != "phone" || e.Ciphertext != "YQ" || e.CreatedAt == "" {
					t.Fatalf("replay %+v", e)
				}
			}
			if e := transportEvent(t, transport, TransportEventFlushComplete); e.HeadSeq != 3 {
				t.Fatalf("flush %+v", e)
			}
			if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendEnvelope, SlotID: "missing", EnvelopeID: "bad", Ciphertext: "YQ"}); err != nil {
				t.Fatal(err)
			}
			if e := transportEvent(t, transport, TransportEventError); e.ErrorCode != "unknown_slot" {
				t.Fatalf("error %+v", e)
			}
			if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendEnvelope, SlotID: "phone", EnvelopeID: "good", Ciphertext: "YQ"}); err != nil {
				t.Fatal(err)
			}
			if e := transportEvent(t, transport, TransportEventAccepted); e.EnvelopeID != "good" || e.Seq != 1 {
				t.Fatalf("accepted %+v", e)
			}
			if transport.Status().State != ConnConnected {
				t.Fatal(transport.Status())
			}
			cursor.Store(3)
			if _, _, err := store.Append("hostaaaa", "phone", wsremoterelay.ToHost, "e4", "Yg", time.Now()); err != nil {
				t.Fatal(err)
			}
			transport.mu.Lock()
			ws := transport.ws
			transport.mu.Unlock()
			_ = ws.Close()
			transportEvent(t, transport, TransportEventDisconnected)
			transportEvent(t, transport, TransportEventConnected)
			if e := transportEvent(t, transport, TransportEventEnvelope); e.Seq != 4 {
				t.Fatalf("reconnect %+v", e)
			}
			if e := transportEvent(t, transport, TransportEventFlushComplete); e.HeadSeq != 4 {
				t.Fatalf("reconnect flush %+v", e)
			}
			if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendAck, UpToSeq: 4}); err != nil {
				t.Fatal(err)
			}
			// A subsequent send receipt proves the prior ACK was processed on the same socket.
			if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendEnvelope, SlotID: "phone", EnvelopeID: "barrier", Ciphertext: "YQ"}); err != nil {
				t.Fatal(err)
			}
			transportEvent(t, transport, TransportEventAccepted)
			rows, _, _, err := store.Queue("hostaaaa", "", wsremoterelay.ToHost, 0, time.Now())
			if err != nil || len(rows) != 0 {
				t.Fatalf("ack queue %v %v", rows, err)
			}
		})
	}
}

func TestTransportDefaultEnvelopeKind(t *testing.T) {
	ctx := context.Background()
	t.Run("relay", func(t *testing.T) {
		store, h := newTransportRelay(t)
		if err := store.SaveSlot("hostaaaa", wsremoterelay.Slot{SlotID: "phone", TokenHash: strings.Repeat("a", 64)}); err != nil {
			t.Fatal(err)
		}
		transport := newTestRelayTransport(t, RelayWSTransportOptions{RelayURL: h.URL})
		transportEvent(t, transport, TransportEventConnected)
		transportEvent(t, transport, TransportEventFlushComplete)
		if err := transport.Send(ctx, TransportEnvelope{SlotID: "phone", EnvelopeID: "default-kind", Ciphertext: "YQ"}); err != nil {
			t.Fatal(err)
		}
		if e := transportEvent(t, transport, TransportEventAccepted); e.EnvelopeID != "default-kind" || e.SlotID != "phone" {
			t.Fatal(e)
		}
	})
	t.Run("local", func(t *testing.T) {
		transport := NewLocalDirectTransport()
		t.Cleanup(func() { _ = transport.Close() })
		out, detach := transport.Attach("drawer")
		t.Cleanup(detach)
		const raw = `{"type":"reply","conv_id":"conv","seq":7}`
		if err := transport.Send(ctx, TransportEnvelope{Ciphertext: raw, ConvID: "conv", Seq: 7}); err != nil {
			t.Fatal(err)
		}
		if got := string(transportValue(t, out)); got != raw {
			t.Fatalf("default envelope payload %q", got)
		}
		if err := transport.SubmitClientFrame(ctx, "drawer", []byte(`{"type":"ack","conv_id":"conv","up_to_seq":7}`)); err != nil {
			t.Fatal(err)
		}
		if e := transportEvent(t, transport, TransportEventLocalAck); e.Seq != 7 || e.ConvID != "conv" {
			t.Fatal(e)
		}
	})
}

func TestTransportLocalMessageValidationBelongsToBridge(t *testing.T) {
	local := NewLocalDirectTransport()
	t.Cleanup(func() { _ = local.Close() })
	_, detach := local.Attach("drawer")
	t.Cleanup(detach)
	const raw = `{"type":"message","event_id":"unvalidated","text":"hello"}`
	if err := local.SubmitClientFrame(context.Background(), "drawer", []byte(raw)); err != nil {
		t.Fatal(err)
	}
	e := transportEvent(t, local, TransportEventEnvelope)
	if e.Ciphertext != raw || e.ConvID != "" || !e.TrustedLocal || e.LocalConnID != "drawer" || e.EnvelopeID != "unvalidated" {
		t.Fatal(e)
	}
	local.mu.Lock()
	_, ownsEmpty := local.owners[""]
	local.mu.Unlock()
	if ownsEmpty {
		t.Fatal("message adopted empty conversation")
	}
	if err := local.SubmitClientFrame(context.Background(), "drawer", []byte(`{"type":"claim"}`)); err == nil {
		t.Fatal("claim accepted empty conversation")
	}
}

func transportSocketServer(handler func(*websocket.Conn)) websocket.Server {
	return websocket.Server{Handshake: func(c *websocket.Config, _ *http.Request) error {
		c.Protocol = []string{wsremoterelay.Protocol}
		return nil
	}, Handler: handler}
}

func TestTransportExplicitZeroAckAndAllFrameErrors(t *testing.T) {
	codes := []string{"rate_limited", "payload_too_large", "unknown_slot", "invalid_ciphertext", "invalid_envelope_id", "invalid_frame", "store_error", "future_error"}
	ackRaw := make(chan string, 1)
	serverErr := make(chan error, 1)
	h := httptest.NewServer(transportSocketServer(func(ws *websocket.Conn) {
		defer ws.Close()
		var raw string
		if err := websocket.Message.Receive(ws, &raw); err != nil {
			serverErr <- err
			return
		}
		ackRaw <- raw
		for _, code := range codes {
			if err := websocket.JSON.Send(ws, map[string]string{"type": "error", "code": code, "message": "detail"}); err != nil {
				serverErr <- err
				return
			}
		}
		if err := websocket.JSON.Send(ws, map[string]any{"type": "flush_complete", "head_seq": 7}); err != nil {
			serverErr <- err
			return
		}
		// Keep the socket alive until transport cleanup, after the flush barrier.
		_ = websocket.Message.Receive(ws, &raw)
	}))
	t.Cleanup(h.Close)
	transport := newTestRelayTransport(t, RelayWSTransportOptions{RelayURL: h.URL})
	transportEvent(t, transport, TransportEventConnected)
	if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendAck}); err != nil {
		t.Fatal(err)
	}
	var ack map[string]json.RawMessage
	if err := json.Unmarshal([]byte(transportValue(t, ackRaw)), &ack); err != nil {
		t.Fatal(err)
	}
	if string(ack["up_to_seq"]) != "0" || string(ack["type"]) != `"ack"` {
		t.Fatalf("ack fields %v", ack)
	}
	for _, code := range codes {
		if e := transportEvent(t, transport, TransportEventError); e.ErrorCode != code || e.ErrorMessage != "detail" {
			t.Fatalf("lost error %+v", e)
		}
	}
	if e := transportEvent(t, transport, TransportEventFlushComplete); e.HeadSeq != 7 {
		t.Fatal(e)
	}
	if transport.Status().State != ConnConnected {
		t.Fatal(transport.Status())
	}
	select {
	case err := <-serverErr:
		t.Fatal(err)
	default:
	}
}

func TestTransportLiteralHeartbeat(t *testing.T) {
	pingSeen := make(chan struct{})
	pongSeen := make(chan struct{})
	errors := make(chan error, 1)
	h := httptest.NewServer(transportSocketServer(func(ws *websocket.Conn) {
		defer ws.Close()
		var pingOnce, pongOnce sync.Once
		var ping, pong, barrier bool
		if err := websocket.Message.Send(ws, "ping"); err != nil {
			errors <- err
			return
		}
		for {
			var raw string
			if err := websocket.Message.Receive(ws, &raw); err != nil {
				return
			}
			switch raw {
			case "ping":
				ping = true
				pingOnce.Do(func() { close(pingSeen) })
				if err := websocket.Message.Send(ws, "pong"); err != nil {
					errors <- err
					return
				}
			case "pong":
				pong = true
				pongOnce.Do(func() { close(pongSeen) })
			default:
				errors <- fmt.Errorf("expected literal ping/pong, got %q", raw)
				return
			}
			if ping && pong && !barrier {
				barrier = true
				if err := websocket.JSON.Send(ws, map[string]any{"type": "flush_complete", "head_seq": 0}); err != nil {
					errors <- err
					return
				}
			}
		}
	}))
	t.Cleanup(h.Close)
	transport := newTestRelayTransport(t, RelayWSTransportOptions{RelayURL: h.URL, PingInterval: time.Millisecond, PongTimeout: time.Until(wstestutil.Deadline(t, 0))})
	transportEvent(t, transport, TransportEventConnected)
	wstestutil.WaitSignal(t, "literal client ping", pingSeen)
	wstestutil.WaitSignal(t, "literal client pong", pongSeen)
	// The server barrier follows both heartbeat directions to ensure literal
	// pong responses did not enter the public frame stream as JSON errors.
	transportEvent(t, transport, TransportEventFlushComplete)
	transport.mu.Lock()
	ws := transport.ws
	transport.mu.Unlock()
	if ws == nil || transport.Status().State != ConnConnected {
		t.Fatal(transport.Status())
	}
	select {
	case err := <-errors:
		t.Fatal(err)
	default:
	}
}

func TestTransportHeartbeatTimeoutReconnectAndCancellation(t *testing.T) {
	var dials atomic.Int32
	h := httptest.NewServer(transportSocketServer(func(ws *websocket.Conn) {
		defer ws.Close()
		dials.Add(1)
		for {
			var raw string
			if websocket.Message.Receive(ws, &raw) != nil {
				return
			}
		}
	}))
	t.Cleanup(h.Close)
	transport, err := NewRelayWSTransport(RelayWSTransportOptions{RelayURL: h.URL, HostID: "hostaaaa", HostToken: "secret", PingInterval: time.Millisecond, PongTimeout: time.Millisecond, InitialBackoff: time.Millisecond, MaxBackoff: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = transport.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := transport.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	transportEvent(t, transport, TransportEventConnected)
	transportEvent(t, transport, TransportEventDisconnected)
	transportEvent(t, transport, TransportEventConnected)
	// The client can finish the upgrade and emit Connected before the server
	// handler is scheduled. Observe the independent server-side boundary too.
	wstestutil.Wait(t, "server observed reconnect", func() (bool, string) {
		n := dials.Load()
		return n >= 2, fmt.Sprintf("server sessions: %d", n)
	})
	cancel()
	wstestutil.WaitSignal(t, "canceled supervisor joined", transport.done)
	if transport.Status().State != ConnDisconnected {
		t.Fatal(transport.Status())
	}
	if err := transport.Close(); err != nil {
		t.Fatal(err)
	}
	if err := transport.Connect(context.Background()); err == nil {
		t.Fatal("restarted closed transport")
	}
}

func TestTransportBackoffAndDisconnectedSend(t *testing.T) {
	transport, err := NewRelayWSTransport(RelayWSTransportOptions{RelayURL: "https://relay.example", HostID: "hostaaaa", HostToken: "secret", PingInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if transport.opts.PingInterval != 30*time.Second || transport.opts.PongTimeout != 15*time.Second || transport.opts.InitialBackoff != 500*time.Millisecond || transport.opts.MaxBackoff != 30*time.Second || transport.opts.HTTPClient.Timeout != 15*time.Second {
		t.Fatalf("defaults %+v", transport.opts)
	}
	d := transport.opts.InitialBackoff
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second} {
		d = nextRelayBackoff(d, transport.opts.MaxBackoff)
		if d != want {
			t.Fatalf("backoff %s want %s", d, want)
		}
	}
	if err := transport.Send(context.Background(), TransportEnvelope{Kind: TransportSendAck}); err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("send error %v", err)
	}
	_ = transport.Close()
	_ = transport.Close()
	if _, ok := <-transport.Frames(); ok {
		t.Fatal("frames not closed")
	}
}

func TestTransportFailedDialBackoffCancellation(t *testing.T) {
	attempt := make(chan struct{}, 1)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/hosts/hostaaaa/ws/host" || r.URL.Query().Get("after_seq") != "42" || r.Header.Get("Authorization") != "Bearer host-secret" {
			t.Errorf("unexpected dial %s", r.URL)
		}
		attempt <- struct{}{}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(h.Close)
	transport := newTestRelayTransport(t, RelayWSTransportOptions{RelayURL: h.URL, AfterSeq: func() uint64 { return 42 }, InitialBackoff: time.Hour, MaxBackoff: time.Hour})
	wstestutil.WaitSignal(t, "immediate first dial", attempt)
	transportEvent(t, transport, TransportEventDisconnected)
	if s := transport.Status(); s.State != ConnError || s.LastError == "" {
		t.Fatal(s)
	}
	// Close interrupts the deliberately long production backoff rather than
	// waiting for its timer; no elapsed-time assertion is needed.
	if err := transport.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "failed-dial supervisor joined", transport.done)
}

func TestTransportRelayHTTPPairingHealthAndRevocation(t *testing.T) {
	_, h := newTransportRelay(t)
	ctx := context.Background()
	client, err := NewRelayHTTPClient(h.URL, "hostaaaa", "host-secret", h.Client())
	if err != nil {
		t.Fatal(err)
	}
	health, err := client.Health(ctx)
	if err != nil || !health.HealthOK || !health.AuthOK || health.Protocol != "ws-remote-relay/v1" {
		t.Fatalf("health %+v %v", health, err)
	}
	health, err = CheckRelayHealth(ctx, h.Client(), h.URL, "hostaaaa", "wrong")
	if err == nil || !health.HealthOK || health.AuthOK || health.Error == nil || health.Error.Code != "unauthorized" {
		t.Fatalf("auth health %+v %v", health, err)
	}
	health, err = CheckRelayHealth(ctx, h.Client(), h.URL, "", "")
	if err != nil || !health.HealthOK || health.AuthOK {
		t.Fatalf("public health %+v %v", health, err)
	}
	for _, approve := range []bool{false, true} {
		code, expires, err := client.PairCreate(ctx)
		if err != nil || code == "" || expires.IsZero() {
			t.Fatalf("pair create %q %v %v", code, expires, err)
		}
		if err := client.request(ctx, http.MethodPost, client.hostPath("pair/redeem"), map[string]string{"pairing_code": code, "client_blob": "sealed"}, http.StatusAccepted, nil); err != nil {
			t.Fatal(err)
		}
		pending, err := client.PairPending(ctx)
		if err != nil || len(pending) != 1 || pending[0].PairingCode != code || pending[0].ClientBlob != "sealed" || pending[0].Status != "pending" || !pending[0].ExpiresAt.Equal(expires) {
			t.Fatalf("pending %+v %v", pending, err)
		}
		if approve {
			err = client.PairApprove(ctx, code, "phone", strings.Repeat("a", 64), "reply")
		} else {
			err = client.PairReject(ctx, code)
		}
		if err != nil {
			t.Fatal(err)
		}
		pending, err = client.PairPending(ctx)
		if err != nil || len(pending) != 0 {
			t.Fatalf("remaining pending %+v %v", pending, err)
		}
	}
	slots, err := client.ListSlots(ctx)
	if err != nil || !reflect.DeepEqual(slots, []string{"phone"}) {
		t.Fatalf("slots %v %v", slots, err)
	}
	for _, slot := range []string{"", "../slots", "bad/slash", strings.Repeat("a", 65)} {
		if err := client.RevokeSlot(ctx, slot); err == nil {
			t.Fatalf("accepted invalid slot %q", slot)
		}
	}
	if err := client.RevokeSlot(ctx, "phone"); err != nil {
		t.Fatal(err)
	}
	slots, err = client.ListSlots(ctx)
	if err != nil || len(slots) != 0 {
		t.Fatalf("revoked slots %v %v", slots, err)
	}
}

func TestTransportHealthRejectsWrongProtocolAndStatus(t *testing.T) {
	for _, body := range []string{`{"status":"ok","protocol":"wrong-secret"}`, `{"status":"down","protocol":"ws-remote-relay/v1"}`, `not-json`} {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		health, err := CheckRelayHealth(context.Background(), h.Client(), h.URL, "", "")
		h.Close()
		if err == nil || health.HealthOK || health.Error == nil || health.Error.Code != "decode_error" || health.Protocol != "" {
			t.Fatalf("invalid health %+v %v", health, err)
		}
	}
}

func TestRelayProbeErrorClosedVocabularyAndSanitizedAPI(t *testing.T) {
	token := "super-secret-probe-detail"
	var cert *tls.CertificateVerificationError
	if cert == nil {
		cert = &tls.CertificateVerificationError{}
	}
	alert := tls.AlertError(42)
	invalidCert := x509.CertificateInvalidError{Reason: x509.Expired}
	systemRoots := x509.SystemRootsError{Err: errors.New(token)}
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"dns", &net.DNSError{Err: token, Name: token}, "dns_lookup_failed"},
		{"dns-timeout", &net.DNSError{Err: token, Name: token, IsTimeout: true}, "timeout"},
		{"tls", cert, "tls_handshake_failed"},
		{"tls-record-value", tls.RecordHeaderError{Msg: token}, "tls_handshake_failed"},
		{"tls-record-pointer", &tls.RecordHeaderError{Msg: token}, "tls_handshake_failed"},
		{"tls-alert-value", alert, "tls_handshake_failed"},
		{"tls-alert-pointer", &alert, "tls_handshake_failed"},
		{"x509-system-roots-value", systemRoots, "tls_handshake_failed"},
		{"x509-system-roots-pointer", &systemRoots, "tls_handshake_failed"},
		{"x509-unknown-authority-value", x509.UnknownAuthorityError{}, "tls_handshake_failed"},
		{"x509-unknown-authority-pointer", &x509.UnknownAuthorityError{}, "tls_handshake_failed"},
		{"x509-hostname-value", x509.HostnameError{}, "tls_handshake_failed"},
		{"x509-hostname-pointer", &x509.HostnameError{}, "tls_handshake_failed"},
		{"x509-invalid-cert-value", invalidCert, "tls_handshake_failed"},
		{"x509-invalid-cert-pointer", &invalidCert, "tls_handshake_failed"},
		{"refused", fmt.Errorf("wrapped: %w", syscall.ECONNREFUSED), "connection_refused"},
		{"timeout", context.DeadlineExceeded, "timeout"},
		{"decode", fmt.Errorf("wrapped: %w", io.ErrUnexpectedEOF), "decode_error"},
		{"fallback", errors.New(token), "network_or_protocol_error"},
		{"remote-api", &APIError{StatusCode: http.StatusUnauthorized, Code: token, Message: token}, "unauthorized"},
		{"remote-404", &APIError{StatusCode: http.StatusNotFound, Code: token, Message: token}, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := relayProbeError(tc.err)
			if got == nil || got.Code != tc.code {
				t.Fatalf("got %+v, want code %q", got, tc.code)
			}
			if strings.Contains(got.Error(), token) || strings.Contains(got.Message, token) {
				t.Fatalf("probe error leaked input: %+v", got)
			}
			if got.Message != relayProbeMessages[tc.code] {
				t.Fatalf("got message %q for %s", got.Message, tc.code)
			}
		})
	}
}

func TestCheckRelayHealthSanitizesTypedAndRemoteFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		code string
	}{
		{"decode", "not-json-secret", "decode_error"},
		{"remote", `{"error":{"code":"attacker-code","message":"remote-secret"}}`, "unauthorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.name == "remote" {
					w.WriteHeader(http.StatusUnauthorized)
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer h.Close()
			health, err := CheckRelayHealth(context.Background(), h.Client(), h.URL, "hostaaaa", "host-token")
			if err == nil || health.Error == nil || health.Error.Code != tc.code {
				t.Fatalf("health=%+v err=%v", health, err)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "attacker-code") || strings.Contains(health.Error.Message, "remote-secret") {
				t.Fatalf("health failure leaked untrusted text: health=%+v err=%v", health, err)
			}
		})
	}
}

func TestTransportLocalFanoutConversationOwnershipAndFallback(t *testing.T) {
	ctx := context.Background()
	local := NewLocalDirectTransport()
	t.Cleanup(func() { _ = local.Close() })
	a, detachA := local.Attach("a")
	b, detachB := local.Attach("b")
	t.Cleanup(detachA)
	t.Cleanup(detachB)
	if local.Status().State != ConnConnected || local.ConnectedCount() != 2 {
		t.Fatal(local.Status())
	}
	if h, err := local.Health(ctx); err != nil || !h.HealthOK || !h.AuthOK {
		t.Fatalf("health %+v %v", h, err)
	}
	submit := func(id, raw string) {
		t.Helper()
		if err := local.SubmitClientFrame(ctx, id, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	submit("a", `{"type":"message","conv_id":"a-conv","event_id":"event","text":"hello"}`)
	e := transportEvent(t, local, TransportEventEnvelope)
	if !e.TrustedLocal || e.SlotID != LocalDrawerClientID || e.ConvID != "a-conv" || e.EnvelopeID != "event" || e.LocalConnID != "a" {
		t.Fatal(e)
	}
	submit("b", `{"type":"claim","conv_id":"b-conv"}`)
	for _, row := range []struct {
		seq  uint64
		conv string
	}{{9, "a-conv"}, {2, "b-conv"}, {4, "a-conv"}} {
		raw := fmt.Sprintf(`{"type":"reply","conv_id":%q,"seq":%d}`, row.conv, row.seq)
		if err := local.Send(ctx, TransportEnvelope{Kind: TransportSendEnvelope, Ciphertext: raw, Seq: row.seq, ConvID: row.conv}); err != nil {
			t.Fatal(err)
		}
		if string(transportValue(t, a)) != raw || string(transportValue(t, b)) != raw {
			t.Fatal("fanout changed payload")
		}
	}
	if err := local.SubmitClientFrame(ctx, "b", []byte(`{"type":"ack","conv_id":"a-conv","up_to_seq":9}`)); err == nil {
		t.Fatal("non-owner ACK allowed")
	}
	submit("a", `{"type":"ack","conv_id":"a-conv","up_to_seq":9}`)
	for _, seq := range []uint64{4, 9} {
		if e := transportEvent(t, local, TransportEventLocalAck); e.Seq != seq || e.ConvID != "a-conv" || e.UpToSeq != 9 || !e.TrustedLocal {
			t.Fatal(e)
		}
	}
	local.mu.Lock()
	remaining := local.pending[2]
	local.mu.Unlock()
	if remaining != "b-conv" {
		t.Fatal("ACK removed another conversation")
	}
	submit("a", `{"type":"ping"}`)
	if got := string(transportValue(t, a)); got != `{"type":"pong"}` {
		t.Fatal(got)
	}
	// The synchronous submit completed the only possible pong publication.
	if len(b) != 0 {
		t.Fatal("pong broadcast to another socket")
	}
	detachA()
	submit("b", `{"type":"ack","conv_id":"a-conv","up_to_seq":12}`)
	if e := transportEvent(t, local, TransportEventLocalAck); e.Seq != 0 || e.ConvID != "a-conv" || e.UpToSeq != 12 || e.LocalConnID != "b" {
		t.Fatal(e)
	}
	for _, raw := range []string{`{"type":"ack","up_to_seq":1}`, `{"type":"ack","conv_id":"x","up_to_seq":0}`, `{"type":"ack","conv_id":"x","up_to_seq":-1}`, `{"type":"claim"}`, `{`, `{"type":"unknown"}`} {
		if err := local.SubmitClientFrame(ctx, "b", []byte(raw)); err == nil {
			t.Fatalf("accepted invalid frame %s", raw)
		}
	}
	if err := local.SubmitClientFrame(ctx, "missing", []byte(`{"type":"ping"}`)); err == nil {
		t.Fatal("unattached sender accepted")
	}
}

func TestTransportLocalStalledEvictionReplacementAndClose(t *testing.T) {
	local := NewLocalDirectTransport()
	old, oldDetach := local.Attach("same")
	replacement, detach := local.Attach("same")
	oldDetach()
	if local.ConnectedCount() != 1 {
		t.Fatal("old detach removed replacement")
	}
	if _, ok := <-old; ok {
		t.Fatal("old socket remained open")
	}
	for i := 0; i < cap(replacement)+1; i++ {
		local.BroadcastRaw([]byte("payload"))
	}
	if local.ConnectedCount() != 0 {
		t.Fatal("stalled socket not evicted")
	}
	detach()
	_ = local.Close()
	_ = local.Close()
	if _, ok := <-local.Frames(); ok {
		t.Fatal("event channel not closed")
	}
	closed, _ := local.Attach("closed")
	if _, ok := <-closed; ok {
		t.Fatal("attached closed transport")
	}
	if err := local.Send(context.Background(), TransportEnvelope{Kind: TransportSendEnvelope}); err == nil {
		t.Fatal("sent on closed transport")
	}
}

func TestTransportLocalCloseUnblocksFullEventQueue(t *testing.T) {
	local := NewLocalDirectTransport()
	_, detach := local.Attach("a")
	t.Cleanup(detach)
	for i := 0; i < cap(local.frames); i++ {
		local.frames <- TransportEvent{Kind: TransportEventEnvelope}
	}
	done := make(chan error, 1)
	go func() {
		done <- local.SubmitClientFrame(context.Background(), "a", []byte(`{"type":"message","conv_id":"x"}`))
	}()
	wstestutil.Wait(t, "submit reached publication", func() (bool, string) {
		local.mu.Lock()
		defer local.mu.Unlock()
		return local.owners["x"]["a"], "waiting for ownership"
	})
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	if err := transportValue(t, done); err != ErrClosed {
		t.Fatalf("blocked publisher returned %v", err)
	}
}

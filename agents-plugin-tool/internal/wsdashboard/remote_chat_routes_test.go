package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

type remoteRouteFixture struct {
	d          *Daemon
	bridge     *wsremote.Bridge
	store      *wsremote.BridgeStore
	mail       *wsremote.Store
	deliveries chan wsremote.Delivery
}

func remotePutSession(d *Daemon, s Session) {
	d.index.mu.Lock()
	d.index.sessions[s.ReplyID] = &indexEntry{session: s}
	d.index.mu.Unlock()
	// Match the production Index OnChange callback after fixture mutations.
	if b := d.remoteBridge.Load(); b != nil {
		b.NotifyDirectoryChanged()
	}
}

func remoteTestSession(id, project string) Session {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return Session{Registration: Registration{ReplyID: id, Project: project, Harness: "codex",
		RegisteredAt: now, HeartbeatAt: now, LastCallAt: now}, Label: "session label"}
}

func remoteFixture(t *testing.T, d *Daemon, configure func(*wsremote.BridgeOptions)) *remoteRouteFixture {
	t.Helper()
	if d == nil {
		d = authFixture(t)
		d.stop = make(chan struct{})
		d.index = NewIndex(IndexOptions{Dir: d.dir})
		d.snapshots = &SnapshotCache{}
		remotePutSession(d, remoteTestSession("session", filepath.Join(d.dir, "project")))
		t.Cleanup(func() {
			select {
			case <-d.stop:
			default:
				close(d.stop)
			}
		})
	}
	f := &remoteRouteFixture{d: d, deliveries: make(chan wsremote.Delivery, 32)}
	var err error
	f.mail, err = wsremote.Open(d.dir, wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.ManualPoll },
		Enqueue:  func(_ context.Context, del wsremote.Delivery) (bool, error) { f.deliveries <- del; return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.mail.Close() })
	f.store, err = wsremote.OpenBridgeStore(filepath.Join(d.dir, wsremote.BridgeDBName), wsremote.BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.Close() })
	opts := wsremote.BridgeOptions{Store: f.store, Mailbox: f.mail, Directory: d.RemoteSessionDirectory(nil),
		CFDeploy: wsremote.CFDeployOptions{WorkDir: filepath.Join(d.dir, "cf-test")}}
	if configure != nil {
		configure(&opts)
	}
	f.bridge, err = wsremote.NewBridge(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.SetRemoteBridge(f.bridge)
	t.Cleanup(func() { d.SetRemoteBridge(nil); _ = f.bridge.Close() })
	return f
}

func remoteRequest(t *testing.T, d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := authRequest(method, "/api/remote/"+path, body)
	r.AddCookie(authCookie(t, d))
	r.Header.Set("Origin", "http://"+r.Host)
	w := authServe(d, r)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cacheable response: %s", path)
	}
	return w
}

func remoteObject(t *testing.T, w *httptest.ResponseRecorder, status int, keys ...string) map[string]json.RawMessage {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status=%d want=%d body=%s", w.Code, status, w.Body)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &obj); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, w.Body)
	}
	for _, k := range keys {
		if obj[k] == nil {
			t.Fatalf("missing %s: %s", k, w.Body)
		}
	}
	return obj
}

func remoteError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	obj := remoteObject(t, w, status, "error")
	var api wsremote.APIError
	if err := json.Unmarshal(obj["error"], &api); err != nil || api.Code != code || api.Message == "" {
		t.Fatalf("error envelope=%s: %v", w.Body, err)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("error was cacheable")
	}
}

var remoteEndpoints = []struct{ method, path string }{
	{"GET", "sessions"}, {"PUT", "sessions/session/binding"}, {"GET", "serve/status"},
	{"PUT", "serve/config"}, {"POST", "serve/health"}, {"POST", "serve/cf-deploy/start"},
	{"GET", "serve/cf-deploy/status"}, {"POST", "serve/cf-deploy/cancel"},
	{"POST", "pair/create"}, {"GET", "devices"}, {"DELETE", "devices/dev-test"},
	{"GET", "local/ws"},
	{"POST", "serve/disconnect"}, {"POST", "serve/cf-deploy/verify"}, {"POST", "serve/cf-deploy/teardown"},
}

func TestRemoteChatSecurityEveryEndpoint(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range remoteEndpoints {
		t.Run(endpoint.method+"/"+endpoint.path, func(t *testing.T) {
			for _, variant := range []string{"lan", "cross-site", "same-site", "foreign-origin", "null-origin", "missing-origin", "no-cookie"} {
				if variant == "missing-origin" && endpoint.method == "GET" {
					continue
				}
				r := authRequest(endpoint.method, "/api/remote/"+endpoint.path, "{}")
				r.AddCookie(authCookie(t, d))
				if endpoint.path == "local/ws" {
					r.Header.Set("Upgrade", "websocket")
					r.Header.Set("Connection", "Upgrade")
				}
				r.Header.Set("Origin", "http://"+r.Host)
				want, code := 403, "forbidden"
				switch variant {
				case "lan":
					r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
					r.Header.Set("Origin", "http://"+r.Host)
					r.URL.RawQuery = "token=" + url.QueryEscape(token)
				case "cross-site", "same-site":
					r.Header.Set("Sec-Fetch-Site", variant)
				case "foreign-origin":
					r.Header.Set("Origin", "http://evil.example")
				case "null-origin":
					r.Header.Set("Origin", "null")
				case "missing-origin":
					r.Header.Del("Origin")
				case "no-cookie":
					r.Header.Del("Cookie")
					want, code = 401, "unauthorized"
				}
				remoteError(t, authServe(d, r), want, code)
			}
			remoteError(t, remoteRequest(t, d, endpoint.method, endpoint.path, "{}"), 503, "bridge_unavailable")
		})
	}
	// Loopback mode's Host guard is retained under the same JSON contract.
	d.lan = false
	r := authRequest("GET", "/api/remote/sessions", "")
	r.Host = "evil.example"
	remoteError(t, authServe(d, r), 403, "forbidden")
}

func TestRemoteChatSchemasAndValidation(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	d := f.d
	entries := remoteObject(t, remoteRequest(t, d, "GET", "sessions", ""), 200, "entries")
	var list []wsremote.SessionDirectoryEntry
	if err := json.Unmarshal(entries["entries"], &list); err != nil || len(list) != 1 {
		t.Fatalf("entries=%s %v", entries["entries"], err)
	}
	if list[0].SessionReplyID != "session" || list[0].BindingMode != wsremote.Unbound {
		t.Fatalf("entry=%+v", list[0])
	}
	for _, mode := range []wsremote.BindingMode{wsremote.LocalOnly, wsremote.RemoteBound, wsremote.Unbound} {
		obj := remoteObject(t, remoteRequest(t, d, "PUT", "sessions/session/binding", fmt.Sprintf(`{"binding_mode":%q}`, mode)), 200, "entry")
		var entry wsremote.SessionDirectoryEntry
		if err := json.Unmarshal(obj["entry"], &entry); err != nil || entry.BindingMode != mode {
			t.Fatalf("binding=%s %v", obj["entry"], err)
		}
	}
	remoteError(t, remoteRequest(t, d, "PUT", "sessions/unknown/binding", `{"binding_mode":"local_only"}`), 404, "unknown_session")
	for _, path := range []string{"sessions/session/extra/binding", "sessions/session", "sessions//binding", "devices/dev-test/extra"} {
		method := "PUT"
		if strings.HasPrefix(path, "devices/") {
			method = "DELETE"
		}
		remoteError(t, remoteRequest(t, d, method, path, `{"binding_mode":"local_only"}`), 400, "invalid_request")
	}
	remoteError(t, remoteRequest(t, d, "PUT", "sessions/session/binding", `{"binding_mode":"invalid"}`), 400, "invalid_request")
	statusKeys := []string{"transport_kind", "host_id", "host_name", "relay_url", "has_host_token", "connection_state", "last_error", "paired_count"}
	remoteObject(t, remoteRequest(t, d, "GET", "serve/status", ""), 200, statusKeys...)
	// local_only can persist credentials without attempting a relay connection.
	w := remoteRequest(t, d, "PUT", "serve/config", `{"transport_kind":"local_only","relay_url":"","host_token":"never-echo-host-token","host_name":"my PC"}`)
	obj := remoteObject(t, w, 200, statusKeys...)
	if string(obj["has_host_token"]) != "true" || string(obj["host_name"]) != `"my PC"` || strings.Contains(w.Body.String(), "never-echo-host-token") || obj["host_token"] != nil {
		t.Fatalf("credential view=%s", w.Body)
	}
	remoteError(t, remoteRequest(t, d, "PUT", "serve/config", `{"transport_kind":"direct_relay_ws","relay_url":"ws://evil.example","host_token":"never-echo-host-token"}`), 400, "invalid_request")
	remoteError(t, remoteRequest(t, d, "POST", "serve/health", "{}"), 400, "invalid_request")
	remoteError(t, remoteRequest(t, d, "POST", "pair/create", ""), 409, "relay_not_configured")
	devices := remoteObject(t, remoteRequest(t, d, "GET", "devices", ""), 200, "devices")
	if string(devices["devices"]) != "[]" {
		t.Fatalf("devices=%s", devices["devices"])
	}
	remoteError(t, remoteRequest(t, d, "DELETE", "devices/unknown", ""), 404, "device_not_found")
	remoteError(t, remoteRequest(t, d, "GET", "local/ws", ""), 400, "invalid_request")
	for _, bad := range []string{"missing-connection", "missing-key", "bad-key", "bad-version"} {
		r := authRequest("GET", "/api/remote/local/ws", "")
		r.AddCookie(authCookie(t, d))
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		r.Header.Set("Sec-WebSocket-Version", "13")
		switch bad {
		case "missing-connection":
			r.Header.Del("Connection")
		case "missing-key":
			r.Header.Del("Sec-WebSocket-Key")
		case "bad-key":
			r.Header.Set("Sec-WebSocket-Key", "invalid")
		case "bad-version":
			r.Header.Set("Sec-WebSocket-Version", "12")
		}
		remoteError(t, authServe(d, r), 400, "invalid_request")
	}
	remoteError(t, remoteRequest(t, d, "POST", "sessions", "{}"), 405, "method_not_allowed")
	remoteError(t, remoteRequest(t, d, "GET", "unknown", ""), 404, "not_found")
	// Every JSON body endpoint rejects malformed, trailing, truncated and oversized input.
	for _, path := range []string{"sessions/session/binding", "serve/config", "serve/health", "serve/cf-deploy/start", "serve/cf-deploy/cancel", "serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown", "pair/create"} {
		method := "POST"
		if path == "serve/config" || strings.HasPrefix(path, "sessions/") {
			method = "PUT"
		}
		for _, body := range []string{"{", "null", "{} {}", "{} garbage", `{"x":"` + strings.Repeat("x", 1<<20) + `"}`, "{}" + strings.Repeat(" ", 1<<20)} {
			remoteError(t, remoteRequest(t, d, method, path, body), 400, "invalid_request")
		}
	}
	d.index.mu.Lock()
	d.index.sessions = map[string]*indexEntry{}
	d.index.mu.Unlock()
	entries = remoteObject(t, remoteRequest(t, d, "GET", "sessions", ""), 200, "entries")
	if string(entries["entries"]) != "[]" {
		t.Fatalf("empty entries=%s", entries["entries"])
	}
}

func remoteRelay(t *testing.T) (*httptest.Server, *wsremoterelay.MemoryStore) {
	t.Helper()
	store := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "relay-host-token", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(relay)
	t.Cleanup(func() { _ = relay.Close(); server.Close() })
	return server, store
}

func TestRemoteChatHealthPairAndRevoke(t *testing.T) {
	server, relayStore := remoteRelay(t)
	f := remoteFixture(t, nil, nil)
	for _, token := range []string{"relay-host-token", "wrong-token"} {
		body, _ := json.Marshal(map[string]string{"relay_url": server.URL, "host_token": token})
		w := remoteRequest(t, f.d, "POST", "serve/health", string(body))
		remoteObject(t, w, 200, "health_ok", "auth_ok", "protocol")
		var health wsremote.TransportHealth
		if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
			t.Fatal(err)
		}
		if !health.HealthOK || health.AuthOK != (token == "relay-host-token") || health.Protocol != "ws-remote-relay/v1" {
			t.Fatalf("health=%+v", health)
		}
		if token == "wrong-token" && health.Error == nil {
			t.Fatal("auth failure lacks error")
		}
		if strings.Contains(w.Body.String(), token) {
			t.Fatal("health leaked token")
		}
	}
	// Close a listener to get a deterministic unreachable endpoint.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	body, _ := json.Marshal(map[string]string{"relay_url": deadURL, "host_token": "private-token"})
	w := remoteRequest(t, f.d, "POST", "serve/health", string(body))
	var health wsremote.TransportHealth
	remoteObject(t, w, 200, "error")
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || health.HealthOK || health.AuthOK || health.Error == nil {
		t.Fatalf("unreachable=%s %v", w.Body, err)
	}
	// A malicious relay's reflected error/protocol cannot expose the input secret.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 401, map[string]any{"error": &wsremote.APIError{Code: "private-token", Message: "private-token", Detail: map[string]any{"token": "private-token"}}})
	}))
	defer echo.Close()
	body, _ = json.Marshal(map[string]string{"relay_url": echo.URL, "host_token": "private-token"})
	w = remoteRequest(t, f.d, "POST", "serve/health", string(body))
	remoteObject(t, w, 200, "error")
	if strings.Contains(w.Body.String(), "private-token") {
		t.Fatal("reflected health secret")
	}

	body, _ = json.Marshal(wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: server.URL, HostToken: "relay-host-token"})
	w = remoteRequest(t, f.d, "PUT", "serve/config", string(body))
	remoteObject(t, w, 200, "has_host_token")
	if strings.Contains(w.Body.String(), "relay-host-token") {
		t.Fatal("config leaked token")
	}
	w = remoteRequest(t, f.d, "POST", "pair/create", "")
	remoteObject(t, w, 200, "pairing_code", "pair_uri", "qr_svg", "expires_at")
	var pair wsremote.PairingCreateResult
	if err := json.Unmarshal(w.Body.Bytes(), &pair); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pair.PairURI, "ws-pair://v1?") || !strings.Contains(pair.QRSVG, "<svg") {
		t.Fatal("pair URI or QR missing")
	}
	uri, err := wsremote.ParsePairURI(pair.PairURI)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nonce := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 16))
	blob, err := wsremote.SealClientBlob(uri.HostPublicKey, uri.HostID, pair.PairingCode, wsremote.PairClientPayload{
		DevicePublicKey: key.PublicKey().Bytes(), DeviceLabel: "phone", DeviceKind: "pwa", Nonce: nonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	redeem, _ := json.Marshal(map[string]string{"pairing_code": pair.PairingCode, "client_blob": blob})
	resp, err := server.Client().Post(server.URL+"/v1/hosts/"+uri.HostID+"/pair/redeem", "application/json", bytes.NewReader(redeem))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("redeem=%d", resp.StatusCode)
	}
	wstestutil.Wait(t, "pair approved", func() (bool, string) {
		p, ok, err := relayStore.Pair(uri.HostID, pair.PairingCode)
		return err == nil && ok && p.Status == "approved", fmt.Sprintf("status=%s err=%v", p.Status, err)
	})
	w = remoteRequest(t, f.d, "GET", "devices", "")
	remoteObject(t, w, 200, "devices")
	var listed struct {
		Devices []wsremote.DeviceView `json:"devices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Devices) != 1 {
		t.Fatalf("devices=%s %v", w.Body, err)
	}
	device := listed.Devices[0]
	if device.Label != "phone" || device.Kind != "pwa" || device.PairedAt.IsZero() || device.LastSeenAt.IsZero() {
		t.Fatalf("device=%+v", device)
	}
	for _, secret := range []string{"relay-host-token", blob, nonce, "slot_token", "private_key"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("device view leaked secret")
		}
	}
	remoteObject(t, remoteRequest(t, f.d, "DELETE", "devices/"+device.DeviceID, ""), 200, "revoked")
	remoteError(t, remoteRequest(t, f.d, "DELETE", "devices/"+device.DeviceID, ""), 404, "device_not_found")
	if devices := f.bridge.ListDevices(); len(devices) != 0 {
		t.Fatal("revoked device retained")
	}
}

type remoteDrawer struct {
	ws     *websocket.Conn
	frames chan map[string]any
	done   chan struct{}
}

func remoteOpenDrawer(t *testing.T, d *Daemon, base, origin string) *remoteDrawer {
	t.Helper()
	config, err := websocket.NewConfig("ws"+strings.TrimPrefix(base, "http")+"/api/remote/local/ws", base)
	if origin == "" {
		config.Origin = &url.URL{}
	} else {
		config.Origin, err = url.ParseRequestURI(origin)
	}
	if err != nil {
		t.Fatal(err)
	}
	config.Header.Set("Cookie", authCookie(t, d).String())
	ws, err := websocket.DialConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	drawer := &remoteDrawer{ws: ws, frames: make(chan map[string]any, 256), done: make(chan struct{})}
	go func() {
		defer close(drawer.done)
		defer close(drawer.frames)
		for {
			var raw string
			if err := websocket.Message.Receive(ws, &raw); err != nil {
				return
			}
			var frame map[string]any
			if json.Unmarshal([]byte(raw), &frame) != nil {
				return
			}
			drawer.frames <- frame
		}
	}()
	t.Cleanup(func() { _ = ws.Close(); wstestutil.WaitSignal(t, "drawer read joined", drawer.done) })
	return drawer
}

func (d *remoteDrawer) receive(t *testing.T, kind string) map[string]any {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for {
		select {
		case frame, ok := <-d.frames:
			if !ok {
				t.Fatalf("socket closed waiting for %s", kind)
			}
			if frame["type"] == kind {
				return frame
			}
		case <-timer.C:
			t.Fatalf("waiting for drawer frame %s", kind)
		}
	}
}

func (d *remoteDrawer) send(t *testing.T, value any) {
	t.Helper()
	if err := websocket.JSON.Send(d.ws, value); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteChatLocalMultiDrawerAndACK(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	if _, err := f.bridge.SetSessionBinding("session", wsremote.LocalOnly); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(f.d.Handler())
	defer server.Close()
	a, b := remoteOpenDrawer(t, f.d, server.URL, server.URL), remoteOpenDrawer(t, f.d, server.URL, server.URL)
	for _, drawer := range []*remoteDrawer{a, b} {
		snapshot := drawer.receive(t, "directory_snapshot")
		if entries, ok := snapshot["entries"].([]any); !ok || len(entries) != 1 {
			t.Fatalf("snapshot=%v", snapshot)
		}
	}
	a.send(t, map[string]any{"type": "ping"})
	a.receive(t, "pong")
	if err := websocket.Message.Send(a.ws, "{malformed"); err != nil {
		t.Fatal(err)
	}
	if frame := a.receive(t, "error"); frame["code"] != "invalid_frame" {
		t.Fatalf("error=%v", frame)
	}
	a.send(t, map[string]any{"type": "ping"})
	a.receive(t, "pong")
	a.send(t, wsremote.MessageEnvelope{V: 1, Type: "message", EventID: "event-A", ConvID: "conv-A", ConvKind: wsremote.DirectMessage, SessionReplyID: "session", Sender: "drawer", Text: "hello"})
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	var del wsremote.Delivery
	select {
	case del = <-f.deliveries:
	case <-timer.C:
		t.Fatal("local admission")
	}
	if del.ClientID != wsremote.LocalDrawerClientID {
		t.Fatal("local trust lost")
	}
	peer, err := f.mail.ValidatePeer("session", del.Handle)
	if err != nil || !peer.TrustedLocal {
		t.Fatalf("peer trust=%v err=%v", peer.TrustedLocal, err)
	}
	if err := f.mail.SendReply("session", del.Handle, "explicit reply"); err != nil {
		t.Fatal(err)
	}
	replyA, replyB := a.receive(t, "reply"), b.receive(t, "reply")
	seq, ok := replyA["seq"].(float64)
	if !ok || seq <= 0 || replyB["seq"] != seq || replyA["conv_id"] != "conv-A" || replyA["text"] != "explicit reply" {
		t.Fatalf("fanout A=%v B=%v", replyA, replyB)
	}
	b.send(t, map[string]any{"type": "ack", "conv_id": "conv-A", "up_to_seq": seq})
	// The per-connection error proves the non-owner ACK has been handled.
	if frame := b.receive(t, "error"); frame["code"] != "invalid_frame" {
		t.Fatal(frame)
	}
	rows, err := f.mail.ListPendingOutbox(wsremote.LocalDrawerClientID, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Seq == int64(seq) {
			found = true
		}
	}
	if !found {
		t.Fatal("non-owner drained reply")
	}
	a.send(t, map[string]any{"type": "ack", "conv_id": "conv-A", "up_to_seq": seq})
	wstestutil.Wait(t, "owner ACK commits", func() (bool, string) {
		rows, err := f.mail.ListPendingOutbox(wsremote.LocalDrawerClientID, 0)
		for _, row := range rows {
			if row.Seq == int64(seq) {
				return false, "reply still pending"
			}
		}
		return err == nil, fmt.Sprint(err)
	})
	if f.bridge.ServeStatus().RelayURL != "" {
		t.Fatal("test accidentally configured relay")
	}
	// A local native client may omit Origin; the outer guard still requires auth.
	native := remoteOpenDrawer(t, f.d, server.URL, "")
	native.receive(t, "directory_snapshot")
}

type remoteBlockingCommands struct{ entered chan struct{} }

func (*remoteBlockingCommands) LookPath(name string) (string, error) { return name, nil }
func (c *remoteBlockingCommands) Run(ctx context.Context, _ wsremote.CommandSpec, output func(string)) error {
	output("https://dash.cloudflare.com/oauth")
	close(c.entered)
	<-ctx.Done()
	return ctx.Err()
}

func TestRemoteChatCFDeployRoutesAndProgress(t *testing.T) {
	commands := &remoteBlockingCommands{entered: make(chan struct{})}
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) { o.CFDeploy.Commands = commands })
	server := httptest.NewServer(f.d.Handler())
	defer server.Close()
	drawer := remoteOpenDrawer(t, f.d, server.URL, server.URL)
	drawer.receive(t, "directory_snapshot")
	remoteObject(t, remoteRequest(t, f.d, "GET", "serve/cf-deploy/status", ""), 200, "job_id", "state", "step")
	started := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/start", ""), 200, "job_id", "state")
	if string(started["state"]) != `"running"` || string(started["job_id"]) == `""` {
		t.Fatalf("start=%v", started)
	}
	wstestutil.WaitSignal(t, "OAuth process entered", commands.entered)
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, "{}"), 409, "deploy_running")
	}
	remoteError(t, remoteRequest(t, f.d, "PUT", "serve/config", `{"transport_kind":"direct_relay_ws","relay_url":"https://direct.example","host_token":"direct-token"}`), 409, "deploy_running")
	frame := drawer.receive(t, "cf_deploy_progress")
	if frame["job_id"] == "" || frame["state"] != "running" {
		t.Fatal(frame)
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/start", `{"account_id":"account"}`), 409, "deploy_running")
	status := remoteObject(t, remoteRequest(t, f.d, "GET", "serve/cf-deploy/status", ""), 200, "job_id", "state", "step")
	if string(status["state"]) != `"running"` {
		t.Fatalf("status=%v", status)
	}
	cancelled := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/cancel", ""), 200, "cancelled")
	if string(cancelled["cancelled"]) != "true" {
		t.Fatal("deploy not cancelled")
	}
	status = remoteObject(t, remoteRequest(t, f.d, "GET", "serve/cf-deploy/status", ""), 200, "state")
	if string(status["state"]) != `"cancelled"` {
		t.Fatalf("status=%v", status)
	}
}

func TestRemoteSessionDirectoryOnlyReadsRAM(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.snapshots = &SnapshotCache{load: func(string) (parsedSnapshot, error) { panic("snapshot disk read") }}
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("git read") }, nil, nil)
	root := filepath.Join(d.dir, "repo")
	linked := filepath.Join(d.dir, "linked")
	detached := filepath.Join(d.dir, "detached")
	plain := filepath.Join(d.dir, "plain")
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: linked, Branch: "feature"}, {Path: detached, Branch: "ignored", Detached: true}}}
	for _, spec := range []struct {
		id, project string
		hosted      bool
	}{
		{"busy", linked, true}, {"idle", plain, false}, {"detached", detached, false}, {"stopped", linked, false}, {"hidden", plain, false},
	} {
		s := remoteTestSession(spec.id, spec.project)
		s.Hosted = spec.hosted
		s.Hidden = spec.id == "hidden"
		if spec.id == "stopped" {
			s.Hosted, s.HostStopped, s.HostExitReason = true, true, "crash"
			s.HostStoppedAt = "2026-01-01T00:00:00Z"
		}
		s.RegisteredAt = "2020-01-01T00:00:00Z"
		s.HeartbeatAt = time.Now().Format(time.RFC3339Nano)
		s.LastCallAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
		s.SnapshotUpdatedAt = time.Now().Add(2 * time.Hour)
		remotePutSession(d, s)
	}
	d.snapshots.SetLive(d.dir, "busy", wslive.Snapshot{Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}}})
	// The fallback path must not find the conflicting snapshot on disk.
	if err := os.MkdirAll(SessionDir(d.dir, "idle"), 0700); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, d.dir, "idle", &wslive.Snapshot{Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}}})
	beforeWanted, beforePending := len(d.rail.wanted), len(d.rail.pending)
	beforeFiles := wsstate.FileIOCounters()
	beforeHits, beforeMisses := d.snapshots.Counts()
	t.Setenv("PATH", t.TempDir()) // Any attempted git executable lookup fails.
	provider := d.RemoteSessionDirectory(nil)
	for i := 0; i < 100; i++ {
		entries := provider.ListSessions()
		if len(entries) != 4 {
			t.Fatalf("entries=%+v", entries)
		}
		for _, entry := range entries {
			s, _ := d.index.Session(entry.SessionReplyID)
			if !entry.UpdatedAt.Equal(s.SnapshotUpdatedAt) {
				t.Fatalf("updated_at=%v", entry.UpdatedAt)
			}
		}
		busy, _ := provider.GetSession("busy")
		if busy.DirName != "repo" || busy.BranchName != "feature" || busy.DeliveryMode != wsremote.AutoWake || busy.TurnState != "busy" || busy.Status != "active" || !busy.Hosted || busy.Harness != "codex" || busy.SessionLabel != "session label" {
			t.Fatalf("busy=%+v", busy)
		}
		idle, _ := provider.GetSession("idle")
		if idle.DirName != "plain" || idle.BranchName != "" || idle.DeliveryMode != wsremote.ManualPoll || idle.TurnState != "idle" {
			t.Fatalf("idle=%+v", idle)
		}
		detached, _ := provider.GetSession("detached")
		if detached.DirName != "repo" || detached.BranchName != "" {
			t.Fatalf("detached=%+v", detached)
		}
		stopped, _ := provider.GetSession("stopped")
		if stopped.Status != "stopped" || stopped.TurnState != "stopped" || stopped.DeliveryMode != wsremote.Stopped {
			t.Fatalf("stopped=%+v", stopped)
		}
		if _, ok := provider.GetSession("hidden"); ok {
			t.Fatal("hidden session exposed")
		}
	}
	afterHits, afterMisses := d.snapshots.Counts()
	if afterHits != beforeHits || afterMisses != beforeMisses || !reflect.DeepEqual(beforeFiles, wsstate.FileIOCounters()) {
		t.Fatal("directory touched file cache or filesystem")
	}
	if len(d.rail.wanted) != beforeWanted || len(d.rail.pending) != beforePending || len(d.rail.wake) != 0 || d.rail.reads != 0 || d.rail.running {
		t.Fatal("directory scheduled git work")
	}
	classified := d.RemoteSessionDirectory(func(string) wsremote.SessionClass { return wsremote.Stopped })
	entry, _ := classified.GetSession("busy")
	if entry.Status != "stopped" || entry.TurnState != "stopped" || entry.DeliveryMode != wsremote.Stopped {
		t.Fatalf("classifier=%+v", entry)
	}
	// Timestamps choose the newest parseable candidate rather than field order.
	s := remoteTestSession("times", plain)
	s.Hosted, s.HostStopped = true, true
	s.RegisteredAt = "2030-01-01T00:00:00Z"
	s.HeartbeatAt = "invalid"
	s.LastCallAt = "2028-01-01T00:00:00.123456789Z"
	remotePutSession(d, s)
	entry, _ = provider.GetSession("times")
	if entry.UpdatedAt.Format(time.RFC3339) != "2030-01-01T00:00:00Z" {
		t.Fatalf("time=%v", entry.UpdatedAt)
	}
	d.snapshots = nil // Must not invoke nil lastKnown's disk fallback.
	entry, _ = provider.GetSession("idle")
	if entry.TurnState != "idle" {
		t.Fatal(entry.TurnState)
	}
	d.index = nil
	if entries := provider.ListSessions(); entries == nil || len(entries) != 0 {
		t.Fatal("nil index")
	}
	if _, ok := provider.GetSession("busy"); ok {
		t.Fatal("nil index lookup")
	}
}

func TestRemoteChatLiveTurnBroadcastAndDaemonClose(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	register(t, dir, "session", project, time.Now())
	source := newPageFake()
	source.setPage("session", PageContent{Seq: 1})
	d := startIndexedDaemon(t, dir, source, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true })
	wstestutil.Wait(t, "initial indexed session", func() (bool, string) {
		_, ok := d.Index().Session("session")
		return d.Index().Loaded() && ok, "index not ready"
	})
	f := remoteFixture(t, d, nil)
	drawerA := remoteOpenDrawer(t, d, endpointURL(d.Endpoint(), ""), endpointURL(d.Endpoint(), ""))
	drawerB := remoteOpenDrawer(t, d, endpointURL(d.Endpoint(), ""), endpointURL(d.Endpoint(), ""))
	drawerA.receive(t, "directory_snapshot")
	drawerB.receive(t, "directory_snapshot")
	slot, ok := d.OpenHostedSlot(SessionDir(dir, "session"))
	if !ok {
		t.Fatal("live slot unavailable")
	}
	t.Cleanup(slot.Close)
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "codex", UpdatedAt: time.Now().UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}}}
	slot.Publish(snap)
	for _, drawer := range []*remoteDrawer{drawerA, drawerB} {
		// A directory delta precedes its turn notification.
		delta := drawer.receive(t, "directory_delta")
		rows, ok := delta["upsert"].([]any)
		if !ok || len(rows) != 1 || rows[0].(map[string]any)["turn_state"] != "busy" {
			t.Fatal(delta)
		}
		turn := drawer.receive(t, "turn_status")
		if turn["status"] != "turn_busy" || turn["session_reply_id"] != "session" {
			t.Fatal(turn)
		}
	}
	snap.Lead.Phase = wslive.PhaseIdle
	snap.UpdatedAt++
	slot.Publish(snap)
	for _, drawer := range []*remoteDrawer{drawerA, drawerB} {
		delta := drawer.receive(t, "directory_delta")
		if delta["upsert"].([]any)[0].(map[string]any)["turn_state"] != "idle" {
			t.Fatal(delta)
		}
		if turn := drawer.receive(t, "turn_status"); turn["status"] != "turn_idle" {
			t.Fatal(turn)
		}
	}
	// Stop the daemon while sockets and the bridge remain open. Shutdown must
	// release hijacked readers even before BeforeUnlock detaches the bridge.
	d.Close()
	wstestutil.WaitSignal(t, "first socket closed on daemon stop", drawerA.done)
	wstestutil.WaitSignal(t, "second socket closed on daemon stop", drawerB.done)
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
}

// The gate exposes a blocked socket write without filling OS-specific buffers
// or measuring elapsed time. Closing the underlying socket must release it.
type remoteGatedConn struct {
	net.Conn
	armed   atomic.Bool
	entered chan struct{}
	stopped chan struct{}
	once    sync.Once
}

func (c *remoteGatedConn) Write(p []byte) (int, error) {
	if c.armed.CompareAndSwap(true, false) {
		close(c.entered)
		<-c.stopped
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}
func (c *remoteGatedConn) Close() error {
	c.once.Do(func() { close(c.stopped) })
	return c.Conn.Close()
}

type remoteGatedWriter struct {
	http.ResponseWriter
	attached chan *remoteGatedConn
}

func (w *remoteGatedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, _, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	gated := &remoteGatedConn{Conn: conn, entered: make(chan struct{}), stopped: make(chan struct{})}
	w.attached <- gated
	return gated, bufio.NewReadWriter(bufio.NewReader(gated), bufio.NewWriter(gated)), nil
}

func TestRemoteChatStopInterruptsBlockedSocketWriter(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	attached := make(chan *remoteGatedConn, 1)
	handler := f.d.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(&remoteGatedWriter{ResponseWriter: w, attached: attached}, r)
	}))
	defer server.Close()
	drawer := remoteOpenDrawer(t, f.d, server.URL, server.URL)
	drawer.receive(t, "directory_snapshot")
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	var gated *remoteGatedConn
	select {
	case gated = <-attached:
	case <-timer.C:
		t.Fatal("socket not attached")
	}
	gated.armed.Store(true)
	drawer.send(t, map[string]any{"type": "ping"})
	wstestutil.WaitSignal(t, "socket writer blocked", gated.entered)
	close(f.d.stop)
	wstestutil.WaitSignal(t, "blocked socket closed on stop", gated.stopped)
	wstestutil.WaitSignal(t, "blocked socket reader joined", drawer.done)
}

func TestRemotePairAndRevokeErrorMappings(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
	}{
		{"unauthorized", 401}, {"rate_limited", 429}, {"private-relay-error", 502},
	} {
		t.Run(tc.code, func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/pair/pending") {
					writeJSON(w, 200, map[string]any{"pending": []any{}})
					return
				}
				writeJSON(w, 503, map[string]any{"error": map[string]any{"code": tc.code, "message": "private-detail", "detail": map[string]string{"secret": "private-detail"}}})
			}))
			defer relay.Close()
			f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
				c := o.Store.ServeConfig()
				c.TransportKind = wsremote.TransportDirectRelayWS
				c.RelayURL = relay.URL
				c.HostToken = "private-host-token"
				if err := o.Store.SetServeConfig(c); err != nil {
					t.Fatal(err)
				}
			})
			w := remoteRequest(t, f.d, "POST", "pair/create", "")
			code := tc.code
			if tc.status == 502 {
				code = "pairing_failed"
			}
			remoteError(t, w, tc.status, code)
			if strings.Contains(w.Body.String(), "private-") {
				t.Fatal("pairing error reflected relay diagnostics")
			}
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			device := wsremote.PairedDevice{DeviceID: "dev-revoke-fail", SlotID: "dev-revoke-fail", PublicKey: key.PublicKey().Bytes()}
			if err := f.store.UpsertDevice(device); err != nil {
				t.Fatal(err)
			}
			w = remoteRequest(t, f.d, "DELETE", "devices/"+device.DeviceID, "")
			remoteError(t, w, 502, "revoke_failed")
			if strings.Contains(w.Body.String(), "private-") {
				t.Fatal("revoke error reflected relay diagnostics")
			}
			if _, ok := f.store.Device(device.DeviceID); !ok {
				t.Fatal("failed revocation deleted device")
			}
		})
	}
}

// Both metadata interfaces must be consulted even when SessionMeta knows the row.
type remoteDirectoryAgentHost struct {
	*stubWhiteboardAgentHost
	recordsMu sync.RWMutex
	records   map[string]AgentRecordSnapshot
}

func (h *remoteDirectoryAgentHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.recordsMu.RLock()
	defer h.recordsMu.RUnlock()
	record, ok := h.records[id]
	return record, ok
}

type remoteDirectoryTransport struct {
	wsremote.RemoteTransport
	events chan wsremote.TransportEvent
	sent   chan wsremote.TransportEnvelope
}

func (r *remoteDirectoryTransport) Connect(context.Context) error { return nil }
func (r *remoteDirectoryTransport) Close() error                  { return nil }
func (r *remoteDirectoryTransport) Status() wsremote.TransportStatus {
	return wsremote.TransportStatus{State: wsremote.ConnConnected}
}
func (r *remoteDirectoryTransport) Frames() <-chan wsremote.TransportEvent { return r.events }
func (r *remoteDirectoryTransport) Send(_ context.Context, e wsremote.TransportEnvelope) error {
	r.sent <- e
	return nil
}

func TestRemoteSessionDirectoryEligibility(t *testing.T) {
	transport := &remoteDirectoryTransport{events: make(chan wsremote.TransportEvent, 8), sent: make(chan wsremote.TransportEnvelope, 64)}
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		o.RemoteFactory = func(wsremote.RelayWSTransportOptions) (wsremote.RemoteTransport, error) { return transport, nil }
	})
	d := f.d
	d.agents = &remoteDirectoryAgentHost{
		stubWhiteboardAgentHost: &stubWhiteboardAgentHost{meta: map[string]AgentSessionMeta{
			"metachild": {IsChild: true}, "recordchild": {},
		}},
		records: map[string]AgentRecordSnapshot{"recordchild": {Parent: &AgentRecordParent{ReplyID: "parent"}}},
	}
	d.cardBound = func(id string) bool { return id == "cardchild" }
	cases := []struct {
		id   string
		edit func(*Session)
		want bool
	}{
		{"hidden", func(s *Session) { s.Hidden = true }, false},
		{"archived", func(s *Session) { s.Hosted, s.Hidden = true, true }, false},
		{"pending", func(s *Session) { s.Hosted, s.EndedAt = true, "2026-01-01T00:00:00Z" }, false},
		{"ended", func(s *Session) { s.EndedAt = "2026-01-01T00:00:00Z" }, false},
		{"nonlive", func(s *Session) { s.HeartbeatAt = "2020-01-01T00:00:00Z" }, false},
		{"unlisted", func(s *Session) { s.Registration.Unlisted = true }, false},
		{"parent", func(s *Session) { s.ParentReplyID = "session" }, false},
		{"cardchild", func(*Session) {}, false},
		{"metachild", func(*Session) {}, false},
		{"recordchild", func(*Session) {}, false},
		{"stopped", func(s *Session) {
			s.Hosted, s.HostStopped, s.HostExitReason = true, true, "crash"
			s.HostStoppedAt = "2026-01-01T00:00:00Z"
		}, true},
		{"asleep", func(s *Session) { s.Hosted, s.HostStopped = true, true }, true},
		{"agentlead", func(s *Session) { s.Agent, s.Hosted = true, true }, true},
	}
	for _, tc := range cases {
		s := remoteTestSession(tc.id, d.dir)
		tc.edit(&s)
		remotePutSession(d, s)
		// Seed bindings before filtering: stale persisted bindings cannot confer eligibility.
		if err := f.mail.SetBinding(tc.id, wsremote.RemoteBound); err != nil {
			t.Fatal(err)
		}
		f.bridge.NotifyDirectoryChanged()
	}
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	obj := remoteObject(t, remoteRequest(t, d, "GET", "sessions", ""), 200, "entries")
	var httpEntries []wsremote.SessionDirectoryEntry
	if err := json.Unmarshal(obj["entries"], &httpEntries); err != nil {
		t.Fatal(err)
	}
	drawer := remoteOpenDrawer(t, d, server.URL, server.URL)
	raw, err := json.Marshal(drawer.receive(t, "directory_snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	var local wsremote.DirectorySnapshotEnvelope
	if err := json.Unmarshal(raw, &local); err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	device := wsremote.PairedDevice{DeviceID: "phone", SlotID: "phone", PublicKey: key.PublicKey().Bytes(), SlotToken: "test-token"}
	if err := f.store.UpsertDevice(device); err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: "http://127.0.0.1:12345", HostToken: "test-token"})
	remoteObject(t, remoteRequest(t, d, "PUT", "serve/config", string(config)), 200, "transport_kind")
	transport.events <- wsremote.TransportEvent{Kind: wsremote.TransportEventDeviceOnline, SlotID: device.SlotID}
	host := f.store.HostIdentity()
	keys, err := wsremote.DeriveDirectionalKeys(key.Bytes(), host.PublicKey, host.HostID, device.SlotID)
	if err != nil {
		t.Fatal(err)
	}
	var remote []wsremote.SessionDirectoryEntry
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for remote == nil {
		select {
		case envelope := <-transport.sent:
			if envelope.Kind != wsremote.TransportSendEnvelope {
				continue
			}
			plain, err := wsremote.OpenEnvelope(keys.H2D, host.HostID, device.SlotID, wsremote.DirectionH2D, envelope.EnvelopeID, envelope.Ciphertext)
			if err != nil {
				t.Fatal(err)
			}
			var snapshot wsremote.DirectorySnapshotEnvelope
			if err := json.Unmarshal(plain, &snapshot); err != nil {
				t.Fatal(err)
			}
			if snapshot.Type == "directory_snapshot" {
				remote = snapshot.Entries
			}
		case <-timer.C:
			t.Fatal("waiting for encrypted remote directory snapshot")
		}
	}
	for name, entries := range map[string][]wsremote.SessionDirectoryEntry{
		"GET": httpEntries, "local WS snapshot": local.Entries, "remote-bound snapshot": remote,
	} {
		t.Run(name, func(t *testing.T) {
			ids := map[string]bool{}
			for _, entry := range entries {
				ids[entry.SessionReplyID] = true
			}
			for _, tc := range cases {
				if ids[tc.id] != tc.want {
					t.Errorf("%s listed=%v, want %v", tc.id, ids[tc.id], tc.want)
				}
			}
		})
	}
	for _, tc := range cases {
		if _, ok := d.RemoteSessionDirectory(nil).GetSession(tc.id); ok != tc.want {
			t.Errorf("GetSession(%s)=%v, want %v", tc.id, ok, tc.want)
		}
		if !tc.want {
			remoteError(t, remoteRequest(t, d, "PUT", "sessions/"+tc.id+"/binding", `{"binding_mode":"local_only"}`), 404, "unknown_session")
		}
	}
}

func TestRemoteLifecycleMethodAndClosedBridge(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		w := remoteRequest(t, f.d, "GET", path, "")
		remoteError(t, w, 405, "method_not_allowed")
		if w.Header().Get("Allow") != "POST" {
			t.Fatal(w.Header())
		}
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/verify", "{}"), 409, "no_pending_deploy")
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, "{}"), 503, "bridge_unavailable")
	}
}

type remoteDeleteCommands struct {
	output string
	err    error
	specs  []wsremote.CommandSpec
}

func (c *remoteDeleteCommands) LookPath(s string) (string, error) { return s, nil }
func (c *remoteDeleteCommands) Run(_ context.Context, spec wsremote.CommandSpec, output func(string)) error {
	c.specs = append(c.specs, spec)
	output(c.output)
	return c.err
}

func TestRemoteTeardownHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, output, code string
		status             int
	}{
		{"success", "", "", 200},
		{"accounts", "multiple accounts\nFirst (aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)\nSecond (bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb)", "multiple_accounts_select", 409},
		{"auth", "not authenticated private-secret", "auth_required", 401},
		{"failure", "private-secret HOST_TOKEN", "teardown_failed", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commands := &remoteDeleteCommands{output: tc.output}
			if tc.status != 200 {
				commands.err = errors.New("private-secret")
			}
			f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) { o.CFDeploy.Commands = commands })
			if err := f.store.SetPendingHostToken("private-secret"); err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetCFDeployMetadata(wsremote.CFDeployMetadata{WorkerName: "test-worker", PendingRelayURL: "https://test.example"}); err != nil {
				t.Fatal(err)
			}
			before, meta := f.store.ServeConfig(), f.store.CFDeployMetadata()
			w := remoteRequest(t, f.d, "POST", "serve/cf-deploy/teardown", `{"account_id":"explicit-account"}`)
			if tc.status == 200 {
				remoteObject(t, w, 200, "transport_kind")
			} else {
				remoteError(t, w, tc.status, tc.code)
				if !reflect.DeepEqual(before, f.store.ServeConfig()) || !reflect.DeepEqual(meta, f.store.CFDeployMetadata()) {
					t.Fatal("failed teardown mutated local state")
				}
			}
			if strings.Contains(w.Body.String(), "private-secret") || strings.Contains(w.Body.String(), "HOST_TOKEN") {
				t.Fatal(w.Body)
			}
			if tc.code == "multiple_accounts_select" {
				var body struct {
					Error wsremote.APIError `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(body.Error.Detail)
				if !strings.Contains(string(raw), `"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"First"`) {
					t.Fatal(string(raw))
				}
			}
			if len(commands.specs) != 1 || !strings.Contains(strings.Join(commands.specs[0].Env, " "), "CLOUDFLARE_ACCOUNT_ID=explicit-account") {
				t.Fatal(commands.specs)
			}
		})
	}
}

func TestRemoteVerifyAndDisconnectHTTP(t *testing.T) {
	relay, _ := remoteRelay(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var probes atomic.Int32
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		o.CFDeploy.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if probes.Add(1) == 1 {
				return nil, errors.New("private-probe-secret")
			}
			return http.DefaultTransport.RoundTrip(r)
		})}
		o.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	server := httptest.NewServer(f.d.Handler())
	defer server.Close()
	drawer := remoteOpenDrawer(t, f.d, server.URL, server.URL)
	drawer.receive(t, "directory_snapshot")
	if err := f.store.SetPendingHostToken("relay-host-token"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetCFDeployMetadata(wsremote.CFDeployMetadata{WorkerName: "test-worker", PendingRelayURL: relay.URL}); err != nil {
		t.Fatal(err)
	}
	w := remoteRequest(t, f.d, "GET", "serve/status", "")
	remoteObject(t, w, 200, "worker_name", "has_staged_cf_worker", "can_verify_only")
	if strings.Contains(w.Body.String(), "relay-host-token") || strings.Contains(w.Body.String(), "pending_host_token") {
		t.Fatal(w.Body)
	}
	started := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/cf-deploy/verify", "{}"), 200, "job_id", "state")
	if string(started["state"]) != `"running"` {
		t.Fatal(started)
	}
	wstestutil.WaitSignal(t, "failed verification probe", entered)
	for _, path := range []string{"serve/cf-deploy/verify", "serve/disconnect", "serve/cf-deploy/teardown"} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, "{}"), 409, "deploy_running")
	}
	remoteError(t, remoteRequest(t, f.d, "PUT", "serve/config", `{"transport_kind":"direct_relay_ws","relay_url":"https://direct.example","host_token":"direct-token"}`), 409, "deploy_running")
	status := remoteObject(t, remoteRequest(t, f.d, "GET", "serve/cf-deploy/status", ""), 200, "worker_url", "can_verify_only", "last_probe_detail")
	if strings.Contains(string(status["last_probe_detail"]), "private-probe-secret") {
		t.Fatal(status)
	}
	for {
		frame := drawer.receive(t, "cf_deploy_progress")
		if frame["last_probe_detail"] != nil {
			if frame["worker_url"] != relay.URL || frame["can_verify_only"] != true {
				t.Fatal(frame)
			}
			break
		}
	}
	once.Do(func() { close(release) })
	wstestutil.Wait(t, "verification completes", func() (bool, string) {
		s := f.bridge.CFDeployStatus()
		return s.State == wsremote.DeploySucceeded, fmt.Sprintf("%+v", s)
	})
	if f.store.ServeConfig().TransportKind != wsremote.TransportCFOAuth {
		t.Fatal("pending deployment not promoted")
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertDevice(wsremote.PairedDevice{DeviceID: "preserved", SlotID: "preserved", PublicKey: key.PublicKey().Bytes()}); err != nil {
		t.Fatal(err)
	}
	view := remoteObject(t, remoteRequest(t, f.d, "POST", "serve/disconnect", "{}"), 200, "transport_kind", "can_verify_only")
	if string(view["transport_kind"]) != `"local_only"` || string(view["can_verify_only"]) != "true" {
		t.Fatal(view)
	}
	if _, ok := f.store.Device("preserved"); !ok {
		t.Fatal("disconnect removed device")
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "pair/create", "{}"), 409, "relay_not_configured")
}

func TestRemoteSessionDirectoryWorkspaceGrouping(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("directory scheduled Git") }, nil, nil)
	root := filepath.Join(d.dir, "private-parent", "repo")
	linked := filepath.Join(d.dir, "private-pool", "feature")
	plain := filepath.Join(d.dir, "private-folder", "notes")
	other := filepath.Join(d.dir, "another-parent", "repo")
	for _, tc := range []struct{ id, path, common string }{
		{"root", root, filepath.Join(root, ".git")},
		{"linked", linked, filepath.Join(root, ".git")},
		{"linked-again", filepath.Join(linked, "."), filepath.Join(root, ".git")},
		{"plain", plain, ""}, {"other", other, filepath.Join(other, ".git")},
	} {
		s := remoteTestSession(tc.id, tc.path)
		s.Hosted = true
		s.GitCommonDir = tc.common
		remotePutSession(d, s)
	}
	provider := d.RemoteSessionDirectory(nil)
	get := func(id string) wsremote.SessionDirectoryEntry {
		t.Helper()
		e, ok := provider.GetSession(id)
		if !ok {
			t.Fatalf("missing %s", id)
		}
		return e
	}
	r, l, l2, p, o := get("root"), get("linked"), get("linked-again"), get("plain"), get("other")
	if r.WorkspaceKey == "" || r.WorkspaceKey != l.WorkspaceKey || r.WorkspaceName != "repo" || l.WorkspaceName != "repo" || !r.IsRoot || l.IsRoot || r.IsPlainFolder || l.IsPlainFolder {
		t.Fatalf("repository grouping: root=%+v linked=%+v", r, l)
	}
	if r.WorktreeKey == l.WorktreeKey || l.WorktreeKey != l2.WorktreeKey || len(l.WorktreeKey) != 32 || len(l.WorkspaceKey) != 32 {
		t.Fatal("worktree identities not distinct/stable opaque hashes")
	}
	if o.WorkspaceName != r.WorkspaceName || o.WorkspaceKey == r.WorkspaceKey {
		t.Fatal("same-name repositories collided")
	}
	if !p.IsPlainFolder || p.IsRoot || p.WorkspaceKey != p.WorktreeKey || p.WorkspaceName != "notes" {
		t.Fatalf("plain=%+v", p)
	}
	// Exercise the full serialized projection, not just the key helper.
	raw, err := json.Marshal(provider.ListSessions())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{d.dir, "private-parent", "private-pool", "private-folder", "another-parent"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("directory leaked private path %q: %s", secret, raw)
		}
	}
	// Warm rail data and memoized pageview fallback resolve old registrations.
	d.rail.repos[plain] = railRepo{} // A failed/unread rail request is not repository evidence.
	if e := get("plain"); !e.IsPlainFolder {
		t.Fatal("unread cache entry classified a plain folder as a repository")
	}
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: linked}}}
	cached := remoteTestSession("cached", linked)
	cached.Hosted = true
	remotePutSession(d, cached)
	if get("cached").WorkspaceKey != r.WorkspaceKey {
		t.Fatal("rail cache grouping differs from registration")
	}
	fallback := filepath.Join(d.dir, "fallback")
	railFallbacks.Store(fallback, root)
	t.Cleanup(func() { railFallbacks.Delete(fallback) })
	cached.ReplyID, cached.Project = "fallback", fallback
	remotePutSession(d, cached)
	if get("fallback").WorkspaceKey != r.WorkspaceKey {
		t.Fatal("pageview memo grouping differs")
	}
	raw, err = json.Marshal(wsremote.SessionDirectoryEntry{})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"workspace_key", "workspace_name", "worktree_key", "is_root", "is_plain_folder"} {
		if bytes.Contains(raw, []byte(field)) {
			t.Fatalf("optional field %s present in legacy zero entry: %s", field, raw)
		}
	}
}

func TestRemoteSessionDirectoryContainingWorktree(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("unexpected Git read") }, nil, nil)
	root := filepath.Join(d.dir, "repo")
	linked := filepath.Join(root, "trees", "feature")
	// Nested linked worktrees must beat the containing main worktree.
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}, {Path: linked}}}
	for _, common := range []string{"", filepath.Join(root, ".git")} {
		for _, tc := range []struct {
			project, tree string
			isRoot, plain bool
		}{
			{root, root, true, false}, {filepath.Join(root, "sub"), root, true, false},
			{linked, linked, false, false}, {filepath.Join(linked, "sub", "deep"), linked, false, false},
		} {
			s := remoteTestSession("session", tc.project)
			s.Hosted = true
			s.GitCommonDir = common
			remotePutSession(d, s)
			e, ok := d.RemoteSessionDirectory(nil).GetSession("session")
			if !ok || e.WorkspaceKey != remoteDirectoryKey(root) || e.WorktreeKey != remoteDirectoryKey(tc.tree) || e.IsRoot != tc.isRoot || e.IsPlainFolder != tc.plain {
				t.Fatalf("project=%s common=%s: %+v", tc.project, common, e)
			}
		}
	}
	// A shared string prefix is not containment at a directory boundary.
	s := remoteTestSession("sibling", root+"-other")
	s.Hosted = true
	remotePutSession(d, s)
	e, _ := d.RemoteSessionDirectory(nil).GetSession("sibling")
	if !e.IsPlainFolder || e.WorkspaceKey == remoteDirectoryKey(root) {
		t.Fatalf("sibling grouped into repo: %+v", e)
	}
}

func TestRemoteSessionDirectorySubfolderDisplayMetadata(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) { panic("unexpected Git read") }, nil, nil)
	root := filepath.Join(d.dir, "repo")
	linked := filepath.Join(d.dir, "linked")
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root, Branch: "main"}, {Path: linked, Branch: "feat/tree"}}}
	for _, tc := range []struct{ id, path string }{
		{"a-root-sub", filepath.Join(root, "src")}, {"z-root", root},
		{"a-linked-sub", filepath.Join(linked, "src")}, {"z-linked", linked},
	} {
		s := remoteTestSession(tc.id, tc.path)
		s.Hosted = true
		s.GitCommonDir = filepath.Join(root, ".git")
		remotePutSession(d, s)
	}
	entries := d.RemoteSessionDirectory(nil).ListSessions()
	sort.Slice(entries, func(i, j int) bool { return entries[i].SessionReplyID < entries[j].SessionReplyID })
	seen := map[string]bool{}
	for _, e := range entries {
		branch := "feat/tree"
		isRoot := strings.Contains(e.SessionReplyID, "root")
		if isRoot {
			branch = "main"
		}
		if e.DirName != "repo" || e.WorkspaceName != "repo" || e.BranchName != branch || e.IsRoot != isRoot {
			t.Fatalf("subfolder display differs from containing worktree: %+v", e)
		}
		if !seen[e.WorktreeKey] && !strings.HasPrefix(e.SessionReplyID, "a-") {
			t.Fatalf("fixture must expose subfolder first: %+v", e)
		}
		seen[e.WorktreeKey] = true
	}
	if len(seen) != 2 {
		t.Fatalf("worktree groups=%d", len(seen))
	}
}

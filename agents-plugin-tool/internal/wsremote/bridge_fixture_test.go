package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

type bridgeTestDirectory struct {
	mu      sync.RWMutex
	entries []SessionDirectoryEntry
}

func (d *bridgeTestDirectory) ListSessions() []SessionDirectoryEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return append([]SessionDirectoryEntry(nil), d.entries...)
}
func (d *bridgeTestDirectory) GetSession(id string) (SessionDirectoryEntry, bool) {
	for _, e := range d.ListSessions() {
		if e.SessionReplyID == id {
			return e, true
		}
	}
	return SessionDirectoryEntry{}, false
}
func (d *bridgeTestDirectory) label(id, label string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.entries {
		if d.entries[i].SessionReplyID == id {
			d.entries[i].SessionLabel = label
		}
	}
}

type bridgeTestTransport struct {
	mu      sync.Mutex
	frames  chan TransportEvent
	sent    []TransportEnvelope
	sendErr error
	state   ConnectionState
}

func newBridgeTestTransport() *bridgeTestTransport {
	return &bridgeTestTransport{frames: make(chan TransportEvent, 128)}
}
func (m *bridgeTestTransport) Connect(context.Context) error {
	m.mu.Lock()
	m.state = ConnConnected
	m.mu.Unlock()
	return nil
}
func (m *bridgeTestTransport) Send(_ context.Context, e TransportEnvelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, e)
	return m.sendErr
}
func (m *bridgeTestTransport) Frames() <-chan TransportEvent { return m.frames }
func (m *bridgeTestTransport) Status() TransportStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return TransportStatus{State: m.state}
}
func (m *bridgeTestTransport) Health(context.Context) (TransportHealth, error) {
	return TransportHealth{HealthOK: true}, nil
}
func (m *bridgeTestTransport) Close() error {
	m.mu.Lock()
	m.state = ConnDisconnected
	m.mu.Unlock()
	return nil
}
func (m *bridgeTestTransport) take() []TransportEnvelope {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sent
	m.sent = nil
	return out
}

type bridgeTestFixture struct {
	t             *testing.T
	dir           string
	store         *BridgeStore
	mailbox       *Store
	bridge        *Bridge
	directory     *bridgeTestDirectory
	relayStore    *wsremoterelay.MemoryStore
	server        *httptest.Server
	mock          *bridgeTestTransport
	deliveries    chan Delivery
	failAdmission atomic.Bool
	failed        chan struct{}
	clock         atomic.Int64
	timerMu       sync.Mutex
	timerID       uint64
	timers        []*fakeBridgeTimer
	opts          BridgeOptions
}

type fakeBridgeTimer struct {
	id       uint64
	fireAt   time.Time
	fn       func()
	canceled bool
}

func newBridgeTestFixture(t *testing.T, realRelay bool) *bridgeTestFixture {
	t.Helper()
	f := &bridgeTestFixture{t: t, dir: t.TempDir(), deliveries: make(chan Delivery, 64), failed: make(chan struct{}, 64)}
	f.clock.Store(time.Now().UnixNano())
	var err error
	f.store, err = openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now, DefaultHostName: "integration PC"})
	if err != nil {
		t.Fatal(err)
	}
	f.directory = &bridgeTestDirectory{entries: []SessionDirectoryEntry{
		{SessionReplyID: "session", SessionLabel: "private session", DirName: "private-dir", BranchName: "private-branch", Hosted: true, DeliveryMode: AutoWake, Status: "active"},
		{SessionReplyID: "local", SessionLabel: "local private", DeliveryMode: AutoWake, Status: "active"},
		{SessionReplyID: "free", DeliveryMode: AutoWake, Status: "active"},
		{SessionReplyID: "boundstopped", DeliveryMode: Stopped, Status: "stopped"},
		{SessionReplyID: "unboundstopped", DeliveryMode: Stopped, Status: "stopped"},
	}}
	witness := newMailbox()
	o := Options{Now: f.now, Classify: func(string) SessionClass { return AutoWake }, Finalize: witness.finalize}
	o.Enqueue = func(ctx context.Context, d Delivery) (bool, error) {
		if f.failAdmission.Load() {
			select {
			case f.failed <- struct{}{}:
			default:
			}
			return false, errors.New("temporary mailbox outage")
		}
		added, err := witness.enqueue(ctx, d)
		if added {
			f.deliveries <- d
		}
		return added, err
	}
	f.mailbox, err = Open(f.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	for id, mode := range map[string]BindingMode{"session": RemoteBound, "local": LocalOnly, "boundstopped": RemoteBound} {
		if err = f.mailbox.SetBinding(id, mode); err != nil {
			t.Fatal(err)
		}
	}
	c := f.store.ServeConfig()
	c.TransportKind = TransportDirectRelayWS
	c.HostToken = "host-secret"
	if realRelay {
		f.relayStore = wsremoterelay.NewMemoryStore()
		relay, e := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: c.HostToken, Store: f.relayStore})
		if e != nil {
			t.Fatal(e)
		}
		f.server = httptest.NewServer(relay)
		t.Cleanup(func() { _ = relay.Close(); f.server.Close() })
		c.RelayURL = f.server.URL
	} else {
		f.mock = newBridgeTestTransport()
		c.RelayURL = "https://non-http-adapter.example"
	}
	if err = f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	f.opts = BridgeOptions{HTTPClient: &http.Client{}, Store: f.store, Mailbox: f.mailbox, Directory: f.directory, Now: f.now, AfterFunc: f.afterFunc, RetryInitial: time.Hour, RetryMax: time.Hour}
	if !realRelay {
		f.opts.RemoteFactory = func(RelayWSTransportOptions) (RemoteTransport, error) { return f.mock, nil }
		f.opts.HTTPClient = &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(r.URL.Path, "/pair/pending") {
				return nil, fmt.Errorf("unexpected HTTP %s", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"pending":[]}`)), Header: make(http.Header)}, nil
		})}
	}
	t.Cleanup(func() {
		if f.bridge != nil {
			_ = f.bridge.Close()
		}
		_ = f.mailbox.Close()
		_ = f.store.Close()
	})
	return f
}
func (f *bridgeTestFixture) now() time.Time { return time.Unix(0, f.clock.Load()).UTC() }
func (f *bridgeTestFixture) afterFunc(d time.Duration, fn func()) func() {
	f.timerMu.Lock()
	f.timerID++
	timer := &fakeBridgeTimer{id: f.timerID, fireAt: f.now().Add(d), fn: fn}
	f.timers = append(f.timers, timer)
	f.timerMu.Unlock()
	return func() {
		f.timerMu.Lock()
		timer.canceled = true
		f.timerMu.Unlock()
	}
}
func (f *bridgeTestFixture) activeTimerCount() int {
	f.timerMu.Lock()
	defer f.timerMu.Unlock()
	count := 0
	for _, timer := range f.timers {
		if !timer.canceled {
			count++
		}
	}
	return count
}
func (f *bridgeTestFixture) advance(d time.Duration) {
	target := f.now().Add(d)
	for {
		f.timerMu.Lock()
		var next *fakeBridgeTimer
		nextIdx := -1
		for i, timer := range f.timers {
			if timer.canceled {
				continue
			}
			if !timer.fireAt.After(target) && (next == nil || timer.fireAt.Before(next.fireAt)) {
				next = timer
				nextIdx = i
			}
		}
		if next == nil {
			f.timerMu.Unlock()
			break
		}
		f.timers = append(f.timers[:nextIdx], f.timers[nextIdx+1:]...)
		if next.fireAt.After(f.now()) {
			f.clock.Store(next.fireAt.UnixNano())
		}
		fn := next.fn
		f.timerMu.Unlock()
		fn()
	}
	if target.After(f.now()) {
		f.clock.Store(target.UnixNano())
	}
}
func (f *bridgeTestFixture) syncDirectory() {
	f.t.Helper()
	if err := f.bridge.call(context.Background(), func() error {
		select {
		case <-f.bridge.directoryWake:
			f.bridge.handleDirectoryWake()
		default:
		}
		select {
		case <-f.bridge.dirTimerWake:
		default:
		}
		if f.bridge.dirDebounce.due() {
			f.bridge.publishDirectory()
		}
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	if m := f.bridge.Mesh(); m != nil {
		if err := m.call(context.Background(), func(context.Context) error {
			select {
			case <-m.wake:
				m.refreshAttachmentCapabilities()
			default:
			}
			select {
			case <-m.dirTimerWake:
			default:
			}
			return m.refresh()
		}); err != nil {
			f.t.Fatal(err)
		}
	}
}
func (f *bridgeTestFixture) start() {
	f.t.Helper()
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	wstestutil.Wait(f.t, "bridge transport connected", func() (bool, string) {
		v := f.bridge.ServeStatus()
		return v.ConnectionState == ConnConnected, string(v.ConnectionState)
	})
}
func (f *bridgeTestFixture) command(fn func()) {
	f.t.Helper()
	if err := f.bridge.call(context.Background(), func() error { fn(); return nil }); err != nil {
		f.t.Fatal(err)
	}
	// The next dispatched command follows the previous iteration's drain.
	if err := f.bridge.call(context.Background(), func() error { return nil }); err != nil {
		f.t.Fatal(err)
	}
}
func (f *bridgeTestFixture) event(e TransportEvent) { f.command(func() { f.bridge.remoteEvent(e) }) }
func (f *bridgeTestFixture) seed(id string) (PairedDevice, *ecdh.PrivateKey) {
	f.t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		f.t.Fatal(err)
	}
	d := PairedDevice{DeviceID: id, SlotID: id, PublicKey: key.PublicKey().Bytes(), Kind: "pwa", Label: id, SlotToken: "slot-secret"}
	if err = f.store.UpsertDevice(d); err != nil {
		f.t.Fatal(err)
	}
	return d, key
}
func (f *bridgeTestFixture) keys(d PairedDevice, key *ecdh.PrivateKey) DirectionalKeys {
	f.t.Helper()
	h := f.store.HostIdentity()
	keys, err := DeriveDirectionalKeys(key.Bytes(), h.PublicKey, h.HostID, d.SlotID)
	if err != nil {
		f.t.Fatal(err)
	}
	return keys
}
func (f *bridgeTestFixture) sealed(d PairedDevice, key *ecdh.PrivateKey, id string, v any) string {
	f.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	ct, err := SealEnvelope(f.keys(d, key).D2H, f.store.HostIdentity().HostID, d.SlotID, DirectionD2H, id, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	return ct
}
func bridgeTestMessage(id, conv, session string) MessageEnvelope {
	return MessageEnvelope{V: 1, Type: "message", EventID: id, ConvID: conv, ConvKind: DirectMessage, SessionReplyID: session, Sender: "phone", Text: "private message", TS: "2026-12-02T00:00:00Z"}
}
func (f *bridgeTestFixture) inbound(d PairedDevice, key *ecdh.PrivateKey, seq uint64, id string, v any) {
	f.event(TransportEvent{Kind: TransportEventEnvelope, SlotID: d.SlotID, EnvelopeID: id, Ciphertext: f.sealed(d, key, id, v), Seq: seq})
}
func (f *bridgeTestFixture) open(d PairedDevice, key *ecdh.PrivateKey, e TransportEnvelope) map[string]any {
	f.t.Helper()
	raw, err := OpenEnvelope(f.keys(d, key).H2D, f.store.HostIdentity().HostID, d.SlotID, DirectionH2D, e.EnvelopeID, e.Ciphertext)
	if err != nil {
		f.t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}
func (f *bridgeTestFixture) waitPending(client string, n int) {
	f.t.Helper()
	wstestutil.Wait(f.t, "durable outbox count", func() (bool, string) {
		rows, err := f.mailbox.ListPendingOutbox(client, 0)
		return err == nil && len(rows) == n, fmt.Sprintf("rows=%d err=%v", len(rows), err)
	})
}
func (f *bridgeTestFixture) cursor() uint64 {
	return f.store.Watermark(bridgeWatermarkKey(f.store.ServeConfig()))
}

// Recording the socket's raw server bytes permits checking the close frame's
// code: x/net/websocket exposes that frame as EOF, without retaining its code.
type bridgeTestWireConn struct {
	net.Conn
	mu   sync.Mutex
	wire []byte
}

func (c *bridgeTestWireConn) Read(p []byte) (int, error) {
	n, e := c.Conn.Read(p)
	c.mu.Lock()
	c.wire = append(c.wire, p[:n]...)
	c.mu.Unlock()
	return n, e
}

type bridgeTestDevice struct {
	record PairedDevice
	key    *ecdh.PrivateKey
	ws     *websocket.Conn
	wire   *bridgeTestWireConn
}

func (f *bridgeTestFixture) socket(d PairedDevice, key *ecdh.PrivateKey) *bridgeTestDevice {
	f.t.Helper()
	u, _ := url.Parse(f.server.URL)
	cfg, err := websocket.NewConfig("ws://"+u.Host+"/v1/hosts/"+f.store.HostIdentity().HostID+"/ws/device?slot="+d.SlotID, f.server.URL)
	if err != nil {
		f.t.Fatal(err)
	}
	cfg.Protocol = []string{wsremoterelay.Protocol, "ws-auth." + base64.RawURLEncoding.EncodeToString([]byte(d.SlotToken))}
	dialer := net.Dialer{Deadline: wstestutil.Deadline(f.t, 0)}
	conn, err := dialer.Dial("tcp", u.Host)
	if err != nil {
		f.t.Fatal(err)
	}
	tap := &bridgeTestWireConn{Conn: conn}
	_ = tap.SetDeadline(wstestutil.Deadline(f.t, 0))
	ws, err := websocket.NewClient(cfg, tap)
	if err != nil {
		_ = tap.Close()
		f.t.Fatal(err)
	}
	_ = tap.SetDeadline(time.Time{})
	dev := &bridgeTestDevice{d, key, ws, tap}
	f.t.Cleanup(func() { _ = ws.Close() })
	return dev
}
func (f *bridgeTestFixture) pair(pending bool) *bridgeTestDevice {
	f.t.Helper()
	h := f.store.HostIdentity()
	relay, err := NewRelayHTTPClient(f.server.URL, h.HostID, "host-secret", f.server.Client())
	if err != nil {
		f.t.Fatal(err)
	}
	var p PairingCreateResult
	if pending {
		p, err = NewPairingManager(f.store, relay).Create(context.Background())
	} else {
		p, err = f.bridge.CreatePairing(context.Background())
	}
	if err != nil {
		f.t.Fatal(err)
	}
	uri, err := ParsePairURI(p.PairURI)
	if err != nil {
		f.t.Fatal(err)
	}
	if uri.HostID != h.HostID || !bytes.Equal(uri.HostPublicKey, h.PublicKey) || p.QRSVG == "" {
		f.t.Fatal("pair URI/QR missing host identity")
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		f.t.Fatal(err)
	}
	nonce := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 16))
	blob, err := SealClientBlob(h.PublicKey, h.HostID, p.PairingCode, PairClientPayload{key.PublicKey().Bytes(), "phone", "pwa", nonce})
	if err != nil {
		f.t.Fatal(err)
	}
	if err = relay.request(context.Background(), "POST", relay.hostPath("pair/redeem"), map[string]string{"pairing_code": p.PairingCode, "client_blob": blob}, http.StatusAccepted, nil); err != nil {
		f.t.Fatal(err)
	}
	if pending {
		f.start()
	}
	var pair wsremoterelay.Pair
	wstestutil.Wait(f.t, "pair approved and persisted", func() (bool, string) {
		var ok bool
		pair, ok, err = f.relayStore.Pair(h.HostID, p.PairingCode)
		return err == nil && ok && pair.Status == "approved", fmt.Sprintf("status=%s err=%v", pair.Status, err)
	})
	reply, err := OpenHostReplyBlob(key.Bytes(), h.PublicKey, h.HostID, p.PairingCode, nonce, pair.HostReplyBlob)
	if err != nil {
		f.t.Fatal(err)
	}
	d, ok := f.store.Device(reply.SlotID)
	if !ok || d.SlotToken != reply.SlotToken || !bytes.Equal(d.PublicKey, key.PublicKey().Bytes()) {
		f.t.Fatal("sealed reply differs from durable device")
	}
	return f.socket(d, key)
}
func (f *bridgeTestFixture) send(dev *bridgeTestDevice, id string, v any) {
	f.t.Helper()
	e := wsremoterelay.Frame{Type: "send", EnvelopeID: id, Ciphertext: f.sealed(dev.record, dev.key, id, v)}
	if err := websocket.JSON.Send(dev.ws, e); err != nil {
		f.t.Fatal(err)
	}
}
func (f *bridgeTestFixture) receive(dev *bridgeTestDevice, kind string) map[string]any {
	f.t.Helper()
	_ = dev.ws.SetReadDeadline(wstestutil.Deadline(f.t, 0))
	for {
		var frame wsremoterelay.Frame
		if err := websocket.JSON.Receive(dev.ws, &frame); err != nil {
			f.t.Fatalf("waiting for %s: %v", kind, err)
		}
		if frame.Type == "ping" {
			_ = websocket.JSON.Send(dev.ws, wsremoterelay.Frame{Type: "pong"})
			continue
		}
		if frame.Type != "envelope" {
			continue
		}
		payload := f.open(dev.record, dev.key, TransportEnvelope{EnvelopeID: frame.EnvelopeID, Ciphertext: frame.Ciphertext})
		if frame.Seq != nil {
			if err := websocket.JSON.Send(dev.ws, wsremoterelay.Frame{Type: "ack", UpToSeq: *frame.Seq}); err != nil {
				f.t.Fatal(err)
			}
		}
		if payload["type"] == kind {
			return payload
		}
	}
}
func bridgeTestSnapshot(t *testing.T, v map[string]any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot DirectorySnapshotEnvelope
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Entries) != 2 {
		t.Fatalf("remote entries=%+v", snapshot.Entries)
	}
	for _, e := range snapshot.Entries {
		if e.BindingMode != RemoteBound || (e.SessionReplyID != "session" && e.SessionReplyID != "boundstopped") || e.UpdatedAt.IsZero() {
			t.Fatalf("invalid remote view %+v", e)
		}
	}
	if bytes.Contains(raw, []byte("0001-01-01")) {
		t.Fatal("zero timestamp leaked into JSON view")
	}
}

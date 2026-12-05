package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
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
	opts          BridgeOptions
}

func newBridgeTestFixture(t *testing.T, realRelay bool) *bridgeTestFixture {
	t.Helper()
	f := &bridgeTestFixture{t: t, dir: t.TempDir(), deliveries: make(chan Delivery, 64), failed: make(chan struct{}, 64)}
	f.clock.Store(time.Now().UnixNano())
	var err error
	f.store, err = OpenBridgeStore(filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now, DefaultHostName: "integration PC"})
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
	f.opts = BridgeOptions{HTTPClient: &http.Client{}, Store: f.store, Mailbox: f.mailbox, Directory: f.directory, Now: f.now, RetryInitial: time.Hour, RetryMax: time.Hour}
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

func TestBridgeRelayPairReplyReopenRevoke(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	f.start()
	dev := f.pair(false)
	bridgeTestSnapshot(t, f.receive(dev, "directory_snapshot"))
	f.send(dev, "message-one", bridgeTestMessage("message-one", "conversation", "session"))
	delivery := transportValue(t, f.deliveries)
	receipt := f.receive(dev, "receipt")
	if receipt["orig_event_id"] != "message-one" || receipt["status"] != "delivered_to_mailbox" || delivery.ClientID != dev.record.DeviceID {
		t.Fatalf("receipt/delivery mismatch: %v", receipt)
	}
	if err := f.mailbox.SendReply("session", delivery.Handle, "private reply"); err != nil {
		t.Fatal(err)
	}
	reply := f.receive(dev, "reply")
	if reply["text"] != "private reply" || reply["conv_id"] != "conversation" {
		t.Fatalf("reply %v", reply)
	}
	f.waitPending(dev.record.DeviceID, 0)
	wstestutil.Wait(t, "durable inbound cursor", func() (bool, string) { n := f.cursor(); return n > 0, fmt.Sprint(n) })
	beforeHost, beforeConfig, beforeDevice, beforeCursor := f.store.HostIdentity(), f.store.ServeConfig(), dev.record, f.cursor()
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	f.store, err = OpenBridgeStore(filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.opts.Store = f.store
	restored, ok := f.store.Device(beforeDevice.DeviceID)
	// SQLite preserves instants, not Go monotonic clock/location metadata.
	beforeDevice.PairedAt = beforeDevice.PairedAt.UTC()
	beforeDevice.LastSeenAt = beforeDevice.LastSeenAt.UTC()
	beforeHost.CreatedAt = beforeHost.CreatedAt.UTC()
	if !ok || !reflect.DeepEqual(f.store.HostIdentity(), beforeHost) || !reflect.DeepEqual(f.store.ServeConfig(), beforeConfig) || !reflect.DeepEqual(restored, beforeDevice) || f.cursor() != beforeCursor {
		t.Fatal("bridge identity/config/cursor/device changed on reopen")
	}
	f.start()
	bridgeTestSnapshot(t, f.receive(dev, "directory_snapshot"))
	f.send(dev, "message-two", bridgeTestMessage("message-two", "conversation", "session"))
	second := transportValue(t, f.deliveries)
	if second.Handle != delivery.Handle {
		t.Fatal("reopen changed remote handle")
	}
	_ = f.receive(dev, "receipt")
	// Leave a real queued ciphertext behind and verify revocation purges it.
	if _, _, err = f.relayStore.Append(beforeHost.HostID, dev.record.SlotID, wsremoterelay.ToDevice, "queued-for-revoke", "YQ", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.RevokeDevice(context.Background(), dev.record.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, ok = f.store.Device(dev.record.DeviceID); ok {
		t.Fatal("device not revoked")
	}
	if _, err = f.mailbox.ValidatePeer("session", delivery.Handle); err == nil {
		t.Fatal("revoked handle remains valid")
	}
	if err = f.mailbox.SendReply("session", delivery.Handle, "denied"); err == nil {
		t.Fatal("revoked handle accepted reply")
	}
	queued, _, _, err := f.relayStore.Queue(beforeHost.HostID, dev.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
	if err != nil || len(queued) != 0 {
		t.Fatalf("revoked queue: len=%d err=%v", len(queued), err)
	}
	_ = dev.ws.SetReadDeadline(wstestutil.Deadline(t, 0))
	for {
		var frame wsremoterelay.Frame
		if err = websocket.JSON.Receive(dev.ws, &frame); err != nil {
			break
		}
	}
	dev.wire.mu.Lock()
	wire := append([]byte(nil), dev.wire.wire...)
	dev.wire.mu.Unlock()
	if bridgeTestFirstCloseCode(wire) != 4001 {
		t.Fatalf("expected close code 4001, raw suffix=%x", wire[max(0, len(wire)-12):])
	}
}
func TestBridgeRelayRecoversPendingPair(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	dev := f.pair(true)
	bridgeTestSnapshot(t, f.receive(dev, "directory_snapshot"))
	if len(f.bridge.ListDevices()) != 1 {
		t.Fatal("pending recovery did not persist one device")
	}
}

// These isolated orchestration checks dispatch events explicitly to the bridge
// loop. That supplies a known processing boundary for negative ACK assertions;
// merely posting a channel event and racing a call would not establish one.
func TestBridgeNonHTTPTransportAckRetryAndGap(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-adapter")
	// The adapter slot is not necessarily the mailbox device identity.
	d.SlotID = "different-slot"
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.inbound(d, key, 1, "inbound", bridgeTestMessage("inbound", "conversation", "session"))
	delivered := transportValue(t, f.deliveries)
	frames := f.mock.take()
	var receipt TransportEnvelope
	for _, e := range frames {
		if e.Kind == TransportSendEnvelope {
			receipt = e
		}
	}
	if receipt.EnvelopeID == "" {
		t.Fatal("receipt not sent over injected transport")
	}
	if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
		t.Fatal("Send prematurely ACKed outbox")
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: "unrelated"})
	if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
		t.Fatal("unrelated acceptance ACKed row")
	}
	for _, code := range []string{"rate_limited", "payload_too_large", "store_error", "invalid_frame", "invalid_ciphertext", "unknown_slot"} {
		f.event(TransportEvent{Kind: TransportEventError, SlotID: d.SlotID, EnvelopeID: receipt.EnvelopeID, ErrorCode: code})
		if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
			t.Fatalf("%s dropped unaccepted outbox row", code)
		}
		if f.mock.Status().State != ConnConnected {
			t.Fatalf("%s closed the host transport", code)
		}
		f.clock.Add(int64(2 * time.Hour))
		f.command(func() { f.bridge.expireFlights() })
		frames = f.mock.take()
		var retried TransportEnvelope
		for _, e := range frames {
			if e.EnvelopeID == receipt.EnvelopeID {
				retried = e
			}
		}
		if retried.EnvelopeID == "" {
			t.Fatalf("%s did not retry its outbox row", code)
		}
		if got := f.open(d, key, retried); got["type"] != "receipt" {
			t.Fatal(got)
		}
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: receipt.EnvelopeID})
	if len(pending(t, f.mailbox, d.DeviceID)) != 0 {
		t.Fatal("matching accepted did not ACK")
	}
	if err := f.mailbox.SendReply("session", delivered.Handle, "answer"); err != nil {
		t.Fatal(err)
	}
	f.command(func() {})
	rows := pending(t, f.mailbox, d.DeviceID)
	if len(rows) != 1 {
		t.Fatal("reply missing")
	}
	id := NormalizeWireEnvelopeID(rows[0].EventID)
	for _, bad := range []TransportEvent{
		{Kind: TransportEventError, ErrorCode: "invalid_envelope_id"},
		{Kind: TransportEventError, SlotID: "other", EnvelopeID: id, ErrorCode: "invalid_envelope_id"},
		{Kind: TransportEventError, SlotID: d.SlotID, EnvelopeID: "other", ErrorCode: "invalid_envelope_id"},
	} {
		f.event(bad)
		if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
			t.Fatal("unmatched terminal error ACKed row")
		}
	}
	f.clock.Add(int64(2 * time.Hour))
	f.command(func() {})
	f.event(TransportEvent{Kind: TransportEventError, SlotID: d.SlotID, EnvelopeID: id, ErrorCode: "invalid_envelope_id"})
	if len(pending(t, f.mailbox, d.DeviceID)) != 0 {
		t.Fatal("matched terminal error wedged outbox")
	}
	// Seed a legitimate gap row through the sidecar's delta writer, avoiding a
	// 2,000-row eviction fixture while exercising the bridge's actual wire path.
	gapID := "gap:" + d.DeviceID + ":700"
	f.mailbox.mu.Lock()
	err := f.mailbox.write(nil, []OutboxRow{{EventID: gapID, ClientID: d.DeviceID, Kind: "system_notice", PayloadJSON: json.RawMessage(`{"status":"gap","dropped_rows":3}`)}})
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.mock.take()
	f.command(func() {})
	found := false
	for _, e := range f.mock.take() {
		if e.EnvelopeID == NormalizeWireEnvelopeID(gapID) {
			got := f.open(d, key, e)
			if len(e.EnvelopeID) != 64 || got["event_id"] != gapID || got["type"] != "system_notice" {
				t.Fatal("gap identity not preserved")
			}
			found = true
		}
	}
	if !found {
		t.Fatal("gap row not encrypted and delivered")
	}
}

func TestBridgeInboundRetryCannotAdvancePastFailedAdmission(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-retry")
	f.failAdmission.Store(true)
	f.start()
	f.mock.frames <- TransportEvent{Kind: TransportEventEnvelope, SlotID: d.SlotID, EnvelopeID: "first", Ciphertext: f.sealed(d, key, "first", bridgeTestMessage("first", "one", "session")), Seq: 1}
	wstestutil.WaitSignal(t, "mailbox admission failed", f.failed)
	f.inbound(d, key, 2, "second", bridgeTestMessage("second", "two", "session"))
	if f.cursor() != 0 {
		t.Fatal("cursor skipped failed admission")
	}
	for _, e := range f.mock.take() {
		if e.Kind == TransportSendAck && e.UpToSeq > 0 {
			t.Fatal("ACK crossed failed admission")
		}
	}
	f.failAdmission.Store(false)
	f.clock.Add(int64(2 * time.Hour))
	f.command(func() {})
	first, second := transportValue(t, f.deliveries), transportValue(t, f.deliveries)
	if first.EventID != "first" || second.EventID != "second" || f.cursor() != 2 {
		t.Fatalf("admission order=%s,%s cursor=%d", first.EventID, second.EventID, f.cursor())
	}
	// Replayed sequence is acknowledged but must not duplicate mailbox delivery.
	f.inbound(d, key, 1, "first", bridgeTestMessage("first", "one", "session"))
	select {
	case extra := <-f.deliveries:
		t.Fatalf("replay redelivered %s", extra.EventID)
	default:
	}
}

func TestBridgeRejectsUntrustedRemoteFrames(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-security")
	f.start()
	m := bridgeTestMessage("message", "conversation", "local")
	good := f.sealed(d, key, "wire", m)
	h := f.store.HostIdentity()
	keys := f.keys(d, key)
	raw, _ := json.Marshal(m)
	reflection, err := SealEnvelope(keys.H2D, h.HostID, d.SlotID, DirectionH2D, "wire", raw)
	if err != nil {
		t.Fatal(err)
	}
	tampered, _ := base64.RawURLEncoding.DecodeString(good)
	tampered[len(tampered)-1] ^= 1
	cases := []TransportEvent{
		{SlotID: d.SlotID, EnvelopeID: "wire", Ciphertext: base64.RawURLEncoding.EncodeToString(tampered)},
		{SlotID: d.SlotID, EnvelopeID: "wrong-aad", Ciphertext: good},
		{SlotID: d.SlotID, EnvelopeID: "wire", Ciphertext: reflection},
		{SlotID: "unknown", EnvelopeID: "wire", Ciphertext: good},
		{SlotID: LocalDrawerClientID, EnvelopeID: "wire", Ciphertext: string(raw), TrustedLocal: true},
		{SlotID: d.SlotID, EnvelopeID: "wire", Ciphertext: good, TrustedLocal: true},
	}
	for i, e := range cases {
		e.Kind = TransportEventEnvelope
		e.Seq = uint64(i + 1)
		f.event(e)
		if f.cursor() != e.Seq {
			t.Fatal("terminal malformed frame wedged cursor")
		}
		select {
		case v := <-f.deliveries:
			t.Fatalf("untrusted frame admitted %s", v.EventID)
		default:
		}
	}
	// Authenticated device still cannot use a local_only binding.
	f.inbound(d, key, 7, "local-only", m)
	rejected := false
	for _, e := range f.mock.take() {
		if e.Kind == TransportSendEnvelope {
			p := f.open(d, key, e)
			if p["type"] == "receipt" && p["status"] == "rejected" {
				rejected = true
			}
		}
	}
	if !rejected {
		t.Fatal("remote local-only message lacked rejection")
	}
	m.SessionReplyID = "session"
	m.EventID = "valid"
	f.inbound(d, key, 8, "valid", m)
	if got := transportValue(t, f.deliveries); got.ClientID != d.DeviceID {
		t.Fatal("valid device not admitted after malformed frames")
	}
}

func bridgeTestFirstCloseCode(wire []byte) int {
	i := bytes.Index(wire, []byte("\r\n\r\n"))
	if i < 0 {
		return 0
	}
	wire = wire[i+4:]
	for len(wire) >= 2 {
		op := wire[0] & 15
		n := int(wire[1] & 127)
		header := 2
		if n == 126 {
			if len(wire) < 4 {
				return 0
			}
			n = int(binary.BigEndian.Uint16(wire[2:4]))
			header = 4
		}
		if n == 127 {
			if len(wire) < 10 {
				return 0
			}
			size := binary.BigEndian.Uint64(wire[2:10])
			if size > uint64(len(wire)) {
				return 0
			}
			n = int(size)
			header = 10
		}
		if wire[1]&128 != 0 {
			return 0
		}
		if len(wire) < header+n {
			return 0
		}
		if op == 8 && n >= 2 {
			return int(binary.BigEndian.Uint16(wire[header : header+2]))
		}
		wire = wire[header+n:]
	}
	return 0
}

func TestBridgeOfflinePushAndReconnectSnapshot(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	f.start()
	one, two := f.pair(false), f.pair(false)
	_ = f.receive(one, "directory_snapshot")
	_ = f.receive(two, "directory_snapshot")
	push, ua, vapid := webPushFixture(t)
	type pushRequest struct {
		body []byte
		auth string
		err  error
	}
	requests := make(chan pushRequest, 4)
	pushServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- pushRequest{body, r.Header.Get("Authorization"), err}
		w.WriteHeader(http.StatusGone)
	}))
	defer pushServer.Close()
	push.Endpoint = pushServer.URL + "/private-push"
	subscription := PushSubscribeEnvelope{V: 1, Type: "push_subscribe", Push: PushSubscription{Endpoint: push.Endpoint, P256DH: push.P256DH, Auth: push.Auth, VAPIDPublicKey: push.VAPIDPublicKey, VAPIDPrivateJWK: json.RawMessage(push.VAPIDPrivateKey)}}
	for i, dev := range []*bridgeTestDevice{one, two} {
		f.send(dev, fmt.Sprintf("subscribe%d", i), subscription)
		wstestutil.Wait(t, "encrypted push subscription persisted", func() (bool, string) {
			d, ok := f.store.Device(dev.record.DeviceID)
			return ok && d.Push != nil, fmt.Sprintf("device=%v subscribed=%v", ok, d.Push != nil)
		})
	}
	f.send(one, "offline-message", bridgeTestMessage("offline-message", "offline-conversation", "session"))
	delivery := transportValue(t, f.deliveries)
	_ = f.receive(one, "receipt")
	_ = one.ws.Close()
	wstestutil.Wait(t, "device offline presence", func() (bool, string) { on := f.bridge.isOnline(one.record.SlotID); return !on, fmt.Sprint(on) })
	// Before and after a processed directory update, inspect the relay queue.
	before, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, one.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.directory.label("session", "newest label")
	f.bridge.NotifyTurnState("session", "busy")
	wstestutil.Wait(t, "live online turn status", func() (bool, string) {
		rows, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, two.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
		found := false
		for _, r := range rows {
			p := f.open(two.record, two.key, TransportEnvelope{EnvelopeID: r.EnvelopeID, Ciphertext: r.Ciphertext})
			if p["type"] == "turn_status" && p["status"] == "turn_busy" {
				found = true
			}
		}
		return err == nil && found, fmt.Sprintf("online rows=%d err=%v", len(rows), err)
	})
	after, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, one.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("ephemeral directory/turn traffic queued for offline device")
	}
	if err = f.mailbox.SendReply("session", delivery.Handle, "reply while offline"); err != nil {
		t.Fatal(err)
	}
	request := transportValue(t, requests)
	if request.err != nil {
		t.Fatal(request.err)
	}
	verifyWebPushJWT(t, request.auth, pushServer.URL, f.now(), vapid)
	if got := string(decryptWebPush(t, request.body, ua, push.Auth)); got != `{"v":1,"kind":"remote_activity"}` {
		t.Fatalf("push leaked private content: %s", got)
	}
	wstestutil.Wait(t, "410 removes only target subscription", func() (bool, string) {
		d1, _ := f.store.Device(one.record.DeviceID)
		d2, _ := f.store.Device(two.record.DeviceID)
		return d1.Push == nil && d2.Push != nil, fmt.Sprintf("first=%v second=%v", d1.Push != nil, d2.Push != nil)
	})
	f.waitPending(one.record.DeviceID, 0)
	reconnect := f.socket(one.record, one.key)
	snapshot := f.receive(reconnect, "directory_snapshot")
	bridgeTestSnapshot(t, snapshot)
	raw, _ := json.Marshal(snapshot)
	var parsed DirectorySnapshotEnvelope
	_ = json.Unmarshal(raw, &parsed)
	for _, e := range parsed.Entries {
		if e.SessionReplyID == "session" && (e.SessionLabel != "newest label" || e.TurnState != "busy") {
			t.Fatal("reconnect snapshot was stale")
		}
	}
}

func TestBridgeLocalFanoutExactAndConversationWatermarkACK(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.opts.RemoteFactory = nil
	c := f.store.ServeConfig()
	c.TransportKind = TransportLocalOnly
	if err := f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	// Local mode has no remote transport; do not wait on connected relay status.
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, detachA := f.bridge.LocalTransport().Attach("window")
	defer detachA()
	b, detachB := f.bridge.LocalTransport().Attach("tab")
	defer detachB()
	submit := func(conn string, v any) {
		t.Helper()
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = f.bridge.LocalTransport().SubmitClientFrame(context.Background(), conn, raw); e != nil {
			t.Fatal(e)
		}
	}
	submit("window", bridgeTestMessage("local-one", "conv-one", "local"))
	one := transportValue(t, f.deliveries)
	submit("tab", bridgeTestMessage("local-two", "conv-two", "local"))
	two := transportValue(t, f.deliveries)
	if one.ClientID != LocalDrawerClientID || two.ClientID != LocalDrawerClientID {
		t.Fatal("local trust not preserved")
	}
	f.command(func() {})
	readLocal := func(ch <-chan []byte, kind, conv string) ReplyEnvelope {
		t.Helper()
		for {
			raw := transportValue(t, ch)
			var v ReplyEnvelope
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			if v.Type == kind && v.ConvID == conv {
				if v.Seq <= 0 {
					t.Fatal("local row lacks durable seq")
				}
				return v
			}
		}
	}
	receiptA := readLocal(a, "receipt", "conv-one")
	receiptB := readLocal(b, "receipt", "conv-one")
	if receiptA.Seq != receiptB.Seq {
		t.Fatal("fanout changed durable seq")
	}
	raw, _ := json.Marshal(map[string]any{"type": "ack", "conv_id": "conv-one", "up_to_seq": receiptA.Seq})
	if err = f.bridge.LocalTransport().SubmitClientFrame(context.Background(), "tab", raw); err == nil {
		t.Fatal("nonowner acknowledged another conversation")
	}
	submit("window", map[string]any{"type": "ack", "conv_id": "conv-one", "up_to_seq": receiptA.Seq})
	wstestutil.Wait(t, "exact local receipt ack", func() (bool, string) {
		rows := pending(t, f.mailbox, LocalDrawerClientID)
		for _, r := range rows {
			if r.Seq == receiptA.Seq {
				return false, "receipt remains"
			}
		}
		return true, "acked"
	})
	if err = f.mailbox.SendReply("local", one.Handle, "one"); err != nil {
		t.Fatal(err)
	}
	if err = f.mailbox.SendReply("local", two.Handle, "two"); err != nil {
		t.Fatal(err)
	}
	replyA := readLocal(a, "reply", "conv-one")
	replyB := readLocal(b, "reply", "conv-one")
	if replyA.Seq != replyB.Seq || replyA.Text != "one" {
		t.Fatal("reply fanout diverged")
	}
	// A persisted drawer can ACK before replay populated the transport's pending
	// map. Exercise that restart fallback through the actual client-frame API.
	f.bridge.LocalTransport().mu.Lock()
	f.bridge.LocalTransport().pending = map[uint64]string{}
	f.bridge.LocalTransport().mu.Unlock()
	rows := pending(t, f.mailbox, LocalDrawerClientID)
	high := int64(0)
	for _, r := range rows {
		high = max(high, r.Seq)
	}
	submit("window", map[string]any{"type": "ack", "conv_id": "conv-one", "up_to_seq": high})
	wstestutil.Wait(t, "conversation watermark acknowledged only its rows", func() (bool, string) {
		rows := pending(t, f.mailbox, LocalDrawerClientID)
		other := false
		for _, r := range rows {
			if r.ConvID == "conv-one" {
				return false, "owned conversation remains"
			}
			if r.ConvID == "conv-two" {
				other = true
			}
		}
		return other, fmt.Sprintf("other conversation retained=%v", other)
	})
}

func TestBridgeDirectoryViewsAndHotReads(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-directory")
	f.start()
	local, detach := f.bridge.LocalTransport().Attach("local")
	defer detach()
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	snapshots := f.mock.take()
	found := false
	for _, e := range snapshots {
		if e.Kind == TransportSendEnvelope {
			bridgeTestSnapshot(t, f.open(d, key, e))
			found = true
		}
	}
	if !found {
		t.Fatal("online event did not send fresh snapshot")
	}
	localRaw, err := f.bridge.InitialLocalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	var snapshot DirectorySnapshotEnvelope
	_ = json.Unmarshal(localRaw, &snapshot)
	if len(snapshot.Entries) != 4 {
		t.Fatalf("local directory lost active/bound-stopped sessions: %v", snapshot.Entries)
	}
	if bytes.Contains(localRaw, []byte("0001-01-01")) {
		t.Fatal("local JSON view includes zero timestamps")
	}
	before := f.store.Counters()
	for i := 0; i < 100; i++ {
		_ = f.bridge.ListSessions()
		_ = f.bridge.ListDevices()
		_ = f.bridge.ServeStatus()
		_, _ = f.bridge.InitialLocalSnapshot()
	}
	// Process a transport heartbeat/flush control event at a known loop boundary.
	f.event(TransportEvent{Kind: TransportEventFlushComplete, HeadSeq: 999})
	if after := f.store.Counters(); after != before {
		t.Fatalf("hot reads/control event touched bridge SQL: before=%+v after=%+v", before, after)
	}
	var version int
	if err = f.mailbox.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("T0 mailbox schema changed: version=%d err=%v", version, err)
	}
	var bridgeTables int
	if err = f.mailbox.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM sqlite_master WHERE type='table' AND name GLOB 'bridge_*'").Scan(&bridgeTables); err != nil || bridgeTables != 0 {
		t.Fatalf("bridge state leaked into mailbox schema: tables=%d err=%v", bridgeTables, err)
	}
	f.directory.label("session", "changed")
	f.command(func() { f.bridge.NotifyTurnState("session", "busy"); f.bridge.publishDirectory() })
	remote := f.mock.take()
	hasDelta, hasTurn := false, false
	for _, e := range remote {
		if e.Kind != TransportSendEnvelope {
			continue
		}
		p := f.open(d, key, e)
		if p["type"] == "directory_delta" {
			raw, _ := json.Marshal(p)
			var delta DirectoryDeltaEnvelope
			_ = json.Unmarshal(raw, &delta)
			if len(delta.Upsert) != 1 || delta.Upsert[0].SessionReplyID != "session" || delta.Upsert[0].TurnState != "busy" {
				t.Fatal("remote delta has incorrect filter/state")
			}
			hasDelta = true
		}
		if p["type"] == "turn_status" && p["status"] == "turn_busy" {
			hasTurn = true
		}
	}
	if !hasDelta || !hasTurn {
		t.Fatal("live directory delta/turn not published")
	}
	raw := transportValue(t, local)
	var delta DirectoryDeltaEnvelope
	if err = json.Unmarshal(raw, &delta); err != nil || delta.Type != "directory_delta" {
		t.Fatal("local live delta missing")
	}
	if _, err = f.bridge.SetSessionBinding("missing", RemoteBound); err == nil {
		t.Fatal("unknown directory session bound")
	}
	if _, err = f.bridge.SetSessionBinding("session", Unbound); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "unbound session omitted from remote delta", func() (bool, string) {
		found := false
		for _, e := range f.mock.take() {
			if e.Kind == TransportSendEnvelope {
				p := f.open(d, key, e)
				if p["type"] == "directory_delta" {
					raw, _ := json.Marshal(p)
					var v DirectoryDeltaEnvelope
					_ = json.Unmarshal(raw, &v)
					for _, id := range v.Remove {
						if id == "session" {
							found = true
						}
					}
				}
			}
		}
		return found, "waiting for session removal"
	})
}

func TestBridgeCanceledCommandJoinsDispatchedWork(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var released atomic.Bool
	releaseWork := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(func() { releaseWork(); wstestutil.WaitSignal(t, "join command caller", returned) })
	var result error
	go func() {
		result = f.bridge.call(ctx, func() error { close(entered); <-release; return nil })
		close(returned)
	}()
	wstestutil.WaitSignal(t, "command dispatched", entered)
	cancel()
	// The callback remains held at a known boundary. Cancellation must not return
	// to code that could now read or reuse values the callback is still writing.
	select {
	case <-returned:
		t.Fatal("dispatched call returned before callback joined")
	default:
	}
	releaseWork()
	wstestutil.WaitSignal(t, "dispatched command joined", returned)
	if result != nil {
		t.Fatalf("completed dispatched command: %v", result)
	}
}

func TestBridgeSendFailureAndAcceptanceTimeoutRetainOutbox(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-send-failure")
	f.mock.sendErr = errors.New("adapter temporarily unavailable")
	f.start()
	f.inbound(d, key, 1, "send-fails", bridgeTestMessage("send-fails", "conversation", "session"))
	_ = transportValue(t, f.deliveries)
	rows := pending(t, f.mailbox, d.DeviceID)
	if len(rows) != 1 {
		t.Fatal("send failure lost receipt")
	}
	id := NormalizeWireEnvelopeID(rows[0].EventID)
	f.mock.mu.Lock()
	f.mock.sendErr = nil
	f.mock.mu.Unlock()
	f.mock.take()
	f.clock.Add(int64(2 * time.Hour))
	f.command(func() {})
	count := 0
	for _, e := range f.mock.take() {
		if e.EnvelopeID == id {
			count++
		}
	}
	if count != 1 || len(pending(t, f.mailbox, d.DeviceID)) != 1 {
		t.Fatal("failed Send did not retry without ACK")
	}
	f.clock.Add(int64(2 * time.Hour))
	f.command(func() { f.bridge.expireFlights() })
	if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
		t.Fatal("acceptance timeout lost durable row")
	}
	f.clock.Add(int64(2 * time.Hour))
	f.command(func() {})
	count = 0
	for _, e := range f.mock.take() {
		if e.EnvelopeID == id {
			count++
		}
	}
	if count != 1 {
		t.Fatal("unaccepted row did not resend after ACK timeout")
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: id})
	if len(pending(t, f.mailbox, d.DeviceID)) != 0 {
		t.Fatal("successful acceptance not committed")
	}
}

func TestBridgeCFDeployCallbacksBroadcastAndReconnect(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	factoryCalls := make(chan RelayWSTransportOptions, 4)
	transports := []*bridgeTestTransport{}
	f.opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) {
		m := newBridgeTestTransport()
		transports = append(transports, m)
		factoryCalls <- o
		return m, nil
	}
	progress := make(chan CFDeployStatus, 4)
	f.opts.CFDeploy.OnProgress = func(s CFDeployStatus) { progress <- s }
	f.start()
	initial := transportValue(t, factoryCalls)
	if initial.HostToken != "host-secret" {
		t.Fatal("initial adapter credential missing")
	}
	a, detachA := f.bridge.LocalTransport().Attach("window")
	defer detachA()
	b, detachB := f.bridge.LocalTransport().Attach("tab")
	defer detachB()
	before := f.store.Counters()
	state := CFDeployStatus{JobID: "job-one", State: DeployRunning, Step: DeployOAuth, OAuthURL: "https://dash.cloudflare.com/oauth"}
	// The runner's command/state-machine tests are in cf_deploy_test.go. Invoke
	// its actual registered callbacks to isolate the bridge integration wrappers.
	f.bridge.deploy.opts.OnProgress(state)
	if got := transportValue(t, progress); !reflect.DeepEqual(got, state) {
		t.Fatal("original deploy observer not preserved")
	}
	for _, ch := range []<-chan []byte{a, b} {
		raw := transportValue(t, ch)
		var got struct {
			Type string `json:"type"`
			CFDeployStatus
		}
		if err := json.Unmarshal(raw, &got); err != nil || got.Type != "cf_deploy_progress" || !reflect.DeepEqual(got.CFDeployStatus, state) {
			t.Fatal("deploy progress not broadcast to all drawers")
		}
	}
	if f.store.Counters() != before {
		t.Fatal("deploy progress touched bridge SQL")
	}
	c := f.store.ServeConfig()
	c.TransportKind = TransportCFOAuth
	c.RelayURL = "https://deployed.example.workers.dev"
	c.HostToken = "verified-new-token"
	if err := f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	if err := f.bridge.deploy.opts.OnConnect(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	connected := transportValue(t, factoryCalls)
	if connected.RelayURL != c.RelayURL || connected.HostToken != c.HostToken || len(transports) != 2 || transports[0].Status().State != ConnDisconnected || f.bridge.ServeStatus().ConnectionState != ConnConnected {
		t.Fatal("verified deploy did not replace remote transport")
	}
}

func TestBridgeRelayHeartbeatCachedReads(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	heartbeat := make(chan struct{}, 1)
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/hosts/"+f.store.HostIdentity().HostID+"/pair/pending", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"pending":[]}`)
	})
	mux.Handle("/v1/hosts/"+f.store.HostIdentity().HostID+"/ws/host", websocket.Server{
		Handshake: func(c *websocket.Config, r *http.Request) error { c.Protocol = nil; return nil },
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			for {
				var text string
				if err := websocket.Message.Receive(ws, &text); err != nil {
					return
				}
				if text == "ping" {
					if err := websocket.Message.Send(ws, "pong"); err != nil {
						return
					}
					once.Do(func() { close(heartbeat) })
				}
			}
		},
	})
	server := httptest.NewServer(mux)
	// Close the bridge first, so an upgraded socket cannot hold server.Close.
	t.Cleanup(func() {
		if f.bridge != nil {
			_ = f.bridge.Close()
		}
		server.Close()
	})
	c := f.store.ServeConfig()
	c.RelayURL = server.URL
	if err := f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	f.opts.HTTPClient = server.Client()
	f.opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) {
		o.PingInterval = time.Second
		return NewRelayWSTransport(o)
	}
	before := f.store.Counters()
	f.start()
	wstestutil.WaitSignal(t, "literal relay ping/pong exchanged", heartbeat)
	for i := 0; i < 100; i++ {
		_ = f.bridge.ListSessions()
		_ = f.bridge.ListDevices()
		_ = f.bridge.ServeStatus()
		_, _ = f.bridge.InitialLocalSnapshot()
	}
	if after := f.store.Counters(); after != before {
		t.Fatalf("real heartbeat/cached reads touched bridge SQL: before=%+v after=%+v", before, after)
	}
}

func TestBridgeEncryptedPushUnsubscribeTargetsOneDevice(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	one, keyOne := f.seed("dev-sub-one")
	two, keyTwo := f.seed("dev-sub-two")
	push, _, _ := webPushFixture(t)
	sub := PushSubscribeEnvelope{V: 1, Type: "push_subscribe", Push: PushSubscription{Endpoint: push.Endpoint, P256DH: push.P256DH, Auth: push.Auth, VAPIDPublicKey: push.VAPIDPublicKey, VAPIDPrivateJWK: json.RawMessage(push.VAPIDPrivateKey)}}
	f.start()
	f.inbound(one, keyOne, 1, "sub-one", sub)
	f.inbound(two, keyTwo, 2, "sub-two", sub)
	d1, _ := f.store.Device(one.DeviceID)
	d2, _ := f.store.Device(two.DeviceID)
	if d1.Push == nil || d2.Push == nil {
		t.Fatal("encrypted subscription not stored")
	}
	invalid := sub
	invalid.Push.Endpoint = "http://non-loopback.example/push"
	f.inbound(one, keyOne, 3, "invalid-sub", invalid)
	d1, _ = f.store.Device(one.DeviceID)
	if d1.Push == nil || d1.Push.Endpoint != push.Endpoint {
		t.Fatal("invalid subscription replaced valid device record")
	}
	f.inbound(one, keyOne, 4, "unsub-one", PushUnsubscribeEnvelope{V: 1, Type: "push_unsubscribe"})
	d1, _ = f.store.Device(one.DeviceID)
	d2, _ = f.store.Device(two.DeviceID)
	if d1.Push != nil || d2.Push == nil || f.cursor() != 4 {
		t.Fatal("encrypted unsubscribe changed another device or missed cursor commit")
	}
	raw, err := json.Marshal(f.bridge.ListDevices())
	if err != nil || bytes.Contains(raw, []byte("0001-01-01")) {
		t.Fatal("device JSON view includes zero timestamps")
	}
	for _, d := range f.bridge.ListDevices() {
		if d.PairedAt.IsZero() || d.LastSeenAt.IsZero() || d.PairedAt.Location() != time.UTC || d.LastSeenAt.Location() != time.UTC {
			t.Fatal("device view timestamps must be nonzero UTC")
		}
	}
}

func bridgeQueueRows(t *testing.T, f *bridgeTestFixture, rows ...OutboxRow) {
	t.Helper()
	f.mailbox.mu.Lock()
	err := f.mailbox.write(nil, rows)
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

func TestBridgeOversizedOutboxReplacedByNotice(t *testing.T) {
	for _, kind := range []string{"reply", "system_notice", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			d, key := f.seed("dev-oversize")
			payload, _ := json.Marshal(map[string]string{"content": strings.Repeat("x", 50*1024)})
			if kind == "malformed" {
				payload = json.RawMessage("[1]")
				kind = "reply"
			}
			bridgeQueueRows(t, f, OutboxRow{EventID: "oversized", ClientID: d.DeviceID, ConvID: "conv", Kind: kind, PayloadJSON: payload})
			f.start()
			f.command(func() {})
			sent := f.mock.take()
			if len(sent) != 1 {
				t.Fatalf("sent=%d", len(sent))
			}
			notice := f.open(d, key, sent[0])
			if notice["type"] != "system_notice" || !strings.Contains(notice["text"].(string), "wire envelope cap") {
				t.Fatalf("replacement=%v", notice)
			}
			f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: sent[0].EnvelopeID})
			if rows := pending(t, f.mailbox, d.DeviceID); len(rows) != 0 {
				t.Fatalf("terminal row remains: %d", len(rows))
			}
			f.clock.Add(int64(2 * time.Hour))
			f.command(func() {})
			if more := f.mock.take(); len(more) != 0 {
				t.Fatalf("terminal row retried: %v", more)
			}
		})
	}
}

func TestBridgeLocalBacklogFlowControl(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	var rows []OutboxRow
	for i := 0; i < 200; i++ {
		rows = append(rows, OutboxRow{EventID: fmt.Sprintf("local-%d", i), ClientID: LocalDrawerClientID,
			ConvID: "backlog", Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"replayed"}`)})
	}
	bridgeQueueRows(t, f, rows...)
	f.start()
	// A drain with no attached socket must not mark any row as sent.
	f.command(func() {
		if len(f.bridge.localSent) != 0 {
			t.Error("rows marked sent without an attached connection")
		}
	})
	out, detach := f.bridge.LocalTransport().Attach("drawer")
	defer detach()
	f.bridge.NotifyLocalAttached()
	f.command(func() {})
	f.command(func() {
		if n := len(f.bridge.localSent); n != 128 {
			t.Errorf("accepted rows=%d, want queue capacity 128", n)
		}
	})
	seen := map[int64]bool{}
	for len(seen) < 200 {
		raw := transportValue(t, out)
		var env ReplyEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != "reply" || env.Text != "replayed" || env.Seq <= 0 || seen[env.Seq] {
			t.Fatalf("unexpected replay: %s", raw)
		}
		seen[env.Seq] = true
		ack, _ := json.Marshal(map[string]any{"type": "ack", "conv_id": "backlog", "up_to_seq": env.Seq})
		if err := f.bridge.LocalTransport().SubmitClientFrame(context.Background(), "drawer", ack); err != nil {
			t.Fatal(err)
		}
	}
	f.waitPending(LocalDrawerClientID, 0)
	if n := f.bridge.LocalTransport().ConnectedCount(); n != 1 {
		t.Fatalf("drawer detached during backlog: %d", n)
	}
}

func TestBridgeRevokeRelayFirstAndPurgesPending(t *testing.T) {
	for _, finalStatus := range []int{204, 404, 410} {
		t.Run(fmt.Sprint(finalStatus), func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			d, _ := f.seed("dev-revoke")
			other, _ := f.seed("dev-keep")
			var calls atomic.Int32
			f.opts.HTTPClient = &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
				status, body := 200, `{"pending":[]}`
				if r.Method == http.MethodDelete {
					status = finalStatus
					if calls.Add(1) == 1 {
						status = 503
					}
					body = `{"error":"private-relay-detail"}`
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			bridgeQueueRows(t, f, OutboxRow{EventID: "drop", ClientID: d.DeviceID, Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"pending"}`)},
				OutboxRow{EventID: "keep", ClientID: other.DeviceID, Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"pending"}`)})
			f.start()
			if err := f.bridge.RevokeDevice(context.Background(), d.DeviceID); err == nil {
				t.Fatal("relay failure reported success")
			}
			if _, ok := f.store.Device(d.DeviceID); !ok {
				t.Fatal("relay failure deleted local authorization")
			}
			if len(pending(t, f.mailbox, d.DeviceID)) != 1 {
				t.Fatal("relay failure purged pending row")
			}
			if err := f.bridge.RevokeDevice(context.Background(), d.DeviceID); err != nil {
				t.Fatalf("retry: %v", err)
			}
			if _, ok := f.store.Device(d.DeviceID); ok {
				t.Fatal("confirmed revocation retained device")
			}
			if len(pending(t, f.mailbox, d.DeviceID)) != 0 || len(pending(t, f.mailbox, other.DeviceID)) != 1 {
				t.Fatal("pending purge crossed client boundary")
			}
			f.command(func() {
				for _, flight := range f.bridge.flights {
					if flight.row.ClientID == d.DeviceID {
						t.Error("revoked flight remains")
					}
				}
			})
			if calls.Load() != 2 {
				t.Fatalf("relay calls=%d", calls.Load())
			}
		})
	}
}

func TestBridgeRevokeWithoutRelay(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("dev-no-relay")
	f.start()
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportLocalOnly}); err != nil {
		t.Fatal(err)
	}
	if err := f.bridge.RevokeDevice(context.Background(), d.DeviceID); err == nil || !strings.Contains(err.Error(), "cannot be confirmed") {
		t.Fatalf("relay-backed device: %v", err)
	}
	if _, ok := f.store.Device(d.DeviceID); !ok {
		t.Fatal("unconfirmed revocation deleted device")
	}
	// Device records currently default SlotID to DeviceID. Exercise the clean
	// slot-free path directly, as a local-only imported record may have no slot.
	f.store.mu.Lock()
	d.SlotID = ""
	f.store.devices[d.DeviceID] = d
	f.store.mu.Unlock()
	if err := f.bridge.RevokeDevice(context.Background(), d.DeviceID); err != nil {
		t.Fatalf("slot-free revoke: %v", err)
	}
}

func TestBridgeServeConfigDoesNotLeakRetainedToken(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	old := f.store.ServeConfig()
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportDirectRelayWS,
		RelayURL: "wss://NON-HTTP-ADAPTER.example:443/alternate"}); err != nil {
		t.Fatalf("same-origin retention: %v", err)
	}
	if got := f.store.ServeConfig().HostToken; got != old.HostToken {
		t.Fatal("same origin lost token")
	}
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportDirectRelayWS,
		RelayURL: "https://new-relay.example"}); err == nil {
		t.Fatal("new origin reused old token")
	}
	if got := f.store.ServeConfig(); got.HostToken != old.HostToken || relayOrigin(got.RelayURL) != relayOrigin(old.RelayURL) {
		t.Fatal("rejected update mutated configuration")
	}
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportLocalOnly,
		RelayURL: "https://new-relay.example"}); err != nil {
		t.Fatal(err)
	}
	if f.store.ServeConfig().HostToken != "" {
		t.Fatal("local-only origin change retained token")
	}
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportDirectRelayWS,
		RelayURL: "https://new-relay.example", HostToken: "replacement"}); err != nil {
		t.Fatal(err)
	}
	if f.store.ServeConfig().HostToken != "replacement" {
		t.Fatal("explicit replacement not persisted")
	}
}

func TestBridgeSystemNoticeContentEncoding(t *testing.T) {
	row := OutboxRow{Seq: 9, EventID: "notice", ConvID: "conv", Kind: "system_notice",
		PayloadJSON: json.RawMessage(`{"content":"hello notice","session_reply_id":"session"}`)}
	for _, local := range []bool{false, true} {
		raw, err := encodeOutbox(row, local)
		if err != nil {
			t.Fatal(err)
		}
		var got SystemNoticeEnvelope
		if err = json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		wantSeq := int64(0)
		if local {
			wantSeq = row.Seq
		}
		if got.Text != "hello notice" || got.Type != "system_notice" || got.SessionReplyID != "session" || got.Seq != wantSeq {
			t.Fatalf("notice=%+v", got)
		}
	}
}

func TestBridgeCompletePushKeepsReplacementSubscription(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("dev-push-stale")
	old, _, _ := webPushFixture(t)
	d.Push = &old
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.start()
	replacement := old
	replacement.Endpoint = "https://push.example/replacement"
	current := d
	current.Push = &replacement
	if err := f.store.UpsertDevice(current); err != nil {
		t.Fatal(err)
	}
	f.command(func() { f.bridge.completePush(bridgePushResult{job: bridgePush{device: d, seq: 1}, expired: true}) })
	got, _ := f.store.Device(d.DeviceID)
	if !reflect.DeepEqual(got.Push, &replacement) {
		t.Fatal("stale expiry removed replacement subscription")
	}
	f.command(func() {
		f.bridge.completePush(bridgePushResult{job: bridgePush{device: current, seq: 2}, expired: false})
	})
	got, _ = f.store.Device(d.DeviceID)
	if got.Push == nil {
		t.Fatal("successful push removed subscription")
	}
	f.command(func() {
		f.bridge.completePush(bridgePushResult{job: bridgePush{device: current, seq: 3}, expired: true})
	})
	got, _ = f.store.Device(d.DeviceID)
	if got.Push != nil {
		t.Fatal("current expired subscription not removed")
	}
}

func TestBridgeDurableNoReplyTurnStatusOfflineWebPush(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-turn-push")
	push, ua, vapid := webPushFixture(t)
	type pushRequest struct {
		body []byte
		auth string
		err  error
	}
	requests := make(chan pushRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- pushRequest{body, r.Header.Get("Authorization"), err}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	f.opts.PushSender = &WebPushSender{HTTPClient: server.Client(), Now: f.now}
	push.Endpoint = server.URL + "/turn-notification"
	d.Push = &push
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.inbound(d, key, 1, "turn-message", bridgeTestMessage("turn-message", "turn-conv", "session"))
	delivery := transportValue(t, f.deliveries)
	if err := f.mailbox.SubmittedHandles("session", []string{delivery.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := f.mailbox.EndTurn("session"); err != nil {
		t.Fatal(err)
	}
	request := transportValue(t, requests)
	if request.err != nil {
		t.Fatal(request.err)
	}
	verifyWebPushJWT(t, request.auth, server.URL, f.now(), vapid)
	if got := string(decryptWebPush(t, request.body, ua, push.Auth)); got != `{"v":1,"kind":"remote_activity"}` {
		t.Fatalf("push content=%s", got)
	}
	f.command(func() {})
	var statusRow OutboxRow
	for _, row := range pending(t, f.mailbox, d.DeviceID) {
		if row.Kind == "turn_status" {
			statusRow = row
		}
	}
	if statusRow.Seq == 0 {
		t.Fatal("durable turn status missing")
	}
	found := false
	for _, env := range f.mock.take() {
		if env.EnvelopeID == NormalizeWireEnvelopeID(statusRow.EventID) {
			got := f.open(d, key, env)
			if got["type"] != "turn_status" || got["status"] != "turn_ended_no_reply" || got["session_reply_id"] != "session" {
				t.Fatalf("wire status=%v", got)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("durable turn status not encoded and sent")
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: NormalizeWireEnvelopeID(statusRow.EventID)})
	f.command(func() {})
	select {
	case extra := <-requests:
		t.Fatalf("duplicate push after ACK: %v", extra)
	default:
	}
}

func TestLocalReplayRejectsStaleAttachmentGeneration(t *testing.T) {
	transport := NewLocalDirectTransport()
	defer transport.Close()
	// Model Attach occurring after a drain snapshots its generation.
	generation := transport.attachmentGeneration()
	out, detach := transport.Attach("drawer")
	defer detach()
	env := TransportEnvelope{Ciphertext: "replay", Seq: 1, ConvID: "backlog"}
	if err := transport.sendGeneration(context.Background(), env, generation); err == nil {
		t.Fatal("stale drain delivered to new attachment")
	}
	if len(out) != 0 {
		t.Fatal("stale drain queued a replay")
	}
	if err := transport.sendGeneration(context.Background(), env, transport.attachmentGeneration()); err != nil {
		t.Fatal(err)
	}
	if got := string(transportValue(t, out)); got != "replay" {
		t.Fatalf("replay=%q", got)
	}
}

// The witness records the authorization and outbox boundaries while leaving the
// real mailbox store responsible for durable client revocation and ACKs.
type bridgeTeardownMailbox struct {
	BridgeMailbox
	deleted *atomic.Bool
	mu      sync.Mutex
	revoked []string
	acked   []int64
	t       *testing.T
}

func (m *bridgeTeardownMailbox) RevokeClient(id string) error {
	if !m.deleted.Load() {
		m.t.Error("client revoked before Worker deletion")
	}
	m.mu.Lock()
	m.revoked = append(m.revoked, id)
	m.mu.Unlock()
	return m.BridgeMailbox.RevokeClient(id)
}
func (m *bridgeTeardownMailbox) AckOutbox(seq int64) error {
	if !m.deleted.Load() {
		m.t.Error("outbox ACK preceded Worker deletion")
	}
	m.mu.Lock()
	m.acked = append(m.acked, seq)
	m.mu.Unlock()
	return m.BridgeMailbox.AckOutbox(seq)
}

func TestBridgeDisconnectVerifyReopen(t *testing.T) {
	for _, upgraded := range []bool{false, true} {
		t.Run(fmt.Sprintf("upgraded=%v", upgraded), func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			device, _ := f.seed("cf-phone")
			cfg := f.store.ServeConfig()
			cfg.TransportKind = TransportCFOAuth
			cfg.RelayURL = "https://cf-worker.example.workers.dev"
			if err := f.store.SetServeConfig(cfg); err != nil {
				t.Fatal(err)
			}
			if !upgraded {
				if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: CFWorkerName(cfg.HostID), AccountID: "persisted-account"}); err != nil {
					t.Fatal(err)
				}
			}
			// Health is gated until the test observes running progress and guards.
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			var healthEntered sync.Once
			f.opts.CFDeploy.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/v1/health" {
					healthEntered.Do(func() { close(entered) })
					select {
					case <-req.Context().Done():
						return nil, req.Context().Err()
					case <-release:
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ok","protocol":"ws-remote-relay/v1"}`)), Header: make(http.Header)}, nil
				}
				if req.Header.Get("Authorization") != "Bearer "+cfg.HostToken {
					t.Error("reconnect changed token")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"slots":[]}`)), Header: make(http.Header)}, nil
			})}
			cmd := &cfTestCommands{missing: "node"}
			f.opts.CFDeploy.Commands = cmd
			f.opts.CFDeploy.WorkDir = filepath.Join(f.dir, "worker-cache")
			f.start()
			status, err := f.bridge.DisconnectRemote(context.Background())
			if err != nil || status.TransportKind != TransportLocalOnly || status.HasHostToken || status.RelayURL != "" || !status.CanVerifyOnly {
				t.Fatalf("disconnect=%+v %v", status, err)
			}
			if _, ok := f.store.Device(device.DeviceID); !ok {
				t.Fatal("disconnect deleted device")
			}
			meta := f.store.CFDeployMetadata()
			if !meta.CFOwnedDevices || meta.PendingRelayURL != cfg.RelayURL || f.store.ServeConfig().PendingHostToken != cfg.HostToken {
				t.Fatal("disconnect failed to stash CF ownership and credentials")
			}
			if err := f.bridge.RevokeDevice(context.Background(), device.DeviceID); err == nil {
				t.Fatal("disconnected revoke succeeded")
			}
			if err := f.bridge.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			f.store, err = OpenBridgeStore(filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now})
			if err != nil {
				t.Fatal(err)
			}
			f.opts.Store = f.store
			f.bridge, err = NewBridge(f.opts)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.bridge.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := f.bridge.CFDeployStatus(); !got.CanVerifyOnly || got.WorkerURL != cfg.RelayURL || got.WorkerName != CFWorkerName(cfg.HostID) {
				t.Fatalf("reopen recovery=%+v", got)
			}
			drawer, detach := f.bridge.LocalTransport().Attach("verify")
			defer detach()
			initial, err := f.bridge.VerifyPendingCFDeploy()
			if err != nil || initial.State != DeployRunning || !initial.CanVerifyOnly {
				t.Fatalf("verify=%+v %v", initial, err)
			}
			wstestutil.WaitSignal(t, "bridge verification entered", entered)
			var progress struct {
				Type string `json:"type"`
				CFDeployStatus
			}
			if err := json.Unmarshal(transportValue(t, drawer), &progress); err != nil || progress.Type != "cf_deploy_progress" || progress.Step != DeployVerify || !progress.CanVerifyOnly {
				t.Fatalf("progress=%+v %v", progress, err)
			}
			if _, err := f.bridge.VerifyPendingCFDeploy(); !errors.Is(err, ErrDeployRunning) {
				t.Fatalf("second verify=%v", err)
			}
			if _, err := f.bridge.DisconnectRemote(context.Background()); !errors.Is(err, ErrDeployRunning) {
				t.Fatalf("disconnect during verify=%v", err)
			}
			if _, err := f.bridge.TeardownCFWorker(context.Background(), ""); !errors.Is(err, ErrDeployRunning) {
				t.Fatalf("teardown during verify=%v", err)
			}
			if !f.bridge.CancelCFDeploy() || !f.bridge.ServeStatus().CanVerifyOnly || f.bridge.CFDeployStatus().State != DeployCancelled {
				t.Fatal("bridge cancellation lost pending reconnect")
			}
			if _, err := f.bridge.VerifyPendingCFDeploy(); err != nil {
				t.Fatal(err)
			}
			once.Do(func() { close(release) })
			final := cfTestFinished(t, f.bridge.deploy)
			if final.State != DeploySucceeded || final.CanVerifyOnly || f.bridge.ServeStatus().ConnectionState != ConnConnected || f.store.ServeConfig().HostToken != cfg.HostToken {
				t.Fatalf("verified reconnect=%+v", final)
			}
			if len(cmd.snapshot()) != 0 {
				t.Fatal("verify invoked wrangler")
			}
			if _, err := f.bridge.VerifyPendingCFDeploy(); !errors.Is(err, ErrNoPendingDeploy) {
				t.Fatalf("missing pending=%v", err)
			}
		})
	}
}

func TestBridgeDisconnectDirectIsolationAndOwnershipReset(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("direct-phone")
	if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: "previous-cf-worker", CFOwnedDevices: true}); err != nil {
		t.Fatal(err)
	}
	f.start()
	cfg := f.store.ServeConfig()
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportDirectRelayWS, RelayURL: cfg.RelayURL}); err != nil {
		t.Fatal(err)
	}
	if f.store.CFDeployMetadata().CFOwnedDevices {
		t.Fatal("direct update retained CF ownership")
	}
	status, err := f.bridge.DisconnectRemote(context.Background())
	if err != nil || status.CanVerifyOnly || status.RelayURL != "" || status.HasHostToken {
		t.Fatalf("disconnect=%+v %v", status, err)
	}
	if cfg := f.store.ServeConfig(); cfg.PendingHostToken != "" {
		t.Fatal("direct credential entered CF pending token")
	}
	if meta := f.store.CFDeployMetadata(); meta.CFOwnedDevices || meta.PendingRelayURL != "" {
		t.Fatal("direct relay marked CF-owned")
	}
	if _, ok := f.store.Device(d.DeviceID); !ok {
		t.Fatal("disconnect deleted direct device")
	}
	if err := f.bridge.RevokeDevice(context.Background(), d.DeviceID); err == nil {
		t.Fatal("disconnected direct revoke succeeded")
	}
}

func TestBridgeCFTeardownPurgesOnlyOwnedDevices(t *testing.T) {
	cases := []struct {
		name                 string
		kind                 TransportKind
		owned, absent, purge bool
	}{
		{"active-cf", TransportCFOAuth, false, false, true},
		{"disconnected-cf", TransportLocalOnly, true, false, true},
		{"absent-cf", TransportCFOAuth, true, true, true},
		{"active-direct", TransportDirectRelayWS, true, false, false},
		{"disconnected-direct", TransportLocalOnly, false, false, false},
		{"unowned-absent", TransportLocalOnly, false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			d, _ := f.seed("phone")
			workDir := filepath.Join(f.dir, "cf-cache")
			worker := "persisted-worker"
			target := filepath.Join(workDir, worker)
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			neighbor := filepath.Join(workDir, "keep")
			if err := os.WriteFile(neighbor, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			cfg := f.store.ServeConfig()
			// Start the fixture connected; use the serialized config update below
			// to put disconnected cases into their final state.
			if tc.kind == TransportCFOAuth {
				cfg.TransportKind = TransportCFOAuth
			}
			cfg.PendingHostToken = "pending-cf"
			if err := f.store.SetServeConfig(cfg); err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: worker, AccountID: "persisted-account", PendingRelayURL: "https://pending.example", CFOwnedDevices: tc.owned}); err != nil {
				t.Fatal(err)
			}
			var remoteDeleted atomic.Bool
			witness := &bridgeTeardownMailbox{BridgeMailbox: f.mailbox, deleted: &remoteDeleted, t: t}
			f.opts.Mailbox = witness
			cmd := &cfTestCommands{}
			cmd.hook = func(ctx context.Context, spec CommandSpec, out func(string)) error {
				if spec.Args[2] != "delete" || spec.Dir != target || !strings.Contains(strings.Join(spec.Env, " "), "CLOUDFLARE_ACCOUNT_ID=persisted-account") {
					t.Errorf("delete invocation=%+v", spec)
				}
				if len(f.store.ListDevices()) != 1 || len(pending(t, f.mailbox, d.DeviceID)) != 1 {
					t.Error("remote delete was not first")
				}
				remoteDeleted.Store(true)
				if tc.absent {
					out("10007 Worker not found")
					return errors.New("exit 1")
				}
				return nil
			}
			f.opts.CFDeploy = CFDeployOptions{Commands: cmd, WorkDir: workDir}
			bridgeQueueRows(t, f, OutboxRow{EventID: "remote-row", ClientID: d.DeviceID, Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"pending"}`)},
				OutboxRow{EventID: "drawer-row", ClientID: LocalDrawerClientID, Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"local"}`)})
			f.start()
			if tc.kind == TransportLocalOnly {
				if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{TransportKind: TransportLocalOnly}); err != nil {
					t.Fatal(err)
				}
			}
			before := f.store.ServeConfig()
			f.command(func() {
				rows := pending(t, f.mailbox, d.DeviceID)
				f.bridge.retries[rows[0].Seq] = bridgeRetry{}
				f.bridge.pushed[rows[0].Seq] = true
				f.bridge.flights["test-flight"] = bridgeFlight{row: rows[0]}
			})
			status, err := f.bridge.TeardownCFWorker(context.Background(), "")
			if err != nil || status.HasStagedCFWorker || status.CanVerifyOnly {
				t.Fatalf("teardown=%+v %v", status, err)
			}
			if meta := f.store.CFDeployMetadata(); meta != (CFDeployMetadata{}) {
				t.Fatalf("metadata=%+v", meta)
			}
			if tc.purge {
				if len(f.store.ListDevices()) != 0 || len(pending(t, f.mailbox, d.DeviceID)) != 0 || status.TransportKind != TransportLocalOnly || status.HasHostToken || status.RelayURL != "" {
					t.Fatalf("CF authorization not purged: %+v", status)
				}
				witness.mu.Lock()
				if !reflect.DeepEqual(witness.revoked, []string{d.DeviceID}) || len(witness.acked) != 1 {
					t.Errorf("revoke=%v ACK=%v", witness.revoked, witness.acked)
				}
				witness.mu.Unlock()
				f.command(func() {
					if len(f.bridge.flights) != 0 || len(f.bridge.retries) != 0 || len(f.bridge.pushed) != 0 {
						t.Error("purged delivery bookkeeping remains")
					}
				})
			} else {
				want := before
				want.PendingHostToken = ""
				if f.store.ServeConfig() != want || len(f.store.ListDevices()) != 1 || len(pending(t, f.mailbox, d.DeviceID)) != 1 {
					t.Fatal("CF teardown stripped unrelated relay state")
				}
				witness.mu.Lock()
				if len(witness.revoked) != 0 || len(witness.acked) != 0 {
					t.Error("unrelated devices revoked")
				}
				witness.mu.Unlock()
			}
			if len(pending(t, f.mailbox, LocalDrawerClientID)) != 1 || len(f.directory.ListSessions()) != 5 {
				t.Fatal("teardown touched local session state")
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("stage remains")
			}
			if _, err := os.Stat(neighbor); err != nil {
				t.Fatal("neighbor removed")
			}
		})
	}
}

func TestBridgeCFTeardownCLIFailurePreservesEverything(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   DeployErrorCode
	}{
		{"not authenticated 10007", DeployErrorAuthRequired},
		{"Multiple accounts available 404", DeployMultipleAccountsSelect},
		{"private-token", DeployErrorTeardownFailed},
		{"npm error code E404\nnpm error 404 Not Found - GET https://registry.npmjs.org/wrangler", DeployErrorTeardownFailed},
		{"HTTP 404", DeployErrorTeardownFailed},
	} {
		t.Run(string(tc.want)+"/"+tc.output[:min(len(tc.output), 16)], func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			d, _ := f.seed("keep-phone")
			cfg := f.store.ServeConfig()
			cfg.TransportKind = TransportCFOAuth
			cfg.PendingHostToken = "pending"
			if err := f.store.SetServeConfig(cfg); err != nil {
				t.Fatal(err)
			}
			meta := CFDeployMetadata{WorkerName: "keep-worker", AccountID: "account", PendingRelayURL: "https://worker.example", CFOwnedDevices: true}
			if err := f.store.SetCFDeployMetadata(meta); err != nil {
				t.Fatal(err)
			}
			workDir := filepath.Join(f.dir, "cf-cache")
			target := filepath.Join(workDir, meta.WorkerName)
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			cmd := &cfTestCommands{hook: func(_ context.Context, _ CommandSpec, out func(string)) error {
				out(tc.output)
				return errors.New("private-token")
			}}
			f.opts.CFDeploy = CFDeployOptions{WorkDir: workDir, Commands: cmd}
			bridgeQueueRows(t, f, OutboxRow{EventID: "keep", ClientID: d.DeviceID, Kind: "reply", PayloadJSON: json.RawMessage(`{"content":"keep"}`)})
			f.start()
			devices := f.store.ListDevices()
			_, err := f.bridge.TeardownCFWorker(context.Background(), "")
			var step *DeployStepError
			if !errors.As(err, &step) || step.Code != tc.want {
				t.Fatalf("delete=%v", err)
			}
			if f.store.ServeConfig() != cfg || f.store.CFDeployMetadata() != meta || !reflect.DeepEqual(f.store.ListDevices(), devices) || len(pending(t, f.mailbox, d.DeviceID)) != 1 || !f.bridge.ServeStatus().HasStagedCFWorker {
				t.Fatal("CLI failure mutated local state")
			}
			if _, err := os.Stat(target); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBridgeVerifyPendingSerializesWithUpdateServeConfig(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	cfg := f.store.ServeConfig()
	cfg.TransportKind = TransportCFOAuth
	cfg.RelayURL = "https://cf-worker.example.workers.dev"
	if err := f.store.SetServeConfig(cfg); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var closeRelease sync.Once
	t.Cleanup(func() { closeRelease.Do(func() { close(release) }) })
	var probeEntered sync.Once
	f.opts.CFDeploy.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/health" {
			probeEntered.Do(func() { close(entered) })
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-release:
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ok","protocol":"ws-remote-relay/v1"}`)), Header: make(http.Header)}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"slots":[]}`)), Header: make(http.Header)}, nil
	})}
	f.opts.CFDeploy.Commands = &cfTestCommands{missing: "node"}
	f.start()

	if _, err := f.bridge.DisconnectRemote(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.bridge.VerifyPendingCFDeploy(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "verify probe blocked", entered)

	// Attempting to save a direct relay while verification is in flight must be
	// rejected so the pending promotion cannot silently overwrite accepted config.
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{
		TransportKind: TransportDirectRelayWS,
		RelayURL:      "https://direct.example",
		HostToken:     "direct-token",
	}); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("UpdateServeConfig during verify=%v; want ErrDeployRunning", err)
	}
	if got := f.store.ServeConfig(); got.TransportKind != TransportLocalOnly || got.RelayURL != "" || got.HostToken != "" {
		t.Fatalf("rejected UpdateServeConfig mutated store: %+v", got)
	}

	closeRelease.Do(func() { close(release) })
	final := cfTestFinished(t, f.bridge.deploy)
	if final.State != DeploySucceeded {
		t.Fatalf("verify final=%+v", final)
	}
	if got := f.store.ServeConfig(); got.TransportKind != TransportCFOAuth || got.RelayURL != cfg.RelayURL || got.HostToken != cfg.HostToken {
		t.Fatalf("after verify=%+v", got)
	}

	// Once verification is no longer running, switching to direct relay succeeds
	// and clears CF device ownership.
	if _, err := f.bridge.UpdateServeConfig(context.Background(), ServeConfigUpdate{
		TransportKind: TransportDirectRelayWS,
		RelayURL:      "https://direct.example",
		HostToken:     "direct-token",
	}); err != nil {
		t.Fatalf("sequential UpdateServeConfig=%v", err)
	}
	if got := f.store.ServeConfig(); got.TransportKind != TransportDirectRelayWS || got.RelayURL != "https://direct.example" || got.HostToken != "direct-token" {
		t.Fatalf("sequential direct config=%+v", got)
	}
	if f.store.CFDeployMetadata().CFOwnedDevices {
		t.Fatal("direct config kept CF ownership")
	}
}

func TestRemoteSessionWakeableSnapshotAndBindingFilter(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	f.directory.mu.Lock()
	f.directory.entries[0].SessionLabel = "Companion Brain"
	f.directory.entries[0].RemoteWakeable = true
	f.directory.mu.Unlock()
	for _, mode := range []BindingMode{Unbound, RemoteBound, LocalOnly, Unbound} {
		if err := f.mailbox.SetBinding("session", mode); err != nil {
			t.Fatal(err)
		}
		raw, err := f.bridge.InitialLocalSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		var snapshot DirectorySnapshotEnvelope
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range snapshot.Entries {
			if entry.SessionReplyID == "session" {
				found = true
				if entry.SessionLabel != "Companion Brain" || entry.RemoteWakeable != (mode == RemoteBound) {
					t.Fatalf("snapshot=%s", raw)
				}
			}
		}
		if !found {
			t.Fatalf("snapshot omitted session: %s", raw)
		}
		remote := FilterRemoteSessions(snapshot.Entries)
		for _, entry := range remote {
			if entry.BindingMode != RemoteBound {
				t.Fatalf("remote leak: %+v", entry)
			}
		}
	}
	before := []SessionDirectoryEntry{{SessionReplyID: "brain"}}
	after := []SessionDirectoryEntry{{SessionReplyID: "brain", RemoteWakeable: true}}
	upsert, removed := DiffSessionDirectories(before, after)
	if len(upsert) != 1 || !upsert[0].RemoteWakeable || len(removed) != 0 {
		t.Fatalf("wakeability delta=%+v/%v", upsert, removed)
	}
}

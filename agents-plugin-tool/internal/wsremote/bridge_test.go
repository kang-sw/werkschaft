package wsremote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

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
	f.store, err = openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{})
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

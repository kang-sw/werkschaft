package wsremote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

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
			f.store, err = openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now})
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
	f.bridge.NotifyDirectoryChanged()
	for _, mode := range []BindingMode{Unbound, RemoteBound, LocalOnly, Unbound} {
		if err := f.mailbox.SetBinding("session", mode); err != nil {
			t.Fatal(err)
		}
		f.bridge.NotifyDirectoryChanged()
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

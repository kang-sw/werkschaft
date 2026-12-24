package wsremote

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAccountMoveDeleteNonOwnedRelayRemovesOnlyUnmovedDevices(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	commands := &cfTestCommands{}
	f.opts.CFDeploy.Commands = commands
	moveTestQuietAccount(f)
	f.start()
	old, moved := f.pair(false), f.pair(false)
	_ = f.receive(old, "directory_snapshot")
	_ = f.receive(moved, "directory_snapshot")
	// Stale CF metadata is insufficient: the retained URL must identify that
	// per-host Worker before deletion can invoke Wrangler.
	if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: CFWorkerName(f.store.HostIdentity().HostID), AccountID: strings.Repeat("a", 32)}); err != nil {
		t.Fatal(err)
	}
	server, _ := moveTestAccount(t, f)
	moveTestNotice(t, f, old, server.URL)
	moveTestNotice(t, f, moved, server.URL)
	_ = moved.ws.Close()
	accountFixture := &bridgeTestFixture{t: t, store: f.store, server: server}
	moved = accountFixture.socket(moved.record, moved.key)
	_ = f.receive(moved, "directory_snapshot")
	wstestutil.Wait(t, "one device migrated", func() (bool, string) { return f.store.slotMoved(moved.record.SlotID), "not moved" })
	before := f.store.ServeConfig()
	result, err := f.bridge.DeleteLegacyRelay(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Deleted || len(result.RemovedDevices) != 1 || result.RemovedDevices[0].DeviceID != old.record.DeviceID {
		t.Fatal("deletion did not report the unmoved device")
	}
	if _, ok := f.store.Device(old.record.DeviceID); ok {
		t.Fatal("unmoved device retained")
	}
	if _, ok := f.store.Device(moved.record.DeviceID); !ok {
		t.Fatal("migrated device deleted")
	}
	if before != f.store.ServeConfig() {
		t.Fatal("deletion changed active account ServeConfig")
	}
	if len(commands.snapshot()) != 0 {
		t.Fatal("wrangler was called for non-owned URL")
	}
	if f.bridge.Account().Status().Migration != nil {
		t.Fatal("deletion left window open")
	}
	client, err := NewRelayHTTPClient(server.URL, before.HostID, before.HostToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	slots, err := client.ListSlots(context.Background())
	if err != nil || len(slots) != 1 || slots[0] != moved.record.SlotID {
		t.Fatal("unmoved account slot was not revoked")
	}
	moveTestExchange(t, f, moved, "after-legacy-delete")
	f.command(func() {
		if f.bridge.migration.remote != nil || !f.bridge.isOnline(moved.record.SlotID) {
			t.Error("legacy deletion broke account online state")
		}
	})
}

func TestAccountMoveOwnedWorkerDeleteAndFailurePreserveAccountConfig(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "failure"}[fail], func(t *testing.T) {
			f := newBridgeTestFixture(t, false)
			worker := CFWorkerName(f.store.HostIdentity().HostID)
			cfg := f.store.ServeConfig()
			cfg.TransportKind = TransportCFOAuth
			cfg.RelayURL = "https://" + worker + ".owner.workers.dev"
			if err := f.store.SetServeConfig(cfg); err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: worker, AccountID: strings.Repeat("a", 32), CFOwnedDevices: true}); err != nil {
				t.Fatal(err)
			}
			commands := &cfTestCommands{}
			if fail {
				commands.hook = func(context.Context, CommandSpec, func(string)) error { return errors.New("private command failure") }
			}
			f.opts.CFDeploy = CFDeployOptions{Commands: commands, WorkDir: t.TempDir()}
			moveTestQuietAccount(f)
			f.opts.RemoteFactory = func(RelayWSTransportOptions) (RemoteTransport, error) { return newBridgeTestTransport(), nil }
			f.opts.HTTPClient = &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/pair/pending") {
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"pending":[]}`))}, nil
				}
				return http.DefaultTransport.RoundTrip(r)
			})}
			f.start()
			device, _ := f.seed("legacy-device")
			moveTestAccount(t, f)
			before := f.store.ServeConfig()
			result, err := f.bridge.DeleteLegacyRelay(context.Background())
			if before != f.store.ServeConfig() {
				t.Fatal("owned-worker deletion reset account credentials")
			}
			calls := commands.snapshot()
			if len(calls) != 1 || !reflect.DeepEqual(calls[0].spec.Args[2:], []string{"delete", "--force", "--name", worker}) {
				t.Fatal("wrong Worker delete command")
			}
			_, exists := f.store.Device(device.DeviceID)
			if fail {
				if err == nil || !exists || f.store.legacy().RelayURL == "" {
					t.Fatal("failed deletion destroyed retry state")
				}
			} else {
				if err != nil || !result.Deleted || exists || f.store.CFDeployMetadata() != (CFDeployMetadata{}) || f.store.legacy().RelayURL != "" {
					t.Fatal("owned Worker cleanup did not finish")
				}
			}
		})
	}
}

func TestAccountMoveLeaveEndsWindowAndJoinsLegacyTransport(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "retire", true: "force"}[force], func(t *testing.T) {
			f := newBridgeTestFixture(t, true)
			moveTestQuietAccount(f)
			f.start()
			dev := f.pair(false)
			_ = f.receive(dev, "directory_snapshot")
			moveTestAccount(t, f)
			if _, err := f.bridge.Account().Leave(context.Background(), force); err != nil {
				t.Fatal(err)
			}
			if f.store.legacy().RelayURL != "" || f.store.ServeConfig().TransportKind != TransportLocalOnly {
				t.Fatal("leave retained relay window")
			}
			f.command(func() {
				if f.bridge.migration.remote != nil {
					t.Error("leave left legacy transport running")
				}
			})
		})
	}
}

func TestAccountMoveAdditiveStoreMemoryOnlyAndUnchangedWrites(t *testing.T) {
	s := testBridgeStore(t)
	c := s.ServeConfig()
	c.TransportKind, c.RelayURL, c.HostToken = TransportDirectRelayWS, "https://legacy.example", "private-host-token"
	if err := s.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	if err := s.beginRelayMove(); err != nil {
		t.Fatal(err)
	}
	before := s.Counters()
	for i := 0; i < 3; i++ {
		_ = s.legacy()
		_ = s.migrationStatus()
		_ = s.slotMoved("unknown")
		if err := s.beginRelayMove(); err != nil {
			t.Fatal(err)
		}
		if err := s.markSlotMoved("unknown"); err != nil {
			t.Fatal(err)
		}
	}
	if s.Counters() != before {
		t.Fatal("migration status or unchanged mutation touched SQLite")
	}
	var version int
	if err := s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion {
		t.Fatal("schema version changed")
	}
	if err := s.endRelayMove(); err != nil {
		t.Fatal(err)
	}
	before = s.Counters()
	if err := s.endRelayMove(); err != nil || s.Counters() != before {
		t.Fatal("unchanged cleanup wrote SQLite")
	}
}

func TestAccountMoveEnvelopeMarksSlotAndRosterPollDoesNotRepeatNotice(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.opts.RemoteFactory = func(RelayWSTransportOptions) (RemoteTransport, error) { return newBridgeTestTransport(), nil }
	f.opts.HTTPClient = &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/pair/pending") {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"pending":[]}`))}, nil
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	moveTestQuietAccount(f)
	f.start()
	first, key := f.seed("first-device")
	second, _ := f.seed("second-device")
	accountDevice, _ := f.seed("acct-independent")
	server, _ := moveTestAccount(t, f)
	f.command(func() {
		notices := f.bridge.migration.remote.(*bridgeTestTransport).take()
		if len(notices) != 2 {
			t.Errorf("notice count=%d want 2 host slots", len(notices))
		}
		if f.bridge.transportForSlot(accountDevice.SlotID) != f.bridge.remote {
			t.Error("account slot routed to legacy relay")
		}
	})
	if err := f.bridge.Account().Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.command(func() {
		if n := len(f.bridge.migration.remote.(*bridgeTestTransport).take()); n != 0 {
			t.Errorf("roster poll repeated %d notices", n)
		}
		f.bridge.legacyRemoteEvent(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: "acct-untrusted"})
		if len(f.bridge.migration.online) != 0 {
			t.Error("unknown legacy online slot admitted")
		}
		id := "first-account-envelope"
		f.bridge.accountRemoteEvent(TransportEvent{Kind: TransportEventEnvelope, SlotID: first.SlotID, EnvelopeID: id, Seq: 1,
			Ciphertext: f.sealed(first, key, id, map[string]any{"v": 1, "type": "push_unsubscribe"})})
	})
	if !f.store.slotMoved(first.SlotID) {
		t.Fatal("account envelope did not persist movement")
	}
	f.command(func() {
		if f.bridge.transportForSlot(first.SlotID) != f.bridge.remote || f.bridge.transportForSlot(second.SlotID) != f.bridge.migration.remote {
			t.Error("per-slot transport selection changed")
		}
	})
	client, err := NewRelayHTTPClient(server.URL, f.store.HostIdentity().HostID, f.store.ServeConfig().HostToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	slots, err := client.ListSlots(context.Background())
	if err != nil || len(slots) != 2 {
		t.Fatal("migration imported an account-scoped slot")
	}
	f.command(func() {
		f.bridge.accountRemoteEvent(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: second.SlotID})
	})
	if f.store.legacy().RelayURL != "" {
		t.Fatal("account-scoped slot kept the migration window open")
	}
}

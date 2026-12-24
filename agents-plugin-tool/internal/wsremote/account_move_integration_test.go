package wsremote

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func moveTestAccount(t *testing.T, f *bridgeTestFixture) (*httptest.Server, *AccountManager) {
	t.Helper()
	server := accountTestRelay(t, "", nil)
	owner := accountTestManager(t, testBridgeStore(t), nil)
	if err := owner.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := f.bridge.Account().Move(context.Background(), server.URL, ""); err != nil {
		t.Fatal(err)
	}
	accountTestApprove(t, owner, f.bridge.Account(), nil)
	if err := f.bridge.Account().Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	return server, owner
}

func moveTestQuietAccount(f *bridgeTestFixture) {
	// Keep background polling cancellable at its backoff boundary. Tests drive
	// Sync explicitly after approval, without racing a wall-clock retry.
	f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
}

func moveTestExchange(t *testing.T, f *bridgeTestFixture, dev *bridgeTestDevice, id string) {
	t.Helper()
	f.send(dev, id, bridgeTestMessage(id, "conv-"+id, "session"))
	delivery := transportValue(t, f.deliveries)
	if delivery.ClientID != dev.record.DeviceID {
		t.Fatal("inbound admitted as wrong device")
	}
	if receipt := f.receive(dev, "receipt"); receipt["orig_event_id"] != id {
		t.Fatal("receipt came through wrong route")
	}
	if err := f.mailbox.SendReply("session", delivery.Handle, "reply-"+id); err != nil {
		t.Fatal(err)
	}
	if reply := f.receive(dev, "reply"); reply["text"] != "reply-"+id {
		t.Fatal("reply came through wrong route")
	}
	f.waitPending(dev.record.DeviceID, 0)
}

func moveTestNotice(t *testing.T, f *bridgeTestFixture, dev *bridgeTestDevice, url string) {
	t.Helper()
	notice := f.receive(dev, "directory_delta")
	if notice["type"] != "directory_delta" || len(notice["upsert"].([]any)) != 0 || len(notice["remove"].([]any)) != 0 {
		t.Fatal("move notice is not an empty directory delta")
	}
	moved, ok := notice["relay_moved"].(map[string]any)
	if !ok || moved["relay_url"] != url {
		t.Fatal("missing account relay move member")
	}
}

func TestAccountMoveDualRelayOldPWAAndMigratedDeviceRestart(t *testing.T) {
	ctx := context.Background()
	f := newBridgeTestFixture(t, true) // Real Go legacy relay configured with HOST_TOKEN.
	moveTestQuietAccount(f)
	f.start()
	old, migrated := f.pair(false), f.pair(false)
	_ = f.receive(old, "directory_snapshot")
	_ = f.receive(migrated, "directory_snapshot")
	legacyConfig := f.store.ServeConfig()
	server := accountTestRelay(t, "", nil)
	owner := accountTestManager(t, testBridgeStore(t), nil)
	if err := owner.Bootstrap(ctx, server.URL, "bootstrap-secret", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := f.bridge.Account().Move(ctx, server.URL, "moving host"); err != nil {
		t.Fatal(err)
	}
	if f.store.legacy().RelayURL != legacyConfig.RelayURL || f.store.legacy().HostToken != legacyConfig.HostToken {
		t.Fatal("legacy credentials not retained before enrollment")
	}
	// Online/envelope events still originate on the per-host relay until
	// activation; they must not mark a slot as moved prematurely.
	moveTestExchange(t, f, old, "before-approval")
	if f.store.slotMoved(old.record.SlotID) {
		t.Fatal("pending enrollment treated legacy traffic as account traffic")
	}
	accountTestApprove(t, owner, f.bridge.Account(), nil)
	if err := f.bridge.Account().Sync(ctx); err != nil {
		t.Fatal(err)
	}
	moveTestNotice(t, f, old, server.URL)
	moveTestNotice(t, f, migrated, server.URL)
	client, err := NewRelayHTTPClient(server.URL, f.store.HostIdentity().HostID, f.store.ServeConfig().HostToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	slots, err := client.ListSlots(ctx)
	if err != nil || len(slots) != 2 {
		t.Fatalf("imported slots=%d err=%v", len(slots), err)
	}
	// The older-PWA fixture ACKs the known empty delta and ignores its additive
	// member. Its saved relay URL and live socket remain the per-host relay.
	moveTestExchange(t, f, old, "legacy-after-move")
	_ = migrated.ws.Close()
	accountFixture := &bridgeTestFixture{t: t, store: f.store, server: server}
	migrated = accountFixture.socket(migrated.record, migrated.key)
	_ = f.receive(migrated, "directory_snapshot")
	wstestutil.Wait(t, "account online persisted moved slot", func() (bool, string) { return f.store.slotMoved(migrated.record.SlotID), "slot not moved" })
	moveTestExchange(t, f, migrated, "account-after-move")
	status := f.bridge.Account().Status()
	if status.Migration == nil || !status.Migration.WindowOpen || status.Migration.LegacyRelayURL != legacyConfig.RelayURL || len(status.Migration.Unmoved) != 1 || status.Migration.Unmoved[0].DeviceID != old.record.DeviceID {
		t.Fatal("migration status does not identify the legacy device")
	}
	if status.HeadSeq != 2 {
		t.Fatalf("head_seq=%d", status.HeadSeq)
	}
	for _, s := range status.Subjects {
		if s.Label == "owner" && s.LastAppendedSeq != 2 {
			t.Fatal("last_appended_seq is not the signer's latest append")
		}
	}
	raw, _ := json.Marshal(status)
	for _, secret := range []string{legacyConfig.HostToken, f.store.ServeConfig().HostToken, "token_hash"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("status exposed credential")
		}
	}
	pair, err := f.bridge.CreatePairing(ctx, PairingCreateOptions{Scope: "host"})
	if err != nil {
		t.Fatal(err)
	}
	uri, err := ParsePairURI(pair.PairURI)
	if err != nil || uri.RelayURL != server.URL {
		t.Fatal("new pairing did not use account relay")
	}
	// Stop and reopen the real SQLite store, preserving both independent cursors
	// and the moved set while both relay objects keep their device sockets alive.
	if err = f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	f.store, err = openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.opts.Store = f.store
	if f.store.legacy().RelayURL != legacyConfig.RelayURL || !f.store.slotMoved(migrated.record.SlotID) || f.store.slotMoved(old.record.SlotID) {
		t.Fatal("restart lost legacy row or moved set")
	}
	f.start()
	_ = f.receive(old, "directory_snapshot")
	_ = f.receive(migrated, "directory_snapshot")
	moveTestExchange(t, f, old, "legacy-after-restart")
	moveTestExchange(t, f, migrated, "account-after-restart")
	// The final device adopts the account relay, ending the window naturally.
	_ = old.ws.Close()
	accountFixture = &bridgeTestFixture{t: t, store: f.store, server: server}
	old = accountFixture.socket(old.record, old.key)
	_ = f.receive(old, "directory_snapshot")
	wstestutil.Wait(t, "all slots moved closes window", func() (bool, string) { return f.bridge.Account().Status().Migration == nil, "window still open" })
	f.command(func() {
		if f.bridge.migration.remote != nil {
			t.Error("legacy transport still running")
		}
	})
	moveTestExchange(t, f, old, "all-moved")
	if f.store.ServeConfig().RelayURL != server.URL {
		t.Fatal("window cleanup changed account config")
	}
}

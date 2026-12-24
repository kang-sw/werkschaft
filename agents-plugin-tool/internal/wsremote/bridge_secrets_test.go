package wsremote

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// The test's independent column list must match production exactly, so a
// newly sealed column (or a dropped one) cannot escape the at-rest checks.
func TestBridgeSecretsSealedColumnListMatchesTicket(t *testing.T) {
	type col struct{ table, column, identity string }
	set := func(cols []struct{ table, column, identity string }) map[col]bool {
		m := map[col]bool{}
		for _, c := range cols {
			m[col(c)] = true
		}
		return m
	}
	if got, want := set(bridgeSealedColumns), set(bridgeTestSealedColumns); !reflect.DeepEqual(got, want) || len(bridgeSealedColumns) != len(want) {
		t.Fatalf("sealed columns = %v, want %v", got, want)
	}
}

// assertFixtureRAM checks every RAM accessor serves the fixture's plaintext.
func assertFixtureRAM(t *testing.T, s *BridgeStore, f bridgeV1Fixture, serveToken string) {
	t.Helper()
	if h := s.HostIdentity(); h.HostID != fxHostID || !bytes.Equal(h.PrivateKey, f.hostPriv) || !bytes.Equal(h.PublicKey, f.hostPub) {
		t.Fatal("host identity did not restore")
	}
	if got, want := s.ServeConfig(), (ServeConfig{TransportDirectRelayWS, "wss://relay.example", fxHostID, serveToken, fxAccountToken}); got != want {
		t.Fatalf("serve config tokens did not restore (host %v, pending %v)", got.HostToken == want.HostToken, got.PendingHostToken == want.PendingHostToken)
	}
	a, okA := s.Device("dev-a")
	b, okB := s.Device("dev-b")
	if !okA || a.SlotToken != fxSlotTokenA || a.Push == nil || a.Push.Auth != fxPushAuthA || a.Push.VAPIDPrivateKey != fxVAPIDPrivA {
		t.Fatal("device dev-a credentials did not restore")
	}
	if !okB || b.SlotToken != fxSlotTokenB || b.Push != nil {
		t.Fatal("device dev-b credentials did not restore")
	}
	acct := s.accountState()
	if acct.State != "unclaimed" || acct.HostToken != fxAccountToken || !bytes.Equal(acct.ApproverPrivate, f.approver) ||
		!bytes.Equal(acct.RootPrivate, f.root) || acct.BootstrapToken != fxBootstrap || !acct.BootstrapInstalled {
		t.Fatal("account keys or tokens did not restore")
	}
	if g, ok := s.slotGrant("dev-a"); !ok || g != (slotGrantRow{"dev-a", "dev-a", fxGrantA, fxNonceA, false}) {
		t.Fatal("slot grant dev-a did not restore")
	}
	if g, ok := s.slotGrant("dev-b"); !ok || g != (slotGrantRow{"dev-b", "dev-b", fxGrantB, fxNonceB, true}) {
		t.Fatal("slot grant dev-b did not restore")
	}
	if got := s.pairingScope(fxPairingCode, fxNow); got != (PairingScope{Scope: "slot", Approver: true}) {
		t.Fatalf("pairing scope by presented code = %+v", got)
	}
	if got := s.pairingScope("not-the-code", fxNow); got.Scope != "host" || got.Approver {
		t.Fatalf("unknown code resolved to %+v", got)
	}
	if l := s.legacy(); l.HostToken != fxLegacyToken || l.RelayURL != "wss://old-relay.example" || !l.StartedAt.Equal(fxNow) {
		t.Fatal("legacy relay did not restore")
	}
}

// A populated v1 store migrates to v2 exactly once: every secret column is
// sealed under its exact AAD (or replaced by its lookup digest), RAM serves
// the original values, the files hold no plaintext, and a reopen neither
// re-seals nor rewrites any sealed cell or the keyring.
func TestBridgeSecretsV1MigrationSealsEveryColumnOnce(t *testing.T) {
	f := newBridgeV1Fixture(t)
	path := filepath.Join(t.TempDir(), BridgeDBName)
	f.writeBridgeV1(t, path)
	opts := BridgeStoreOptions{Now: func() time.Time { return fxNow }}
	var first map[string][]byte
	var keyring []byte
	for i := 0; i < 2; i++ {
		s, err := openFixtureBridgeStore(t, path, opts)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		assertFixtureRAM(t, s, f, fxServeToken)
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		raw := assertBridgeSealedAtRest(t, path, f.cells(fxServeToken), fxPairingCode)
		assertNoPlaintextOnDisk(t, path, f.markers())
		kr, err := os.ReadFile(keyringPathFor(path))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first, keyring = raw, kr
			continue
		}
		if !reflect.DeepEqual(raw, first) {
			t.Fatal("a reopen re-sealed or rewrote sealed cells")
		}
		if !bytes.Equal(kr, keyring) {
			t.Fatal("a reopen rewrote the keyring")
		}
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, keyringPathFor(path)} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %v, %v", p, info, err)
			}
		}
	}
}

// Every writer seals what it persists under the row identity of its table:
// createHost, the serve upsert, both device writers (UpsertDevice and the
// slot-grant staging), the account, relay move and pairing writers.
func TestBridgeSecretsWritersSealEveryColumn(t *testing.T) {
	f := newBridgeV1Fixture(t)
	path := filepath.Join(t.TempDir(), BridgeDBName)
	opts := BridgeStoreOptions{Now: func() time.Time { return fxNow }, DefaultHostName: "writer PC"}
	s, err := openFixtureBridgeStore(t, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	host := s.HostIdentity()
	upsert := PairedDevice{DeviceID: "dev-up", SlotID: "dev-up", Label: "phone", Kind: "pwa", PublicKey: f.devPubA, SlotToken: "w-upsert-slot",
		Push:     &DevicePushRecord{Endpoint: "https://push.example/w", P256DH: "p256dh-w", Auth: "w-push-auth", VAPIDPublicKey: "vapid-public-w", VAPIDPrivateKey: "w-vapid-private"},
		PairedAt: fxNow, LastSeenAt: fxNow}
	staged := PairedDevice{DeviceID: "dev-grant", SlotID: "acct-grant", Label: "tablet", Kind: "pwa", PublicKey: f.devPubB, SlotToken: "w-grant-slot", PairedAt: fxNow, LastSeenAt: fxNow}
	grant := slotGrantRow{SlotID: "acct-grant", DeviceID: "dev-grant", GrantID: "w-grant-id", Nonce: "w-grant-nonce"}
	acct := accountStored{State: "unclaimed", HostToken: "w-account-token", RelayURL: "wss://relay.example",
		ApproverPrivate: f.approver, RootPrivate: f.root, BootstrapToken: "w-bootstrap", BootstrapInstalled: true}
	steps := []struct {
		name string
		run  func() error
	}{
		{"serve", func() error {
			return s.SetServeConfig(ServeConfig{TransportKind: TransportDirectRelayWS, RelayURL: "wss://relay.example", HostID: host.HostID, HostToken: "w-serve-token"})
		}},
		{"pending", func() error { return s.SetPendingHostToken("w-account-token") }},
		{"relay move", s.beginRelayMove},
		{"upsert device", func() error { return s.UpsertDevice(upsert) }},
		{"stage slot grant", func() error { return s.stageSlotGrant(staged, grant) }},
		{"account", func() error { return s.saveAccount(acct, nil) }},
		{"pairing", func() error {
			return s.setPairingScope("w-pairing-code", pairingChoice{PairingScope{Scope: "slot", Approver: true}, fxNow.Add(time.Hour)})
		}},
	}
	for _, step := range steps {
		if err = step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	markers := [][]byte{host.PrivateKey, f.approver.Seed(), f.root.Seed()}
	for _, m := range []string{"w-upsert-slot", "w-push-auth", "w-vapid-private", "w-grant-slot", "w-grant-id", "w-grant-nonce",
		"w-account-token", "w-serve-token", "w-bootstrap", "w-pairing-code"} {
		markers = append(markers, []byte(m))
	}
	if runtime.GOOS != "windows" {
		// The commits sit in the live WAL; neither it nor the main file may
		// hold a plaintext secret while the store is open.
		if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
			t.Fatalf("writers left no WAL frames to inspect: %v", err)
		}
		assertNoPlaintextOnDisk(t, path, markers)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	assertBridgeSealedAtRest(t, path, map[string][]byte{
		"bridge_host.private_key/singleton":                  host.PrivateKey,
		"bridge_serve.host_token/singleton":                  []byte("w-serve-token"),
		"bridge_serve.pending_host_token/singleton":          []byte("w-account-token"),
		"bridge_devices.slot_token/dev-up":                   []byte("w-upsert-slot"),
		"bridge_devices.push_json/dev-up":                    nil,
		"bridge_devices.slot_token/dev-grant":                []byte("w-grant-slot"),
		"bridge_devices.push_json/dev-grant":                 []byte("{}"),
		"bridge_account.value/singleton":                     nil,
		"bridge_account_keys.approver_private/singleton":     f.approver,
		"bridge_account_keys.root_private/singleton":         f.root,
		"bridge_account_keys.bootstrap_token/singleton":      []byte("w-bootstrap"),
		"bridge_account_bootstrap_installed.token/singleton": []byte("w-bootstrap"),
		"bridge_legacy_relay.host_token/singleton":           []byte("w-serve-token"),
		"bridge_slot_grants.grant_id/acct-grant":             []byte("w-grant-id"),
		"bridge_slot_grants.nonce/acct-grant":                []byte("w-grant-nonce"),
	}, "w-pairing-code")
	assertNoPlaintextOnDisk(t, path, markers)

	s, err = openFixtureBridgeStore(t, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if got, ok := s.Device("dev-up"); !ok || !reflect.DeepEqual(got, upsert) {
		t.Fatal("upserted device credentials did not restore")
	}
	if got, ok := s.Device("dev-grant"); !ok || got.SlotToken != "w-grant-slot" || got.Push != nil {
		t.Fatal("staged device credentials did not restore")
	}
	if got, ok := s.slotGrant("acct-grant"); !ok || got != grant {
		t.Fatal("slot grant did not restore")
	}
	if got := s.ServeConfig(); got.HostToken != "w-serve-token" || got.PendingHostToken != "w-account-token" {
		t.Fatal("serve tokens did not restore")
	}
	got := s.accountState()
	if got.HostToken != "w-account-token" || !bytes.Equal(got.ApproverPrivate, f.approver) || !bytes.Equal(got.RootPrivate, f.root) ||
		got.BootstrapToken != "w-bootstrap" || !got.BootstrapInstalled {
		t.Fatal("account credentials did not restore")
	}
	if l := s.legacy(); l.HostToken != "w-serve-token" {
		t.Fatal("legacy relay token did not restore")
	}
	if got := s.pairingScope("w-pairing-code", fxNow); got != (PairingScope{Scope: "slot", Approver: true}) {
		t.Fatalf("pairing scope by presented code = %+v", got)
	}
	if !bytes.Equal(s.HostIdentity().PrivateKey, host.PrivateKey) {
		t.Fatal("host key did not restore")
	}
}

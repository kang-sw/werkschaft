package wsremote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"reflect"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func TestAccountStoreAdditiveV1RecoveryAndDeltas(t *testing.T) {
	s := testBridgeStore(t)
	ctx := context.Background()
	var ignored int
	var name, path string
	if err := s.conn.QueryRowContext(ctx, "PRAGMA database_list").Scan(&ignored, &name, &path); err != nil {
		t.Fatal(err)
	}
	// Remove only this leaf's empty tables; the reopen recreates them additively.
	if _, err := s.conn.ExecContext(ctx, "DROP TABLE bridge_account; DROP TABLE bridge_account_keys; DROP TABLE bridge_account_roster"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var version, tables int
	if err = s.conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err = s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('bridge_account','bridge_account_keys','bridge_account_roster')").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if version != bridgeSchemaVersion || tables != 3 || s.accountState().State != "none" {
		t.Fatalf("additive restore: version=%d tables=%d", version, tables)
	}
	root, rootPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewAccountManager(AccountOptions{Store: s})
	if err != nil {
		t.Fatal(err)
	}
	enrollment, priv, token, err := manager.newEnrollment(account.AccountID(root), "recovery host")
	if err != nil {
		t.Fatal(err)
	}
	r, err := account.NewRoster(root)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := account.Sign(rootPrivate, account.Record{Cert: enrollmentCert(enrollment, "root:"+base64.RawURLEncoding.EncodeToString(root), true)})
	if err != nil {
		t.Fatal(err)
	}
	entry, _, err := r.Append(cert)
	if err != nil {
		t.Fatal(err)
	}
	certID, _ := account.RecordID(entry.Record)
	a := accountStored{State: "member", AccountID: r.AccountID(), RootPub: base64.RawURLEncoding.EncodeToString(root),
		RelayURL: "https://relay.example", OwnCertID: certID, Head: r.Head(), ApproverPrivate: priv, RootPrivate: rootPrivate, Entries: r.Entries(0)}
	c := ServeConfig{TransportKind: TransportDirectRelayWS, HostID: s.HostIdentity().HostID, RelayURL: a.RelayURL, HostToken: token}
	before := s.Counters()
	if err = s.saveAccount(a, &c); err != nil {
		t.Fatal(err)
	}
	after := s.Counters()
	if after.SQLWrites-before.SQLWrites != 1 {
		t.Fatalf("activation commits=%d", after.SQLWrites-before.SQLWrites)
	}
	for i := 0; i < 100; i++ {
		_ = s.accountState()
		if err = s.saveAccount(a, &c); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Counters(); got != after {
		t.Fatalf("unchanged account touched SQLite: before=%+v after=%+v", after, got)
	}
	// A second cert appends a row; it never rewrites entry 1.
	var first string
	if err = s.conn.QueryRowContext(ctx, "SELECT value FROM bridge_account_roster WHERE seq=1").Scan(&first); err != nil {
		t.Fatal(err)
	}
	second, err := account.Sign(priv, account.Record{Cert: enrollmentCert(enrollment, "cert:"+certID, true)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Append(second); err != nil {
		t.Fatal(err)
	}
	a.Entries = r.Entries(0)
	a.Head = r.Head()
	if err = s.saveAccount(a, nil); err != nil {
		t.Fatal(err)
	}
	var count int
	var unchanged string
	if err = s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM bridge_account_roster").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err = s.conn.QueryRowContext(ctx, "SELECT value FROM bridge_account_roster WHERE seq=1").Scan(&unchanged); err != nil {
		t.Fatal(err)
	}
	if count != 2 || first != unchanged {
		t.Fatal("roster history was rewritten")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	recovered := s.accountState()
	if !reflect.DeepEqual(recovered, a) || s.ServeConfig() != c {
		t.Fatal("account keys/state/roster did not recover")
	}
	copy := s.accountState()
	copy.ApproverPrivate[0] ^= 255
	copy.Entries[0].Cert.Label = "mutated"
	if reflect.DeepEqual(s.accountState(), copy) {
		t.Fatal("account snapshot aliases stored keys or entries")
	}
	// A positional write of the existing six-column bridge_serve row changes no version.
	if _, err = s.conn.ExecContext(ctx, "UPDATE bridge_serve SET relay_url=relay_url WHERE singleton=1"); err != nil {
		t.Fatal(err)
	}
	if err = s.conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion {
		t.Fatalf("schema version=%d error=%v", version, err)
	}
}

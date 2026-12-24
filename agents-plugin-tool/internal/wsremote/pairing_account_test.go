package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

// pairingScopeRows counts rows stored under code's digest key and under the
// plaintext code, which must never be persisted.
func pairingScopeRows(t *testing.T, s *BridgeStore, code string) (digest, plain int) {
	t.Helper()
	ctx := context.Background()
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM bridge_pairing_scope WHERE code=?", s.pairingKey(code)).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM bridge_pairing_scope WHERE code=?", code).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	return digest, plain
}

// assertPairingScopeDeleted checks that both RAM and the row, keyed by the
// code's digest, are gone.
func assertPairingScopeDeleted(t *testing.T, s *BridgeStore, code, what string) {
	t.Helper()
	s.mu.RLock()
	_, ok := s.pairingScopes[s.pairingKey(code)]
	s.mu.RUnlock()
	if digest, plain := pairingScopeRows(t, s, code); ok || digest != 0 || plain != 0 {
		t.Fatalf("%s retained: ram=%t digest rows=%d plaintext rows=%d", what, ok, digest, plain)
	}
}

type accountPairFixture struct {
	store   *BridgeStore
	manager *AccountManager
	pairing *PairingManager
	data    *wsremoterelay.MemoryStore
	server  *httptest.Server
	relay   *RelayHTTPClient
}

func newAccountPairFixture(t *testing.T, wrap func(http.Handler, *BridgeStore) http.Handler) *accountPairFixture {
	t.Helper()
	store := testBridgeStore(t)
	data := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret", Store: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	var handler http.Handler = relay
	if wrap != nil {
		handler = wrap(handler, store)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	manager := accountTestManager(t, store, nil)
	if err = manager.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	client, err := NewRelayHTTPClient(server.URL, store.HostIdentity().HostID, store.ServeConfig().HostToken, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	pairing := NewPairingManager(store, client)
	pairing.account = manager
	return &accountPairFixture{store, manager, pairing, data, server, client}
}
func accountPairClient(t *testing.T, seed byte) (PairClientPayload, PairClientAccount, []byte) {
	t.Helper()
	key, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ed := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed + 1}, 32)).Public().(ed25519.PublicKey)
	return PairClientPayload{key.PublicKey().Bytes(), "  phone 世界  ", "pwa", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{seed + 2}, 16))}, PairClientAccount{ed}, key.Bytes()
}
func (f *accountPairFixture) redeem(t *testing.T, result PairingCreateResult, client PairClientPayload, extra *PairClientAccount) string {
	t.Helper()
	h := f.store.HostIdentity()
	blob, err := SealClientBlobAccount(h.PublicKey, h.HostID, result.PairingCode, client, extra)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"pairing_code": result.PairingCode, "client_blob": blob})
	resp, err := f.server.Client().Post(f.server.URL+"/v1/hosts/"+h.HostID+"/pair/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("redeem status %d", resp.StatusCode)
	}
	return blob
}
func (f *accountPairFixture) create(t *testing.T, options ...PairingCreateOptions) PairingCreateResult {
	t.Helper()
	result, err := f.pairing.Create(context.Background(), options...)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func (f *accountPairFixture) reply(t *testing.T, result PairingCreateResult, private []byte, client PairClientPayload) (PairHostReply, *PairReplyAccount) {
	t.Helper()
	h := f.store.HostIdentity()
	pair, ok, err := f.data.Pair(h.HostID, result.PairingCode)
	if err != nil || !ok || pair.Status != "approved" {
		t.Fatalf("pair did not approve: %v", err)
	}
	reply, acct, err := OpenHostReplyBlobAccount(private, h.PublicKey, h.HostID, result.PairingCode, client.Nonce, pair.HostReplyBlob)
	if err != nil {
		t.Fatal(err)
	}
	return reply, acct
}
func TestAccountPairingScopeDefaultsAndApproval(t *testing.T) {
	ctx := context.Background()
	f := newAccountPairFixture(t, func(next http.Handler, s *BridgeStore) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/account/certs" {
				// Reading the store at the network boundary also proves the caller
				// released the store lock before posting its certificate.
				if len(s.ListDevices()) == 0 {
					t.Error("device not persisted before cert post")
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	before := f.store.Counters()
	result := f.create(t)
	if result.AccountPairing == nil || *result.AccountPairing != (PairingScope{"account", true}) {
		t.Fatal("first device did not default to approver")
	}
	after := f.store.Counters()
	if after.SQLWrites != before.SQLWrites+1 || after.SQLReads != before.SQLReads || after.FileOpens != before.FileOpens {
		t.Fatal("create did not use one memory-first delta")
	}
	client, extra, priv := accountPairClient(t, 0x21)
	blob := f.redeem(t, result, client, &extra)
	d, err := f.pairing.Approve(ctx, result.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	id := account.AccountSlotID(extra.DeviceEd25519Pub)
	if d.DeviceID != id || d.SlotID != id {
		t.Fatal("incorrect account device/slot identity")
	}
	reply, acct := f.reply(t, result, priv, client)
	if reply.SlotID != id || reply.SlotToken != d.SlotToken || acct == nil {
		t.Fatal("missing account reply or credentials")
	}
	cert := acct.DeviceCert.Cert
	if cert == nil || cert.Kind != "device" || cert.SubjectID != account.DeviceID(extra.DeviceEd25519Pub) || !cert.Approver || cert.Label != "phone 世界" || cert.TokenHash != "" {
		t.Fatal("incorrect device certificate")
	}
	a := f.store.accountState()
	if acct.AccountID != a.AccountID || acct.RootPub != a.RootPub || acct.RelayURL != f.server.URL || cert.Issuer != "cert:"+a.OwnCertID {
		t.Fatal("wrong account pin or issuer")
	}
	if err = account.VerifySignature(a.ApproverPrivate.Public().(ed25519.PublicKey), acct.DeviceCert); err != nil {
		t.Fatal(err)
	}
	assertPairingScopeDeleted(t, f.store, result.PairingCode, "completed pairing choice")
	result = f.create(t)
	if result.AccountPairing == nil || *result.AccountPairing != (PairingScope{"account", false}) {
		t.Fatal("secondary device defaulted to approver")
	}
	no := false
	explicit := f.create(t, PairingCreateOptions{Scope: "account", Approver: &no})
	if explicit.AccountPairing.Approver {
		t.Fatal("explicit approver false lost")
	}
	yes := true
	explicit = f.create(t, PairingCreateOptions{Scope: "account", Approver: &yes})
	if !explicit.AccountPairing.Approver {
		t.Fatal("explicit approver true lost")
	}

	// Reuse the same identity as the account member: host scope must create
	// an independent guest record, and the older PWA fallback must do likewise.
	for _, legacy := range []bool{false, true} {
		var opts []PairingCreateOptions
		if !legacy {
			opts = []PairingCreateOptions{{Scope: "host", Approver: &yes}}
		}
		r := f.create(t, opts...)
		if !legacy && *r.AccountPairing != (PairingScope{"host", false}) {
			t.Fatal("host scope applied account authority")
		}
		var extras *PairClientAccount = &extra
		if legacy {
			extras = nil
		}
		blob = f.redeem(t, r, client, extras)
		guest, err := f.pairing.Approve(ctx, r.PairingCode, blob)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(guest.SlotID, "dev-") || !strings.HasPrefix(guest.DeviceID, "dev-") {
			t.Fatal("host/older client reused account identity")
		}
		_, acct = f.reply(t, r, priv, client)
		if acct != nil {
			t.Fatal("guest reply included account")
		}
	}
	if _, ok := f.store.Device(id); !ok {
		t.Fatal("guest pairing replaced account device")
	}
}
func TestAccountPairingSlotConflictRecovery(t *testing.T) {
	for _, matching := range []bool{false, true} {
		t.Run(map[bool]string{true: "matching", false: "missing"}[matching], func(t *testing.T) {
			f := newAccountPairFixture(t, nil)
			client, extra, priv := accountPairClient(t, 0x32)
			first := f.create(t)
			blob := f.redeem(t, first, client, &extra)
			old, err := f.pairing.Approve(context.Background(), first.PairingCode, blob)
			if err != nil {
				t.Fatal(err)
			}
			if !matching {
				if err = f.store.DeleteDevice(old.DeviceID); err != nil {
					t.Fatal(err)
				}
			}
			next := f.create(t)
			blob = f.redeem(t, next, client, &extra)
			d, err := f.pairing.Approve(context.Background(), next.PairingCode, blob)
			if err != nil {
				t.Fatal(err)
			}
			if d.SlotID != old.SlotID || d.DeviceID != old.DeviceID || d.SlotToken == old.SlotToken {
				t.Fatal("fixed account slot did not rotate credentials")
			}
			reply, _ := f.reply(t, next, priv, client)
			if reply.SlotToken != d.SlotToken {
				t.Fatal("reply missed replacement credentials")
			}
			slots, err := f.data.Slots(f.store.HostIdentity().HostID)
			if err != nil || len(slots) != 1 || slots[0].SlotID != d.SlotID || slots[0].TokenHash != SlotTokenHash(d.SlotToken) {
				t.Fatal("relay missed replacement credentials")
			}
		})
	}
}
func TestAccountPairingReusesMatchingRecord(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	client, extra, _ := accountPairClient(t, 0x43)
	first := f.create(t)
	blob := f.redeem(t, first, client, &extra)
	old, err := f.pairing.Approve(context.Background(), first.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.relay.RevokeSlot(context.Background(), old.SlotID); err != nil {
		t.Fatal(err)
	}
	next := f.create(t)
	blob = f.redeem(t, next, client, &extra)
	got, err := f.pairing.Approve(context.Background(), next.PairingCode, blob)
	if err != nil || !reflect.DeepEqual(got, old) {
		t.Fatal("matching local record not reused")
	}
	// A changed X25519 key under the same account slot needs fresh credentials.
	if err = f.relay.RevokeSlot(context.Background(), old.SlotID); err != nil {
		t.Fatal(err)
	}
	changed, _, _ := accountPairClient(t, 0x44)
	next = f.create(t)
	blob = f.redeem(t, next, changed, &extra)
	got, err = f.pairing.Approve(context.Background(), next.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	if got.SlotToken == old.SlotToken || !bytes.Equal(got.PublicKey, changed.DevicePublicKey) {
		t.Fatal("changed key reused old record")
	}
}
func TestAccountPairingRevokedDeviceRefused(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	client, extra, _ := accountPairClient(t, 0x54)
	result := f.create(t)
	blob := f.redeem(t, result, client, &extra)
	if _, err := f.pairing.Approve(context.Background(), result.PairingCode, blob); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Revoke(context.Background(), base64.RawURLEncoding.EncodeToString(extra.DeviceEd25519Pub), "retire", 0); err != nil {
		t.Fatal(err)
	}
	result = f.create(t)
	blob = f.redeem(t, result, client, &extra)
	if _, err := f.pairing.Approve(context.Background(), result.PairingCode, blob); accountErrorCode(err) != "revoked_subject" {
		t.Fatalf("revoked key pairing: %v", err)
	}
	pair, ok, err := f.data.Pair(f.store.HostIdentity().HostID, result.PairingCode)
	if err != nil || !ok || pair.Status != "rejected" {
		t.Fatal("revoked pairing was not rejected")
	}
	assertPairingScopeDeleted(t, f.store, result.PairingCode, "rejected choice")
}
func TestAccountPairingUnavailable(t *testing.T) {
	f := newPairingFixture(t, testBridgeStore(t), nil)
	if _, err := f.manager.Create(context.Background(), PairingCreateOptions{Scope: "account"}); err == nil {
		t.Fatal("non-member offered account pairing")
	} else {
		var api *APIError
		if !errors.As(err, &api) || api.Code != "account_pairing_unavailable" || api.StatusCode != 409 {
			t.Fatal("incorrect unavailable error")
		}
	}
	result, err := f.manager.Create(context.Background())
	if err != nil || result.AccountPairing != nil {
		t.Fatal("non-member response changed")
	}
	for _, opts := range [][]PairingCreateOptions{{{Scope: "unknown"}}, {{}, {}}} {
		if _, err = f.manager.Create(context.Background(), opts...); err == nil {
			t.Fatal("invalid options accepted")
		}
	}
	a := newAccountPairFixture(t, nil)
	b := accountTestManager(t, testBridgeStore(t), nil)
	if err = b.Enroll(context.Background(), a.server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	no := false
	accountTestApprove(t, a.manager, b, &no)
	if err = b.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	relay, err := NewRelayHTTPClient(a.server.URL, b.opts.Store.HostIdentity().HostID, b.opts.Store.ServeConfig().HostToken, a.server.Client())
	if err != nil {
		t.Fatal(err)
	}
	pairing := NewPairingManager(b.opts.Store, relay)
	pairing.account = b
	result, err = pairing.Create(context.Background())
	if err != nil || result.AccountPairing == nil || *result.AccountPairing != (PairingScope{"host", false}) {
		t.Fatal("non-approver member default was not host")
	}
	if _, err = pairing.Create(context.Background(), PairingCreateOptions{Scope: "account"}); err == nil {
		t.Fatal("non-approver could create account code")
	}
}
func TestAccountPairingScopeRecoveryAndExpiry(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{true: "missing", false: "persisted"}[missing], func(t *testing.T) {
			f := newAccountPairFixture(t, nil)
			client, extra, priv := accountPairClient(t, 0x65)
			result := f.create(t)
			f.redeem(t, result, client, &extra)
			if digest, plain := pairingScopeRows(t, f.store, result.PairingCode); digest != 1 || plain != 0 {
				t.Fatalf("pairing scope row: digest=%d plaintext=%d", digest, plain)
			}
			if missing {
				// Simulate a store whose additive table is missing: the reopen recreates
				// it, and an old pending code must recover with least privilege.
				if _, err := f.store.conn.ExecContext(context.Background(), "DROP TABLE bridge_pairing_scope"); err != nil {
					t.Fatal(err)
				}
			}
			// The source fixture owns its directory; get the database filename through
			// the held connection before closing it, only in this restart test.
			var seq int
			var name, filename string
			if err := f.store.conn.QueryRowContext(context.Background(), "PRAGMA database_list").Scan(&seq, &name, &filename); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := openFixtureBridgeStore(t, filename, BridgeStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			var version int
			if err = reopened.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion {
				t.Fatal("pairing scope changed schema version")
			}
			f.store = reopened
			f.manager = accountTestManager(t, reopened, nil)
			f.pairing = NewPairingManager(reopened, f.relay)
			f.pairing.account = f.manager
			if err = f.pairing.RecoverPending(context.Background()); err != nil {
				t.Fatal(err)
			}
			reply, acct := f.reply(t, result, priv, client)
			if missing {
				if acct != nil || !strings.HasPrefix(reply.SlotID, "dev-") {
					t.Fatal("missing row escalated scope")
				}
			} else if acct == nil || !acct.DeviceCert.Cert.Approver || !strings.HasPrefix(reply.SlotID, "acct-") {
				t.Fatal("persisted scope lost on restart")
			}
		})
	}
	f := newAccountPairFixture(t, nil)
	result := f.create(t)
	before := f.store.Counters()
	for i := 0; i < 10; i++ {
		if f.store.pairingScope(result.PairingCode, time.Now()).Scope != "account" {
			t.Fatal("RAM scope missing")
		}
	}
	if f.store.Counters() != before {
		t.Fatal("scope reads touched disk")
	}
	if err := f.store.prunePairingScopes(result.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	after := f.store.Counters()
	assertPairingScopeDeleted(t, f.store, result.PairingCode, "expired choice") // direct SQL, not counted
	if after.SQLWrites != before.SQLWrites+1 || after.SQLReads != before.SQLReads || after.FileOpens != before.FileOpens {
		t.Fatal("expiry did not use one delta commit")
	}
	if f.store.pairingScope(result.PairingCode, result.ExpiresAt).Scope != "host" {
		t.Fatal("expired code kept account scope")
	}
	if err := f.store.prunePairingScopes(result.ExpiresAt); err != nil || f.store.Counters() != after {
		t.Fatal("unchanged expiry wrote again")
	}
}

func TestAccountPairingSignalsSyncWithoutWaitingForLifecycle(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	result := f.create(t)
	client, extra, priv := accountPairClient(t, 0x71)
	blob := f.redeem(t, result, client, &extra)
	f.manager.op.Lock()
	// Establish the lifecycle's locked boundary before invoking pairing.
	// There is no background Run in this fixture, so only an explicit later
	// Sync can refresh the roster after pairing releases the bridge actor.
	d, err := f.pairing.Approve(context.Background(), result.PairingCode, blob)
	f.manager.op.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if d.SlotID != account.AccountSlotID(extra.DeviceEd25519Pub) {
		t.Fatal("account pairing lost while lifecycle owns op")
	}
	_, acct := f.reply(t, result, priv, client)
	if acct == nil {
		t.Fatal("account reply missing")
	}
	select {
	case <-f.manager.wake:
	default:
		t.Fatal("pairing did not signal roster sync")
	}
	if err = f.manager.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := f.create(t)
	if next.AccountPairing.Approver {
		t.Fatal("sync missed new device")
	}
}
func TestAccountPairingRequiresActiveApproverAtApproval(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	result := f.create(t)
	client, extra, _ := accountPairClient(t, 0x72)
	blob := f.redeem(t, result, client, &extra)
	if err := f.manager.Revoke(context.Background(), accountPublic(f.store.accountState().ApproverPrivate), "retire", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pairing.Approve(context.Background(), result.PairingCode, blob); err == nil {
		t.Fatal("revoked host signed a device certificate")
	}
	if _, err := f.pairing.Create(context.Background(), PairingCreateOptions{Scope: "account"}); err == nil {
		t.Fatal("revoked host offered account pairing")
	}
}

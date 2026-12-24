package wsremote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

// These helpers use the Go relay's public HTTP protocol so future multi-host
// fixtures can certify devices without driving a browser or pairing on a host.
func slotDeviceCert(t *testing.T, f *accountPairFixture, seed byte, approver bool, issuer string, signer ed25519.PrivateKey) (account.SignedRecord, []byte) {
	t.Helper()
	client, extra, private := accountPairClient(t, seed)
	a := f.store.accountState()
	if issuer == "" {
		issuer = "cert:" + ownAccountCert(f.manager.roster, accountPublic(a.ApproverPrivate))
		signer = a.ApproverPrivate
	}
	cert := &account.Cert{AccountID: a.AccountID, Kind: "device", SubjectID: account.DeviceID(extra.DeviceEd25519Pub),
		Label: pairingDeviceLabel(client.DeviceLabel), X25519Pub: base64.RawURLEncoding.EncodeToString(client.DevicePublicKey),
		Ed25519Pub: base64.RawURLEncoding.EncodeToString(extra.DeviceEd25519Pub), Approver: approver, Issuer: issuer}
	signed, err := account.Sign(signer, account.Record{Cert: cert})
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.manager.memberClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Cert(context.Background(), signed); err != nil {
		t.Fatal(err)
	}
	return signed, private
}
func slotSync(t *testing.T, m *AccountManager) {
	t.Helper()
	if err := m.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func slotGrant(t *testing.T, f *accountPairFixture, deviceID string) wsremoterelay.SlotGrant {
	t.Helper()
	state, err := f.data.Directory()
	if err != nil {
		t.Fatal(err)
	}
	for _, grant := range state.Grants {
		if grant.DeviceID == deviceID && grant.HostID == f.store.HostIdentity().HostID {
			return grant
		}
	}
	t.Fatal("missing device grant")
	return wsremoterelay.SlotGrant{}
}
func openDeviceGrant(t *testing.T, f *accountPairFixture, cert account.SignedRecord, private []byte) (wsremoterelay.SlotGrant, PairHostReply) {
	t.Helper()
	g := slotGrant(t, f, cert.Cert.SubjectID)
	h := f.store.HostIdentity()
	reply, err := OpenSlotGrant(private, h.PublicKey, h.HostID, g.GrantID, g.Nonce, g.Sealed)
	if err != nil {
		t.Fatal(err)
	}
	if reply.HostID != h.HostID || reply.HostName != h.HostName || reply.SlotID != g.SlotID {
		t.Fatal("grant context mismatch")
	}
	d, ok := f.store.Device(reply.SlotID)
	if !ok || d.Kind != "pwa" || d.SlotToken != reply.SlotToken {
		t.Fatal("grant did not match durable device")
	}
	row, ok := f.store.slotGrant(reply.SlotID)
	if !ok || !row.Posted || row.DeviceID != cert.Cert.SubjectID || row.GrantID != g.GrantID {
		t.Fatal("grant not marked posted")
	}
	return g, reply
}
func slotConnect(t *testing.T, f *accountPairFixture, reply PairHostReply) *websocket.Conn {
	t.Helper()
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(f.server.URL, "http")+"/v1/hosts/"+reply.HostID+"/ws/device?slot="+reply.SlotID, f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Protocol = []string{"ws-remote-relay.v1", "ws-auth." + base64.RawURLEncoding.EncodeToString([]byte(reply.SlotToken))}
	cfg.Dialer = &net.Dialer{Deadline: wstestutil.Deadline(t, 0)}
	conn, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatal("v1 grant authentication failed:", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err = conn.SetDeadline(wstestutil.Deadline(t, 0)); err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Type string `json:"type"`
	}
	if err = websocket.JSON.Receive(conn, &frame); err != nil || frame.Type != "flush_complete" {
		t.Fatalf("initial frame=%s error=%v", frame.Type, err)
	}
	if err = websocket.Message.Send(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	var pong string
	if err = websocket.Message.Receive(conn, &pong); err != nil || pong != "pong" {
		t.Fatalf("v1 heartbeat=%q error=%v", pong, err)
	}
	return conn
}
func slotAbsent(t *testing.T, f *accountPairFixture, slot string) {
	t.Helper()
	if _, ok := f.store.Device(slot); ok {
		t.Fatal("device survived cleanup")
	}
	if _, ok := f.store.slotGrant(slot); ok {
		t.Fatal("grant row survived cleanup")
	}
	if relaySlotExists(t, f, slot) {
		t.Fatal("relay slot survived cleanup")
	}
}

func TestAccountSlotsAddOpenConnectAndUnchangedSync(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, private := slotDeviceCert(t, f, 60, false, "", nil)
	slotSync(t, f.manager)
	_, reply := openDeviceGrant(t, f, cert, private)
	conn := slotConnect(t, f, reply)
	before := f.store.Counters()
	slotSync(t, f.manager)
	after := f.store.Counters()
	if before != after {
		t.Fatalf("unchanged reconcile touched storage: before=%+v after=%+v", before, after)
	}
	if err := f.manager.Revoke(context.Background(), cert.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	slotAbsent(t, f, reply.SlotID)
	var frame string
	if err := websocket.Message.Receive(conn, &frame); err == nil {
		t.Fatal("revoked device socket stayed open")
	}
}

func TestAccountSlotsRevokedKeyCleansMatchingGuestsOnly(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, private := slotDeviceCert(t, f, 63, false, "", nil)
	slotSync(t, f.manager)
	_, reply := openDeviceGrant(t, f, cert, private)
	key, _ := base64.RawURLEncoding.DecodeString(cert.Cert.X25519Pub)
	other, _, _ := accountPairClient(t, 69)
	for _, d := range []PairedDevice{
		{DeviceID: "same-device-guest", SlotID: "same-device-guest", PublicKey: key, SlotToken: "same-device-token", Kind: "pwa"},
		{DeviceID: "unrelated-guest", SlotID: "unrelated-guest", PublicKey: other.DevicePublicKey, SlotToken: "other-token", Kind: "pwa"},
	} {
		if err := f.store.UpsertDevice(d); err != nil {
			t.Fatal(err)
		}
		c, _ := f.manager.memberClient()
		if err := c.ImportSlot(context.Background(), d.SlotID, SlotTokenHash(d.SlotToken)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.manager.Revoke(context.Background(), cert.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	slotAbsent(t, f, reply.SlotID)
	slotAbsent(t, f, "same-device-guest")
	if _, ok := f.store.Device("unrelated-guest"); !ok {
		t.Fatal("unrelated guest deleted")
	}
	if !relaySlotExists(t, f, "unrelated-guest") {
		t.Fatal("unrelated guest relay slot deleted")
	}
}

func TestAccountSlotsInactiveCascadeAndRecertifyFreshGrant(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	issuer, _ := slotDeviceCert(t, f, 72, true, "", nil)
	issuerID, _ := account.RecordID(issuer.Record)
	issuerKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{73}, 32))
	child, private := slotDeviceCert(t, f, 75, true, "cert:"+issuerID, issuerKey)
	slotSync(t, f.manager)
	oldGrant, oldReply := openDeviceGrant(t, f, child, private)
	// An inactive key alone must not invalidate the directly paired guest slot.
	guest := PairedDevice{DeviceID: "inactive-guest", SlotID: "inactive-guest", Kind: "pwa", PublicKey: mustSlotPublic(t, child), SlotToken: "guest-token"}
	if err := f.store.UpsertDevice(guest); err != nil {
		t.Fatal(err)
	}
	c, _ := f.manager.memberClient()
	if err := c.ImportSlot(context.Background(), guest.SlotID, SlotTokenHash(guest.SlotToken)); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Revoke(context.Background(), issuer.Cert.Ed25519Pub, "compromised", 1); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	slotAbsent(t, f, oldReply.SlotID)
	if _, ok := f.store.Device(guest.DeviceID); !ok {
		t.Fatal("inactive key removed host-scoped guest")
	}
	status, err := f.manager.Recertify(context.Background(), child.Cert.Ed25519Pub)
	if err != nil || status.LastError != "" {
		t.Fatalf("recertify=%v last_error=%s", err, status.LastError)
	}
	newGrant, newReply := openDeviceGrant(t, f, child, private)
	if oldGrant.GrantID == newGrant.GrantID || oldReply.SlotToken == newReply.SlotToken {
		t.Fatal("recertify reused old grant credentials")
	}
	sub, _ := f.manager.roster.Subject(child.Cert.Ed25519Pub)
	if !sub.Active || !sub.Approver {
		t.Fatal("recertify lost copied approver authority")
	}
	entries := f.manager.roster.Entries(0)
	latest := entries[len(entries)-1].Cert
	want := *child.Cert
	want.Issuer = "cert:" + ownAccountCert(f.manager.roster, accountPublic(f.store.accountState().ApproverPrivate))
	if latest == nil || !reflect.DeepEqual(*latest, want) {
		t.Fatal("recertify changed copied certificate fields")
	}
	slotConnect(t, f, newReply)
}
func mustSlotPublic(t *testing.T, cert account.SignedRecord) []byte {
	t.Helper()
	key, err := base64.RawURLEncoding.DecodeString(cert.Cert.X25519Pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAccountSlotsInterruptedGrantReissuesAfterReopen(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	f := newAccountPairFixture(t, func(next http.Handler, store *BridgeStore) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Store calls inside a relay request also prove no store lock spans network I/O.
			_ = store.ListDevices()
			if r.URL.Path == "/v1/account/grants" && fail.Load() {
				http.Error(w, `{"error":"store_error"}`, 500)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	cert, private := slotDeviceCert(t, f, 81, false, "", nil)
	if err := f.manager.Sync(context.Background()); accountErrorCode(err) != "store_error" || f.manager.Status().LastError != "store_error" {
		t.Fatalf("interrupted grant=%v", err)
	}
	slot := account.AccountSlotID(mustSlotEd(t, cert))
	old, ok := f.store.Device(slot)
	g, has := f.store.slotGrant(slot)
	if !ok || !has || g.Posted {
		t.Fatal("interrupted import did not retain posted=false")
	}
	if !relaySlotExists(t, f, slot) {
		t.Fatal("failure did not occur after import")
	}
	// Resolve the actual fixture's bridge-store path before closing its held handle.
	var path string
	if err := f.store.conn.QueryRowContext(context.Background(), "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, filepath.Clean(path), BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	f.store = reopened
	f.manager = accountTestManager(t, reopened, nil)
	recovered, ok := reopened.slotGrant(slot)
	if !ok || recovered != g {
		t.Fatal("pending grant recovery mismatch")
	}
	fail.Store(false)
	slotSync(t, f.manager)
	fresh, reply := openDeviceGrant(t, f, cert, private)
	if fresh.GrantID == g.GrantID || reply.SlotToken == old.SlotToken {
		t.Fatal("restart did not issue fresh credentials")
	}
	slotConnect(t, f, reply)
}

func mustSlotEd(t *testing.T, cert account.SignedRecord) []byte {
	t.Helper()
	key, err := base64.RawURLEncoding.DecodeString(cert.Cert.Ed25519Pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
func TestAccountSlotsPairingAndAbsentSubjectUntouched(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	result := f.create(t)
	client, extra, _ := accountPairClient(t, 84)
	blob := f.redeem(t, result, client, &extra)
	paired, err := f.pairing.Approve(context.Background(), result.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	unknown, _, _ := accountPairClient(t, 87)
	absent := PairedDevice{DeviceID: "acct-absent", SlotID: "acct-absent", Kind: "pwa", PublicKey: unknown.DevicePublicKey, SlotToken: "pending-pair-token"}
	if err = f.store.UpsertDevice(absent); err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.Device(paired.DeviceID)
	slotSync(t, f.manager)
	after, _ := f.store.Device(paired.DeviceID)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("pairing-created account slot was reissued")
	}
	state, err := f.data.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Grants) != 0 {
		t.Fatal("pairing-created slot was granted twice")
	}
	if _, ok := f.store.slotGrant(paired.SlotID); ok {
		t.Fatal("pairing-created slot got a grant row")
	}
	if _, ok := f.store.Device(absent.DeviceID); !ok {
		t.Fatal("absent subject was touched")
	}
}

func TestAccountSlotsKeyRotationPreservesMetadata(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, _ := slotDeviceCert(t, f, 90, false, "", nil)
	slotSync(t, f.manager)
	slot := account.AccountSlotID(mustSlotEd(t, cert))
	old, _ := f.store.Device(slot)
	old.Kind = "desktop"
	old.Push = &DevicePushRecord{Endpoint: "https://push.invalid/test", P256DH: "key", Auth: "auth"}
	old.LastSeenAt = old.PairedAt
	if err := f.store.UpsertDevice(old); err != nil {
		t.Fatal(err)
	}
	replacement, _, _ := accountPairClient(t, 93)
	rotated := *cert.Cert
	rotated.X25519Pub = base64.RawURLEncoding.EncodeToString(replacement.DevicePublicKey)
	rotated.Label = "new label"
	signed, err := account.Sign(f.store.accountState().ApproverPrivate, account.Record{Cert: &rotated})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := f.manager.memberClient()
	if _, err = c.Cert(context.Background(), signed); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	fresh, _ := f.store.Device(slot)
	if fresh.SlotToken == old.SlotToken || !bytes.Equal(fresh.PublicKey, replacement.DevicePublicKey) || fresh.Label != rotated.Label {
		t.Fatal("newest valid key was not granted fresh credentials")
	}
	if fresh.Kind != old.Kind || !reflect.DeepEqual(fresh.Push, old.Push) || fresh.PairedAt != old.PairedAt || fresh.LastSeenAt != old.LastSeenAt {
		t.Fatal("grant rotation discarded device metadata")
	}
}

func TestAccountSlotsConcurrentSyncSerializesIssuance(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, private := slotDeviceCert(t, f, 96, false, "", nil)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- f.manager.Sync(context.Background()) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _ = openDeviceGrant(t, f, cert, private)
	before := f.store.Counters()
	slotSync(t, f.manager)
	if f.store.Counters() != before {
		t.Fatal("concurrent sync left unstable slot state")
	}
}

func TestAccountSlotGrantTransactionFailureDoesNotPublish(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, _ := slotDeviceCert(t, f, 99, false, "", nil)
	// Abort only the grant insertion. The preceding device insertion must roll back.
	if _, err := f.store.conn.ExecContext(context.Background(), `CREATE TRIGGER fail_grant BEFORE INSERT ON bridge_slot_grants BEGIN SELECT RAISE(ABORT,'grant failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Sync(context.Background()); err == nil {
		t.Fatal("failed transaction accepted")
	}
	slot := account.AccountSlotID(mustSlotEd(t, cert))
	if _, ok := f.store.Device(slot); ok {
		t.Fatal("failed transaction published device")
	}
	var count int
	if err := f.store.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bridge_devices WHERE slot_id=?", slot).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed transaction retained device row")
	}
}

func TestAccountRecertifyRefusals(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	cert, _ := slotDeviceCert(t, f, 102, false, "", nil)
	slotSync(t, f.manager)
	for _, tc := range []struct{ key, code string }{
		{cert.Cert.Ed25519Pub, "subject_active"},
		{base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{200}, 32)), "unknown_subject"},
	} {
		status, err := f.manager.Recertify(context.Background(), tc.key)
		var protocol *account.Error
		if !errors.As(err, &protocol) || protocol.Code != tc.code || status.LastError != tc.code {
			t.Fatalf("refusal=%v last_error=%s", err, status.LastError)
		}
	}
	if err := f.manager.Revoke(context.Background(), cert.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	status, err := f.manager.Recertify(context.Background(), cert.Cert.Ed25519Pub)
	if accountErrorCode(err) != "revoked_subject" || status.LastError != "revoked_subject" {
		t.Fatal("revoked key re-certified")
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), "token_hash") || strings.Contains(string(raw), f.store.ServeConfig().HostToken) {
		t.Fatal("recertify status leaked credentials")
	}
}

func relaySlotExists(t *testing.T, f *accountPairFixture, slot string) bool {
	t.Helper()
	rows, err := f.data.Slots(f.store.HostIdentity().HostID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.SlotID == slot {
			return true
		}
	}
	return false
}
func TestAccountRecertifyNonApproverRefusal(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	issuer, _ := slotDeviceCert(t, f, 105, true, "", nil)
	issuerID, _ := account.RecordID(issuer.Record)
	child, _ := slotDeviceCert(t, f, 108, false, "cert:"+issuerID, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{106}, 32)))
	if err := f.manager.Revoke(context.Background(), issuer.Cert.Ed25519Pub, "compromised", 1); err != nil {
		t.Fatal(err)
	}
	b := accountTestManager(t, testBridgeStore(t), nil)
	if err := b.Enroll(context.Background(), f.server.URL, "nonapprover"); err != nil {
		t.Fatal(err)
	}
	no := false
	accountTestApprove(t, f.manager, b, &no)
	slotSync(t, b)
	status, err := b.Recertify(context.Background(), child.Cert.Ed25519Pub)
	var protocol *account.Error
	if !errors.As(err, &protocol) || protocol.Code != "not_approver" || status.LastError != "not_approver" {
		t.Fatalf("nonapprover recertify=%v status=%s", err, status.LastError)
	}
}

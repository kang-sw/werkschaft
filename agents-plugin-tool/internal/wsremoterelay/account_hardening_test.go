package wsremoterelay

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func accountKey(n byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, 32))
}
func accountPub(k ed25519.PrivateKey) string {
	return base64.RawURLEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}
func accountCert(t *testing.T, root, subject, signer ed25519.PrivateKey, kind, id, token, issuer string) account.SignedRecord {
	t.Helper()
	if kind == "device" {
		id = account.DeviceID(subject.Public().(ed25519.PublicKey))
		token = ""
	} else {
		token = tokenHash(token)
	}
	signed, err := account.Sign(signer, account.Record{Cert: &account.Cert{AccountID: account.AccountID(root.Public().(ed25519.PublicKey)), Kind: kind, SubjectID: id, Label: id, X25519Pub: accountPub(subject), Ed25519Pub: accountPub(subject), Approver: true, TokenHash: token, Issuer: issuer}})
	if err != nil {
		t.Fatal(err)
	}
	return signed
}
func accountHTTPTest(t *testing.T, s *Server, method, path, token string, body any, headers account.RequestHeaders) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-WS-Device", headers.Device)
	req.Header.Set("X-WS-Timestamp", headers.Timestamp)
	req.Header.Set("X-WS-Nonce", headers.Nonce)
	req.Header.Set("X-WS-Signature", headers.Signature)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}
func accountStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP want %d got %d: %s", want, w.Code, w.Body.String())
	}
}
func bootstrapTestAccount(t *testing.T, s *Server, root, host ed25519.PrivateKey) account.SignedRecord {
	t.Helper()
	signed := accountCert(t, root, host, root, "host", "hostaaaa", "token-a", "root:"+accountPub(root))
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/bootstrap", "bootstrap", map[string]any{"root_pub": accountPub(root), "host_cert": signed}, account.RequestHeaders{}), 201)
	return signed
}
func newAccountTestServer(t *testing.T, store Store, clock *fakeClock) *Server {
	t.Helper()
	s, err := NewServer(Config{AccountBootstrapToken: "bootstrap", Store: store, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestAccountSQLiteAppendAndEffectsCommitTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sqlite")
	store, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{at: time.Unix(1800000000, 0)}
	s := newAccountTestServer(t, store, clock)
	root, host, device := accountKey(1), accountKey(2), accountKey(3)
	bootstrapTestAccount(t, s, root, host)
	dcert := accountCert(t, root, device, root, "device", "", "", "root:"+accountPub(root))
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/certs", "", dcert, account.RequestHeaders{}), 201)
	slot := account.AccountSlotID(device.Public().(ed25519.PublicKey))
	for _, h := range []string{"hostaaaa", "legacyhost"} {
		if err = store.SaveSlot(h, Slot{slot, tokenHash("slot-secret")}); err != nil {
			t.Fatal(err)
		}
		if err = store.SaveSlot(h, Slot{"guest", tokenHash("guest")}); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []Direction{ToHost, ToDevice} {
			if _, _, err = store.Append(h, slot, dir, "queued", "YQ", clock.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
	grant := SlotGrant{GrantID: "grant", HostID: "hostaaaa", DeviceID: dcert.Cert.SubjectID, SlotID: slot, Nonce: base64.RawURLEncoding.EncodeToString(make([]byte, 16)), Sealed: "YQ"}
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/grants", "token-a", grant, account.RequestHeaders{}), 201)
	rev, err := account.Sign(root, account.Record{Revocation: &account.Revocation{AccountID: dcert.Cert.AccountID, SubjectEd25519Pub: accountPub(device), Mode: "retire", SinceHash: account.ZeroHash, Issuer: "root:" + accountPub(root)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/revocations", "", rev, account.RequestHeaders{}), 500)
	if s.account.roster.Head().Seq != 2 || len(s.account.grants) != 1 {
		t.Fatal("failed append published directory effects")
	}
	for _, h := range []string{"hostaaaa", "legacyhost"} {
		slots, err := store.Slots(h)
		if err != nil || len(slots) != 2 {
			t.Fatalf("failed append purged slots: %v %v", slots, err)
		}
	}
	if _, err = store.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/revocations", "", rev, account.RequestHeaders{}), 201)
	for _, h := range []string{"hostaaaa", "legacyhost"} {
		slots, err := store.Slots(h)
		if err != nil || len(slots) != 1 || slots[0].SlotID != "guest" {
			t.Fatalf("account revoke slots: %v %v", slots, err)
		}
		for _, dir := range []Direction{ToHost, ToDevice} {
			rows, head, _, err := store.Queue(h, slot, dir, 0, clock.Now())
			if err != nil || len(rows) != 0 || head != 1 {
				t.Fatalf("purge lost queue watermark: %v %d %v", rows, head, err)
			}
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	next := newAccountTestServer(t, reopened, clock)
	if next.account.roster.Head().Seq != 3 || len(next.account.grants) != 0 {
		t.Fatal("recovery lost roster or resurrected grants")
	}
	if sub, ok := next.account.roster.Subject(accountPub(device)); !ok || sub.Active || !sub.Revoked {
		t.Fatal("recovery resurrected device")
	}
}

func TestAccountSignedReadCommitFailureConcurrencyAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sqlite")
	store, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{at: time.Unix(1800000000, 0)}
	s := newAccountTestServer(t, store, clock)
	root, host, device := accountKey(11), accountKey(12), accountKey(13)
	bootstrapTestAccount(t, s, root, host)
	cert := accountCert(t, root, device, root, "device", "", "", "root:"+accountPub(root))
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/certs", "", cert, account.RequestHeaders{}), 201)
	headers, err := account.SignRequest(device, "GET", "/v1/account/roster", tokenHash(""), clock.Now().Unix(), "unique-nonce-00001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	accountStatus(t, accountHTTPTest(t, s, "GET", "/v1/account/roster", "", nil, headers), 500)
	if len(s.account.nonces) != 0 {
		t.Fatal("failed nonce commit published")
	}
	// An accepted record repost performs zero SQL writes even on a read-only DB.
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/certs", "", cert, account.RequestHeaders{}), 200)
	if _, err = store.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	const workers = 16
	start, done := make(chan struct{}), make(chan struct{})
	statuses := make(chan int, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses <- accountHTTPTest(t, s, "GET", "/v1/account/roster", "", nil, headers).Code
		}()
	}
	close(start)
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "concurrent nonce admission joined", done)
	close(statuses)
	accepted, replayed := 0, 0
	for status := range statuses {
		switch status {
		case 200:
			accepted++
		case 401:
			replayed++
		default:
			t.Fatalf("unexpected status %d", status)
		}
	}
	if accepted != 1 || replayed != workers-1 {
		t.Fatalf("nonce admission accepted=%d replayed=%d", accepted, replayed)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	next := newAccountTestServer(t, reopened, clock)
	accountStatus(t, accountHTTPTest(t, next, "GET", "/v1/account/roster", "", nil, headers), 401)
	clock.Advance(300)
	headers, err = account.SignRequest(device, "GET", "/v1/account/roster", tokenHash(""), clock.Now().Unix(), headers.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	accountStatus(t, accountHTTPTest(t, next, "GET", "/v1/account/roster", "", nil, headers), 200)
	if len(next.account.nonces) != 1 {
		t.Fatal("expired nonce was not replaced")
	}
}

func TestAccountBucketsConsumeEveryAttemptAndRefill(t *testing.T) {
	for _, route := range []string{"bootstrap", "enroll"} {
		t.Run(route, func(t *testing.T) {
			clock := &fakeClock{at: time.Unix(1800000000, 0)}
			s := newAccountTestServer(t, NewMemoryStore(), clock)
			for i := 0; i < 10; i++ {
				w := accountHTTPTest(t, s, "POST", "/v1/account/"+route, "wrong", nil, account.RequestHeaders{})
				want := 401
				if route == "enroll" {
					want = 409
				}
				accountStatus(t, w, want)
			}
			accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/"+route, "wrong", nil, account.RequestHeaders{}), 429)
			clock.Advance(6)
			want := 401
			if route == "enroll" {
				want = 409
			}
			accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/"+route, "wrong", nil, account.RequestHeaders{}), want)
		})
	}
}
func TestDirectorySnapshotsAreCopies(t *testing.T) {
	s := newAccountTestServer(t, NewMemoryStore(), &fakeClock{at: time.Unix(1800000000, 0)})
	bootstrapTestAccount(t, s, accountKey(21), accountKey(22))
	state, err := s.store.Directory()
	if err != nil {
		t.Fatal(err)
	}
	state.Entries[0].Cert.Label = "mutated"
	again, err := s.store.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if again.Entries[0].Cert.Label == "mutated" {
		t.Fatal("directory snapshot aliases cached record")
	}
	if _, err := NewServer(Config{Store: s.store}); err == nil {
		t.Fatal("missing secrets accepted")
	}
}

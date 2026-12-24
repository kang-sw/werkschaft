package wsremote

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAccountPairingInterruptedExpiryReconcilesAfterRestart(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newAccountPairFixture(t, func(next http.Handler, _ *BridgeStore) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/pair/approve") {
				close(entered)
				<-release
				http.Error(w, `{"error":"interrupted"}`, http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	// Join the approval before fixture stores/server cleanup, even on failure.
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "approval exit", done) })
	result := f.create(t)
	client, extra, private := accountPairClient(t, 0xb1)
	blob := f.redeem(t, result, client, &extra)
	var approveErr error
	go func() {
		_, approveErr = f.pairing.Approve(context.Background(), result.PairingCode, blob)
		close(done)
	}()
	wstestutil.WaitSignal(t, "PairApprove entered after certificate commit", entered)
	slot := account.AccountSlotID(extra.DeviceEd25519Pub)
	staged, ok := f.store.Device(slot)
	if !ok || relaySlotExists(t, f, slot) {
		t.Fatal("expected staged local device without relay slot")
	}
	// Sync races with the blocked approval. A live pairing must retain its token.
	slotSync(t, f.manager)
	current, _ := f.store.Device(slot)
	if current.SlotToken != staged.SlotToken {
		t.Fatal("live pairing credentials rotated")
	}
	if _, ok := f.store.slotGrant(slot); ok {
		t.Fatal("live pairing received grant")
	}
	unblock()
	wstestutil.WaitSignal(t, "interrupted approval returned", done)
	if approveErr == nil {
		t.Fatal("interrupted approval succeeded")
	}
	// Expire protocol state directly rather than waiting for wall-clock TTL.
	host := f.store.HostIdentity().HostID
	pair, ok, err := f.data.Pair(host, result.PairingCode)
	if err != nil || !ok {
		t.Fatalf("pair lookup: %v", err)
	}
	pair.ExpiresAt = time.Now().Add(-time.Hour)
	if err = f.data.SavePair(host, pair); err != nil {
		t.Fatal(err)
	}
	var seq int
	var name, filename string
	if err = f.store.conn.QueryRowContext(context.Background(), "PRAGMA database_list").Scan(&seq, &name, &filename); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, filename, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	f.store = reopened
	f.manager = accountTestManager(t, reopened, nil)
	f.pairing = NewPairingManager(reopened, f.relay)
	f.pairing.account = f.manager
	if err = f.pairing.RecoverPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := reopened.Counters()
	slotSync(t, f.manager)
	g := slotGrant(t, f, account.DeviceID(extra.DeviceEd25519Pub))
	h := reopened.HostIdentity()
	reply, err := OpenSlotGrant(private, h.PublicKey, h.HostID, g.GrantID, g.Nonce, g.Sealed)
	if err != nil {
		t.Fatal(err)
	}
	current, _ = reopened.Device(slot)
	if reply.SlotToken != current.SlotToken || reply.SlotID != slot || !relaySlotExists(t, f, slot) {
		t.Fatal("recovered grant credentials mismatch")
	}
	conn := slotConnect(t, f, reply)
	_ = conn.Close()
	after := reopened.Counters()
	if after.SQLReads != before.SQLReads || after.FileOpens != before.FileOpens {
		t.Fatal("reconciliation read disk")
	}
	slotSync(t, f.manager)
	if reopened.Counters() != after {
		t.Fatal("completed reconciliation wrote again")
	}
}

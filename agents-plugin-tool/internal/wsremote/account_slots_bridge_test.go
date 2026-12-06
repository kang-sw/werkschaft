package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAccountSlotsMemberStartAndBridgeCleanup(t *testing.T) {
	var rejectRoster atomic.Bool
	f := newAccountPairFixture(t, func(next http.Handler, _ *BridgeStore) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rejectRoster.Load() && r.URL.Path == "/v1/account/roster" {
				w.WriteHeader(500)
				_, _ = w.Write([]byte(`{"error":"store_error"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	cert, private := slotDeviceCert(t, f, 112, false, "", nil)
	// Persist the verified roster without reconciling, as a restart at that
	// boundary would. Startup must reconcile it even when roster GET then fails.
	if err := f.manager.syncRosterLocked(context.Background()); err != nil {
		t.Fatal(err)
	}
	rejectRoster.Store(true)
	g := newBridgeTestFixture(t, false)
	sleeping := make(chan struct{}, 1)
	g.opts.Store = f.store
	g.opts.HTTPClient = f.server.Client()
	g.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case sleeping <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	g.start()
	f.manager = g.bridge.Account()
	wstestutil.WaitSignal(t, "member startup reconciled and attempted sync", sleeping)
	_, reply := openDeviceGrant(t, f, cert, private)
	if f.manager.Status().LastError != "store_error" {
		t.Fatal("startup sync failure not published")
	}
	rejectRoster.Store(false)
	// A newly granted device uses the normal online event and encrypted snapshot.
	g.mock.frames <- TransportEvent{Kind: TransportEventDeviceOnline, SlotID: reply.SlotID}
	wstestutil.Wait(t, "account device online", func() (bool, string) {
		rows := g.bridge.ListDevices()
		return len(rows) == 1 && rows[0].Online, fmt.Sprintf("devices=%d", len(rows))
	})
	var sent []TransportEnvelope
	if err := g.bridge.call(context.Background(), func() error { sent = g.mock.take(); return nil }); err != nil {
		t.Fatal(err)
	}
	keys, err := DeriveDirectionalKeys(private, f.store.HostIdentity().PublicKey, reply.HostID, reply.SlotID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := false
	for _, envelope := range sent {
		if envelope.SlotID != reply.SlotID {
			continue
		}
		raw, err := OpenEnvelope(keys.H2D, reply.HostID, reply.SlotID, DirectionH2D, envelope.EnvelopeID, envelope.Ciphertext)
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			Type string `json:"type"`
		}
		if err = json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		snapshot = snapshot || v.Type == "directory_snapshot"
	}
	if !snapshot {
		t.Fatal("account device did not receive the pairing snapshot flow")
	}

	admitted, err := g.mailbox.AdmitInbound(context.Background(), InboundRequest{
		ClientID: reply.SlotID, ConvID: "conversation", EventID: "incoming", SessionReplyID: "session", ConvKind: DirectMessage, Content: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := g.mailbox.ListPendingOutbox(reply.SlotID, 0)
	if err != nil || len(rows) == 0 {
		t.Fatal("missing pending receipt fixture")
	}
	if err = g.bridge.call(context.Background(), func() error {
		for _, row := range rows {
			g.bridge.retries[row.Seq] = bridgeRetry{}
			g.bridge.pushed[row.Seq] = true
		}
		g.bridge.flights["account-flight"] = bridgeFlight{slotID: reply.SlotID, row: rows[0]}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.manager.Revoke(context.Background(), cert.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	slotAbsent(t, f, reply.SlotID)
	if _, err = g.mailbox.ValidatePeer("session", admitted.Handle); err == nil {
		t.Fatal("account revocation retained mailbox authority")
	}
	rows, err = g.mailbox.ListPendingOutbox(reply.SlotID, 0)
	if err != nil || len(rows) != 0 {
		t.Fatal("account revocation retained pending outbox")
	}
	if g.bridge.isOnline(reply.SlotID) {
		t.Fatal("account revocation retained online map")
	}
	if err = g.bridge.call(context.Background(), func() error {
		if len(g.bridge.flights) != 0 || len(g.bridge.retries) != 0 || len(g.bridge.pushed) != 0 {
			return fmt.Errorf("account revocation retained send state")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

package wsremote

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func quietMeshEngine(t *testing.T, f *meshEngineFixture) {
	t.Helper()
	if err := f.bridge.Mesh().call(context.Background(), func(context.Context) error {
		e := f.bridge.Mesh()
		e.disconnect()
		e.nextRetry = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func restartMeshEngine(t *testing.T, f *meshEngineFixture, reopen bool) {
	t.Helper()
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if reopen {
		opts := f.mailbox.opts
		if err := f.mailbox.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.store.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		f.mailbox, err = Open(f.dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		f.store, err = openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now})
		if err != nil {
			t.Fatal(err)
		}
		f.opts.Store = f.store
		f.opts.Mailbox = f.mailbox
	}
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "restarted mesh connected", func() (bool, string) {
		s := f.bridge.Mesh().Status()
		return s.Available && s.ConnectionState == ConnConnected, fmt.Sprintf("%+v", s)
	})
}
func meshEnginePendingFrame(t *testing.T, a, b *meshEngineFixture, text string) meshFrame {
	t.Helper()
	h := meshHandle("session", b.store.HostIdentity().HostID, "session")
	if err := a.mailbox.SendReply("session", h, text); err != nil {
		t.Fatal(err)
	}
	rows := meshRows(t, a.mailbox)
	if len(rows) != 1 || rows[0].Kind != "mail" {
		t.Fatalf("sender rows: %+v", rows)
	}
	local, peer := a.store.HostIdentity(), b.store.HostIdentity()
	key, err := DeriveMeshKey(local.PrivateKey, peer.PublicKey, a.store.accountState().AccountID, local.HostID, peer.HostID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := RandomEnvelopeID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := SealMesh(key, a.store.accountState().AccountID, local.HostID, peer.HostID, id, rows[0].PayloadJSON)
	if err != nil {
		t.Fatal(err)
	}
	env, _, err := a.relayStore.MeshAppend(peer.HostID, local.HostID, id, wire, a.now())
	if err != nil {
		t.Fatal(err)
	}
	return meshFrame{Type: "envelope", SrcHost: local.HostID, EnvelopeID: id, Ciphertext: wire, Seq: env.Seq}
}

func TestMeshEnginePauseLinearizesWithBlockedSend(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	// Quiesce the actor before isolating its transition: its ordinary refresh
	// also takes Store.mu and would wait at an earlier boundary than the one
	// under test. This fresh engine owns the same real, bound stores.
	if err := a.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.bridge, err = NewBridge(a.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.bridge.Mesh().refresh(); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	e := a.bridge.Mesh()
	var block sync.Once
	a.mailbox.SetMeshContext(MeshContext{HostID: a.store.HostIdentity().HostID, SessionLabel: e.sessionLabel, OnTrip: e.onTrip, PauseGeneration: func() int64 {
		gen := int64(e.gate.Load().pauseSeq)
		block.Do(func() { close(entered); <-release })
		return gen
	}})
	sent := make(chan error, 1)
	go func() { sent <- a.mailbox.SendReply("session", meshEngineAddress(t, a, b), "racing pause") }()
	wstestutil.WaitSignal(t, "send captured old generation under Store.mu", entered)
	paused := make(chan error, 1)
	accountState := a.store.accountState()
	record, err := account.SignMeshPause(accountState.ApproverPrivate, account.MeshPause{AccountID: accountState.AccountID, PauseSeq: 1, Paused: true, Issuer: "cert:" + accountState.OwnCertID})
	if err != nil {
		t.Fatal(err)
	}
	go func() { paused <- e.applyPause(context.Background(), record) }()
	wstestutil.Wait(t, "pause gate closed before blocked send commits", func() (bool, string) {
		s := e.gate.Load()
		return s.paused && s.pauseSeq == 1, fmt.Sprintf("paused=%v generation=%d", s.paused, s.pauseSeq)
	})
	once.Do(func() { close(release) })
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	for _, ch := range []<-chan error{sent, paused} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatal(err)
			}
		case <-timer.C:
			t.Fatal("pause/send did not join")
		}
	}
	if rows := meshRows(t, a.mailbox); len(rows) != 0 {
		t.Fatalf("old-generation row survived: %+v", rows)
	}
	n := a.notices.matching("session", "1 outgoing mesh message(s) not yet confirmed were discarded by mesh pause")
	if len(n) != 1 {
		t.Fatalf("discard notices: %v", n)
	}
}

func TestMeshEngineLostAcceptedOfflineAcrossPauseResume(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	meshEnginePendingFrame(t, a, b, "must never resume") // relay has it, sender lacks accepted
	if err := a.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.bridge.Mesh().SetPaused(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.bridge.Mesh().SetPaused(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	restartMeshEngine(t, a, true)
	wstestutil.Wait(t, "sender applied missed pause transitions", func() (bool, string) { s := a.bridge.Mesh().Status(); return s.PauseSeq == 2, fmt.Sprintf("%+v", s) })
	meshEngineSettled(t, a)
	if n := a.notices.matching("session", "1 outgoing mesh message(s) not yet confirmed were discarded by mesh pause"); len(n) != 1 {
		t.Fatal(n)
	}
	restartMeshEngine(t, b, true)
	if err := a.mailbox.SendReply("session", meshHandle("session", b.store.HostIdentity().HostID, "session"), "new traffic"); err != nil {
		t.Fatal(err)
	}
	d := meshEngineDelivered(t, b)
	if !strings.HasSuffix(d.Envelope.Content, "new traffic") {
		t.Fatalf("old traffic resumed: %+v", d)
	}
	meshEngineSettled(t, a)
}

func TestMeshEngineCrashReceiptCursorAndAckBoundaries(t *testing.T) {
	for _, point := range []string{"before-receipt", "after-receipt", "before-ack", "after-ack"} {
		t.Run(point, func(t *testing.T) {
			a, b := newMeshEnginePair(t)
			quietMeshEngine(t, a)
			quietMeshEngine(t, b)
			frame := meshEnginePendingFrame(t, a, b, "crash-safe delivery")
			if point == "before-receipt" {
				meshSQL(t, b.mailbox, "CREATE TRIGGER engine_receipt_fault BEFORE INSERT ON remote_mesh_outbox BEGIN SELECT RAISE(ABORT,'crash before receipt'); END")
			}
			err := b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error { return b.bridge.Mesh().inbound(ctx, frame) })
			if point == "before-receipt" {
				if err == nil {
					t.Fatal("receipt commit unexpectedly succeeded")
				}
				meshSQL(t, b.mailbox, "DROP TRIGGER engine_receipt_fault")
			} else if err != nil {
				t.Fatal(err)
			}
			meshEngineDelivered(t, b)
			if point == "before-ack" || point == "after-ack" {
				if err = b.store.AdvanceMeshCursor(frame.SrcHost, frame.Seq); err != nil {
					t.Fatal(err)
				}
			}
			if point == "after-ack" {
				if err = b.relayStore.MeshAck(b.store.HostIdentity().HostID, frame.SrcHost, frame.Seq); err != nil {
					t.Fatal(err)
				}
			}
			restartMeshEngine(t, b, true)
			restartMeshEngine(t, a, true)
			meshEngineSettled(t, a)
			meshEngineSettled(t, b)
			if got := len(b.mailbox.CompletedDeliveries()); got != 1 {
				t.Fatalf("durable deliveries=%d", got)
			}
			select {
			case d := <-b.deliveries:
				t.Fatalf("duplicate delivered after crash: %+v", d)
			default:
			}
			b.mailbox.mu.Lock()
			for _, r := range b.mailbox.mesh.admissions {
				if r.Status != "delivered" {
					t.Errorf("outcome=%+v", r)
				}
			}
			b.mailbox.mu.Unlock()
			if n := len(b.bridge.Mesh().Status().Breakers); n != 0 {
				t.Fatalf("replay opened %d breakers", n)
			}
			// Re-enqueue the same logical mail three times under fresh transport IDs.
			// Each replay is durable and never becomes a loop observation.
			if err = b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
				for i := 0; i < 4; i++ {
					if err := b.bridge.Mesh().inbound(ctx, frame); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if n := len(b.bridge.Mesh().Status().Breakers); n != 0 {
				t.Fatalf("logical replays opened %d breakers", n)
			}
		})
	}
}

func TestMeshEngineManualClaimConsumedSurvivesRestart(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	b.mailbox.mu.Lock()
	b.mailbox.opts.Classify = func(string) SessionClass { return ManualPoll }
	b.mailbox.mu.Unlock()
	frame := meshEnginePendingFrame(t, a, b, "manual claim")
	if err := b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error { return b.bridge.Mesh().inbound(ctx, frame) }); err != nil {
		t.Fatal(err)
	}
	d := meshEngineDelivered(t, b)
	delivered := meshRows(t, b.mailbox)
	if len(delivered) != 1 {
		t.Fatal(delivered)
	}
	if err := a.mailbox.MeshAccepted(meshRows(t, a.mailbox)[0].Seq); err != nil {
		t.Fatal(err)
	}
	r := meshPayload(t, delivered[0]).Receipt
	if row, err := a.mailbox.MeshReceipt(b.store.HostIdentity().HostID, r.MailID, r.Status, r.Reason); err != nil || row == nil {
		t.Fatalf("delivered=%+v %v", row, err)
	}
	if err := b.mailbox.MeshAccepted(delivered[0].Seq); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := b.mailbox.Claimed("session", []wsmailbox.Envelope{d.Envelope}); err != nil {
			t.Fatal(err)
		}
	}
	rows := meshRows(t, b.mailbox)
	if len(rows) != 1 || meshPayload(t, rows[0]).Receipt.Status != "consumed" {
		t.Fatal(rows)
	}
	restartMeshEngine(t, b, true)
	restartMeshEngine(t, a, true)
	meshEngineSettled(t, b)
	meshEngineSettled(t, a)
	assertMeshTablesIsolated(t, b.mailbox)
	if err := b.mailbox.Claimed("session", []wsmailbox.Envelope{d.Envelope}); err != nil {
		t.Fatal(err)
	}
	if n := len(meshRows(t, b.mailbox)); n != 0 {
		t.Fatalf("repeat claim queued %d receipts", n)
	}
}

func TestMeshEngineBindingEpochCrashCleanupAndStaleWrites(t *testing.T) {
	for _, replace := range []string{"leave-rejoin", "relay", "account"} {
		t.Run(replace, func(t *testing.T) {
			a, b := newMeshEnginePair(t)
			quietMeshEngine(t, a)
			quietMeshEngine(t, b)
			meshEnginePendingFrame(t, a, b, "old binding")
			oldBinding := a.store.meshBinding()
			oldAccount := a.store.accountState()
			if err := a.store.AdvanceMeshCursor(b.store.HostIdentity().HostID, 999); err != nil {
				t.Fatal(err)
			}
			pause, err := account.SignMeshPause(oldAccount.ApproverPrivate, account.MeshPause{AccountID: oldAccount.AccountID, PauseSeq: 999, Paused: true, Issuer: "cert:" + oldAccount.OwnCertID})
			if err != nil {
				t.Fatal(err)
			}
			if err = a.store.SetHeldMeshPause(oldAccount.AccountID, pause); err != nil {
				t.Fatal(err)
			}
			if err = a.bridge.Close(); err != nil {
				t.Fatal(err)
			} // crash after next account commit, before engine cleanup
			next := oldAccount
			switch replace {
			case "leave-rejoin":
				if err = a.store.saveAccount(accountStored{State: "none"}, nil); err != nil {
					t.Fatal(err)
				}
			case "relay":
				// A different URL of the same authenticated relay reuses every ID.
				alias := httptest.NewServer(a.server.Config.Handler)
				t.Cleanup(alias.Close)
				next.RelayURL = alias.URL
			case "account":
				if err = a.store.saveAccount(accountStored{State: "none"}, nil); err != nil {
					t.Fatal(err)
				}
				server := accountTestRelay(t, "", nil)
				manager := accountTestManager(t, a.store, nil)
				if err = manager.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "replacement"); err != nil {
					t.Fatal(err)
				}
				next = a.store.accountState()
			}
			cfg := a.store.ServeConfig()
			cfg.RelayURL = next.RelayURL
			if err = a.store.saveAccount(next, &cfg); err != nil {
				t.Fatal(err)
			}
			if a.store.meshBinding().Epoch <= oldBinding.Epoch {
				t.Fatal("binding epoch did not advance")
			}
			if a.store.MeshEnabled() != true || len(a.store.MeshCursors()) != 0 || len(a.store.MeshPeerDirectories()) != 0 {
				t.Fatal("account transaction retained old mesh state or lost preference")
			}
			if _, ok := a.store.HeldMeshPause(next.AccountID); ok {
				t.Fatal("old pause survived new binding")
			}
			for _, err := range []error{
				a.store.advanceMeshCursor(b.store.HostIdentity().HostID, 1000, &oldBinding),
				a.store.setHeldMeshPause(oldAccount.AccountID, pause, &oldBinding),
				a.store.putMeshPeerDirectory(MeshPeerDirectory{HostID: b.store.HostIdentity().HostID, Entries: []SessionDirectoryEntry{}}, &oldBinding),
				a.store.deleteMeshPeerDirectory(b.store.HostIdentity().HostID, &oldBinding),
			} {
				if accountErrorCode(err) != "not_member" {
					t.Fatalf("stale binding write=%v", err)
				}
			}
			restartMeshEngine(t, a, true)
			meshEngineSettled(t, a)
			if n := a.notices.matching("session", "left its account; 1 outgoing"); len(n) != 1 {
				t.Fatal(n)
			}
			if _, err = a.bridge.Mesh().SetPaused(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			if s := a.bridge.Mesh().Status(); s.PauseSeq != 1 {
				t.Fatalf("old high pause blocked replacement: %+v", s)
			}
		})
	}
}

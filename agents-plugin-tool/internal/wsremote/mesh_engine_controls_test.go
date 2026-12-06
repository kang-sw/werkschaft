package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMeshEngineUnknownPauseIssuerSyncsOnce(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	before, err := verifiedAccountRoster(a.store.accountState())
	if err != nil {
		t.Fatal(err)
	}
	state := b.store.accountState()
	sub, _ := before.HostByID(b.store.HostIdentity().HostID)
	m := a.bridge.Account()
	m.op.Lock()
	err = m.signAndPost(context.Background(), account.Record{Cert: &account.Cert{AccountID: state.AccountID, Kind: "host", SubjectID: sub.SubjectID, Label: "B newer certificate", X25519Pub: sub.X25519Pub, Ed25519Pub: sub.Ed25519Pub, TokenHash: sub.TokenHash, Approver: true}})
	m.publish(err)
	m.op.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	entries := a.store.accountState().Entries
	issuer, _ := account.RecordID(entries[len(entries)-1].Record)
	p, err := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{AccountID: state.AccountID, PauseSeq: 1, Paused: true, Issuer: "cert:" + issuer})
	if err != nil {
		t.Fatal(err)
	}
	var syncs atomic.Int32
	m.op.Lock()
	m.opts.HTTPClient = &http.Client{Transport: webPushRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/account/roster" {
			syncs.Add(1)
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	m.op.Unlock()
	if err = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		a.bridge.Mesh().roster = before
		return a.bridge.Mesh().applyPause(ctx, p)
	}); err != nil {
		t.Fatal(err)
	}
	if s := a.bridge.Mesh().Status(); !s.Paused || s.PauseSeq != 1 || syncs.Load() != 1 {
		t.Fatalf("unknown issuer status=%+v syncs=%d", s, syncs.Load())
	}
	unknown, _ := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{AccountID: state.AccountID, PauseSeq: 2, Paused: false, Issuer: "cert:" + strings.Repeat("a", 64)})
	syncs.Store(0)
	if err = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error { return a.bridge.Mesh().applyPause(ctx, unknown) }); err != nil {
		t.Fatal(err)
	}
	if s := a.bridge.Mesh().Status(); !s.Paused || s.PauseSeq != 1 || syncs.Load() != 1 {
		t.Fatalf("invalid issuer changed held state=%+v syncs=%d", s, syncs.Load())
	}
}

func TestMeshEnginePauseCheckpointFailureRetriesDurableRecord(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	if err := a.mailbox.SendReply("session", meshEngineAddress(t, a, b), "discard after retry"); err != nil {
		t.Fatal(err)
	}
	state := a.store.accountState()
	p, err := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{AccountID: state.AccountID, PauseSeq: 2, Paused: false, Issuer: "cert:" + state.OwnCertID})
	if err != nil {
		t.Fatal(err)
	}
	meshSQL(t, a.mailbox, "CREATE TRIGGER pause_discard_fault BEFORE DELETE ON remote_mesh_outbox BEGIN SELECT RAISE(ABORT,'discard unavailable'); END")
	err = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error { return a.bridge.Mesh().applyPause(ctx, p) })
	if err == nil {
		t.Fatal("discard checkpoint unexpectedly succeeded")
	}
	if held, ok := a.store.HeldMeshPause(state.AccountID); !ok || held.Record.PauseSeq != 2 {
		t.Fatal("verified record not durable before discard")
	}
	meshSQL(t, a.mailbox, "DROP TRIGGER pause_discard_fault")
	signalBridge(a.bridge.Mesh().wake)
	wstestutil.Wait(t, "failed gap resume recovered from durable pause", func() (bool, string) {
		s := a.bridge.Mesh().Status()
		return s.PauseSeq == 2 && !s.Paused, fmt.Sprintf("%+v", s)
	})
	if n := len(meshRows(t, a.mailbox)); n != 0 {
		t.Fatalf("old rows survived pause recovery: %d", n)
	}
	if notices := a.notices.matching("session", "1 outgoing mesh message(s) not yet confirmed were discarded by mesh pause"); len(notices) != 1 {
		t.Fatal(notices)
	}
}

func TestMeshEnginePauseAuthorityAndStaleRetry(t *testing.T) {
	a, b := newMeshEnginePairWithGrant(t, false)
	if _, err := b.bridge.Mesh().SetPaused(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.bridge.Mesh().SetPaused(context.Background(), false); accountErrorCode(err) != "not_approver" {
		t.Fatalf("non-approver resumed: %v", err)
	}
	if _, err := a.bridge.Mesh().SetPaused(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	state := a.store.accountState()
	client := &http.Client{Transport: webPushRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method == "POST" && req.URL.Path == "/v1/account/mesh-pause" && posts.Add(1) == 1 {
			var p account.SignedMeshPause
			if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
				return nil, err
			}
			p.Record.PauseSeq++
			signed, err := account.SignMeshPause(state.ApproverPrivate, p.Record)
			if err != nil {
				return nil, err
			}
			c, err := NewAccountClient(state.RelayURL, a.store.HostIdentity().HostID, "", nil)
			if err != nil {
				return nil, err
			}
			if err = c.request(req.Context(), "POST", "/v1/account/mesh-pause", signed, nil); err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 409, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"stale_pause"}`))}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error { a.bridge.opts.HTTPClient = client; return nil }); err != nil {
		t.Fatal(err)
	}
	s, err := a.bridge.Mesh().SetPaused(context.Background(), true)
	if err != nil || posts.Load() != 2 || s.PauseSeq != 5 || !s.Paused {
		t.Fatalf("retry status=%+v posts=%d err=%v", s, posts.Load(), err)
	}
	// A second stale response is exposed after exactly one retry.
	posts.Store(0)
	client.Transport = webPushRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method == "POST" && req.URL.Path == "/v1/account/mesh-pause" {
			posts.Add(1)
			return &http.Response{StatusCode: 409, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"stale_pause"}`))}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})
	if _, err = a.bridge.Mesh().SetPaused(context.Background(), false); accountErrorCode(err) != "stale_pause" || posts.Load() != 2 {
		t.Fatalf("stale retry posts=%d err=%v", posts.Load(), err)
	}
}

func TestMeshEngineLiveLeaveRejoinFencesOutbox(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	old := a.store.meshBinding()
	priorAccount := a.store.accountState()
	if err := a.mailbox.SendReply("session", meshEngineAddress(t, a, b), "leave pending"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.bridge.Account().Leave(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "live account exit clears mesh", func() (bool, string) {
		s := a.bridge.Mesh().Status()
		rows, err := a.mailbox.PendingMeshOutbox(0)
		return !s.Available && len(rows) == 0 && err == nil, fmt.Sprintf("status=%+v rows=%d err=%v", s, len(rows), err)
	})
	if len(a.mailbox.MeshPeers("session")) != 0 || !a.store.MeshEnabled() {
		t.Fatal("left account kept directory or lost enable preference")
	}
	if n := a.notices.matching("session", "left its account; 1 outgoing"); len(n) != 1 {
		t.Fatal(n)
	}
	// Forced Leave retains the old remote authority. An approver retires that
	// key before the same host ID enrolls its new account key.
	if err := b.bridge.Account().Revoke(context.Background(), accountPublic(priorAccount.ApproverPrivate), "retire", 0); err != nil {
		t.Fatal(err)
	}
	if err := a.bridge.Account().Enroll(context.Background(), b.server.URL, "A again"); err != nil {
		t.Fatal(err)
	}
	accountTestApprove(t, b.bridge.Account(), a.bridge.Account(), nil)
	if err := a.bridge.Account().PollActivation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := b.bridge.Account().Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "same-account rejoin has fresh mesh binding", func() (bool, string) {
		s := a.bridge.Mesh().Status()
		return s.Available && a.store.meshBinding().Epoch > old.Epoch, fmt.Sprintf("%+v", s)
	})
	if n := len(meshRows(t, a.mailbox)); n != 0 {
		t.Fatalf("old pending survived rejoin: %d", n)
	}
}

func TestMeshEngineUntrustedFramesDropAckAndNoReceipt(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	frame := meshEnginePendingFrame(t, a, b, "authenticated once")
	badID, _ := RandomEnvelopeID()
	unknownID, _ := RandomEnvelopeID()
	bad, _, err := a.relayStore.MeshAppend(b.store.HostIdentity().HostID, a.store.HostIdentity().HostID, badID, frame.Ciphertext, a.now())
	if err != nil {
		t.Fatal(err)
	}
	unknown, _, err := a.relayStore.MeshAppend(b.store.HostIdentity().HostID, "unknown-host", unknownID, frame.Ciphertext, a.now())
	if err != nil {
		t.Fatal(err)
	}
	restartMeshEngine(t, b, true)
	meshEngineDelivered(t, b)
	wstestutil.Wait(t, "invalid AAD and unknown source durably dropped", func() (bool, string) {
		c := b.store.MeshCursors()
		return c[a.store.HostIdentity().HostID] >= bad.Seq && c["unknown-host"] >= unknown.Seq, fmt.Sprint(c)
	})
	wstestutil.Wait(t, "drops acknowledged to real relay", func() (bool, string) {
		inboxes, err := b.relayStore.MeshReplay(b.store.HostIdentity().HostID, nil, b.now())
		if err != nil {
			return false, err.Error()
		}
		for _, in := range inboxes {
			if len(in.Envelopes) > 0 {
				return false, fmt.Sprint(inboxes)
			}
		}
		return true, ""
	})
	if got := len(b.mailbox.CompletedDeliveries()); got != 1 {
		t.Fatalf("untrusted payload delivered: %d", got)
	}
	restartMeshEngine(t, a, true)
	meshEngineSettled(t, a)
	meshEngineSettled(t, b)
	if got := len(a.mailbox.CompletedDeliveries()); got != 0 {
		t.Fatalf("invalid drop produced mail: %d", got)
	}
}

func TestMeshEngineEligibilityAndStatusReadMemoryOnly(t *testing.T) {
	a, b := newMeshEnginePair(t)
	e := a.bridge.Mesh()
	if _, err := e.SetPaused(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	before := a.store.Counters()
	for i := 0; i < 30; i++ {
		code(t, e.LocalAllowed("session"), MeshPaused)
		code(t, e.LocalAllowed("local"), SessionNotBound)
		if e.PeerAllowed(b.store.HostIdentity().HostID) != nil {
			t.Fatal("verified peer unavailable")
		}
		_ = e.Status()
		if len(a.mailbox.MeshPeers("session")) == 0 {
			t.Fatal("pause hid eligible discovery")
		}
	}
	if after := a.store.Counters(); after.SQLReads != before.SQLReads || after.FileOpens != before.FileOpens {
		t.Fatalf("snapshot reads touched disk: before=%+v after=%+v", before, after)
	}
	if _, err := e.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	code(t, e.LocalAllowed("session"), MeshDisabled)
	if len(a.mailbox.MeshPeers("session")) != 0 {
		t.Fatal("OFF exposed paused directory")
	}
}

func TestMeshEngineBreakerNoticeQueuesForOfflinePairedPWA(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	notices := &meshEngineNotices{}
	f.opts.MeshNotice = notices.post
	f.start()
	device, _ := f.seed("offline-pwa")
	_ = f.mock.take()
	f.bridge.Mesh().breakerNotice("session", MeshPeerSession{HostLabel: "Peer", SessionLabel: "Remote"}, f.now().Add(meshBreakerOpen))
	sent := f.mock.take()
	if len(sent) != 1 || sent[0].SlotID != device.SlotID {
		t.Fatalf("offline PWA did not receive host envelope: %+v", sent)
	}
	if n := notices.matching("session", "loop breaker opened"); len(n) != 1 {
		t.Fatal(n)
	}
}

package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type meshEngineNotices struct {
	mu    sync.Mutex
	texts map[string][]string
	keys  map[string]bool
}

func (n *meshEngineNotices) post(id, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.texts == nil {
		n.texts = map[string][]string{}
	}
	n.texts[id] = append(n.texts[id], text)
	return nil
}
func (n *meshEngineNotices) matching(id, part string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, s := range n.texts[id] {
		if strings.Contains(s, part) {
			out = append(out, s)
		}
	}
	return out
}

func (n *meshEngineNotices) Post(key, id, text string, _ time.Time) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.keys == nil {
		n.keys = map[string]bool{}
	}
	if n.keys[key] {
		return nil
	}
	if n.texts == nil {
		n.texts = map[string][]string{}
	}
	n.texts[id] = append(n.texts[id], text)
	n.keys[key] = true
	return nil
}
func (n *meshEngineNotices) Finalize(key string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.keys, key)
	return nil
}

type meshEngineFixture struct {
	*bridgeTestFixture
	notices *meshEngineNotices
}

func newMeshEngineHost(t *testing.T, server *httptest.Server) *meshEngineFixture {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	n := &meshEngineNotices{}
	f.opts.HTTPClient = server.Client()
	f.opts.RemoteFactory = nil
	f.opts.MeshNotice = n.post
	f.opts.MeshNotices = n
	f.opts.RetryInitial = time.Second
	f.opts.RetryMax = time.Second
	f.opts.CFDeploy.Now = f.now
	f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
	if err := f.store.SetServeConfig(ServeConfig{TransportKind: TransportLocalOnly, HostID: f.store.HostIdentity().HostID}); err != nil {
		t.Fatal(err)
	}
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return &meshEngineFixture{f, n}
}
func newMeshEnginePair(t *testing.T) (*meshEngineFixture, *meshEngineFixture) {
	return newMeshEnginePairWithGrant(t, true)
}
func newMeshEnginePairWithGrant(t *testing.T, approver bool) (*meshEngineFixture, *meshEngineFixture) {
	t.Helper()
	data := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{Store: data, AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)
	a, b := newMeshEngineHost(t, server), newMeshEngineHost(t, server)
	a.server, a.relayStore = server, data
	b.server, b.relayStore = server, data
	ctx := context.Background()
	if err := a.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	if err := b.bridge.Account().Enroll(ctx, server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	accountTestApprove(t, a.bridge.Account(), b.bridge.Account(), &approver)
	if err := b.bridge.Account().PollActivation(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.bridge.Account().Sync(ctx); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*meshEngineFixture{a, b} {
		wstestutil.Wait(t, "mesh engine membership", func() (bool, string) {
			s := f.bridge.Mesh().Status()
			return s.Available && s.ConnectionState == ConnConnected, fmt.Sprintf("%+v", s)
		})
		if _, err := f.bridge.Mesh().SetEnabled(true); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []*meshEngineFixture{a, b} {
		wstestutil.Wait(t, "mesh peer directory", func() (bool, string) {
			peers := f.mailbox.MeshPeers("session")
			return len(peers) > 0, fmt.Sprint(peers)
		})
	}
	return a, b
}
func meshEngineAddress(t *testing.T, from, to *meshEngineFixture) string {
	t.Helper()
	want := meshHandle("session", to.store.HostIdentity().HostID, "session")
	for _, p := range from.mailbox.MeshPeers("session") {
		if p.Address == want {
			return want
		}
	}
	t.Fatal("peer session missing from directory")
	return ""
}
func meshEngineDelivered(t *testing.T, f *meshEngineFixture) Delivery {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case d := <-f.deliveries:
		return d
	case <-timer.C:
		t.Fatal("mesh delivery missing")
		return Delivery{}
	}
}
func meshEngineSettled(t *testing.T, f *meshEngineFixture) {
	t.Helper()
	wstestutil.Wait(t, "mesh outbox receipted", func() (bool, string) {
		f.mailbox.mu.Lock()
		defer f.mailbox.mu.Unlock()
		return len(f.mailbox.mesh.outbox) == 0, fmt.Sprint(f.mailbox.mesh.outbox)
	})
}

func TestMeshEngineDeliveryConsumedAndDirectory(t *testing.T) {
	a, b := newMeshEnginePair(t)
	h := meshEngineAddress(t, a, b)
	if err := a.mailbox.SendReply("session", h, "mesh delivery"); err != nil {
		t.Fatal(err)
	}
	d := meshEngineDelivered(t, b)
	if !strings.HasPrefix(d.Envelope.Content, "[remote-mesh: A / private session]\n") || d.ClientID != "mesh/"+a.store.HostIdentity().HostID {
		t.Fatalf("wrong provenance: %+v", d)
	}
	meshEngineSettled(t, a)
	meshEngineSettled(t, b)
	// A consumed receipt after delivered has no matching sender row.
	if err := b.bridge.Mesh().call(context.Background(), func(context.Context) error {
		m := MeshReceipt{meshReq().MailID, "consumed", ""}
		r, err := a.mailbox.MeshReceipt(b.store.HostIdentity().HostID, m.MailID, m.Status, m.Reason)
		if r != nil {
			return fmt.Errorf("consumed resurrected a sender row")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b.directory.label("session", "renamed")
	b.bridge.NotifyDirectoryChanged()
	b.syncDirectory()
	b.advance(defaultMeshDirectoryDebounceDelay)
	b.syncDirectory()
	wstestutil.Wait(t, "mesh directory delta", func() (bool, string) {
		for _, p := range a.mailbox.MeshPeers("session") {
			if p.Address == h && p.SessionLabel == "renamed" {
				return true, ""
			}
		}
		return false, "old peer label"
	})
	if _, err := b.bridge.Mesh().SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "disabled peer empty snapshot", func() (bool, string) { p := a.mailbox.MeshPeers("session"); return len(p) == 0, fmt.Sprint(p) })
	if err := a.mailbox.SendReply("session", h, "refuse while receiver off"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "mesh OFF refused receipt", func() (bool, string) {
		n := a.notices.matching("session", "was refused (mesh_disabled)")
		return len(n) == 1, fmt.Sprint(n)
	})
	meshEngineSettled(t, a)
}

func TestMeshEngineSenderAndReceiverBreakers(t *testing.T) {
	for _, receiverFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("receiver_%v", receiverFirst), func(t *testing.T) {
			a, b := newMeshEnginePair(t)
			h := meshEngineAddress(t, a, b)
			for i := 0; i < 2; i++ {
				if err := a.mailbox.SendReply("session", h, "same"); err != nil {
					t.Fatal(err)
				}
				meshEngineDelivered(t, b)
				meshEngineSettled(t, a)
			}
			if receiverFirst {
				a.bridge.Mesh().ResetBreakers("")
			}
			err := a.mailbox.SendReply("session", h, "same")
			if receiverFirst {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				code(t, err, MeshLoopBreaker)
			}
			for _, f := range []*meshEngineFixture{a, b} {
				wstestutil.Wait(t, "both mesh breakers open", func() (bool, string) {
					s := f.bridge.Mesh().Status()
					return len(s.Breakers) == 1, fmt.Sprintf("%+v", s)
				})
				wstestutil.Wait(t, "mesh breaker notice", func() (bool, string) {
					n := f.notices.matching("session", "loop breaker opened")
					return len(n) == 1, fmt.Sprint(n)
				})
			}
			if receiverFirst {
				meshEngineSettled(t, a)
			}
			// Peer installation caps duration and never repeats the notice.
			if err := b.bridge.Mesh().call(context.Background(), func(context.Context) error {
				e := b.bridge.Mesh()
				edge := MeshEdge{MeshEndpoint{a.store.HostIdentity().HostID, "session"}, MeshEndpoint{b.store.HostIdentity().HostID, "session"}}
				if e.loop.InstallPeerBreaker(edge, b.now().Add(24*time.Hour)) {
					return fmt.Errorf("reopened already-open pair")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if n := b.notices.matching("session", "loop breaker opened"); len(n) != 1 {
				t.Fatal(n)
			}
		})
	}
}

func TestMeshEnginePauseResumeDropsAcceptedAndPending(t *testing.T) {
	a, b := newMeshEnginePair(t)
	h := meshEngineAddress(t, a, b)
	// Stop the receiver before sending. Its directory remains verified, but
	// no mail can be delivered until it restarts after pause and resume.
	if err := b.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.mailbox.SendReply("session", h, "queued"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "relay accepted queued mesh mail", func() (bool, string) {
		a.mailbox.mu.Lock()
		defer a.mailbox.mu.Unlock()
		for _, r := range a.mailbox.mesh.outbox {
			if r.State == "accepted" {
				return true, ""
			}
		}
		return false, "not accepted"
	})
	s, err := a.bridge.Mesh().SetPaused(context.Background(), true)
	if err != nil || !s.Paused || s.PauseSeq != 1 {
		t.Fatalf("pause=%+v %v", s, err)
	}
	code(t, a.mailbox.SendReply("session", h, "blocked"), MeshPaused)
	if n := a.notices.matching("session", "1 outgoing mesh message(s) not yet confirmed were discarded by mesh pause"); len(n) != 1 {
		t.Fatal(n)
	}
	s, err = a.bridge.Mesh().SetPaused(context.Background(), false)
	if err != nil || s.Paused || s.PauseSeq != 2 {
		t.Fatalf("resume=%+v %v", s, err)
	}
	b.bridge, err = NewBridge(b.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "receiver resumed", func() (bool, string) {
		s := b.bridge.Mesh().Status()
		return s.PauseSeq == 2 && !s.Paused && s.ConnectionState == ConnConnected, fmt.Sprintf("%+v", s)
	})
	if err := a.mailbox.SendReply("session", h, "after resume"); err != nil {
		t.Fatal(err)
	}
	d := meshEngineDelivered(t, b)
	if !strings.HasSuffix(d.Envelope.Content, "after resume") {
		t.Fatalf("paused queue flushed: %+v", d)
	}
	meshEngineSettled(t, a)
}

func TestMeshEngineRosterWarningsAndUnknownPayload(t *testing.T) {
	a, b := newMeshEnginePair(t)
	e := a.bridge.Mesh()
	ctx := context.Background()
	for _, tc := range []struct {
		head   account.Head
		reason string
	}{
		{account.Head{Seq: 999, Hash: strings.Repeat("a", 64)}, "unavailable"},
		{account.Head{Seq: 1, Hash: strings.Repeat("b", 64)}, "hash_mismatch"},
	} {
		if err := e.call(ctx, func(ctx context.Context) error { return e.rosterHead(ctx, b.store.HostIdentity().HostID, tc.head) }); err != nil {
			t.Fatal(err)
		}
		w := e.Status().RosterWarnings
		if len(w) != 1 || w[0].Reason != tc.reason {
			t.Fatalf("warnings=%+v", w)
		}
	}
	raw := marshalMeshNotice(a.now(), "local", MeshPeerSession{HostLabel: "Peer", SessionLabel: "Session"}, a.now().Add(meshBreakerOpen))
	var notice struct {
		Type   string
		Upsert []SessionDirectoryEntry
		Remove []string
		Notice map[string]string `json:"mesh_notice"`
	}
	if json.Unmarshal(raw, &notice) != nil || notice.Type != "directory_delta" || len(notice.Upsert) != 0 || len(notice.Remove) != 0 || notice.Notice["kind"] != "loop_breaker" {
		t.Fatal(string(raw))
	}
}

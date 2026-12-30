package main

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsremote"
)

type companionRemoteGateFixture struct{ daemon func() *wsdashboard.Daemon }

func (*companionRemoteGateFixture) SubmittedMail(string, []string) error { return nil }
func (*companionRemoteGateFixture) EndTurn(string) error                 { return nil }
func (g *companionRemoteGateFixture) CompanionRemoteEligible(id string) bool {
	d := g.daemon()
	return d != nil && d.CompanionRemoteEligible(id)
}

func companionRemoteStore(t *testing.T, f *companionFixture) *wsremote.Store {
	t.Helper()
	store, err := wsremote.Open(t.TempDir(), wsremote.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.daemon.SetCompanionRemoteBindings(store)
	return store
}

func assertRemoteBinding(t *testing.T, s *wsremote.Store, id string, want wsremote.BindingMode) {
	t.Helper()
	got, err := s.GetBinding(id)
	if err != nil || got != want {
		t.Fatalf("%s binding=%s want=%s err=%v", id, got, want, err)
	}
}

func TestCompanionRemoteFreshAndHandoff(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	store := companionRemoteStore(t, f)
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.daemon.RemoteSessionDirectory(nil).GetSession(a.ReplyID); !ok {
		t.Fatal("fresh Brain not immediately addressable")
	}
	assertRemoteBinding(t, store, a.ReplyID, wsremote.Unbound)
	if err := store.SetBinding(a.ReplyID, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
		return companionLaunchSpec{Backend: wsagent.BackendClaude, Model: "new-model"}, true
	}
	b, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || a.ReplyID == b.ReplyID {
		t.Fatalf("handoff: %+v %v", b, err)
	}
	assertRemoteBinding(t, store, b.ReplyID, wsremote.RemoteBound)
	if _, ok := f.daemon.RemoteSessionDirectory(nil).GetSession(a.ReplyID); ok {
		t.Fatal("prior Brain listed")
	}
	rows, _ := store.ListBindings()
	if len(rows) != 1 || rows[0].SessionReplyID != b.ReplyID {
		t.Fatalf("bindings=%+v", rows)
	}
	// A late OFF still addressed to the old ID revokes the replacement.
	if err := store.SetBinding(a.ReplyID, wsremote.Unbound); err != nil {
		t.Fatal(err)
	}
	assertRemoteBinding(t, store, b.ReplyID, wsremote.Unbound)
}

func TestCompanionRemoteResetCarryOverAndDaemonRestart(t *testing.T) {
	for _, tc := range []struct {
		reopen bool
		off    string
	}{{false, ""}, {true, ""}, {false, "before"}, {true, "before"}, {false, "after"}, {true, "after"}} {
		reopen := tc.reopen
		t.Run(fmt.Sprintf("reopen=%v/off=%s", reopen, tc.off), func(t *testing.T) {
			f := newCompanionFixture(t, "rules")
			dir := t.TempDir()
			storeOptions := wsremote.Options{Classify: func(id string) wsremote.SessionClass {
				remote := newRemoteMailbox(io.Discard)
				remote.runner = f.agents
				remote.daemon.Store(f.daemon)
				remote.ready.Store(true)
				return remote.classify(id)
			}, Enqueue: func(context.Context, wsremote.Delivery) (bool, error) {
				t.Error("closed Brain enqueued")
				return true, nil
			}}
			store, err := wsremote.Open(dir, storeOptions)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			f.daemon.SetCompanionRemoteBindings(store)
			a, err := f.rt.EnsureBrainSession(f.daemon)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SetBinding(a.ReplyID, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			if tc.off == "before" {
				companionRemoteHTTPBinding(t, f, store, a.ReplyID, "unbound", 200)
			}
			if _, err := f.agents.CloseConversation(a.ReplyID); err != nil {
				t.Fatal(err)
			}
			if f.daemon.CompanionBrainReplyID() != "" {
				t.Fatal("closed Brain active")
			}
			if _, ok := f.daemon.RemoteSessionDirectory(nil).GetSession(a.ReplyID); ok {
				t.Fatal("closed Brain visible")
			}
			companionRemoteHTTPBinding(t, f, store, a.ReplyID, "remote_bound", 404)
			// The retained RemoteBound row must not authorize closed-Brain mail.
			assertClosedCompanionAdmission(t, f, store, a.ReplyID)
			if tc.off == "after" {
				companionRemoteHTTPBinding(t, f, store, a.ReplyID, "unbound", 200)
			}
			want := wsremote.RemoteBound
			if tc.off != "" {
				want = wsremote.Unbound
			}
			assertRemoteBinding(t, store, a.ReplyID, want)
			if f.daemon.CompanionRemoteEligible(a.ReplyID) {
				t.Fatal("closed Brain admitted")
			}
			if reopen {
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store, err = wsremote.Open(dir, storeOptions)
				if err != nil {
					t.Fatal(err)
				}
				// Reload the runner's closed summaries and daemon from durable state;
				// none of the old runtime, index or agent metadata survives.
				f.rt.Close()
				f.daemon.Close()
				keys := mcp.NewAgentKeyStore()
				regs := wsagent.BuiltinBackendRegistrations()
				for name, reg := range regs {
					reg.Backend = wsagent.WrapDurableBackend(f.backend)
					reg.ProcessKind = wsagent.ProcessDurable
					regs[name] = reg
				}
				f.agents = wsagent.NewRunner(wsagent.Options{Dir: f.dir, Backends: regs, Keys: keys, LeadKeys: keys})
				d, startErr := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
					Dir: f.dir, Port: 0, Version: version, Log: io.Discard, Agents: f.agents,
					Sessions: mcp.NewDashboardSessionSource(nil),
					Config:   &wsdashboard.ConfigBackend{LoadCompanion: func() (wsdashboard.CompanionConfig, error) { return *f.configSource.Load(), nil }},
				})
				if startErr != nil {
					t.Fatal(startErr)
				}
				t.Cleanup(d.Close)
				f.daemon = d
				f.daemon.SetCompanionRemoteBindings(store)
				if rec, ok := f.agents.AgentRecord(a.ReplyID); !ok || rec.ClosedAt == "" || rec.CompanionRole != "companion-work" {
					t.Fatalf("closed metadata lost on restart: %+v %v", rec, ok)
				}
				rt := newCompanionRuntime(f.dir, f.root, f.agents, func() *wsdashboard.Daemon { return f.daemon }, io.Discard)
				rt.resolveLaunch = f.rt.resolveLaunch
				t.Cleanup(rt.Close)
				f.rt = rt
			}
			b, err := f.rt.EnsureBrainSession(f.daemon)
			if err != nil || a.ReplyID == b.ReplyID {
				t.Fatalf("reset launch: %+v %v", b, err)
			}
			assertRemoteBinding(t, store, b.ReplyID, want)
			if _, ok := f.daemon.RemoteSessionDirectory(nil).GetSession(a.ReplyID); ok || f.daemon.CompanionRemoteEligible(a.ReplyID) {
				t.Fatal("closed Brain exposed after launch")
			}
			assertClosedCompanionAdmission(t, f, store, a.ReplyID)
			rows, _ := store.ListBindings()
			if tc.off != "" {
				for _, row := range rows {
					if row.Mode == wsremote.RemoteBound {
						t.Fatalf("OFF resurrected: %+v", rows)
					}
				}
				return
			}
			if len(rows) != 1 || rows[0].SessionReplyID != b.ReplyID {
				t.Fatalf("orphan binding: %+v", rows)
			}
		})
	}
}

func TestCompanionRemoteDisabledAdmissionAndRestore(t *testing.T) {
	f := newCompanionFixture(t, "rules")
	remote := newRemoteMailbox(io.Discard)
	remote.runner = f.agents
	remote.daemon.Store(f.daemon)
	remote.ready.Store(true)
	// The fixture intentionally has no remote mail producer; exercise the exact
	// daemon classifier with the real runner/index rather than a cached config.
	store, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: remote.classify,
		Enqueue:  func(context.Context, wsremote.Delivery) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f.daemon.SetCompanionRemoteBindings(store)
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetBinding(a.ReplyID, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	f.daemon.SetCompanionLevelOff(f.rt.OnCompanionDisabled)
	companionStartProcess(t, f, a.ReplyID)
	f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
	f.rt.wg.Wait()
	if remote.CompanionRemoteEligible(a.ReplyID) {
		t.Fatal("disabled Brain eligible")
	}
	req := wsremote.InboundRequest{ClientID: "phone", ConvID: "chat", EventID: "off", SessionReplyID: a.ReplyID, ConvKind: wsremote.DirectMessage, Content: "must not wake"}
	if _, err := store.AdmitInbound(context.Background(), req); err == nil {
		t.Fatal("disabled Brain admitted")
	}
	st, err := f.agents.Get(a.ReplyID)
	if err != nil || st.Process {
		t.Fatalf("disabled Brain woke: %+v %v", st, err)
	}
	assertRemoteBinding(t, store, a.ReplyID, wsremote.RemoteBound)
	f.setCompanionLevel(t, wsdashboard.CompanionLevelMessenger)
	if !remote.CompanionRemoteEligible(a.ReplyID) {
		t.Fatal("re-enabled Brain not eligible")
	}
	if _, ok := f.daemon.RemoteSessionDirectory(nil).GetSession(a.ReplyID); !ok {
		t.Fatal("re-enabled Brain absent")
	}
	req.EventID = "on"
	if _, err := store.AdmitInbound(context.Background(), req); err != nil {
		t.Fatalf("re-enabled admission: %v", err)
	}
}

// Exercise the authenticated route with the real runner's close metadata.
func companionRemoteHTTPBinding(t *testing.T, f *companionFixture, store *wsremote.Store, id, mode string, status int) {
	t.Helper()
	bs, err := openFixtureBridgeStore(t, filepath.Join(t.TempDir(), wsremote.BridgeDBName), wsremote.BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	b, err := wsremote.NewBridge(wsremote.BridgeOptions{Store: bs, Mailbox: store, Directory: f.daemon.RemoteSessionDirectory(nil)})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	f.daemon.SetRemoteBridge(b)
	defer f.daemon.SetRemoteBridge(nil)
	req := httptest.NewRequest("PUT", "http://127.0.0.1/api/remote/sessions/"+id+"/binding", strings.NewReader(`{"binding_mode":"`+mode+`"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.AddCookie(f.authCookie)
	req.Header.Set("Origin", "http://127.0.0.1")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.daemon.Handler().ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("binding %s: status=%d want=%d body=%s", mode, w.Code, status, w.Body.String())
	}
}

func assertClosedCompanionAdmission(t *testing.T, f *companionFixture, store *wsremote.Store, id string) {
	t.Helper()
	if f.daemon.CompanionRemoteEligible(id) {
		t.Fatal("closed Brain eligible")
	}
	req := wsremote.InboundRequest{ClientID: "phone", ConvID: "chat", EventID: "closed", SessionReplyID: id, ConvKind: wsremote.DirectMessage, Content: "must not wake"}
	if _, err := store.AdmitInbound(context.Background(), req); err == nil {
		t.Fatal("closed Brain admitted inbound mail")
	}
}

// A forced disk projection must not turn the durably held Brain into an
// ineligible stopped session while its replacement summary is still running.
func TestCompanionHeldRemoteClassificationAfterRefresh(t *testing.T) {
	f := newCompanionPooledFixture(t)
	prev := f.initial(t)
	f.begin(t, prev)
	f.daemon.Index().Refresh()
	if got := f.remote.classify(prev.ReplyID); got != wsremote.AutoWake {
		t.Fatalf("held predecessor after forced refresh class=%s want=%s", got, wsremote.AutoWake)
	}
	store := f.remote.store.Load()
	req := wsremote.InboundRequest{ClientID: "fixture-phone", ConvID: "chat", EventID: "after-refresh",
		SessionReplyID: prev.ReplyID, ConvKind: wsremote.DirectMessage, Content: "refresh-window-input"}
	if _, err := store.AdmitInbound(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	f.assertStopped(t, prev.ReplyID, 1)
	next := f.finish(t, prev.ReplyID)
	f.delivered(t, next.ReplyID, "refresh-window-input")
	if f.remote.classify(prev.ReplyID) == wsremote.AutoWake {
		t.Fatal("superseded predecessor remains wakeable")
	}
	assertRemoteBinding(t, store, next.ReplyID, wsremote.RemoteBound)
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type companionPooledPool struct {
	called   chan wsagent.EphemeralRequest
	release  chan struct{}
	canceled chan struct{}
	once     sync.Once
	cancel   sync.Once
}

func newCompanionPooledPool(t *testing.T) *companionPooledPool {
	t.Helper()
	p := &companionPooledPool{
		called:  make(chan wsagent.EphemeralRequest, 16),
		release: make(chan struct{}), canceled: make(chan struct{}),
	}
	t.Cleanup(p.finish)
	return p
}

func (*companionPooledPool) SupportsHarness(string) bool { return true }

func (p *companionPooledPool) Execute(ctx context.Context, req wsagent.EphemeralRequest) (string, error) {
	select {
	case p.called <- req:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case <-p.release:
		return `{"current_work":"runtime pooled checkpoint fixture","next_step":"continue"}`, nil
	case <-ctx.Done():
		p.cancel.Do(func() { close(p.canceled) })
		return "", ctx.Err()
	}
}

func (p *companionPooledPool) finish() { p.once.Do(func() { close(p.release) }) }

func (p *companionPooledPool) await(t *testing.T) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-p.called:
	case <-ctx.Done():
		t.Fatal("companion handoff did not enter the summary pool")
	}
}

// This fixture wires the same inbox, mailbox, remote facade and runtime callbacks
// as the daemon. Each restart replaces every runner/runtime/index, keeping only
// their durable stores and the fake backend's observable process history.
type companionPooledFixture struct {
	*companionFixture
	pool      *companionPooledPool
	remote    *remoteMailbox
	mail      *companionPooledMail
	closeTail func(string)
	spec      atomic.Pointer[companionLaunchSpec]
	cuts      atomic.Int32
}

func newCompanionPooledFixture(t *testing.T) *companionPooledFixture {
	t.Helper()
	f := &companionPooledFixture{companionFixture: &companionFixture{
		t: t, dir: wstestutil.CanonicalTempDir(t), root: wstestutil.CanonicalTempDir(t),
		backend: &companionTestBackend{},
	}}
	t.Setenv("WS_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("WS_CONFIG_HOME", wstestutil.CanonicalTempDir(t))
	if err := os.WriteFile(filepath.Join(os.Getenv("WS_CONFIG_HOME"), "config.json"),
		[]byte(`{"overrides":{"dashboard.companion_enabled":"true","dashboard.companion_director":"rules","compaction.summary_mode":"pooled"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := wsdashboard.CompanionConfig{Enabled: true, Director: "rules", Pack: "default", SoulDir: t.TempDir()}
	f.configSource.Store(&cfg)
	f.spec.Store(&companionLaunchSpec{Backend: wsagent.BackendClaude, Model: "first-model"})
	f.backend.handler = func(p *companionTestProc, _ string) { p.emitTurn("fixture reply", "") }
	wsmailbox.EnablePersistent()
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	f.start(t)
	t.Cleanup(f.close)
	return f
}

func (f *companionPooledFixture) start(t *testing.T) {
	t.Helper()
	f.pool = newCompanionPooledPool(t)
	f.remote = newRemoteMailbox(io.Discard)
	mail := &companionPooledMail{LeadMailbox: mcp.NewLeadMailbox(f.dir).WithRemote(f.remote, f.remote)}
	f.mail = mail
	keys := mcp.NewAgentKeyStore()
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend, reg.ProcessKind = wsagent.WrapDurableBackend(f.backend), wsagent.ProcessDurable
	f.agents = wsagent.NewRunner(wsagent.Options{
		Dir: f.dir, Keys: keys, LeadKeys: keys, Log: io.Discard,
		AuditSink: wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
			if ev.Kind == wsaudit.KindCompaction {
				f.cuts.Add(1)
			}
			return nil
		}),
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		Mail:     mail, MailLegend: mail.Legend, RemoteMail: f.remote,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/unused/ws-mcp", Env: map[string]string{}}, nil
		},
		DaemonMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Env: map[string]string{}}, nil
		},
		TierRoles: func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: wsagent.CompactionSummaryRole, Size: "medium"}}, nil
		},
		OnCompanionClose: func(role, id, key, reason string) {
			f.rt.OnCompanionClose(role, id, key, reason)
			if reason == "close" && f.closeTail != nil {
				f.closeTail(id)
			}
		},
	})
	f.agents.SetCompactionSummary(wsagent.CompactionSummaryWiring{
		Pool: f.pool,
		Stage: wsagent.SupervisorStage{Role: wsagent.CompactionSummaryRole, Size: "medium",
			SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return `{"agenda":{},"todos":[]}` },
	})
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled,
		wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	wsagent.NotifyCompactionConfigChanged()
	f.rt = newCompanionRuntime(f.dir, f.root, f.agents, func() *wsdashboard.Daemon { return f.daemon }, io.Discard)
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) { return *f.spec.Load(), true }
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: f.dir, Port: 0, Version: version, Agents: f.agents, Log: io.Discard,
		Sessions: mcp.NewDashboardSessionSource(nil),
		Config: &wsdashboard.ConfigBackend{LoadCompanion: func() (wsdashboard.CompanionConfig, error) {
			return *f.configSource.Load(), nil
		}},
		OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			if err := f.remote.open(f.dir, d, f.agents); err != nil {
				t.Error(err)
			}
		},
		BeforeUnlock: func() { _ = f.remote.close() },
	})
	if err != nil {
		f.agents.Close()
		t.Fatal(err)
	}
	f.daemon = d
	d.SetCompanionBrain(f.rt.BrainEndpoint)
	d.SetCompanionLevelOff(f.rt.OnCompanionDisabled)
	f.agents.SetEndpoint(fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port))
	d.Index().Refresh()
	if err := f.remote.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/auth/cookie", d.Endpoint().Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var cookie struct{ Name, Value string }
	err = json.NewDecoder(resp.Body).Decode(&cookie)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || cookie.Value == "" {
		t.Fatalf("fixture authentication status=%d err=%v", resp.StatusCode, err)
	}
	f.authCookie = &http.Cookie{Name: cookie.Name, Value: cookie.Value}
}

func (f *companionPooledFixture) close() {
	f.rt.Close()
	f.daemon.Close()
}

func companionPooledJoin(t *testing.T, desc string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	wstestutil.WaitSignal(t, desc, done)
}

func (f *companionPooledFixture) request(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", f.daemon.Endpoint().Port, path), strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.AddCookie(f.authCookie)
	req.Header.Set("Origin", fmt.Sprintf("http://127.0.0.1:%d", f.daemon.Endpoint().Port))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.daemon.Handler().ServeHTTP(w, req)
	return w
}

func (f *companionPooledFixture) brain(t *testing.T, status int) wsdashboard.CompanionBrainInfo {
	t.Helper()
	var info wsdashboard.CompanionBrainInfo
	companionPooledJoin(t, "Brain GET completes while inference is held", func() {
		w := f.request(http.MethodGet, "/api/companion/brain", "")
		if w.Code != status {
			t.Errorf("Brain GET status=%d want=%d body=%s", w.Code, status, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Error(err)
		}
	})
	return info
}

func (f *companionPooledFixture) initial(t *testing.T) wsdashboard.CompanionBrainInfo {
	t.Helper()
	info := f.brain(t, http.StatusOK)
	if !info.Ready || info.ReplyID == "" {
		t.Fatalf("initial Brain=%+v", info)
	}
	if _, err := f.agents.Send(info.ReplyID, "initial companion task"); err != nil {
		t.Fatal(err)
	}
	f.delivered(t, info.ReplyID, "initial companion task")
	f.daemon.Index().Refresh()
	if err := f.remote.store.Load().SetBinding(info.ReplyID, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	return info
}

func (f *companionPooledFixture) begin(t *testing.T, prev wsdashboard.CompanionBrainInfo) {
	t.Helper()
	f.spec.Store(&companionLaunchSpec{Backend: wsagent.BackendClaude, Model: "next-model"})
	got := f.brain(t, http.StatusOK)
	f.pool.await(t)
	if !got.Ready || got.ReplyID != prev.ReplyID || got.WSKey != prev.WSKey || got.Model != prev.Model || got.Harness != prev.Harness {
		t.Fatalf("initiating GET lost predecessor metadata: got=%+v prev=%+v", got, prev)
	}
	if !f.agents.IsCompanionHandoffHeld(prev.ReplyID) {
		t.Fatal("pool entered without a durable predecessor hold")
	}
	f.assertStopped(t, prev.ReplyID, 1)
}

func (f *companionPooledFixture) assertStopped(t *testing.T, id string, starts int) {
	t.Helper()
	st, err := f.agents.Get(id)
	if err != nil || st.Process || len(f.processes()) != starts {
		t.Fatalf("predecessor resurrected: process=%v starts=%d err=%v", st.Process, len(f.processes()), err)
	}
}

func (f *companionPooledFixture) processes() []*companionTestProc {
	f.backend.mu.Lock()
	defer f.backend.mu.Unlock()
	return append([]*companionTestProc(nil), f.backend.procs...)
}

func (f *companionPooledFixture) processDirs() []string {
	var dirs []string
	for _, p := range f.processes() {
		dirs = append(dirs, filepath.Base(p.spec.Dir))
	}
	return dirs
}

func (f *companionPooledFixture) delivered(t *testing.T, id string, markers ...string) {
	t.Helper()
	wstestutil.Wait(t, "input delivered once and replacement idle", func() (bool, string) {
		st, err := f.agents.Get(id)
		if err != nil || st.Status != wsagent.StatusIdle {
			return false, fmt.Sprintf("status=%s error=%s err=%v", st.Status, st.Error, err)
		}
		var sends []string
		for _, p := range f.processes() {
			if filepath.Base(p.spec.Dir) == id {
				sends = append(sends, p.receivedSends()...)
			}
		}
		joined := strings.Join(sends, "\n")
		for _, marker := range markers {
			if strings.Count(joined, marker) != 1 {
				return false, fmt.Sprintf("%q count=%d sends=%q allStarts=%d dirs=%v id=%s", marker, strings.Count(joined, marker), sends, len(f.processes()), f.processDirs(), id)
			}
		}
		return true, ""
	})
}

func (f *companionPooledFixture) finish(t *testing.T, prev string) wsdashboard.CompanionBrainInfo {
	t.Helper()
	f.pool.finish()
	companionPooledJoin(t, "handoff background work completes", f.rt.wg.Wait)
	got := f.brain(t, http.StatusOK)
	if !got.Ready || got.ReplyID == "" || got.ReplyID == prev {
		t.Fatalf("replacement=%+v predecessor=%s", got, prev)
	}
	f.rt.mu.Lock()
	launches, handoffs := f.rt.workLaunches, f.rt.workHandoffs
	f.rt.mu.Unlock()
	if launches != 2 || handoffs != 1 {
		t.Fatalf("launches=%d handoffs=%d want 2/1", launches, handoffs)
	}
	return got
}

func TestCompanionPooledResponsiveDeliveryAndCarry(t *testing.T) {
	f := newCompanionPooledFixture(t)
	prev := f.initial(t)
	brainChat(t, f.companionFixture, prev.ReplyID, "carried-chat", 4)
	var before []wslive.RingRecord
	for _, row := range brainRecords(t, f.companionFixture, prev.ReplyID) {
		if row.Kind == wslive.RingUser || row.Kind == wslive.RingReply {
			before = append(before, row)
		}
	}
	f.begin(t, prev)

	// Start must complete its reattach pass while the summary is blocked.
	// Closing a legacy body is the causal witness after its ensure call.
	legacy, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{CompanionRole: mcp.CompanionRoleBody})
	if err != nil {
		t.Fatal(err)
	}
	f.rt.Start()
	wstestutil.Wait(t, "Start completed legacy teardown during inference", func() (bool, string) {
		return !f.agents.IsConversationOpen(legacy.ID), legacy.ID
	})
	var gets sync.WaitGroup
	for i := 0; i < 6; i++ {
		gets.Add(1)
		go func() {
			defer gets.Done()
			got := f.brain(t, http.StatusOK)
			if !got.Ready || got.ReplyID != prev.ReplyID || got.Model != prev.Model || got.WSKey != prev.WSKey {
				t.Errorf("concurrent GET=%+v", got)
			}
		}()
	}
	companionPooledJoin(t, "concurrent Brain GETs return before pool release", gets.Wait)
	applied := false
	var choiceErr error
	companionPooledJoin(t, "explicit picker refuses a held Brain", func() {
		_, choiceErr = f.rt.WithCompanionWorkChoice(prev.ReplyID,
			func(func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
				applied = true
				return wsagent.State{}, nil
			})
	})
	if !errors.Is(choiceErr, wsagent.ErrCompanionChoiceStale) || applied {
		t.Fatalf("held picker err=%v apply=%v", choiceErr, applied)
	}
	if _, err := f.agents.Send(prev.ReplyID, "runner-window-input"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsinbox.Send(wsinbox.Dir(wsdashboard.SessionDir(f.dir, prev.ReplyID)),
		wsinbox.Entry{Parts: []string{"inbox-window-input"}, User: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.agents.InboxChanged(prev.ReplyID)
	w := f.request(http.MethodPost, "/s/"+prev.ReplyID+"/message", `{"text":"dashboard-window-input","direct_lead":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard send status=%d body=%s", w.Code, w.Body.String())
	}
	if err := (wsmailbox.Paths{}).Store().PostSystem(prev.ReplyID, "fixture", "mailbox-window-input", time.Now()); err != nil {
		t.Fatal(err)
	}
	inbound := wsremote.InboundRequest{ClientID: "fixture-phone", ConvID: "chat", EventID: "held-input",
		SessionReplyID: prev.ReplyID, ConvKind: wsremote.DirectMessage, Content: "remote-window-input"}
	first, err := f.remote.store.Load().AdmitInbound(context.Background(), inbound)
	if err != nil || first.Duplicate {
		t.Fatalf("held remote admission=%+v err=%v", first, err)
	}
	repeat, err := f.remote.store.Load().AdmitInbound(context.Background(), inbound)
	if err != nil || !repeat.Duplicate || repeat.DeliveryKey != first.DeliveryKey {
		t.Fatalf("held remote retry=%+v err=%v", repeat, err)
	}
	f.assertStopped(t, prev.ReplyID, 1)
	if got := f.daemon.CompanionBrainReplyID(); got != prev.ReplyID {
		t.Fatalf("adopted before publication: %s", got)
	}
	next := f.finish(t, prev.ReplyID)
	f.delivered(t, next.ReplyID, "runner-window-input", "inbox-window-input", "dashboard-window-input", "mailbox-window-input", "remote-window-input")
	rec, _ := f.agents.CompanionRecord(next.ReplyID)
	if !strings.Contains(rec.CompanionSystemPrompt, "runtime pooled checkpoint fixture") {
		t.Fatal("replacement did not receive the pooled checkpoint")
	}
	assertCompanionHistoryRetained(t, before, brainRecords(t, f.companionFixture, next.ReplyID))
	for _, text := range f.processes()[0].receivedSends() {
		if strings.Contains(text, "window-input") {
			t.Fatalf("held input reached predecessor: %q", text)
		}
	}
	if f.agents.IsConversationOpen(prev.ReplyID) {
		t.Fatal("predecessor remains open after publication")
	}
	assertRemoteBinding(t, f.remote.store.Load(), next.ReplyID, wsremote.RemoteBound)
}

func TestCompanionPooledFailedLaunchRetainsAndRetries(t *testing.T) {
	for _, fault := range []string{"create", "binding"} {
		t.Run(fault, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			f.begin(t, prev)
			if _, err := f.agents.Send(prev.ReplyID, "failure-retained-input"); err != nil {
				t.Fatal(err)
			}
			if fault == "create" {
				f.spec.Store(&companionLaunchSpec{Backend: "unregistered-fixture-backend", Model: "next-model"})
			} else if err := f.remote.store.Load().Close(); err != nil {
				t.Fatal(err)
			}
			f.pool.finish()
			companionPooledJoin(t, "failed replacement settles", f.rt.wg.Wait)
			got := f.brain(t, http.StatusServiceUnavailable)
			if got.Ready || got.Error == "" || got.ReplyID != prev.ReplyID {
				t.Fatalf("failed replacement=%+v", got)
			}
			f.assertStopped(t, prev.ReplyID, 1)
			target, staged := f.agents.CompanionHandoffDestination(prev.ReplyID)
			if fault == "binding" && !staged {
				t.Fatal("failed binding lost staged target")
			}
			if f.daemon.CompanionBrainReplyID() != prev.ReplyID {
				t.Fatal("staged target adopted before binding")
			}
			if _, err := f.agents.Send(prev.ReplyID, "retry-retained-input"); err != nil {
				t.Fatal(err)
			}
			f.spec.Store(&companionLaunchSpec{Backend: wsagent.BackendClaude, Model: "next-model"})
			if fault == "binding" {
				if err := f.remote.open(f.dir, f.daemon, f.agents); err != nil {
					t.Fatal(err)
				}
			}
			next := f.brain(t, http.StatusOK)
			if !next.Ready || next.ReplyID == prev.ReplyID || staged && next.ReplyID != target.ReplyID {
				t.Fatalf("retry changed recipient: next=%+v target=%s", next, target.ReplyID)
			}
			f.delivered(t, next.ReplyID, "failure-retained-input", "retry-retained-input")
			if len(f.processes()) != 2 {
				t.Fatalf("process starts=%d", len(f.processes()))
			}
			select {
			case <-f.pool.called:
				t.Fatal("retry refolded the predecessor")
			default:
			}
		})
	}
}

func TestCompanionPooledCancellation(t *testing.T) {
	for _, intent := range []string{"runtime", "close", "disable", "rapid-reenable"} {
		t.Run(intent, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			f.begin(t, prev)
			if _, err := f.agents.Send(prev.ReplyID, "cancel-window-input"); err != nil {
				t.Fatal(err)
			}
			switch intent {
			case "runtime":
				companionPooledJoin(t, "runtime close cancels inference", f.rt.Close)
			case "close":
				if _, err := f.agents.CloseConversation(prev.ReplyID); err != nil {
					t.Fatal(err)
				}
			default:
				f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
				if intent == "rapid-reenable" {
					f.setCompanionLevel(t, wsdashboard.CompanionLevelMessenger)
				}
			}
			wstestutil.WaitSignal(t, "summary observes cancellation", f.pool.canceled)
			companionPooledJoin(t, "canceled runtime tasks drain", f.rt.wg.Wait)
			if len(f.processes()) != 1 {
				t.Fatalf("cancellation launched %d processes", len(f.processes()))
			}
			f.rt.mu.Lock()
			handoffs := f.rt.workHandoffs
			f.rt.mu.Unlock()
			if handoffs != 0 {
				t.Fatal("canceled summary published a replacement")
			}
			if intent == "close" {
				if f.daemon.CompanionBrainReplyID() != "" {
					t.Fatal("explicit close kept Brain identity")
				}
				fresh := f.brain(t, http.StatusOK)
				rec, _ := f.agents.CompanionRecord(fresh.ReplyID)
				if strings.Contains(rec.CompanionSystemPrompt, companionHandoffPreamble) {
					t.Fatal("explicit close carried old checkpoint")
				}
			} else {
				f.assertStopped(t, prev.ReplyID, 1)
			}
		})
	}
}

func TestCompanionHeldShutdownRestartDelivery(t *testing.T) {
	f := newCompanionPooledFixture(t)
	prev := f.initial(t)
	f.begin(t, prev)
	if _, err := f.agents.Send(prev.ReplyID, "durable-restart-input"); err != nil {
		t.Fatal(err)
	}
	companionPooledJoin(t, "shutdown while summarizing", f.close)
	wstestutil.WaitSignal(t, "shutdown canceled summary", f.pool.canceled)
	if err := wsmailbox.ClosePersistent(); err != nil {
		t.Fatal(err)
	}
	wsmailbox.EnablePersistent()
	f.start(t)
	// Start may restore a held source, but may not wake it or discard its input.
	f.rt.Start()
	f.pool.await(t)
	got := f.brain(t, http.StatusOK)
	if !got.Ready || got.ReplyID != prev.ReplyID {
		t.Fatalf("restored source=%+v", got)
	}
	f.assertStopped(t, prev.ReplyID, 1)
	f.pool.finish()
	companionPooledJoin(t, "restored replacement finishes", f.rt.wg.Wait)
	next := f.brain(t, http.StatusOK)
	if !next.Ready || next.ReplyID == prev.ReplyID {
		t.Fatalf("restart replacement=%+v", next)
	}
	f.delivered(t, next.ReplyID, "durable-restart-input")
	if len(f.processes()) != 2 {
		t.Fatalf("restart starts=%d", len(f.processes()))
	}
}

func TestCompanionPooledCrashedPredecessor(t *testing.T) {
	f := newCompanionPooledFixture(t)
	prev := f.initial(t)
	f.processes()[0].emitFatal(errors.New("fixture predecessor crash"))
	wstestutil.Wait(t, "crashed predecessor retained for replacement", func() (bool, string) {
		f.rt.mu.Lock()
		defer f.rt.mu.Unlock()
		return f.rt.workPrevID == prev.ReplyID, f.rt.workPrevID
	})
	// Crash recovery uses the same held fold even without a changed spec.
	got := f.brain(t, http.StatusOK)
	f.pool.await(t)
	if !got.Ready || got.ReplyID != prev.ReplyID {
		t.Fatalf("crash fold=%+v", got)
	}
	if _, err := f.agents.Send(prev.ReplyID, "crash-window-input"); err != nil {
		t.Fatal(err)
	}
	f.assertStopped(t, prev.ReplyID, 1)
	next := f.finish(t, prev.ReplyID)
	f.delivered(t, next.ReplyID, "crash-window-input")
}

func TestCompanionPooledDisableDuringSuccessfulBind(t *testing.T) {
	for _, mode := range []string{"initial", "open_witness", "closed_witness"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			f.begin(t, prev)
			const original = "successful-bind-retained-input"
			if _, err := f.agents.Send(prev.ReplyID, original); err != nil {
				t.Fatal(err)
			}
			if mode != "initial" {
				prior, _ := f.agents.CompanionRecord(prev.ReplyID)
				target, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
					CompanionRole: mcp.CompanionRoleWork, Model: "next-model",
					CompanionSystemPrompt: prior.CompanionSystemPrompt, CompanionHandoffSource: prev.ReplyID,
				})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if err := f.agents.CommitCompanionHandoff(ctx, prev.ReplyID, target.ID, nil, cancel); !errors.Is(err, context.Canceled) {
					t.Fatalf("seed durable witness: %v", err)
				}
				if mode == "closed_witness" {
					if _, err := f.agents.CloseConversation(prev.ReplyID); err != nil {
						t.Fatal(err)
					}
					companionPooledJoin(t, "restart with a closed witness source", f.close)
					f.start(t)
				}
			}
			f.rt.mu.Lock()
			beforeLaunches, beforeHandoffs := f.rt.workLaunches, f.rt.workHandoffs
			f.rt.mu.Unlock()
			var binds atomic.Int32
			var disabled *companionHandoff
			// The real binding succeeds before OFF's synchronous hook runs.
			// Its stop task cannot enter workLaunchMu until Commit has returned.
			f.rt.workLaunchMu.Lock()
			f.rt.bindHandoff = func(source, target string) (func(), error) {
				release, err := f.daemon.BeginCompanionBrainRemoteHandoff(source, target)
				if err != nil {
					return release, err
				}
				binds.Add(1)
				f.rt.mu.Lock()
				disabled = f.rt.workHandoff
				f.rt.mu.Unlock()
				f.setCompanionLevel(t, wsdashboard.CompanionLevelOff)
				return release, nil
			}
			f.rt.workLaunchMu.Unlock()
			if mode == "closed_witness" {
				f.brain(t, http.StatusServiceUnavailable)
			} else {
				f.pool.finish()
			}
			companionPooledJoin(t, "disabled bind and serialized stop finish", f.rt.wg.Wait)
			if binds.Load() != 1 || disabled == nil || disabled.ctx.Err() == nil {
				t.Fatal("successful bind did not observe immediate disable")
			}
			target, found := f.agents.CompanionHandoffDestination(prev.ReplyID)
			if !found || !f.agents.IsCompanionHandoffHeld(target.ReplyID) {
				t.Fatal("disable lost or activated the staged recipient")
			}
			assertRemoteBinding(t, f.remote.store.Load(), target.ReplyID, wsremote.RemoteBound)
			f.rt.mu.Lock()
			id, launches, handoffs, published := f.rt.workReplyID, f.rt.workLaunches, f.rt.workHandoffs, disabled.published
			f.rt.mu.Unlock()
			if published || id != prev.ReplyID || f.daemon.CompanionBrainReplyID() != prev.ReplyID ||
				launches != beforeLaunches || handoffs != beforeHandoffs || f.cuts.Load() != 0 {
				t.Fatalf("disabled publication id=%s launches=%d handoffs=%d published=%v cuts=%d", id, launches, handoffs, published, f.cuts.Load())
			}
			f.assertStopped(t, target.ReplyID, 1)
			const late = "old-address-after-witness-input"
			if mode != "closed_witness" {
				if _, err := f.agents.Send(prev.ReplyID, late); err != nil {
					t.Fatal(err)
				}
			}
			f.rt.workLaunchMu.Lock()
			f.rt.bindHandoff = nil
			f.rt.workLaunchMu.Unlock()
			f.setCompanionLevel(t, wsdashboard.CompanionLevelMessenger)
			next := f.brain(t, http.StatusOK)
			if !next.Ready || next.ReplyID != target.ReplyID {
				t.Fatalf("reenable changed staged recipient: %+v want %s", next, target.ReplyID)
			}
			markers := []string{original}
			if mode != "closed_witness" {
				markers = append(markers, late)
			}
			f.delivered(t, next.ReplyID, markers...)
			if repeated := f.brain(t, http.StatusOK); repeated.ReplyID != next.ReplyID {
				t.Fatal("completed retry replaced the recipient again")
			}
			f.rt.mu.Lock()
			launches, handoffs = f.rt.workLaunches, f.rt.workHandoffs
			f.rt.mu.Unlock()
			if len(f.processes()) != 2 || launches != beforeLaunches+1 || handoffs != beforeHandoffs+1 {
				t.Fatalf("retry starts=%d launches=%d handoffs=%d", len(f.processes()), launches, handoffs)
			}
		})
	}
}

func TestCompanionPooledPublicationSharesDisableFence(t *testing.T) {
	for _, disableFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("disable_first_%v", disableFirst), func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			f.begin(t, prev)
			st, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
				CompanionRole: mcp.CompanionRoleWork, CompanionHandoffSource: prev.ReplyID,
			})
			if err != nil {
				t.Fatal(err)
			}
			target, _ := f.agents.CompanionRecord(st.ID)
			f.rt.mu.Lock()
			h := f.rt.workHandoff
			h.target = target.ReplyID
			f.rt.mu.Unlock()
			// Hold launch while exercising both orders of the immediate fence.
			// Disable must finish here without waiting for that launch lock.
			f.rt.workLaunchMu.Lock()
			if disableFirst {
				f.rt.OnCompanionDisabled()
			}
			f.rt.publishHandoff(f.daemon, h, target)
			if !disableFirst {
				f.rt.OnCompanionDisabled()
			}
			f.rt.workLaunchMu.Unlock()
			companionPooledJoin(t, "publication and disable callbacks drain", f.rt.wg.Wait)
			wantID := prev.ReplyID
			if !disableFirst {
				wantID = target.ReplyID
			}
			f.rt.mu.Lock()
			published, id := h.published, f.rt.workReplyID
			f.rt.mu.Unlock()
			if published == disableFirst || id != wantID || f.daemon.CompanionBrainReplyID() != wantID {
				t.Fatalf("publication race winner: published=%v id=%s want %s", published, id, wantID)
			}
			f.assertStopped(t, target.ReplyID, 1)
			if f.cuts.Load() != 0 {
				t.Fatal("publication-only race wrote an activation audit cut")
			}
		})
	}
}

type companionPooledMail struct {
	*mcp.LeadMailbox
	drainMu sync.Mutex
	// Configured only while no CommitCompanionHandoff call is running.
	transfer func(string, string, string, []string) error
}

func (m *companionPooledMail) DrainRingOrdered(root, key string, relation func(string) string) ([]wsagent.ClaimedMail, error) {
	m.drainMu.Lock()
	defer m.drainMu.Unlock()
	mail, err := m.LeadMailbox.DrainRingOrdered(root, key, relation)
	return mail, err
}

func (m *companionPooledMail) TransferMail(op, source, target string, claimed []string) error {
	if m.transfer != nil {
		return m.transfer(op, source, target, claimed)
	}
	return m.LeadMailbox.TransferMail(op, source, target, claimed)
}

func TestCompanionPooledRawMailboxTail(t *testing.T) {
	for _, fault := range []string{"none", "transfer_retry", "transfer_restart", "transferred_restart"} {
		t.Run(fault, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			if _, err := f.agents.BeginCompanionHandoff(prev.ReplyID); err != nil {
				t.Fatal(err)
			}
			store := (wsmailbox.Paths{}).Store()
			post := func(id, marker string) {
				t.Helper()
				if err := store.PostSystem(id, "fixture", marker, time.Now()); err != nil {
					t.Error(err)
				}
				wswake.Mailbox.Wake()
			}
			waitHeldMail := func(id, marker string) {
				t.Helper()
				wstestutil.Wait(t, "staged record claims "+marker, func() (bool, string) {
					rec, ok := f.agents.CompanionRecord(id)
					return ok && strings.Contains(strings.Join(rec.Mail, "\n"), marker), fmt.Sprintf("mail=%q", rec.Mail)
				})
			}
			post(prev.ReplyID, "claimed-before-witness")
			waitHeldMail(prev.ReplyID, "claimed-before-witness")
			st, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
				Model: "next-model", CompanionRole: mcp.CompanionRoleWork,
				CompanionSystemPrompt: "replacement fixture", CompanionHandoffSource: prev.ReplyID,
			})
			if err != nil {
				t.Fatal(err)
			}
			post(st.ID, "target-own-mail")
			waitHeldMail(st.ID, "target-own-mail")
			// Publication runs on the source actor, after the final stage/drain.
			// A raw store post joins neither input-admission fence.
			published := 0
			publish := func() {
				published++
				if published == 1 {
					post(prev.ReplyID, "raw-publication-tail")
				}
			}
			f.closeTail = func(id string) {
				if id == prev.ReplyID {
					post(id, "raw-close-hook-tail")
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			transfers := 0
			f.mail.transfer = func(op, source, target string, claimed []string) error {
				transfers++
				if op != "" || source != prev.ReplyID || target != st.ID || len(claimed) != 0 {
					t.Errorf("tail transfer arguments=%q %q %q %q", op, source, target, claimed)
				}
				if f.agents.IsConversationOpen(source) || !f.agents.IsCompanionHandoffHeld(target) {
					t.Error("tail transfer ran before close or after target activation")
				}
				if fault == "transfer_retry" || fault == "transfer_restart" {
					return errors.New("fixture tail transfer failure")
				}
				if err := f.mail.LeadMailbox.TransferMail(op, source, target, claimed); err != nil {
					return err
				}
				if fault == "transferred_restart" {
					cancel() // Interrupt after atomic transfer, before activation.
				}
				return nil
			}
			err = f.agents.CommitCompanionHandoff(ctx, prev.ReplyID, st.ID, nil, publish)
			if transfers != 1 || published != 1 {
				t.Fatalf("transfers=%d publications=%d err=%v", transfers, published, err)
			}
			if fault != "none" {
				if err == nil || !f.agents.IsCompanionHandoffHeld(st.ID) || len(f.processes()) != 1 {
					t.Fatalf("failed transfer activated target: err=%v held=%v starts=%d", err, f.agents.IsCompanionHandoffHeld(st.ID), len(f.processes()))
				}
				sourceQueue, qerr := store.ReplyQueue(prev.ReplyID)
				want := 2
				if fault == "transferred_restart" {
					want = 0
					// Replay must keep mail already claimed into the held target.
					waitHeldMail(st.ID, "raw-publication-tail")
					waitHeldMail(st.ID, "raw-close-hook-tail")
				}
				if qerr != nil || len(sourceQueue) != want {
					t.Fatalf("source tail=%+v want=%d err=%v", sourceQueue, want, qerr)
				}
				f.mail.transfer = nil
				if strings.HasSuffix(fault, "_restart") {
					companionPooledJoin(t, "close before mailbox-tail replay", f.close)
					if err := wsmailbox.ClosePersistent(); err != nil {
						t.Fatal(err)
					}
					wsmailbox.EnablePersistent()
					f.start(t)
					store = (wsmailbox.Paths{}).Store()
					// StartDaemon already restored the runner and its staged actors.
				}
				target, ok := f.agents.CompanionHandoffDestination(prev.ReplyID)
				if !ok || target.ReplyID != st.ID {
					t.Fatalf("retry destination=%+v found=%v", target, ok)
				}
				f.mail.transfer = func(op, source, target string, claimed []string) error {
					f.mail.drainMu.Lock()
					defer f.mail.drainMu.Unlock()
					transfers++
					terr := f.mail.LeadMailbox.TransferMail(op, source, target, claimed)
					dq, de := store.ReplyQueue(target)
					if terr == nil && fault != "transferred_restart" {
						if de != nil || len(dq) != 2 || dq[0].Content != "raw-publication-tail" || dq[1].Content != "raw-close-hook-tail" {
							t.Errorf("replay tail missing before destination claim: queue=%+v err=%v", dq, de)
						}
					}
					return terr
				}
				err = f.agents.CommitCompanionHandoff(context.Background(), prev.ReplyID, st.ID, nil, publish)
				if transfers != 2 {
					t.Fatalf("replay transfers=%d want=2", transfers)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			f.delivered(t, st.ID, "claimed-before-witness", "target-own-mail", "raw-publication-tail", "raw-close-hook-tail")
			if err := f.agents.CommitCompanionHandoff(context.Background(), prev.ReplyID, st.ID, nil, publish); err != nil {
				t.Fatal(err)
			}
			if queue, err := store.ReplyQueue(prev.ReplyID); err != nil || len(queue) != 0 {
				t.Fatalf("stranded predecessor mail=%+v err=%v", queue, err)
			}
			for _, text := range f.processes()[0].receivedSends() {
				if strings.Contains(text, "tail") || strings.Contains(text, "claimed-before-witness") {
					t.Fatalf("held mail reached predecessor: %q", text)
				}
			}
			// Completed handoffs do not redirect mail to an old lifetime.
			post(prev.ReplyID, "retired-address-mail")
			if err := f.agents.CommitCompanionHandoff(context.Background(), prev.ReplyID, st.ID, nil, publish); err != nil {
				t.Fatal(err)
			}
			if queue, err := store.ReplyQueue(prev.ReplyID); err != nil || len(queue) != 1 || queue[0].Content != "retired-address-mail" {
				t.Fatalf("retired address was redirected: queue=%+v err=%v", queue, err)
			}
		})
	}
}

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
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	pool   *companionPooledPool
	remote *remoteMailbox
	spec   atomic.Pointer[companionLaunchSpec]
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
	mail := mcp.NewLeadMailbox(f.dir).WithRemote(f.remote, f.remote)
	keys := mcp.NewAgentKeyStore()
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend, reg.ProcessKind = wsagent.WrapDurableBackend(f.backend), wsagent.ProcessDurable
	f.agents = wsagent.NewRunner(wsagent.Options{
		Dir: f.dir, Keys: keys, LeadKeys: keys, Log: io.Discard,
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
		OnCompanionClose: func(role, id, key, reason string) { f.rt.OnCompanionClose(role, id, key, reason) },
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

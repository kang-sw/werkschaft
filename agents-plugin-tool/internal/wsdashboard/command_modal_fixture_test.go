package wsdashboard_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wsusercmd"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The only substituted boundary is the provider process. Admission, keys,
// metadata, turn settlement, transcript rings, indexing, privacy and rendering
// are the production implementations. No installed harness or provider runs.
type commandModalFixture struct {
	root, dir, base, leadA, leadB, miniA, miniB string
	runner                                      *wsagent.Runner
	manager                                     *wsagent.MiniManager
	store                                       *wsmeta.Store
	daemon                                      *wsdashboard.Daemon
	ctrl, cookie                                string
	backend                                     *commandModalBackend
	log                                         *commandModalLog
	source                                      *commandModalBoardSource
	controlServer                               *httptest.Server
	mailCount                                   atomic.Int64
	digestError                                 atomic.Bool
	beforeServe                                 []func(*wsdashboard.Daemon)
}

func newCommandModalFixture(t *testing.T, beforeServe ...func(*wsdashboard.Daemon)) *commandModalFixture {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	f := &commandModalFixture{root: t.TempDir(), dir: t.TempDir(), beforeServe: beforeServe}
	f.source = newCommandModalBoardSource(t)
	// A plain project avoids invoking Git while keeping the real root resolver.
	if err := os.WriteFile(filepath.Join(f.root, "README.md"), []byte("Command modal fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.start(t, 0)
	t.Cleanup(func() {
		if f.controlServer != nil {
			f.controlServer.Close()
		}
		f.daemon.Close()
	})
	for _, dst := range []*string{&f.leadA, &f.leadB} {
		st, err := f.runner.CreateLead("claude", f.root, wsagent.LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		*dst = st.ID
	}
	f.source.owner.Store(f.leadA)
	for _, pair := range []struct {
		lead string
		mini *string
	}{{f.leadA, &f.miniA}, {f.leadB, &f.miniB}} {
		st, err := f.manager.Ensure(context.Background(), pair.lead)
		if err != nil {
			t.Fatal(err)
		}
		*pair.mini = st.MiniReplyID
	}
	f.seedTurn(t, f.leadA, "needle current-session question", "Current session answer.")
	f.seedTurn(t, f.leadB, "needle cross-search transcript", "Other-session cross-search transcript needle cross-session-needle.")
	f.seedMini(t, f.leadA, "Private lookup Alpha", "mini-private-phrase private phrase private-mini-needle. Alpha lookup reply.")
	f.seedMini(t, f.leadB, "Private lookup Beta", "Other mini private reply.")
	f.settle(t)
	f.controlServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", f.base)
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/restart":
			f.restart(t)
		case "/stream", "/visual-stream", "/settle", "/stop":
			f.control(t, strings.TrimPrefix(r.URL.Path, "/"), q.Get("rid"), q.Get("text"))
		case "/digest-error":
			f.digestError.Store(q.Get("on") == "1")
		case "/file-ops":
			_ = json.NewEncoder(w).Encode(wsstate.FileIOCounters())
			return
		case "/mail-count":
			_ = json.NewEncoder(w).Encode(map[string]int64{"count": f.mailCount.Load()})
			return
		case "/barrier":
			f.settle(t)
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	}))
	f.ctrl = f.controlServer.URL
	return f
}

func (f *commandModalFixture) start(t *testing.T, port int) {
	t.Helper()
	f.backend = &commandModalBackend{processes: map[string]*commandModalProcess{}}
	f.log = &commandModalLog{pending: map[string]chan struct{}{}}
	regs := wsagent.BuiltinBackendRegistrations()
	selected := map[string]wsagent.BackendRegistration{}
	for _, name := range []string{"claude", "codex"} {
		reg := regs[name]
		reg.Backend = wsagent.WrapDurableBackend(f.backend)
		reg.ProcessKind = wsagent.ProcessDurable
		selected[name] = reg
	}
	keys := mcp.NewAgentKeyStore()
	f.runner = wsagent.NewRunner(wsagent.Options{
		Dir: f.dir, Keys: keys, LeadKeys: keys, Backends: selected, Log: f.log,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/unused/ws-mcp", Env: map[string]string{}}, nil
		},
	})
	config, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{}, mcp.NewDashboardSessionSource(), nil, nil, selected)
	if err != nil {
		t.Fatal(err)
	}
	var snap *wsmeta.Snapshot
	var userRegistry *wsusercmd.Registry
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: f.dir, Home: f.root, Port: port, Version: "0.55.3",
		Log: io.Discard, Agents: f.runner, Sessions: f.source, Config: config,
		PollInterval: time.Hour, Tracker: commandModalTracker(t),
		BeforeUnlock: func() {
			if userRegistry != nil {
				if err := userRegistry.Close(); err != nil {
					t.Errorf("close user commands: %v", err)
				}
			}
		},
		OnMetaReady: func(_ *wsdashboard.Daemon, store *wsmeta.Store, snapshot *wsmeta.Snapshot) {
			f.store, snap = store, snapshot
		},
		OnAgentsReady: func(d *wsdashboard.Daemon) {
			for _, initialize := range f.beforeServe {
				initialize(d)
			}
			f.manager = wsagent.NewMiniManager(f.runner, f.store, commandModalResolve)
			if err := f.manager.LoadFromSnapshot(snap); err != nil {
				t.Fatal(err)
			}
			f.runner.SetMiniManager(f.manager)
			var err error
			userRegistry, err = wsusercmd.Open(filepath.Join(f.dir, wsusercmd.StoreName), d.UserCommandsChanged)
			if err != nil {
				t.Fatal(err)
			}
			if len(userRegistry.List("", f.root)) == 0 {
				if _, err := userRegistry.CreateUser(f.root, wsusercmd.Input{ID: "fixture-context", Label: "Fixture context", Description: "Inspect fixture context", Line: "printf command-modal-context"}); err != nil {
					t.Fatal(err)
				}
			}
			d.SetUserCommands(&commandModalUserCommands{reg: userRegistry, runner: f.runner})
			d.SetComposerExec(commandModalComposer{runner: f.runner})
			d.SetMiniAssistant(&commandModalMiniAdapter{manager: f.manager}, func(ctx context.Context, rid, text string) (string, error) {
				if f.digestError.Load() {
					return "", errors.New("fixture digest delivery failed")
				}
				now := time.Now()
				if err := (wsmailbox.Paths{}).Store().PostSystem(rid, "mini-assistant", text, now); err != nil {
					return "", err
				}
				f.mailCount.Add(1)
				return now.UTC().Format(time.RFC3339Nano), nil
			})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.daemon = d
	f.base = "http://127.0.0.1:" + strconv.Itoa(d.Endpoint().Port)
	// Exercise the public login exchange once. Requests reuse its ordinary
	// cookie; measuring a request must not include a second auth request.
	link, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"code": u.Query().Get("login"), "next": "/"})
	req := httptest.NewRequest(http.MethodPost, f.base+"/auth/exchange", strings.NewReader(string(body)))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Origin", f.base)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	d.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK || len(res.Result().Cookies()) == 0 {
		t.Fatalf("fixture auth = %d %s", res.Code, res.Body)
	}
	f.cookie = res.Result().Cookies()[0].Value
	wstestutil.WaitSignal(t, "daemon initial index refresh", d.InitialRefreshDone())
}

func (f *commandModalFixture) request(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, f.base+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Origin", f.base)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "ws_dashboard_localhost", Value: f.cookie})
	res := httptest.NewRecorder()
	f.daemon.Handler().ServeHTTP(res, req)
	return res
}

// An ordered diagnostic marker crosses the durable adapter and runner loop.
// Index.Settle then joins queued rereads, including work enqueued while joining.
// No quiet-window sleep or metadata mutation establishes this fence.
func (f *commandModalFixture) drain(t *testing.T) {
	t.Helper()
	f.backend.mu.Lock()
	processes := make(map[string]*commandModalProcess, len(f.backend.processes))
	for rid, p := range f.backend.processes {
		processes[rid] = p
	}
	f.backend.mu.Unlock()
	for rid, p := range processes {
		select {
		case <-p.stop:
			continue
		case <-p.done:
			continue
		default:
			f.fence(t, rid, p)
		}
	}
	f.daemon.Index().Settle()
	if audit := f.daemon.AuditStore(); audit != nil {
		if err := audit.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

// Full source refresh is setup work; measurement joins only already queued work
// with drain so a post-action fence cannot introduce fresh reads.
func (f *commandModalFixture) settle(t *testing.T) {
	t.Helper()
	f.drain(t)
	f.daemon.Index().Refresh()
	f.daemon.Index().Settle()
}

func (f *commandModalFixture) restart(t *testing.T) {
	t.Helper()
	f.settle(t)
	before := map[string]wsagent.MiniState{}
	for _, owner := range []string{f.leadA, f.leadB} {
		st, err := f.manager.State(context.Background(), owner)
		if err != nil {
			t.Fatal(err)
		}
		before[owner] = st
	}
	port := f.daemon.Endpoint().Port
	f.daemon.Close()
	f.start(t, port)
	for owner, prior := range before {
		st, err := f.manager.State(context.Background(), owner)
		if err != nil || st.MiniReplyID != prior.MiniReplyID ||
			st.ExplicitHarness != prior.ExplicitHarness || st.ExplicitProvider != prior.ExplicitProvider ||
			st.ExplicitModel != prior.ExplicitModel || st.ExplicitEffort != prior.ExplicitEffort {
			t.Fatalf("restart mapping %s: before=%+v after=%+v err=%v", owner, prior, st, err)
		}
	}
	f.settle(t)
}

func (f *commandModalFixture) process(t *testing.T, rid string) *commandModalProcess {
	t.Helper()
	var p *commandModalProcess
	wstestutil.Wait(t, "controlled process accepts a turn for "+rid, func() (bool, string) {
		f.backend.mu.Lock()
		p = f.backend.processes[rid]
		f.backend.mu.Unlock()
		if p == nil {
			return false, "process not started"
		}
		select {
		case <-p.stop:
			return false, "previous process stopped; awaiting replacement"
		case <-p.done:
			return false, "previous process closed; awaiting replacement"
		default:
			return p.sends.Load() > 0, "live process awaiting turn admission"
		}
	})
	return p
}

func (f *commandModalFixture) emit(t *testing.T, rid string, ev wsagent.Event) {
	t.Helper()
	p := f.process(t, rid)
	accepted := make(chan struct{})
	select {
	case p.input <- commandModalOutput{event: ev, accepted: accepted}:
	case <-p.done:
		t.Fatalf("process %s stopped before output", rid)
	}
	wstestutil.WaitSignal(t, "runner accepted controlled output "+rid, accepted)
	// WrapDurableBackend has an intermediate event buffer: provider receipt
	// alone is insufficient. The following ordered notice joins the runner.
	f.fence(t, rid, p)
}

func (f *commandModalFixture) fence(t *testing.T, rid string, p *commandModalProcess) {
	t.Helper()
	marker := fmt.Sprintf("command-modal-fence-%d", f.log.next.Add(1))
	done := make(chan struct{})
	f.log.mu.Lock()
	f.log.pending[marker] = done
	f.log.mu.Unlock()
	select {
	case p.input <- commandModalOutput{event: wsagent.Event{Notice: marker}}:
	case <-p.done:
		t.Fatalf("process %s stopped before fence", rid)
	}
	wstestutil.WaitSignal(t, "runner drained controlled events "+rid, done)
}

// Notices are ordinary backend diagnostics consumed in order by conv.handle.
// Observing one here leaves model, transcript and persisted state untouched.
type commandModalLog struct {
	mu      sync.Mutex
	next    atomic.Int64
	pending map[string]chan struct{}
}

func (l *commandModalLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for marker, done := range l.pending {
		if strings.Contains(string(p), ": "+marker+"\n") {
			close(done)
			delete(l.pending, marker)
		}
	}
	return len(p), nil
}

func (f *commandModalFixture) control(t *testing.T, op, rid, text string) {
	t.Helper()
	if rid == "" {
		rid = f.miniA
	}
	if rid == f.leadA || rid == f.leadB {
		if st, err := f.manager.State(context.Background(), rid); err == nil && st.MiniReplyID != "" {
			rid = st.MiniReplyID
		}
	}
	switch op {
	case "visual-stream":
		f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{
			json.RawMessage(`{"seq":1,"toolNames":["ws.fs.read"],"callCount":1,"startedAt":100,"endedAt":200}`),
		}}})
		f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "<ws:view><v:card title=\"Mini lookup\">Read-only workspace context verified.</v:card></ws:view>", Final: true}})
		f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text}})
	case "stream":
		f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text}})
	case "settle":
		if text != "" {
			f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}})
		}
		f.emit(t, rid, wsagent.Event{TurnEnd: true})
		wstestutil.Wait(t, "controlled turn settled "+rid, func() (bool, string) {
			st, err := f.runner.Get(rid)
			return err == nil && st.Status == wsagent.StatusIdle, fmt.Sprintf("%+v %v", st, err)
		})
	case "stop":
		if _, err := f.runner.Stop(rid); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown fixture operation %q", op)
	}
	f.settle(t)
}

const commandModalMiniView = `<ws:view>
<v:card title="Mini fixture view">Mini lookup table</v:card>
<v:mermaid height="320" title="Mini lookup diagram">
flowchart LR
 A[Lookup] --> B[Answer]
 <v:node for="A" title="Lookup">Mini fullscreen detail.</v:node>
</v:mermaid>
</ws:view>`

func (f *commandModalFixture) seedTurn(t *testing.T, rid, prompt, reply string) {
	t.Helper()
	if _, err := f.runner.Send(rid, prompt); err != nil {
		t.Fatal(err)
	}
	f.emit(t, rid, wsagent.Event{SessionID: "native-" + rid})
	f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: reply, Final: true}})
	f.emit(t, rid, wsagent.Event{TurnEnd: true})
}

func (f *commandModalFixture) seedMini(t *testing.T, owner, prompt, reply string) {
	t.Helper()
	st, err := f.manager.Send(context.Background(), owner, prompt)
	if err != nil {
		t.Fatal(err)
	}
	rid := st.MiniReplyID
	f.emit(t, rid, wsagent.Event{SessionID: "native-" + rid})
	f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{
		json.RawMessage(`{"seq":1,"toolNames":["ws.fs.read"],"callCount":1,"startedAt":100,"endedAt":200}`),
	}}})
	f.emit(t, rid, wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: reply + "\n\n" + commandModalMiniView, Final: true}})
	f.emit(t, rid, wsagent.Event{TurnEnd: true})
}

type commandModalOutput struct {
	event    wsagent.Event
	accepted chan struct{}
}

type commandModalProcess struct {
	events chan wsagent.Event
	input  chan commandModalOutput
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once
	sends  atomic.Int64
}

func newCommandModalProcess() *commandModalProcess {
	p := &commandModalProcess{
		events: make(chan wsagent.Event), input: make(chan commandModalOutput, 16),
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		defer close(p.events)
		for {
			select {
			case <-p.stop:
				return
			case out := <-p.input:
				select {
				case p.events <- out.event:
					if out.accepted != nil {
						close(out.accepted)
					}
				case <-p.stop:
					return
				}
			}
		}
	}()
	return p
}

func (p *commandModalProcess) Events() <-chan wsagent.Event { return p.events }
func (p *commandModalProcess) Send(string) error {
	select {
	case <-p.done:
		return errors.New("controlled process closed")
	default:
		p.sends.Add(1)
		return nil
	}
}
func (p *commandModalProcess) Interrupt() error {
	select {
	case p.input <- commandModalOutput{event: wsagent.Event{TurnEnd: true}}:
		return nil
	case <-p.done:
		return errors.New("controlled process closed")
	}
}
func (*commandModalProcess) SetModel(string) error  { return nil }
func (*commandModalProcess) SetEffort(string) error { return nil }
func (p *commandModalProcess) Close() error {
	p.once.Do(func() { close(p.stop) })
	<-p.done
	return nil
}

type commandModalBackend struct {
	mu        sync.Mutex
	processes map[string]*commandModalProcess
}

func (b *commandModalBackend) Start(_ context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	p := newCommandModalProcess()
	b.mu.Lock()
	b.processes[filepath.Base(spec.Dir)] = p
	b.mu.Unlock()
	return p, nil
}

func commandModalResolve(ctx context.Context, explicit, lead, key string) (wsagent.MiniResolvedTier, error) {
	if err := ctx.Err(); err != nil {
		return wsagent.MiniResolvedTier{}, err
	}
	if key == "" {
		return wsagent.MiniResolvedTier{}, errors.New("owning lead key missing")
	}
	h := explicit
	if h == "" {
		h = lead
	}
	if h != "claude" && h != "codex" {
		return wsagent.MiniResolvedTier{}, &wsagent.MiniUnavailableError{
			Code: "mini_harness_unavailable", Harness: h, Message: "Fixture harness is unavailable; choose Claude or Codex.",
		}
	}
	return wsagent.MiniResolvedTier{Harness: h, Model: h + "-small", Effort: "low"}, nil
}

// This adapter mirrors cmd/ws-mcp/dashboard_mini.go without importing main.
// Resolution is already resident; its State path performs no refresh or I/O.
type commandModalMiniAdapter struct{ manager *wsagent.MiniManager }

func commandModalMiniError(err error) error {
	var detail *wsagent.MiniUnavailableError
	if errors.As(err, &detail) {
		return &wsdashboard.MiniChatUnavailable{Code: detail.Code, Harness: detail.Harness, Message: detail.Message}
	}
	return err
}
func (a *commandModalMiniAdapter) state(st wsagent.MiniState, err error) (wsdashboard.MiniChatState, error) {
	out := wsdashboard.MiniChatState{
		LeadReplyID: st.LeadReplyID, MiniReplyID: st.MiniReplyID, Active: st.Active, Running: st.Running,
		Explicit:           wsdashboard.MiniChatSelection{Harness: st.ExplicitHarness, Provider: st.ExplicitProvider, Model: st.ExplicitModel, Effort: st.ExplicitEffort},
		Resolved:           wsdashboard.MiniChatSelection{Harness: st.Resolved.Harness, Provider: st.Resolved.Provider, Model: st.Resolved.Model, Effort: st.Resolved.Effort},
		AvailableHarnesses: a.AvailableHarnesses(),
	}
	if st.Unavailable != nil {
		out.Unavailable = &wsdashboard.MiniChatUnavailable{Code: st.Unavailable.Code, Harness: st.Unavailable.Harness, Message: st.Unavailable.Message}
	}
	return out, commandModalMiniError(err)
}
func (a *commandModalMiniAdapter) State(ctx context.Context, rid string) (wsdashboard.MiniChatState, error) {
	return a.state(a.manager.State(ctx, rid))
}
func (a *commandModalMiniAdapter) Ensure(ctx context.Context, rid string) (wsdashboard.MiniChatState, error) {
	return a.state(a.manager.Ensure(ctx, rid))
}
func (a *commandModalMiniAdapter) Send(ctx context.Context, rid, prompt string) (wsdashboard.MiniChatState, error) {
	return a.state(a.manager.Send(ctx, rid, prompt))
}
func (a *commandModalMiniAdapter) Stop(ctx context.Context, rid string) error {
	return commandModalMiniError(a.manager.Stop(ctx, rid))
}
func (a *commandModalMiniAdapter) SetHarness(ctx context.Context, rid, harness, provider, model, effort string) (wsdashboard.MiniChatState, error) {
	return a.state(a.manager.SetHarness(ctx, rid, harness, provider, model, effort))
}
func (a *commandModalMiniAdapter) CloseForLead(ctx context.Context, rid string) error {
	return a.manager.CloseForLead(ctx, rid)
}
func (a *commandModalMiniAdapter) IsMiniSession(rid string) bool { return a.manager.IsMiniSession(rid) }
func (a *commandModalMiniAdapter) MiniOwnerOf(rid string) (string, bool) {
	return a.manager.MiniOwnerOf(rid)
}
func (a *commandModalMiniAdapter) VerifyMiniOwnership(owner, mini string) error {
	return a.manager.VerifyMiniOwnership(owner, mini)
}
func (*commandModalMiniAdapter) AvailableHarnesses() []string {
	return []string{"claude", "codex", "missing"}
}

var _ wsdashboard.MiniAssistant = (*commandModalMiniAdapter)(nil)

// State is complete immutable history; projection holds only the bounded
// display selection. Explicit closed/history requests use the complete state.
type commandModalBoardSource struct {
	owner      atomic.Value
	state      wswhiteboard.State
	projection *wswhiteboard.BoardDisplayProjection
	db         *wswhiteboard.BoardDB
}

// Limit the initial closed page to avoid reloading evicted neighbors while
// scrolling. Keep the archive alone on the next page so viewport tail reads
// can also be checked against the selected topic.
const modalClosedPage = 2

func newCommandModalBoardSource(t *testing.T) *commandModalBoardSource {
	t.Helper()
	s := &commandModalBoardSource{state: wswhiteboard.State{Seq: 100, Counter: 2542, EntrySeq: 8000, PanelCounter: 2,
		Labels: map[string]string{"alpha-architecture": "Alpha architecture", "alpha-release": "Alpha release", "alpha-context": "Alpha context", "alpha-regression": "Alpha regression"},
	}}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for i, name := range []string{"alpha-architecture", "alpha-release", "alpha-context", "alpha-regression"} {
		s.state.Topics = append(s.state.Topics, wswhiteboard.TopicDoc{Name: name, Changed: i + 1,
			Entries: []wswhiteboard.Entry{{ID: fmt.Sprintf("e%d", i+1), Kind: wswhiteboard.EntryAgent, Text: s.state.Labels[name] + " fixture context.", Recap: s.state.Labels[name], At: at, Seq: i + 1}},
		})
	}
	old := wswhiteboard.TopicDoc{Name: "OlderArchive", Changed: 90}
	// Item cards require immutable system transitions; an agent ItemID alone
	// does not establish a canonical item row in the rendered history.
	old.Entries = append(old.Entries,
		wswhiteboard.Entry{ID: "e95", Kind: wswhiteboard.EntryAgent, Text: "Older fold start.", At: at, Seq: 1},
		wswhiteboard.Entry{ID: "e96", Kind: wswhiteboard.EntryAgent, Text: "SiblingNeedle in the earlier fold.", At: at, Seq: 1},
		wswhiteboard.Entry{ID: "e97", Kind: wswhiteboard.EntryAgent, Role: wswhiteboard.EntryRoleReply, Text: "Separate the two folds.", At: at, Seq: 1},
		wswhiteboard.Entry{ID: "e98", Kind: wswhiteboard.EntrySystem, ItemID: 2542, Text: "Item {{2542}} added [policy]: item2542 Older archive decision", At: at, Seq: 1},
		wswhiteboard.Entry{ID: "e99", Kind: wswhiteboard.EntrySystem, ItemID: 2542, Text: "Item {{2542}} answered [policy]: Preserved", At: at, Seq: 2},
		wswhiteboard.Entry{ID: "e100", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "LegacyPanel", Recap: "LegacyPanel", Text: "LegacyPanel ancient panel context.", At: at, Seq: 3},
		wswhiteboard.Entry{ID: "e101", Kind: wswhiteboard.EntryAgent, Recap: "AncientEntry", Text: "AncientEntry old lookup history.", At: at, Seq: 4})
	// Leave item 2542 beyond both the served tail and automatic viewport fill.
	for i := 0; i < 3*wswhiteboard.DisplayTail; i++ {
		old.Entries = append(old.Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", 102+i), Kind: wswhiteboard.EntryAgent, Role: wswhiteboard.EntryRoleReply,
			Text: fmt.Sprintf("Archive continuation %d.", i), At: at, Seq: 5 + i})
	}
	s.state.Topics = append(s.state.Topics, old)
	s.state.Topics = append(s.state.Topics, wswhiteboard.TopicDoc{Name: "ClosedArchive", Changed: 1, Entries: []wswhiteboard.Entry{
		{ID: "e7655", Kind: wswhiteboard.EntrySystem, ItemID: 2541, Text: "Item {{2541}} added [policy]: item2541 Closed archive decision", At: at, Seq: 1},
		{ID: "e7656", Kind: wswhiteboard.EntryPanel, PanelID: "p2", PanelName: "ClosedPanel", Recap: "ClosedPanel", Text: "ClosedPanel retained archive panel.", At: at, Seq: 2},
		{ID: "e7657", Kind: wswhiteboard.EntryAgent, Recap: "ClosedEntry", Text: "ClosedEntry retained answer for item2541 and e7657.", At: at, Seq: 3},
		{ID: "e7658", Kind: wswhiteboard.EntrySystem, ItemID: 2541, Text: "Item {{2541}} answered [policy]: Retained", At: at, Seq: 4},
	}})
	s.state.Items = []wswhiteboard.Item{
		{ID: 2541, Topic: "ClosedArchive", Class: wswhiteboard.ClassPolicy,
			Title: "item2541 Closed archive decision", Status: wswhiteboard.StatusAnswered, Answer: "Retained", Settled: 1, Changed: 2},
		{ID: 2542, Topic: "OlderArchive", Class: wswhiteboard.ClassPolicy,
			Title: "item2542 Older archive decision", Status: wswhiteboard.StatusAnswered, Answer: "Preserved", Settled: 2, Changed: 2},
	}
	s.state.ClosedTopics = append(s.state.ClosedTopics, "ClosedArchive")
	for i := 0; i < modalClosedPage; i++ {
		name := fmt.Sprintf("Closed filler %02d", i)
		s.state.Topics = append(s.state.Topics, wswhiteboard.TopicDoc{Name: name, Changed: i + 3,
			Entries: []wswhiteboard.Entry{{ID: fmt.Sprintf("e%d", 7800+i), Kind: wswhiteboard.EntryAgent, Text: name, At: at, Seq: i + 3}}})
		s.state.ClosedTopics = append(s.state.ClosedTopics, name)
	}
	db, err := wswhiteboard.OpenBoardDB(t.TempDir(), &s.state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.db = db
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close board: %v", err)
		}
	})
	s.state = *db.State()
	s.projection, _, _ = db.DisplayProjection()
	return s
}

func (s *commandModalBoardSource) owns(reg wsdashboard.Registration) bool {
	owner, _ := s.owner.Load().(string)
	return reg.ReplyID == owner && owner != ""
}

// The fixture owns one immutable board for the entire daemon lifetime. Use
// the same held DB for the production search scan and lazy topic reads.
func (s *commandModalBoardSource) ReadBoardSearch(ctx context.Context, reg wsdashboard.Registration, mode, query string) ([]byte, error) {
	response := wswhiteboard.BoardSearchResponse{Complete: true, Results: []wswhiteboard.BoardSearchHit{}}
	if s.owns(reg) {
		revision := s.db.Revision()
		search := wswhiteboard.NewBoardSearch(mode, query)
		visit := func(read func(*wswhiteboard.BoardDB)) bool {
			read(s.db)
			return true
		}
		if err := wswhiteboard.ScanBoardSearch(ctx, s.db.Instance(), revision, visit, search); err != nil {
			return nil, err
		}
		hits, err := search.Results(ctx)
		if err != nil {
			return nil, err
		}
		response.Revision, response.Results = int(revision), hits
	}
	return json.Marshal(response)
}

func (s *commandModalBoardSource) ReadSession(reg wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return wsdashboard.SessionData{HasBoard: s.owns(reg), Fingerprint: "command-modal-board-v1"}, true, nil
}
func (s *commandModalBoardSource) ReadPage(reg wsdashboard.Registration) (wsdashboard.PageContent, bool, error) {
	if !s.owns(reg) {
		return wsdashboard.PageContent{}, true, nil
	}
	view := wswhiteboard.BuildProjectedView(s.projection, wswhiteboard.ViewInput{ReplyID: reg.ReplyID, LazyHistory: true})
	if extra := view.ClosedNext - modalClosedPage; extra > 0 {
		end := len(view.Topics) - extra
		view.DeferredTopics = append(view.Topics[end:], view.DeferredTopics...)
		view.Topics = view.Topics[:end]
		view.ClosedNext, view.ClosedMore = modalClosedPage, view.ClosedMore+extra
	}
	regions, units, err := wswhiteboard.RenderUnits(view, nil)
	return wsdashboard.PageContent{HasBoard: true, Seq: s.state.Seq, BoardIncarnation: s.state.LoadedAt, Board: regions,
		BoardUnits: wsdashboard.NewBoardUnits(units), BoardTargets: wsdashboard.ProjectedBoardNavigation(s.projection),
		ResolveReferences: s.projection.ReferencesFor, SystemEntries: wsdashboard.ProjectedSystemEntries(s.projection)}, true, err
}
func (s *commandModalBoardSource) ReadClosedTopics(reg wsdashboard.Registration, lang string, from, n int) (template.HTML, bool) {
	if !s.owns(reg) {
		return "", false
	}
	view := wswhiteboard.BuildProjectedView(s.projection, wswhiteboard.ViewInput{ReplyID: reg.ReplyID,
		Closed: &wswhiteboard.ClosedWindow{From: from, N: n}, LazyHistory: false})
	view.Lang = lang
	html, err := wswhiteboard.RenderClosedTopics(view)
	return html, err == nil
}
func (s *commandModalBoardSource) ReadTopicHistory(reg wsdashboard.Registration, _ string, names []string, target string) ([]wswhiteboard.TopicFragment, bool) {
	if !s.owns(reg) {
		return nil, false
	}
	if target != "" {
		for _, topic := range s.state.Topics {
			found := false
			for _, e := range topic.Entries {
				found = found || e.ID == target || e.PanelID == target || (e.ItemID > 0 && target == "item"+strconv.Itoa(e.ItemID)) || (e.ItemID > 0 && target == "item-"+strconv.Itoa(e.ItemID))
			}
			if found {
				names = append(names, topic.Name)
			}
		}
	}
	fragments, err := wswhiteboard.RenderTopicFragments(wswhiteboard.BuildView(&s.state, wswhiteboard.ViewInput{ReplyID: reg.ReplyID}), names)
	return fragments, err == nil
}

func (s *commandModalBoardSource) ReadTopicRange(reg wsdashboard.Registration, lang, name string, query wsdashboard.TopicRangeQuery) (wsdashboard.TopicRange, bool) {
	if !s.owns(reg) {
		return wsdashboard.TopicRange{}, false
	}
	var rows *wswhiteboard.TopicRangeRows
	var held []int
	var err error
	var marker *wsdashboard.TopicRangeFold
	switch {
	case query.FoldFirst > 0:
		rows, _, held, err = s.db.TopicFoldRange(name, query.FoldFirst, query.FoldLast)
		marker = &wsdashboard.TopicRangeFold{First: fmt.Sprint("e", query.FoldFirst), Last: fmt.Sprint("e", query.FoldLast)}
	case query.Stubs:
		rows, _, held, err = s.db.TopicRangeStubs(name, query.Cursor, query.Limit, query.Before)
	default:
		rows, _, held, err = s.db.TopicRange(name, query.Cursor, query.Limit, query.Before)
	}
	if err != nil || rows == nil {
		return wsdashboard.TopicRange{}, false
	}
	html, err := wswhiteboard.RenderRangeRows(rows, wswhiteboard.ViewInput{ReplyID: reg.ReplyID, Held: held}, lang)
	if err != nil {
		return wsdashboard.TopicRange{}, false
	}
	meta := rows.Metadata()
	return wsdashboard.TopicRange{Topic: name, RowsHTML: html, Fold: marker, FirstSeq: rows.FirstSeq, LastSeq: rows.LastSeq, Remaining: rows.Remaining, Incarnation: meta.LoadedAt, Revision: meta.Seq}, true
}
func (s *commandModalBoardSource) ReadTopicTail(reg wsdashboard.Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	if !s.owns(reg) {
		return nil, false
	}
	projection, _, held, err := s.db.HistoryTopics(names, limit)
	if err != nil {
		return nil, false
	}
	view := wswhiteboard.BuildProjectedView(projection, wswhiteboard.ViewInput{ReplyID: reg.ReplyID, Held: held, LazyHistory: true})
	view.Lang = lang
	fragments, err := wswhiteboard.RenderTopicTailFragmentsReuse(view, names, nil)
	return fragments, err == nil
}
func (s *commandModalBoardSource) ReadTopicEntry(reg wsdashboard.Registration, lang, name, entry string) (wsdashboard.TopicEntry, bool) {
	if !s.owns(reg) {
		return wsdashboard.TopicEntry{}, false
	}
	rows, _, held, err := s.db.TopicEntryBody(name, entry)
	if err != nil || rows == nil {
		return wsdashboard.TopicEntry{}, false
	}
	html, err := wswhiteboard.RenderEntryBody(rows, wswhiteboard.ViewInput{ReplyID: reg.ReplyID, Held: held}, lang)
	if err != nil {
		return wsdashboard.TopicEntry{}, false
	}
	meta := rows.Metadata()
	return wsdashboard.TopicEntry{Topic: name, Entry: entry, BodyHTML: html, Incarnation: meta.LoadedAt, Revision: meta.Seq}, true
}

// The command-layer adapter selects roots through the real runner. Registry
// list/get/revision requests read resident state; writes use its held store.
type commandModalUserCommands struct {
	reg    *wsusercmd.Registry
	runner *wsagent.Runner
}

func (u *commandModalUserCommands) root(rid string) (string, error) {
	_, root, err := u.runner.ComposerRoot(rid)
	return root, err
}
func (u *commandModalUserCommands) List(rid string) ([]wsusercmd.Command, string, error) {
	root, err := u.root(rid)
	if err != nil {
		return nil, "", err
	}
	commands, rev := u.reg.Snapshot(rid, root)
	return commands, rev, nil
}
func (u *commandModalUserCommands) Get(rid, source, id string) (wsusercmd.Command, string, bool, error) {
	root, err := u.root(rid)
	if err != nil {
		return wsusercmd.Command{}, "", false, err
	}
	command, ok := u.reg.GetBySource(rid, root, source, id)
	return command, root, ok, nil
}
func (u *commandModalUserCommands) Create(rid string, in wsusercmd.Input) (wsusercmd.Command, error) {
	root, err := u.root(rid)
	if err != nil {
		return wsusercmd.Command{}, err
	}
	in.Cwd, err = wsusercmd.ValidateWorktreeCwd(root, in.Cwd)
	if err != nil {
		return wsusercmd.Command{}, err
	}
	return u.reg.CreateUser(root, in)
}
func (u *commandModalUserCommands) PatchIf(rid, source, id string, rev int64, patch wsusercmd.Patch) (wsusercmd.Command, error) {
	root, err := u.root(rid)
	if err != nil {
		return wsusercmd.Command{}, err
	}
	if patch.Cwd != nil {
		checked, err := wsusercmd.ValidateWorktreeCwd(root, *patch.Cwd)
		if err != nil {
			return wsusercmd.Command{}, err
		}
		patch.Cwd = &checked
	}
	return u.reg.PatchIf(rid, root, source, id, rev, patch)
}
func (u *commandModalUserCommands) RemoveIf(rid, source, id string, rev int64) error {
	root, err := u.root(rid)
	if err != nil {
		return err
	}
	return u.reg.RemoveIfSource(rid, root, source, id, rev)
}
func (u *commandModalUserCommands) Revision(rid string) string {
	root, err := u.root(rid)
	if err != nil {
		return ""
	}
	return u.reg.RevisionFor(rid, root)
}

// User-command reads share the composer's authority gate. Only that gate is
// needed here; shell execution belongs to the separate exec fixtures.
type commandModalComposer struct{ runner *wsagent.Runner }

func (c commandModalComposer) Root(reply string) (string, uint64, error) {
	g, e := c.Open(reply)
	return "", g, e
}

func (c commandModalComposer) Open(rid string) (uint64, error) {
	return c.runner.ComposerOpen(rid)
}
func (commandModalComposer) Launch(context.Context, <-chan struct{}, wsdashboard.ComposerLaunch) (wsdashboard.ComposerJob, error) {
	return wsdashboard.ComposerJob{}, errors.New("command modal fixture does not launch shell jobs")
}
func (commandModalComposer) Job(string, string) (wsdashboard.ComposerJob, error) {
	return wsdashboard.ComposerJob{}, errors.New("command modal fixture has no shell jobs")
}
func (commandModalComposer) Hand(string, uint64, string, string) error {
	return errors.New("command modal fixture has no shell receipts")
}

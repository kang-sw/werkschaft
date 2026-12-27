package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests exercise daemon composition through real hosted turns and MCP /
// HTTP transports. Only the harness, one-shot model replies and elapsed time
// are controlled by the fixture; lifecycle admission and dispatch are real.
type alarmE2EPool struct {
	mu       sync.Mutex
	requests []wsagent.EphemeralRequest
	reply    string
	run      func(context.Context) (string, error)
}

func (*alarmE2EPool) SupportsHarness(h string) bool { return h == wsagent.BackendClaude }
func (p *alarmE2EPool) Execute(ctx context.Context, req wsagent.EphemeralRequest) (string, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	run, reply := p.run, p.reply
	p.mu.Unlock()
	if run != nil {
		return run(ctx)
	}
	return reply, nil
}
func (p *alarmE2EPool) snapshot() []wsagent.EphemeralRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]wsagent.EphemeralRequest(nil), p.requests...)
}
func (p *alarmE2EPool) suspect(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reply = fmt.Sprintf(`{"suspected":[{"alarm_id":%q,"urgency":"alarm","reason":"completed","evidence":"latest reply"}]}`, id)
}

type alarmE2ETimer struct {
	fire    func()
	stopped bool
}
type alarmE2EClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*alarmE2ETimer
}

func (c *alarmE2EClock) read() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *alarmE2EClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
func (c *alarmE2EClock) after(d time.Duration, f func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d != wsalarm.DefaultDebounceDelay {
		panic("unexpected debounce duration")
	}
	t := &alarmE2ETimer{fire: f}
	c.timers = append(c.timers, t)
	return func() { c.mu.Lock(); defer c.mu.Unlock(); t.stopped = true }
}

// Calling even stopped callbacks proves invalidation at the callback boundary,
// rather than relying on absence of a real timer firing during an observation.
func (c *alarmE2EClock) flush() {
	c.mu.Lock()
	timers := c.timers
	c.timers = nil
	c.mu.Unlock()
	for _, t := range timers {
		t.fire()
	}
}
func (c *alarmE2EClock) count() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.timers) }

type alarmE2EFixture struct {
	t                              *testing.T
	root, id, key, ring, base, dir string
	runner                         *wsagent.Runner
	backend                        *companionTestBackend
	proc                           *companionTestProc
	boards                         *mcp.WhiteboardStores
	alarms                         *userAlarms
	host                           *userAlarmsHost
	daemon                         *wsdashboard.Daemon
	server                         *mcp.Server
	keys                           *mcp.AgentKeyStore
	pool                           *alarmE2EPool
	clock                          *alarmE2EClock
	idle                           chan wsagent.LeadIdleSnapshot
	settled                        chan wsagent.LeadTurnSnapshot
	busy                           chan struct{}
	sends                          chan string
	cookie                         *http.Cookie
	client                         *http.Client
}

func alarmE2EReceive[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatalf("waiting for %s", what)
	}
	var zero T
	return zero
}

func newAlarmE2E(t *testing.T) *alarmE2EFixture {
	t.Helper()
	cache, config, dir, root := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	f := &alarmE2EFixture{t: t, root: root, backend: &companionTestBackend{}, boards: mcp.NewWhiteboardStores(dir, io.Discard), host: &userAlarmsHost{}, pool: &alarmE2EPool{reply: `{"suspected":[]}`}, clock: &alarmE2EClock{now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}, idle: make(chan wsagent.LeadIdleSnapshot, 32), settled: make(chan wsagent.LeadTurnSnapshot, 32), busy: make(chan struct{}, 32), sends: make(chan string, 32)}
	f.dir = dir
	f.keys = mcp.NewAgentKeyStore(f.boards)
	cfg := wsconfig.Options{ConfigHome: config, CacheHome: cache}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", "test-small", wsagent.BackendClaude, "low"); err != nil {
		t.Fatal(err)
	}
	// Assertions cover alarm and user payloads, not the mail ambient trailer.
	f.backend.handler = func(_ *companionTestProc, text string) { f.sends <- wsmailbox.StripMailAmbient(text) }
	regs := wsagent.BuiltinBackendRegistrations()
	reg := regs[wsagent.BackendClaude]
	reg.Backend = wsagent.WrapDurableBackend(f.backend)
	reg.ProcessKind = wsagent.ProcessDurable
	regs[wsagent.BackendClaude] = reg
	f.runner = wsagent.NewRunner(wsagent.Options{Dir: dir, Config: cfg, Keys: f.keys, LeadKeys: f.keys, Backends: regs, Now: f.clock.read, Log: io.Discard,
		WSMCP:             func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "unused"}, nil },
		DaemonMCP:         func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{}, nil },
		OnLeadBusy:        func(id string) { f.host.onLeadBusy(id); f.busy <- struct{}{} },
		OnLeadTurnSettled: func(id string, s wsagent.LeadTurnSnapshot) { f.host.onLeadTurnSettled(id, s); f.settled <- s },
		OnLeadIdle:        func(id string, s wsagent.LeadIdleSnapshot) { f.host.onLeadIdle(id, s); f.idle <- s },
		OnLeadClosed:      f.host.onLeadClosed,
	})
	var err error
	f.daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "test", Log: io.Discard, Agents: f.runner, Sessions: mcp.NewDashboardSessionSource(nil), PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.daemon.Close()
		f.host.close(io.Discard)
		if err := f.boards.Close(); err != nil {
			t.Error(err)
		}
	})
	f.base = fmt.Sprintf("http://127.0.0.1:%d", f.daemon.Endpoint().Port)
	f.runner.SetEndpoint(f.base)
	f.client = &http.Client{Timeout: time.Until(wstestutil.WaitDeadline(t))}
	resp := f.http(http.MethodPost, "/auth/cookie", "", false)
	var cookie struct{ Name, Value string }
	f.decode(resp, &cookie, http.StatusOK)
	f.cookie = &http.Cookie{Name: cookie.Name, Value: cookie.Value}
	st, err := f.runner.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{WhiteboardFirst: new(bool)})
	if err != nil {
		t.Fatal(err)
	}
	f.id = st.ID
	rec, ok := f.runner.RecordByReplyID(f.id)
	if !ok {
		t.Fatal("missing hosted lead record")
	}
	// The runner canonicalizes macOS /var symlinks. Board authority is keyed
	// by that canonical root, so every fixture participant must use it too.
	root, f.root = rec.Root, rec.Root
	f.key = rec.WSKey
	_, f.ring, ok = f.runner.TopLevelLeadTarget(f.id)
	if !ok {
		t.Fatal("lead target refused")
	}
	unpin := wslive.PinRing(f.ring)
	t.Cleanup(func() {
		if err := unpin(); err != nil {
			t.Error(err)
		}
	})
	history, err := wsalerthistory.Open(filepath.Join(dir, wsalerthistory.StoreName), wsalerthistory.WithOnChange(f.daemon.AlertHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	f.host.history.Store(history)
	f.daemon.SetAlertHistory(history)
	f.alarms, err = openUserAlarms(dir, alarmTargets{f.runner}, f.boards, f.daemon.UserAlarmsChanged, f.daemon.RecordAlarmsCancelled, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// Open the real store with the controlled cooldown clock. No database has
	// been created at this point, so replacing the fresh lazy handle is safe.
	if err = f.alarms.store.Close(); err != nil {
		t.Fatal(err)
	}
	f.alarms.store, err = wsalarm.Open(filepath.Join(dir, wsalarm.StoreName), wsalarm.WithClock(f.clock.read), wsalarm.WithOnChange(f.daemon.UserAlarmsChanged))
	if err != nil {
		t.Fatal(err)
	}
	f.alarms.watcher = wsalarm.NewWatcher(wsalarm.WatcherOptions{Store: f.alarms.store, AfterFunc: f.clock.after, BoardVersion: f.boards.AuditVersion,
		OnPurged: func(id string, purged []wsalarm.Alarm) {
			f.alarms.recordCancelled(id, wsalerthistory.ReasonSessionClosed, purged)
		},
		BoardSnapshot: func(root, id string) ([]byte, error) {
			b, _, e := f.boards.AuditSnapshotNoActivity(root, id, "")
			return b, e
		},
		ActiveChildren: func(id string) []wsalarm.ChildSummary {
			cs := f.runner.ActiveChildrenSummary(id)
			out := make([]wsalarm.ChildSummary, len(cs))
			for i, c := range cs {
				out[i] = wsalarm.ChildSummary{ReplyID: c.ReplyID, Label: c.Label, State: c.State}
			}
			return out
		},
		RunStage1: func(ctx context.Context, root, id, harness, prompt, system string, schema json.RawMessage) (string, error) {
			return f.runner.RunAlarmWatcher(ctx, f.pool, root, id, harness, prompt, system, schema)
		},
		DeliverCheck: f.runner.DeliverAlarmCheck,
	})
	f.host.alarms.Store(f.alarms)
	f.daemon.SetUserAlarms(f.alarms)
	f.daemon.SetAlarmDisarmer(f.alarms.Disarm)
	ph := &proxyHost{}
	ph.live.Store(f.daemon)
	f.server = mcp.NewServerWithOptions(mcp.ServerOptions{Root: root, BoardOwner: true, Boards: f.boards, UserAlerts: ph, RecordReader: f.runner, Agents: f.runner, Diag: io.Discard})
	t.Cleanup(f.server.Close)
	f.send("initial external input")
	wstestutil.Wait(t, "fake hosted process started", func() (bool, string) {
		ps := f.backend.procsFor("")
		if len(ps) > 0 {
			f.proc = ps[0]
			return true, "started"
		}
		return false, "not started"
	})
	f.finish("initial reply", true)
	callServerTool(t, f.server, 1, f.key, "whiteboard.update", map[string]any{"commands": `<wb:topic name="results" label="Results"><wb:log>Waiting for evidence</wb:log></wb:topic>`})
	return f
}

func (f *alarmE2EFixture) http(method, path, body string, auth bool) *http.Response {
	f.t.Helper()
	req, err := http.NewRequest(method, f.base+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if auth {
		req.AddCookie(f.cookie)
		req.Header.Set("Origin", f.base)
	} else {
		req.Header.Set("Authorization", "Bearer "+f.daemon.Endpoint().Token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp
}
func (f *alarmE2EFixture) decode(resp *http.Response, v any, want int) {
	f.t.Helper()
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	if resp.StatusCode != want {
		f.t.Fatalf("HTTP %d want %d: %s", resp.StatusCode, want, raw)
	}
	if v != nil {
		if err = json.Unmarshal(raw, v); err != nil {
			f.t.Fatal(err, string(raw))
		}
	}
}
func (f *alarmE2EFixture) arm(condition string) wsalarm.Alarm {
	f.t.Helper()
	f.daemon.Index().Refresh()
	var out struct {
		Alarm  wsalarm.Alarm
		Alarms []wsalarm.Alarm
		Rev    int64
	}
	raw, _ := json.Marshal(map[string]string{"condition": condition})
	f.decode(f.http("POST", "/s/"+f.id+"/alarms", string(raw), true), &out, 201)
	if out.Alarm.ID == "" || out.Rev == 0 {
		f.t.Fatalf("alarm route returned %+v", out)
	}
	return out.Alarm
}
func (f *alarmE2EFixture) send(text string) {
	f.t.Helper()
	if _, err := f.runner.Send(f.id, text); err != nil {
		f.t.Fatal(err)
	}
	alarmE2EReceive(f.t, "lead busy", f.busy)
	got := alarmE2EReceive(f.t, "harness send", f.sends)
	if !strings.Contains(got, text) {
		f.t.Fatalf("send=%q want %q", got, text)
	}
}
func (f *alarmE2EFixture) finish(reply string, idle bool) wsagent.LeadTurnSnapshot {
	f.t.Helper()
	f.proc.emitTurn(reply, "")
	snap := alarmE2EReceive(f.t, "turn settlement", f.settled)
	if idle {
		alarmE2EReceive(f.t, "lead idle", f.idle)
	}
	return snap
}
func (f *alarmE2EFixture) external(text string) { f.send(text); f.finish(text+" result", true) }
func (f *alarmE2EFixture) verifyStarted() {
	f.t.Helper()
	alarmE2EReceive(f.t, "alarm-check busy", f.busy)
	msg := alarmE2EReceive(f.t, "alarm-check delivered", f.sends)
	if !strings.Contains(msg, "<ws:alarm-check>") || !strings.Contains(msg, "matching alarm_id") {
		f.t.Fatal(msg)
	}
}
func (f *alarmE2EFixture) call(key, alarmID string) (map[string]any, bool) {
	f.t.Helper()
	args := map[string]any{"session_key": key, "message": "Verified result", "urgency": "alarm", "topic": "results", "alarm_id": alarmID, "format": "json"}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/call", "params": map[string]any{"name": "session.call_user", "arguments": args}})
	var out bytes.Buffer
	if err := f.server.ServeStdio(context.Background(), bytes.NewReader(append(raw, '\n')), &out); err != nil {
		f.t.Fatal(err)
	}
	var envelope struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		Error any
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &envelope); err != nil {
		f.t.Fatal(err, out.String())
	}
	if envelope.Error != nil {
		return map[string]any{"rpc_error": envelope.Error}, true
	}
	if envelope.Result.IsError {
		return nil, true
	}
	if len(envelope.Result.Content) != 1 {
		f.t.Fatal(out.String())
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(envelope.Result.Content[0].Text), &result); err != nil {
		f.t.Fatal(err, out.String())
	}
	return result, false
}

func TestUserAlarmE2ERejectLoopCooldownAndQueuedExit(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued=%t", queued), func(t *testing.T) {
			f := newAlarmE2E(t)
			a := f.arm("all workers succeeded")
			f.pool.suspect(a.ID)
			f.external("suspected completion")
			f.clock.flush()
			f.verifyStarted()
			if queued {
				if _, err := f.runner.Send(f.id, "queued unrelated input"); err != nil {
					t.Fatal(err)
				}
			}
			before := f.alarms.store.Ops()
			beforeFingerprint, _ := f.alarms.store.LastEvaluated(f.id)
			rejection := strings.Repeat("界", 260)
			snap := f.finish(rejection, !queued)
			if !snap.AlarmCheckOnly {
				t.Fatalf("verification provenance=%+v", snap)
			}
			r, ok := f.alarms.store.Rejection(f.id, a.ID)
			if !ok || utf8.RuneCountInString(r.LeadSummary) != 240 || r.RejectedAt != f.clock.read() || !f.alarms.store.InCooldown(f.id, a.ID) {
				t.Fatalf("rejection=%+v present=%v", r, ok)
			}
			if f.alarms.store.Ops() != before {
				t.Fatal("rejection persisted")
			}
			fp, _ := f.alarms.store.LastEvaluated(f.id)
			if fp.RingTailName == "" || fp.BoardVersion == "" {
				t.Fatalf("missing rejection fingerprint=%+v", fp)
			}
			if fp != r.Fingerprint || fp == beforeFingerprint {
				t.Fatalf("verification did not advance its evaluated fingerprint: %+v, rejection %+v", fp, r.Fingerprint)
			}
			if !queued {
				if current := f.alarms.fingerprint(f.root, f.ring, f.id); current != fp {
					t.Fatalf("idle verification fingerprint=%+v, current=%+v", fp, current)
				}
			}
			if queued {
				alarmE2EReceive(t, "queued turn busy", f.busy)
				alarmE2EReceive(t, "queued input submitted", f.sends)
				f.finish("unrelated follow-up", true)
			}
			f.clock.flush()
			if len(f.pool.snapshot()) != 1 {
				t.Fatal("alarm-check or cooldown retriggered Stage1")
			}
			if len(f.daemon.LocalAlertSink().Pending()) != 0 {
				t.Fatal("rejected verification disturbed user")
			}
			f.external("unrelated activity within cooldown")
			f.clock.flush()
			if len(f.pool.snapshot()) != 1 {
				t.Fatal("cooldown evaluated alarm")
			}
			f.clock.advance(60 * time.Second)
			if f.alarms.store.InCooldown(f.id, a.ID) {
				t.Fatal("cooldown failed to expire")
			}
			f.external("genuine new completion evidence")
			f.clock.flush()
			f.verifyStarted()
			reqs := f.pool.snapshot()
			if len(reqs) != 2 || !strings.Contains(reqs[1].Prompt, r.LeadSummary) {
				t.Fatal("subsequent prompt omitted rejection memory")
			}
			result, failed := f.call(f.key, a.ID)
			if failed || result["status"] != "queued" || result["alarm_disarmed"] != true {
				t.Fatal(result, failed)
			}
			f.finish("confirmed", true)
			f.clock.flush()
			if f.alarms.store.HasActive(f.id) || len(f.pool.snapshot()) != 2 {
				t.Fatal("confirmed alarm stayed armed or looped")
			}
		})
	}
}

func TestUserAlarmE2EBatchingAndInflightCancellation(t *testing.T) {
	f := newAlarmE2E(t)
	var alarms []wsalarm.Alarm
	for i := 0; i < 4; i++ {
		alarms = append(alarms, f.arm(fmt.Sprintf("condition %d", i)))
	}
	entered, cancelled, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	f.pool.suspect(alarms[0].ID)
	late := f.pool.reply
	f.pool.mu.Lock()
	f.pool.run = func(ctx context.Context) (string, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return late, nil
	}
	f.pool.mu.Unlock()
	f.external("four alarms need evaluating")
	go func() { f.clock.flush(); close(done) }()
	wstestutil.WaitSignal(t, "Stage1 in flight", entered)
	reqs := f.pool.snapshot()
	if len(reqs) != 1 {
		t.Fatal("alarms not batched")
	}
	req := reqs[0]
	var prompt struct {
		Alarms     []wsalarm.Alarm
		Board      string
		Transcript []any
	}
	if err := json.Unmarshal([]byte(req.Prompt), &prompt); err != nil {
		t.Fatal(err)
	}
	if len(prompt.Alarms) != 4 || !strings.Contains(prompt.Board, "Waiting for evidence") || len(prompt.Transcript) == 0 || req.Acquire.Mode != wsagent.PureOneShot || req.Acquire.Model != "haiku" || req.Acquire.Effort != "low" || req.Attribution.Role != "alarm-watcher" || req.Attribution.Tier != "tiny" || !json.Valid(req.ResponseSchema) {
		t.Fatalf("Stage1 request=%+v prompt=%+v", req, prompt)
	}
	f.send("lead becomes busy")
	wstestutil.WaitSignal(t, "Stage1 context cancelled", cancelled)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "late Stage1 reply discarded", done)
	if !f.alarms.store.EvalPending(f.id) {
		t.Fatal("cancellation consumed pending activity")
	}
	// Busy was already observed and the callback joined. A discarded reply
	// cannot have queued an alarm turn behind this external turn.
	f.pool.mu.Lock()
	f.pool.run = nil
	f.pool.reply = `{"suspected":[]}`
	f.pool.mu.Unlock()
	f.finish("real work", true)
	select {
	case text := <-f.sends:
		t.Fatalf("late check injected: %s", text)
	default:
	}
	if len(f.daemon.LocalAlertSink().Pending()) != 0 {
		t.Fatal("cancelled evaluation alerted user")
	}
}

type alarmE2EEvent struct{ name, data string }

func (f *alarmE2EFixture) stream() (<-chan alarmE2EEvent, func()) {
	f.t.Helper()
	req, err := http.NewRequest("GET", f.base+"/rail/events", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.AddCookie(f.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		f.t.Fatalf("stream HTTP %d", resp.StatusCode)
	}
	ch := make(chan alarmE2EEvent, 128)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := bufio.NewScanner(resp.Body)
		var ev alarmE2EEvent
		for s.Scan() {
			line := s.Text()
			if line == "" {
				if ev.name != "" {
					ch <- ev
				}
				ev = alarmE2EEvent{}
			} else if strings.HasPrefix(line, "event: ") {
				ev.name = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				ev.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	var once sync.Once
	closeStream := func() {
		once.Do(func() { _ = resp.Body.Close(); wstestutil.WaitSignal(f.t, "SSE reader joined", done) })
	}
	f.t.Cleanup(closeStream)
	return ch, closeStream
}
func alarmE2EEventNamed(t *testing.T, ch <-chan alarmE2EEvent, name string) alarmE2EEvent {
	t.Helper()
	for {
		ev := alarmE2EReceive(t, "SSE "+name, ch)
		if ev.name == name {
			return ev
		}
	}
}
func TestUserAlarmE2ECallUserReplayDisarmAndGate(t *testing.T) {
	f := newAlarmE2E(t)
	a := f.arm("first done")
	b := f.arm("second done")
	for _, role := range []string{"delegate", "lead"} {
		var key string
		var err error
		if role == "delegate" {
			key, err = f.keys.MintChild(f.root, f.key)
		} else {
			var credential wsagent.PlaybookCredential
			key, credential, err = f.keys.MintPlaybookChild(f.root, f.key, "worker")
			if credential.Scope != "lead" || !credential.Parented || credential.SpawnerKey != f.key {
				t.Fatalf("rendered worker did not receive a parented lead key: %+v", credential)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, failed := f.call(key, a.ID); !failed {
			t.Fatalf("spawned %s called user", role)
		}
	}
	if len(f.daemon.LocalAlertSink().Pending()) != 0 {
		t.Fatal("child emitted an alert")
	}
	result, failed := f.call(f.key, a.ID)
	if failed || result["status"] != "queued" || result["delivered_to"] != float64(0) || result["alarm_disarmed"] != true {
		t.Fatal(result, failed)
	}
	list, _ := f.alarms.store.List(f.id)
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatal("one-shot disarmed wrong alarms", list)
	}
	alertID := result["alert_id"].(string)
	for i := 0; i < 2; i++ {
		events, closeStream := f.stream()
		ev := alarmE2EEventNamed(t, events, "user-alert")
		var alert wsdashboard.UserAlert
		if err := json.Unmarshal([]byte(ev.data), &alert); err != nil || alert.AlertID != alertID || alert.Topic != "results" {
			t.Fatal(ev, err)
		}
		closeStream()
	}
	events, _ := f.stream()
	alarmE2EEventNamed(t, events, "user-alert")
	f.decode(f.http("POST", "/api/alerts/"+alertID+"/dismiss", "", true), nil, 200)
	ev := alarmE2EEventNamed(t, events, "user-alert-dismiss")
	if !strings.Contains(ev.data, alertID) || len(f.daemon.LocalAlertSink().Pending()) != 0 {
		t.Fatal("dismiss did not clear replay", ev)
	}
	result, failed = f.call(f.key, b.ID)
	if failed || result["status"] != "delivered" || result["alarm_disarmed"] != true || result["delivered_to"].(float64) < 1 {
		t.Fatal(result, failed)
	}
	ev = alarmE2EEventNamed(t, events, "user-alert")
	if !strings.Contains(ev.data, result["alert_id"].(string)) {
		t.Fatal(ev)
	}
	c := f.arm("keep on failure")
	f.daemon.UserAlertRouter().SetPolicy(alarmE2EPolicy(func(wsdashboard.UserAlert, []wsdashboard.UserAlertSink) []wsdashboard.UserAlertSink { return nil }))
	if _, failed = f.call(f.key, c.ID); !failed {
		t.Fatal("dispatch failure accepted")
	}
	list, _ = f.alarms.store.List(f.id)
	if len(list) != 1 || list[0].ID != c.ID {
		t.Fatal("dispatch failure disarmed", list)
	}
	var out struct{ Alarms []wsalarm.Alarm }
	f.decode(f.http("GET", "/s/"+f.id+"/alarms", "", true), &out, 200)
	if len(out.Alarms) != 1 || out.Alarms[0].ID != c.ID {
		t.Fatal(out)
	}
}

type alarmE2EPolicy func(wsdashboard.UserAlert, []wsdashboard.UserAlertSink) []wsdashboard.UserAlertSink

func (p alarmE2EPolicy) Select(a wsdashboard.UserAlert, s []wsdashboard.UserAlertSink) []wsdashboard.UserAlertSink {
	return p(a, s)
}

type alarmE2ESink struct {
	channel string
	alerts  []wsdashboard.UserAlert
}

func (s *alarmE2ESink) Channel() string { return s.channel }
func (s *alarmE2ESink) Deliver(_ context.Context, a wsdashboard.UserAlert) (wsdashboard.AlertDelivery, error) {
	s.alerts = append(s.alerts, a)
	return wsdashboard.AlertDelivery{Status: "delivered", DeliveredTo: 1}, nil
}
func TestUserAlarmE2ESelectiveRoutes(t *testing.T) {
	f := newAlarmE2E(t)
	chat, email := &alarmE2ESink{channel: "chat"}, &alarmE2ESink{channel: "email"}
	router := f.daemon.UserAlertRouter()
	router.Register(chat)
	router.Register(email)
	for _, channel := range []string{"local-dashboard", "chat", "email"} {
		router.SetPolicy(alarmE2EPolicy(func(_ wsdashboard.UserAlert, sinks []wsdashboard.UserAlertSink) []wsdashboard.UserAlertSink {
			for _, s := range sinks {
				if s.Channel() == channel {
					return []wsdashboard.UserAlertSink{s}
				}
			}
			return nil
		}))
		a := f.arm("route " + channel)
		result, failed := f.call(f.key, a.ID)
		if failed || result["alarm_disarmed"] != true || f.alarms.store.HasActive(f.id) {
			t.Fatal(channel, result, failed)
		}
	}
	if len(chat.alerts) != 1 || len(email.alerts) != 1 || len(f.daemon.LocalAlertSink().Pending()) != 1 {
		t.Fatal("policy fanout changed selected channels")
	}
}

func TestUserAlarmE2ECloseCancelsDebounce(t *testing.T) {
	f := newAlarmE2E(t)
	f.arm("never late")
	f.external("new activity")
	if f.clock.count() == 0 {
		t.Fatal("debounce was not armed")
	}
	if _, err := f.runner.CloseConversation(f.id); err != nil {
		t.Fatal(err)
	}
	f.alarms.watcher.Close() // joins asynchronous purge as well as evaluations
	f.clock.flush()
	if len(f.pool.snapshot()) != 0 || f.alarms.store.HasActive(f.id) {
		t.Fatal("closed session kept alarms or evaluated late")
	}
}

package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	supTriageOK    = `{"verdict":"OK","reason":"steady progress"}`
	supTriageWatch = `{"verdict":"WATCH","reason":"go test ./... ran again after a one-line edit"}`
	supAlertOK     = `{"verdict":"OK","evidence":""}`
	supIntervene   = `{"verdict":"INTERVENE","evidence":"go test ./... ran six times at +02:00..+12:00 after one-line edits"}`
	supDiffStat    = " a.go | 2 +-\n 1 file changed"
)

type supervisorPoolReply struct {
	text string
	err  error
}

// fakeSupervisorPool scripts each stage's replies by the acquired model and
// records every request.
type fakeSupervisorPool struct {
	mu       sync.Mutex
	calls    []EphemeralRequest
	replies  map[string][]supervisorPoolReply
	onCall   func(req EphemeralRequest)
	refusing map[string]bool
}

func newFakeSupervisorPool() *fakeSupervisorPool {
	return &fakeSupervisorPool{replies: map[string][]supervisorPoolReply{}}
}

func (p *fakeSupervisorPool) script(model string, replies ...supervisorPoolReply) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.replies[model] = append(p.replies[model], replies...)
}

func (p *fakeSupervisorPool) Execute(_ context.Context, req EphemeralRequest) (string, error) {
	p.mu.Lock()
	p.calls = append(p.calls, req)
	reply := supervisorPoolReply{err: errors.New("no scripted reply")}
	if q := p.replies[req.Acquire.Model]; len(q) > 0 {
		reply, p.replies[req.Acquire.Model] = q[0], q[1:]
	}
	hook := p.onCall
	p.mu.Unlock()
	if hook != nil {
		hook(req)
	}
	return reply.text, reply.err
}

func (p *fakeSupervisorPool) SupportsHarness(harness string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.refusing[harness]
}

func (p *fakeSupervisorPool) requests() []EphemeralRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]EphemeralRequest(nil), p.calls...)
}

func (p *fakeSupervisorPool) models() []string {
	var out []string
	for _, req := range p.requests() {
		out = append(out, req.Acquire.Model)
	}
	return out
}

type supervisorAlertLog struct {
	mu   sync.Mutex
	sent []struct {
		parent ParentRef
		text   string
	}
}

func (l *supervisorAlertLog) add(parent ParentRef, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, struct {
		parent ParentRef
		text   string
	}{parent, text})
}

func (l *supervisorAlertLog) texts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, s := range l.sent {
		out = append(out, s.text)
	}
	return out
}

func testSupervisorStages() (SupervisorStages, error) {
	return SupervisorStages{
		Triage: SupervisorStage{Role: SupervisorTriageRole, Size: "small", SystemPrompt: "triage system prompt",
			Schema: json.RawMessage(`{"type":"object","required":["verdict","reason"]}`)},
		Alert: SupervisorStage{Role: SupervisorAlertRole, Size: "medium", SystemPrompt: "alert system prompt",
			Schema: json.RawMessage(`{"type":"object","required":["verdict","evidence"]}`)},
	}, nil
}

// shippedTierRoleNodes are the role nodes the canonical wsflow package declares.
func shippedTierRoleNodes(t *testing.T) []wsconfig.TierRole {
	t.Helper()
	declared, err := wsrsrc.TierRoles(os.DirFS(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")))
	if err != nil || len(declared) == 0 {
		t.Fatalf("shipped tier roles = %v, %v", declared, err)
	}
	roles := make([]wsconfig.TierRole, 0, len(declared))
	for _, d := range declared {
		roles = append(roles, wsconfig.TierRole{Name: d.Role, Parent: d.Parent, Size: wsconfig.NormalizedTier(d.Size)})
	}
	return roles
}

type supervisorEnv struct {
	*hopTestEnv
	pool   *fakeSupervisorPool
	alerts *supervisorAlertLog

	polMu    sync.Mutex
	pol      SupervisorPolicy
	policyOn []string // ReplyIDs the Policy was asked about
}

// newSupervisorEnv is a hop test runner over the shipped role nodes with a
// fake ephemeral pool, a recorded external-lead alert route, and a fixed
// diff probe; opts adjusts the runner options before the restart.
func newSupervisorEnv(t *testing.T, pol SupervisorPolicy, opts func(o *Options)) *supervisorEnv {
	t.Helper()
	hop := newHopTestEnv(t, false, nil)
	env := &supervisorEnv{hopTestEnv: hop, pool: newFakeSupervisorPool(), alerts: &supervisorAlertLog{}, pol: pol}
	roles := shippedTierRoleNodes(t)
	hop.h.config.TierRoles = func() ([]wsconfig.TierRole, error) { return roles, nil }
	hop.h.config.SupervisorAlert = env.alerts.add
	if opts != nil {
		opts(&hop.h.config)
	}
	hop.h.runner.Close()
	hop.h.start()
	hop.h.runner.supervisorDiff = func(context.Context, string) string { return supDiffStat }
	hop.h.runner.supervisorUntracked = func(context.Context, string) string { return "" }
	hop.h.runner.supervisorCommits = func(context.Context, string, int64) string { return "" }
	hop.h.runner.SetSupervisor(SupervisorWiring{Pool: env.pool, Policy: env.policy, Stages: testSupervisorStages})
	return env
}

func (e *supervisorEnv) policy(_ *wsconfig.Resolver, harness string, rec Record) SupervisorPolicy {
	e.polMu.Lock()
	defer e.polMu.Unlock()
	e.policyOn = append(e.policyOn, rec.ReplyID+"@"+harness)
	return e.pol
}

func (e *supervisorEnv) setPolicy(p SupervisorPolicy) {
	e.polMu.Lock()
	e.pol = p
	e.polMu.Unlock()
}

func (e *supervisorEnv) askedPolicy() []string {
	e.polMu.Lock()
	defer e.polMu.Unlock()
	return append([]string(nil), e.policyOn...)
}

// worker spawns a claude worker under parent and returns it once its turn
// runs, with the turn's start.
func (e *supervisorEnv) worker(t *testing.T, parent ParentRef, label string) (State, *fakeProc, time.Time) {
	t.Helper()
	st, fp, _ := e.spawnDirectWorker(t, parent, BackendClaude, label, "medium")
	c := e.h.runner.conv(st.ID)
	var started int64
	eventually(t, "worker turn running", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		started = c.rec.TurnStartedAt
		return c.turn && started != 0
	})
	return st, fp, time.UnixMilli(started)
}

// tick runs one supervisor tick at at and waits for the checks it started.
func (e *supervisorEnv) tick(t *testing.T, at time.Time) {
	t.Helper()
	e.nowMu.Lock()
	e.now = at
	e.nowMu.Unlock()
	wg := e.h.runner.superviseTick(at)
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("supervisor checks did not finish")
	}
}

func (e *supervisorEnv) sup(id string) supervisorState {
	c := e.h.runner.conv(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sup
}

var extLead = ParentRef{Kind: ParentLead, ReplyID: "externallead"}

var supEnabled = SupervisorPolicy{Enabled: true}

// The clock gate runs a check only past the turn threshold and then at most
// once per spacing; the check is a Stage 1 one-shot on the triage role's
// routed target.
func TestSupervisorClockGate(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small",
		supervisorPoolReply{text: supTriageOK}, supervisorPoolReply{text: supTriageOK})
	w, _, start := env.worker(t, extLead, "gate-worker")

	env.tick(t, start.Add(supervisorTurnThreshold))
	if n := len(env.pool.requests()); n != 0 {
		t.Fatalf("a check ran at the threshold itself: %d calls", n)
	}
	env.tick(t, start.Add(supervisorTurnThreshold+time.Second))
	reqs := env.pool.requests()
	if len(reqs) != 1 {
		t.Fatalf("calls past the threshold = %d, want 1", len(reqs))
	}
	stages, _ := testSupervisorStages()
	got := reqs[0]
	if got.Acquire.Harness != BackendClaude || got.Acquire.Model != "claude-small" || got.Acquire.Effort != "high" ||
		got.Acquire.Mode != PureOneShot || got.Acquire.SystemPrompt != stages.Triage.SystemPrompt ||
		got.Timeout != supervisorTriageTimeout || string(got.ResponseSchema) != string(stages.Triage.Schema) ||
		got.Attribution.Role != "supervisor-stage1" || got.Attribution.Tier != "small" || got.Attribution.Session != w.ID {
		t.Fatalf("triage request = %+v", got)
	}
	for _, want := range []string{"## Worker\nlabel: gate-worker", "## Initial brief\nwork", "## Working tree (git diff --stat)\n" + strings.TrimSpace(supDiffStat)} {
		if !strings.Contains(got.Prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, got.Prompt)
		}
	}
	checked := start.Add(supervisorTurnThreshold + time.Second)
	env.tick(t, checked.Add(5*time.Minute))
	if n := len(env.pool.requests()); n != 1 {
		t.Fatalf("a check ran within the spacing: %d calls", n)
	}
	env.tick(t, checked.Add(supervisorCheckSpacing))
	if n := len(env.pool.requests()); n != 2 {
		t.Fatalf("calls after the spacing = %d, want 2", n)
	}
	if s := env.sup(w.ID); s.inFlight || s.watch || s.alerts != 0 {
		t.Fatalf("supervisor state = %+v", s)
	}
}

// A Stage 1 OK sends nothing anywhere and touches neither the worker nor its
// parent's reports.
func TestSupervisorStageOneOKIsSilent(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageOK})
	w, fp, start := env.worker(t, extLead, "quiet-worker")
	reportsBefore := len(env.got.list())
	env.h.runner.mu.Lock()
	convsBefore := len(env.h.runner.convs)
	env.h.runner.mu.Unlock()

	env.tick(t, start.Add(11*time.Minute))
	if m := env.pool.models(); !reflect.DeepEqual(m, []string{"claude-small"}) {
		t.Fatalf("stage calls = %v, want one triage call", m)
	}
	if a := env.alerts.texts(); len(a) != 0 {
		t.Fatalf("alerts = %q", a)
	}
	if n := len(env.got.list()); n != reportsBefore {
		t.Fatalf("reports %d -> %d", reportsBefore, n)
	}
	env.h.runner.mu.Lock()
	convsAfter := len(env.h.runner.convs)
	env.h.runner.mu.Unlock()
	if convsAfter != convsBefore {
		t.Fatalf("conversations %d -> %d: a check spawned one", convsBefore, convsAfter)
	}
	select {
	case s := <-fp.sent:
		t.Fatalf("the worker was sent %q", s)
	default:
	}
	if steers, _ := fp.steered(); len(steers) != 0 {
		t.Fatalf("the worker was steered %q", steers)
	}
	fp.mu.Lock()
	interrupts := fp.interrupts
	fp.mu.Unlock()
	if interrupts != 0 {
		t.Fatalf("the worker was interrupted %d times", interrupts)
	}
	if s := env.sup(w.ID); s.watch || s.inFlight {
		t.Fatalf("supervisor state = %+v", s)
	}
}

// WATCH escalates at once to Stage 2; an OK there sends nothing, and the
// next check starts at Stage 1 again.
func TestSupervisorWatchThenOK(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch}, supervisorPoolReply{text: supTriageOK})
	env.pool.script("claude-medium", supervisorPoolReply{text: supAlertOK})
	w, _, start := env.worker(t, extLead, "watch-worker")

	first := start.Add(11 * time.Minute)
	env.tick(t, first)
	reqs := env.pool.requests()
	if m := env.pool.models(); !reflect.DeepEqual(m, []string{"claude-small", "claude-medium"}) {
		t.Fatalf("stage calls = %v", m)
	}
	alert := reqs[1]
	stages, _ := testSupervisorStages()
	if alert.Timeout != supervisorAlertTimeout || alert.Acquire.SystemPrompt != stages.Alert.SystemPrompt ||
		alert.Acquire.Mode != PureOneShot || !strings.Contains(alert.Prompt, "## Triage note\ngo test ./... ran again") ||
		!strings.HasPrefix(alert.Prompt, reqs[0].Prompt) ||
		alert.Attribution.Role != "supervisor-stage2" || alert.Attribution.Tier != "medium" || alert.Attribution.Session != w.ID {
		t.Fatalf("alert request = %+v", alert)
	}
	if a := env.alerts.texts(); len(a) != 0 {
		t.Fatalf("alerts = %q", a)
	}
	if s := env.sup(w.ID); s.watch || s.alerts != 0 {
		t.Fatalf("supervisor state after OK = %+v", s)
	}
	env.tick(t, first.Add(supervisorCheckSpacing))
	if m := env.pool.models(); len(m) != 3 || m[2] != "claude-small" {
		t.Fatalf("the next check did not start at Stage 1: %v", m)
	}
}

// INTERVENE for an external lead's worker goes through the alert route
// alone: no child mail, no turn settlement change, nothing to the worker.
func TestSupervisorInterveneExternalLead(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch})
	env.pool.script("claude-medium", supervisorPoolReply{text: supIntervene})
	w, fp, start := env.worker(t, extLead, "stuck-worker")
	before := env.record(t, w.ID)
	reportsBefore := len(env.got.list())

	at := start.Add(12 * time.Minute)
	env.tick(t, at)
	env.alerts.mu.Lock()
	sent := append([]struct {
		parent ParentRef
		text   string
	}(nil), env.alerts.sent...)
	env.alerts.mu.Unlock()
	if len(sent) != 1 {
		t.Fatalf("alerts = %+v, want one", sent)
	}
	if sent[0].parent != extLead {
		t.Fatalf("alert parent = %+v", sent[0].parent)
	}
	text := sent[0].text
	for _, want := range []string{"Supervisor alert", `"stuck-worker"`, "id:" + w.ID, "12m0s", "go test ./... ran six times", "Nothing was sent to the worker", supervisorFooter} {
		if !strings.Contains(text, want) {
			t.Fatalf("alert lacks %q:\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, supervisorFooter) {
		t.Fatalf("alert does not end with the footer:\n%s", text)
	}
	if n := len(env.got.list()); n != reportsBefore {
		t.Fatalf("reports %d -> %d: the alert went as child mail", reportsBefore, n)
	}
	after := env.record(t, w.ID)
	if after.TurnOpen != before.TurnOpen || after.TurnMark != before.TurnMark || !reflect.DeepEqual(after.LastTurn, before.LastTurn) {
		t.Fatalf("turn settlement state moved: before open=%v/mark=%d/last=%+v after open=%v/mark=%d/last=%+v",
			before.TurnOpen, before.TurnMark, before.LastTurn, after.TurnOpen, after.TurnMark, after.LastTurn)
	}
	if steers, _ := fp.steered(); len(steers) != 0 {
		t.Fatalf("the worker was steered %q", steers)
	}
	s := env.sup(w.ID)
	if s.alerts != 1 || !s.cooldownUntil.Equal(at.Add(DefaultSupervisorCooldown)) || s.watch || s.inFlight {
		t.Fatalf("supervisor state = %+v", s)
	}
}

// A hosted parent conversation takes the alert into its own loop; the
// external route is not used.
func TestSupervisorInterveneHostedParent(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch})
	env.pool.script("claude-medium", supervisorPoolReply{text: supIntervene})
	_, parentProc, parentTok := env.spawnDirectWorker(t, extLead, BackendClaude, "hosted-parent", "medium")
	child, childProc, _ := env.spawnNestedChild(t, parentTok, "claude.small", "hosted-child", "work")
	// The parent's turn ends; it stays open for its child.
	env.endTurn(parentProc)
	c := env.h.runner.conv(child.ID)
	var started int64
	wstestutil.Wait(t, "child turn running", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		started = c.rec.TurnStartedAt
		return c.turn && started != 0, fmt.Sprintf("turn=%v started=%d", c.turn, started)
	})
	if p := env.record(t, child.ID).Parent; p == nil || p.Kind != ParentConversation {
		t.Fatalf("child parent = %+v, want a conversation parent", p)
	}
	before := env.record(t, child.ID)
	reportsBefore := len(env.got.list())
	steersBefore, _ := childProc.steered()

	env.tick(t, time.UnixMilli(started).Add(11*time.Minute))
	got := parentProc.nextSent(t)
	if !strings.Contains(got, "Supervisor alert") || !strings.Contains(got, `"hosted-child"`) {
		t.Fatalf("hosted parent got %q", got)
	}
	if a := env.alerts.texts(); len(a) != 0 {
		t.Fatalf("external route used for a hosted parent: %q", a)
	}
	// The steer route leaves the worker and its turn settlement state alone.
	if n := len(env.got.list()); n != reportsBefore {
		t.Fatalf("reports %d -> %d: the alert went as child mail", reportsBefore, n)
	}
	after := env.record(t, child.ID)
	if after.TurnOpen != before.TurnOpen || after.TurnMark != before.TurnMark || !reflect.DeepEqual(after.LastTurn, before.LastTurn) {
		t.Fatalf("turn settlement state moved: before open=%v/mark=%d/last=%+v after open=%v/mark=%d/last=%+v",
			before.TurnOpen, before.TurnMark, before.LastTurn, after.TurnOpen, after.TurnMark, after.LastTurn)
	}
	if steers, _ := childProc.steered(); len(steers) != len(steersBefore) {
		t.Fatalf("the worker was steered %q", steers[len(steersBefore):])
	}
}

// The cooldown spaces a worker's alerts across turns; the alert cap counts
// one turn and resets with the next.
func TestSupervisorCooldownAndCap(t *testing.T) {
	env := newSupervisorEnv(t, SupervisorPolicy{Enabled: true, Cooldown: 30 * time.Minute, AlertCap: 2}, nil)
	for range 3 {
		env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch})
		env.pool.script("claude-medium", supervisorPoolReply{text: supIntervene})
	}
	w, _, t0 := env.worker(t, extLead, "loop-worker")
	alerts := func() int { return len(env.alerts.texts()) }

	env.tick(t, t0.Add(11*time.Minute))
	if alerts() != 1 {
		t.Fatalf("alerts = %d, want 1", alerts())
	}
	env.tick(t, t0.Add(26*time.Minute))
	if alerts() != 1 || len(env.pool.requests()) != 2 {
		t.Fatalf("a check ran in the cooldown: alerts %d calls %d", alerts(), len(env.pool.requests()))
	}
	env.tick(t, t0.Add(41*time.Minute))
	if alerts() != 2 {
		t.Fatalf("alerts after the cooldown = %d, want 2", alerts())
	}
	env.tick(t, t0.Add(71*time.Minute))
	if alerts() != 2 || len(env.pool.requests()) != 4 {
		t.Fatalf("the cap did not hold: alerts %d calls %d", alerts(), len(env.pool.requests()))
	}

	// A new turn resets the cap but not the cooldown (until t0+71m).
	c := env.h.runner.conv(w.ID)
	t2 := t0.Add(55 * time.Minute)
	c.do(func() { c.update(func(rec *Record) { rec.TurnStartedAt = t2.UnixMilli() }) })
	// The second alert ran at t0+41m.
	if s := env.sup(w.ID); !s.cooldownUntil.Equal(t0.Add(71 * time.Minute)) {
		t.Fatalf("cooldown = %v, want t0+71m", s.cooldownUntil)
	}
	env.tick(t, t0.Add(70*time.Minute))
	if len(env.pool.requests()) != 4 {
		t.Fatalf("the cooldown did not survive the turn: %d calls", len(env.pool.requests()))
	}
	env.tick(t, t0.Add(71*time.Minute))
	if alerts() != 3 {
		t.Fatalf("the cap did not reset with the turn: alerts %d", alerts())
	}
	if s := env.sup(w.ID); s.alerts != 1 || s.turn != t2.UnixMilli() {
		t.Fatalf("supervisor state = %+v", s)
	}
}

// The daemon's config policy watches nothing by default, opts in only the
// worker's own harness bucket, and hands the guardrail keys to the gate.
func TestSupervisorConfigPolicyBindsHarnessKeys(t *testing.T) {
	env := newSupervisorEnv(t, SupervisorPolicy{}, nil)
	var (
		polMu sync.Mutex
		seen  []SupervisorPolicy
	)
	env.h.runner.SetSupervisor(SupervisorWiring{Pool: env.pool, Stages: testSupervisorStages,
		Policy: func(resolver *wsconfig.Resolver, harness string, rec Record) SupervisorPolicy {
			p := ConfigSupervisorPolicy(resolver, harness, rec)
			polMu.Lock()
			seen = append(seen, p)
			polMu.Unlock()
			return p
		}})
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch})
	env.pool.script("claude-medium", supervisorPoolReply{text: supIntervene})
	w, _, start := env.worker(t, extLead, "config-worker")
	set := func(key, value string) {
		t.Helper()
		r := wsconfig.NewResolver(env.h.config.Config, nil, nil, nil)
		if err := r.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}

	env.tick(t, start.Add(11*time.Minute))
	set(wsconfig.ItemAgentWorkerSupervisor+".codex", "on")
	env.tick(t, start.Add(12*time.Minute))
	if n := len(env.pool.requests()); n != 0 {
		t.Fatalf("checks ran with claude not opted in: %d", n)
	}
	set(wsconfig.ItemAgentWorkerSupervisor+"."+BackendClaude, "on")
	set(wsconfig.ItemAgentWorkerSupervisorCooldownMinutes, "40")
	set(wsconfig.ItemAgentWorkerSupervisorAlertCap, "1")
	at := start.Add(13 * time.Minute)
	env.tick(t, at)
	if m := env.pool.models(); !reflect.DeepEqual(m, []string{"claude-small", "claude-medium"}) {
		t.Fatalf("stage calls = %v", m)
	}
	if s := env.sup(w.ID); s.alerts != 1 || !s.cooldownUntil.Equal(at.Add(40*time.Minute)) {
		t.Fatalf("supervisor state = %+v", s)
	}
	polMu.Lock()
	defer polMu.Unlock()
	off := SupervisorPolicy{Cooldown: DefaultSupervisorCooldown, AlertCap: DefaultSupervisorAlertCap}
	want := []SupervisorPolicy{off, off, {Enabled: true, Cooldown: 40 * time.Minute, AlertCap: 1}}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("policies = %+v, want %+v", seen, want)
	}
}

// Every failed stage ends the check silently and clears the WATCH flag.
func TestSupervisorFailedCheckResetsWatch(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small",
		supervisorPoolReply{err: errors.New("pool exhausted")},
		supervisorPoolReply{err: ErrSchemaViolation},
		supervisorPoolReply{err: context.DeadlineExceeded},
		supervisorPoolReply{text: supTriageWatch},
		supervisorPoolReply{text: "not json"},
	)
	env.pool.script("claude-medium", supervisorPoolReply{err: errors.New("stage two failed")})
	w, _, start := env.worker(t, extLead, "failing-worker")
	var watchInStageTwo bool
	env.pool.mu.Lock()
	env.pool.onCall = func(req EphemeralRequest) {
		if req.Acquire.Model == "claude-medium" {
			watchInStageTwo = env.sup(w.ID).watch
		}
	}
	env.pool.mu.Unlock()

	at := start.Add(11 * time.Minute)
	for i := range 5 {
		env.tick(t, at.Add(time.Duration(i)*supervisorCheckSpacing))
		if s := env.sup(w.ID); s.watch || s.inFlight || s.alerts != 0 {
			t.Fatalf("check %d left state %+v", i, s)
		}
	}
	if m := env.pool.models(); !reflect.DeepEqual(m, []string{"claude-small", "claude-small", "claude-small", "claude-small", "claude-medium", "claude-small"}) {
		t.Fatalf("stage calls = %v", m)
	}
	if !watchInStageTwo {
		t.Fatal("WATCH was not set while Stage 2 ran")
	}
	if a := env.alerts.texts(); len(a) != 0 {
		t.Fatalf("alerts = %q", a)
	}
}

// An INTERVENE that lands after the gated turn settled is dropped.
func TestSupervisorDropsVerdictAfterTurnSettled(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageWatch})
	env.pool.script("claude-medium", supervisorPoolReply{text: supIntervene})
	w, fp, start := env.worker(t, extLead, "settling-worker")
	c := env.h.runner.conv(w.ID)
	env.pool.mu.Lock()
	env.pool.onCall = func(req EphemeralRequest) {
		if req.Acquire.Model != "claude-medium" {
			return
		}
		env.endTurn(fp)
		wstestutil.Wait(t, "worker turn settled before alert verdict", func() (bool, string) {
			c.mu.Lock()
			defer c.mu.Unlock()
			return !c.turn, "worker turn still running"
		})
	}
	env.pool.mu.Unlock()

	env.tick(t, start.Add(11*time.Minute))
	if a := env.alerts.texts(); len(a) != 0 {
		t.Fatalf("an alert for a settled turn was sent: %q", a)
	}
	if s := env.sup(w.ID); s.alerts != 0 || !s.cooldownUntil.IsZero() || s.inFlight {
		t.Fatalf("supervisor state = %+v", s)
	}
}

// A stage routed to a harness whose registration rules out automated
// supervisor calls is refused before any pool call.
func TestSupervisorIneligibleTargetRefused(t *testing.T) {
	if supervisorIneligible(nil, BackendAgy) || supervisorIneligible(nil, BackendClaude) {
		t.Fatal("built-in registrations: agy and claude must be eligible")
	}
	env := newSupervisorEnv(t, supEnabled, func(o *Options) {
		blocked := builtinLifecycle(BackendAgy)
		blocked.SupervisorIneligible = true
		o.Backends[BackendAgy] = BackendRegistration{Backend: o.Backends[BackendClaude].Backend, Lifecycle: blocked,
			WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendAgy)}
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, "small", "", "agy-small", BackendAgy, "low"); err != nil {
			t.Fatal(err)
		}
	})
	setTierRouting(t, env.h.config.Config, `{"nodes":{"worker-supervisor-triage":{"*":"agy.small"}}}`)
	env.pool.script("agy-small", supervisorPoolReply{text: supTriageWatch})
	w, _, start := env.worker(t, extLead, "agy-routed")

	env.tick(t, start.Add(11*time.Minute))
	if n := len(env.pool.requests()); n != 0 {
		t.Fatalf("pool calls = %d, want none", n)
	}
	if s := env.sup(w.ID); s.inFlight || s.watch {
		t.Fatalf("supervisor state = %+v", s)
	}
	if _, _, err := env.h.runner.supervisorTarget(env.h.runner.supervisorConfig(env.record(t, w.ID)), env.pool, SupervisorStage{Role: SupervisorTriageRole, Size: "small"}, wsconfig.TierContext{CallerHarness: BackendClaude}); err == nil ||
		!strings.Contains(err.Error(), "excluded from automated supervisor calls") {
		t.Fatalf("supervisorTarget = %v", err)
	}
}

// Only an enabled, complete wiring watches, and only spawned workers in a
// running turn are offered to the policy: never a hosted lead.
func TestSupervisorWatchesOnlyEnabledParentedWorkers(t *testing.T) {
	env := newSupervisorEnv(t, SupervisorPolicy{}, nil)
	lead, leadProc := env.createHostedLead(t)
	if _, err := env.h.runner.Send(lead.ID, "keep busy"); err != nil {
		t.Fatal(err)
	}
	leadProc.nextSent(t)
	w, _, start := env.worker(t, extLead, "policy-worker")
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageOK})
	at := start.Add(11 * time.Minute)

	env.h.runner.SetSupervisor(SupervisorWiring{Pool: env.pool, Stages: testSupervisorStages})
	env.tick(t, at)
	if n := len(env.pool.requests()); n != 0 || len(env.askedPolicy()) != 0 {
		t.Fatalf("an incomplete wiring ran: calls %d policy %v", n, env.askedPolicy())
	}

	env.h.runner.SetSupervisor(SupervisorWiring{Pool: env.pool, Policy: env.policy, Stages: testSupervisorStages})
	env.tick(t, at)
	if n := len(env.pool.requests()); n != 0 {
		t.Fatalf("a disabled policy ran %d checks", n)
	}
	if asked := env.askedPolicy(); !reflect.DeepEqual(asked, []string{w.ID + "@" + BackendClaude}) {
		t.Fatalf("policy asked about %v, want only the worker", asked)
	}

	env.setPolicy(supEnabled)
	env.tick(t, at)
	if m := env.pool.models(); !reflect.DeepEqual(m, []string{"claude-small"}) {
		t.Fatalf("stage calls = %v", m)
	}
	for _, id := range env.askedPolicy() {
		if strings.HasPrefix(id, lead.ID+"@") {
			t.Fatalf("the hosted lead was offered to the policy: %v", env.askedPolicy())
		}
	}
}

// The prompt carries the ring timeline only from a pinned, loaded ring in
// RAM; the open tool gap and the briefs come from the snapshot.
func TestSupervisorPromptReadsOnlyPinnedRing(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Now: time.Now}}
	r.supervisorDiff = func(context.Context, string) string { return supDiffStat }
	r.supervisorUntracked = func(context.Context, string) string { return "" }
	r.supervisorCommits = func(context.Context, string, int64) string { return "" }
	dir := t.TempDir()
	start := time.Now().Add(-time.Minute)
	if err := wslive.AppendRing(dir, []wslive.RingEntry{
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Names: []string{"Bash"}, Calls: 1,
			CallArgs: []wslive.ToolCallArgs{{Name: "Bash", ArgsPreview: "go test ./...", Failed: true}}}}}},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "lead", Title: "please also run vet"},
	}); err != nil {
		t.Fatal(err)
	}
	snap := supervisorSnapshot{
		rec: Record{Label: "ring-worker", Backend: BackendClaude, TurnStartedAt: start.UnixMilli(),
			InitialPrompt: "implement the thing", LatestInstruction: "also fix the test"},
		gap: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Names: []string{"Bash"}, Calls: 1,
			CallArgs: []wslive.ToolCallArgs{{Name: "Bash", ArgsPreview: "go test -run X ./..."}}}}},
		ringDir: dir,
	}
	prompt := func() string { return r.supervisorPrompt(context.Background(), snap) }

	unpinned := prompt()
	for _, want := range []string{"## Initial brief\nimplement the thing", "## Latest instruction\nalso fix the test",
		"## Working tree (git diff --stat)\n" + strings.TrimSpace(supDiffStat), "## Running tool calls\nBash go test -run X ./... [running"} {
		if !strings.Contains(unpinned, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, unpinned)
		}
	}
	if strings.Contains(unpinned, "## Turn timeline") || strings.Contains(unpinned, "## Latest mail") {
		t.Fatalf("an unpinned ring was read:\n%s", unpinned)
	}

	release := wslive.PinRing(dir)
	t.Cleanup(func() {
		_ = release()
		wslive.DropRing(dir)
	})
	if p := prompt(); strings.Contains(p, "## Turn timeline") {
		t.Fatalf("a pinned ring not yet in RAM was read:\n%s", p)
	}
	if _, err := wslive.ReadRing(dir); err != nil {
		t.Fatal(err)
	}
	pinned := prompt()
	for _, want := range []string{"## Turn timeline\n[+0", "Bash go test ./... [failed", "mail recv lead: please also run vet", "## Latest mail\nrecv lead: please also run vet"} {
		if !strings.Contains(pinned, want) {
			t.Fatalf("pinned prompt lacks %q:\n%s", want, pinned)
		}
	}
}

func TestSupervisorAlertMailboxGuidanceLineSeparation(t *testing.T) {
	text := supervisorAlertText(Record{ReplyID: "worker", Backend: BackendClaude}, time.Minute, "evidence")
	lines := strings.Split(text, "\n")
	guidance := "In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool."
	if len(lines) != 5 || lines[3] != guidance || lines[4] != supervisorFooter {
		t.Fatalf("guidance and footer must occupy separate unindented lines: %q", lines)
	}
}

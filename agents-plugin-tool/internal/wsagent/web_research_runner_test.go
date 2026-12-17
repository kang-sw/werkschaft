package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const researchAnswer = "Version 3 is supported. [Official documentation](https://example.org/docs/v3)."

type researchTestStart struct {
	spec StartSpec
	proc *researchTestProcess
	ctx  context.Context
}

type researchTestBackend struct {
	base   Backend
	starts chan researchTestStart
	fail   atomic.Bool
}

func (b *researchTestBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if !spec.Ephemeral {
		return b.base.Start(ctx, spec)
	}
	if b.fail.Load() {
		return nil, errors.New("research start failed")
	}
	p := &researchTestProcess{events: make(chan Event, 8), sent: make(chan struct{}), closed: make(chan struct{})}
	b.starts <- researchTestStart{spec, p, ctx}
	return p, nil
}

type researchTestProcess struct {
	mu           sync.Mutex
	events       chan Event
	sent, closed chan struct{}
	once         sync.Once
}

func (p *researchTestProcess) Events() <-chan Event   { return p.events }
func (p *researchTestProcess) Send(string) error      { close(p.sent); return nil }
func (p *researchTestProcess) Interrupt() error       { return nil }
func (p *researchTestProcess) SetModel(string) error  { return nil }
func (p *researchTestProcess) SetEffort(string) error { return nil }
func (p *researchTestProcess) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		close(p.events)
		close(p.closed)
		p.mu.Unlock()
	})
	return nil
}

func (p *researchTestProcess) emit(events ...Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ev := range events {
		p.events <- ev
	}
}

func (p *researchTestProcess) reply(text string) {
	p.emit(Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}, Event{TurnEnd: true})
}

type researchTestFixture struct {
	h         *harness
	reports   *reports
	backend   *researchTestBackend
	owner     string
	ownerProc *fakeProc
	req       WebResearchRequest
}

func newResearchTestFixture(t *testing.T, configure func(*Options)) *researchTestFixture {
	t.Helper()
	var backend *researchTestBackend
	h, reports := agentHarness(t, func(o *Options) {
		o.ExplicitHome = t.TempDir()
		o.SlotAuthPreflight = func(string, string) error { return nil }
		reg := o.Backends[BackendClaude]
		backend = &researchTestBackend{base: reg.Backend, starts: make(chan researchTestStart, 16)}
		reg.Backend = backend
		reg.Lifecycle.EphemeralIsolatedStateDir = true
		o.Backends[BackendClaude] = reg
		o.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: WebResearchTierRole, Size: "small"}}, nil
		}
		if configure != nil {
			configure(o)
		}
	})
	owner, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "read-only"})
	f := &researchTestFixture{h: h, reports: reports, backend: backend, owner: owner, ownerProc: proc}
	// A long logical window keeps deterministic fixtures inline until they
	// explicitly release their reply or close the drain channel.
	f.req = WebResearchRequest{Owner: owner, Caller: h.holderOf(owner), Prompt: "Find versioned official evidence.", SystemPrompt: "Research external sources.", MaxUses: 2, SyncWindow: time.Hour}
	return f
}

type researchTestReply struct {
	result WebResearchResult
	err    error
}

func startResearchTestCall(f *researchTestFixture, ctx context.Context, drain <-chan struct{}, req WebResearchRequest) <-chan researchTestReply {
	out := make(chan researchTestReply, 1)
	go func() {
		res, err := f.h.runner.RunWebResearch(ctx, drain, req)
		out <- researchTestReply{res, err}
	}()
	return out
}

func receiveResearch[T any](t *testing.T, name string, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case value := <-ch:
		return value
	case <-timer.C:
		t.Fatalf("waiting for %s", name)
	}
	var zero T
	return zero
}

func assertResearchCleaned(t *testing.T, starts ...researchTestStart) {
	t.Helper()
	for _, start := range starts {
		wstestutil.WaitSignal(t, "research process closed", start.proc.closed)
		for _, dir := range []string{start.spec.Cwd, start.spec.ephemeralStateDir} {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("research directory retained: %s: %v", dir, err)
			}
		}
	}
}

// An admission failure can finish the job before a process ever starts.
func runClaudeResearchSlot(t *testing.T, f *researchTestFixture, req WebResearchRequest, slot, dir string, wantErr error) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	result := startResearchTestCall(f, ctx, nil, req)
	var reply researchTestReply
	select {
	case start := <-f.backend.starts:
		if wantErr != nil {
			t.Fatal("research launched despite failed preflight")
		}
		if start.spec.AccountSlotID != slot || start.spec.AccountConfigDir != dir {
			t.Fatalf("research launched on %q in %q, want %q in %q", start.spec.AccountSlotID, start.spec.AccountConfigDir, slot, dir)
		}
		if slot == wscred.DefaultAccountSlotID && envValue(start.spec.Env, "CLAUDE_CODE_OAUTH_TOKEN") != "environment-only" {
			t.Fatal("default research launch lost environment authentication")
		}
		start.proc.reply(researchAnswer)
		reply = receiveResearch(t, "research result", result)
	case reply = <-result:
		if wantErr == nil {
			t.Fatalf("research ended without starting Claude: %+v", reply)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !errors.Is(reply.err, wantErr) || reply.result.Harness != BackendClaude {
		t.Fatalf("research harness=%q error=%v, want Claude with %v", reply.result.Harness, reply.err, wantErr)
	}
}

func TestWebResearchClaudeOwnerSlot(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	reg, named := compactionSlotRegistry(t, BackendClaude)
	f := newResearchTestFixture(t, func(o *Options) {
		useStrictClaudeBackend(o)
		o.AccountSlots, o.SlotAuthPreflight = reg, nil
		o.environ = func() []string { return []string{"CLAUDE_CODE_OAUTH_TOKEN=environment-only"} }
	})
	if err := reg.SetActive(BackendClaude, "slot-next"); err != nil {
		t.Fatal(err)
	}
	other, _ := f.h.agentRunning(f.h.leadCaller(), AgentSpawnRequest{Prompt: "named", Tier: "claude.small", Authority: "read-only"})
	if f.h.record(other).AccountSlotID != "slot-next" || f.h.record(f.owner).AccountSlotID != "" {
		t.Fatal("expected distinct named and default owners")
	}
	// Internal jobs belong to req.Owner even when the caller and the active
	// slot both point to another account with unusable credentials.
	writeExpiredClaudeAuth(t, named)
	req := f.req
	req.Caller = f.h.holderOf(other)
	runClaudeResearchSlot(t, f, req, wscred.DefaultAccountSlotID, "", nil)
	setTierRouting(t, f.h.config.Config, `{"nodes":{"playbook-web-research":{"small":"claude.small"}}}`)
	runClaudeResearchSlot(t, f, req, wscred.DefaultAccountSlotID, "", nil)

	writeTestClaudeAuth(t, named, "restored")
	if err := reg.SetActive(BackendClaude, wscred.DefaultAccountSlotID); err != nil {
		t.Fatal(err)
	}
	req = f.req
	req.Owner = other
	runClaudeResearchSlot(t, f, req, "slot-next", named, nil)
}

func TestWebResearchClaudeActiveSlotAtLaunch(t *testing.T) {
	for _, scenario := range []string{"pinned default", "pinned named", "launch denied"} {
		t.Run(scenario, func(t *testing.T) {
			reg, named := compactionSlotRegistry(t, BackendClaude)
			slot, dir, next := "slot-next", named, wscred.DefaultAccountSlotID
			if scenario == "pinned default" {
				slot, dir, next = wscred.DefaultAccountSlotID, "", "slot-next"
			}
			var checks atomic.Int32
			f := newResearchTestFixture(t, func(o *Options) {
				useStrictClaudeBackend(o)
				o.AccountSlots = reg
				o.environ = func() []string { return []string{"CLAUDE_CODE_OAUTH_TOKEN=environment-only"} }
				wantHome := dir
				if slot == wscred.DefaultAccountSlotID {
					wantHome = filepath.Join(o.ExplicitHome, ".claude")
				}
				o.SlotAuthPreflight = func(harness, home string) error {
					if harness != BackendClaude || home != wantHome {
						return errors.New("checked the wrong research account")
					}
					switch checks.Add(1) {
					case 1:
						// Change the active account between readiness and launch.
						return reg.SetActive(BackendClaude, next)
					case 2:
						if scenario == "launch denied" {
							return os.ErrPermission
						}
						if scenario == "pinned named" {
							// A lookup after admission would lose the directory.
							return reg.RemoveSlot(BackendClaude, slot)
						}
					}
					return nil
				}
			})
			// A Werk owner has no Claude slot to inherit.
			owner, _ := f.h.agentRunning(f.h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "werk.small", Authority: "read-only"})
			if err := reg.SetActive(BackendClaude, slot); err != nil {
				t.Fatal(err)
			}
			setTierRouting(t, f.h.config.Config, `{"nodes":{"playbook-web-research":{"small":"claude.small"}}}`)
			req := f.req
			req.Owner = owner
			var wantErr error
			if scenario == "launch denied" {
				wantErr = os.ErrPermission
			}
			runClaudeResearchSlot(t, f, req, slot, dir, wantErr)
			if n := checks.Load(); n != 2 {
				t.Fatalf("preflight calls = %d, want readiness and launch", n)
			}
		})
	}
}

func TestWebResearchConcurrentBudgetAndScratchCleanup(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	var changed atomic.Int32
	f.h.runner.SetWebResearchChanged(func() { changed.Add(1) })
	first := startResearchTestCall(f, context.Background(), nil, f.req)
	second := startResearchTestCall(f, context.Background(), nil, f.req)
	a := receiveResearch(t, "first independent start", f.backend.starts)
	b := receiveResearch(t, "second independent start", f.backend.starts)
	// Both helpers have reached Send with neither allowed to finish: a shared
	// fifoLock would prevent the second barrier from ever being reached.
	wstestutil.WaitSignal(t, "first research prompt", a.proc.sent)
	wstestutil.WaitSignal(t, "second research prompt", b.proc.sent)
	if a.spec.Cwd == b.spec.Cwd || a.spec.Cwd != a.spec.Root || !a.spec.Ephemeral || !a.spec.WebResearchOnly || a.spec.PermissionLevel != PermissionReadOnly || !webResearchPrompt(a.spec.SystemPrompt) {
		t.Fatalf("isolated search-only specs: %+v / %+v", a.spec, b.spec)
	}
	cfg, _, key := a.spec.sessionConfig()
	if cfg.RepoRoot != f.req.Caller.Config.RepoRoot || key != f.req.Caller.PolicyKey {
		t.Fatalf("session config lost: %+v key=%s", cfg, key)
	}
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "per-turn limit reached") {
		t.Fatalf("concurrent third call: %v", err)
	}
	if n := f.h.runner.ExecLiveCounts()[f.owner]; n != 2 {
		t.Fatalf("live jobs before promotion = %d", n)
	}
	// Binding hosted jobs with the same map in both views must add research
	// once in each, without aliasing/double-counting.
	jobs := newFakeExecJobs()
	jobs.set(f.owner, 3)
	f.h.runner.BindExecJobs(jobs)
	if self, _ := f.h.runner.BgExecCounts(f.owner); self != 5 {
		t.Fatalf("merged agent count = %d", self)
	}
	jobs.set(f.owner, 0)
	f.h.runner.ExecJobsChanged()
	a.proc.reply(researchAnswer)
	b.proc.reply(researchAnswer)
	for _, ch := range []<-chan researchTestReply{first, second} {
		reply := receiveResearch(t, "inline completion", ch)
		if reply.err != nil || reply.result.Outcome != WebResearchOutcomeDone || reply.result.Status != "done" || reply.result.Text != researchAnswer || reply.result.Harness != BackendClaude || reply.result.Model == "" {
			t.Fatalf("inline result: %+v", reply)
		}
	}
	assertResearchCleaned(t, a, b)
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "per-turn limit reached") {
		t.Fatalf("sequential third call: %v", err)
	}
	if rec := f.h.record(f.owner); len(rec.AcceptedEvents) != 0 {
		t.Fatalf("inline completion sent a notice: %v", rec.AcceptedEvents)
	}
	if changed.Load() < 4 || f.h.runner.execLive(f.owner) != 0 {
		t.Fatalf("observer/counts: changed=%d live=%d", changed.Load(), f.h.runner.execLive(f.owner))
	}
}

func TestWebResearchFailedAttemptChargedAndNextTurnResets(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	f.backend.fail.Store(true)
	for i := 0; i < 2; i++ {
		if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "start failed") {
			t.Fatalf("failed attempt %d: %v", i, err)
		}
	}
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "per-turn limit reached") {
		t.Fatalf("failed calls refunded budget: %v", err)
	}
	before := f.h.runner.CurrentTurnGen(f.owner)
	f.ownerProc.reply("first turn done")
	eventually(t, "owner holds finished report", func() bool { return f.h.state(f.owner).Status == StatusIdle })
	if _, err := f.h.runner.Send(f.owner, "next turn"); err != nil {
		t.Fatal(err)
	}
	f.ownerProc.nextSent(t)
	eventually(t, "new turn admitted", func() bool { return f.h.runner.CurrentTurnGen(f.owner) > before })
	f.backend.fail.Store(false)
	call := startResearchTestCall(f, context.Background(), nil, f.req)
	start := receiveResearch(t, "research after turn reset", f.backend.starts)
	wstestutil.WaitSignal(t, "research send after reset", start.proc.sent)
	start.proc.reply(researchAnswer)
	if reply := receiveResearch(t, "reset turn result", call); reply.err != nil {
		t.Fatal(reply.err)
	}
	assertResearchCleaned(t, start)
	// beginTurn must also advance quiet/unsolicited turns and started must not
	// advance the same already prepared turn a second time.
	c := f.h.runner.conv(f.owner)
	c.do(func() {
		c.setStatus(func() { c.turn = false })
		gen := c.turnGen.Load()
		c.beginTurn(true)
		if c.turnGen.Load() != gen+1 {
			t.Error("quiet beginTurn failed to advance generation")
		}
		c.started()
		if c.turnGen.Load() != gen+1 {
			t.Error("started double-counted the prepared turn")
		}
	})
}

func TestWebResearchPromotionPublicationAndLeafLiveness(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	drain, publishing, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var published atomic.Bool
	req := f.req
	req.OnPromote = func(res WebResearchResult) error {
		if res.ID == "" || res.Outcome != WebResearchOutcomePromoted || res.Status != "running" {
			t.Errorf("publication: %+v", res)
		}
		close(publishing)
		<-release
		published.Store(true)
		return nil
	}
	call := startResearchTestCall(f, context.Background(), drain, req)
	start := receiveResearch(t, "research start", f.backend.starts)
	wstestutil.WaitSignal(t, "research prompt", start.proc.sent)
	close(drain)
	wstestutil.WaitSignal(t, "promotion publication entered", publishing)
	f.ownerProc.reply("Research is running; await its completion.")
	c := f.h.runner.conv(f.owner)
	eventually(t, "leaf done report held by research", func() bool {
		st := f.h.state(f.owner)
		return st.Holding && st.HoldingShell && st.Status == StatusIdle
	})
	if self, _ := f.h.runner.BgExecCounts(f.owner); self != 1 {
		t.Fatalf("self count = %d", self)
	}
	if _, desc := f.h.runner.BgExecCounts(leadParent.ReplyID); desc != 1 {
		t.Fatalf("descendant count = %d", desc)
	}
	c.mu.Lock()
	awake := c.awakeLocked()
	c.mu.Unlock()
	if !awake || !c.ownsLiveExec() {
		t.Fatal("leaf slept with promoted research")
	}
	for _, st := range f.h.runner.List() {
		if strings.HasPrefix(st.ID, "research_") {
			t.Fatalf("helper in Runner.List: %+v", st)
		}
	}
	for _, st := range f.h.runner.AgentList(f.h.leadCaller()) {
		if strings.Contains(st.Address, "research_") {
			t.Fatalf("helper in AgentList: %+v", st)
		}
	}
	// Completion has cleaned the process while publication is still blocked.
	// Counts and the held report must survive this concrete race boundary.
	start.proc.reply(researchAnswer)
	wstestutil.WaitSignal(t, "helper closed during publication", start.proc.closed)
	eventually(t, "helper terminal while publishing", func() bool {
		f.h.runner.webResearch.mu.Lock()
		defer f.h.runner.webResearch.mu.Unlock()
		for _, job := range f.h.runner.webResearch.jobs {
			return job.terminal
		}
		return false
	})
	if rec := f.h.record(f.owner); len(rec.AcceptedEvents) != 0 {
		t.Fatal("notice overtook ID publication")
	}
	if n := f.h.runner.execLive(f.owner); n != 1 {
		t.Fatalf("terminal publishing job stopped holding leaf: %d", n)
	}
	if reports := f.reports.list(); len(reports) != 0 {
		t.Fatalf("leaf report escaped before wake: %+v", reports)
	}
	admitting, allowAdmission := make(chan struct{}), make(chan struct{})
	var allowOnce sync.Once
	t.Cleanup(func() { allowOnce.Do(func() { close(allowAdmission) }) })
	f.h.runner.opts.admitCompletionAdmitting = func(id string) {
		if id != f.owner {
			return
		}
		if !published.Load() {
			t.Error("completion admission before published ID")
		}
		close(admitting)
		<-allowAdmission
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "completion admission reached", admitting)
	// The completion writer is at the inbox boundary but cannot yet record
	// c.held. Removing the live count now would let the leaf report escape.
	if f.h.runner.execLive(f.owner) != 1 {
		t.Fatal("research released liveness before inbox admission")
	}
	allowOnce.Do(func() { close(allowAdmission) })
	reply := receiveResearch(t, "promotion result", call)
	if reply.err != nil || reply.result.Outcome != WebResearchOutcomePromoted {
		t.Fatalf("promotion result: %+v", reply)
	}
	sent := f.ownerProc.nextSent(t)
	if block, ok := wsinbox.ParseExecBlock(sent); !ok || block.ID != reply.result.ID || !strings.Contains(block.Body, researchAnswer) {
		t.Fatalf("completion envelope/cited answer: %q", sent)
	}
	eventually(t, "research count released after inbox admission", func() bool { return f.h.runner.execLive(f.owner) == 0 })
	f.ownerProc.reply("Finished with cited evidence.")
	eventually(t, "leaf finishes after research wake", func() bool { return len(f.reports.list()) > 0 })
	c.do(func() {})
	var wakes int
	for _, rec := range readConvRing(t, f.h.dir, f.owner) {
		entry := rec.RingEntry
		if entry.Kind == wslive.RingUser && strings.Contains(entry.Text, reply.result.ID) {
			t.Fatal("research completion became user bubble")
		}
		if entry.Kind == wslive.RingWake && entry.Cause == "background_exit" && entry.Source == reply.result.ID && strings.Contains(entry.Text, researchAnswer) {
			wakes++
		}
	}
	if wakes != 1 {
		t.Fatalf("background_exit cited wake rows = %d", wakes)
	}
	assertResearchCleaned(t, start)
}

func TestWebResearchCancellationLifecycle(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"interrupt", "close", "runner-close", "call-cancel"} {
		t.Run(action, func(t *testing.T) {
			f := newResearchTestFixture(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			drain := make(chan struct{})
			call := startResearchTestCall(f, ctx, drain, f.req)
			start := receiveResearch(t, "cancellable research start", f.backend.starts)
			wstestutil.WaitSignal(t, "cancellable research send", start.proc.sent)
			if action != "call-cancel" {
				close(drain)
				if reply := receiveResearch(t, "promotion before cancellation", call); reply.err != nil || reply.result.Outcome != WebResearchOutcomePromoted {
					t.Fatalf("promotion: %+v", reply)
				}
			}
			switch action {
			case "interrupt":
				if _, _, err := f.h.runner.Interrupt(f.owner); err != nil {
					t.Fatal(err)
				}
			case "close":
				if _, err := f.h.runner.CloseConversation(f.owner); err != nil {
					t.Fatal(err)
				}
			case "runner-close":
				f.h.runner.Close()
			case "call-cancel":
				cancel()
				if reply := receiveResearch(t, "call cancellation result", call); !errors.Is(reply.err, context.Canceled) {
					t.Fatalf("cancel result: %+v", reply)
				}
			}
			assertResearchCleaned(t, start)
			if start.ctx.Err() == nil {
				t.Fatal("helper lifetime not cancelled")
			}
			if self, _ := f.h.runner.BgExecCounts(f.owner); self != 0 {
				t.Fatalf("count after cancel = %d", self)
			}
			if rec, ok := f.h.runner.memoryRecordOf(f.owner); ok && len(rec.AcceptedEvents) != 0 {
				t.Fatalf("stale completion notice after %s: %v", action, rec.AcceptedEvents)
			}
			if action == "interrupt" {
				// A genuinely new turn releases the interrupted generation fence.
				f.ownerProc.reply("interrupted turn ended")
				eventually(t, "interrupted turn settled", func() bool { return !f.h.record(f.owner).TurnOpen })
				if _, err := f.h.runner.Send(f.owner, "new turn after interrupt"); err != nil {
					t.Fatal(err)
				}
				f.ownerProc.nextSent(t)
				next := startResearchTestCall(f, context.Background(), nil, f.req)
				start2 := receiveResearch(t, "research after interrupt", f.backend.starts)
				wstestutil.WaitSignal(t, "research send after interrupt", start2.proc.sent)
				start2.proc.reply(researchAnswer)
				if reply := receiveResearch(t, "research after interrupt result", next); reply.err != nil {
					t.Fatal(reply.err)
				}
				assertResearchCleaned(t, start2)
			}
		})
	}
}

func TestWebResearchPostPromotionCeiling(t *testing.T) {
	t.Parallel()
	const ceiling = 17 * time.Second
	expire, armed := make(chan time.Time, 1), make(chan struct{})
	f := newResearchTestFixture(t, func(o *Options) {
		o.Timer = func(d time.Duration) (<-chan time.Time, func()) {
			if d == ceiling {
				close(armed)
				return expire, func() {}
			}
			timer := time.NewTimer(d)
			return timer.C, func() { timer.Stop() }
		}
	})
	drain := make(chan struct{})
	req := f.req
	req.Ceiling = ceiling
	call := startResearchTestCall(f, context.Background(), drain, req)
	start := receiveResearch(t, "ceiling helper start", f.backend.starts)
	wstestutil.WaitSignal(t, "ceiling helper prompt", start.proc.sent)
	close(drain)
	reply := receiveResearch(t, "ceiling promotion", call)
	if reply.err != nil || reply.result.Outcome != WebResearchOutcomePromoted {
		t.Fatalf("promotion: %+v", reply)
	}
	wstestutil.WaitSignal(t, "post-promotion timer armed", armed)
	expire <- time.Now()
	wstestutil.WaitSignal(t, "ceiling closes process", start.proc.closed)
	eventually(t, "timeout notice accepted", func() bool { return len(f.h.record(f.owner).AcceptedEvents) == 1 })
	eventually(t, "timeout notice steered to running owner", func() bool {
		steers, _ := f.ownerProc.steered()
		return len(steers) == 1
	})
	steers, _ := f.ownerProc.steered()
	if block, ok := wsinbox.ParseExecBlock(steers[0]); !ok || !strings.Contains(block.Body, "timed out") || block.ID != reply.result.ID {
		t.Fatalf("timeout notice: %q", steers[0])
	}
	eventually(t, "ceiling job removed", func() bool { return f.h.runner.execLive(f.owner) == 0 })
	assertResearchCleaned(t, start)
}

func TestWebResearchSyncTimerAndDrainCancellation(t *testing.T) {
	t.Parallel()
	window, armed := make(chan time.Time, 1), make(chan struct{}, 1)
	const syncWindow = 13 * time.Second
	f := newResearchTestFixture(t, func(o *Options) {
		o.Timer = func(d time.Duration) (<-chan time.Time, func()) {
			if d == syncWindow {
				armed <- struct{}{}
				return window, func() {}
			}
			timer := time.NewTimer(d)
			return timer.C, func() { timer.Stop() }
		}
	})
	req := f.req
	req.SyncWindow = syncWindow
	call := startResearchTestCall(f, context.Background(), nil, req)
	start := receiveResearch(t, "sync timer helper", f.backend.starts)
	wstestutil.WaitSignal(t, "sync timer send", start.proc.sent)
	wstestutil.WaitSignal(t, "sync timer armed", armed)
	window <- time.Now()
	if reply := receiveResearch(t, "sync timer promotion", call); reply.err != nil || reply.result.Outcome != WebResearchOutcomePromoted {
		t.Fatalf("window promotion: %+v", reply)
	}
	// Cancelling the MCP call after drain must still promote, preserving the
	// independent helper lifetime even though the caller's context is closed.
	drain := make(chan struct{})
	close(drain)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	second := startResearchTestCall(f, ctx, drain, f.req)
	start2 := receiveResearch(t, "drained cancelled call still starts", f.backend.starts)
	if reply := receiveResearch(t, "drained cancellation promotion", second); reply.err != nil || reply.result.Outcome != WebResearchOutcomePromoted {
		t.Fatalf("drained cancellation: %+v", reply)
	}
	if start.ctx.Err() != nil || start2.ctx.Err() != nil {
		t.Fatal("promotion cancelled helper")
	}
	f.h.runner.stopWebResearch(f.owner, false)
	assertResearchCleaned(t, start, start2)
}

func TestWebResearchAdmissionValidationFenceAndConcurrencyCap(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	for _, req := range []WebResearchRequest{{Prompt: "question"}, {Owner: f.owner, Prompt: " \t"}, {Owner: "unknown", Prompt: "question"}} {
		if _, err := f.h.runner.RunWebResearch(context.Background(), nil, req); err == nil {
			t.Fatalf("admitted invalid request: %+v", req)
		}
	}
	f.h.runner.fenceExec([]string{f.owner})
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "closing") {
		t.Fatalf("fence refused incorrectly: %v", err)
	}
	f.h.runner.unfenceExec(f.owner)
	f.h.runner.webResearch.cap = 1
	call := startResearchTestCall(f, context.Background(), nil, f.req)
	start := receiveResearch(t, "capped helper start", f.backend.starts)
	wstestutil.WaitSignal(t, "capped helper prompt", start.proc.sent)
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "concurrency limit") {
		t.Fatalf("safety cap: %v", err)
	}
	start.proc.reply(researchAnswer)
	if reply := receiveResearch(t, "capped helper result", call); reply.err != nil {
		t.Fatal(reply.err)
	}
	assertResearchCleaned(t, start)
}

func TestWebResearchReplyFallbackAndFailures(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"partial", "fatal", "model-failure", "turn-error", "channel-close"} {
		t.Run(kind, func(t *testing.T) {
			f := newResearchTestFixture(t, nil)
			call := startResearchTestCall(f, context.Background(), nil, f.req)
			start := receiveResearch(t, "reply fixture start", f.backend.starts)
			wstestutil.WaitSignal(t, "reply fixture send", start.proc.sent)
			switch kind {
			case "partial":
				start.proc.emit(Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: researchAnswer}}, Event{TurnEnd: true})
			case "fatal":
				start.proc.emit(Event{Fatal: errors.New("fatal fixture")})
			case "model-failure":
				start.proc.emit(Event{ModelFailure: "model fixture"})
			case "turn-error":
				start.proc.emit(Event{TurnEnd: true, TurnError: "turn fixture"})
			case "channel-close":
				_ = start.proc.Close()
			}
			reply := receiveResearch(t, "reply fixture outcome", call)
			if kind == "partial" {
				if reply.err != nil || reply.result.Text != researchAnswer {
					t.Fatalf("partial fallback: %+v", reply)
				}
			} else if reply.err == nil {
				t.Fatalf("%s succeeded", kind)
			}
			assertResearchCleaned(t, start)
		})
	}
}

func TestWebResearchRoutingFailureStaysCharged(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	if _, err := wsconfig.SetAgentTierValue(f.h.config.Config, true, "small", BackendWerk, wsconfig.AgentTier{Backend: BackendWerk, Provider: "local/desk", Model: "local-model"}); err != nil {
		t.Fatal(err)
	}
	setTierRouting(t, f.h.config.Config, `{"nodes":{"playbook-web-research":{"small":"werk.small"}}}`)
	// An explicitly local Werk target must fail before starting a helper.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 2; i++ {
		reply := receiveResearch(t, "routing refusal", startResearchTestCall(f, ctx, nil, f.req))
		if reply.err == nil || !strings.Contains(reply.err.Error(), "anti-recursion") {
			t.Fatalf("searchless route: %+v", reply)
		}
	}
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "per-turn limit reached") {
		t.Fatalf("routing failure refunded budget: %v", err)
	}
}

type nilResearchExecJobs struct{ *fakeExecJobs }

func (nilResearchExecJobs) RunningOwners() map[string]int      { return nil }
func (nilResearchExecJobs) RunningAgentOwners() map[string]int { return nil }

func TestWebResearchCountsWithEmptyHostedSnapshots(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	f.h.runner.BindExecJobs(nilResearchExecJobs{newFakeExecJobs()})
	call := startResearchTestCall(f, context.Background(), nil, f.req)
	start := receiveResearch(t, "helper with empty hosted snapshots", f.backend.starts)
	wstestutil.WaitSignal(t, "helper prompt with empty snapshots", start.proc.sent)
	if self, _ := f.h.runner.BgExecCounts(f.owner); self != 1 {
		t.Fatalf("research lost beside empty hosted snapshots: %d", self)
	}
	start.proc.reply(researchAnswer)
	if reply := receiveResearch(t, "empty snapshot helper completion", call); reply.err != nil {
		t.Fatal(reply.err)
	}
	assertResearchCleaned(t, start)
}

func TestWebResearchBudgetResetsAfterOwnerRehydration(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, func(o *Options) { o.ParkIdleChildren = true })
	f.backend.fail.Store(true)
	for i := 0; i < 2; i++ {
		if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil {
			t.Fatal("expected charged start failure")
		}
	}
	before := f.h.runner.CurrentTurnGen(f.owner)
	f.ownerProc.reply("first turn done")
	eventually(t, "first turn settled before parking", func() bool {
		rec := f.h.record(f.owner)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	f.h.asleep(f.owner)
	eventually(t, "research owner parked", func() bool {
		return f.h.runner.isParked(f.owner) && !f.h.runner.residentConv(f.owner)
	})
	n := f.h.backend.startCount()
	if _, err := f.h.runner.Send(f.owner, "next turn"); err != nil {
		t.Fatal(err)
	}
	f.h.backend.waitProc(t, n).nextSent(t)
	if gen := f.h.runner.CurrentTurnGen(f.owner); gen <= before {
		t.Fatalf("generation reused across rehydration: before=%d after=%d", before, gen)
	}
	f.backend.fail.Store(false)
	call := startResearchTestCall(f, context.Background(), nil, f.req)
	start := receiveResearch(t, "research after owner rehydration", f.backend.starts)
	wstestutil.WaitSignal(t, "rehydrated owner research prompt", start.proc.sent)
	start.proc.reply(researchAnswer)
	if reply := receiveResearch(t, "rehydrated research result", call); reply.err != nil {
		t.Fatal(reply.err)
	}
	assertResearchCleaned(t, start)
}

func TestWebResearchInterruptAdmissionFence(t *testing.T) {
	t.Parallel()
	for _, admitted := range []bool{false, true} {
		t.Run(fmt.Sprintf("admitted-before-interrupt=%t", admitted), func(t *testing.T) {
			f := newResearchTestFixture(t, nil)
			var start researchTestStart
			if admitted {
				drain := make(chan struct{})
				call := startResearchTestCall(f, context.Background(), drain, f.req)
				start = receiveResearch(t, "pre-interrupt helper", f.backend.starts)
				wstestutil.WaitSignal(t, "pre-interrupt prompt", start.proc.sent)
				close(drain)
				if reply := receiveResearch(t, "promotion", call); reply.err != nil {
					t.Fatal(reply.err)
				}
			}
			// Hold the actor so Interrupt's early fence is observable before its
			// actor callback; research admission runs independently of that actor.
			entered, release, actorDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			go func() { f.h.runner.resident(f.owner).do(func() { close(entered); <-release }); close(actorDone) }()
			wstestutil.WaitSignal(t, "actor held", entered)
			interrupted := make(chan error, 1)
			go func() { _, _, err := f.h.runner.Interrupt(f.owner); interrupted <- err }()
			eventually(t, "interrupt admission fence installed", func() bool {
				s := &f.h.runner.webResearch
				s.mu.Lock()
				defer s.mu.Unlock()
				return s.interrupted[f.owner].active
			})
			s := &f.h.runner.webResearch
			s.mu.Lock()
			before := s.budgets[f.owner]
			s.mu.Unlock()
			if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "turn was interrupted") {
				t.Fatalf("fenced admission: %v", err)
			}
			s.mu.Lock()
			after := s.budgets[f.owner]
			s.mu.Unlock()
			if before != after {
				t.Fatalf("refusal charged budget: before=%+v after=%+v", before, after)
			}
			select {
			case extra := <-f.backend.starts:
				t.Fatalf("fenced admission started helper: %+v", extra)
			default:
			}
			unblock()
			wstestutil.WaitSignal(t, "actor released", actorDone)
			if err := receiveResearch(t, "interrupt joined helpers", interrupted); err != nil {
				t.Fatal(err)
			}
			if admitted {
				assertResearchCleaned(t, start)
				if start.ctx.Err() == nil {
					t.Fatal("helper not cancelled")
				}
			}
			if rec, ok := f.h.runner.memoryRecordOf(f.owner); ok && len(rec.AcceptedEvents) != 0 {
				t.Fatalf("stale completion: %v", rec.AcceptedEvents)
			}
			f.ownerProc.reply("interrupted turn ended")
			eventually(t, "interrupted turn settled", func() bool { return !f.h.record(f.owner).TurnOpen })
			if _, err := f.h.runner.Send(f.owner, "new turn"); err != nil {
				t.Fatal(err)
			}
			f.ownerProc.nextSent(t)
			call := startResearchTestCall(f, context.Background(), nil, f.req)
			next := receiveResearch(t, "new generation helper", f.backend.starts)
			wstestutil.WaitSignal(t, "new generation prompt", next.proc.sent)
			next.proc.reply(researchAnswer)
			if reply := receiveResearch(t, "new generation result", call); reply.err != nil {
				t.Fatal(reply.err)
			}
			assertResearchCleaned(t, next)
		})
	}
}

func TestWebResearchInterruptUnknownOwnerCleansFence(t *testing.T) {
	t.Parallel()
	f := newResearchTestFixture(t, nil)
	if _, _, err := f.h.runner.Interrupt("unknown-owner"); err == nil {
		t.Fatal("unknown owner accepted")
	}
	s := &f.h.runner.webResearch
	s.mu.Lock()
	_, retained := s.interrupted["unknown-owner"]
	s.mu.Unlock()
	if retained {
		t.Fatal("unknown owner retained interrupt fence")
	}
	// Generation zero is a real fence value, distinguished by active.
	c := f.h.runner.resident(f.owner)
	c.turnGen.Store(0)
	f.h.runner.fenceWebResearchInterrupt(f.owner, 0)
	if _, err := f.h.runner.RunWebResearch(context.Background(), nil, f.req); err == nil || !strings.Contains(err.Error(), "turn was interrupted") {
		t.Fatalf("zero generation fence: %v", err)
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const runnerResearchAnswer = "Version 3 is supported. [Official documentation](https://example.org/docs/v3)."

// The backend keeps the owner turn open and each research process at its Send
// boundary until the test supplies an event. No external harness is launched.
type mcpResearchBackend struct {
	mu        sync.Mutex
	starts    []mcpResearchStart
	started   chan mcpResearchStart
	startGate <-chan struct{}
	fail      bool
}

type mcpResearchStart struct {
	spec wsagent.StartSpec
	proc *mcpResearchProcess
}

func (b *mcpResearchBackend) Start(_ context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if spec.Ephemeral && b.fail {
		start := mcpResearchStart{spec: spec}
		b.starts = append(b.starts, start)
		b.started <- start
		return nil, errors.New("research fixture start failed")
	}
	p := &mcpResearchProcess{events: make(chan wsagent.Event, 16), inputSent: make(chan struct{}, 16), interrupted: make(chan struct{}, 1)}
	start := mcpResearchStart{spec, p}
	b.starts = append(b.starts, start)
	b.started <- start
	if b.startGate != nil {
		<-b.startGate
	}
	return p, nil
}

func (b *mcpResearchBackend) snapshot() []mcpResearchStart {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]mcpResearchStart(nil), b.starts...)
}

func (b *mcpResearchBackend) setFailure(fail bool) {
	b.mu.Lock()
	b.fail = fail
	b.mu.Unlock()
}

type mcpResearchProcess struct {
	mu          sync.Mutex
	events      chan wsagent.Event
	inputSent   chan struct{}
	interrupted chan struct{}
	inputs      []string
	closed      bool
}

func (p *mcpResearchProcess) Events() <-chan wsagent.Event { return p.events }
func (p *mcpResearchProcess) Send(text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("research fixture process closed")
	}
	p.inputs = append(p.inputs, text)
	p.inputSent <- struct{}{}
	return nil
}
func (p *mcpResearchProcess) Interrupt() error {
	select {
	case p.interrupted <- struct{}{}:
	default:
	}
	return nil
}
func (p *mcpResearchProcess) SetModel(string) error  { return wsagent.ErrUnsupported }
func (p *mcpResearchProcess) SetEffort(string) error { return wsagent.ErrUnsupported }
func (p *mcpResearchProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.events)
	}
	return nil
}
func (p *mcpResearchProcess) reply(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.events <- wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
	p.events <- wsagent.Event{TurnEnd: true}
}
func (p *mcpResearchProcess) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.inputs...)
}

type mcpResearchTimer struct {
	duration time.Duration
	c        chan time.Time
	stopped  bool
}

type mcpResearchClock struct {
	mu         sync.Mutex
	registered chan *mcpResearchTimer
}

func (c *mcpResearchClock) timer(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &mcpResearchTimer{duration: d, c: make(chan time.Time, 1)}
	c.registered <- timer
	return timer.c, func() { c.mu.Lock(); timer.stopped = true; c.mu.Unlock() }
}

func (c *mcpResearchClock) fire(t *testing.T, duration time.Duration) {
	t.Helper()
	for {
		timer := receiveMCPResearch(t, "research timer registered", c.registered)
		c.mu.Lock()
		if timer.duration == duration && !timer.stopped {
			timer.c <- time.Unix(1, 0)
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
	}
}

type mcpResearchRunnerFixture struct {
	s          *Server
	runner     *wsagent.Runner
	backend    *mcpResearchBackend
	clock      *mcpResearchClock
	owner, key string
	ownerProc  *mcpResearchProcess
	research   []mcpResearchStart
}

func newMCPResearchRunnerFixture(t *testing.T) *mcpResearchRunnerFixture {
	t.Helper()
	setupWorkflowManualNoteEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	root := t.TempDir()
	initGit(t, root)
	keys := NewAgentKeyStore()
	backend := &mcpResearchBackend{started: make(chan mcpResearchStart, 32)}
	clock := &mcpResearchClock{registered: make(chan *mcpResearchTimer, 64)}
	regs := wsagent.BuiltinBackendRegistrations()
	for _, harness := range []string{wsagent.BackendWerk, wsagent.BackendClaude} {
		reg := regs[harness]
		reg.Backend = backend
		if harness == wsagent.BackendWerk {
			reg.Backend = wsagent.WrapDurableBackend(backend)
		}
		reg.WorkerHTTPMCP = false
		reg.ExecCutover = nil
		regs[harness] = reg
	}
	// Only these two backends exist in this fixture: Werk owns the turn,
	// while the configured Claude small slot supplies isolated web research.
	regs = map[string]wsagent.BackendRegistration{wsagent.BackendWerk: regs[wsagent.BackendWerk], wsagent.BackendClaude: regs[wsagent.BackendClaude]}
	cfg := wsconfig.Options{RepoRoot: root}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", "research-small", wsagent.BackendClaude, "low"); err != nil {
		t.Fatal(err)
	}
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: t.TempDir(), ExplicitHome: t.TempDir(), SlotAuthPreflight: func(string, string) error { return nil },
		Backends: regs, Keys: keys, LeadKeys: keys, Config: cfg,
		TierRoles: PackagedTierRoles, Timer: clock.timer,
		WSMCP: func(root string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/fixture/ws-mcp", Args: []string{"serve", "--stdio", "--root", root}}, nil
		},
	})
	runner.SetEndpoint("http://127.0.0.1:1")
	runner.Start(nil)
	t.Cleanup(runner.Close)
	whiteboard := false
	state, err := runner.CreateLead(wsagent.BackendWerk, root, wsagent.LeadOptions{Model: "owner-model", WhiteboardFirst: &whiteboard, PermissionLevel: wsagent.PermissionReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := runner.RecordByReplyID(state.ID)
	if !ok {
		t.Fatal("created research owner has no record")
	}
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Harness: wsagent.BackendWerk, Conversation: state.ID,
		Env:           append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+rec.WSKey, envAllowedTools+"=web.research"),
		CallerBinding: runner, AgentBackends: runner, RecordReader: runner, WebResearch: runner,
		FileWrites: &FileWriteSession{Root: root, Authority: wsfs.AuthorityReadOnly},
	})
	t.Cleanup(s.Close)
	setGlobalConfigForTest(t, s, rec.WSKey, wsconfig.ItemWerkWebResearch, "always")
	setGlobalConfigForTest(t, s, rec.WSKey, wsconfig.ItemWerkWebResearchSyncWindowSeconds, "3600")
	f := &mcpResearchRunnerFixture{s: s, runner: runner, backend: backend, clock: clock, owner: state.ID, key: rec.WSKey}
	if _, err := runner.Send(f.owner, "Research the version support question."); err != nil {
		t.Fatal(err)
	}
	f.ownerProc = receiveMCPResearch(t, "owner process started", backend.started).proc
	wstestutil.WaitSignal(t, "owner received its first turn", f.ownerProc.inputSent)
	if gen := runner.CurrentTurnGen(f.owner); gen == 0 {
		t.Fatal("owner has no running turn generation")
	}
	return f
}

type mcpResearchCall struct {
	result response
	done   chan struct{}
}

// Go through normal MCP dispatch, including session/authority/tool admission.
func (f *mcpResearchRunnerFixture) startCall(t *testing.T, id int) *mcpResearchCall {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": "web.research", "arguments": map[string]any{"session_key": f.key, "prompt": "  Find versioned official evidence.  "}})
	if err != nil {
		t.Fatal(err)
	}
	call := &mcpResearchCall{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); call.await(t) })
	go func() {
		res := f.s.handle(ctx, request{JSONRPC: "2.0", ID: json.RawMessage(fmt.Sprint(id)), Method: "tools/call", Params: params})
		call.result = res
		close(call.done)
	}()
	return call
}

func (c *mcpResearchCall) await(t *testing.T) response {
	t.Helper()
	wstestutil.WaitSignal(t, "MCP research call returned", c.done)
	return c.result
}

func receiveMCPResearch[T any](t *testing.T, condition string, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case value := <-ch:
		return value
	case <-timer.C:
		t.Fatalf("waiting for %s", condition)
	}
	var zero T
	return zero
}

func mcpResearchText(t *testing.T, res response, wantError bool) string {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if res.Error != nil || len(decoded.Result.Content) != 1 || decoded.Result.IsError != wantError {
		t.Fatalf("MCP result (want error %v): %s", wantError, raw)
	}
	return decoded.Result.Content[0].Text
}

func (f *mcpResearchRunnerFixture) researchStarts(t *testing.T, count int) []mcpResearchStart {
	t.Helper()
	for len(f.research) < count {
		start := receiveMCPResearch(t, "research process started", f.backend.started)
		if start.proc == nil {
			continue
		} // A charged failed launch has no Send.
		wstestutil.WaitSignal(t, "research received its brief", start.proc.inputSent)
		f.research = append(f.research, start)
	}
	return append([]mcpResearchStart(nil), f.research...)
}

func (f *mcpResearchRunnerFixture) nextTurn(t *testing.T) {
	t.Helper()
	before := f.runner.CurrentTurnGen(f.owner)
	f.ownerProc.reply("This turn is complete.")
	wstestutil.Wait(t, "owner idle before next turn", func() (bool, string) {
		state, err := f.runner.Get(f.owner)
		return err == nil && state.Status == wsagent.StatusIdle, fmt.Sprintf("state=%+v err=%v", state, err)
	})
	if _, err := f.runner.Send(f.owner, "Next research turn."); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "owner received its next turn", f.ownerProc.inputSent)
	wstestutil.Wait(t, "new owner turn advances budget generation", func() (bool, string) {
		gen := f.runner.CurrentTurnGen(f.owner)
		return gen > before, fmt.Sprintf("turn generation %d, previous %d", gen, before)
	})
}

func TestWebResearchRunnerInlineCitedAnswer(t *testing.T) {
	f := newMCPResearchRunnerFixture(t)
	call := f.startCall(t, 1)
	start := f.researchStarts(t, 1)[0]
	if !start.spec.WebResearchOnly || start.spec.PermissionLevel != wsagent.PermissionReadOnly || start.spec.Root == f.s.root || start.spec.Cwd != start.spec.Root || start.spec.Model != "research-small" {
		t.Fatalf("isolated helper spec: %+v", start.spec)
	}
	if !strings.Contains(start.spec.SystemPrompt, wsagent.PlaybookWebResearchOnlyMarker) || !strings.Contains(start.proc.sent()[0], "Find versioned official evidence.") {
		t.Fatalf("helper missed rendered research playbook or brief: %+v / %q", start.spec, start.proc.sent())
	}
	if self, _ := f.runner.BgExecCounts(f.owner); self != 1 {
		t.Fatalf("running research count = %d", self)
	}
	start.proc.reply(runnerResearchAnswer)
	if text := mcpResearchText(t, call.await(t), false); text != runnerResearchAnswer {
		t.Fatalf("inline answer = %q", text)
	}
	if _, err := os.Stat(start.spec.Cwd); !os.IsNotExist(err) {
		t.Fatalf("scratch retained after inline return: %v", err)
	}
	if self, _ := f.runner.BgExecCounts(f.owner); self != 0 {
		t.Fatalf("completed research count = %d", self)
	}
	rec, _ := f.runner.RecordByReplyID(f.owner)
	if len(rec.AcceptedEvents) != 0 || len(f.ownerProc.sent()) != 1 {
		t.Fatalf("inline completion emitted a wake: events=%v inputs=%q", rec.AcceptedEvents, f.ownerProc.sent())
	}
}

func TestWebResearchRunnerPromotionAndCompletionWake(t *testing.T) {
	for _, trigger := range []string{"timer", "drain"} {
		t.Run(trigger, func(t *testing.T) {
			f := newMCPResearchRunnerFixture(t)
			call := f.startCall(t, 1)
			start := f.researchStarts(t, 1)[0]
			if trigger == "timer" {
				f.clock.fire(t, time.Hour)
			} else if !f.s.Drain(context.Background()) {
				t.Fatal("drain did not finish")
			}
			text := mcpResearchText(t, call.await(t), false)
			var running struct{ Status, ID, Message string }
			if err := json.Unmarshal([]byte(text), &running); err != nil {
				t.Fatalf("promotion JSON: %q: %v", text, err)
			}
			if running.Status != "running" || !strings.HasPrefix(running.ID, "research_") || !strings.Contains(running.Message, "Do not poll or sleep") || !strings.Contains(running.Message, "end your turn now") {
				t.Fatalf("promotion guidance: %+v", running)
			}
			if self, _ := f.runner.BgExecCounts(f.owner); self != 1 {
				t.Fatalf("promotion released research liveness: %d", self)
			}
			for _, state := range f.runner.List() {
				if strings.HasPrefix(state.ID, "research_") {
					t.Fatalf("ephemeral helper became a conversation: %+v", state)
				}
			}
			// The owner follows the returned guidance. Completion must wake it
			// automatically after the owner has actually ended its current turn.
			f.ownerProc.reply("Research is running; awaiting the cited result.")
			wstestutil.Wait(t, "owner ended turn before research completion", func() (bool, string) {
				state, err := f.runner.Get(f.owner)
				return err == nil && state.Status == wsagent.StatusIdle, fmt.Sprintf("state=%+v err=%v", state, err)
			})
			start.proc.reply(runnerResearchAnswer)
			wstestutil.WaitSignal(t, "automatic research completion wake", f.ownerProc.inputSent)
			wake := f.ownerProc.sent()[1]
			block, ok := wsinbox.ParseExecBlock(wake)
			if !ok || block.ID != running.ID || !strings.Contains(block.Body, runnerResearchAnswer) || !strings.Contains(block.Body, running.ID+" completed.") || !strings.HasPrefix(wake, "<ws:exec ") {
				t.Fatalf("completion wake = %q; parsed %+v, %v", wake, block, ok)
			}
			wstestutil.Wait(t, "completion releases research live count", func() (bool, string) {
				self, _ := f.runner.BgExecCounts(f.owner)
				return self == 0, fmt.Sprintf("live research=%d", self)
			})
			if _, err := os.Stat(start.spec.Cwd); !os.IsNotExist(err) {
				t.Fatalf("promoted scratch retained: %v", err)
			}
		})
	}
}

func TestWebResearchBudgetSequentialAndNextTurnReset(t *testing.T) {
	f := newMCPResearchRunnerFixture(t)
	for i := 1; i <= 2; i++ {
		call := f.startCall(t, i)
		f.researchStarts(t, i)[i-1].proc.reply(runnerResearchAnswer)
		if text := mcpResearchText(t, call.await(t), false); text != runnerResearchAnswer {
			t.Fatalf("call %d = %q", i, text)
		}
	}
	if text := mcpResearchText(t, f.startCall(t, 3).await(t), true); !strings.Contains(text, "per-turn limit reached (2)") {
		t.Fatalf("sequential budget = %q", text)
	}
	if n := len(f.backend.snapshot()); n != 3 {
		t.Fatalf("over-budget call launched a helper: %d starts", n)
	}
	f.nextTurn(t)
	call := f.startCall(t, 4)
	f.researchStarts(t, 3)[2].proc.reply(runnerResearchAnswer)
	if text := mcpResearchText(t, call.await(t), false); text != runnerResearchAnswer {
		t.Fatalf("next-turn answer = %q", text)
	}
}

func TestWebResearchBudgetConcurrentAdmission(t *testing.T) {
	f := newMCPResearchRunnerFixture(t)
	first, second := f.startCall(t, 1), f.startCall(t, 2)
	starts := f.researchStarts(t, 2)
	if starts[0].spec.Cwd == starts[1].spec.Cwd {
		t.Fatal("concurrent helpers shared scratch")
	}
	if text := mcpResearchText(t, f.startCall(t, 3).await(t), true); !strings.Contains(text, "per-turn limit reached (2)") {
		t.Fatalf("concurrent budget = %q", text)
	}
	if n := len(f.backend.snapshot()); n != 3 {
		t.Fatalf("concurrent over-budget call launched helper: %d starts", n)
	}
	if self, _ := f.runner.BgExecCounts(f.owner); self != 2 {
		t.Fatalf("concurrent live research count = %d", self)
	}
	for _, start := range starts {
		start.proc.reply(runnerResearchAnswer)
	}
	for _, call := range []*mcpResearchCall{first, second} {
		if text := mcpResearchText(t, call.await(t), false); text != runnerResearchAnswer {
			t.Fatalf("concurrent answer = %q", text)
		}
	}
	// Completion does not refund an attempt in the owner's still-open turn.
	if text := mcpResearchText(t, f.startCall(t, 4).await(t), true); !strings.Contains(text, "per-turn limit reached (2)") {
		t.Fatalf("completion refunded budget = %q", text)
	}
}

func TestWebResearchBudgetFailedCallsStayCharged(t *testing.T) {
	f := newMCPResearchRunnerFixture(t)
	f.backend.setFailure(true)
	for i := 1; i <= 2; i++ {
		if text := mcpResearchText(t, f.startCall(t, i).await(t), true); !strings.Contains(text, "research fixture start failed") {
			t.Fatalf("failed attempt %d = %q", i, text)
		}
	}
	f.backend.setFailure(false)
	if text := mcpResearchText(t, f.startCall(t, 3).await(t), true); !strings.Contains(text, "per-turn limit reached (2)") {
		t.Fatalf("failed attempts refunded budget = %q", text)
	}
	if n := len(f.backend.snapshot()); n != 3 {
		t.Fatalf("wrong number of charged attempts: %d starts", n)
	}
	f.nextTurn(t)
	call := f.startCall(t, 4)
	f.researchStarts(t, 1)[0].proc.reply(runnerResearchAnswer)
	if text := mcpResearchText(t, call.await(t), false); text != runnerResearchAnswer {
		t.Fatalf("budget did not reset after failed attempts: %q", text)
	}
}

// The writer exposes the transport boundary before any response bytes escape.
type researchPublicationWriter struct {
	io.Writer
	entered, release, written chan struct{}
}

func (w *researchPublicationWriter) Write(p []byte) (int, error) {
	close(w.entered)
	<-w.release
	n, err := w.Writer.Write(p)
	close(w.written)
	return n, err
}

func TestWebResearchRunnerTransportPublicationBeforeCompletion(t *testing.T) {
	f := newMCPResearchRunnerFixture(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	writer := &researchPublicationWriter{Writer: outW, entered: make(chan struct{}), release: make(chan struct{}), written: make(chan struct{})}
	var release sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- f.s.ServeStdio(ctx, inR, writer) }()
	t.Cleanup(func() {
		release.Do(func() { close(writer.release) })
		cancel()
		inW.Close()
		outR.Close()
		receiveMCPResearch(t, "stdio stopped", served)
	})
	params, _ := json.Marshal(map[string]any{"name": "web.research", "arguments": map[string]any{"session_key": f.key, "prompt": "Find official evidence."}})
	if err := json.NewEncoder(inW).Encode(request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}); err != nil {
		t.Fatal(err)
	}
	start := f.researchStarts(t, 1)[0]
	f.clock.fire(t, time.Hour)
	wstestutil.WaitSignal(t, "response entered transport writer", writer.entered)
	ceiling := receiveMCPResearch(t, "promotion ceiling registered", f.clock.registered)
	start.proc.reply(runnerResearchAnswer)
	// Await j.done (closed strictly after finishWebResearchNotice exits its
	// publication-deferral check), proving completion was held back while the
	// transport response remained blocked rather than merely reaching stopCeiling.
	waitCtx, waitCancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer waitCancel()
	if err := f.runner.AwaitWebResearchDoneForTest(waitCtx, f.owner); err != nil {
		t.Fatalf("awaiting terminal web research job: %v", err)
	}
	f.clock.mu.Lock()
	stopped := ceiling.stopped
	f.clock.mu.Unlock()
	if !stopped {
		t.Fatalf("expected promotion ceiling timer to be stopped")
	}
	rec, _ := f.runner.RecordByReplyID(f.owner)
	if len(rec.AcceptedEvents) != 0 || len(f.ownerProc.sent()) != 1 {
		t.Fatalf("completion escaped before ID write: events=%v inputs=%q", rec.AcceptedEvents, f.ownerProc.sent())
	}
	decoded := make(chan response, 1)
	go func() { var res response; _ = json.NewDecoder(outR).Decode(&res); decoded <- res }()
	release.Do(func() { close(writer.release) })
	res := receiveMCPResearch(t, "running response decoded", decoded)
	wstestutil.WaitSignal(t, "response write completed", writer.written)
	var running struct{ Status, ID string }
	if err := json.Unmarshal([]byte(mcpResearchText(t, res, false)), &running); err != nil {
		t.Fatal(err)
	}
	if running.Status != "running" || !strings.HasPrefix(running.ID, "research_") {
		t.Fatalf("running response: %+v", running)
	}
	wstestutil.Wait(t, "completion admitted after transport write", func() (bool, string) {
		rec, _ := f.runner.RecordByReplyID(f.owner)
		ok := slices.Contains(rec.AcceptedEvents, wsinbox.ExecEventPrefix+running.ID+":exit")
		return ok, fmt.Sprintf("accepted=%v", rec.AcceptedEvents)
	})
}

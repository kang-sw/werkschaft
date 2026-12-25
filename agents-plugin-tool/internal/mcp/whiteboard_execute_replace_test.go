package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Deterministic fake for Server.whiteboardReplaceTimer: every arm is
// recorded in order and fired manually by the test, so the 10s force and
// 15s budget edges never depend on wall-clock scheduling.
type replaceTimerEntry struct {
	mu      sync.Mutex
	dur     time.Duration
	fireFn  func()
	stopped bool
	fired   bool
}

type replaceFakeClock struct {
	mu         sync.Mutex
	registered chan *replaceTimerEntry
}

func newReplaceFakeClock() *replaceFakeClock {
	return &replaceFakeClock{registered: make(chan *replaceTimerEntry, 32)}
}

func (c *replaceFakeClock) arm(dur time.Duration, fire func()) func() {
	entry := &replaceTimerEntry{dur: dur, fireFn: fire}
	c.registered <- entry
	return func() {
		entry.mu.Lock()
		entry.stopped = true
		entry.mu.Unlock()
	}
}

func (c *replaceFakeClock) nextPair(t *testing.T) (force, budget *replaceTimerEntry) {
	t.Helper()
	force = receiveMCPResearch(t, "replace force timer", c.registered)
	if force.dur != 10*time.Second {
		t.Fatalf("first drain timer = %v, want force at 10s", force.dur)
	}
	budget = receiveMCPResearch(t, "replace budget timer", c.registered)
	if budget.dur != 15*time.Second {
		t.Fatalf("second drain timer = %v, want budget 15s", budget.dur)
	}
	return force, budget
}

func (e *replaceTimerEntry) fire(t *testing.T) {
	t.Helper()
	e.fired = true
	e.fireFn()
}

func (e *replaceTimerEntry) isStopped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopped
}

func installReplaceClock(f *executeFixture) *replaceFakeClock {
	clock := newReplaceFakeClock()
	f.server.whiteboardReplaceTimer = clock.arm
	return clock
}

func replaceArgs(async bool) map[string]any {
	args := executeArgs()
	args["async"] = async
	args["replace_executor"] = true
	return args
}

func replacePending(f *executeFixture) bool {
	f.boards.mu.Lock()
	defer f.boards.mu.Unlock()
	return f.boards.pendingReplacements[f.key] != nil
}

func replaceReplyCount(f *executeFixture) int {
	f.boards.mu.Lock()
	defer f.boards.mu.Unlock()
	return f.boards.executionReplies[wsmailbox.ReplyID(f.key)]
}

func replaceExecutionFor(f *executeFixture) *boardExecution {
	f.boards.mu.Lock()
	defer f.boards.mu.Unlock()
	return f.boards.executions[f.key]
}

func waitReplacePending(t *testing.T, f *executeFixture) {
	t.Helper()
	wstestutil.Wait(t, "replacement successor registered pending", func() (bool, string) {
		return replacePending(f), "no pending replacement"
	})
}

func replaceProcClosed(w *executeWorker) bool {
	w.proc.mu.Lock()
	defer w.proc.mu.Unlock()
	return w.proc.closed
}

func replaceRouteErr(b *WhiteboardStores, key string) error {
	_, err := b.ReserveBoardRoute(wsagent.BoardRouteRequest{
		BoardKey: key,
		Input:    wsinbox.Record{Name: "input-9.json", Entry: wsinbox.Entry{Parts: []string{"hello"}}},
	})
	return err
}

func waitReplaceTimerStopped(t *testing.T, entries ...*replaceTimerEntry) {
	t.Helper()
	for _, entry := range entries {
		entry := entry
		wstestutil.Wait(t, "drain timer disarmed", func() (bool, string) {
			return entry.isStopped(), "timer still armed"
		})
	}
}

func replaceMailResult(t *testing.T, f *executeFixture, request string) boardExecuteResult {
	t.Helper()
	wstestutil.Wait(t, "predecessor completion mail recorded", func() (bool, string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.mails) >= 1, "no completion mail yet"
	})
	f.mu.Lock()
	mail := f.mails[0]
	f.mu.Unlock()
	text := mail.env.Content
	start := strings.Index(text, "{")
	var result boardExecuteResult
	if start < 0 || json.Unmarshal([]byte(text[start:]), &result) != nil || result.RequestID != request {
		t.Fatalf("unmatched completion mail: %q", text)
	}
	return result
}

func assertPartial41(t *testing.T, got boardExecuteResult) {
	t.Helper()
	item := got.Results["plan"]
	if got.Status != "partial" || item.Status != "partial" ||
		!reflect.DeepEqual(item.IDs, []int{41}) ||
		!reflect.DeepEqual(item.Panels, []string{"p1"}) ||
		!reflect.DeepEqual(item.Entries, []string{"e3"}) {
		t.Fatalf("interrupted predecessor lost committed IDs: %+v", got)
	}
}

func TestWhiteboardExecuteReplaceSchemaDefaultsLegacyBytes(t *testing.T) {
	// Schema: optional boolean defaulting false, never required.
	found := false
	for _, tool := range tools() {
		if tool["name"] != whiteboardExecuteTool {
			continue
		}
		found = true
		schema, _ := tool["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		prop, _ := props["replace_executor"].(map[string]any)
		if prop == nil || prop["type"] != "boolean" || prop["default"] != false {
			t.Fatalf("replace_executor schema = %v", props["replace_executor"])
		}
		var required []string
		switch req := schema["required"].(type) {
		case []string:
			required = req
		case []any:
			for _, v := range req {
				if s, ok := v.(string); ok {
					required = append(required, s)
				}
			}
		}
		for _, name := range required {
			if name == "replace_executor" {
				t.Fatalf("replace_executor must stay optional, required=%v", required)
			}
		}
	}
	if !found {
		t.Fatal("whiteboard.execute tool missing from catalog")
	}

	// Parsing: omission and false are the legacy default; true opts in;
	// any non-boolean (including an explicit null) is refused like async.
	intents := map[string]any{"plan": "Add a check."}
	for _, tc := range []struct {
		name string
		args map[string]any
		want bool
	}{
		{"omitted", map[string]any{"intents": intents}, false},
		{"false", map[string]any{"intents": intents, "replace_executor": false}, false},
		{"true", map[string]any{"intents": intents, "replace_executor": true}, true},
	} {
		p, _, _, err := parseBoardExecution("board-key", tc.args)
		if err != nil || p.replaceExecutor != tc.want {
			t.Fatalf("%s: p.replaceExecutor=%v err=%v, want %v", tc.name, p.replaceExecutor, err, tc.want)
		}
	}
	for _, bad := range []any{"true", 1, nil, []bool{true}} {
		if _, _, _, err := parseBoardExecution("board-key", map[string]any{"intents": intents, "replace_executor": bad}); err == nil || !strings.Contains(err.Error(), "replace_executor must be a boolean") {
			t.Fatalf("non-boolean %v: err=%v", bad, err)
		}
	}

	// Legacy wire bytes: a result without retryable is byte-identical in
	// both renderings; retryable is one additive line/field only.
	legacy := boardExecuteResult{Status: "failed", RequestID: "req-1", Error: "boom"}
	if got, want := legacy.format(false), "status: failed\nrequest_id: req-1\nerror: boom"; got != want {
		t.Fatalf("legacy text = %q, want %q", got, want)
	}
	if got, want := legacy.format(true), `{"status":"failed","request_id":"req-1","error":"boom"}`; got != want {
		t.Fatalf("legacy json = %q, want %q", got, want)
	}
	retry := legacy
	retry.Retryable = true
	if got, want := retry.format(false), "status: failed\nrequest_id: req-1\nerror: boom\nretryable: true"; got != want {
		t.Fatalf("retryable text = %q, want %q", got, want)
	}
	if got, want := retry.format(true), `{"status":"failed","request_id":"req-1","error":"boom","retryable":true}`; got != want {
		t.Fatalf("retryable json = %q, want %q", got, want)
	}
}

// The drain owns one budget: timers arm synchronously in order, the 15s
// edge wins as a timeout cause, a parent cancellation wins as cancelled,
// and finish() linearizes a clean completion against both.
func TestWhiteboardExecuteReplaceDrainBudgetUnit(t *testing.T) {
	clock := newReplaceFakeClock()
	s := &Server{whiteboardReplaceTimer: clock.arm}

	drain := s.newBoardReplaceDrain(context.Background())
	force, budget := clock.nextPair(t)
	if err := drain.failure(); err != nil {
		t.Fatalf("live drain failure = %v", err)
	}
	budget.fire(t)
	if err := drain.failure(); !errors.Is(err, errBoardReplaceTimeout) || !isBoardReplaceDrainFailure(err) {
		t.Fatalf("expired drain failure = %v", err)
	}
	drain.stop()
	drain.stop() // idempotent
	_ = force

	parent, cancelParent := context.WithCancel(context.Background())
	drain = s.newBoardReplaceDrain(parent)
	clock.nextPair(t)
	cancelParent()
	if err := drain.failure(); !errors.Is(err, errBoardReplaceCancelled) {
		t.Fatalf("cancelled drain failure = %v", err)
	}
	drain.stop()

	drain = s.newBoardReplaceDrain(context.Background())
	clock.nextPair(t)
	if err := drain.finish(); err != nil {
		t.Fatalf("clean finish = %v", err)
	}
	if err := drain.failure(); err != nil {
		t.Fatalf("finished drain failure = %v", err)
	}
}

// fakeDrainer lets drainReplaceGuard run against a scripted runner guard
// so the single-budget linearization at the guard boundary is exact.
type replaceGuardFake struct {
	AgentHost
	entered   chan struct{}
	forceSeen chan struct{}
	mode      string
}

func (d *replaceGuardFake) DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, waitOnly bool, caller wsagent.AgentCaller, childKey, prompt string, turn *wsagent.OwnedTurn) (func(), error) {
	close(d.entered)
	release := func() {}
	switch d.mode {
	case "force-then-budget-error":
		<-force
		close(d.forceSeen)
		<-ctx.Done()
		return release, ctx.Err()
	case "force-then-budget-success":
		<-force
		close(d.forceSeen)
		<-ctx.Done()
		return release, nil
	default: // "cancel"
		<-ctx.Done()
		return release, ctx.Err()
	}
}

type replaceGuardResult struct {
	release func()
	err     error
}

func TestWhiteboardExecuteReplaceGuardSingleBudget(t *testing.T) {
	run := func(t *testing.T, mode string, drive func(clock *replaceFakeClock, drain *boardReplaceDrain, fake *replaceGuardFake, cancelParent func())) error {
		t.Helper()
		clock := newReplaceFakeClock()
		fake := &replaceGuardFake{entered: make(chan struct{}), forceSeen: make(chan struct{}), mode: mode}
		s := &Server{whiteboardReplaceTimer: clock.arm, agents: fake}
		parent, cancelParent := context.WithCancel(context.Background())
		defer cancelParent()
		drain := s.newBoardReplaceDrain(parent)
		results := make(chan replaceGuardResult, 1)
		done := make(chan struct{})
		go func() {
			release, err := s.drainReplaceGuard(drain, false, wsagent.AgentCaller{}, "child", "prompt", nil)
			results <- replaceGuardResult{release: release, err: err}
			close(done)
		}()
		wstestutil.WaitSignal(t, "guard entered", fake.entered)
		drive(clock, drain, fake, cancelParent)
		wstestutil.WaitSignal(t, "guard call returned", done)
		return (<-results).err
	}

	t.Run("budget expiry after force is a timeout even when the guard then succeeds", func(t *testing.T) {
		err := run(t, "force-then-budget-success", func(clock *replaceFakeClock, drain *boardReplaceDrain, fake *replaceGuardFake, cancelParent func()) {
			force, budget := clock.nextPair(t)
			force.fire(t)
			wstestutil.WaitSignal(t, "guard saw force", fake.forceSeen)
			budget.fire(t)
		})
		if !errors.Is(err, errBoardReplaceTimeout) {
			t.Fatalf("guard success after budget = %v, want timeout", err)
		}
	})
	t.Run("budget expiry after force is a timeout on guard ctx error", func(t *testing.T) {
		err := run(t, "force-then-budget-error", func(clock *replaceFakeClock, drain *boardReplaceDrain, fake *replaceGuardFake, cancelParent func()) {
			force, budget := clock.nextPair(t)
			force.fire(t)
			wstestutil.WaitSignal(t, "guard saw force", fake.forceSeen)
			budget.fire(t)
		})
		if !errors.Is(err, errBoardReplaceTimeout) {
			t.Fatalf("guard ctx error after budget = %v, want timeout", err)
		}
	})
	t.Run("parent cancellation through the guard is cancelled", func(t *testing.T) {
		err := run(t, "cancel", func(clock *replaceFakeClock, drain *boardReplaceDrain, fake *replaceGuardFake, cancelParent func()) {
			clock.nextPair(t)
			cancelParent()
		})
		if !errors.Is(err, errBoardReplaceCancelled) {
			t.Fatalf("guard parent cancel = %v, want cancelled", err)
		}
	})
}

func TestWhiteboardExecuteReplaceNoPredecessor(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	call := f.execute(t, context.Background(), replaceArgs(false))
	w := f.worker(t, call)
	force, budget := clock.nextPair(t)
	completeRecoveryCall(t, w, call)
	waitReplaceTimerStopped(t, force, budget)
	if len(f.backend.snapshot()) != 1 {
		t.Fatal("no-predecessor replace did not fresh-spawn exactly once")
	}
	wstestutil.Wait(t, "reply activity clears after settlement", func() (bool, string) {
		return !f.boards.ExecutionActiveForReplyID(wsmailbox.ReplyID(f.key)), "reply still active"
	})
	if got := replaceReplyCount(f); got != 0 {
		t.Fatalf("reply count after settlement = %d, want 0", got)
	}
}

type replaceOrderHost struct {
	*exploreTestHost
	mu          sync.Mutex
	events      []string
	waitOnly    []bool
	gate        chan struct{}
	entered     chan struct{}
	enteredOnce sync.Once
}

func (h *replaceOrderHost) record(event string) {
	h.mu.Lock()
	h.events = append(h.events, event)
	h.mu.Unlock()
}

func (h *replaceOrderHost) snapshotEvents() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

func (h *replaceOrderHost) snapshotWaitOnly() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.waitOnly...)
}

// waitOnlyCaptureHost intercepts only the runner drain call. It
// embeds the fixture's executeHost (not the bare runner) so the
// synthetic-lead binding CAS keeps its fixture semantics.
type waitOnlyCaptureHost struct {
	*executeHost
	mu       sync.Mutex
	waitOnly []bool
}

func (h *waitOnlyCaptureHost) DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, waitOnly bool, caller wsagent.AgentCaller, childKey, prompt string, turn *wsagent.OwnedTurn) (func(), error) {
	h.mu.Lock()
	h.waitOnly = append(h.waitOnly, waitOnly)
	h.mu.Unlock()
	return h.Runner.DrainBoardSidecarReplacement(ctx, force, waitOnly, caller, childKey, prompt, turn)
}

func (h *waitOnlyCaptureHost) snapshotWaitOnly() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.waitOnly...)
}

func (h *replaceOrderHost) DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, waitOnly bool, caller wsagent.AgentCaller, childKey, prompt string, turn *wsagent.OwnedTurn) (func(), error) {
	h.record("guard")
	h.mu.Lock()
	h.waitOnly = append(h.waitOnly, waitOnly)
	h.mu.Unlock()
	return h.Runner.DrainBoardSidecarReplacement(ctx, force, waitOnly, caller, childKey, prompt, turn)
}

func (h *replaceOrderHost) AgentSpawnPlaybook(c wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	h.record("spawn")
	if h.gate != nil {
		h.enteredOnce.Do(func() { close(h.entered) })
		<-h.gate
	}
	return h.exploreTestHost.AgentSpawnPlaybook(c, req, render)
}

func (h *replaceOrderHost) BindBoardSidecarPrompt(boardKey, previousKey, childKey string, base wsagent.BoardSidecarPromptBase) error {
	if childKey != "" {
		h.record("cas")
	}
	return h.Runner.BindBoardSidecarPrompt(boardKey, previousKey, childKey, base)
}

func (h *replaceOrderHost) RetireBoardSidecar(board, child string) {
	h.record("retire")
	h.Runner.RetireBoardSidecar(board, child)
}

func TestWhiteboardExecuteReplaceIdleMatchingDigestOrder(t *testing.T) {
	f := newExecuteRecovery(t)
	clock := installReplaceClock(f.executeFixture)
	setExecutePromptBase(f, promptTestBaseA)
	w1 := promptSpawnAndComplete(t, f)
	lead := promptLeadRow(t, f)
	if lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w1.key) {
		t.Fatalf("first binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	host := &replaceOrderHost{exploreTestHost: f.host, gate: make(chan struct{}), entered: make(chan struct{})}
	f.server.agents = host
	call := f.execute(t, context.Background(), replaceArgs(false))
	wstestutil.WaitSignal(t, "replacement spawn entered while guard held", host.entered)
	if got, want := host.snapshotEvents(), []string{"guard", "spawn"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events at gated spawn = %v, want %v", got, want)
	}
	busy := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if busy.Status != "failed" || busy.Retryable || !strings.Contains(busy.Error, "busy") {
		t.Fatalf("third public admission = %+v", busy)
	}
	if err := replaceRouteErr(f.boards, f.key); !errors.Is(err, wsagent.ErrRouterBoardBusy) {
		t.Fatalf("third route admission = %v, want ErrRouterBoardBusy sentinel", err)
	}
	if _, err := f.boards.ReserveWhiteboardSidecarChange(f.key); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("third mode change = %v, want busy", err)
	}
	if got := replaceReplyCount(f.executeFixture); got != 1 || !f.boards.ExecutionActiveForReplyID(wsmailbox.ReplyID(f.key)) {
		t.Fatalf("reply activity during gated replacement = %d", got)
	}
	close(host.gate)
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("idle replace with matching digest reused the predecessor")
	}
	if got, want := host.snapshotEvents(), []string{"guard", "spawn", "cas", "retire"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("replacement order = %v, want %v", got, want)
	}
	if got, want := host.snapshotWaitOnly(), []bool{false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("idle replacement waitOnly = %v, want %v (no public predecessor released)", got, want)
	}
	force, budget := clock.nextPair(t)
	completeRecoveryCall(t, w2, call)
	waitReplaceTimerStopped(t, force, budget)
	promptWaitClosed(t, f, w1)
	if lead = promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w2.key) {
		t.Fatalf("replacement binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	if len(f.backend.snapshot()) != 2 {
		t.Fatal("idle replace did not spawn exactly one fresh executor")
	}
	if !responseIsError(w1.update("plan", executeCommands)) {
		t.Fatal("retired predecessor still writable after replacement")
	}
}

func TestWhiteboardExecuteReplaceBusyAsyncMailAndThirdAdmission(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	args := executeArgs()
	args["async"] = true
	predCall := f.execute(t, context.Background(), args)
	w1 := f.worker(t, predCall)
	f.detach(t, predCall, w1, false)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	predExec := replaceExecutionFor(f)
	if predExec == nil {
		t.Fatal("predecessor reservation missing")
	}
	succ := f.execute(t, context.Background(), replaceArgs(false))
	force, budget := clock.nextPair(t)
	_ = force
	_ = budget
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("fresh executor spawned before predecessor drained")
	}
	if replaceExecutionFor(f) != predExec || replaceReplyCount(f) != 1 {
		t.Fatal("pending successor disturbed predecessor ownership")
	}
	busy := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if busy.Status != "failed" || busy.Retryable || !strings.Contains(busy.Error, "busy") {
		t.Fatalf("third public admission = %+v", busy)
	}
	competing := executeResult(t, f.execute(t, context.Background(), replaceArgs(false)).await(t), true)
	if competing.Status != "failed" || competing.Retryable || !strings.Contains(competing.Error, "busy") {
		t.Fatalf("competing replace admission = %+v", competing)
	}
	thirdForce, thirdBudget := clock.nextPair(t)
	waitReplaceTimerStopped(t, thirdForce, thirdBudget)
	if err := replaceRouteErr(f.boards, f.key); !errors.Is(err, wsagent.ErrRouterBoardBusy) {
		t.Fatalf("third route admission = %v, want ErrRouterBoardBusy sentinel", err)
	}
	if _, err := f.boards.ReserveWhiteboardSidecarChange(f.key); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("third mode change = %v, want busy", err)
	}
	if got := replaceReplyCount(f); got != 1 {
		t.Fatalf("reply count while pending = %d, want predecessor's 1", got)
	}
	w1.interrupt()
	w2 := f.worker(t, succ)
	assertPartial41(t, replaceMailResult(t, f, w1.request))
	wstestutil.Wait(t, "predecessor retired", func() (bool, string) {
		rec, ok := f.owner.RecordByReplyID(w1.id)
		return ok && rec.ClosedAt != "", "predecessor still open"
	})
	if w2.key == w1.key || len(f.backend.snapshot()) != 2 {
		t.Fatal("busy replace did not spawn exactly one fresh executor after drain")
	}
	if replaceExecutionFor(f) == predExec {
		t.Fatal("predecessor execution still owns the board after takeover")
	}
	completeRecoveryCall(t, w2, succ)
	wstestutil.Wait(t, "reply activity clears after successor", func() (bool, string) {
		return replaceReplyCount(f) == 0 && !f.boards.ExecutionActiveForReplyID(wsmailbox.ReplyID(f.key)), "reply still active"
	})
}

// Chained public takeover: the async predecessor A is interrupted
// at the reservation, releases the slot to the replacement, and
// the successor's runner drain must receive waitOnly=true so it
// can never retarget a newer turn on the still-bound sidecar.
func TestWhiteboardExecuteReplacePublicTakeoverWaitOnlyPropagation(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	host := &waitOnlyCaptureHost{executeHost: f.owner}
	f.server.agents = host
	args := executeArgs()
	args["async"] = true
	predCall := f.execute(t, context.Background(), args)
	w1 := f.worker(t, predCall)
	f.detach(t, predCall, w1, false)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	succ := f.execute(t, context.Background(), replaceArgs(false))
	force, budget := clock.nextPair(t)
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	w1.interrupt()
	w2 := f.worker(t, succ)
	assertPartial41(t, replaceMailResult(t, f, w1.request))
	if got, want := host.snapshotWaitOnly(), []bool{true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("public takeover waitOnly = %v, want %v (predecessor already released)", got, want)
	}
	completeRecoveryCall(t, w2, succ)
	waitReplaceTimerStopped(t, force, budget)
}

func TestWhiteboardExecuteReplaceBusySyncWaiter(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	predCall := f.execute(t, context.Background(), executeArgs())
	w1 := f.worker(t, predCall)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	for _, extra := range []map[string]any{nil, {"replace_executor": false}} {
		args := executeArgs()
		for k, v := range extra {
			args[k] = v
		}
		busy := executeResult(t, f.execute(t, context.Background(), args).await(t), true)
		if busy.Status != "failed" || busy.Retryable || !strings.Contains(busy.Error, "busy") {
			t.Fatalf("legacy busy admission = %+v", busy)
		}
		if len(w1.proc.interrupted) != 0 {
			t.Fatal("legacy busy refusal interrupted the predecessor")
		}
	}
	succ := f.execute(t, context.Background(), replaceArgs(true))
	clock.nextPair(t)
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	w1.interrupt()
	assertPartial41(t, executeResult(t, predCall.await(t), false))
	w2 := f.worker(t, succ)
	if w2.key == w1.key || len(f.backend.snapshot()) != 2 {
		t.Fatal("sync predecessor drain did not spawn exactly one fresh executor")
	}
	w2.readBoard(t)
	w2.proc.reply(`{"plan":"done"}`)
	if got := f.mailed(t, w2); got.Status != "noop" || got.RequestID != w2.request {
		t.Fatalf("async successor mail = %+v", got)
	}
}

func TestWhiteboardExecuteReplaceBusyForceStop(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	args := executeArgs()
	args["async"] = true
	predCall := f.execute(t, context.Background(), args)
	w1 := f.worker(t, predCall)
	f.detach(t, predCall, w1, false)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	succ := f.execute(t, context.Background(), replaceArgs(false))
	force, budget := clock.nextPair(t)
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	if len(f.backend.snapshot()) != 1 {
		t.Fatal("fresh executor spawned before predecessor drained")
	}
	force.fire(t)
	wstestutil.Wait(t, "predecessor process stopped at force", func() (bool, string) {
		return replaceProcClosed(w1), "predecessor process still open"
	})
	w2 := f.worker(t, succ)
	assertPartial41(t, replaceMailResult(t, f, w1.request))
	if w2.key == w1.key || len(f.backend.snapshot()) != 2 {
		t.Fatal("force-stopped predecessor was not replaced by exactly one fresh executor")
	}
	waitReplaceTimerStopped(t, force, budget)
	completeRecoveryCall(t, w2, succ)
}

func TestWhiteboardExecuteReplaceTimeoutNoSpawn(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	args := executeArgs()
	args["async"] = true
	predCall := f.execute(t, context.Background(), args)
	w1 := f.worker(t, predCall)
	f.detach(t, predCall, w1, false)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	predExec := replaceExecutionFor(f)
	succ := f.execute(t, context.Background(), replaceArgs(false))
	force, budget := clock.nextPair(t)
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	budget.fire(t)
	gotText := mcpResearchText(t, succ.await(t), true)
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(gotText), &got); err != nil {
		t.Fatalf("timeout result %q: %v", gotText, err)
	}
	if got.Status != "failed" || !got.Retryable || !strings.Contains(got.Error, "did not drain within 15 seconds") || !strings.Contains(gotText, `"retryable":true`) {
		t.Fatalf("timeout result = %+v text=%q", got, gotText)
	}
	waitReplaceTimerStopped(t, force, budget)
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("drain failure spawned a replacement executor")
	}
	if replaceExecutionFor(f) != predExec || replacePending(f) || replaceReplyCount(f) != 1 {
		t.Fatal("timeout disturbed predecessor ownership or leaked the successor")
	}
	if replaceProcClosed(w1) {
		t.Fatal("predecessor process stopped without the force edge")
	}
	w1.interrupt()
	assertPartial41(t, f.mailed(t, w1))
}

func TestWhiteboardExecuteReplaceContextCancelNoSpawn(t *testing.T) {
	f := newExecuteFixture(t)
	clock := installReplaceClock(f)
	args := executeArgs()
	args["async"] = true
	predCall := f.execute(t, context.Background(), args)
	w1 := f.worker(t, predCall)
	f.detach(t, predCall, w1, false)
	mcpResearchText(t, w1.update("plan", executeCommands), false)
	predExec := replaceExecutionFor(f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	succ := f.execute(t, ctx, replaceArgs(false))
	force, budget := clock.nextPair(t)
	wstestutil.WaitSignal(t, "predecessor soft interrupt accepted", w1.proc.interrupted)
	waitReplacePending(t, f)
	cancel()
	got := executeResult(t, succ.await(t), true)
	if got.Status != "failed" || !got.Retryable || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("cancelled replace result = %+v", got)
	}
	waitReplaceTimerStopped(t, force, budget)
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("cancelled drain spawned a replacement executor")
	}
	if replaceExecutionFor(f) != predExec || replacePending(f) || replaceReplyCount(f) != 1 {
		t.Fatal("cancel disturbed predecessor ownership or leaked the successor")
	}
	w1.interrupt()
	assertPartial41(t, f.mailed(t, w1))
}

func replaceStoreReplyCount(b *WhiteboardStores, key string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.executionReplies[wsmailbox.ReplyID(key)]
}
func replaceStorePending(b *WhiteboardStores, key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingReplacements[key] != nil
}
func replaceStoreExec(b *WhiteboardStores, key string) *boardExecution {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.executions[key]
}
func replaceStoreModeSlots(b *WhiteboardStores) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingModeSlots
}

func TestWhiteboardExecuteReplaceWaitOnlyRouteAndMode(t *testing.T) {
	const key = "board-owner"
	srv := &Server{whiteboardReplaceTimer: newReplaceFakeClock().arm}
	routeInput := func() wsagent.BoardRouteRequest {
		return wsagent.BoardRouteRequest{BoardKey: key, Input: wsinbox.Record{Name: "input-1.json", Entry: wsinbox.Entry{Parts: []string{"hello"}}}}
	}
	assertThirdBusy := func(t *testing.T, b *WhiteboardStores) {
		t.Helper()
		if err := b.reserveExecution(&boardExecution{boardKey: key}); err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("third public admission = %v, want busy", err)
		}
		d := srv.newBoardReplaceDrain(context.Background())
		defer d.stop()
		if _, err := b.reserveBoardReplacement(&boardExecution{boardKey: key}, d); err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("third replace admission = %v, want busy", err)
		}
		if _, err := b.ReserveBoardRoute(routeInput()); !errors.Is(err, wsagent.ErrRouterBoardBusy) {
			t.Fatalf("third route admission = %v, want ErrRouterBoardBusy sentinel", err)
		}
		if _, err := b.ReserveWhiteboardSidecarChange(key); err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("third mode change = %v, want busy", err)
		}
	}
	t.Run("private route holder is waited on, never interrupted", func(t *testing.T) {
		b := &WhiteboardStores{}
		route, err := b.ReserveBoardRoute(routeInput())
		if err != nil {
			t.Fatal(err)
		}
		pred := replaceStoreExec(b, key)
		if pred == nil || pred.route == nil {
			t.Fatal("route holder is not the reservation owner")
		}
		succ := &boardExecution{id: "succ-route", boardKey: key, items: map[string]*boardIntentEvidence{}}
		drain := srv.newBoardReplaceDrain(context.Background())
		done := make(chan error, 1)
		signalled := make(chan struct{})
		var routeWaitOnly bool
		go func() {
			var err error
			routeWaitOnly, err = b.reserveBoardReplacement(succ, drain)
			done <- err
			close(signalled)
		}()
		wstestutil.Wait(t, "successor pending behind route", func() (bool, string) {
			return replaceStorePending(b, key), "successor not pending"
		})
		assertThirdBusy(t, b)
		if got := replaceStoreReplyCount(b, key); got != 1 {
			t.Fatalf("reply count behind route = %d, want route's 1", got)
		}
		if replaceStoreExec(b, key) != pred {
			t.Fatal("route holder displaced before release")
		}
		route.Release()
		wstestutil.WaitSignal(t, "successor takes over at route release", signalled)
		if err := (<-done); err != nil {
			t.Fatalf("successor reserve after route release = %v", err)
		}
		if routeWaitOnly {
			t.Fatal("private route takeover returned waitOnly=true; runner must re-evaluate busy work normally")
		}
		if replaceStoreExec(b, key) != succ || replaceStoreReplyCount(b, key) != 1 || replaceStoreModeSlots(b) != 0 {
			t.Fatal("route release did not transfer the slot atomically")
		}
		drain.stop()
		b.releaseExecution(succ)
		if replaceStoreReplyCount(b, key) != 0 || b.ExecutionActiveForReplyID(wsmailbox.ReplyID(key)) {
			t.Fatal("reply activity leaked after successor release")
		}
	})
	t.Run("mode holder is waited on within the same budget", func(t *testing.T) {
		b := &WhiteboardStores{}
		releaseMode, err := b.ReserveWhiteboardSidecarChange(key)
		if err != nil {
			t.Fatal(err)
		}
		succ := &boardExecution{id: "succ-mode", boardKey: key, items: map[string]*boardIntentEvidence{}}
		drain := srv.newBoardReplaceDrain(context.Background())
		done := make(chan error, 1)
		signalled := make(chan struct{})
		var modeWaitOnly bool
		go func() {
			var err error
			modeWaitOnly, err = b.reserveBoardReplacement(succ, drain)
			done <- err
			close(signalled)
		}()
		wstestutil.Wait(t, "successor pending behind mode holder", func() (bool, string) {
			return replaceStorePending(b, key) && replaceStoreModeSlots(b) == 1, "successor not pending as a counted mode slot"
		})
		assertThirdBusy(t, b)
		if got := replaceStoreReplyCount(b, key); got != 0 {
			t.Fatalf("reply count behind mode holder = %d, want 0 until takeover", got)
		}
		releaseMode()
		wstestutil.WaitSignal(t, "successor takes over at mode release", signalled)
		if err := (<-done); err != nil {
			t.Fatalf("successor reserve after mode release = %v", err)
		}
		if modeWaitOnly {
			t.Fatal("mode takeover returned waitOnly=true; runner must re-evaluate busy work normally")
		}
		if replaceStoreExec(b, key) != succ || replaceStoreReplyCount(b, key) != 1 || replaceStoreModeSlots(b) != 0 {
			t.Fatal("mode release did not convert the counted slot atomically")
		}
		if !b.ExecutionActiveForReplyID(wsmailbox.ReplyID(key)) {
			t.Fatal("reply activity missing after mode takeover")
		}
		drain.stop()
		b.releaseExecution(succ)
		if replaceStoreReplyCount(b, key) != 0 || b.ExecutionActiveForReplyID(wsmailbox.ReplyID(key)) {
			t.Fatal("reply activity leaked after successor release")
		}
	})
}

package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const cutToolStart = `{"type":"assistant","message":{"id":"batch","content":[{"type":"tool_use","id":"a","name":"mcp__ws__compact","input":{}},{"type":"tool_use","id":"b","name":"sibling","input":{}}]}}`
const cutAbort = `{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming"}`

func cutToolResult(id string) string {
	return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":"ok"}]}}`, id)
}

func cutInterrupts(h *leadHarness, holder string) int {
	return len(slices.DeleteFunc(h.holders.inputs(holder, "control_request"), func(line string) bool {
		return !strings.Contains(line, `"subtype":"interrupt"`)
	}))
}

func TestCompactCutHostedLeadAndHeldInput(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("work")
	key := h.record(id).WSKey
	h.holders.out(holder, stateLine(HarnessRunning), initLine("s", "auto"), cutToolStart)
	h.sync(id, holder)
	h.mail.deliver(key, "before request")
	h.mailSettled(id)

	queued := h.runner.Compact(key, "", nil)
	if queued.Status != "queued" || !strings.Contains(queued.Reason, "current tool batch") {
		t.Fatal(queued)
	}
	c := h.runner.conv(id)
	c.do(func() {
		if !c.state().Compacting || c.cmpCount != 0 {
			t.Error("queued request should show as active without a completed compaction")
		}
	})
	h.mail.deliver(key, "first held mail", "second held mail")
	h.mailSettled(id)
	c.do(func() {
		c.takeReport("first held report")
		c.takeReport("second held report")
		for _, entry := range []wsinbox.Entry{
			{Parts: []string{"user steer"}, User: true, Steer: true},
			{Parts: []string{"notice steer"}, EventID: "notice", Steer: true},
			{Parts: []string{"cron steer"}, Cron: &wsinbox.Cron{ID: "cron", Name: "test", At: h.opts.Now().UTC().Format(time.RFC3339)}, Steer: true},
		} {
			if _, _, err := wsinbox.Send(c.inbox, entry, h.opts.Now()); err != nil {
				t.Error(err)
			}
		}
		c.steer()
		held, err := wsinbox.Held(c.inbox)
		if err != nil || len(held) != 3 {
			t.Errorf("held inbox = %d, %v", len(held), err)
		}
		if !slices.Equal(c.rec.Mail, []string{"first held mail", "second held mail"}) ||
			!slices.Equal(c.rec.Reports, []string{"first held report", "second held report"}) {
			t.Errorf("held delivery order: mail=%q reports=%q", c.rec.Mail, c.rec.Reports)
		}
	})
	h.holders.out(holder, cutToolResult("a"))
	h.sync(id, holder)
	if got := cutInterrupts(h, holder); got != 0 {
		t.Fatalf("partial batch sent %d interrupts", got)
	}
	h.holders.out(holder, cutToolResult("b"), cutToolResult("b"))
	h.sync(id, holder)
	if got := cutInterrupts(h, holder); got != 1 {
		t.Fatalf("all-done batch sent %d interrupts", got)
	}
	h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
	h.sync(id, holder)
	if got := h.userInputs(holder); got[len(got)-1] != "/compact" {
		t.Fatalf("compaction lost priority: %q", got)
	}
	compactBoundary(h, id, holder)
	// Steered input held through the compaction joins the continuation turn
	// right after its prompt (postCompact signals the inbox), so the
	// continuation need not stay the last input; it must come first.
	continuation := func(s string) bool { return strings.Contains(s, "Continue the work that was pending.") }
	eventually(t, "lead continuation", func() bool {
		return slices.ContainsFunc(h.userInputs(holder)[3:], continuation)
	})
	h.holders.out(holder, stateLine(HarnessRunning), replyLine("continued", "continued"), resultLine(), stateLine(HarnessIdle))
	eventually(t, "held input after compaction", func() bool {
		in := strings.Join(h.userInputs(holder)[3:], "\n")
		return strings.Contains(in, "first held report") && strings.Contains(in, "user steer") && strings.Contains(in, "notice steer")
	})
	if in := h.userInputs(holder); slices.IndexFunc(in, continuation) > slices.IndexFunc(in, func(s string) bool { return strings.Contains(s, "user steer") }) {
		t.Fatalf("held steer preceded the continuation: %q", in)
	}
	c.do(func() {
		if c.cmpCount != 1 || c.compactCut.issued != nil {
			t.Errorf("compactions=%d cut=%+v", c.cmpCount, c.compactCut)
		}
	})
}

func TestCompactCutSpawnedWorkerSettlement(t *testing.T) {
	for _, tc := range []struct {
		name       string
		descendant bool
		resume     *bool
		native     bool
	}{
		{name: "self default native", native: true},
		{name: "self resume rotates", resume: cutResume(true)},
		{name: "self no resume", resume: cutResume(false)},
		{name: "descendant default", descendant: true},
		{name: "descendant resume", descendant: true, resume: cutResume(true)},
		{name: "descendant no resume", descendant: true, resume: cutResume(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, reports := configureHeldWorkerHarness(t)
			reg := h.opts.Backends[BackendClaude]
			reg.Catalog = ClaudeCatalog()
			if tc.native {
				reg.NativeCompaction = fixtureCompaction()
			} else {
				noNativeWorkerCompaction(&reg)
			}
			h.opts.Backends[BackendClaude] = reg
			mode := wsconfig.CompactionModeWS
			if tc.native {
				mode = wsconfig.CompactionModeNative
			}
			resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
			if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			NotifyCompactionConfigChanged()
			h.start()
			parent := h.lead(BackendClaude, LeadOptions{})
			child, err := h.runner.Spawn(SpawnSpec{
				Profile: AgentWorkerProfile(BackendClaude), Root: h.root, Prompt: "work",
				PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true,
				Parent: &ParentRef{Kind: ParentLead, ReplyID: parent.ID},
			})
			if err != nil {
				t.Fatal(err)
			}
			holder := h.holder(child.ID)
			h.holders.out(holder, stateLine(HarnessRunning), initLine("worker", "dontAsk"), replyLine("partial", "pre-compact reply"), cutToolStart)
			h.sync(child.ID, holder)
			key, target := h.record(child.ID).WSKey, ""
			if tc.descendant {
				key, target = h.record(parent.ID).WSKey, AgentAddress(child.ID)
			}
			if res := h.runner.Compact(key, target, tc.resume); res.Status != "queued" {
				t.Fatal(res)
			}
			holdsInput := tc.descendant && tc.resume != nil && *tc.resume
			c := h.runner.conv(child.ID)
			if holdsInput {
				workerKey := h.record(child.ID).WSKey
				h.mail.deliver(workerKey, "first worker mail", "second worker mail")
				h.mailSettled(child.ID)
				c.do(func() {
					c.takeReport("first worker report")
					c.takeReport("second worker report")
					if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
						Parts: []string{"worker steer"}, Steer: true, User: true,
					}, h.opts.Now()); err != nil {
						t.Error(err)
					}
					c.steer()
					held, err := wsinbox.Held(c.inbox)
					if err != nil || len(held) != 1 || !slices.Equal(c.rec.Mail, []string{"first worker mail", "second worker mail"}) ||
						!slices.Equal(c.rec.Reports, []string{"first worker report", "second worker report"}) {
						t.Errorf("worker barrier lost delivery: inbox=%v mail=%q reports=%q err=%v", held, c.rec.Mail, c.rec.Reports, err)
					}
				})
			}
			h.holders.out(holder, cutToolResult("a"), cutToolResult("b"))
			h.sync(child.ID, holder)
			wantCuts := 1
			if tc.descendant {
				wantCuts = 0
			}
			if got := cutInterrupts(h, holder); got != wantCuts {
				t.Fatalf("interrupts=%d want %d", got, wantCuts)
			}
			assertCutWaitRunning(t, h.runner, child.ID)
			if len(reports.list()) != 0 {
				t.Fatal("worker settled before the tool turn ended")
			}
			end := cutAbort
			if tc.descendant {
				end = resultLine()
			}
			h.holders.out(holder, end, stateLine(HarnessIdle))
			if tc.native {
				eventually(t, "native compaction", func() bool {
					return slices.Contains(h.userInputs(holder), "/compact")
				})
				assertCutWaitRunning(t, h.runner, child.ID)
				compactBoundary(h, child.ID, holder)
			} else {
				eventually(t, "worker rotation", func() bool {
					var done bool
					c.do(func() { done = c.cmpCount == 1 })
					return done
				})
				holder = h.holder(child.ID)
			}
			resume := !tc.descendant
			if tc.resume != nil {
				resume = *tc.resume
			}
			want := "pre-compact reply"
			if resume {
				eventually(t, "worker continuation", func() bool {
					return slices.ContainsFunc(h.userInputs(holder), func(in string) bool {
						return strings.Contains(in, "Continue the work that was pending.")
					})
				})
				assertCutWaitRunning(t, h.runner, child.ID)
				if len(reports.list()) != 0 {
					t.Fatal("parent received the held pre-compaction result")
				}
				want = "continued reply"
				h.holders.out(holder, recoveryWorkerReply(want)...)
				if holdsInput {
					eventually(t, "worker held reports and inbox reach the next turn", func() bool {
						input := strings.Join(h.userInputs(holder), "\n")
						first, second := strings.Index(input, "first worker report"), strings.Index(input, "second worker report")
						return first >= 0 && second > first && strings.Contains(input, "worker steer")
					})
					c.do(func() {})
					if len(reports.list()) != 0 {
						t.Fatalf("parent received interim continuation reply when held reports opened Turn 3: %+v", reports.list())
					}
					want = "final after held reports"
					h.holders.out(holder, recoveryWorkerReply(want)...)
				}
			}
			res, err := h.runner.Wait(context.Background(), child.ID, 3*time.Second)
			if err != nil || res.Status != TurnDone || res.Message != want {
				t.Fatalf("worker result=%+v err=%v want %q", res, err, want)
			}
			eventually(t, "one parent report", func() bool { return len(reports.list()) == 1 })
			if got := reports.list()[0].Result; got.Status != TurnDone || got.Message != want {
				t.Fatalf("parent report=%+v want %q", got, want)
			}
		})
	}
}

func cutResume(resume bool) *bool { return &resume }

func cutDurableBackend(c *conv) {
	c.rec.Backend = "durable-stub"
	c.r.opts.Backends = map[string]BackendRegistration{"durable-stub": {ProcessKind: ProcessDurable}}
}

func assertCutWaitRunning(t *testing.T, r *Runner, id string) {
	t.Helper()
	res, err := r.Wait(context.Background(), id, time.Millisecond)
	if err != nil || res.Status != TurnRunning {
		t.Fatalf("unsettled worker result=%+v err=%v", res, err)
	}
}

func TestCompactCutMappedParallelBoundaries(t *testing.T) {
	t.Parallel()
	for _, name := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk, BackendPiRPC} {
		t.Run(name, func(t *testing.T) {
			emit := cutMappedTools(name)
			first := emit(true, "a", "b")
			var clock compactBoundaryClock
			clock.observe(first, false)
			partial := emit(false, "a")
			clock.observe(partial, false)
			if slices.ContainsFunc(partial, func(e Event) bool { return e.ToolBoundary }) {
				t.Fatal("first tool completion closed a parallel batch")
			}
			stale := cutMappedBoundary(t, &clock, emit(false, "b"))
			clock.observe(emit(true, "c", "d"), false)
			proc := &fakeProc{}
			c := &conv{
				proc: proc, turn: true, r: &Runner{opts: Options{Log: io.Discard}},
				compactPending: &compactRequest{selfQueued: true},
				caps:           &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeNative}}},
			}
			if c.cutAtToolBoundary(stale) || procInterrupts(proc) != 0 {
				t.Fatal("a queued boundary interrupted the later batch")
			}
			clock.observe(emit(false, "c"), false)
			boundary := cutMappedBoundary(t, &clock, emit(false, "d"))
			c.cutAtToolBoundary(boundary)
			c.cutAtToolBoundary(boundary)
			if procInterrupts(proc) != 1 || c.compactCut.issued != c.compactPending {
				t.Fatal("expected exactly one cut at the later batch's all-done boundary")
			}
		})
	}
}

func cutMappedBoundary(t *testing.T, clock *compactBoundaryClock, events []Event) Event {
	t.Helper()
	clock.observe(events, false)
	idx := slices.IndexFunc(events, func(e Event) bool { return e.ToolBoundary })
	if idx < 0 {
		t.Fatalf("missing mapped boundary in %+v", events)
	}
	return events[idx]
}

func cutMappedTools(name string) func(bool, ...string) []Event {
	claude := newClaudeMapper(StartSpec{})
	codex := newCodexMapper("s")
	codex.turnID = "turn"
	agy := newAgyMapper("s")
	builtin := newWerkMapper("s")
	pi := newPiRPCMapper("s", "", false)
	replies := &recordedReplies{}
	return func(start bool, ids ...string) []Event {
		var events []Event
		for _, id := range ids {
			switch name {
			case BackendClaude:
				line := cutToolResult(id)
				if start {
					line = fmt.Sprintf(`{"type":"assistant","message":{"id":"batch","content":[{"type":"tool_use","id":%q,"name":"tool"}]}}`, id)
				}
				events = append(events, claude.mapLine([]byte(line), replies)...)
			case BackendCodex:
				method := "item/completed"
				if start {
					method = "item/started"
				}
				line := fmt.Sprintf(`{"method":%q,"params":{"threadId":"s","turnId":"turn","item":{"type":"mcpToolCall","id":%q,"server":"ws","tool":"test","status":"completed"}}}`, method, id)
				events = append(events, codex.mapLine([]byte(line), replies)...)
			case BackendAgy:
				update, status := "tool_call_update", "completed"
				if start {
					update, status = "tool_call", "in_progress"
				}
				line := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":%q,"toolCallId":%q,"name":"tool","status":%q}}}`, update, id, status)
				events = append(events, agy.mapLine([]byte(line), replies)...)
			case BackendWerk:
				if start {
					events = append(events, builtin.mapEvent(werk.Line{T: werk.LineToolStart, Call: id, Name: "tool"})...)
				} else {
					events = append(events, builtin.mapEvent(werk.Line{T: werk.LineToolEnd, Call: id, Output: "ok"})...)
				}
			case BackendPiRPC:
				kind := "tool_execution_end"
				if start {
					kind = "tool_execution_start"
				}
				line := fmt.Sprintf(`{"type":%q,"toolCallId":%q,"toolName":"tool","result":{"content":[{"type":"text","text":"ok"}]}}`, kind, id)
				events = append(events, pi.mapLine([]byte(line), replies)...)
			}
		}
		return events
	}
}

func TestCompactCutOwnershipAndAttribution(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		setup        func(*conv, *fakeProc)
		later        []Event
		wantAttempts int
		wantClaim    bool
		endReason    string
		endErr       string
	}{
		{name: "cut", wantAttempts: 1, wantClaim: true, endReason: wslive.TurnAborted},
		{name: "cancel diagnostic", wantAttempts: 1, wantClaim: true, endReason: wslive.TurnAborted, endErr: "context canceled"},
		{name: "abort diagnostic", wantAttempts: 1, wantClaim: true, endReason: wslive.TurnAborted, endErr: "Operation aborted"},
		{name: "manual cancel", setup: func(c *conv, _ *fakeProc) { c.interruptAsked = true }},
		{name: "watchdog cancel", setup: func(c *conv, _ *fakeProc) { c.modelWaitCancelling = true }},
		{name: "hard-cap cancel", setup: func(c *conv, _ *fakeProc) { c.compactHardInterrupt = true }},
		// Without interrupt a ws-managed self request stops at the boundary
		// (TestRetireFirstNoInterruptWorkerStopsAtToolBoundary); a durable loop
		// gates its own boundary, so neither path fires here.
		{name: "missing capability", setup: func(c *conv, _ *fakeProc) { c.caps = nil; cutDurableBackend(c) }},
		{name: "unsupported capability", setup: func(c *conv, _ *fakeProc) { c.caps = &Capabilities{}; cutDurableBackend(c) }},
		{name: "descendant", setup: func(c *conv, _ *fakeProc) { c.compactPending.selfQueued = false }},
		{name: "ended in stream", later: []Event{{TurnEnd: true}}},
		{name: "later model output", later: []Event{{ModelContent: true}}},
		{name: "natural result wins", wantAttempts: 1},
		{name: "genuine failure", wantAttempts: 1, endReason: wslive.TurnAborted, endErr: "provider disconnected"},
		{name: "interrupt failure", setup: func(_ *conv, p *fakeProc) { p.failInterrupts(io.ErrClosedPipe) }, wantAttempts: 1, endReason: wslive.TurnAborted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc := &fakeProc{}
			req := &compactRequest{selfQueued: true, resume: true}
			c := &conv{
				proc: proc, turn: true, r: &Runner{opts: Options{Log: io.Discard}},
				compactPending: req, modelWaitArmed: true,
				caps: &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeNative}}},
			}
			if tc.setup != nil {
				tc.setup(c, proc)
			}
			var clock compactBoundaryClock
			first := cutMappedBoundary(t, &clock, []Event{{ToolBoundary: true}})
			clock.observe(tc.later, false)
			c.cutAtToolBoundary(first)
			if len(tc.later) == 0 {
				second := cutMappedBoundary(t, &clock, []Event{{ToolBoundary: true}})
				c.cutAtToolBoundary(second)
			}
			if got := procInterrupts(proc); got != tc.wantAttempts {
				t.Fatalf("interrupt attempts=%d want %d", got, tc.wantAttempts)
			}
			if tc.wantAttempts != 0 && c.modelWaitArmed {
				t.Fatal("model wait remained armed")
			}
			c.summaryReason = tc.endReason
			if got := c.consumeCompactCut(tc.endErr, false); got != tc.wantClaim {
				t.Fatalf("cut attribution=%v want %v", got, tc.wantClaim)
			}
			if c.compactPending != req || !req.resume || c.compactCut != (compactTurnCut{}) {
				t.Fatal("settlement changed the request or left an old cut latched")
			}
		})
	}
}

func TestCompactCutDurableWorkerSettlesAfterContinuation(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	toolsReady := make(chan struct{})
	queued := make(chan CompactResult, 1)
	finishCompactTool := make(chan struct{})
	continuing := make(chan struct{})
	finish := make(chan struct{})
	heldTurnStarted := make(chan struct{})
	finishHeldTurn := make(chan struct{})
	// The summary runs on the pooled ladder, never on this model; the
	// continuation must open on the checkpoint that carries its prose.
	next := func(ctx context.Context, req werk.Request) (*werk.Response, error) {
		if slices.ContainsFunc(req.Input, func(input json.RawMessage) bool {
			return strings.Contains(string(input), "Continue the work that was pending.")
		}) {
			if len(req.Input) == 0 || !strings.Contains(string(req.Input[0]), "carry forward") {
				t.Error("continuation did not open on the pooled summary checkpoint")
			}
			close(continuing)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-finish:
				return werkMessage("continued durable work")(ctx, req)
			}
		}
		return nil, errors.New("unexpected model work past the tool boundary")
	}
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(ctx context.Context, _ werk.Request) (*werk.Response, error) {
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-toolsReady:
				return &werk.Response{Output: []json.RawMessage{
					json.RawMessage(werkCall("a", "compact", "{}")),
					json.RawMessage(werkCall("b", "fs_list", "{}")),
				}}, nil
			}
		},
		next,
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			close(heldTurnStarted)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-finishHeldTurn:
				return werkMessage("final durable work")(ctx, req)
			}
		},
		func(ctx context.Context, _ werk.Request) (*werk.Response, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}}
	h, fleet, reports := werkHarness(t, model)
	h.runner.Close()
	h.opts.AuditSink = openStoreSink(t, t.TempDir())
	t.Cleanup(func() {
		select {
		case <-finishCompactTool:
		default:
			close(finishCompactTool)
		}
	})
	fleet.tools = append(fleet.tools, werk.MCPTool{Name: "compact"})
	fleet.onCall = func(hello wsdashboard.ProxyHello, name string) string {
		if name != "compact" {
			return "ran " + name
		}
		r := fleet.runner.Load()
		c := r.conv(hello.Conversation)
		result := r.Compact(c.record().WSKey, "", nil)
		queued <- result
		<-finishCompactTool
		return result.Reason
	}
	failedAdmission := make(chan struct{}, 2)
	var allowAdmission atomic.Bool
	h.opts.beforeDurableWrite = func(rec Record) error {
		if rec.DurableTurn != nil && strings.Contains(rec.DurableTurn.Text, "Continue the work that was pending.") && !allowAdmission.Load() {
			failedAdmission <- struct{}{}
			return errors.New("fixture continuation admission failed")
		}
		return nil
	}
	fleet.start(h)
	installWerkFixtureSummary(t, h.runner)
	id := spawnWerk(t, h, "read-only")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("durable turn did not start")
	}
	first := werkRecord(t, h, id)
	if first.DurableTurn == nil {
		t.Fatal("durable turn was never admitted")
	}
	close(toolsReady)
	select {
	case res := <-queued:
		if res.Status != "queued" {
			close(finishCompactTool)
			t.Fatal(res)
		}
	case <-time.After(5 * time.Second):
		close(finishCompactTool)
		t.Fatal("compact tool did not reach the hosted runner")
	}
	assertCutWaitRunning(t, h.runner, id)
	c := h.runner.conv(id)
	h.mail.deliver(first.WSKey, "first durable mail", "second durable mail")
	h.mailSettled(id)
	c.do(func() {
		c.takeReport("first durable report")
		c.takeReport("second durable report")
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
			Parts: []string{"durable inbox steer"}, User: true, Steer: true,
		}, h.opts.Now()); err != nil {
			t.Error(err)
		}
		c.steer()
		held, err := wsinbox.Held(c.inbox)
		if err != nil || len(held) != 1 || !slices.Equal(c.rec.Mail, []string{"first durable mail", "second durable mail"}) ||
			!slices.Equal(c.rec.Reports, []string{"first durable report", "second durable report"}) {
			t.Errorf("durable barrier lost delivery: inbox=%v mail=%q reports=%q err=%v", held, c.rec.Mail, c.rec.Reports, err)
		}
	})
	close(finishCompactTool)
	for range 2 {
		select {
		case <-failedAdmission:
		case <-time.After(werkCompactionWait):
			t.Fatalf("continuation retry was not attempted: %s", h.log.String())
		}
	}
	assertCutWaitRunning(t, h.runner, id)
	held := werkRecord(t, h, id)
	if held.DurableTurn != nil || held.PendingCompaction == nil || held.PendingCompaction.Stage != compactStageCompleted || len(reports.list()) != 0 {
		t.Fatal("failed continuation did not preserve the cut handoff")
	}
	h.runner.Close()
	allowAdmission.Store(true)
	fleet.start(h)
	select {
	case <-continuing:
	case <-time.After(werkCompactionWait):
		t.Fatalf("no durable continuation after %d model requests: %s", model.requestCount(), h.log.String())
	}
	var tools []string
	for range 2 {
		select {
		case name := <-fleet.calls:
			tools = append(tools, name)
		default:
			t.Fatal("the cut interrupted a tool before it returned")
		}
	}
	slices.Sort(tools)
	if !slices.Equal(tools, []string{"compact", "fs.list"}) {
		t.Errorf("tool calls = %q", tools)
	}
	second := werkRecord(t, h, id)
	if second.DurableTurn == nil || second.DurableTurn.ID == first.DurableTurn.ID || len(reports.list()) != 0 ||
		len(second.Mail) != 0 || !strings.Contains(second.DurableTurn.Text, "first durable mail") || !strings.Contains(second.DurableTurn.Text, "second durable mail") {
		t.Fatal("expected a distinct durable continuation without an intermediate parent report")
	}
	assertCutWaitRunning(t, h.runner, id)
	close(finish)
	select {
	case <-heldTurnStarted:
	case <-time.After(werkCompactionWait):
		t.Fatalf("held durable report turn did not start: %s", h.log.String())
	}
	c.do(func() {})
	if len(reports.list()) != 0 {
		t.Fatalf("parent received interim continuation reply when held reports opened Turn 3: %+v", reports.list())
	}
	close(finishHeldTurn)
	res, err := h.runner.Wait(context.Background(), id, 3*time.Second)
	if err != nil || res.Status != TurnDone || res.Message != "final durable work" {
		t.Fatalf("durable result=%+v err=%v", res, err)
	}
	eventually(t, "one durable parent report", func() bool { return len(reports.list()) == 1 })
	if got := reports.list()[0].Result; got.Status != res.Status || got.Message != res.Message {
		t.Fatalf("durable parent report=%+v", got)
	}
	eventually(t, "durable held input sent on its own next turn", func() bool {
		model.mu.Lock()
		defer model.mu.Unlock()
		resumeAt, heldAt := -1, -1
		for i, req := range model.reqs {
			var text strings.Builder
			for _, input := range req.Input {
				text.Write(input)
			}
			input := text.String()
			if resumeAt < 0 && strings.Contains(input, "Continue the work that was pending.") {
				resumeAt = i
			}
			firstMail, secondMail := strings.Index(input, "first durable mail"), strings.Index(input, "second durable mail")
			firstReport, secondReport := strings.Index(input, "first durable report"), strings.Index(input, "second durable report")
			if resumeAt == i && (firstMail < 0 || secondMail <= firstMail) {
				t.Error("continuation lost ordered held mail")
			}
			if heldAt < 0 && firstReport >= 0 && secondReport > firstReport && strings.Contains(input, "durable inbox steer") {
				heldAt = i
			}
		}
		return resumeAt >= 0 && heldAt > resumeAt
	})
}

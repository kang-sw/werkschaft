package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type rootFoldAnswer struct {
	request ApprovalRequest
	allow   bool
	wire    []byte
}
type rootFoldProc struct {
	Process
	mu      sync.Mutex
	answers []rootFoldAnswer
}

func (p *rootFoldProc) AnswerApproval(a ApprovalRequest, allow bool, message string) error {
	wire, err := json.Marshal(claudeApprovalResponse(a, allow, message))
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers = append(p.answers, rootFoldAnswer{a, allow, wire})
	return nil
}
func (p *rootFoldProc) snapshot() []rootFoldAnswer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]rootFoldAnswer(nil), p.answers...)
}

func rootFoldHarness(t *testing.T, worker ...*fakeBackend) (*leadHarness, *conv, *conv, *rootFoldProc, *foldFakeClock) {
	t.Helper()
	h := nativeAutoLeadHarness(t)
	clock := &foldFakeClock{now: time.Unix(100, 0)}
	h.opts.EscalationClock = clock
	h.opts.Trusted = func(*http.Request) (bool, bool) { return true, true }
	reg := h.opts.Backends[BackendClaude]
	reg.WorkerAutoApprove = true
	if len(worker) > 0 {
		reg.Backend = rootFoldWorkerBackend{Backend: reg.Backend, worker: worker[0]}
	}
	h.opts.Backends[BackendClaude] = reg
	h.start()
	rootState := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	h.send(rootState.ID, "root running")
	rootHolder := h.holder(rootState.ID)
	childState := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	h.send(childState.ID, "child running")
	childHolder := h.holder(childState.ID)
	// A Claude lead's launch sends claudeCommandsAsk from its own goroutine;
	// wait for both holders to receive it so its control_response cannot
	// land after a later h.sync / record snapshot.
	for _, holder := range []string{rootHolder, childHolder} {
		eventually(t, "the launch's commands ask", func() bool {
			return slices.ContainsFunc(h.holders.inputs(holder, "control_request"), func(line string) bool {
				return strings.Contains(line, `"request_id":"`+claudeCommandsAsk+`"`)
			})
		})
	}
	root, child := h.runner.conv(rootState.ID), h.runner.conv(childState.ID)
	var proc *rootFoldProc
	child.do(func() {
		// Model startConv's worker writer: lead ownership callbacks reject
		// writes after the synthetic actor changes its role to a worker.
		child.live.owner, child.live.ownerRAM = nil, nil
		child.setStatus(func() {
			proc = &rootFoldProc{Process: child.proc}
			child.proc = proc
			child.rec.Lead = false
			child.rec.Label = "bounded child"
			child.rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: rootState.ID}
			child.launchedNativeAuto = true
			child.procGen = 1
			child.activeMode = "auto"
		})
	})

	h.runner.escalations.SetChildGeneration(child.id, 1)
	return h, root, child, proc, clock
}

func rootFoldFixture(t *testing.T, child *conv, name string, replay bool) {
	t.Helper()
	spec := StartSpec{ApprovalStrategy: ApprovalStrategyNativeAuto}
	mapper := newClaudeMapper(spec)
	for _, line := range readLeadFixture(t, name) {
		for _, ev := range mapper.mapLine(line.raw, nopReplies{}) {
			// Fixtures include init and tool/result context for the parser. Deliver
			// only the approval/notice/mode events relevant to this actor contract.
			if ev.Approval == nil && ev.PermissionDenial == nil && ev.PermissionMode == "" {
				continue
			}
			ev.Replay = replay
			child.do(func() { child.handle(ev) })
		}
	}
}
func rootFoldPending(t *testing.T, h *leadHarness, root *conv) ApprovalRequest {
	t.Helper()
	st := h.state(root.id)
	if len(st.Approvals) != 1 {
		t.Fatalf("root approvals: %+v", st.Approvals)
	}
	return st.Approvals[0]
}
func rootFoldHTTP(h *leadHarness, root, id, nonce string) int {
	body, _ := json.Marshal(map[string]string{"behavior": "allow", "nonce": nonce})
	req := httptest.NewRequest(http.MethodPost, RoutePrefix+"/"+root+"/approvals/"+id, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	h.runner.Handler().ServeHTTP(out, req)
	return out.Code
}

func TestRootEscalationRunnerLiveNonceAndTimeout(t *testing.T) {
	t.Parallel()
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "allow", true: "timeout"}[timeout], func(t *testing.T) {
			h, root, child, proc, clock := rootFoldHarness(t)
			authorityBefore := rootFoldAuthority(t, h.runner, root, child)
			rootFoldFixture(t, child, "claude-2.1.332-classifier-can-use-tool.jsonl", false)
			a := rootFoldPending(t, h, root)
			// Holder callbacks run independently of actor task quiescence.
			for _, c := range []*conv{root, child} {
				if rec := c.record(); rec.HolderID != "" {
					h.sync(c.id, rec.HolderID)
					target := uint64(h.holders.records(rec.HolderID))
					// Cursor-only lines persist lazily; wait until all holder
					// line-ends are applied and flush before comparing records.
					wstestutil.Wait(t, "holder line-ends applied and persisted", func() (bool, string) {
						var ready bool
						var seq uint64
						var dirty bool
						c.do(func() {
							if c.seq >= target {
								c.persistSeq()
							}
							seq, dirty = c.seq, c.seqDirty
							ready = c.seq >= target && !c.seqDirty
						})
						return ready, fmt.Sprintf("conv %s seq=%d dirty=%v target=%d", c.id, seq, dirty, target)
					})
				}
				h.quiesce(c.id)
			}
			rootBefore, childBefore := root.record(), child.record()
			if a.SourceConvID != child.id || a.SourceLabel != "bounded child" || a.DecisionReasonType != "classifier" || a.DecisionReason == "" || a.Nonce == "" || a.DeadlineAt != clock.Now().Add(90*time.Second).UnixMilli() || a.EscalationKind != EscalationPendingOperation {
				t.Fatalf("metadata %+v", a)
			}
			if len(h.state(child.id).Approvals) != 0 || len(proc.snapshot()) != 0 {
				t.Fatal("child auto-approved or published local prompt")
			}
			for _, nonce := range []string{"", "wrong"} {
				if got := rootFoldHTTP(h, root.id, a.ID, nonce); got != 403 {
					t.Fatalf("bad nonce status %d", got)
				}
			}
			if timeout {
				clock.advance(90*time.Second, false)
				if got := rootFoldHTTP(h, root.id, a.ID, a.Nonce); got != 409 {
					t.Fatalf("expired status %d", got)
				}
			} else if got := rootFoldHTTP(h, root.id, a.ID, a.Nonce); got != 200 {
				t.Fatalf("good nonce status %d", got)
			}
			eventually(t, "one child control response", func() bool { return len(proc.snapshot()) == 1 })
			answers := proc.snapshot()
			if answers[0].allow == timeout || !strings.Contains(string(answers[0].wire), `"type":"control_response"`) || answers[0].request.ID != a.ID {
				t.Fatalf("answer %+v", answers)
			}
			clock.advance(90*time.Second, true)
			child.do(func() {})
			if len(proc.snapshot()) != 1 || len(h.state(root.id).Approvals) != 0 {
				t.Fatal("decision settled more than once")
			}
			for _, pair := range []struct {
				name          string
				before, after Record
			}{{"root", rootBefore, root.record()}, {"child", childBefore, child.record()}} {
				before, after := reflect.ValueOf(pair.before), reflect.ValueOf(pair.after)
				if !reflect.DeepEqual(pair.before.unknown, pair.after.unknown) {
					t.Errorf("%s record unknown fields changed: before=%+v after=%+v", pair.name, pair.before.unknown, pair.after.unknown)
				}
				for i := 0; i < before.NumField(); i++ {
					if !before.Type().Field(i).IsExported() {
						continue
					}
					if !reflect.DeepEqual(before.Field(i).Interface(), after.Field(i).Interface()) {
						t.Errorf("%s record field %s changed: before=%+v after=%+v", pair.name, before.Type().Field(i).Name, before.Field(i).Interface(), after.Field(i).Interface())
					}
				}
			}
			if !reflect.DeepEqual(authorityBefore, rootFoldAuthority(t, h.runner, root, child)) {
				t.Fatal("answer changed permission store or capability grants")
			}
			fresh := NewRunner(h.opts)
			if len(fresh.escalations.PendingForRoot(root.id)) != 0 {
				t.Fatal("pending fold persisted")
			}
			fresh.Close()
		})
	}
}

func TestRootEscalationRunnerAncestry(t *testing.T) {
	t.Parallel()
	h, root, child, proc, _ := rootFoldHarness(t)
	// The intermediate worker is resident; the grandchild's harness AgentID
	// deliberately names a different conversation and cannot select its root.
	rec := child.record()
	rec.ReplyID = "grandchild"
	rec.Parent = &ParentRef{ReplyID: child.id}
	if id, ok := h.runner.rootConversationID(rec); !ok || id != root.id {
		t.Fatalf("ancestry %q %v", id, ok)
	}
	for _, kind := range []string{"missing", "cycle", "closed"} {
		child.do(func() { child.setStatus(func() { child.rec.Parent = &ParentRef{ReplyID: root.id} }) })
		root.do(func() { root.setStatus(func() { root.closed = false }) })
		switch kind {
		case "missing":
			child.do(func() { child.setStatus(func() { child.rec.Parent = &ParentRef{ReplyID: "absent"} }) })
		case "cycle":
			child.do(func() { child.setStatus(func() { child.rec.Parent = &ParentRef{ReplyID: child.id} }) })
		case "closed":
			root.do(func() { root.setStatus(func() { root.closed = true }) })
		}
		a := ApprovalRequest{ID: kind, Tool: "Read", ToolUseID: kind, Input: json.RawMessage(`{}`), AgentID: root.id, DecisionReasonType: "classifier"}
		child.do(func() { child.handle(Event{Approval: &a}) })
	}
	if got := proc.snapshot(); len(got) != 3 {
		t.Fatalf("invalid ancestry answers %+v", got)
	} else {
		for _, a := range got {
			if a.allow {
				t.Fatal("invalid root allowed")
			}
		}
	}
	root.do(func() { root.setStatus(func() { root.closed = false }) })
}

func TestRootEscalationRunnerReplayDone(t *testing.T) {
	t.Parallel()
	for _, settled := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "already-settled"}[settled], func(t *testing.T) {
			h, root, child, proc, _ := rootFoldHarness(t)
			child.do(func() { child.setStatus(func() { child.replaying = true; child.launchedNativeAuto = false }) })
			rootFoldFixture(t, child, "claude-2.1.332-classifier-can-use-tool.jsonl", true)
			if len(proc.snapshot()) != 0 || len(h.state(root.id).Approvals) != 0 || len(h.state(child.id).Approvals) != 0 {
				t.Fatal("replay published or auto-answered pending approval")
			}
			if settled {
				child.do(func() { child.handle(Event{Replay: true, ApprovalDone: "classifier-third-denial"}) })
			}
			child.do(func() { child.handle(Event{ReplayDone: true}) })
			want := 1
			if settled {
				want = 0
			}
			answers := proc.snapshot()
			if len(answers) != want {
				t.Fatalf("answers %+v want %d", answers, want)
			}
			if want == 1 && answers[0].allow {
				t.Fatal("replay was allowed")
			}
			child.do(func() { child.handle(Event{ReplayDone: true}) })
			if len(proc.snapshot()) != want {
				t.Fatal("duplicate restart denial")
			}
		})
	}
}

func TestRootEscalationRunnerNoticeOnly(t *testing.T) {
	t.Parallel()
	h, root, child, proc, _ := rootFoldHarness(t)
	rootFoldFixture(t, child, "claude-2.1.332-permission-denied.jsonl", false)
	eventually(t, "root notice delivered", func() bool {
		for _, entry := range h.ring(root.id) {
			if entry.Kind == wslive.RingPermissionDenied && entry.PermissionDenial != nil && entry.PermissionDenial.ChildID == child.id && entry.PermissionDenial.ChildLabel == "bounded child" {
				return true
			}
		}
		return false
	})
	local := false
	for _, entry := range h.ring(child.id) {
		local = local || entry.PermissionDenial != nil
	}
	if !local || len(proc.snapshot()) != 0 || len(h.state(root.id).Approvals) != 0 || len(h.state(child.id).Approvals) != 0 {
		t.Fatal("notice opened modal/callback or lost local notice")
	}
}

// Snapshot the authoritative selection and grant body as well as its disk
// bytes; a Record comparison alone cannot observe strategy/grant changes.
func rootFoldAuthority(t *testing.T, r *Runner, convs ...*conv) []string {
	t.Helper()
	var out []string
	for _, c := range convs {
		raw, err := os.ReadFile(filepath.Join(c.dir, "permission.json"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		slot := r.permissionSlot(c.id, c.dir)
		slot.mu.Lock()
		snapshot, _ := json.Marshal([]any{slot.level, slot.explicit, slot.strategy, slot.strategySet, slot.grants})
		slot.mu.Unlock()
		out = append(out, string(raw), string(snapshot))
	}
	return out
}

func TestClaudeChildNativeAutoRunnerDerivation(t *testing.T) {
	t.Parallel()
	h, root, child, _, _ := rootFoldHarness(t)
	rec := child.record()
	def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}}
	if got := h.runner.derivedChildApprovalStrategy(rec, def, PermissionWorkdirWrite); got != ApprovalStrategyNativeAuto {
		t.Fatalf("eligible child: %s", got)
	}
	for _, kind := range []string{"readonly", "full", "scoped", "other-backend", "web", "missing-parent", "lead"} {
		changed, profile, level := rec, def, PermissionWorkdirWrite
		switch kind {
		case "readonly":
			level = PermissionReadOnly
		case "full":
			level = PermissionFull
		case "scoped":
			profile.Tools = []string{"Bash(git status)"}
		case "other-backend":
			changed.Backend = BackendCodex
		case "web":
			changed.WebResearchOnly = true
		case "missing-parent":
			changed.Parent = &ParentRef{ReplyID: "missing"}
		case "lead":
			changed.Lead = true
		}
		if got := h.runner.derivedChildApprovalStrategy(changed, profile, level); got != ApprovalStrategyManual {
			t.Fatalf("%s: %s", kind, got)
		}
	}
	root.do(func() { root.setStatus(func() { root.rec.PermissionMode = "acceptEdits" }) })
	if got := h.runner.derivedChildApprovalStrategy(rec, def, PermissionWorkdirWrite); got != ApprovalStrategyManual {
		t.Fatalf("manual parent: %s", got)
	}
}

// Retain the real Claude adapter for the holder-backed lead actors while
// capturing each fresh worker launch through the established fake backend.
type rootFoldWorkerBackend struct {
	Backend
	worker *fakeBackend
}

func (b rootFoldWorkerBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.Lead != nil {
		return b.Backend.Start(ctx, spec)
	}
	if _, err := claudeArgs(spec); err != nil {
		return nil, err
	}
	return b.worker.Start(ctx, spec)
}

func TestRootEscalationRunnerTimerFires(t *testing.T) {
	t.Parallel()
	h, root, child, proc, clock := rootFoldHarness(t)
	rootFoldFixture(t, child, "claude-2.1.332-classifier-can-use-tool.jsonl", false)
	a := rootFoldPending(t, h, root)
	clock.advance(90*time.Second, true)
	eventually(t, "timer denies child operation", func() bool { return len(proc.snapshot()) == 1 })
	if got := proc.snapshot()[0]; got.allow || got.request.ID != a.ID {
		t.Fatalf("timer answer %+v", got)
	}
	if len(h.state(root.id).Approvals) != 0 || len(h.state(child.id).Approvals) != 0 {
		t.Fatal("timer left a pending prompt")
	}
	clock.advance(time.Second, true)
	child.do(func() {})
	if len(proc.snapshot()) != 1 {
		t.Fatal("timer answered twice")
	}
}

func TestClaudeChildNativeAutoWorkerRelaunchLevels(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	h, _, child, _, _ := rootFoldHarness(t, backend)
	def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}, WSTools: []string{"todo.list", "exec.shell"}}
	for i, level := range []PermissionLevel{PermissionWorkdirWrite, PermissionReadOnly, PermissionWorkdirWrite} {
		if err := h.runner.writePermissionSelection(child.id, child.dir, level); err != nil {
			t.Fatal(err)
		}
		var startErr error
		var effective ApprovalStrategy
		child.do(func() {
			child.stopProcess("")
			startErr = child.startWorker(child.record(), def, false)
			effective = child.effectiveApprovalStrategy()
		})
		if startErr != nil {
			t.Fatalf("launch %s: %v", level, startErr)
		}
		if backend.startCount() != i+1 {
			t.Fatalf("launch count %d", backend.startCount())
		}
		spec := backend.start(i)
		want := ApprovalStrategyNativeAuto
		if level == PermissionReadOnly {
			want = ApprovalStrategyManual
		}
		if spec.ApprovalStrategy != want || effective != want || spec.PermissionLevel != level {
			t.Fatalf("level %s spec strategy=%s authority=%s effective=%s", level, spec.ApprovalStrategy, spec.PermissionLevel, effective)
		}
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		mode, _ := flagValue(args, "--permission-mode")
		if (mode == "auto") != (want == ApprovalStrategyNativeAuto) {
			t.Fatalf("level %s args %v", level, args)
		}
		if want == ApprovalStrategyNativeAuto {
			if len(spec.NativeAutoAllowedTools) == 0 {
				t.Fatal("missing explicit worker rules")
			}
			for _, rule := range spec.NativeAutoAllowedTools {
				if rule == "mcp__ws__exec_shell" || rule == "mcp__ws" {
					t.Fatal("unsafe worker grant", rule)
				}
			}
		}
	}
}

func TestClaudeChildNativeAutoWorkerDirectProjection(t *testing.T) {
	for _, codeMode := range []bool{false, true} {
		t.Run(fmt.Sprint(codeMode), func(t *testing.T) {
			backend := &fakeBackend{}
			h, _, child, _, _ := rootFoldHarness(t, backend)
			h.runner.opts.WorkerDirectTools = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) ([]string, error) {
				if codeMode {
					return []string{"do", "doc", "compact"}, nil
				}
				return nil, nil
			}
			def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}, WSTools: []string{"do", "doc", "compact", "mailbox.send", "exec.shell"}}
			if err := h.runner.writePermissionSelection(child.id, child.dir, PermissionWorkdirWrite); err != nil {
				t.Fatal(err)
			}

			var err error
			child.do(func() {
				child.stopProcess("")
				err = child.startWorker(child.record(), def, false)
			})
			if err != nil {
				t.Fatal(err)
			}
			spec := backend.start(0)
			if spec.ApprovalStrategy != ApprovalStrategyNativeAuto {
				t.Fatalf("strategy %s", spec.ApprovalStrategy)
			}
			rules := claudeAllowedRules(spec)
			for _, name := range []string{"do", "doc", "compact", "mailbox.send"} {
				found := false
				for _, rule := range rules {
					if rule == claudeMCPToolName(ReservedMCPServer, name) {
						found = true
					}
				}
				if found != (name != "mailbox.send" || !codeMode) {
					t.Fatalf("codeMode=%v tool=%s rules=%v", codeMode, name, rules)
				}
			}
		})
	}
}

// claudeWireAnswer is one can_use_tool answer a Claude child read on its input.
type claudeWireAnswer struct{ id, behavior, message string }

// claudeWireAnswers reads the can_use_tool answers written to a Claude
// holder's child input, oldest first.
func claudeWireAnswers(h *leadHarness, holder string) []claudeWireAnswer {
	var out []claudeWireAnswer
	for _, line := range h.holders.inputs(holder, "control_response") {
		var d struct {
			Response struct {
				RequestID string `json:"request_id"`
				Response  struct {
					Behavior string `json:"behavior"`
					Message  string `json:"message"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &d) == nil && d.Response.Response.Behavior != "" {
			out = append(out, claudeWireAnswer{d.Response.RequestID, d.Response.Response.Behavior, d.Response.Response.Message})
		}
	}
	return out
}

// waitClaudeWireAnswers waits until the holder's child has read exactly n
// can_use_tool answers and returns them.
func waitClaudeWireAnswers(t *testing.T, h *leadHarness, holder string, n int) []claudeWireAnswer {
	t.Helper()
	var answers []claudeWireAnswer
	wstestutil.Wait(t, fmt.Sprintf("%d approval answers on the child's input", n), func() (bool, string) {
		answers = claudeWireAnswers(h, holder)
		return len(answers) == n, fmt.Sprintf("answers %+v ops %v", answers, h.holders.opList())
	})
	return answers
}

// realWorkerFoldHarness is rootFoldHarness with the child's own Claude
// process turned into a worker's instead of wrapped in rootFoldProc: every
// approval answer reaches the child's holder input through the worker's
// real process controls, as a hosted worker's does.
func realWorkerFoldHarness(t *testing.T) (*leadHarness, *conv, *conv, string) {
	t.Helper()
	h, root, child, wrapped, _ := rootFoldHarness(t)
	child.do(func() {
		inner, ok := wrapped.Process.(claudeProcess)
		if !ok {
			t.Errorf("child process %T is not a claudeProcess", wrapped.Process)
			return
		}
		inner.lead = false
		child.setStatus(func() { child.proc = inner })
		if c := controlsFor(child.proc); c.approval == nil || c.mode != nil {
			t.Errorf("worker controls: approval=%v mode=%v", c.approval != nil, c.mode != nil)
		}
	})
	holder := child.record().HolderID
	if holder == "" {
		t.Fatal("child has no holder")
	}
	return h, root, child, holder
}

// A folded prompt on a real Claude worker process is answered on that
// worker's own input: the root's allow, a deny when no root can take it,
// and a failed write stops the worker (fail-closed) instead of leaving its
// harness waiting.
func TestRootEscalationRunnerRealWorkerAnswersOnChildInput(t *testing.T) {
	t.Parallel()
	const fixture = "claude-2.1.332-classifier-can-use-tool.jsonl"
	t.Run("root-allow", func(t *testing.T) {
		t.Parallel()
		h, root, child, holder := realWorkerFoldHarness(t)
		rootFoldFixture(t, child, fixture, false)
		a := rootFoldPending(t, h, root)
		if got := claudeWireAnswers(h, holder); len(got) != 0 {
			t.Fatalf("answered before the root decided: %+v", got)
		}
		if got := rootFoldHTTP(h, root.id, a.ID, a.Nonce); got != 200 {
			t.Fatalf("root answer status %d", got)
		}
		answers := waitClaudeWireAnswers(t, h, holder, 1)
		if answers[0].id != a.ID || answers[0].behavior != "allow" {
			t.Fatalf("child answer %+v, want allow %s", answers[0], a.ID)
		}
		if n := h.holders.opCount("stop " + holder); n != 0 || child.lastError() != "" {
			t.Fatalf("worker stopped after its answer: ops %v lastError %q", h.holders.opList(), child.lastError())
		}
	})
	t.Run("root-unavailable", func(t *testing.T) {
		t.Parallel()
		h, root, child, holder := realWorkerFoldHarness(t)
		root.do(func() { root.setStatus(func() { root.closed = true }) })
		rootFoldFixture(t, child, fixture, false)
		answers := waitClaudeWireAnswers(t, h, holder, 1)
		if answers[0].id != "classifier-third-denial" || answers[0].behavior != "deny" || answers[0].message != "The root session is unavailable." {
			t.Fatalf("child answer %+v", answers[0])
		}
		if n := h.holders.opCount("stop " + holder); n != 0 || child.lastError() != "" {
			t.Fatalf("worker stopped after its deny: ops %v lastError %q", h.holders.opList(), child.lastError())
		}
		if st := h.state(child.id); len(st.Approvals) != 0 {
			t.Fatalf("denied prompt published on the worker: %+v", st.Approvals)
		}
		root.do(func() { root.setStatus(func() { root.closed = false }) })
	})
	t.Run("write-failure", func(t *testing.T) {
		t.Parallel()
		h, root, child, holder := realWorkerFoldHarness(t)
		rootFoldFixture(t, child, fixture, false)
		a := rootFoldPending(t, h, root)
		h.holders.failInputs("control_response", 1)
		if got := rootFoldHTTP(h, root.id, a.ID, a.Nonce); got != 200 {
			t.Fatalf("root answer status %d", got)
		}
		wstestutil.Wait(t, "the worker stopped on its failed answer", func() (bool, string) {
			return h.holders.opCount("stop "+holder) == 1 && strings.Contains(child.lastError(), "broken pipe"),
				fmt.Sprintf("ops %v lastError %q", h.holders.opList(), child.lastError())
		})
	})
}

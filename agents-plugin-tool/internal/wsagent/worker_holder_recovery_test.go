package wsagent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// workerRecoveryHarness runs the real runner and backend over a fake holder.
// The fake child speaks each backend's protocol without launching a provider.
func workerRecoveryHarness(t *testing.T, backend string, autoApprove ...bool) (*leadHarness, *reports) {
	t.Helper()
	h, got := newWorkerRecoveryHarness(t, backend, autoApprove...)
	h.startAt("http://127.0.0.1:1")
	return h, got
}

// newWorkerRecoveryHarness is workerRecoveryHarness before its runner
// starts, for a test that installs a startup hook (gateScanned) first; the
// test starts it with h.startAt("http://127.0.0.1:1").
func newWorkerRecoveryHarness(t *testing.T, backend string, autoApprove ...bool) (*leadHarness, *reports) {
	t.Helper()
	var h *leadHarness
	switch backend {
	case BackendCodex:
		h, _ = newCodexLeadHarness(t)
	case BackendAgy:
		h, _ = newAgyLeadHarness(t)
	default:
		h = newLeadHarness(t)
	}
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	reg := h.opts.Backends[backend]
	// Register the worker role over the fake transport for every harness.
	reg.WorkerCapable = true
	reg.WorkerProfile = AgentWorkerProfile(backend)
	reg.WorkerHTTPMCP = true
	reg.WorkerAutoApprove = (backend == BackendCodex || backend == BackendAgy) && (len(autoApprove) == 0 || autoApprove[0])
	h.opts.Backends[backend] = reg
	model, effort := "claude-small", "high"
	switch backend {
	case BackendCodex:
		model, effort = "synthetic-model", "low"
	case BackendAgy:
		model, effort = "gemini-3.8-flash", "medium"
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", model, backend, effort); err != nil {
		t.Fatal(err)
	}
	return h, got
}

func spawnHeldRecoveryWorker(t *testing.T, h *leadHarness, backend, authority string) (string, string) {
	t.Helper()
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	if backend == BackendAgy {
		// Exercise verified same-harness provenance as well as cross-harness tests.
		caller = verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
	}
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: backend + ".small", Authority: authority})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	holder := h.holder(id)
	switch backend {
	case BackendClaude:
		h.holders.out(holder, stateLine(HarnessRunning), initLine("claude-s1", "dontAsk"))
	case BackendCodex:
		eventually(t, "the Codex turn", func() bool { return len(h.holders.acpInputs(holder, "turn/start")) == 1 })
	case BackendAgy:
		eventually(t, "the agy prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	}
	eventually(t, "the held worker's open turn", func() bool {
		rec := h.record(id)
		return rec.TurnOpen && rec.HolderSeq > 0
	})
	return id, holder
}

func completeRecoveryWorker(t *testing.T, h *leadHarness, backend, holder string) {
	t.Helper()
	switch backend {
	case BackendClaude:
		h.holders.out(holder, replyLine("u1", "held result"), resultLine(), stateLine(HarnessIdle))
	case BackendCodex:
		h.holders.out(holder, codexSyntheticEnd("t1", "held result", "completed"))
	case BackendAgy:
		prompt := agyPromptIDs(h, holder)[0]
		h.holders.out(holder,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"held result"}}}}`,
			jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompt, "result": map[string]any{"stopReason": "end_turn"}}))
	}
}

// TestCodexGrandchildCompletionReachesConversationParentExactlyOnce pins the
// holder-backed Codex path: Turn 1 suppresses its child mail while holding for
// the grandchild, the grandchild's child mail opens the conversation parent's
// successor turn without leaking Turn 1, and only the successor turn mails
// the lead once and is not repeated after rejoin.
func TestCodexGrandchildCompletionReachesConversationParentExactlyOnce(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex, true)
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	parentResult, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "parent work", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	parent := agentID(parentResult.Address)
	parentHolder := h.holder(parent)
	wstestutil.Wait(t, "the Codex parent turn", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	childCaller := AgentCaller{Parent: ParentRef{Kind: ParentConversation, ReplyID: parent}, Root: h.root, Harness: BackendCodex, Config: h.opts.Config}
	childResult, err := h.runner.AgentSpawn(childCaller, AgentSpawnRequest{Prompt: "inner work", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	child := agentID(childResult.Address)
	childHolder := h.holder(child)
	wstestutil.Wait(t, "the Codex grandchild turn", func() (bool, string) {
		n := len(h.holders.acpInputs(childHolder, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	h.holders.out(parentHolder, codexSyntheticEnd("t1", "parent final", "completed"))
	wstestutil.Wait(t, "the parent final settled while holding for its grandchild", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.runner.conv(parent).do(func() {})
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("parent Turn 1 mailed while holding for grandchild: %+v", mails)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "parent final" {
		t.Fatalf("Turn 1 Wait = %+v, err=%v", res, err)
	}

	h.holders.out(childHolder, codexSyntheticEnd("t2", "inner complete", "completed"))
	wstestutil.Wait(t, "grandchild mail starts parent successor", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 2, fmt.Sprintf("starts=%d parent=%+v child=%+v mails=%+v", n, h.record(parent), h.record(child), got.list())
	})
	h.runner.conv(parent).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("held Turn 1 leaked when grandchild mail opened successor: %+v", reps)
	}
	if childMails := got.forRecipient(parent); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child || childMails[0].env.Content != "inner complete" {
		t.Fatalf("grandchild mail to parent = %+v", childMails)
	}
	if rec := h.record(parent); !rec.TurnOpen || h.state(parent).Holding {
		t.Fatalf("parent state after successor admitted: rec=%+v st=%+v", rec, h.state(parent))
	}
	h.holders.out(parentHolder, codexSyntheticEnd("t3", "successor ack", "completed"))
	wstestutil.Wait(t, "only the successor child mail reaches lead", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+parent || rep.env.Content != "successor ack" {
		t.Fatalf("parent child mail = %+v, want successor ack", rep)
	}
	h.quiesce(parent)
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "successor ack" {
		t.Fatalf("successor Wait = %+v, err=%v", res, err)
	}
	if rec, st := h.record(parent), h.state(parent); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("parent settled state: rec=%+v st=%+v", rec, st)
	}
	if all := got.list(); len(all) != 2 || all[0].recipient != parent || all[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child || all[1].recipient != leadParent.ReplyID || all[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+parent {
		t.Fatalf("grandchild completion delivery = %+v, want one conversation-parent mail plus one lead mail", all)
	}

	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	wstestutil.Wait(t, "the replacement daemon's holder scan", func() (bool, string) {
		done := h.runner.scanDone()
		return done, fmt.Sprintf("scanDone=%v", done)
	})
	h.quiesce(parent)
	h.quiesce(child)
	if mails := got.list(); len(mails) != 2 {
		t.Fatalf("rejoin duplicated a delivered completion: %+v", mails)
	}
	if rec, st := h.record(child), h.state(child); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || len(rec.Mail) != 0 || st.Holding {
		t.Fatalf("child state after rejoin: rec=%+v st=%+v", rec, st)
	}
}

// TestCodexAndAgyWorkerMailSteersIntoRunningTurn proves the common worker
// mail path uses each backend's acknowledged holder-safe steer contract. The
// daemon is replaced after the holder accepted the steer but before the
// acknowledgement is applied; replay then consumes it exactly once.
func TestCodexAndAgyWorkerMailSteersIntoRunningTurn(t *testing.T) {
	t.Parallel()
	const (
		rawMessage = "mid-turn mail"
		message    = "(parent) " + rawMessage
	)
	for _, backend := range []string{BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend, true)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			key := h.record(id).WSKey
			eventually(t, "the worker mailbox watch", func() bool { return h.mail.watched(key) })
			var steerEntered, steerRelease chan struct{}
			var enterOnce, releaseOnce sync.Once
			if backend == BackendCodex {
				steerEntered, steerRelease = make(chan struct{}), make(chan struct{})
				defer releaseOnce.Do(func() { close(steerRelease) })
				acp := h.holders.acp
				h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
					if method == "turn/steer" {
						enterOnce.Do(func() { close(steerEntered) })
						<-steerRelease
						return "", "", false
					}
					return acp(holder, method, params)
				}
			}
			h.mail.deliverFrom(key, leadParent.ReplyID, rawMessage)
			if backend == BackendCodex {
				wait(t, "the holder steer write", steerEntered)
				if rec := h.record(id); len(rec.Steered) != 1 || rec.Steered[0].Text != message {
					t.Fatalf("the steer was not persisted before the holder write returned: %+v", rec.Steered)
				}
				releaseOnce.Do(func() { close(steerRelease) })
			}
			var steerID string
			switch backend {
			case BackendCodex:
				eventually(t, "the Codex steer write", func() bool {
					ids := codexCallIDs(h, holder, "turn/steer")
					if len(ids) == 1 {
						steerID = ids[0]
					}
					return steerID != ""
				})
			case BackendAgy:
				eventually(t, "the agy steer prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
			}
			eventually(t, "the persisted unacknowledged steer", func() bool {
				rec := h.record(id)
				return len(rec.Steered) == 1 && rec.Steered[0].Text == message && rec.SteerAnswers == 0
			})

			h.runner.Close()
			h.holders.restart()
			h.startAt("http://127.0.0.1:1")
			eventually(t, "the held worker rejoined", func() bool {
				c := h.runner.conv(id)
				if c == nil {
					return false
				}
				ready := false
				c.do(func() { ready = c.proc != nil && !c.replaying && c.turn })
				return ready
			})

			switch backend {
			case BackendCodex:
				h.holders.out(holder,
					jsonLine(map[string]any{"id": steerID, "result": map[string]any{"turnId": "t1"}}),
					codexSyntheticNotification("item/started", map[string]any{"threadId": "codex-s1", "turnId": "t1", "item": map[string]any{"id": "steered-user", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": message}}}}))
			case BackendAgy:
				prompts := agyPromptIDs(h, holder)
				h.holders.out(holder, jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompts[0], "result": map[string]any{"stopReason": "end_turn"}}))
			}
			eventually(t, "the steer acknowledged and taken once", func() bool {
				rec := h.record(id)
				return rec.SteerAnswers == 1 && len(rec.Steered) == 0 && rec.Drained == rec.Sends && len(rec.Reports) == 0
			})
		})
	}
}

// A worker mid-turn at the daemon's shutdown keeps its holder across the
// replacement. A turn that ends while no daemon runs is reported once by the
// successor, which then puts the finished worker to sleep (holder and child
// ended, finishedIdleChild): a later message wakes a new process in the
// same mode. A turn that ends after the rejoin leaves the worker held under
// the same process, MCP identity and all, until its idle stop.
func TestHeldWorkersCompleteAcrossRunnerReplacement(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		for _, authority := range []string{"read-only", "workdir-write"} {
			if backend != BackendCodex && authority == "read-only" {
				continue
			}
			for _, whileDown := range []bool{true, false} {
				name := backend + "/" + authority + "/ends-after-rejoin"
				if whileDown {
					name = backend + "/" + authority + "/ends-while-down"
				}
				t.Run(name, func(t *testing.T) { heldWorkerCompletesAcrossReplacement(t, backend, authority, whileDown) })
			}
		}
	}
}

func heldWorkerCompletesAcrossReplacement(t *testing.T, backend, authority string, whileDown bool) {
	h, got := workerRecoveryHarness(t, backend, true)
	id, holder := spawnHeldRecoveryWorker(t, h, backend, authority)
	before := h.record(id)
	if before.HolderID != holder || before.HostPID <= 0 || before.HandedOffAt == "" {
		t.Fatalf("new worker is not fenced under its holder: %+v", before)
	}
	if before.MCPToken == "" || before.MCPHolder != holder || before.MCPURL == "" || before.MCPEnv == nil {
		t.Fatalf("worker MCP tuple was not persisted: %+v", before)
	}
	hello, _, ok := h.runner.ResolveMCPToken(before.MCPToken)
	if !ok {
		t.Fatal("launched worker's MCP token does not resolve")
	}
	beforeEnv := maps.Clone(hello.Env)
	if beforeEnv[EnvAgentSessionKey] != before.WSKey || beforeEnv[EnvPermissionLevel] != authority || beforeEnv["WS_MCP_HARNESS_PID"] != strconv.Itoa(before.HostPID) {
		t.Fatalf("launched worker MCP identity: key %q, level %q, pid %q", beforeEnv[EnvAgentSessionKey], beforeEnv[EnvPermissionLevel], beforeEnv["WS_MCP_HARNESS_PID"])
	}
	// The first holder's inputs go with it when it is stopped.
	firstTurns := h.holders.acpInputs(holder, "turn/start")
	h.runner.Close()
	if h.holders.opCount("stop") != 0 {
		t.Fatalf("runner shutdown stopped the mid-turn worker: %v, record %+v", h.holders.opList(), h.record(id))
	}
	h.holders.restart()
	if whileDown {
		completeRecoveryWorker(t, h, backend, holder)
	}
	h.startAt("http://127.0.0.1:1")
	if !whileDown {
		wstestutil.Wait(t, "the mid-turn worker rejoined", func() (bool, string) {
			c := h.runner.conv(id)
			if c == nil {
				return false, "conv=nil"
			}
			ready := false
			c.do(func() { ready = c.proc != nil && !c.replaying && c.turn })
			return ready, fmt.Sprintf("ready=%v", ready)
		})
		rejoined := h.record(id)
		if rejoined.MCPToken != before.MCPToken || rejoined.MCPURL != before.MCPURL || rejoined.MCPHolder != before.MCPHolder {
			t.Fatalf("MCP tuple changed: before %+v, after %+v", before, rejoined)
		}
		hello, _, ok := h.runner.ResolveMCPToken(before.MCPToken)
		if !ok {
			t.Fatal("rejoined worker's persisted MCP token does not resolve")
		}
		for _, name := range []string{EnvHostedSession, EnvHostedSessionKey, EnvAgentSessionKey, EnvPermissionLevel, "WS_MCP_HARNESS_PID"} {
			want, wasSet := beforeEnv[name]
			got, isSet := hello.Env[name]
			if got != want || isSet != wasSet {
				t.Errorf("rejoined MCP env %s = %q (set %v), launched %q (set %v)", name, got, isSet, want, wasSet)
			}
		}
		completeRecoveryWorker(t, h, backend, holder)
	}
	wstestutil.Wait(t, "one terminal worker child mail", func() (bool, string) {
		mails := got.list()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if rep := got.list()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "held result" {
		t.Fatalf("rejoined child mail: %+v", rep)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "held result" {
		t.Fatalf("rejoined Wait: %+v, err=%v", res, err)
	}
	if st := h.state(id); st.Holding {
		t.Fatalf("settled worker remained holding: %+v", st)
	}
	if whileDown {
		wstestutil.Wait(t, "the finished worker asleep", func() (bool, string) {
			rec := h.record(id)
			stops := h.holders.opCount("stop " + holder)
			return rec.HolderID == "" && rec.MCPToken == "" && stops == 1, fmt.Sprintf("holder=%q token=%q stops=%d", rec.HolderID, rec.MCPToken, stops)
		})
		h.quiesce(id)
	}
	after := h.record(id)
	if after.TurnOpen || after.LastTurn == nil || after.LastTurn.Result.Status != TurnDone {
		t.Fatalf("rejoined worker lost its turn: before %+v, after %+v", before, after)
	}
	if whileDown {
		if after.HostPID != 0 || after.HolderSeq != 0 || after.MCPToken != "" || after.ClosedAt != "" || h.state(id).Process {
			t.Fatalf("slept worker record = %+v, want open with no holder or MCP tuple", after)
		}
		if h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 || h.holders.opCount("stop") != 1 {
			t.Fatalf("the sleep did more than stop the finished worker's holder: %v", h.holders.opList())
		}
	} else {
		if after.HolderID != holder || after.HostPID != before.HostPID {
			t.Fatalf("rejoined worker lost its holder: before %+v, after %+v", before, after)
		}
		if h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 || h.holders.opCount("stop") != 0 {
			t.Fatalf("replacement changed the physical process: %v", h.holders.opList())
		}
	}
	if backend == BackendCodex {
		wantSandbox, wantPolicy := "workspace-write", "on-request"
		if authority == "read-only" {
			wantSandbox, wantPolicy = "read-only", "never"
		}
		wantType := map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite"}[wantSandbox]
		if len(firstTurns) != 1 || jsonAt(firstTurns[0], "approvalPolicy") != wantPolicy || jsonAt(firstTurns[0], "sandboxPolicy", "type") != wantType {
			t.Fatalf("first Codex turn mode: %s", firstTurns)
		}
		h.send(id, "again")
		next, wantTurns := holder, 2
		if whileDown {
			// The slept worker wakes under a new holder.
			wstestutil.Wait(t, "a new holder for the woken worker", func() (bool, string) {
				rec := h.record(id)
				return rec.HolderID != "" && rec.HolderID != holder, fmt.Sprintf("holder=%q", rec.HolderID)
			})
			next, wantTurns = h.holder(id), 1
		}
		wstestutil.Wait(t, "the next Codex turn", func() (bool, string) {
			n := len(h.holders.acpInputs(next, "turn/start"))
			return n == wantTurns, fmt.Sprintf("turns=%d", n)
		})
		turns := h.holders.acpInputs(next, "turn/start")
		if last := turns[len(turns)-1]; jsonAt(last, "approvalPolicy") != wantPolicy || jsonAt(last, "sandboxPolicy", "type") != wantType {
			t.Fatalf("next Codex turn mode: %s", last)
		}
	}
	if len(got.list()) != 1 {
		t.Fatalf("replacement published more than one report: %+v", got.list())
	}
}

func TestHeldWorkerApprovalRaisedDuringReplacementAutoAllowsOnce(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendCodex, BackendAgy} {
		for _, pendingBefore := range []bool{false, true} {
			name := "raised while detached"
			if pendingBefore {
				name = "pending before replacement"
			}
			t.Run(backend+"/"+name, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, backend, !pendingBefore)
				id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
				approval := func() {
					if backend == BackendCodex {
						h.holders.out(holder, `{"id":"approval-1","method":"item/commandExecution/requestApproval","params":{"threadId":"codex-s1","turnId":"t1","itemId":"cmd-1","command":"git status"}}`)
					} else {
						h.holders.out(holder, `{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"agy-s1","toolCall":{"toolCallId":"call-1","name":"run_command","title":"git status"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]},"id":"approval-1"}`)
					}
				}
				if pendingBefore {
					approval()
					target := uint64(h.holders.records(holder))
					eventually(t, "approval record applied before replacement", func() bool {
						var seq uint64
						h.runner.conv(id).do(func() { seq = h.runner.conv(id).seq })
						return seq >= target
					})
					var pending int
					h.runner.conv(id).do(func() { pending = len(h.runner.conv(id).approvals) })
					if pending != 1 {
						t.Fatalf("approval did not remain pending: count %d, inputs %v, log %s", pending, h.holders.inputs(holder, ""), h.log.String())
					}
				}
				h.runner.Close()
				if pendingBefore {
					reg := h.opts.Backends[backend]
					reg.WorkerAutoApprove = true
					h.opts.Backends[backend] = reg
				}
				h.holders.restart()
				if !pendingBefore {
					approval()
				}
				h.startAt("http://127.0.0.1:1")
				eventually(t, "one replayed approval answer", func() bool {
					return slices.ContainsFunc(h.holders.inputs(holder, ""), func(line string) bool {
						return strings.Contains(line, `"id":"approval-1"`) && (strings.Contains(line, `"accept"`) || strings.Contains(line, `"optionId":"yes"`))
					})
				})
				answers := 0
				for _, line := range h.holders.inputs(holder, "") {
					if strings.Contains(line, `"id":"approval-1"`) {
						answers++
					}
				}
				if answers != 1 {
					t.Fatalf("approval answered %d times", answers)
				}
				completeRecoveryWorker(t, h, backend, holder)
				eventually(t, "one completed report", func() bool { return len(got.list()) == 1 })
				h.quiesce(id)
				if h.record(id).TurnOpen || h.holders.opCount("spawn") != 1 {
					t.Fatal("approval recovery changed process or left the turn open")
				}
			})
		}
	}
}

func TestHeldWorkerAttachUsesChildAuthorityWithAbsentParent(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex, true)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	before := h.record(id)
	// The persisted sidecar is the child's explicit selection. On restart a
	// missing parent can only be an advisory ceiling, not an attach refusal.
	if level := childLevel(wsdashboard.SessionDir(h.dir, id)); level != PermissionWorkdirWrite {
		t.Fatalf("persisted worker selection = %q", level)
	}
	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	// The turn ends after the rejoin: one that ended while no daemon ran
	// would put the finished worker to sleep, holder ended, after its report.
	eventually(t, "the child rejoins without a loaded parent", func() bool {
		c := h.runner.conv(id)
		if c == nil {
			return false
		}
		ready := false
		c.do(func() { ready = c.proc != nil && !c.replaying && c.turn })
		return ready
	})
	completeRecoveryWorker(t, h, BackendCodex, holder)
	eventually(t, "the rejoined child's report", func() bool { return len(got.list()) == 1 })
	if after := h.record(id); after.HolderID != holder || after.HostPID != before.HostPID {
		t.Fatalf("child attach was gated on its absent parent: %+v", after)
	}
}

func TestHeldWorkerChildLoadsBeforeLowerCeilingParent(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		lead       bool
	}{
		{name: "conversation worker", kind: ParentConversation},
		{name: "conversation lead", kind: ParentConversation, lead: true},
		{name: "lead parent", kind: ParentLead, lead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendCodex, true)
			id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
			before := h.record(id)
			h.runner.Close()
			// The directory scan is filename ordered. Reparent the already
			// launched worker to a sleeping record loaded after it.
			parentID := strings.Repeat("z", 64)
			if id >= parentID {
				t.Fatalf("fixture parent %q must sort after child %q", parentID, id)
			}
			before.Parent = &ParentRef{Kind: tc.kind, ReplyID: parentID}
			if err := writeRecord(wsdashboard.SessionDir(h.dir, id), before); err != nil {
				t.Fatal(err)
			}
			parentDir := wsdashboard.SessionDir(h.dir, parentID)
			parent := Record{ReplyID: parentID, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude, Root: h.root,
				WSKey: "parent-key", CreatedAt: before.CreatedAt, Parent: &leadParent}
			if tc.lead {
				parent.Lead, parent.Profile, parent.Backend, parent.Parent = true, LeadProfileClaude, BackendClaude, nil
				reg := h.opts.Backends[BackendClaude]
				reg.PermissionLevels = LeadPermissionLevels()
				h.opts.Backends[BackendClaude] = reg
			}
			if err := writeRecord(parentDir, parent); err != nil {
				t.Fatal(err)
			}
			if err := writePermissionSelection(parentDir, PermissionReadOnly); err != nil {
				t.Fatal(err)
			}
			h.holders.restart()
			h.startAt("http://127.0.0.1:1")
			wait(t, "holder scan", h.runner.rejoined)
			eventually(t, "child reattached ahead of parent", func() bool {
				return h.state(id).Process && h.record(id).HolderID == holder
			})
			if rec := h.record(id); rec.HostPID != before.HostPID || !rec.TurnOpen {
				t.Fatalf("lower current parent ceiling changed the running child: %+v", rec)
			}
			var mode, policy string
			c := h.runner.conv(id)
			c.do(func() {
				if p, ok := c.proc.(*codexProcess); ok {
					mode, policy = p.mode, p.policy
				}
			})
			if mode != "workspace-write" || policy != "on-request" {
				t.Fatalf("rejoined child mode = %q, policy = %q", mode, policy)
			}
			rec := h.record(id)
			rp, resolveErr := h.runner.resolve(rec.Profile, rec.Root)
			if resolveErr != nil {
				t.Fatal(resolveErr)
			}
			if _, _, err := h.runner.childAdmission(rec, rp.Definition); err == nil || !strings.Contains(err.Error(), "above the parent's current level read-only") {
				t.Fatalf("next launch should be refused by the current ceiling: %v", err)
			}
			if !strings.Contains(h.log.String(), "rejoin permission admission (advisory; applies on next launch)") || h.holders.opCount("stop") != 0 || h.holders.opCount("spawn") != 1 {
				t.Fatalf("advisory attach changed the holder: %v, log %s", h.holders.opList(), h.log.String())
			}
		})
	}
}

// TestAgyHeldFinalAndSuccessorPersistTogether pins the crash order of a held
// agy worker whose child's mail (or message) opens the successor of its held
// turn: the record write that opens the successor supersedes the suppressed
// Turn 1 without mailing it, and a restart from the record as it stood right
// after that write mails only the successor once.
func TestAgyHeldFinalAndSuccessorPersistTogether(t *testing.T) {
	for _, viaReport := range []bool{true, false} {
		t.Run(fmt.Sprintf("report=%v", viaReport), func(t *testing.T) { agyHeldFinalAndSuccessor(t, viaReport) })
	}
}

// agyHeldFinalAndSuccessor opens the successor with the child's mail, or
// (viaReport false) with a message, both superseding the suppressed turn cleanly.
func agyHeldFinalAndSuccessor(t *testing.T, viaReport bool) {
	h, got := workerRecoveryHarness(t, BackendAgy)
	parent, parentHolder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	childCaller := AgentCaller{Parent: ParentRef{Kind: ParentConversation, ReplyID: parent}, Root: h.root, Harness: BackendAgy, VerifiedBackend: BackendAgy, Config: h.opts.Config}
	childResult, err := h.runner.AgentSpawn(childCaller, AgentSpawnRequest{Prompt: "inner work", Tier: "agy.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	child := agentID(childResult.Address)
	childHolder := h.holder(child)
	wstestutil.Wait(t, "the child's agy prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, childHolder))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})

	parentDir := wsdashboard.SessionDir(h.dir, parent)
	var mu sync.Mutex
	var opened *Record
	observe := func(dir string, rec Record) {
		if dir != parentDir {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if opened == nil && rec.TurnOpen {
			opened = &rec
		}
	}

	completeRecoveryWorker(t, h, BackendAgy, parentHolder)
	wstestutil.Wait(t, "the parent final settled while holding for its child", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.runner.conv(parent).do(func() {})
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("parent Turn 1 mailed while holding for child: %+v", mails)
	}
	recordWritten.Store(&observe)
	t.Cleanup(func() { recordWritten.Store(nil) })
	if !viaReport {
		h.send(parent, "follow-up")
	} else {
		completeRecoveryWorker(t, h, BackendAgy, childHolder)
	}
	wstestutil.Wait(t, "the parent's successor opened", func() (bool, string) {
		n := len(agyPromptIDs(h, parentHolder))
		return n == 2, fmt.Sprintf("prompts=%d", n)
	})
	wstestutil.Wait(t, "the successor's opening write", func() (bool, string) {
		mu.Lock()
		defer mu.Unlock()
		return opened != nil, "opened=nil"
	})
	recordWritten.Store(nil)
	mu.Lock()
	snapshot := *opened
	mu.Unlock()
	if !snapshot.TurnOpen || snapshot.LastTurn != nil || snapshot.Voided == 0 || snapshot.Voided > snapshot.Sends {
		t.Fatalf("opening successor record shape unexpected: %+v", snapshot)
	}
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 leaked to lead when successor opened: %+v", reps)
	}
	if viaReport {
		if childMails := got.forRecipient(parent); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child || childMails[0].env.Content != "held result" {
			t.Fatalf("child mail to parent = %+v", childMails)
		}
	}
	if !viaReport {
		return
	}

	// The daemon dies right after that write.
	h.runner.Close()
	if err := writeRecord(parentDir, snapshot); err != nil {
		t.Fatal(err)
	}
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	successor := agyPromptIDs(h, parentHolder)[1]
	h.holders.out(parentHolder,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"successor ack"}}}}`,
		jsonLine(map[string]any{"jsonrpc": "2.0", "id": successor, "result": map[string]any{"stopReason": "end_turn"}}))
	wstestutil.Wait(t, "the successor settled and mailed lead", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		mails := got.lead()
		return !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone &&
				!st.Holding && len(mails) == 1,
			fmt.Sprintf("rec=%+v st=%+v mails=%+v", rec, st, mails)
	})
	h.quiesce(parent)
	if reps := got.lead(); len(reps) != 1 || reps[0].recipient != leadParent.ReplyID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+parent || reps[0].env.Content != "successor ack" {
		t.Fatalf("parent child mails = %+v, want only successor ack", reps)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "successor ack" {
		t.Fatalf("successor Wait = %+v, err=%v", res, err)
	}
}

// TestAgyHeldTurnStartWritesTheRecordTwice pins the record writes of a held
// agy worker's turn start from freshly drained input: the drain checkpoint
// that keeps the input recoverable, then the one write once the holder
// accepted the prompt. Nothing rewrites the same fields after it.
func TestAgyHeldTurnStartWritesTheRecordTwice(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendAgy)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	completeRecoveryWorker(t, h, BackendAgy, holder)
	eventually(t, "the first turn settled", func() bool { return !h.record(id).TurnOpen })
	time.Sleep(200 * time.Millisecond) // let the settle's own writes land
	dir := wsdashboard.SessionDir(h.dir, id)
	var mu sync.Mutex
	var writes []Record
	observe := func(d string, rec Record) {
		if d == dir {
			mu.Lock()
			writes = append(writes, rec)
			mu.Unlock()
		}
	}
	recordWritten.Store(&observe)
	t.Cleanup(func() { recordWritten.Store(nil) })
	h.send(id, "next")
	eventually(t, "the second prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	eventually(t, "the accepted write", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(writes) >= 2
	})
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 {
		t.Fatalf("turn start wrote the record %d times, want 2", len(writes))
	}
	if drain, accepted := writes[0], writes[1]; drain.TurnOpen || len(drain.Queued) != 1 || !accepted.TurnOpen || len(accepted.Queued) != 0 || accepted.TurnStartedAt == 0 {
		t.Fatalf("turn start writes: drain open=%v queued=%d, accepted open=%v queued=%d started=%d",
			drain.TurnOpen, len(drain.Queued), accepted.TurnOpen, len(accepted.Queued), accepted.TurnStartedAt)
	}
}

// TestDurableWorkerWithSiblingsHoldsInterimOnFirstChildReport verifies that
// on a durable non-collection worker (Codex) with sibling Child A and Child B:
// Turn 1 suppresses its child mail while holding, Child A's child mail wakes
// Turn 2 without leaking Turn 1, Turn 2 suppresses its child mail while holding
// for Child B, Child B's child mail wakes Turn 3, and only Turn 3 mails lead.
func TestDurableWorkerWithSiblingsHoldsInterimOnFirstChildReport(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex, true)
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	parentRes, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "parent work", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	parent := agentID(parentRes.Address)
	parentHolder := h.holder(parent)
	wstestutil.Wait(t, "the Codex parent Turn 1", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	childCaller := AgentCaller{Parent: ParentRef{Kind: ParentConversation, ReplyID: parent}, Root: h.root, Harness: BackendCodex, Config: h.opts.Config}
	resA, err := h.runner.AgentSpawn(childCaller, AgentSpawnRequest{Prompt: "child A", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	childA := agentID(resA.Address)
	holderA := h.holder(childA)
	wstestutil.Wait(t, "child A Turn 1", func() (bool, string) {
		n := len(h.holders.acpInputs(holderA, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	resB, err := h.runner.AgentSpawn(childCaller, AgentSpawnRequest{Prompt: "child B", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	childB := agentID(resB.Address)
	holderB := h.holder(childB)
	wstestutil.Wait(t, "child B Turn 1", func() (bool, string) {
		n := len(h.holders.acpInputs(holderB, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	h.holders.out(parentHolder, codexSyntheticEnd("t1", "interim waiting on A and B", "completed"))
	wstestutil.Wait(t, "parent Turn 1 settled while holding for siblings", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.runner.conv(parent).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 mailed while siblings open: %+v", reps)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "interim waiting on A and B" {
		t.Fatalf("Turn 1 Wait = %+v, err=%v", res, err)
	}

	h.holders.out(holderA, codexSyntheticEnd("t2", "child A done", "completed"))
	wstestutil.Wait(t, "parent Turn 2 opened on child A mail", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 2, fmt.Sprintf("starts=%d", n)
	})
	h.runner.conv(parent).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 interim leaked when child A mailed while child B runs: %+v", reps)
	}
	if childMails := got.forRecipient(parent); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+childA || childMails[0].env.Content != "child A done" {
		t.Fatalf("child A mail = %+v", childMails)
	}
	if rec := h.record(parent); !rec.TurnOpen || h.state(parent).Holding {
		t.Fatalf("parent state after Turn 2 admitted: rec=%+v st=%+v", rec, h.state(parent))
	}

	h.holders.out(parentHolder, codexSyntheticEnd("t4", "after A, waiting on B", "completed"))
	wstestutil.Wait(t, "parent Turn 2 settled while holding for child B", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.runner.conv(parent).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 2 mailed while child B open: %+v", reps)
	}

	h.holders.out(holderB, codexSyntheticEnd("t3", "child B done", "completed"))
	wstestutil.Wait(t, "parent Turn 3 opened on child B mail", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 3, fmt.Sprintf("starts=%d", n)
	})
	h.runner.conv(parent).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 2 interim leaked when child B opened Turn 3: %+v", reps)
	}
	if childMails := got.forRecipient(parent); len(childMails) != 2 || childMails[1].env.From != "" || childMails[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+childB || childMails[1].env.Content != "child B done" {
		t.Fatalf("child B mail = %+v", childMails)
	}
	if rec := h.record(parent); !rec.TurnOpen || h.state(parent).Holding {
		t.Fatalf("parent state after Turn 3 admitted: rec=%+v st=%+v", rec, h.state(parent))
	}
	h.holders.out(parentHolder, codexSyntheticEnd("t5", "final", "completed"))
	wstestutil.Wait(t, "lead final child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+parent || rep.env.Content != "final" {
		t.Fatalf("lead child mail = %+v, want \"final\"", rep)
	}
	h.quiesce(parent)
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "final" {
		t.Fatalf("final Wait = %+v, err=%v", res, err)
	}
	if rec, st := h.record(parent), h.state(parent); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("parent settled state: rec=%+v st=%+v", rec, st)
	}
}

// TestDurableWorkerSupersedesInterimOnSingleChildReport verifies that on a
// single-child durable AgentWorkerProfile worker (Codex): Turn 1 suppresses its
// child mail while holding, the child's mail wakes Turn 2 without leaking Turn 1,
// and only Turn 2 mails lead once.
func TestDurableWorkerSupersedesInterimOnSingleChildReport(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex, true)
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	parentRes, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "parent work", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	parent := agentID(parentRes.Address)
	parentHolder := h.holder(parent)
	wstestutil.Wait(t, "the Codex parent Turn 1", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	childCaller := AgentCaller{Parent: ParentRef{Kind: ParentConversation, ReplyID: parent}, Root: h.root, Harness: BackendCodex, Config: h.opts.Config}
	childRes, err := h.runner.AgentSpawn(childCaller, AgentSpawnRequest{Prompt: "child work", Tier: "codex.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	child := agentID(childRes.Address)
	childHolder := h.holder(child)
	wstestutil.Wait(t, "child Turn 1", func() (bool, string) {
		n := len(h.holders.acpInputs(childHolder, "turn/start"))
		return n == 1, fmt.Sprintf("starts=%d", n)
	})

	h.holders.out(parentHolder, codexSyntheticEnd("t1", "interim waiting on child", "completed"))
	wstestutil.Wait(t, "parent Turn 1 settled while holding for child", func() (bool, string) {
		rec := h.record(parent)
		st := h.state(parent)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Sends > 0 && rec.Voided == rec.Sends &&
				st.Status == StatusIdle && st.Holding && !st.HoldingShell,
			fmt.Sprintf("open=%v last=%+v sends=%d voided=%d status=%s holding=%v shell=%v",
				rec.TurnOpen, rec.LastTurn, rec.Sends, rec.Voided, st.Status, st.Holding, st.HoldingShell)
	})
	h.quiesce(parent)
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 mailed while child open: %+v", reps)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "interim waiting on child" {
		t.Fatalf("Turn 1 Wait = %+v, err=%v", res, err)
	}

	h.holders.out(childHolder, codexSyntheticEnd("t2", "child complete", "completed"))
	wstestutil.Wait(t, "parent Turn 2 opened on child mail", func() (bool, string) {
		n := len(h.holders.acpInputs(parentHolder, "turn/start"))
		return n == 2, fmt.Sprintf("starts=%d", n)
	})
	h.quiesce(parent)
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 interim leaked when child opened Turn 2: %+v", reps)
	}
	if childMails := got.forRecipient(parent); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child || childMails[0].env.Content != "child complete" {
		t.Fatalf("child mail to parent = %+v", childMails)
	}
	h.quiesce(child)
	if rec, st := h.record(parent), h.state(parent); !rec.TurnOpen || st.Holding {
		t.Fatalf("parent after Turn 2 admitted: open=%v holding=%v", rec.TurnOpen, st.Holding)
	}

	h.holders.out(parentHolder, codexSyntheticEnd("t3", "final after child", "completed"))
	wstestutil.Wait(t, "lead final child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+parent || rep.env.Content != "final after child" {
		t.Fatalf("lead child mail = %+v, want final after child", rep)
	}
	// Mail admission can precede publication of the result that supersedes Turn 1.
	h.quiesce(parent)
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "final after child" {
		t.Fatalf("final Wait = %+v, err=%v", res, err)
	}
	if rec, st := h.record(parent), h.state(parent); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("parent checkpoint: open=%v last=%+v holding=%v", rec.TurnOpen, rec.LastTurn, st.Holding)
	}
}

package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// childHarness provides Claude and werk tiers, steered child mail, and an MCP endpoint.
const customWorkerProfile = `{"backend":"claude","tools":["Read","Edit"],"ws_tools":["agent.spawn"],"idle_timeout_seconds":1}`

func childHarness(t *testing.T) (*harness, *reports) {
	t.Helper()
	h := newHarness(t, map[string]string{
		"chat":              chatProfile,
		"custom-worker":     customWorkerProfile,
		"permission-worker": permissionWorkerProfile,
		"piw":               `{"backend":"claude","model":"haiku","ws_tools":["pi.spawn","pi.list"]}`,
	})
	h.config.lookPath = func(file string) (string, error) { return file, nil }
	h.config.binaryResolver = stubHarnessResolver(h.config.lookPath)
	got := &reports{h: h}
	h.config.Mail = newHeldFakeMail()
	h.config.ChildMail = got.add
	h.config.Backends[BackendWerk] = BackendRegistration{Backend: h.backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendWerk)}
	h.backend.steers = true
	h.endpoint = "http://127.0.0.1:1"
	for tier, model := range map[string]string{"small": "prov/small-model", "medium": "prov/medium-model", "large": "prov/large-model"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, tier, "", model, BackendWerk, "low"); err != nil {
			t.Fatal(err)
		}
	}
	for tier, model := range map[string]string{"small": "claude-small", "medium": "claude-medium", "large": "claude-large"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, tier, "", model, BackendClaude, "high"); err != nil {
			t.Fatal(err)
		}
	}
	h.runner.Close()
	h.start()
	return h, got
}

// spawnWorker spawns a lead's worker of tier.
func (h *harness) spawnWorker(tier string) State {
	h.t.Helper()
	st, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Tier: tier, Label: "worker", Parent: &leadParent})
	if err != nil {
		h.t.Fatalf("Spawn: %v", err)
	}
	return st
}

// token is the capability token of the i-th process start, "" for none.
func (h *harness) token(i int) string {
	h.t.Helper()
	spec := h.backend.waitProcStart(h.t, i)
	if spec.WSMCP == nil {
		return ""
	}
	return spec.WSMCP.Env[EnvPiToken]
}

// tokenCall posts body to the token route's op from this machine.
func (h *harness) tokenCall(token, op string, body any) (int, string) {
	h.t.Helper()
	return h.tokenCallFrom("127.0.0.1:5555", token, op, body)
}

func (h *harness) tokenCallFrom(remote, token, op string, body any) (int, string) {
	h.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.tokenPost(remote, token, op, raw)
}

// tokenPost posts raw, which need not be valid JSON, to the token route's op.
func (h *harness) tokenPost(remote, token, op string, raw []byte) (int, string) {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, RoutePrefix+"/"+tokenRoute+"/"+op, bytes.NewReader(raw))
	req.RemoteAddr = remote
	req.Host = "127.0.0.1:7777"
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.runner.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// tokenWith rebinds conversation id's token under allowlist, voiding its last.
func (h *harness) tokenWith(id, allowlist string) string {
	h.t.Helper()
	token, _ := h.runner.issueToken(id, allowlist)
	if token == "" {
		h.t.Fatal("no token issued")
	}
	return token
}

// boundCapability is the live capability token r holds for conversation id,
// "" for none. A record never holds it: Record.Capability is an association.
func boundCapability(r *Runner, id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tokenOf[id]
}

// parentWait exercises report delivery through the shared wait implementation.
func (h *harness) parentWait(id string, timeout time.Duration) (int, string) {
	h.t.Helper()
	result, err := h.runner.wait(context.Background(), id, timeout, true)
	if err != nil {
		h.t.Fatalf("wait: %v", err)
	}
	body, err := json.Marshal(result)
	if err != nil {
		h.t.Fatal(err)
	}
	return http.StatusOK, string(body)
}

// spawnChild spawns a child of the token holder through the token route.
func (h *harness) spawnChild(token, tier, prompt string) State {
	h.t.Helper()
	code, body := h.tokenCall(token, "agent.spawn", map[string]any{"prompt": prompt, "tier": tier, "authority": "workdir-write"})
	if code != http.StatusCreated {
		h.t.Fatalf("token spawn = %d %s", code, body)
	}
	var result AgentSpawnResult
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		h.t.Fatal(err)
	}
	return h.state(agentID(result.Address))
}

// lead returns child mail addressed to leadParent.
func (r *reports) lead() []capturedChildMail {
	var out []capturedChildMail
	for _, rep := range r.list() {
		if rep.recipient == leadParent.ReplyID {
			out = append(out, rep)
		}
	}
	return out
}

func (r *reports) forRecipient(recipient string) []capturedChildMail {
	var out []capturedChildMail
	for _, rep := range r.list() {
		if rep.recipient == recipient {
			out = append(out, rep)
		}
	}
	return out
}

func requireNoLeadMail(t *testing.T, h *harness, got *reports, id, why string) {
	t.Helper()
	if c := h.runner.conv(id); c != nil {
		c.do(func() {})
	}
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("%s: the lead got %d mail(s): %+v", why, len(reps), reps)
	}
}

func requireNoProcSend(t *testing.T, h *harness, id string, p *fakeProc, why string) {
	t.Helper()
	if c := h.runner.conv(id); c != nil {
		c.do(func() {})
	}
	select {
	case s := <-p.sent:
		t.Fatalf("%s: a turn was sent: %q", why, s)
	default:
	}
}

// noLeadReport fails when the lead got a report within a short while.
// Retained for out-of-scope test files migrating serially.
func noLeadReport(t *testing.T, got *reports, why string) {
	t.Helper()
	time.Sleep(60 * time.Millisecond)
	if n := len(got.lead()); n != 0 {
		t.Fatalf("%s: the lead got %d reports: %+v", why, n, got.lead())
	}
}

// noSend fails when the process was sent a turn within a short while.
// Retained for out-of-scope test files migrating serially.
func noSend(t *testing.T, p *fakeProc, why string) {
	t.Helper()
	select {
	case s := <-p.sent:
		t.Fatalf("%s: a turn was sent: %q", why, s)
	case <-time.After(60 * time.Millisecond):
	}
}

func (h *harness) record(id string) Record {
	h.t.Helper()
	return readEventually(h.t, "the record", func() (Record, error) { return readRecord(wsdashboard.SessionDir(h.dir, id)) })
}

func requireInterimCheckpoint(t *testing.T, rec Record) {
	t.Helper()
	if rec.TurnOpen || rec.DurableTurn != nil || rec.LastTurn != nil || rec.Sends == 0 || rec.Voided != rec.Sends {
		t.Fatalf("interim checkpoint: open=%v durable=%v last=%+v sends=%d voided=%d",
			rec.TurnOpen, rec.DurableTurn != nil, rec.LastTurn, rec.Sends, rec.Voided)
	}
}

// workerWithChild is a running worker (process 0, its first turn sent)
// with a running child it spawned (process 1).
func workerWithChild(t *testing.T, h *harness) (w State, wp *fakeProc, token string, gc State, gp *fakeProc) {
	t.Helper()
	w, err := h.runner.Spawn(SpawnSpec{
		Profile: "custom-worker", Root: h.root, Prompt: "work", Tier: "medium", Parent: &leadParent,
		PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wp = h.backend.waitProc(t, 0)
	wp.nextSent(t)
	token = h.token(0)
	gc = h.spawnChild(token, "claude.small", "sub task")
	gp = h.backend.waitProc(t, 1)
	gp.nextSent(t)
	return w, wp, token, gc, gp
}

func TestCapabilityTokenGoesToSpawnedWorkersOnly(t *testing.T) {
	h, _ := childHarness(t)
	w := h.spawnWorker("medium")
	spec := h.backend.waitProcStart(t, 0)
	env := spec.WSMCP.Env
	first := env[EnvPiToken]
	if len(first) != 64 || env[EnvPiEndpoint] != h.endpoint || !strings.Contains(env[EnvAllowedTools], "agent.spawn") {
		t.Fatalf("a spawned worker's ws-mcp gets a token, the endpoint, and agent.spawn: %v", env)
	}
	if rec := h.record(w.ID); rec.Tier != "medium" || h.state(w.ID).Tier != "medium" {
		t.Fatalf("the tier is recorded: %+v", rec)
	}
	// readFile, not os.ReadFile: it retries the Windows sharing violation
	// a concurrent record replace briefly causes, as production readers do.
	raw, err := readFile(recordPath(wsdashboard.SessionDir(h.dir, w.ID)))
	if err != nil || strings.Contains(string(raw), first) {
		t.Fatalf("the token is never persisted: %v", err)
	}

	// No recorded tier: no token.
	if _, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "x", Parent: &leadParent}); err != nil {
		t.Fatal(err)
	}
	if tok := h.token(1); tok != "" {
		t.Fatalf("a spawn with no tier gets no token: %q", tok)
	}
	// A conversation opened through POST /agents: no token.
	c := h.create("piw")
	if _, err := h.runner.Send(c.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if spec := h.backend.waitProcStart(t, 2); spec.WSMCP.Env[EnvPiToken] != "" || spec.WSMCP.Env[EnvPiEndpoint] != "" {
		t.Fatalf("POST /agents gets no token: %v", spec.WSMCP.Env)
	}

	// A token is drawn at every process start; the last one is void.
	if code, _ := h.tokenCall(first, "agent.list", nil); code != http.StatusOK {
		t.Fatalf("the live token lists: %d", code)
	}
	if _, err := h.runner.Stop(w.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.tokenCall(first, "agent.list", nil); code != http.StatusUnauthorized {
		t.Fatalf("an ended process's token is void: %d", code)
	}
	if _, err := h.runner.Send(w.ID, "again"); err != nil {
		t.Fatal(err)
	}
	second := h.token(3)
	if second == "" || second == first {
		t.Fatalf("a new start draws a new token: %q", second)
	}
	if code, _ := h.tokenCall(second, "agent.list", nil); code != http.StatusOK {
		t.Fatalf("the new token lists: %d", code)
	}
}

func TestChildReportIsSteeredIntoTheRunningParentTurn(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	gp.reply("child result")
	var steered []string
	eventually(t, "the steered child mail", func() bool {
		steered, _ = wp.steered()
		return len(steered) == 1
	})
	if steered[0] != "(child) child result" {
		t.Fatalf("steered mail = %q, want %q", steered[0], "(child) child result")
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Content != "child result" {
		t.Fatalf("child mail = %+v", childMails)
	}
	// The parent can steer admitted mail before the child checkpoints its turn.
	h.settledLoop(gc.ID)
	if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("child checkpoint: open=%v last=%+v", rec.TurnOpen, rec.LastTurn)
	}
	h.settledLoop(w.ID)
	parent := h.record(w.ID)
	if waiting := h.config.Mail.(*heldFakeMail).waiting(parent.WSKey); len(waiting) != 0 {
		t.Fatalf("steered mail stayed in mailbox: %q", waiting)
	}
	if len(parent.Mail) != 0 {
		t.Fatalf("steered mail stayed on parent record: %q", parent.Mail)
	}
	wp.events <- Event{SteerAnswer: &SteerAnswer{}}
	wp.events <- Event{UserTaken: steered[0]}
	wp.reply("worker done")
	eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "worker done" {
		t.Fatalf("the worker's mail = %+v", rep)
	}
	requireNoProcSend(t, h, w.ID, wp, "mail the run already took")
	if _, cleared := wp.steered(); cleared != 0 {
		t.Fatalf("nothing to drop: %d", cleared)
	}
}

func TestHostedLeadClaimedChildMailIsOneSteerOrLaterTurn(t *testing.T) {
	t.Parallel()
	for _, active := range []bool{true, false} {
		name := "later turn"
		if active {
			name = "active steer"
		}
		t.Run(name, func(t *testing.T) {
			h := newLeadHarness(t).start()
			wbf := false
			id := h.lead(BackendClaude, LeadOptions{WhiteboardFirst: &wbf}).ID
			key := h.record(id).WSKey
			var holder string
			var want []string
			if active {
				h.send(id, "question")
				holder = h.holder(id)
				h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"))
				h.sync(id, holder)
				want = append(h.envelopes("question"), "child report")
			} else {
				want = []string{"child report"}
			}
			h.mail.deliver(key, "child report")
			if !active {
				holder = h.holder(id)
			}
			eventually(t, "one child mail delivery", func() bool {
				return slices.Equal(h.userInputs(holder), want)
			})
			h.quiesce(id)
			if queued := h.mail.waiting(key); len(queued) != 0 {
				t.Fatalf("claimed mail remains queued: %q", queued)
			}
			if again, err := h.mail.Drain(h.root, key, nil); err != nil || len(again) != 0 {
				t.Fatalf("second claim = %+v, %v", again, err)
			}
			if got := h.userInputs(holder); !slices.Equal(got, want) {
				t.Fatalf("hosted lead inputs = %q, want %q", got, want)
			}
		})
	}
}

func TestChildReportPromptsAnIdleParentThatHeldItsReport(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	wp.reply("interim")
	eventually(t, "the worker idle and holding", func() bool {
		st := h.state(w.ID)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, w.ID, "a worker with an open child")
	// Wait still returns the settled interim turn without intercepting held suppression.
	ctx, _ := wstestutil.WaitContext(t)
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "interim" {
		t.Fatalf("wait on held worker = %+v, %v", res, err)
	}
	requireNoLeadMail(t, h, got, w.ID, "wait does not release suppressed interim mail")

	gp.reply("child result")
	turn := wp.nextSent(t)
	if !strings.Contains(turn, "(child) child result") {
		t.Fatalf("the child mail's turn = %q", turn)
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Content != "child result" {
		t.Fatalf("child mail = %+v", childMails)
	}
	if steered, _ := wp.steered(); len(steered) != 0 {
		t.Fatalf("an idle parent is not steered: %q", steered)
	}
	eventually(t, "worker holding cleared on Turn 2", func() bool { return !h.state(w.ID).Holding })
	requireNoLeadMail(t, h, got, w.ID, "the child mail's turn runs")
	wp.reply("final")
	eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
		t.Fatalf("the reported mail = %+v", rep)
	}
	h.settledLoop(w.ID)
	if res, err := h.runner.Wait(ctx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "final" {
		t.Fatalf("a wait returns the settled turn: %+v, %v", res, err)
	}
}

func TestSteeredReportTheRunMissedGoesAsTheNextTurn(t *testing.T) {
	for _, tc := range []struct {
		name string
		// before and after are the answers to the steer before and after
		// the parent's turn ends.
		before, after *SteerAnswer
		cleared       int
	}{
		{name: "queued, not taken", before: &SteerAnswer{}, cleared: 1},
		{name: "answered after the turn", after: &SteerAnswer{}, cleared: 1},
		{name: "refused", before: &SteerAnswer{Refusal: "no"}, cleared: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, got := childHarness(t)
			w, wp, _, gc, gp := workerWithChild(t, h)
			gp.reply("child result")
			eventually(t, "the steer", func() bool { s, _ := wp.steered(); return len(s) == 1 })
			if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Content != "child result" {
				t.Fatalf("child mail = %+v", childMails)
			}
			if tc.before != nil {
				wp.events <- Event{SteerAnswer: tc.before}
			}
			wp.reply("interim")
			if tc.after != nil {
				eventually(t, "worker idle before steer answer", func() bool { return h.state(w.ID).Status == StatusIdle })
				requireNoProcSend(t, h, w.ID, wp, "a steer not yet answered")
				wp.events <- Event{SteerAnswer: tc.after}
			}
			turn := wp.nextSent(t)
			if !strings.Contains(turn, "(child) child result") {
				t.Fatalf("the child mail's turn = %q", turn)
			}
			if _, cleared := wp.steered(); cleared != tc.cleared {
				t.Fatalf("dropped from the harness's queue %d times, want %d", cleared, tc.cleared)
			}
			requireNoLeadMail(t, h, got, w.ID, "the child mail's turn runs")
			wp.reply("final")
			eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
			if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
				t.Fatalf("the reported mail = %+v", rep)
			}
		})
	}
}

func TestParentWaitDoesNotInterceptChildMail(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	type answer struct {
		code int
		body string
	}
	entered := make(chan struct{})
	var once sync.Once
	waitChecked = func() {
		once.Do(func() { close(entered) })
	}
	t.Cleanup(func() { waitChecked = nil })
	done := make(chan answer, 1)
	go func() {
		code, body := h.parentWait(gc.ID, time.Until(wstestutil.WaitDeadline(t)))
		done <- answer{code, body}
	}()
	wstestutil.WaitSignal(t, "parent wait blocked on child turn", entered)
	gp.reply("child result")
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	var a answer
	select {
	case a = <-done:
	case <-timer.C:
		t.Fatal("timed out waiting for parent wait")
	}
	var res TurnResult
	if a.code != http.StatusOK || json.Unmarshal([]byte(a.body), &res) != nil || res.Status != TurnDone || res.Message != "child result" || res.ID != gc.ID {
		t.Fatalf("the wait = %d %s", a.code, a.body)
	}
	var steered []string
	eventually(t, "steered child mail delivered alongside wait", func() bool {
		steered, _ = wp.steered()
		return len(steered) == 1
	})
	if steered[0] != "(child) child result" {
		t.Fatalf("steered mail = %q, want %q", steered[0], "(child) child result")
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Content != "child result" {
		t.Fatalf("child mail = %+v", childMails)
	}
	if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != 1 || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("settled child record = %+v", rec)
	}
	wp.events <- Event{SteerAnswer: &SteerAnswer{}}
	wp.events <- Event{UserTaken: steered[0]}
	wp.reply("worker done")
	eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })

	// Closing the settled child makes late waits answer status-only from closedTurn
	// without stale payload or duplicate child mail.
	if _, err := h.runner.CloseConversation(gc.ID); err != nil {
		t.Fatal(err)
	}
	code, body := h.parentWait(gc.ID, time.Until(wstestutil.WaitDeadline(t)))
	var late TurnResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &late) != nil || late.ID != gc.ID || late.Status != TurnDone || late.Message != "" {
		t.Fatalf("the late wait = %d %s", code, body)
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 {
		t.Fatalf("late wait duplicated child mail: %+v", childMails)
	}
}

func TestFailedWorkerTurnIsNotHeld(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, _, _ := workerWithChild(t, h)
	wp.events <- Event{TurnEnd: true, TurnError: "boom"}
	eventually(t, "the failed turn's mail", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "turn failed: boom" {
		t.Fatalf("the mail = %+v", rep)
	}
	h.settledLoop(w.ID)
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("failed record = %+v", rec)
	}
}

func TestHeldReportSurvivesARestart(t *testing.T) {
	t.Run("interrupted child", func(t *testing.T) {
		h, got := childHarness(t)
		w, wp, _, gc, _ := workerWithChild(t, h)
		wp.reply("interim")
		eventually(t, "the worker idle and holding", func() bool {
			st := h.state(w.ID)
			return st.Status == StatusIdle && st.Holding
		})
		h.runner.Close()
		requireNoLeadMail(t, h, got, w.ID, "before the restart")

		h.start()
		turn := h.backend.waitProc(t, 2).nextSent(t)
		if !strings.Contains(turn, "(child) turn interrupted") {
			t.Fatalf("the interrupted child's mail resumes the worker: %q", turn)
		}
		requireNoLeadMail(t, h, got, w.ID, "the resumed worker's turn runs")
		h.backend.proc(2).reply("final")
		eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
		if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
			t.Fatalf("the mail = %+v", rep)
		}
		if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnInterrupted {
			t.Fatalf("interrupted child record = %+v", rec)
		}
	})
	t.Run("pending mail across restart", func(t *testing.T) {
		h, got := childHarness(t)
		w, wp, _, gc, _ := workerWithChild(t, h)
		wp.reply("interim")
		eventually(t, "the worker idle and holding", func() bool {
			st := h.state(w.ID)
			return st.Status == StatusIdle && st.Holding
		})
		h.runner.Close()
		wRec, err := readRecord(wsdashboard.SessionDir(h.dir, w.ID))
		if err != nil {
			t.Fatal(err)
		}
		gcDir := wsdashboard.SessionDir(h.dir, gc.ID)
		gcRec, err := readRecord(gcDir)
		if err != nil {
			t.Fatal(err)
		}
		gcRec.TurnOpen = false
		gcRec.LastTurn = turnStamp(gcRec.TurnMark, TurnDone)
		if err := writeRecord(gcDir, gcRec); err != nil {
			t.Fatal(err)
		}
		h.config.Mail.(*heldFakeMail).deliverFrom(wRec.WSKey, gc.ID, "persisted result")

		h.start()
		turn := h.backend.waitProc(t, 2).nextSent(t)
		if !strings.Contains(turn, "(child) persisted result") {
			t.Fatalf("the persisted mail resumes the worker: %q", turn)
		}
		requireNoLeadMail(t, h, got, w.ID, "the resumed worker's turn runs")
		h.backend.proc(2).reply("final")
		eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
		if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
			t.Fatalf("the mail = %+v", rep)
		}
		if waiting := h.config.Mail.(*heldFakeMail).waiting(wRec.WSKey); len(waiting) != 0 {
			t.Fatalf("the persisted mail stayed waiting: %q", waiting)
		}
	})
}

func TestClosingAWorkerClosesItsSubtreeDeepestFirst(t *testing.T) {
	h, _ := childHarness(t)
	w, _, _, gc, _ := workerWithChild(t, h)
	var mu sync.Mutex
	var order []string
	stop := h.runner.Watch(func(st State) {
		mu.Lock()
		defer mu.Unlock()
		if st.Status == StatusClosed && !slices.Contains(order, st.ID) {
			order = append(order, st.ID)
		}
	})
	defer stop()
	if _, err := h.runner.CloseConversation(w.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := slices.Clone(order)
	mu.Unlock()
	if !slices.Equal(got, []string{gc.ID, w.ID}) {
		t.Fatalf("close order = %v, want the child first", got)
	}
	if h.state(gc.ID).Status != StatusClosed {
		t.Fatalf("the child is closed")
	}
}

func TestStoppedWorkerResumesOnItsChildsReport(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	wp.reply("interim")
	eventually(t, "the worker idle and holding", func() bool {
		st := h.state(w.ID)
		return st.Status == StatusIdle && st.Holding
	})
	if _, err := h.runner.Stop(w.ID); err != nil {
		t.Fatal(err)
	}
	if st := h.state(gc.ID); st.Status == StatusClosed || !st.Process {
		t.Fatalf("a stop does not cascade: %+v", st)
	}
	gp.reply("child result")
	turn := h.backend.waitProc(t, 2).nextSent(t)
	if !strings.Contains(turn, "(child) child result") {
		t.Fatalf("the mail resumes the stopped worker: %q", turn)
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || childMails[0].env.Content != "child result" {
		t.Fatalf("child mail = %+v", childMails)
	}
	h.backend.proc(2).reply("final")
	eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
		t.Fatalf("the lead mail = %+v", rep)
	}
}

func TestReportToAClosedParentStays(t *testing.T) {
	h, got := childHarness(t)
	w, _, _, gc, gp := workerWithChild(t, h)
	// The parent alone closes (a cascade closes its children with it).
	if _, err := h.runner.closeOne(w.ID); err != nil {
		t.Fatal(err)
	}
	gp.reply("late result")
	eventually(t, "late mail posted to closed parent's mailbox", func() bool { return len(got.forRecipient(w.ID)) == 1 })
	h.runner.conv(gc.ID).do(func() {})
	if rep := got.forRecipient(w.ID)[0]; rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || rep.env.Content != "late result" {
		t.Fatalf("late child mail = %+v", rep)
	}
	if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("settled child record = %+v", rec)
	}
	if waiting := h.config.Mail.(*heldFakeMail).waiting(h.record(w.ID).WSKey); !slices.Equal(waiting, []string{"late result"}) {
		t.Fatalf("closed parent mailbox = %q, want [\"late result\"]", waiting)
	}
	if rec := h.record(w.ID); len(rec.Mail) != 0 {
		t.Fatalf("a closed parent takes no mail: %q", rec.Mail)
	}
}

func requireDeadGrandchildNotice(t *testing.T, h *harness, got *reports, parent, child, reason string, p *fakeProc) {
	t.Helper()
	if rec := h.record(child); rec.ClosedAt == "" || rec.TurnOpen || rec.DeadBindingClosure == nil {
		t.Fatalf("grandchild closure = %+v", rec)
	}
	notices := got.forRecipient(parent)
	if len(notices) != 1 {
		t.Fatalf("expected one notice to worker %s, got %+v", parent, notices)
	}
	env := notices[0].env
	if env.Label != wsmailbox.SystemLabel || env.From != "" || env.ReplyTo != "" || notices[0].hold != nil ||
		strings.ContainsAny(env.Content, "\r\n") || !strings.Contains(env.Content, AgentAddress(child)) ||
		!strings.Contains(env.Content, "exited before normal settlement") || !strings.Contains(env.Content, reason) {
		t.Fatalf("grandchild exit notice = %+v", notices[0])
	}
	if turn := p.nextSent(t); strings.Count(turn, env.Content) != 1 {
		t.Fatalf("worker wake = %q, want one copy of %q", turn, env.Content)
	}
	p.reply("handled exit")
	eventually(t, "worker settled after handling the notice", func() bool {
		return len(got.lead()) == 1 && h.state(parent).Status == StatusIdle
	})
	requireNoProcSend(t, h, parent, p, "duplicate wake after settlement")
}

func TestDeadBindingRefusalAbnormalExit(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, _ := workerWithChild(t, h)
	wp.reply("waiting")
	eventually(t, "worker waiting for grandchild", func() bool {
		st := h.state(w.ID)
		return st.Status == StatusIdle && st.Holding
	})
	c := h.runner.conv(gc.ID)
	if !c.do(func() {
		refusal := &admissionRefusal{reason: "permanent\nbinding refusal"}
		c.closeDeadAfterRefusal(refusal)
		c.closeDeadAfterRefusal(refusal)
	}) {
		t.Fatal("grandchild loop ended before refusal")
	}
	if _, err := h.runner.CloseConversation(gc.ID); err != errClosed {
		t.Fatalf("normal close after refusal = %v, want already closed", err)
	}
	requireDeadGrandchildNotice(t, h, got, w.ID, gc.ID, "permanent binding refusal", wp)
}

func TestHeldReportIsReleasedWhenTheChildCloses(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, _ := workerWithChild(t, h)
	wp.reply("interim")
	eventually(t, "the worker idle and holding", func() bool {
		st := h.state(w.ID)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, w.ID, "a worker with an open child")
	if _, err := h.runner.CloseConversation(gc.ID); err != nil {
		t.Fatal(err)
	}
	turn := wp.nextSent(t)
	if !strings.Contains(turn, "exited before normal settlement (closed)") {
		t.Fatalf("forced child close notice turn = %q", turn)
	}
	if notices := got.forRecipient(w.ID); len(notices) != 1 || notices[0].env.From != "" || notices[0].env.ReplyTo != "" || notices[0].env.Label != wsmailbox.SystemLabel || !strings.Contains(notices[0].env.Content, "exited before normal settlement (closed)") {
		t.Fatalf("forced child close notice = %+v", notices)
	}
	eventually(t, "holding cleared after child closed", func() bool { return !h.state(w.ID).Holding })
	requireNoLeadMail(t, h, got, w.ID, "interim turn is suppressed, not buffered")
	wp.reply("final")
	eventually(t, "the worker's final mail", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
		t.Fatalf("the final mail = %+v", rep)
	}
}

// TestWaitTakesATurnThatSettlesRightAfterItsCheck: a turn that settles
// between a wait's check and its block still answers the wait at once,
// a parent's wait and the lead's alike, without intercepting child mail.
func TestWaitTakesATurnThatSettlesRightAfterItsCheck(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	c := h.runner.conv(gc.ID)
	settledCount := func() uint64 {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.settled.n
	}
	// settleOnce settles the child's running turn with msg the first time
	// a wait has checked, before that wait blocks.
	settleOnce := func(msg string) {
		var once sync.Once
		waitChecked = func() {
			once.Do(func() {
				n := settledCount()
				gp.reply(msg)
				eventually(t, "the settle", func() bool { return settledCount() > n })
			})
		}
	}
	t.Cleanup(func() { waitChecked = nil })

	// A wait that missed the settle would block until its timeout and
	// find the turn only then.
	const timeout = 3 * time.Second
	settleOnce("first")
	start := time.Now()
	code, body := h.parentWait(gc.ID, timeout)
	var res TurnResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &res) != nil || res.Status != TurnDone || res.Message != "first" {
		t.Fatalf("the parent's wait = %d %s", code, body)
	}
	if took := time.Since(start); took > timeout/2 {
		t.Fatalf("the parent's wait answered after %v: it missed the settle", took)
	}
	var steered []string
	eventually(t, "steered child mail delivered alongside parent wait", func() bool {
		steered, _ = wp.steered()
		return len(steered) == 1
	})
	if steered[0] != "(child) first" {
		t.Fatalf("steered mail = %q, want %q", steered[0], "(child) first")
	}
	if childMails := got.forRecipient(w.ID); len(childMails) != 1 || childMails[0].env.Content != "first" {
		t.Fatalf("child mail = %+v", childMails)
	}

	if _, err := h.runner.Send(gc.ID, "again"); err != nil {
		t.Fatal(err)
	}
	gp.nextSent(t)
	settleOnce("second")
	start = time.Now()
	if res, err := h.runner.Wait(context.Background(), gc.ID, timeout); err != nil || res.Status != TurnDone || res.Message != "second" {
		t.Fatalf("the lead's wait = %+v, %v", res, err)
	}
	if took := time.Since(start); took > timeout/2 {
		t.Fatalf("the lead's wait answered after %v: it missed the settle", took)
	}
}

// TestRestartSettlesTheCutTurnBeforeTheNextStarts: a worker whose turn the
// daemon's exit cut off, with input waiting for its next turn (persisted
// child mail or a queued message), posts the cut turn as interrupted
// before the restart starts that next turn, which then stays open.
func TestRestartSettlesTheCutTurnBeforeTheNextStarts(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*Record)
		want string
	}{
		{name: "kept mail", set: func(rec *Record) { rec.Mail = []string{"(child) kept mail"} }, want: "kept mail"},
		{name: "queued message", set: func(rec *Record) { rec.Queued = []QueuedInput{{Text: "queued message"}} }, want: "queued message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, got := childHarness(t)
			w := h.spawnWorker("medium")
			h.backend.waitProc(t, 0).nextSent(t)
			eventually(t, "the turn open on the record", func() bool { return h.record(w.ID).TurnOpen })
			h.runner.Close()
			dir := wsdashboard.SessionDir(h.dir, w.ID)
			rec, err := readRecord(dir)
			if err != nil {
				t.Fatal(err)
			}
			tc.set(&rec)
			if err := writeRecord(dir, rec); err != nil {
				t.Fatal(err)
			}

			h.start()
			p := h.backend.waitProc(t, 1)
			if turn := p.nextSent(t); !strings.Contains(turn, tc.want) {
				t.Fatalf("the restart's turn = %q", turn)
			}
			eventually(t, "the interrupted mail", func() bool { return len(got.lead()) == 1 })
			if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || !strings.HasPrefix(rep.env.Content, "turn "+TurnInterrupted) {
				t.Fatalf("the cut turn's mail = %+v", rep)
			}
			h.runner.conv(w.ID).do(func() {})
			if !h.record(w.ID).TurnOpen || h.state(w.ID).Status != StatusRunning {
				t.Fatalf("the new turn is open: %+v", h.record(w.ID))
			}
			if reps := got.lead(); len(reps) != 1 {
				t.Fatalf("the new turn settled early: %+v", reps)
			}
			p.reply("next done")
			eventually(t, "the new turn's mail", func() bool { return len(got.lead()) == 2 })
			if rep := got.lead()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "next done" {
				t.Fatalf("the new turn's mail = %+v", rep)
			}
		})
	}
}

// TestParentWaitDoesNotRepeatAHandedReport: after a restart, Record.LastTurn
// carries only durable status (no stale message payload) for a settled child.
func TestParentWaitDoesNotRepeatAHandedReport(t *testing.T) {
	waitStatusOnly := func(h *harness, id string) TurnResult {
		t.Helper()
		code, body := h.parentWait(id, time.Until(wstestutil.WaitDeadline(t)))
		var res TurnResult
		if code != http.StatusOK || json.Unmarshal([]byte(body), &res) != nil {
			t.Fatalf("the wait = %d %s", code, body)
		}
		if strings.Contains(body, "child result") {
			t.Fatalf("the wait repeats stale payload across restart: %s", body)
		}
		return res
	}
	for _, mode := range []string{"steered", "next turn"} {
		t.Run(mode, func(t *testing.T) {
			h, got := childHarness(t)
			w, wp, _, gc, gp := workerWithChild(t, h)
			if mode == "next turn" {
				wp.reply("interim")
				eventually(t, "the worker idle and holding", func() bool {
					st := h.state(w.ID)
					return st.Status == StatusIdle && st.Holding
				})
			}
			gp.reply("child result")
			if mode == "steered" {
				var steered []string
				eventually(t, "the steered child mail", func() bool {
					steered, _ = wp.steered()
					return len(steered) == 1
				})
				wp.events <- Event{SteerAnswer: &SteerAnswer{}}
				wp.events <- Event{UserTaken: steered[0]}
			} else {
				if turn := wp.nextSent(t); !strings.Contains(turn, "(child) child result") {
					t.Fatalf("the child mail's turn = %q", turn)
				}
			}
			wp.reply("worker done")
			eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
			h.runner.Close()
			h.start()
			if res := waitStatusOnly(h, gc.ID); res.ID != gc.ID || res.Status != TurnDone || res.Message != "" {
				t.Fatalf("the wait after restart = %+v", res)
			}
			if childMails := got.forRecipient(w.ID); len(childMails) != 1 {
				t.Fatalf("restart duplicated child mail: %+v", childMails)
			}
		})
	}
}

// TestWaitAfterARestartAnswersASettledTurnAtOnce: a turn that settled
// before a daemon restart answers a wait after it at once from Record.LastTurn
// with its status alone and no stale payload.
func TestWaitAfterARestartAnswersASettledTurnAtOnce(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	gp.reply("child result")
	var steered []string
	eventually(t, "the steered child mail", func() bool {
		steered, _ = wp.steered()
		return len(steered) == 1
	})
	wp.events <- Event{SteerAnswer: &SteerAnswer{}}
	wp.events <- Event{UserTaken: steered[0]}
	wp.reply("worker done")
	eventually(t, "the worker's mail", func() bool { return len(got.lead()) == 1 })
	h.runner.Close()

	h.start()
	const timeout = 3 * time.Second
	start := time.Now()
	res, err := h.runner.Wait(context.Background(), w.ID, timeout)
	if err != nil || res.Status != TurnDone || res.Message != "" {
		t.Fatalf("the lead's wait after the restart = %+v, %v", res, err)
	}
	if took := time.Since(start); took > timeout/2 {
		t.Fatalf("the lead's wait answered after %v", took)
	}

	// The worker's next process holds a new token; its wait on the settled
	// child answers at once with durable status alone.
	if _, err := h.runner.Send(w.ID, "go on"); err != nil {
		t.Fatal(err)
	}
	wp2 := h.backend.waitProc(t, 2)
	wp2.nextSent(t)
	start = time.Now()
	code, body := h.parentWait(gc.ID, timeout)
	var child TurnResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &child) != nil || child.Status != TurnDone || child.Message != "" {
		t.Fatalf("the parent's wait after the restart = %d %s", code, body)
	}
	if took := time.Since(start); took > timeout/2 {
		t.Fatalf("the parent's wait answered after %v", took)
	}
}

// TestCancelledMessageLeavesNoChildOpen: a message a worker sent its child
// that the page cancelled before any turn took it does not keep the child
// open, so the worker's done turn is posted. Also verifies idle cancel notices
// and that normal idle child close emits no abnormal-exit notice.
func TestCancelledMessageLeavesNoChildOpen(t *testing.T) {
	t.Run("cancelled queued send while turn open", func(t *testing.T) {
		h, got := childHarness(t)
		w, wp, _, gc, gp := workerWithChild(t, h)
		// Send steers a running child immediately; hold its loop so cancel wins.
		g := newGate(t, func() {})
		go h.runner.conv(gc.ID).do(g.wait)
		g.awaitEntered(t)
		if _, err := h.runner.Send(gc.ID, "more"); err != nil {
			t.Fatal(err)
		}
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, gc.ID))
		held, err := wsinbox.Held(inbox)
		if err != nil || len(held) != 1 {
			t.Fatalf("the held message: %v %v", held, err)
		}
		if _, err := wsinbox.Cancel(inbox, held[0].Name); err != nil {
			t.Fatal(err)
		}
		h.runner.InboxChanged(gc.ID)
		g.release()
		wp.reply("interim")
		wstestutil.Wait(t, "the worker idle and holding", func() (bool, string) {
			st := h.state(w.ID)
			return st.Status == StatusIdle && st.Holding, "worker not yet idle and holding"
		})
		gp.reply("child result")
		// Child settles Turn 1 and posts child mail, then kick's voidCancelled
		// emits a SystemLabel cancellation notice for the voided send.
		wstestutil.Wait(t, "child mail and cancel notice", func() (bool, string) {
			return len(got.forRecipient(w.ID)) == 2, "child mail and cancel notice not yet posted"
		})
		h.runner.conv(gc.ID).do(func() {})
		wMails := got.forRecipient(w.ID)
		if wMails[0].env.From != "" || wMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+gc.ID || wMails[0].env.Content != "child result" {
			t.Fatalf("child mail = %+v", wMails[0])
		}
		if wMails[1].env.From != "" || wMails[1].env.ReplyTo != "" || wMails[1].env.Label != wsmailbox.SystemLabel || !strings.Contains(wMails[1].env.Content, "exited before normal settlement (cancelled)") {
			t.Fatalf("cancel notice = %+v", wMails[1])
		}
		if rec := h.record(gc.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("settled child record = %+v", rec)
		}
		turn := wp.nextSent(t)
		if !strings.Contains(turn, "(child) child result") {
			t.Fatalf("the child mail's turn = %q", turn)
		}
		wConv := h.runner.conv(w.ID)
		wKey := h.record(w.ID).WSKey
		wstestutil.Wait(t, "worker drained child mail and cancel notice", func() (bool, string) {
			return len(h.config.Mail.(*heldFakeMail).waiting(wKey)) == 0 && len(wConv.mailC) == 0, "mail or signal still pending"
		})
		wConv.do(func() {})
		steered, _ := wp.steered()
		switch {
		case strings.Contains(turn, "exited before normal settlement (cancelled)"):
			if len(steered) != 0 {
				t.Fatalf("unexpected steers after coalesced cancel notice: %q", steered)
			}
		case len(steered) == 1:
			if !strings.Contains(steered[0], "exited before normal settlement (cancelled)") {
				t.Fatalf("steered cancel notice = %q", steered[0])
			}
			wp.events <- Event{SteerAnswer: &SteerAnswer{}}
			wp.events <- Event{UserTaken: steered[0]}
		case len(steered) == 0:
			wp.reply("interim after child")
			follow := wp.nextSent(t)
			if !strings.Contains(follow, "exited before normal settlement (cancelled)") {
				t.Fatalf("follow-up turn = %q, want cancel notice", follow)
			}
		default:
			t.Fatalf("unexpected steers = %q", steered)
		}
		wp.reply("final")
		wstestutil.Wait(t, "the worker's mail", func() (bool, string) {
			return len(got.lead()) == 1, "worker lead mail not yet observed"
		})
		if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != "final" {
			t.Fatalf("the worker's mail = %+v", rep)
		}
		h.runner.conv(w.ID).do(func() {})
		if n := len(got.lead()); n != 1 {
			t.Fatalf("duplicate lead mail: %+v", got.lead())
		}
		if n := len(got.forRecipient(w.ID)); n != 2 {
			t.Fatalf("unexpected extra worker mail: %+v", got.forRecipient(w.ID))
		}
		requireNoProcSend(t, h, gc.ID, gp, "a cancelled message")
		// Normal close of a settled idle child emits no abnormal-exit notice.
		before := len(got.forRecipient(w.ID))
		childConv := h.runner.conv(gc.ID)
		if _, err := h.runner.CloseConversation(gc.ID); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "idle child closed", childConv.done)
		h.runner.conv(w.ID).do(func() {})
		if after := got.forRecipient(w.ID); len(after) != before {
			t.Fatalf("normal idle close posted unexpected notice: %+v", after[before:])
		}
	})

	t.Run("cancelled send on idle child sends SystemLabel notice", func(t *testing.T) {
		h, got := childHarness(t)
		w, wp, _, gc, gp := workerWithChild(t, h)
		gp.reply("first done")
		var steered []string
		eventually(t, "first child steer", func() bool {
			steered, _ = wp.steered()
			return len(steered) == 1
		})
		wp.events <- Event{SteerAnswer: &SteerAnswer{}}
		wp.events <- Event{UserTaken: steered[0]}
		eventually(t, "child settled idle", func() bool {
			return h.state(gc.ID).Status == StatusIdle && !h.record(gc.ID).TurnOpen
		})

		g := newGate(t, func() {})
		go h.runner.conv(gc.ID).do(g.wait)
		g.awaitEntered(t)
		if _, err := h.runner.Send(gc.ID, "cancelled work"); err != nil {
			t.Fatal(err)
		}
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, gc.ID))
		held, err := wsinbox.Held(inbox)
		if err != nil || len(held) != 1 {
			t.Fatalf("the held message: %v %v", held, err)
		}
		if _, err := wsinbox.Cancel(inbox, held[0].Name); err != nil {
			t.Fatal(err)
		}
		h.runner.InboxChanged(gc.ID)
		g.release()

		eventually(t, "cancel parent notice", func() bool { return len(got.forRecipient(w.ID)) == 2 })
		notice := got.forRecipient(w.ID)[1]
		if notice.env.From != "" || notice.env.ReplyTo != "" || notice.env.Label != wsmailbox.SystemLabel || !strings.Contains(notice.env.Content, "exited before normal settlement (cancelled)") {
			t.Fatalf("cancel notice = %+v", notice)
		}
		eventually(t, "parent steered cancel notice", func() bool {
			steered, _ = wp.steered()
			return len(steered) == 2
		})
		if !strings.Contains(steered[1], "exited before normal settlement (cancelled)") {
			t.Fatalf("steered cancel notice = %q", steered[1])
		}
		wp.events <- Event{SteerAnswer: &SteerAnswer{}}
		wp.events <- Event{UserTaken: steered[1]}
		wp.reply("final")
		eventually(t, "worker final mail", func() bool { return len(got.lead()) == 1 })
		if got.lead()[0].env.Content != "final" {
			t.Fatalf("lead mail = %+v", got.lead()[0])
		}
		requireNoProcSend(t, h, gc.ID, gp, "cancelled send on idle child")
	})
}

func TestRemovedLegacyTokenOpsReturnNotFound(t *testing.T) {
	h, _ := childHarness(t)
	w, _, _, gc, _ := workerWithChild(t, h)
	// The history handlers need their pi.* tools named.
	token := h.tokenWith(w.ID, "agent.spawn,pi.list,pi.transcript")
	for _, op := range []string{"spawn", "send", "stop", "wait"} {
		code, body := h.tokenCall(token, op, map[string]any{"id": gc.ID})
		if code != http.StatusNotFound || !strings.Contains(body, "unknown agent route") {
			t.Fatalf("token %s = %d %s, want 404 unknown agent route", op, code, body)
		}
	}
	if code, body := h.tokenCall(token, "list", nil); code != http.StatusOK {
		t.Fatalf("token list = %d %s, want 200", code, body)
	}
	if code, body := h.tokenCall(token, "transcript", map[string]any{"id": gc.ID}); code != http.StatusNotFound || !strings.Contains(body, "pi.transcript:") {
		t.Fatalf("token transcript = %d %s, want retained pi.transcript handler", code, body)
	}
}

// TestWorkerWithSiblingsHoldsInterimOnFirstChildReport verifies on a
// non-collection worker with sibling Child A and Child B that Turn 1 and
// Turn 2 interim completions while holding=true are suppressed (not buffered
// or posted) when a child delivers mail; only Turn 3 after all children
// settle is posted to the parent.
func TestWorkerWithSiblingsHoldsInterimOnFirstChildReport(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, nil)
	w, wp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
	childA, gpA := h.agentRunning(h.holderOf(w), AgentSpawnRequest{Prompt: "task A", Tier: "small", Authority: "read-only"})
	childB, gpB := h.agentRunning(h.holderOf(w), AgentSpawnRequest{Prompt: "task B", Tier: "small", Authority: "read-only"})

	// Turn 1 settles while Child A and Child B are both open -> holding=true, suppressed.
	wp.reply("waiting on A and B")
	eventually(t, "the worker idle with holding Turn 1", func() bool {
		st := h.state(w)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, w, "both sibling children open")

	// Child A finishes while Child B is still running: Turn 2 wakes with Child A's
	// mail, and Turn 1's interim result must NOT be posted.
	gpA.reply("child A done")
	turn2 := wp.nextSent(t)
	if !strings.Contains(turn2, "(child) child A done") {
		t.Fatalf("Turn 2 prompt = %q, want child A mail", turn2)
	}
	if childMails := got.forRecipient(w); len(childMails) != 1 || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+childA || childMails[0].env.Content != "child A done" {
		t.Fatalf("Child A mail = %+v", childMails)
	}
	eventually(t, "worker holding cleared on Turn 2", func() bool { return !h.state(w).Holding })
	requireNoLeadMail(t, h, got, w, "sibling Child B still open when Child A mails")

	// Turn 2 settles while Child B is still open -> holding=true, suppressed.
	wp.reply("after A, waiting on B")
	eventually(t, "the worker idle with holding Turn 2", func() bool {
		st := h.state(w)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, w, "Child B still open")

	// Child B is the sole remaining child: when it finishes and opens Turn 3,
	// Turn 2's interim remains suppressed; only Turn 3 ("final") is posted once to the lead.
	gpB.reply("child B done")
	turn3 := wp.nextSent(t)
	if !strings.Contains(turn3, "(child) child B done") {
		t.Fatalf("Turn 3 prompt = %q, want child B mail", turn3)
	}
	if childMails := got.forRecipient(w); len(childMails) != 2 || childMails[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+childB || childMails[1].env.Content != "child B done" {
		t.Fatalf("Child B mail = %+v", childMails)
	}
	eventually(t, "worker holding cleared on Turn 3", func() bool { return !h.state(w).Holding })
	requireNoLeadMail(t, h, got, w, "Turn 2 interim suppressed when Child B opened Turn 3")

	wp.reply("final")
	eventually(t, "worker final mail posted", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w || rep.env.Content != "final" {
		t.Fatalf("lead mail = %+v, want \"final\"", rep)
	}
}

// TestNonCollectionWorkerSupersedesInterimOnSingleChildReport verifies for a
// single-child non-collection worker that Turn 1 is suppressed while holding=true,
// the child's mail wakes Turn 2 and clears holding, and the parent receives
// only Turn 2 once.
func TestNonCollectionWorkerSupersedesInterimOnSingleChildReport(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, nil)
	w, wp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
	child, cp := h.agentRunning(h.holderOf(w), AgentSpawnRequest{Prompt: "sub task", Tier: "small", Authority: "read-only"})

	wp.reply("interim waiting on child")
	eventually(t, "worker Turn 1 idle and holding", func() bool {
		st := h.state(w)
		return st.Status == StatusIdle && st.Holding
	})
	requireNoLeadMail(t, h, got, w, "Turn 1 suppressed while child open")

	cp.reply("child done")
	turn2 := wp.nextSent(t)
	if !strings.Contains(turn2, "(child) child done") {
		t.Fatalf("Turn 2 prompt = %q, want child mail", turn2)
	}
	if childMails := got.forRecipient(w); len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child || childMails[0].env.Content != "child done" {
		t.Fatalf("child mail = %+v", childMails)
	}
	eventually(t, "worker holding cleared on Turn 2", func() bool { return !h.state(w).Holding })
	requireNoLeadMail(t, h, got, w, "Turn 1 interim suppressed when Turn 2 opened")

	wp.reply("final")
	eventually(t, "worker final mail posted", func() bool { return len(got.lead()) == 1 })
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w || rep.env.Content != "final" {
		t.Fatalf("lead mail = %+v, want final TurnDone", rep)
	}
	h.settledLoop(w)
	if rec := h.record(w); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("worker record = %+v", rec)
	}
}

const allowlistRefusal = "not in this worker's tool allowlist"

// tokenOpCases is every token route op with the tools that admit it, written
// out by hand so that a wrong production row cannot agree with itself.
// noDecode marks an op that reads no body.
var tokenOpCases = []struct {
	op       string
	accepted []string
	noDecode bool
}{
	{op: "agent.spawn", accepted: []string{"agent.spawn"}},
	{op: "agent.spawn_batch", accepted: []string{"agent.spawn_batch"}},
	{op: "agent.spawn_playbook", accepted: []string{"agent.spawn_playbook"}},
	{op: "agent.collection_release", accepted: []string{"agent.collection_release"}},
	{op: "agent.interrupt", accepted: []string{"agent.interrupt"}},
	{op: "agent.list", accepted: []string{"agent.list"}},
	{op: "agent.grant", accepted: []string{"agent.grant"}},
	{op: "agent.revoke", accepted: []string{"agent.revoke"}},
	{op: "agent.tiers", accepted: []string{"agent.tiers", "agent.spawn", "agent.spawn_batch"}},
	{op: "compact", accepted: []string{"compact"}},
	{op: "worktree.children", accepted: []string{"worktree.release", "worktree.acquire", "worktree.remove"}},
	{op: "worktree.released", accepted: []string{"worktree.release"}},
	{op: "list", accepted: []string{"pi.list"}, noDecode: true},
	{op: "transcript", accepted: []string{"pi.transcript"}},
}

// requireAdmitted posts a malformed body: an admitted call reaches the op's
// body decode (400), or its answer when it reads none, with no side effect.
func requireAdmitted(t *testing.T, h *harness, token, op string, noDecode bool) {
	t.Helper()
	want := http.StatusBadRequest
	if noDecode {
		want = http.StatusOK
	}
	if code, body := h.tokenPost("127.0.0.1:5555", token, op, []byte("{")); code != want {
		t.Fatalf("%s admitted = %d %s, want %d", op, code, body, want)
	}
}

func requireRefused(t *testing.T, code int, body, op string, accepted ...string) {
	t.Helper()
	if code != http.StatusForbidden || !strings.Contains(body, allowlistRefusal) || !strings.Contains(body, op) || strings.Contains(body, "unknown agent route") {
		t.Fatalf("%s = %d %s, want the 403 allowlist refusal", op, code, body)
	}
	for _, tool := range accepted {
		if !strings.Contains(body, tool) {
			t.Fatalf("%s refusal does not name %s: %s", op, tool, body)
		}
	}
}

// allowlistHolder is a running lead's child to rebind tokens for.
func allowlistHolder(t *testing.T) (*harness, string) {
	t.Helper()
	h, _ := agentHarness(t, nil)
	w, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
	return h, w
}

func stubPlaybookRender(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
	_, err := resolve("claude.small")
	return AgentPlaybook{Role: "leaf", Bind: func(string) string { return "Work." }}, err
}

func TestTokenAllowlistRefusesNoDelegateSpawns(t *testing.T) {
	h, _ := agentHarness(t, func(o *Options) {
		o.RenderAgentPlaybook = stubPlaybookRender
		o.Keys = webResearchKeys{o.Keys.(*fakeKeys)} // playbook spawns mint child keys
	})
	w, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{
		Prompt: "work", Tier: "medium", Authority: "workdir-write", SystemPrompt: PlaybookNoDelegatesMarker + "\nleaf",
	})
	spec := h.backend.waitProcStart(t, 0)
	allowed := strings.Split(spec.WSMCP.Env[EnvAllowedTools], ",")
	if slices.Contains(allowed, "agent.spawn") || slices.Contains(allowed, AgentSpawnBatchTool) || slices.Contains(allowed, AgentSpawnPlaybookTool) ||
		!slices.Contains(allowed, "agent.list") || !slices.Contains(allowed, "agent.interrupt") {
		t.Fatalf("no-delegate allowlist = %v", allowed)
	}
	token := h.token(0)
	plain := AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"}
	spawns := []struct {
		op   string
		body any
	}{
		{"agent.spawn", plain},
		{AgentSpawnBatchTool, AgentBatchRequest{Agents: []AgentBatchItem{{Spawn: &plain}}}},
		{AgentSpawnPlaybookTool, AgentPlaybookSpawnRequest{Playbook: "probe", Prompt: "child", Authority: "read-only"}},
	}
	for _, tc := range spawns {
		code, body := h.tokenCall(token, tc.op, tc.body)
		requireRefused(t, code, body, tc.op, tc.op)
	}
	if n, kids := h.backend.startCount(), h.runner.AgentList(h.holderOf(w)); n != 1 || len(kids) != 0 {
		t.Fatalf("refused spawns made %d starts and %d children", n, len(kids))
	}
	if code, body := h.tokenCall(token, "agent.list", nil); code != http.StatusOK || !strings.Contains(body, `"agents"`) {
		t.Fatalf("agent.list = %d %s", code, body)
	}
	if code, body := h.tokenCall(token, "agent.interrupt", map[string]any{"address": "id:nosuchagent"}); code != http.StatusNotFound || !strings.Contains(body, "is not an agent this session spawned") {
		t.Fatalf("agent.interrupt = %d %s", code, body)
	}

	// The same bodies start children once the tools are named.
	token = h.tokenWith(w, "agent.spawn,agent.spawn_batch,agent.spawn_playbook")
	for i, tc := range spawns {
		if code, body := h.tokenCall(token, tc.op, tc.body); code != http.StatusCreated {
			t.Fatalf("%s with its tool = %d %s", tc.op, code, body)
		}
		h.backend.waitProc(t, i+1).nextSent(t)
	}
	if kids := h.runner.AgentList(h.holderOf(w)); len(kids) != len(spawns) {
		t.Fatalf("allowed spawns made %d children", len(kids))
	}
}

func TestTokenAllowlistPerOp(t *testing.T) {
	var ops []string
	universe := slices.Clone(AgentWSTools)
	for _, tc := range tokenOpCases {
		ops = append(ops, tc.op)
		universe = append(universe, tc.accepted...)
	}
	slices.Sort(ops)
	if want := slices.Sorted(maps.Keys(tokenOpTools)); !slices.Equal(ops, want) {
		t.Fatalf("test rows %v, route rows %v: every op needs a row", ops, want)
	}
	slices.Sort(universe)
	universe = slices.Compact(universe)

	h, w := allowlistHolder(t)
	for _, tc := range tokenOpCases {
		t.Run(tc.op, func(t *testing.T) {
			h.t = t
			for _, tool := range tc.accepted {
				requireAdmitted(t, h, h.tokenWith(w, tool), tc.op, tc.noDecode)
			}
			others := slices.DeleteFunc(slices.Clone(universe), func(name string) bool { return slices.Contains(tc.accepted, name) })
			token := h.tokenWith(w, strings.Join(others, ","))
			for _, raw := range []string{"{}", "{"} {
				code, body := h.tokenPost("127.0.0.1:5555", token, tc.op, []byte(raw))
				requireRefused(t, code, body, tc.op, tc.accepted...)
			}
		})
	}
}

// No forwarder reads the tiers for agent.spawn_playbook.
func TestTokenAllowlistTiersRefusesPlaybookOnly(t *testing.T) {
	h, w := allowlistHolder(t)
	code, body := h.tokenCall(h.tokenWith(w, "agent.spawn_playbook"), "agent.tiers", nil)
	requireRefused(t, code, body, "agent.tiers")
}

func TestTokenAllowlistEmptyIsUnrestricted(t *testing.T) {
	h, w := allowlistHolder(t)
	for _, allowlist := range []string{"", ",", " , "} {
		token := h.tokenWith(w, allowlist)
		for _, tc := range tokenOpCases {
			requireAdmitted(t, h, token, tc.op, tc.noDecode)
		}
	}
}

func TestTokenAllowlistUnknownOpAndExactNames(t *testing.T) {
	h, w := allowlistHolder(t)
	for _, allowlist := range []string{"", "agent.list,agent.nosuch"} {
		if code, body := h.tokenCall(h.tokenWith(w, allowlist), "agent.nosuch", nil); code != http.StatusNotFound || !strings.Contains(body, "unknown agent route") {
			t.Fatalf("unknown op under %q = %d %s", allowlist, code, body)
		}
	}
	if code, body := h.tokenCall(h.tokenWith(w, " agent.list "), "agent.list", nil); code != http.StatusOK {
		t.Fatalf("a padded name = %d %s", code, body)
	}
	for _, allowlist := range []string{"agent.lis", "agent.list2", "Agent.List"} {
		code, body := h.tokenCall(h.tokenWith(w, allowlist), "agent.list", nil)
		requireRefused(t, code, body, "agent.list")
	}
}

func TestTokenAllowlistRefusalHasNoSideEffect(t *testing.T) {
	// none admits none of the ops below.
	const none = "agent.list"
	refused := func(t *testing.T, h *harness, holder, op string, body any) {
		t.Helper()
		code, out := h.tokenCall(h.tokenWith(holder, none), op, body)
		requireRefused(t, code, out, op)
	}
	allowed := func(t *testing.T, h *harness, holder, op string, body any) string {
		t.Helper()
		code, out := h.tokenCall(h.tokenWith(holder, op), op, body)
		if code != http.StatusOK {
			t.Fatalf("%s with its tool = %d %s", op, code, out)
		}
		return out
	}

	t.Run("agent.interrupt", func(t *testing.T) {
		h, w := allowlistHolder(t)
		child, p := h.agentRunning(h.holderOf(w), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
		body := map[string]any{"address": AgentAddress(child)}
		refused(t, h, w, "agent.interrupt", body)
		h.runner.conv(child).do(func() {})
		if n := procInterrupts(p); n != 0 {
			t.Fatalf("a refused interrupt interrupted %d turns", n)
		}
		allowed(t, h, w, "agent.interrupt", body)
		eventually(t, "the turn interrupted", func() bool { return procInterrupts(p) == 1 })
	})

	t.Run("agent.grant and agent.revoke", func(t *testing.T) {
		h, w := allowlistHolder(t)
		child, _ := h.agentRunning(h.holderOf(w), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
		grants := func() capabilityGrants {
			return h.runner.grantsOf(child, wsdashboard.SessionDir(h.dir, child))
		}
		grant := AgentGrantRequest{Address: AgentAddress(child), ExtraCommands: []string{"make"}}
		refused(t, h, w, "agent.grant", grant)
		if g := grants(); len(g.Active) != 0 || g.NextID != 0 {
			t.Fatalf("a refused grant wrote %+v", g)
		}
		allowed(t, h, w, "agent.grant", grant)
		g := grants()
		if len(g.Active) != 1 {
			t.Fatalf("the grant wrote %+v", g)
		}
		revoke := AgentRevokeRequest{Address: AgentAddress(child), GrantID: g.Active[0].ID}
		refused(t, h, w, "agent.revoke", revoke)
		if g := grants(); len(g.Active) != 1 {
			t.Fatalf("a refused revoke left %+v", g)
		}
		allowed(t, h, w, "agent.revoke", revoke)
		if g := grants(); len(g.Active) != 0 {
			t.Fatalf("the revoke left %+v", g)
		}
	})

	t.Run("agent.collection_release", func(t *testing.T) {
		h, w := allowlistHolder(t)
		n := h.backend.startCount()
		out, err := h.runner.AgentSpawnBatch(h.holderOf(w), AgentBatchRequest{Collect: true, Agents: []AgentBatchItem{collectionItem("alpha")}}, nil)
		if err != nil || out.Collection == nil {
			t.Fatalf("batch = %+v, %v", out, err)
		}
		h.backend.waitProc(t, n).nextSent(t)
		id := out.Collection.ID
		held := func() bool { return strings.Contains(h.runner.CollectionRestoreState(w), id) }
		if !held() {
			t.Fatal("the collection is not held before the release")
		}
		body := map[string]any{"id": id}
		refused(t, h, w, "agent.collection_release", body)
		if !held() {
			t.Fatal("a refused release dropped the collection")
		}
		allowed(t, h, w, "agent.collection_release", body)
		if held() {
			t.Fatal("the release kept the collection")
		}
	})

	t.Run("compact", func(t *testing.T) {
		h, _ := agentHarness(t, nil)
		// The fake claude backend compacts only through ws-managed rotation.
		resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionWorkerMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		w, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
		c := h.runner.conv(w)
		pending := func() (queued bool) {
			c.do(func() { queued = c.compactPending != nil || c.compacting || c.compactCommand })
			return queued
		}
		body := map[string]any{}
		refused(t, h, w, "compact", body)
		if pending() {
			t.Fatal("a refused compact queued a compaction")
		}
		var res CompactResult
		if out := allowed(t, h, w, "compact", body); json.Unmarshal([]byte(out), &res) != nil || res.Status != "queued" || !pending() {
			t.Fatalf("compact = %s", out)
		}
	})

	t.Run("worktree.released", func(t *testing.T) {
		h, clk, wt, _ := releaseHarness(t)
		lead := h.leadCaller()
		victim, vp := h.agentRunning(lead, AgentSpawnRequest{Prompt: "running", Tier: "medium", Authority: "workdir-write", Worktree: wt})
		w, wp := h.agentRunning(lead, AgentSpawnRequest{Prompt: "worker", Tier: "medium", Authority: "workdir-write"})
		at := releaseAfterBindings(t, clk, wt)
		body := map[string]any{"worktree": wt, "released_at": at.Format(time.RFC3339Nano)}
		refused(t, h, w, "worktree.released", body)
		c := h.runner.conv(victim)
		c.do(func() {})
		if c.released() != "" || h.state(victim).Status == StatusClosed || h.runner.knownCheckoutRelease(canonicalWorktreePath(wt)).ok {
			t.Fatal("a refused notice ended the binding")
		}
		code, out := h.tokenCall(h.tokenWith(w, "worktree.release"), "worktree.released", body)
		if code != http.StatusOK || h.state(victim).Status != StatusClosed {
			t.Fatalf("the notice with its tool = %d %s", code, out)
		}
		vp.reply("done")
		wp.reply("done")
	})
}

func TestTokenAllowlistWorktreeChildrenClose(t *testing.T) {
	for _, tc := range []struct {
		name, allowlist string
		closes          bool
	}{
		{name: "acquire only", allowlist: "worktree.acquire"},
		{name: "remove only", allowlist: "worktree.remove"},
		{name: "release", allowlist: "worktree.release", closes: true},
		{name: "empty", allowlist: "", closes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, parent, child, p := releaseIdleFixture(t, nil)
			token := h.tokenWith(parent, tc.allowlist)
			code, body := h.tokenCall(token, "worktree.children", map[string]any{"worktree": h.root})
			if code != http.StatusOK || !strings.Contains(body, AgentAddress(child)) {
				t.Fatalf("read = %d %s", code, body)
			}
			code, body = h.tokenCall(token, "worktree.children", map[string]any{"worktree": h.root, "close_owned_idle": true})
			if tc.closes {
				if code != http.StatusOK || h.record(child).ClosedAt == "" || !p.isClosed() {
					t.Fatalf("close = %d %s", code, body)
				}
				return
			}
			requireRefused(t, code, body, "worktree.children close_owned_idle", "worktree.release")
			if h.record(child).ClosedAt != "" || p.isClosed() {
				t.Fatal("a refused close closed the idle child")
			}
		})
	}
}

// tokenVerdicts posts a malformed body to every token op, so no op acts, and
// reports which ones the allowlist check admits.
func tokenVerdicts(t *testing.T, r *Runner, token string) map[string]bool {
	t.Helper()
	h := &harness{t: t, runner: r}
	admitted := map[string]bool{}
	for _, tc := range tokenOpCases {
		code, body := h.tokenPost("127.0.0.1:5555", token, tc.op, []byte("{"))
		if code == http.StatusForbidden {
			requireRefused(t, code, body, tc.op, tc.accepted...)
			continue
		}
		requireAdmitted(t, h, token, tc.op, tc.noDecode)
		admitted[tc.op] = true
	}
	return admitted
}

// A worker keeps its association and its allowlist over a daemon restart, and
// gets a new token: the next daemon answers every op as the last one did, and
// refuses the old token and the association. Only a record that never saved
// an allowlist leaves its holder unrestricted.
func TestTokenAllowlistSurvivesDaemonRestart(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			saved := h.record(id)
			association, allowlist := saved.Capability, saved.MCPEnv[EnvAllowedTools]
			token := boundCapability(h.runner, id)
			if token == "" || association == "" || association == token || saved.MCPEnv[EnvPiToken] != association || allowlist == "" {
				t.Fatalf("start bound token=%v, record saved association=%v live=%v same in mcp_env=%v allowlist=%q",
					token != "", association != "", association == token, saved.MCPEnv[EnvPiToken] == association, allowlist)
			}
			restart := func() string {
				t.Helper()
				last := token
				h.runner.Close()
				h.holders.restart()
				h.startAt("http://127.0.0.1:1")
				wait(t, "holder scan after restart", h.runner.rejoined)
				waitRejoinedReplayFinished(t, h, id, "the rejoined worker's replay")
				if rec := h.record(id); rec.HolderID != holder || rec.Capability != association {
					t.Fatalf("rejoin kept holder=%v association=%v", rec.HolderID == holder, rec.Capability == association)
				}
				token = boundCapability(h.runner, id)
				if token == last || token == association {
					t.Fatalf("rejoin bound the old token=%v the association=%v, want a new token", token == last, token == association)
				}
				for name, stale := range map[string]string{"old token": last, "association": association} {
					if _, _, err := h.runner.tokenHolder(stale); err == nil {
						t.Fatalf("the rejoined runner accepts the %s", name)
					}
				}
				_, bound, err := h.runner.tokenHolder(token)
				if err != nil {
					t.Fatal(err)
				}
				return bound
			}

			before := tokenVerdicts(t, h.runner, token)
			if !before["agent.list"] || before["list"] {
				t.Fatalf("launch allowlist admits %v, want agent.list and not list", before)
			}
			if bound := restart(); bound != allowlist {
				t.Fatalf("restored allowlist = %q, want %q", bound, allowlist)
			}
			if after := tokenVerdicts(t, h.runner, token); !maps.Equal(after, before) {
				t.Fatalf("restored token admits %v, want %v", after, before)
			}

			c := h.runner.conv(id)
			c.do(func() { c.update(func(rec *Record) { rec.MCPEnv = nil }) })
			if bound := restart(); bound != "" {
				t.Fatalf("allowlist of a record without one = %q", bound)
			}
			if after := tokenVerdicts(t, h.runner, token); len(after) != len(tokenOpCases) {
				t.Fatalf("record without an allowlist admits %v, want every op", after)
			}
		})
	}
}

// A holder restored from a record keeps the allowlist its mcp_env persisted.
func TestTokenAllowlistRestoredHolder(t *testing.T) {
	h, w := allowlistHolder(t)
	restore := func(t *testing.T, association string, mcpEnv map[string]string) string {
		t.Helper()
		stored := map[string]any{"reply_id": w, "capability_secret": association}
		if mcpEnv != nil {
			stored["mcp_env"] = mcpEnv
		}
		raw, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		var rec Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.ReplyID != w || rec.Capability != association || len(rec.MCPEnv) != len(mcpEnv) {
			t.Fatal("the persisted field names no longer decode")
		}
		token, endpoint := h.runner.restoreToken(rec)
		if token == "" || token == association || endpoint != h.endpoint {
			t.Fatalf("restore issued token=%v association=%v endpoint=%q", token != "", token == association, endpoint)
		}
		if code, _ := h.tokenCall(association, "agent.list", nil); code != http.StatusUnauthorized {
			t.Fatalf("the recorded association authenticates: %d", code)
		}
		return token
	}

	t.Run("recorded allowlist", func(t *testing.T) {
		h.t = t
		token := restore(t, "dummy-restored-recorded", map[string]string{EnvAllowedTools: strings.Join(AgentWSTools, ",")})
		for _, op := range []string{"agent.list", "agent.tiers"} {
			if code, body := h.tokenCall(token, op, nil); code != http.StatusOK {
				t.Fatalf("%s = %d %s", op, code, body)
			}
		}
		if code, body := h.tokenCall(token, "worktree.children", map[string]any{"worktree": h.root}); code != http.StatusOK {
			t.Fatalf("worktree.children = %d %s", code, body)
		}
		code, body := h.tokenCall(token, "list", nil)
		requireRefused(t, code, body, "list", "pi.list")
	})

	for name, mcpEnv := range map[string]map[string]string{
		"no mcp_env":         nil,
		"no allowlist entry": {"WS_MCP_OTHER": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			h.t = t
			token := restore(t, "dummy-restored-"+strings.ReplaceAll(name, " ", "-"), mcpEnv)
			for _, tc := range tokenOpCases {
				requireAdmitted(t, h, token, tc.op, tc.noDecode)
			}
		})
	}
}

func TestTokenAllowlistKeepsAuthorityCaps(t *testing.T) {
	h, _ := agentHarness(t, nil)
	w, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	token := h.tokenWith(w, "agent.spawn")
	for _, tc := range []struct {
		req  AgentSpawnRequest
		want string
	}{
		{AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "workdir-write"}, "is above this session's own level"},
		{AgentSpawnRequest{Prompt: "child", Tier: "claude.large", Authority: "read-only"}, "is above this conversation's own tier"},
	} {
		code, body := h.tokenCall(token, "agent.spawn", tc.req)
		if code != http.StatusForbidden || !strings.Contains(body, tc.want) || strings.Contains(body, allowlistRefusal) {
			t.Fatalf("capped spawn = %d %s, want %q", code, body, tc.want)
		}
	}
	if n, kids := h.backend.startCount(), h.runner.AgentList(h.holderOf(w)); n != 1 || len(kids) != 0 {
		t.Fatalf("capped spawns made %d starts and %d children", n, len(kids))
	}
}

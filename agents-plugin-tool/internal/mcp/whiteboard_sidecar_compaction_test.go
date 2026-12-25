package mcp

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// tokenlessExecutorServer mirrors the daemon proxy for a tokenless worker
// (it reassigns Agents only then), keeping the real runner for compact.
func tokenlessExecutorServer(t *testing.T, f *executeRecovery, w *executeWorker) *Server {
	t.Helper()
	env := w.spec.WSMCP.Env
	if strings.TrimSpace(env[wsagent.EnvPiToken]) != "" {
		t.Fatal("fixture executor unexpectedly holds a token")
	}
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: "claude", BoardOwner: true, Boards: f.boards,
		Conversation: w.id, Env: append(os.Environ(), EnvFromMap(env)...),
		Agents: f.host.Runner, RecordReader: f.owner, CallerBinding: f.host.Runner,
	})
	t.Cleanup(s.Close)
	if s.workerForwards() {
		t.Fatal("tokenless executor server forwards instead of using the runner")
	}
	if _, ok := s.agents.(*wsagent.Runner); !ok {
		t.Fatalf("agents %T is not the actual runner", s.agents)
	}
	return s
}

// checkSidecarRestrictedList asserts the executor's wire catalog keeps the
// restricted tool families out; only compact joined the original surface.
func checkSidecarRestrictedList(t *testing.T, surface string, names map[string]bool) {
	t.Helper()
	for _, name := range []string{"convention.read", "whiteboard.read_referenced", "whiteboard.load", "whiteboard.execute", "do", "doc", "call"} {
		if names[name] {
			t.Errorf("%s admitted restricted tool %s: %v", surface, name, names)
		}
	}
	for name := range names {
		for _, prefix := range []string{"fs.", "todo.", "note.", "config.", "exec.", "git.", "agent.", "mailbox."} {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("%s admitted restricted tool %s: %v", surface, name, names)
			}
		}
	}
}

func scCompactText(t *testing.T, s *Server, args map[string]any, wantErr bool) string {
	t.Helper()
	return mcpResearchText(t, executeRPC(context.Background(), s, "compact", args), wantErr)
}

func scPending(t *testing.T, f *executeRecovery, w *executeWorker) *wsagent.PendingCompaction {
	t.Helper()
	rec, ok := f.host.RecordByReplyID(w.id)
	if !ok {
		t.Fatal("executor record missing")
	}
	return rec.PendingCompaction
}

// scCompactDenialText returns a compact refusal whether dispatch denied
// it as a JSONRPC error (sessionToolAccess) or the handler refused it as
// a tool error.
func scCompactDenialText(t *testing.T, s *Server, args map[string]any) string {
	t.Helper()
	resp := executeRPC(context.Background(), s, "compact", args)
	if resp.Error != nil {
		return resp.Error.Message
	}
	return mcpResearchText(t, resp, true)
}

func scDenied(t *testing.T, f *executeRecovery, w *executeWorker, s *Server, args map[string]any, want string) {
	t.Helper()
	text := scCompactDenialText(t, s, args)
	if !strings.Contains(text, want) {
		t.Fatalf("compact %v refusal = %q, want %q", args, text, want)
	}
	if pending := scPending(t, f, w); pending != nil {
		t.Fatalf("denied compact %v left pending %+v", args, pending)
	}
}

// scExpectCompactDiscovery checks compact visibility on the wire list, the
// boardDiscovery snapshot behind the cached catalog, and that catalog.
func scExpectCompactDiscovery(t *testing.T, w *executeWorker, want bool, when string) {
	t.Helper()
	entry, found := w.Server.lookupSession(w.key)
	if !found {
		t.Fatalf("%s: executor session missing", when)
	}
	if got := w.Server.boardDiscoveryFor(w.key, entry).visible("compact"); got != want {
		t.Fatalf("%s: boardDiscovery visible(compact)=%v, want %v", when, got, want)
	}
	if got := sidecarListed(t, w.Server)["compact"]; got != want {
		t.Fatalf("%s: wire compact listed=%v, want %v", when, got, want)
	}
	listed := false
	for name := range discoveryToolNames(w.Server.codeModeDiscoveryTools(w.key, entry, found)) {
		if w.Server.connectionDescriptor().aliases.canonical(name) == "compact" {
			listed = true
		}
	}
	if listed != want {
		t.Fatalf("%s: catalog compact listed=%v, want %v", when, listed, want)
	}
}

// awaitSidecarRotation consumes the replacement process start the real
// runner launches for a ws-managed rotation and swaps the worker onto it.
func awaitSidecarRotation(t *testing.T, f *executeRecovery, w *executeWorker, continuation bool) mcpResearchStart {
	t.Helper()
	start, arrived := wstestutil.WaitSignalOr(t, "executor rotation start", make(chan struct{}), f.backend.started)
	if !arrived {
		t.Fatal("rotation did not start a replacement process")
	}
	if continuation {
		wstestutil.WaitSignal(t, "rotation continuation", start.proc.inputSent)
	}
	w.mcpResearchStart = start
	w.Server = tokenlessExecutorServer(t, f, w)
	return start
}

// scWaitNoResumeIdle is the causal barrier for a resume=false rotation.
// The replacement process starts before the rotation publishes its
// completed checkpoint (wsagent rotateExternalSession), so an idle record
// with PendingCompaction still nil is pre-publication, not settled: only
// the retained completed resume=false checkpoint proves the rotation
// finished without reopening the settled dispatch.
func scWaitNoResumeIdle(t *testing.T, f *executeRecovery, w *executeWorker) wsagent.Record {
	t.Helper()
	var rec wsagent.Record
	wstestutil.Wait(t, "executor idle with retained checkpoint after no-resume rotation", func() (bool, string) {
		var ok bool
		rec, ok = f.host.RecordByReplyID(w.id)
		pc := rec.PendingCompaction
		settled := pc != nil && pc.Stage == "completed" && !pc.Resume
		return ok && !rec.TurnOpen && rec.BoardSidecarRequest == "" && settled, "rotation checkpoint not yet published"
	})
	return rec
}

// scWaitResumedIdle is the causal barrier for a resumed rotation. The
// completed checkpoint is the pre-delivery state, not a settled one: it
// may be observable while the continuation sent to the replacement
// process is still busy. Phase 1 therefore holds the continuation
// unanswered until its consumption is published (PendingCompaction
// cleared) with its turn open; reply then ends that turn, and phase 2
// waits for the turn to close with the checkpoint still consumed.
func scWaitResumedIdle(t *testing.T, f *executeRecovery, w *executeWorker, reply func()) wsagent.Record {
	t.Helper()
	var rec wsagent.Record
	wstestutil.Wait(t, "resumed continuation consumes checkpoint", func() (bool, string) {
		var ok bool
		rec, ok = f.host.RecordByReplyID(w.id)
		return ok && rec.PendingCompaction == nil && rec.TurnOpen, "continuation not yet consuming its checkpoint"
	})
	reply()
	wstestutil.Wait(t, "executor idle after resumed continuation", func() (bool, string) {
		var ok bool
		rec, ok = f.host.RecordByReplyID(w.id)
		return ok && !rec.TurnOpen && rec.BoardSidecarRequest == "" && rec.PendingCompaction == nil, "resumed continuation still running"
	})
	return rec
}

// scNextDispatch waits for the follow-up dispatch prompt on the current
// process and adopts its request id from the durable binding. After a
// no-resume rotation the prompt arrives prefixed by the retained
// checkpoint restore, so the first-line parse in latestRequest cannot be
// used; the bound record carries the authentic request id.
func scNextDispatch(t *testing.T, f *executeRecovery, w *executeWorker) {
	t.Helper()
	wstestutil.WaitSignal(t, "same executor receives follow-up", w.proc.inputSent)
	rec := f.bound(t, w)
	if rec.BoardSidecarRequest == "" || rec.BoardSidecarRequest == w.request {
		t.Fatalf("bound record lost the fresh dispatch: %q", rec.BoardSidecarRequest)
	}
	inputs := w.proc.sent()
	if !strings.Contains(inputs[len(inputs)-1], "request_id "+rec.BoardSidecarRequest+"\n") {
		t.Fatalf("follow-up prompt lost its request id: %.400s", inputs[len(inputs)-1])
	}
	w.request = rec.BoardSidecarRequest
}

// The public persistent executor discovers compact, queues it through the
// real runner after its whiteboard.update writes committed, and the
// dispatch completes cleanly on the rotated session's continuation turn
// with the writes intact. Foreign, forged, revoked, dead-lead and
// missing-marker callers are denied before any queueing.
func TestWhiteboardSidecarCompactionQueuedAfterUpdateSurvivesRotation(t *testing.T) {
	f := newExecuteRecovery(t)
	setExecutePromptBase(f, promptTestBaseA)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.Server = tokenlessExecutorServer(t, f, w)
	leadID := wsmailbox.ReplyID(f.key)

	names := sidecarListed(t, w.Server)
	if !names["compact"] || !names["whiteboard.update"] || !names["whiteboard.query"] || !names["playbook.read"] || !names[whiteboardExploreTool] {
		t.Fatalf("executor discovery lost its surface: %v", names)
	}
	checkSidecarRestrictedList(t, "public executor", names)
	if !w.Server.publicExecutorConnection() {
		t.Fatal("resident executor not classified as public executor connection")
	}

	// Committed writes first: compaction is the final tool call of the
	// dispatch, after whiteboard.update.
	mcpResearchText(t, w.update("plan", executeCommands), false)
	revision := f.boards.Revision(f.root, f.key)
	if revision == 0 {
		t.Fatal("whiteboard.update committed nothing")
	}
	if _, ok := w.Server.sessions.readState(w.key, partAgenda); !ok {
		t.Fatal("executor agenda state missing")
	}

	// Foreign targets and keys, and the hidden agenda write, are denied at
	// dispatch and in the handler before the runner is touched.
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"session_key": w.key, "target": f.key}, "target must be this session"},
		{map[string]any{"session_key": w.key, "target": "id:" + leadID}, "target must be this session"},
		{map[string]any{"session_key": w.key, "target": "id:" + w.id}, "target must be this session"},
		{map[string]any{"target": f.key}, "target must be this session"},
		{map[string]any{"session_key": f.key}, "target must be this session"},
		{map[string]any{"session_key": f.key, "target": f.key}, "target must be this session"},
		{map[string]any{"session_key": "no-such-session-key"}, "target must be this session"},
		{map[string]any{"session_key": w.key, "agenda_updates": map[string]any{"saved_note": map[string]any{"value": "x"}}}, "may not update agenda"},
		{map[string]any{"agenda_updates": map[string]any{"saved_note": map[string]any{"value": "x"}}}, "may not update agenda"},
	} {
		scDenied(t, f, w, w.Server, tc.args, tc.want)
	}
	if rec, ok := w.Server.sessions.readState(w.key, partAgenda); ok {
		if _, saved := rec.Agenda["saved_note"]; saved {
			t.Fatal("denied agenda_updates wrote executor agenda")
		}
	}

	// Forged connections: a lead conversation wielding the executor key is
	// denied at dispatch (never queued), and an executor conversation
	// bound to the lead key fails closed the same way.
	forged := f.connect(t, leadID, map[string]string{wsagent.EnvAgentSessionKey: w.key}, false)
	text := scCompactDenialText(t, forged, map[string]any{"session_key": w.key, "target": w.key})
	if !strings.Contains(text, "unavailable") {
		t.Fatalf("forged lead-conversation compact = %q, want unavailable", text)
	}
	if pending := scPending(t, f, w); pending != nil {
		t.Fatalf("forged compact queued %+v", pending)
	}
	forged = f.connect(t, w.id, map[string]string{wsagent.EnvAgentSessionKey: f.key}, false)
	scDenied(t, f, w, forged, map[string]any{}, "unavailable")

	// Missing board marker: the resident record still classifies this
	// authenticated connection as the public executor, so the denial is
	// fail-closed rather than demotion to an unrestricted caller. The
	// fixture marker is cleared and restored exactly as the transcript
	// binding tests do.
	policy, marker, markerNull := sidecarSQLState(t, w.Server.sessions, w.key)
	if policy != f.key || markerNull || len(marker) == 0 {
		t.Fatalf("precondition sidecar marker policy=%q marker=%s null=%v", policy, marker, markerNull)
	}
	sessionTestExec(t, w.Server.sessions, w.key, `UPDATE sessions SET board_sidecar = NULL WHERE key = ?`, w.key)
	if !w.Server.publicExecutorConnection() {
		t.Fatal("missing marker demoted the resident executor connection")
	}
	scDenied(t, f, w, w.Server, map[string]any{"session_key": w.key}, "unavailable")
	scExpectCompactDiscovery(t, w, false, "missing marker")
	sessionTestExec(t, w.Server.sessions, w.key, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, marker, w.key)
	scExpectCompactDiscovery(t, w, true, "restored marker")

	// Revoked binding: rebind the lead's sidecar key elsewhere, then back.
	if err := f.host.BindBoardSidecar(f.key, w.key, "replacement-child-key"); err != nil {
		t.Fatal(err)
	}
	scDenied(t, f, w, w.Server, map[string]any{"session_key": w.key}, "unavailable")
	scExpectCompactDiscovery(t, w, false, "revoked binding")
	// Restore the matching digest too, so the next dispatch reuses this executor.
	if err := f.host.BindBoardSidecarPrompt(f.key, "replacement-child-key", w.key, promptTestBaseA); err != nil {
		t.Fatal(err)
	}
	scExpectCompactDiscovery(t, w, true, "restored binding")

	// Dead lead: a closed lead record fails the live binding proof.
	leadRec, ok := f.host.RecordByReplyID(leadID)
	if !ok || leadRec.BoardSidecarKey != w.key || leadRec.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w.key) {
		t.Fatalf("precondition lead binding: %+v ok=%v", leadRec, ok)
	}
	f.owner.mu.Lock()
	f.owner.lead = leadRec
	f.owner.lead.ClosedAt = "closed"
	f.owner.mu.Unlock()
	scDenied(t, f, w, w.Server, map[string]any{"session_key": w.key}, "unavailable")
	scExpectCompactDiscovery(t, w, false, "dead lead")
	f.owner.mu.Lock()
	f.owner.lead.ClosedAt = ""
	f.owner.mu.Unlock()
	scExpectCompactDiscovery(t, w, true, "revived lead")

	// Own key, own target and a hint queue through the real runner.
	const hint = "preserve verbatim quotes from the plan dispatch"
	text = scCompactText(t, w.Server, map[string]any{"session_key": w.key, "target": w.key, "hint": hint}, false)
	if !strings.Contains(text, "queued") {
		t.Fatalf("own compact = %q, want queued", text)
	}
	pending := scPending(t, f, w)
	if pending == nil || pending.Stage != "queued" || pending.Hint != hint || !pending.Resume {
		t.Fatalf("runner pending = %+v, want queued hinted resume", pending)
	}

	// The natural turn end settles through rotation: the replacement
	// session receives the worker checkpoint, hint and continuation, and
	// finishing that turn completes the dispatch with its writes intact.
	w.proc.reply(`{"plan":"done"}`)
	start := awaitSidecarRotation(t, f, w, true)
	continuation := start.proc.sent()[0]
	for _, want := range []string{"<compaction-checkpoint", hint, "Continue the work that was pending.", "report to your lead", "Keep using this same key."} {
		if !strings.Contains(continuation, want) {
			t.Errorf("rotation continuation lost %q:\n%.600s", want, continuation)
		}
	}
	for _, banned := range []string{"workflow_state", "agenda.clear"} {
		if strings.Contains(continuation, banned) {
			t.Errorf("worker rotation continuation retained lead-only %q", banned)
		}
	}
	start.proc.reply(`{"plan":"done"}`)
	got := executeResult(t, call.await(t), false)
	if got.Status != "completed" || got.RequestID != w.request || !strings.Contains(got.Report, "done") {
		t.Fatalf("dispatch after rotation = %+v", got)
	}
	if ids := got.Results["plan"].IDs; len(ids) != 1 || ids[0] != 41 {
		t.Fatalf("committed plan ids after rotation = %v, want [41]", ids)
	}
	if f.boards.Revision(f.root, f.key) != revision {
		t.Fatal("rotation changed the committed board revision")
	}
	f.bound(t, w)
	f.awaitSettlement(t, w)

	// Default arguments with an explicit resume=false: no session key,
	// target or hint. The dispatch settles at its natural end and the
	// rotation runs at idle without reopening it.
	call = f.execute(t, context.Background(), executeArgs())
	scNextDispatch(t, f, w)
	text = scCompactText(t, w.Server, map[string]any{"resume": false}, false)
	if !strings.Contains(text, "queued") {
		t.Fatalf("default-argument compact = %q, want queued", text)
	}
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatalf("resume=false dispatch = %+v, want noop settlement", got)
	}
	start = awaitSidecarRotation(t, f, w, false)
	rec := scWaitNoResumeIdle(t, f, w)
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != "completed" || rec.PendingCompaction.Resume {
		t.Fatalf("resume=false rotation pending = %+v, want retained completed resume=false at idle", rec.PendingCompaction)
	}
	if sent := start.proc.sent(); len(sent) != 0 {
		t.Fatalf("resume=false rotation reopened the settled dispatch: %q", sent)
	}
	f.bound(t, w)

	// The rotated executor serves the next dispatch cleanly.
	call = f.execute(t, context.Background(), executeArgs())
	scNextDispatch(t, f, w)
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatalf("post-rotation dispatch = %+v", got)
	}
	f.awaitSettlement(t, w)
}

func pushSidecarUsage(t *testing.T, w *executeWorker, tokens, window int64) {
	t.Helper()
	w.proc.events <- wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus,
		Context: &wslive.UsageContext{Tokens: &tokens, Window: window}}}
}

// A natural turn end above the hard point settles the dispatch report
// first and rotates at idle with resume=false (worker branch): the
// settled dispatch is never reopened on the replacement session.
func TestWhiteboardSidecarCompactionNaturalHardSettlesAtIdle(t *testing.T) {
	f := newExecuteRecovery(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.Server = tokenlessExecutorServer(t, f, w)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	revision := f.boards.Revision(f.root, f.key)

	// Lead hard point is 80%|300k; 310k of 1M crosses it mid-turn.
	pushSidecarUsage(t, w, 310_000, 1_000_000)
	w.proc.reply(`{"plan":"done"}`)
	got := executeResult(t, call.await(t), false)
	if got.Status != "completed" || got.RequestID != w.request {
		t.Fatalf("natural-hard dispatch = %+v, want clean settlement", got)
	}
	if ids := got.Results["plan"].IDs; len(ids) != 1 || ids[0] != 41 {
		t.Fatalf("natural-hard plan ids = %v, want [41]", ids)
	}
	if f.boards.Revision(f.root, f.key) != revision {
		t.Fatal("natural-hard rotation changed committed writes")
	}

	start := awaitSidecarRotation(t, f, w, false)
	rec := scWaitNoResumeIdle(t, f, w)
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != "completed" || rec.PendingCompaction.Resume {
		t.Fatalf("natural-hard pending = %+v, want retained completed resume=false worker branch", rec.PendingCompaction)
	}
	if sent := start.proc.sent(); len(sent) != 0 {
		t.Fatalf("natural-hard rotation reopened the settled dispatch: %q", sent)
	}
	f.bound(t, w)

	call = f.execute(t, context.Background(), executeArgs())
	scNextDispatch(t, f, w)
	w.readBoard(t)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatalf("post-hard-rotation dispatch = %+v", got)
	}
	f.awaitSettlement(t, w)
}

// Between dispatches, an advisory crossing stages the standalone idle
// nudge with the lead action clause as its own turn; answering it with a
// default compact rotates and continues on the replacement session.
func TestWhiteboardSidecarCompactionStandaloneNudgeBetweenDispatches(t *testing.T) {
	f := newExecuteRecovery(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.Server = tokenlessExecutorServer(t, f, w)
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatalf("first dispatch = %+v", got)
	}
	f.awaitSettlement(t, w)

	// Lead advisory point is 70%|200k; 210k of 1M crosses only advisory.
	pushSidecarUsage(t, w, 210_000, 1_000_000)
	var nudge string
	wstestutil.Wait(t, "standalone compaction nudge", func() (bool, string) {
		sent := w.proc.sent()
		if len(sent) == 0 {
			return false, "no inputs"
		}
		nudge = sent[len(sent)-1]
		return strings.Contains(nudge, "Call ws/compact at a safe boundary."), nudge
	})
	if strings.Contains(nudge, "No summary prose") || strings.Contains(nudge, "checkpoint 1/") {
		t.Fatalf("sidecar nudge = %q, want lead standalone clause without worker milestone framing", nudge)
	}
	if pending := scPending(t, f, w); pending != nil {
		t.Fatalf("nudge alone queued a compaction: %+v", pending)
	}

	// The executor answers the standalone reminder with a bare compact;
	// ending the nudge turn rotates with continuation on a fresh session.
	text := scCompactText(t, w.Server, map[string]any{}, false)
	if !strings.Contains(text, "queued") {
		t.Fatalf("nudge-answer compact = %q, want queued", text)
	}
	if pending := scPending(t, f, w); pending == nil || pending.Stage != "queued" || !pending.Resume {
		t.Fatalf("nudge-answer pending = %+v, want queued resume", pending)
	}
	w.proc.reply("")
	start := awaitSidecarRotation(t, f, w, true)
	if continuation := start.proc.sent()[0]; !strings.Contains(continuation, "<compaction-checkpoint") || !strings.Contains(continuation, "Continue the work that was pending.") {
		t.Fatalf("nudge rotation continuation = %.600s", continuation)
	}
	rec := scWaitResumedIdle(t, f, w, func() { start.proc.reply("") })
	if rec.PendingCompaction != nil {
		t.Fatalf("resumed continuation left pending = %+v, want checkpoint consumed", rec.PendingCompaction)
	}
	f.bound(t, w)

	call = f.execute(t, context.Background(), executeArgs())
	scNextDispatch(t, f, w)
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatalf("post-nudge dispatch = %+v", got)
	}
	f.awaitSettlement(t, w)
}

// The private-router single-shot board worker must never discover or
// execute compact, including through legacy argument aliases, and its
// sliced prompt carries none of the public executor's timing rule.
func TestWhiteboardRouterPrivateCompactDenied(t *testing.T) {
	f := newBoardRouteWithHistory(t, "sidecar-direct", false)
	w, _ := f.route(t, wsinbox.Entry{Parts: []string{"Which items are on this board?"}})

	names := sidecarListed(t, w.Server)
	if names["compact"] {
		t.Fatalf("private router advertised compact: %v", names)
	}
	checkSidecarRestrictedList(t, "private router", names)

	instructions := w.proc.sent()[0]
	for _, banned := range []string{
		"On a standalone compaction reminder between dispatches",
		"make it the final tool call after all `whiteboard.update` writes",
		"Never compact mid-intent",
		"`compact`, plus owning lead",
	} {
		if strings.Contains(instructions, banned) {
			t.Fatalf("private prompt retained public timing instruction %q", banned)
		}
	}

	variants := []map[string]any{
		{},
		{"target": w.key},
		{"target": f.key},
		{"target": "id:" + w.id},
		{"resume": false},
		{"resume": true},
		{"format": "json"},
		{"hint": "hidden hint"},
		{"summary": "legacy summary"},
		{"lead_summary": "legacy lead summary"},
		{"agenda_updates": map[string]any{"saved_note": map[string]any{"value": "x"}}},
		{"session_key": w.key, "target": w.key, "resume": false, "format": "json", "hint": "h", "summary": "s", "lead_summary": "l", "agenda_updates": map[string]any{"saved_note": map[string]any{"value": "x"}}},
		{"session_key": f.key},
	}
	for _, args := range variants {
		if !responseIsError(executeRPC(f.ctx, w.Server, "compact", args)) {
			t.Fatalf("private router executed compact with %v", args)
		}
	}
	if !responseIsError(executeRPC(f.ctx, w.Server, "do", map[string]any{"code": `return ws.compact({summary:"legacy"});`})) {
		t.Fatal("private router reached compact through ws/do")
	}
	if pending := scPending(t, f.executeRecovery, w.executeWorker); pending != nil {
		t.Fatalf("private compact attempts queued %+v", pending)
	}

	w.proc.reply("Board checked.")
	f.settledCard(t, w)
}

package wsagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type restoreProbeCall struct {
	key      string
	cause    RestoreCause
	children []AgentChild
}

type restoreProbe struct {
	mu    sync.Mutex
	state string
	err   error
	calls []restoreProbeCall
}

func (p *restoreProbe) render(_ string, _ string, key string, cause RestoreCause, children []AgentChild) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, restoreProbeCall{key: key, cause: cause, children: append([]AgentChild(nil), children...)})
	if p.err != nil {
		return "", p.err
	}
	return fmt.Sprintf("restore[%s] key=%s cause=%s", p.state, key, cause), nil
}

func (p *restoreProbe) setState(state string) {
	p.mu.Lock()
	p.state = state
	p.mu.Unlock()
}

func (p *restoreProbe) setError(err error) {
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
}

func (p *restoreProbe) snapshot() []restoreProbeCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]restoreProbeCall(nil), p.calls...)
}

// Idle leads and finished workers keep restart restore lazy until real
// input arrives. The lead keeps its holder; the worker sleeps at shutdown.
func TestRestartRestoreIdleLeadAndChildAfterReplay(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "stale"}
	h := newLeadHarness(t)
	// The fixture launches workers with stdio MCP, whose route a restart
	// never makes stale: the worker's sleep comes from its finished-idle
	// state alone.
	reg := h.opts.Backends[BackendClaude]
	reg.WorkerHTTPMCP = false
	h.opts.Backends[BackendClaude] = reg
	h.opts.RestoreBundle = probe.render
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	for tier, model := range map[string]string{"small": "prov/small", "medium": "prov/medium"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, tier, "", model, BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
	}
	h.start()

	leadID, leadHolder := h.runLead("lead work")
	h.holders.out(leadHolder, turnLines("sess-1", "lead-1", "lead done")...)
	h.idle(leadID)
	worker, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), Root: h.root, Prompt: "worker work", Tier: "medium",
		PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true,
		Parent: &ParentRef{Kind: ParentLead, ReplyID: leadID},
	})
	if err != nil {
		t.Fatal(err)
	}
	workerHolder := h.holder(worker.ID)
	eventually(t, "worker prompt before restart", func() bool { return len(h.userInputs(workerHolder)) == 1 })
	h.holders.out(workerHolder, stateLine(HarnessRunning), initLine("worker-s1", "dontAsk"))
	h.holders.out(workerHolder, recoveryWorkerReply("worker done")...)
	h.idle(worker.ID)
	if got := len(h.userInputs(workerHolder)); got != 1 {
		t.Fatalf("worker prompts before restart = %d, want 1", got)
	}

	h.runner.Close()
	// The shutdown put the finished worker to sleep and let the lead go.
	if h.holders.opCount("stop "+workerHolder) != 1 || h.holders.opCount("stop "+leadHolder) != 0 {
		t.Fatalf("shutdown stops = %v, want the worker's holder alone", h.holders.opList())
	}
	if rec := h.record(worker.ID); rec.HolderID != "" || rec.HostPID != 0 || rec.ClosedAt != "" {
		t.Fatalf("slept worker record = %+v, want open with no holder", rec)
	}
	if rec := h.record(leadID); rec.HolderID != leadHolder {
		t.Fatalf("lead record = %+v, want its holder kept", rec)
	}
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.start()
	wait(t, "restart holder scan", entered)
	probe.setState("fresh-after-launch")
	if calls := probe.snapshot(); len(calls) != 0 {
		t.Fatalf("restore rendered before holder replay: %+v", calls)
	}
	if got := len(h.userInputs(leadHolder)); got != 1 {
		t.Fatalf("lead received restore before holder replay: %d inputs", got)
	}

	release()
	wait(t, "restart reconciliation", h.runner.rejoined)
	c := h.runner.conv(leadID)
	eventually(t, "idle lead replay complete", func() bool {
		ready := false
		c.do(func() { ready = !c.replaying })
		return ready
	})
	h.idle(leadID)
	if calls := probe.snapshot(); len(calls) != 0 {
		t.Fatalf("idle restart rendered restore without input: %+v", calls)
	}
	if n := len(h.userInputs(leadHolder)); n != 1 {
		t.Fatalf("idle lead received a standalone restore: %d inputs", n)
	}
	if n := h.holders.opCount("launch"); n != 2 {
		t.Fatalf("restart launched a holder for the sleeping worker: %v", h.holders.opList())
	}
	if st := h.state(worker.ID); st.Process || st.Status == StatusClosed {
		t.Fatalf("worker after restart = %+v, want asleep", st)
	}

	leadKey, workerKey := h.record(leadID).WSKey, h.record(worker.ID).WSKey
	h.send(leadID, "lead follow-up")
	eventually(t, "restart restore on the lead's next input", func() bool { return len(h.userInputs(leadHolder)) == 2 })
	text := h.userInputs(leadHolder)[1]
	if restoreAt, workAt := strings.Index(text, "restore[fresh-after-launch]"), strings.Index(text, "lead follow-up"); restoreAt < 0 || workAt < restoreAt || !strings.Contains(text, "cause=restart") {
		t.Fatalf("lead follow-up restore = %q", text)
	}
	calls := probe.snapshot()
	if len(calls) != 1 || calls[0].key != leadKey || calls[0].cause != RestoreRestart {
		t.Fatalf("restart calls = %+v", calls)
	}
	if children := calls[0].children; len(children) != 1 || children[0].Address != AgentAddress(worker.ID) {
		t.Fatalf("lead direct children = %+v", children)
	}

	probe.setState("fresh-at-wake")
	if _, err := h.runner.Send(worker.ID, "follow-up work"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a new holder for the woken worker", func() bool {
		rec := h.record(worker.ID)
		return rec.HolderID != "" && rec.HolderID != workerHolder
	})
	wokenHolder := h.holder(worker.ID)
	eventually(t, "the woken worker's input", func() bool { return len(h.userInputs(wokenHolder)) == 1 })
	text = h.userInputs(wokenHolder)[0]
	restoreAt, workAt := strings.Index(text, "restore[fresh-at-wake]"), strings.Index(text, "follow-up work")
	if restoreAt < 0 || workAt < 0 || restoreAt > workAt || !strings.Contains(text, "cause=restart") {
		t.Fatalf("woken worker input = %q, want the restart restore before the work", text)
	}
	calls = probe.snapshot()
	if len(calls) != 2 || calls[1].key != workerKey || calls[1].cause != RestoreRestart || len(calls[1].children) != 0 {
		t.Fatalf("restore calls after the wake = %+v", calls)
	}
}

func TestRestartRestoreActiveRejoinWaitsForNextInput(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "active"}
	h := newLeadHarness(t)
	h.opts.RestoreBundle = probe.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"), replyLine("u1", "still running"))
	eventually(t, "active lead", func() bool { return h.state(id).Status == StatusRunning })

	h.runner.Close()
	h.holders.restart()
	h.start()
	eventually(t, "active lead rejoined", func() bool {
		c := h.runner.conv(id)
		if c == nil {
			return false
		}
		ready := false
		c.do(func() { ready = !c.replaying && c.turn && strings.HasPrefix(c.compactNote, restartRestoreMarker) })
		return ready
	})
	if calls := probe.snapshot(); len(calls) != 0 {
		t.Fatalf("active rejoin rendered before idle: %+v", calls)
	}
	if got := len(h.userInputs(holder)); got != 1 {
		t.Fatalf("active rejoin started restore turn: %d inputs", got)
	}

	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	if calls := probe.snapshot(); len(calls) != 0 || len(h.userInputs(holder)) != 1 {
		t.Fatalf("settled active turn opened an unsolicited restore: %+v", calls)
	}
	h.send(id, "next task")
	eventually(t, "restore on the next real input", func() bool {
		return len(probe.snapshot()) == 1 && len(h.userInputs(holder)) == 2
	})
	if got := h.userInputs(holder)[1]; !strings.Contains(got, "restore[active]") || !strings.Contains(got, "cause=restart") || !strings.Contains(got, "next task") {
		t.Fatalf("active restart restore = %q", got)
	}
}

// A worker still running at rejoin keeps its holder when it later settles.
// Its idle kick must keep restore pending until the next actual mail.
func TestRestartRestoreReattachedWorkerWaitsForMail(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	var allowed []string
	var permission PermissionLevel
	var forwards bool
	h.runner.conv(id).do(func() {
		c := h.runner.conv(id)
		allowed = slices.Clone(c.workerAllowedTools)
		permission, forwards = c.workerPermissionLevel, c.workerForwards
	})
	const catalog = "<tool-catalog hash=\"abcdef012345\">\nworker catalog\n</tool-catalog>"
	h.runner.Close()
	h.holders.restart()
	probe := &restoreProbe{state: "worker-next-mail"}
	h.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) { return "WRONG lead", nil }
	h.opts.WorkerRestoreBundle = func(b, d, k string, cause RestoreCause, children []AgentChild, tools []string, level PermissionLevel, f bool) (string, error) {
		if len(tools) == 0 || !slices.Equal(tools, allowed) || level != permission || f != forwards {
			return "", errors.New("reattach authority mismatch")
		}
		text, err := probe.render(b, d, k, cause, children)
		return text + "\n" + catalog, err
	}
	h.startAt("http://127.0.0.1:1")
	c := h.runner.conv(id)
	wstestutil.Wait(t, "active worker rejoined", func() (bool, string) {
		ready := false
		c.do(func() { ready = !c.replaying && c.turn })
		return ready, fmt.Sprintf("rejoined=%v", ready)
	})
	completeRecoveryWorker(t, h, BackendAgy, holder)
	wstestutil.Wait(t, "worker's original task mailed", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.env.Content != "held result" || m.hold != nil {
		t.Fatalf("child mail = %+v", m)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "held result" {
		t.Fatalf("Wait = %+v, err=%v", res, err)
	}
	h.idle(id)
	if calls := probe.snapshot(); len(calls) != 0 || len(agyPromptIDs(h, holder)) != 1 {
		t.Fatalf("idle reattached worker opened a restore turn: %+v", calls)
	}
	if rec, st := h.record(id), h.state(id); rec.HolderID != holder || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("idle reattached worker: rec=%+v st=%+v", rec, st)
	}

	h.mail.deliver(h.record(id).WSKey, "follow-up task")
	wstestutil.Wait(t, "worker mail prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holder))
		return n == 2, fmt.Sprintf("prompts=%d", n)
	})
	text := agyCutoverPrompts(t, h, holder)[1]
	if restoreAt, workAt := strings.Index(text, "restore[worker-next-mail]"), strings.Index(text, "follow-up task"); restoreAt < 0 || workAt < restoreAt || !strings.Contains(text, "cause=restart") {
		t.Fatalf("worker mail restore ordering = %q", text)
	}
	if calls := probe.snapshot(); len(calls) != 1 || calls[0].cause != RestoreRestart {
		t.Fatalf("worker restore calls = %+v", calls)
	}
	if !strings.Contains(text, catalog) || strings.Contains(text, "WRONG") {
		t.Fatal(text)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.installedCatalogHash != "" {
			failf("reattach claimed unknown launch hash")
		}
		full := c.renderPendingNote(compactionRestoreMarker)
		if !strings.Contains(full, catalog) {
			failf("unknown launch hash deduplicated: %s", full)
		}
		c.installedCatalogHash = "abcdef012345"
		dedup := c.renderPendingNote(compactionRestoreMarker)
		if !strings.Contains(dedup, "status=\"current\"") || strings.Contains(dedup, "worker catalog") {
			failf("known hash not deduplicated: %s", dedup)
		}
	})
}

// Reproduce replayDone winning the race with signalMail: mail still lives
// solely in LeadMail, absent from the record and inbox when kick runs.
func TestRestartRestoreWaitsForUnclaimedMail(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "unclaimed-mail"}
	h := newLeadHarness(t)
	h.opts.RestoreBundle = probe.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		c.compactNote = restartRestoreMarker
		key := c.rec.WSKey
		h.mail.mu.Lock()
		h.mail.queued[key] = []ClaimedMail{{Text: "unclaimed task"}}
		h.mail.mu.Unlock()
		c.kick()
		if calls := probe.snapshot(); len(calls) != 0 || len(h.userInputs(holder)) != 1 || c.compactNote != restartRestoreMarker {
			failf("kick ahead of mail drain opened a restore turn: calls=%+v", calls)
			return
		}
		c.mailChanged()
	})
	eventually(t, "unclaimed mail delivered with restore", func() bool { return len(h.userInputs(holder)) == 2 })
	text := h.userInputs(holder)[1]
	if restoreAt, workAt := strings.Index(text, "restore[unclaimed-mail]"), strings.Index(text, "unclaimed task"); restoreAt < 0 || workAt < restoreAt {
		t.Fatalf("unclaimed mail restore ordering = %q", text)
	}
	if calls := probe.snapshot(); len(calls) != 1 || calls[0].cause != RestoreRestart {
		t.Fatalf("unclaimed mail restore calls = %+v", calls)
	}
}

func TestRestartRestorePrecedesQueuedInputAndExcludesScanSpawn(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "restart-order"}
	h := newLeadHarness(t)
	h.opts.RestoreBundle = probe.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)

	h.runner.Close()
	rec := h.record(id)
	rec.Queued = []QueuedInput{{Text: "queued while daemon was down"}}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
		t.Fatal(err)
	}
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.start()
	wait(t, "restart holder scan", entered)

	spawned := h.lead(BackendClaude, LeadOptions{})
	h.runner.conv(spawned.ID).doT(t, func(failf func(string, ...any)) {
		if note := h.runner.conv(spawned.ID).compactNote; note != "" {
			failf("session spawned during scan inherited restart restore: %q", note)
			return
		}
	})
	if got := len(h.userInputs(holder)); got != 1 {
		t.Fatalf("queued input crossed the replay gate: %d inputs", got)
	}

	release()
	eventually(t, "restore prepended to queued input", func() bool { return len(h.userInputs(holder)) == 2 })
	text := h.userInputs(holder)[1]
	if restoreAt, workAt := strings.Index(text, "restore[restart-order]"), strings.Index(text, "queued while daemon was down"); restoreAt < 0 || workAt < 0 || restoreAt > workAt {
		t.Fatalf("restart restore/queued input ordering = %q", text)
	}
	if calls := probe.snapshot(); len(calls) != 1 || calls[0].key != rec.WSKey || calls[0].cause != RestoreRestart {
		t.Fatalf("restart render calls = %+v", calls)
	}
}

func TestRestartRestoreSleepingSessionWaitsForWake(t *testing.T) {
	h, got := childHarness(t)
	w := h.spawnWorker("medium")
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	eventually(t, "worker report", func() bool { return len(got.lead()) == 1 })
	h.asleep(w.ID)

	probe := &restoreProbe{state: "stale"}
	h.runner.Close()
	h.config.RestoreBundle = probe.render
	h.start()
	probe.setState("fresh-at-wake")
	time.Sleep(60 * time.Millisecond)
	if calls := probe.snapshot(); len(calls) != 0 {
		t.Fatalf("sleeping restore rendered without a wake: %+v", calls)
	}
	if starts := h.backend.startCount(); starts != 1 {
		t.Fatalf("restore alone woke sleeping session: %d process starts", starts)
	}

	if _, err := h.runner.Send(w.ID, "wake work"); err != nil {
		t.Fatal(err)
	}
	p2 := h.backend.waitProc(t, 1)
	text := p2.nextSent(t)
	if restoreAt, workAt := strings.Index(text, "restore[fresh-at-wake]"), strings.Index(text, "wake work"); restoreAt < 0 || workAt < 0 || restoreAt > workAt {
		t.Fatalf("sleeping wake ordering = %q", text)
	}
	if calls := probe.snapshot(); len(calls) != 1 || calls[0].cause != RestoreRestart || calls[0].key != h.record(w.ID).WSKey {
		t.Fatalf("sleeping restart calls = %+v", calls)
	}
}

func TestRestartRestoreSupersedesLeadSessionState(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	h.runner.Close()
	h.holders.restart()
	h.opts.LeadSessionState = func(string, string, string) (LeadStartState, error) {
		return LeadStartState{Text: "STARTUP STATE"}, nil
	}
	h.opts.RestoreBundle = (&restoreProbe{state: "## Session State"}).render
	h.start()
	h.send(id, "two")
	wakeHolder := h.holder(id)
	eventually(t, "the wake input with restore state", func() bool { return len(h.userInputs(wakeHolder)) == 1 })
	got := h.userInputs(wakeHolder)[0]
	if strings.Count(got, "## Session State") != 1 || !strings.Contains(got, "cause=restart") || !strings.Contains(got, h.envelope("two")) || strings.Contains(got, "STARTUP STATE") {
		t.Fatalf("first input after restart = %q", got)
	}
}

func TestRestoreProviderFailureInjectsKeyBearingDiagnostic(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "partial state must not appear"}
	probe.setError(errors.New("fixture provider unavailable"))
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	h.opts.RestoreBundle = probe.render
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	id, holder := h.runLead("one")
	key := h.record(id).WSKey
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	resume := false
	if got := h.runner.Compact(key, "", &resume); got.Status != "queued" {
		t.Fatal(got)
	}
	eventually(t, "native compact", func() bool { return len(h.userInputs(holder)) == 2 })
	h.send(id, "ordinary work")
	compactBoundary(h, id, holder)
	eventually(t, "provider failure diagnostic", func() bool { return len(h.userInputs(holder)) == 3 })
	text := h.userInputs(holder)[2]
	for _, want := range []string{`<ws-restore cause="compaction" status="error">`, key, "could not be rendered", "fixture provider unavailable", "workflow_state", "</ws-restore>\n\n", "ordinary work"} {
		if !strings.Contains(text, want) {
			t.Fatalf("provider diagnostic lacks %q: %q", want, text)
		}
	}
	if strings.Contains(text, "partial state must not appear") {
		t.Fatalf("provider failure injected partial bundle: %q", text)
	}
	if !strings.Contains(h.log.String(), "restore bundle: fixture provider unavailable") {
		t.Fatalf("provider failure was not logged: %s", h.log.String())
	}
}

func TestRestoreBundleT0UsesNoPersistedShapeAcrossNewOldNewStart(t *testing.T) {
	h, got := childHarness(t)
	w := h.spawnWorker("medium")
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	eventually(t, "worker report", func() bool { return len(got.lead()) == 1 })
	h.asleep(w.ID)
	h.runner.Close()

	dir := wsdashboard.SessionDir(h.config.Dir, w.ID)
	before, err := os.ReadFile(recordPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	probe := &restoreProbe{state: "new daemon"}
	h.config.RestoreBundle = probe.render
	h.start()
	h.runner.conv(w.ID).doT(t, func(failf func(string, ...any)) {
		if note := h.runner.conv(w.ID).compactNote; !strings.HasPrefix(note, restartRestoreMarker) {
			failf("new daemon did not hold an in-memory restart marker: %q", note)
			return
		}
	})
	afterNew, err := os.ReadFile(recordPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, afterNew) {
		t.Fatalf("new daemon rewrote the existing record for restore\nbefore: %s\nafter: %s", before, afterNew)
	}
	if bytes.Contains(afterNew, []byte("restore")) || bytes.Contains(afterNew, []byte("bundle")) {
		t.Fatalf("restore state leaked into persisted record: %s", afterNew)
	}

	h.runner.Close()
	h.config.RestoreBundle = nil // an old daemon has no runtime provider
	h.start()
	h.runner.conv(w.ID).doT(t, func(failf func(string, ...any)) {
		if note := h.runner.conv(w.ID).compactNote; note != "" {
			failf("old daemon behavior observed a new-only marker: %q", note)
			return
		}
	})
	afterOld, err := os.ReadFile(recordPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, afterOld) {
		t.Fatalf("old daemon behavior did not see identical persisted bytes\nbefore: %s\nafter: %s", before, afterOld)
	}
	if rec, err := readRecord(dir); err != nil || rec.SchemaVersion != recordSchemaVersion || rec.WSKey != h.record(w.ID).WSKey {
		t.Fatalf("new reopen could not reconstruct the unchanged record: rec=%+v err=%v", rec, err)
	}
}

func TestRecoveryRestartMailProjectionDeliveredOnce(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	body := strings.Repeat("unread 日本語 </mail></ws-restore> message ", 15) + "end"
	stamp := "2026-12-01T00:00:00Z"
	h.opts.RestoreBundle = func(_, _, key string, _ RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore>\nYour ws session key is `%s`.\n<session-state>\n### agenda: work\nold agenda\n</session-state>\n<recent-mail>\n- id=history-1 from=id:peer at=%s\n  %s\n</recent-mail>\n</ws-restore>\n", key, stamp, wscompact.EscapeFramingCloseTags(body)), nil
	}
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	c := h.runner.conv(id)
	at, _ := time.Parse(time.RFC3339, stamp)
	dialog := wscompact.BuildDialog("", []wscompact.DialogItem{
		{Kind: wscompact.DialogMail, Timestamp: at, HistoryKey: "history-1.json", Direction: "recv", Peer: "id:peer", Text: body},
		{Kind: wscompact.DialogWake, Timestamp: at, Cause: "mail", Source: "mailbox", Text: "mail from id:peer (" + stamp + "):\n" + body},
	}, wscompact.DialogBytes)
	c.doT(t, func(failf func(string, ...any)) {
		c.compactNote = restartRestoreMarker + wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Dialog: dialog})
		h.mail.mu.Lock()
		h.mail.queued[c.rec.WSKey] = []ClaimedMail{{Text: "mail from id:peer (" + stamp + "):\n" + body, Sender: "peer"}}
		h.mail.mu.Unlock()
		c.kick()
		if len(h.userInputs(holder)) != 1 {
			failf("historical mail opened an input before unread delivery")
		}
		c.mailChanged()
	})
	eventually(t, "deduplicated unread mail delivered", func() bool { return len(h.userInputs(holder)) == 2 })
	got := h.userInputs(holder)[1]
	// BuildDialog has already made this wake a reference to the body-bearing
	// DialogMail entry. Restore must retain the recent-mail safety net; final
	// triggering-mail projection may then redirect every reference to live input.
	if !strings.Contains(got, "<recent-mail>") || strings.Contains(got, "at recent-mail]") ||
		!strings.Contains(got, "at triggering-mail]") {
		t.Fatal("projected wake lost its safety net or retained a stale reference", got)
	}
	escaped := wscompact.EscapeFramingCloseTags(body)
	if n := strings.Count(got, escaped); n != 1 {
		t.Fatalf("body count=%d want 1 across entire delivered payload:\n%s", n, got)
	}
	for _, want := range []string{"[mail-ref ", "[mail-body ", "id:peer", h.record(id).WSKey, "Agenda is carried state; the appended dialog contains newer activity."} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "</ws-restore>") != 1 || strings.Count(got, "</mail>") != 1 {
		t.Fatalf("unsafe framing:\n%s", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "handled")...)
	h.idle(id)
	c.doT(t, func(failf func(string, ...any)) {
		c.kick()
		if len(h.userInputs(holder)) != 2 {
			failf("unread mail delivered more than once")
		}
	})
}

func TestRecoveryInstalledWhiteboardGuidance(t *testing.T) {
	t.Parallel()
	const full = "# Manual\n### Whiteboard\n<wb:topic name=\"x\"><wb:panel name=\"state\" recap=\"x\">guidance</wb:panel></wb:topic>"
	const card = "<ws-restore>\n<session-state>\n## Session State\n\n### Whiteboard XML Quick-Card\n- fallback guidance\n\n### Todos\n- task\n</session-state>\n</ws-restore>"
	for _, tc := range []struct {
		name, manual, role string
		err                error
		installed          bool
	}{
		{name: "permanent", manual: full, installed: true},
		{name: "custom", manual: "# Custom without whiteboard"},
		{name: "blank"},
		{name: "failed", manual: full, err: errors.New("manual unavailable")},
		{name: "companion body", manual: full, role: "companion-body"},
		{name: "companion work", manual: full, role: companionRoleWork, installed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLeadHarness(t)
			manual := &leadManualRender{text: tc.manual, err: tc.err}
			h.opts.LeadManual = manual.render
			whiteboardOn := true
			h.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
				if whiteboardOn {
					return card, nil
				}
				return "<ws-restore>\n<session-state>\n### Todos\n- task\n</session-state>\n</ws-restore>", nil
			}
			h.start()
			id := h.lead(BackendClaude, LeadOptions{CompanionRole: tc.role}).ID
			h.send(id, "start")
			holder := h.holder(id)
			eventually(t, "lead launch", func() bool { return len(h.userInputs(holder)) == 1 })
			c := h.runner.conv(id)
			c.doT(t, func(failf func(string, ...any)) {
				if c.installedWhiteboardGuidance != tc.installed {
					failf("installed=%v want %v", c.installedWhiteboardGuidance, tc.installed)
					return
				}
				// Enabling the knob after a knob-off/custom/failed launch supplies a card
				// but cannot retroactively install guidance in the running process.
				got := c.renderPendingNote(restartRestoreMarker)
				if strings.Contains(got, "Quick-Card") == tc.installed {
					failf("fallback mismatch:\n%s", got)
				}
				if !strings.Contains(got, "### Todos\n- task\n</session-state>") {
					failf("card removal lost neighboring content:\n%s", got)
				}
				whiteboardOn = false
				if off := c.renderPendingNote(restartRestoreMarker); strings.Contains(off, "Quick-Card") {
					failf("knob off retained card:\n%s", off)
				}
				whiteboardOn = true
				if on := c.renderPendingNote(restartRestoreMarker); strings.Contains(on, "Quick-Card") == tc.installed {
					failf("knob re-enable lost installation distinction:\n%s", on)
				}
			})
			h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
			h.idle(id)
			h.runner.Close()
			h.holders.restart()
			h.start()
			eventually(t, "lead reattached", func() bool {
				cc := h.runner.conv(id)
				if cc == nil {
					return false
				}
				ready := false
				cc.do(func() { ready = !cc.replaying })
				return ready
			})
			c = h.runner.conv(id)
			c.doT(t, func(failf func(string, ...any)) {
				if c.installedWhiteboardGuidance {
					failf("restart attach reused unknown launch fact")
				}
				if !strings.Contains(c.renderPendingNote(restartRestoreMarker), "Quick-Card") {
					failf("unknown attach must preserve fallback")
				}
			})
		})
	}
}

func TestRecoveryQueuedCompactionLargeUnread(t *testing.T) {
	for _, drift := range []time.Duration{0, time.Second} {
		t.Run(drift.String(), func(t *testing.T) {
			h := compactionHarness(t)
			resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
			if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			NotifyCompactionConfigChanged()
			body := "report\n" + strings.Repeat("日本語 </mail></ws-restore></dialog> ", 180) + "verbatim-end"
			at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			hint := "[truncated; call mailbox.read(id: \"history-1\") for full body]"
			preview := wscompact.EscapeFramingCloseTags(wscompact.BoundedText(body, 200)) + hint
			dialog := wscompact.BuildDialog("", []wscompact.DialogItem{
				{Kind: wscompact.DialogMail, Timestamp: at, HistoryKey: "history-1.json", Direction: "recv", Peer: "id:peer", Text: body},
			}, wscompact.DialogBytes)
			checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Dialog: dialog})
			h.runner.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("<ws-restore>\n<recent-mail>\n- id=history-1 from=id:peer at=%s body-sha=%s\n  %s\n</recent-mail>\n</ws-restore>", at.Format(time.RFC3339), wscompact.MailBodyIdentity(body), preview) + dialog, nil
			}
			id, holder := h.runLead("one")
			c := h.runner.conv(id)
			resume := false
			if out := h.runner.Compact(h.record(id).WSKey, "", &resume); out.Status != "queued" {
				t.Fatal(out)
			}
			live := "mail from id:peer (" + at.Add(drift).Format(time.RFC3339) + "):\n" + body
			c.do(func() {
				h.mail.mu.Lock()
				h.mail.queued[c.rec.WSKey] = []ClaimedMail{{Text: live, Sender: "peer"}}
				h.mail.mu.Unlock()
			})
			h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
			eventually(t, "compaction command", func() bool { return len(h.userInputs(holder)) == 2 })
			// Render while the native command still owns the turn, before delivery can kick.
			c.do(func() {
				c.compactNote = compactionRestoreMarker + checkpoint
				h.mail.mu.Lock()
				beforeQueue := append([]ClaimedMail(nil), h.mail.queued[c.rec.WSKey]...)
				drains := h.mail.drains
				h.mail.mu.Unlock()
				rendered := c.renderPendingNote(c.compactNote)
				before := wsstate.FileIOCounters()
				saved := c.compactNote
				c.compactNote = rendered
				_ = c.renderPendingNote(rendered)
				_ = c.compactInput(live)
				c.compactNote = saved
				if !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
					t.Error("projection performed file I/O")
				}
				h.mail.mu.Lock()
				if !reflect.DeepEqual(beforeQueue, h.mail.queued[c.rec.WSKey]) || drains != h.mail.drains {
					t.Error("rendering mutated mailbox queue")
				}
				h.mail.mu.Unlock()
			})
			compactBoundary(h, id, holder)
			c.do(func() { c.mailChanged() })
			eventually(t, "full unread delivery", func() bool { return len(h.userInputs(holder)) == 3 })
			got := h.userInputs(holder)[2]
			escaped := wscompact.EscapeFramingCloseTags(body)
			pos := strings.Index(got, escaped)
			if pos < 0 || pos < strings.Index(got, "</ws-restore>") || (strings.Contains(got, "</compaction-checkpoint>") && pos < strings.Index(got, "</compaction-checkpoint>")) {
				t.Fatal("full live body missing or inside history")
			}
			if !utf8.ValidString(got) || strings.Count(got, "</ws-restore>") != 1 || strings.Contains(got, "</mail></ws-restore></dialog>") {
				t.Fatal("unsafe restore framing")
			}
			for _, ref := range regexp.MustCompile(`\[mail-ref ([a-f0-9]+) `).FindAllStringSubmatch(got, -1) {
				if !strings.Contains(got, "[mail-body "+ref[1]+" ") {
					t.Errorf("dangling reference %s", ref[1])
				}
			}
			h.holders.out(holder, turnLines("sess-1", "u2", "handled")...)
			h.idle(id)
			c.do(func() {
				c.kick()
				if len(h.userInputs(holder)) != 3 {
					t.Error("mail delivered twice")
				}
			})
		})
	}
}

func TestRecoveryRestartKeepsRecentMailWithNativeDialog(t *testing.T) {
	h := newLeadHarness(t)
	const body = "native restart report"
	const stamp = "2026-12-01T00:00:00Z"
	h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore cause=%q>\n<recent-mail>\n- id=history-1 from=id:peer at=%s body-sha=%s\n  %s\n</recent-mail>\n</ws-restore>\n", cause, stamp, wscompact.MailBodyIdentity(body), body), nil
	}
	h.start()
	id, _ := h.runLead("one")
	c := h.runner.conv(id)
	dialog := wscompact.BuildDialog("", []wscompact.DialogItem{
		{Kind: wscompact.DialogWake, Cause: "mail", Text: "mail from id:peer (" + stamp + "):\n" + body},
	}, wscompact.DialogBytes)
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Dialog: dialog})
	c.doT(t, func(failf func(string, ...any)) {
		restart := c.renderPendingNote(restartRestoreMarker + checkpoint)
		if !strings.Contains(restart, "<recent-mail>") || strings.Count(restart, body) != 1 {
			failf("restart lost recent-mail safety net: %s", restart)
		}
		compacted := c.renderPendingNote(compactionRestoreMarker + checkpoint)
		if strings.Contains(compacted, "<recent-mail>") || strings.Count(compacted, body) != 1 {
			failf("compaction did not inline mail: %s", compacted)
		}
	})
}

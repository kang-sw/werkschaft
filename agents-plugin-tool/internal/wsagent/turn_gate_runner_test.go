package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// agyGateHarness is the agy watchdog harness with agy.max_concurrent_turns
// set globally to capValue; its watchdog is armed, so a failure timer that
// starts for a queued turn shows in the timers.
func agyGateHarness(t *testing.T, capValue string) (*harness, *leverTimers) {
	t.Helper()
	setLookPath(t, func(file string) (string, error) { return file, nil })
	previousSilence := agySilenceWatchdogEnabled
	agySilenceWatchdogEnabled = true
	t.Cleanup(func() { agySilenceWatchdogEnabled = previousSilence })
	previous := suiteBackend
	suiteBackend = BackendAgy
	t.Cleanup(func() { suiteBackend = previous })

	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	reg := h.config.Backends[BackendAgy]
	reg.Catalog = AgyCatalog()
	h.config.Backends[BackendAgy] = reg
	writeStructured(t, filepath.Join(h.root, ".ws-workflow", "config.json"), map[string]string{
		ProfilePrefix + "chat": strings.Replace(chatProfile, `"backend":"claude"`, `"backend":"agy"`, 1),
	})
	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	for key, value := range map[string]string{
		wsconfig.ItemAgyModelWaitTimeoutSeconds: "45",
		wsconfig.ItemAgyModelWaitRetries:        "1",
		wsconfig.ItemAgyMaxConcurrentTurns:      capValue,
	} {
		if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	timers := &leverTimers{}
	h.config.Timer = timers.start
	h.config.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
	h.start()
	return h, timers
}

func spawnAgyWorker(h *harness, prompt string) string {
	h.t.Helper()
	return h.agentSpawn(h.leadCaller(), AgentSpawnRequest{Prompt: prompt, Tier: "agy.small", Authority: "read-only"})
}

func TestAgyWorkerOverTheCapQueuesBeforeInputTimersAndProcess(t *testing.T) {
	h, timers := agyGateHarness(t, "1")
	first, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	started, _ := timers.counts()
	procs := h.backend.startCount()

	second := spawnAgyWorker(h, "two")
	eventually(t, "second worker queued", func() bool { return h.state(second).QueuePosition == 1 })

	st := h.state(second)
	if AgentStatus(st) != AgentQueued {
		t.Fatalf("status = %q, want queued", AgentStatus(st))
	}
	if st.Held < 1 {
		t.Fatalf("queued worker holds %d messages, want its input still waiting", st.Held)
	}
	rec := h.record(second)
	if rec.TurnOpen || rec.TurnStartedAt != 0 || len(rec.Queued) != 0 || rec.HolderID != "" {
		t.Fatalf("queued worker persisted a turn: open %v started %d queued %d holder %q", rec.TurnOpen, rec.TurnStartedAt, len(rec.Queued), rec.HolderID)
	}
	c := h.runner.conv(second)
	c.do(func() {})
	if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 1 {
		t.Fatalf("queued input is not recoverable in the inbox: %d entries (%v)", len(held), err)
	}
	if h.backend.startCount() != procs {
		t.Fatalf("a process started for a queued turn: %d -> %d", procs, h.backend.startCount())
	}
	if now, _ := timers.counts(); now != started {
		t.Fatalf("a failure timer started while queued: %d -> %d", started, now)
	}
	// The queue position shows in agent.list and the child's rail row.
	var listed AgentChild
	for _, child := range h.runner.AgentList(h.leadCaller()) {
		if child.Address == AgentAddress(second) {
			listed = child
		}
	}
	if listed.State != AgentQueued || listed.QueuePosition != 1 {
		t.Fatalf("agent.list row = %+v", listed)
	}
	if ev := SpawnAgentEvent(h.state(second), "k"); !strings.Contains(ev.Label, "queued for agy slot (#1)") {
		t.Fatalf("rail row label = %q", ev.Label)
	}
	// The first turn ends: the queued worker takes the slot and starts.
	p1.reply("one done")
	p2 := h.backend.waitProc(t, procs)
	if sent := p2.nextSent(t); !strings.Contains(sent, "two") {
		t.Fatalf("second worker's prompt = %q", sent)
	}
	eventually(t, "queue left", func() bool { return h.state(second).QueuePosition == 0 })
	if h.runner.turnGate().active(BackendAgy) != 1 {
		t.Fatalf("active = %d, want only the second worker's turn", h.runner.turnGate().active(BackendAgy))
	}
	_ = first
	p2.reply("two done")
	eventually(t, "slot released after the second turn", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
}

func TestAgyWorkerQueueIsFIFOAndPositionsUpdate(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	_, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })
	third := spawnAgyWorker(h, "three")
	eventually(t, "third queued", func() bool { return h.state(third).QueuePosition == 2 })
	p1.reply("one done")
	p2 := h.backend.waitProc(t, procs)
	if sent := p2.nextSent(t); !strings.Contains(sent, "two") {
		t.Fatalf("the head must run first, got %q", sent)
	}
	eventually(t, "third moved up", func() bool { return h.state(third).QueuePosition == 1 })
	p2.reply("two done")
	p3 := h.backend.waitProc(t, procs+1)
	if sent := p3.nextSent(t); !strings.Contains(sent, "three") {
		t.Fatalf("third prompt = %q", sent)
	}
	p3.reply("three done")
	eventually(t, "all slots free", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
}

func TestAgyWorkerCancelledQueuedInputLeavesQueueWithoutTurn(t *testing.T) {
	h, timers := agyGateHarness(t, "1")
	_, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	started, _ := timers.counts()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })
	c := h.runner.conv(second)
	// The page cancels the held message: the inbox no longer holds it.
	c.do(func() {
		held, _ := wsinbox.Held(c.inbox)
		for _, rec := range held {
			if _, err := wsinbox.Cancel(c.inbox, rec.Name); err != nil {
				t.Errorf("cancel: %v", err)
			}
		}
		c.refreshHeld()
		c.signalSlot()
	})
	eventually(t, "wait cancelled", func() bool { return h.state(second).QueuePosition == 0 })
	p1.reply("one done")
	c.do(func() {})
	if h.backend.startCount() != procs {
		t.Fatal("a cancelled wait started a process")
	}
	if now, _ := timers.counts(); now != started {
		t.Fatalf("a cancelled wait started a timer: %d -> %d", started, now)
	}
	rec := h.record(second)
	if rec.TurnOpen || rec.TurnStartedAt != 0 {
		t.Fatalf("a cancelled wait left an open turn: %+v", rec)
	}
	eventually(t, "no slot held", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
}

func TestAgyWorkerDefaultCapAppliesNoGating(t *testing.T) {
	h, _ := agyGateHarness(t, "0")
	for i := 0; i < 2; i++ {
		h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "agy.small", Authority: "read-only"})
	}
	eventually(t, "both turns counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 2 })
}

func TestAgyUnconfiguredCapIsUnlimited(t *testing.T) {
	// No key set anywhere: the shipped default (0) applies.
	setLookPath(t, func(file string) (string, error) { return file, nil })
	h, _, _ := agyWatchdogHarness(t, "45")
	for i := 0; i < 2; i++ {
		h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "agy.small", Authority: "read-only"})
	}
	eventually(t, "both turns counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 2 })
}

func TestAgyWorkerCompletionSteersWithoutASlotAndWakeQueues(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	rec := h.record(id)
	// The running turn takes the completion notice as a steer: no new slot.
	if out, err := h.runner.AdmitCompletion(id, rec.OpenGen, "evt-1", "job finished"); err != nil || out != CompletionAccepted {
		t.Fatalf("AdmitCompletion = %v, %v", out, err)
	}
	h.runner.conv(id).do(func() {})
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("a steer took a slot: active = %d", got)
	}
	// An idle worker's completion wake queues behind the running turn.
	other := spawnAgyWorker(h, "two")
	eventually(t, "other queued", func() bool { return h.state(other).QueuePosition == 1 })
	orec := h.record(other)
	if out, err := h.runner.AdmitCompletion(other, orec.OpenGen, "evt-2", "job finished"); err != nil || out != CompletionAccepted {
		t.Fatalf("AdmitCompletion(other) = %v, %v", out, err)
	}
	h.runner.conv(other).do(func() {})
	if h.backend.startCount() != procs || h.state(other).QueuePosition != 1 {
		t.Fatalf("a completion wake jumped the queue (procs %d -> %d, position %d)", procs, h.backend.startCount(), h.state(other).QueuePosition)
	}
	p.reply("done")
	p2 := h.backend.waitProc(t, procs)
	sent := p2.nextSent(t)
	if !strings.Contains(sent, "two") || !strings.Contains(sent, "job finished") {
		t.Fatalf("queued worker's turn = %q, want its prompt and the notice", sent)
	}
}

func TestAgyRepositoryOverrideCapsAtThreeAndSurvivesAnOlderConfigEdit(t *testing.T) {
	root := t.TempDir()
	// The repository's own file, as shipped in this tree.
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".ws-workflow", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".ws-workflow"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ws-workflow", "config.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := wsconfig.Options{RepoRoot: root, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	read := func() string {
		r := wsconfig.NewResolver(cfg, map[string]string{wsconfig.ItemAgyMaxConcurrentTurns: "0"}, nil, nil)
		rv, err := r.Get("", wsconfig.ItemAgyMaxConcurrentTurns)
		if err != nil {
			t.Fatal(err)
		}
		return rv.Value
	}
	if got := read(); got != "3" {
		t.Fatalf("repository cap = %q, want 3", got)
	}
	// An older ws, which knows no such key, edits the same file through its
	// generic overrides map: the entry stays.
	r := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := r.Set("sage_review_completeness", "auto", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeRepo}); err != nil {
		t.Skipf("older-version edit unavailable here: %v", err)
	}
	if got := read(); got != "3" {
		t.Fatalf("cap after an unrelated repo-scope edit = %q, want 3", got)
	}
}

func TestAgyWatchdogContinueKeepsTheTurnsSlotAgainstTheQueue(t *testing.T) {
	h, timers := agyGateHarness(t, "1")
	_, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })
	// The watchdog interrupts the stalled turn and sends continue within
	// the same logical turn: it never goes back to the queue's tail, and the
	// waiting worker does not slip in between.
	exhaustSingleAgyWatchdogRetry(t, timers, p1)
	if h.backend.startCount() != procs || h.state(second).QueuePosition != 1 {
		t.Fatalf("the queued worker ran during the first turn's retry (procs %d -> %d, position %d)", procs, h.backend.startCount(), h.state(second).QueuePosition)
	}
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("active = %d, want the one retried turn", got)
	}
}

func TestAgyStandaloneCompactionWaitsForASlotWithItsRequestIntact(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	idle, pIdle := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "idle", Tier: "agy.small", Authority: "read-only"})
	pIdle.reply("idle done")
	eventually(t, "first worker idle and slot free", func() bool {
		return h.state(idle).Status == StatusIdle && h.runner.turnGate().active(BackendAgy) == 0
	})
	busy, pBusy := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "busy", Tier: "agy.small", Authority: "read-only"})
	_ = busy
	key := h.record(idle).WSKey
	resume := false
	if result := h.runner.Compact(key, "", &resume); result.Status != "queued" {
		t.Fatalf("compact result = %+v", result)
	}
	eventually(t, "compaction queued behind the busy worker", func() bool { return h.state(idle).QueuePosition == 1 })
	if len(pIdle.sent) != 0 {
		t.Fatalf("a compact command was sent without a slot: %v", pIdle.sent)
	}
	c := h.runner.conv(idle)
	c.do(func() {
		if c.compactPending == nil {
			t.Error("the compaction request was dropped while it waited")
		}
		if c.compactCommand || c.turn {
			t.Error("the compaction was marked active while it waited")
		}
	})
	pBusy.reply("busy done")
	if sent := pIdle.nextSent(t); sent != "/compact" {
		t.Fatalf("compaction command = %q", sent)
	}
	eventually(t, "queue left", func() bool { return h.state(idle).QueuePosition == 0 })
}

// TestAgyRunnerReplacementRebuildsActiveCountsBeforeAdmittingNewWorkers
// replaces the runner while an agy worker's turn is unresolved (no end in
// the holder's replay): the new runner counts it as running, so a new
// finite-cap worker waits instead of starting beside it, and the count
// frees exactly once when the replayed turn ends.
func TestAgyRunnerReplacementRebuildsActiveCountsBeforeAdmittingNewWorkers(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendAgy, true)
	h.runner.Close()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	eventually(t, "the running turn counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })

	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	// The replacement's count is rebuilt from the replay before any new
	// admission: the turn has no end in the holder's output.
	eventually(t, "the replayed turn counted again", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })

	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "second", Tier: "agy.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	second := agentID(res.Address)
	eventually(t, "the new worker waits for the rebuilt count", func() bool { return h.runner.conv(second) != nil && h.state(second).QueuePosition == 1 })
	if holders := h.holders.opCount("launch"); holders != 1 {
		t.Fatalf("a second holder launched beside the running turn: %d launches", holders)
	}
	completeRecoveryWorker(t, h, BackendAgy, holder)
	eventually(t, "the replayed turn's end frees the slot for the waiting worker", func() bool { return h.state(second).QueuePosition == 0 && h.holders.opCount("launch") == 2 })
	_ = id
}

// TestAgyLeadToolCallFreesItsSlotAndHoldsTheNoticeUntilCountedAgain: a hosted
// lead's turn counts without waiting; its in-flight ws call releases the slot
// (the model waits on the tool), the completion notice that would replace the
// turn waits for the reply to count the turn again (a lead counts at once),
// and a late result adds neither a steer nor a count.
func TestAgyLeadToolCallFreesItsSlotAndHoldsTheNoticeUntilCountedAgain(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "p1")
	holder := h.holder(id)
	eventually(t, "p1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	eventually(t, "the lead's turn counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })

	call := h.runner.BeginMCPCall(id)
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a lead's in-flight call kept its slot: active = %d", got)
	}
	owner, err := h.runner.ExecOwner(id)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := h.runner.AdmitCompletion(id, owner.Gen, "exec:g:exit", "exec exec_g finished"); err != nil || out != CompletionAccepted {
		t.Fatalf("admission = %v, %v", out, err)
	}
	h.runner.InboxChanged(id)
	h.quiesce(id)
	if n := len(agyPromptIDs(h, holder)); n != 1 {
		t.Fatalf("the notice replaced the turn while its slot was released: %d prompts", n)
	}
	call.Ready(context.Background())
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the reply must count the lead's turn again at once: active = %d", got)
	}
	eventually(t, "the notice's one steer", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	call.Ready(context.Background())
	call.End()
	call.End()
	h.runner.InboxChanged(id)
	h.quiesce(id)
	if n := len(agyPromptIDs(h, holder)); n != 2 {
		t.Fatalf("a late result steered again: %d prompts", n)
	}
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("a late result changed the count: %d", got)
	}
}

// TestAgyWorkerToolCallLetsTheQueueRunAndTheResultWaitsForASlot: while a
// worker's ws call is in flight its slot goes to the head of the queue; the
// call's result then waits (bounded) for a slot instead of resuming the
// model uncounted.
func TestAgyWorkerToolCallLetsTheQueueRunAndTheResultWaitsForASlot(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	shortReacquire(t, 5*time.Second)
	first, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })

	call := h.runner.BeginMCPCall(first)
	p2 := h.backend.waitProc(t, procs)
	p2.nextSent(t)
	eventually(t, "the queue took the released slot", func() bool { return h.state(second).QueuePosition == 0 && h.runner.turnGate().active(BackendAgy) == 1 })

	done := make(chan struct{})
	go func() { call.Ready(context.Background()); close(done) }()
	select {
	case <-done:
		t.Fatal("the result returned while the slot was taken")
	case <-time.After(100 * time.Millisecond):
	}
	p2.reply("two done")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the result did not take the slot the second turn freed")
	}
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("active = %d, want the first worker's counted turn", got)
	}
	call.End()
	p1.reply("one done")
	eventually(t, "every slot freed exactly once", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
}

// TestAgyWorkerEOFAndTerminalFailureReleaseTheSlotOnce: a process that ends
// mid-turn and a turn that fails each free exactly one slot, so the queue
// advances and the count does not go negative or leak.
func TestAgyWorkerEOFAndTerminalFailureReleaseTheSlotOnce(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	_, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })
	p1.exit() // EOF mid-turn
	p2 := h.backend.waitProc(t, procs)
	p2.nextSent(t)
	eventually(t, "EOF freed exactly the first slot", func() bool {
		return h.state(second).QueuePosition == 0 && h.runner.turnGate().active(BackendAgy) == 1
	})
	// A failed turn (the harness reports an error end) frees the second.
	p2.events <- Event{TurnEnd: true, TurnError: "provider failed"}
	eventually(t, "terminal failure freed the slot once", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
	h.runner.conv(second).do(func() {})
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("active = %d after both turns ended", got)
	}
}

// TestAgyUnsolicitedWakeCountsWithoutWaiting: a turn the harness starts on
// its own (an ACP wake no prompt of ours opened) is counted at once, over
// the cap if need be, and never queued.
func TestAgyUnsolicitedWakeCountsWithoutWaiting(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	idle, pIdle := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "idle", Tier: "agy.small", Authority: "read-only"})
	pIdle.reply("idle done")
	eventually(t, "first worker idle", func() bool {
		return h.state(idle).Status == StatusIdle && h.runner.turnGate().active(BackendAgy) == 0
	})
	h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "busy", Tier: "agy.small", Authority: "read-only"})
	eventually(t, "busy counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })
	c := h.runner.conv(idle)
	c.do(func() { c.beginTurn(true) })
	eventually(t, "the wake counted over the cap", func() bool { return h.runner.turnGate().active(BackendAgy) == 2 })
	if h.state(idle).QueuePosition != 0 {
		t.Fatal("an unsolicited wake was queued")
	}
}

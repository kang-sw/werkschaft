package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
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
		if value == "" {
			continue // the test leaves this key to another layer
		}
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

// v0508RepoEdit writes one override the way v0.50.8's wsconfig does
// (updateRepoConfigFile): it reads the file's members, takes only the generic
// overrides and structured_overrides maps (any key a newer ws wrote stays in
// them), sets name, and writes every member back.
func v0508RepoEdit(t *testing.T, path, name, value string) {
	t.Helper()
	members := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatal(err)
		}
	}
	overrides := map[string]string{}
	if v, ok := members["overrides"]; ok {
		if err := json.Unmarshal(v, &overrides); err != nil {
			t.Fatal(err)
		}
	}
	structured := map[string]json.RawMessage{}
	if v, ok := members["structured_overrides"]; ok {
		if err := json.Unmarshal(v, &structured); err != nil {
			t.Fatal(err)
		}
	}
	overrides[name] = value
	for member, v := range map[string]any{"overrides": overrides, "structured_overrides": structured} {
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded) == "{}" || string(encoded) == "null" {
			delete(members, member)
			continue
		}
		members[member] = encoded
	}
	payload, err := json.MarshalIndent(members, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(payload, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAgyRepositoryOverrideAfterAV0508StyleWriteAdmitsThreeAndQueuesTheFourth
// builds a repository override file the way v0.50.8 writes one (each override
// through its generic overrides map, then an unrelated edit), and runs the
// real admission on it: three agy workers run, the fourth queues. Nothing of
// this test sets the cap through this version's resolver.
func TestAgyRepositoryOverrideAfterAV0508StyleWriteAdmitsThreeAndQueuesTheFourth(t *testing.T) {
	// The overrides a repository could carry: the repo's own file no longer
	// sets the cap (it stays unlimited there), so this pins the shape of one
	// that does.
	shipped := struct{ Overrides map[string]string }{map[string]string{
		"sage_review_design":               "auto",
		wsconfig.ItemAgyMaxConcurrentTurns: "3",
	}}
	h, _ := agyGateHarness(t, "")
	path := filepath.Join(h.root, ".ws-workflow", "config.json")
	for _, name := range slices.Sorted(maps.Keys(shipped.Overrides)) {
		v0508RepoEdit(t, path, name, shipped.Overrides[name])
	}
	v0508RepoEdit(t, path, "sage_review_completeness", "auto")
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), wsconfig.ItemAgyMaxConcurrentTurns) || !strings.Contains(string(written), ProfilePrefix+"chat") {
		t.Fatalf("the v0.50.8-style writes lost a member:\n%s", written)
	}

	var running []*fakeProc
	for i := 0; i < 3; i++ {
		_, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "agy.small", Authority: "read-only"})
		running = append(running, p)
	}
	eventually(t, "three turns counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 3 })
	fourth := spawnAgyWorker(h, "four")
	eventually(t, "the fourth worker queued behind the cap of 3", func() bool { return h.state(fourth).QueuePosition == 1 })
	if got := h.runner.turnGate().active(BackendAgy); got != 3 {
		t.Fatalf("active = %d, want the cap of 3", got)
	}
	_ = running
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

// A compaction whose command fails to send gave its turn up: its slot goes
// to the head of the queue, and the worker's own waiting input queues behind
// it, instead of reusing the slot the failed turn held.
func TestAgyFailedStandaloneCompactionSendReleasesItsSlotToTheQueue(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	idle, pIdle := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "idle", Tier: "agy.small", Authority: "read-only"})
	pIdle.reply("idle done")
	eventually(t, "first worker idle and slot free", func() bool {
		return h.state(idle).Status == StatusIdle && h.runner.turnGate().active(BackendAgy) == 0
	})
	_, pBusy := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "busy", Tier: "agy.small", Authority: "read-only"})
	resume := false
	if result := h.runner.Compact(h.record(idle).WSKey, "", &resume); result.Status != "queued" {
		t.Fatalf("compact result = %+v", result)
	}
	eventually(t, "compaction queued behind the busy worker", func() bool { return h.state(idle).QueuePosition == 1 })
	if _, err := h.runner.Send(idle, "next"); err != nil {
		t.Fatal(err)
	}
	third := spawnAgyWorker(h, "third")
	eventually(t, "the third worker queued behind the compaction", func() bool { return h.state(third).QueuePosition == 2 })
	starts := h.backend.startCount()
	h.backend.setFailSends(1)
	pBusy.reply("busy done")
	// The compaction's send fails; the slot it was granted goes on to the
	// third worker at once.
	p3 := h.backend.waitProc(t, starts)
	p3.nextSent(t)
	eventually(t, "the third worker runs on the slot the failed compaction gave up", func() bool {
		return h.state(third).QueuePosition == 0 && h.runner.turnGate().active(BackendAgy) == 1
	})
	eventually(t, "the worker's own input queued behind the third", func() bool { return h.state(idle).QueuePosition == 1 })
	if len(pIdle.sent) != 0 {
		t.Fatalf("the worker's input was sent on the failed compaction's slot: %v", pIdle.sent)
	}
	p3.reply("third done")
	if sent := pIdle.nextSent(t); !strings.Contains(sent, "next") {
		t.Fatalf("the worker's input = %q", sent)
	}
	pIdle.reply("next done")
	eventually(t, "everything released", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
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

// A worker rejoined with an open turn counts live before its token is
// restored; its ws tool call, of the generation the restored token carries,
// still releases the slot.
func TestAgyRestoredWorkersToolCallReleasesTheReplayedTurnsSlot(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendAgy, true)
	h.runner.Close()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id, _ := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	eventually(t, "the running turn counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })
	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	eventually(t, "the replayed turn counted again", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })
	eventually(t, "the restored worker's token registered", func() bool { return h.runner.mcpGen(id) != 0 })
	gen := h.runner.mcpGen(id)
	call := h.runner.BeginMCPCall(id, gen)
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a call of the restored process was ignored: active = %d, want 0", got)
	}
	call.Ready(context.Background())
	call.End()
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the reply must count the turn again: %d", got)
	}
}

// A failed holder status makes the next heartbeat check the rejoin again;
// the bearer it restored stays, so the generation the replayed turn adopted
// is still the one the process's calls carry.
func TestAgyRestoredWorkersBearerIsNotRestoredAgainByAStatusRetry(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendAgy, true)
	h.runner.Close()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id, _ := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	eventually(t, "the running turn counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })
	h.runner.Close()
	h.holders.restart()
	h.opts.heartbeat = time.Hour
	h.holders.mu.Lock()
	h.holders.statusFails = 1
	h.holders.mu.Unlock()
	h.startAt("http://127.0.0.1:1")
	eventually(t, "the restored worker's token registered", func() bool { return h.runner.mcpGen(id) != 0 })
	first := h.runner.mcpGen(id)
	call := h.runner.BeginMCPCall(id, first)
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a call of the restored process was ignored: active = %d", got)
	}
	call.Ready(context.Background())
	call.End()
	// The holder's status failed once: the heartbeat asks again.
	c := h.runner.conv(id)
	// The failed status resets replayAsked from its own goroutine, after the
	// failure is taken: a beat before that exits early and retries nothing.
	eventually(t, "the failed status taken and its reset applied", func() bool {
		h.holders.mu.Lock()
		taken := h.holders.statusFails == 0
		h.holders.mu.Unlock()
		asked := true
		c.do(func() { asked = c.replayAsked })
		return taken && !asked
	})
	h.holders.mu.Lock()
	statuses := h.holders.statusCalls
	h.holders.mu.Unlock()
	c.do(c.heartbeat)
	eventually(t, "the beat asked the holder's status again", func() bool {
		h.holders.mu.Lock()
		defer h.holders.mu.Unlock()
		return h.holders.statusCalls > statuses
	})
	if got := h.runner.mcpGen(id); got != first {
		t.Fatalf("the retry restored the bearer again: generation %d -> %d", first, got)
	}
	call = h.runner.BeginMCPCall(id, h.runner.mcpGen(id))
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a call after the status retry was ignored: active = %d", got)
	}
	call.Ready(context.Background())
	call.End()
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

	call := h.runner.BeginMCPCall(id, h.runner.mcpGen(id))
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

	call := h.runner.BeginMCPCall(first, h.runner.mcpGen(first))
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

// TestAgyStartupHoldsWorkerAdmissionUntilHolderReplayRebuiltTheCount pins the
// startup ordering itself: the first holder scan is done (the scan gate is
// open) but the replay of an agy worker's holder has not reached the runner,
// and that replay is the only thing that shows the worker's turn (its record
// holds no open turn; the ring lost records). A second worker that asks for a
// turn in that window must neither start nor take a place in the queue until
// the replay has been counted; then it waits behind the replayed turn.
func TestAgyStartupHoldsWorkerAdmissionUntilHolderReplayRebuiltTheCount(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 0, false, "", "")
	defer r.release()
	if got := r.h.holders.opCount("launch"); got != r.launches {
		t.Fatalf("a worker started a process while the replay was not counted: launches %d -> %d", r.launches, got)
	}
	if pos := r.h.state(r.second).QueuePosition; pos != 0 {
		t.Fatalf("a held worker took queue place %d before the count was rebuilt", pos)
	}
	if got := r.h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("active = %d before the replay reached the runner, want 0 (the test needs a turn only the replay shows)", got)
	}

	r.release()
	eventually(t, "the replayed turn counted and the held worker queued behind it", func() bool {
		return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
	})
	if got := r.h.holders.opCount("launch"); got != r.launches {
		t.Fatalf("the held worker started beside the replayed turn: launches %d -> %d", r.launches, got)
	}
}

const (
	rejoinRefused = "refused"
	// rejoinStuck refuses the attach as well, and the holder cannot be ended.
	rejoinStuck  = "stuck"
	rejoinNoExec = "noexec"
)

// attachRefusingBackend starts what it wraps, but fails an attach to a held
// process (a rejoin).
type attachRefusingBackend struct{ Backend }

func (b attachRefusingBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.Holder != nil && spec.Holder.id != "" {
		return nil, errors.New("attach refused")
	}
	return b.Backend.Start(ctx, spec)
}

// agyUnresolvedReplay is a daemon that restarted with a cap of 1: the first
// holder scan is done, a worker's replay (the only thing that shows its turn)
// is held back by the test, and a second worker's input waits.
type agyUnresolvedReplay struct {
	h             *leadHarness
	first, second string
	holder        string
	launches      int
	release       func()
	stopFirst     func()
}

// agyReplayAwake, when set, is the keep-awake backend the restarted runner of
// startAgyUnresolvedReplay runs over, with the setting on.
var agyReplayAwake *fakeAwake

// agyReplayPrep, when set, runs on the first worker's holder just before the
// restarted runner of startAgyUnresolvedReplay starts.
var agyReplayPrep func(h *leadHarness, holder string)

// agyReplayScanGate, when set, makes startAgyUnresolvedReplay hold the
// restarted runner's first holder scan and return as soon as the scan is
// reached, before it is done: the test releases it.
var agyReplayScanGate *struct {
	entered <-chan struct{}
	release func()
}

// startAgyUnresolvedReplay builds it. wait, when above 0, is the replay wait
// of the restarted daemon; blockFirst blocks the first worker's loop (as
// holder I/O would) until stopFirst or the test's end; restartCap, when set,
// is the cap the restarted daemon reads; rejoin "refused" makes the
// restarted daemon's backend refuse every attach to a held process, and
// "noexec" makes it find no agy executable (an attach needs none).
func startAgyUnresolvedReplay(t *testing.T, wait time.Duration, blockFirst bool, restartCap, rejoin string, edit ...func(*Record)) *agyUnresolvedReplay {
	t.Helper()
	h, _ := workerRecoveryHarness(t, BackendAgy, true)
	h.runner.Close()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	first, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "second", Tier: "agy.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	second := agentID(res.Address)
	eventually(t, "the second worker queued behind the first", func() bool { return h.state(second).QueuePosition == 1 })

	h.runner.Close()
	h.holders.restart()
	// The first worker's record shows no open turn; its holder's replay loses
	// records, and only the replay shows that a turn runs.
	dir := wsdashboard.SessionDir(h.dir, first)
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(edit) == 0 {
		rec.TurnOpen, rec.TurnStartedAt, rec.TurnStartSeq = false, 0, 0
	} else {
		// The record is kept as it was (an open turn), but for the edit.
		if !rec.TurnOpen {
			t.Fatal("the first worker's record shows no open turn to keep")
		}
		edit[0](&rec)
	}
	if err := writeRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	if restartCap != "" {
		if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, restartCap, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	h.holders.gapOnReplay(holder, 1, 2)
	h.holders.mu.Lock()
	h.holders.replayGate = make(chan struct{})
	gate := h.holders.replayGate
	h.holders.mu.Unlock()
	var once sync.Once
	r := &agyUnresolvedReplay{h: h, first: first, second: second, holder: holder, launches: h.holders.opCount("launch"),
		release: func() { once.Do(func() { close(gate) }) }}
	if wait > 0 {
		old := replayCountWait
		replayCountWait = wait
		t.Cleanup(func() { replayCountWait = old })
	}
	r.stopFirst = func() {}
	switch rejoin {
	case rejoinRefused, rejoinStuck:
		if rejoin == rejoinStuck {
			h.holders.mu.Lock()
			h.holders.stopErr = errors.New("holder: stop failed")
			h.holders.mu.Unlock()
		}
		reg := h.opts.Backends[BackendAgy]
		reg.Backend = attachRefusingBackend{reg.Backend}
		h.opts.Backends[BackendAgy] = reg
	case rejoinNoExec:
		reg := h.opts.Backends[BackendAgy]
		reg.Backend = AgyBackend{}
		h.opts.Backends[BackendAgy] = reg
		setLookPath(t, func(file string) (string, error) {
			if file == "agy" {
				return "", errors.New("executable file not found")
			}
			return file, nil
		})
	}
	if agyReplayPrep != nil {
		agyReplayPrep(h, holder)
	}
	if agyReplayAwake != nil {
		h.opts.keepAwake = agyReplayAwake
		setKeepAwake(t, h.opts.Config, "true")
	}
	if agyReplayScanGate != nil {
		agyReplayScanGate.entered, agyReplayScanGate.release = h.gateScan()
		t.Cleanup(agyReplayScanGate.release)
	}
	h.startAt("http://127.0.0.1:1")
	if agyReplayAwake != nil {
		h.runner.ReloadGlobalConfig()
	}
	if agyReplayScanGate != nil {
		select {
		case <-agyReplayScanGate.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the gated holder scan")
		}
		return r
	}
	eventually(t, "the first holder scan done", func() bool { return h.runner.scanDone() })
	if blockFirst {
		c := h.runner.conv(first)
		stop := make(chan struct{})
		started := make(chan struct{})
		go c.do(func() { close(started); <-stop })
		<-started
		var once sync.Once
		r.stopFirst = func() { once.Do(func() { close(stop) }) }
		t.Cleanup(r.stopFirst)
		return r
	}
	// The scan's own pass kicks the second worker, whose input still waits:
	// that is the admission the replay must come before. A start that was
	// going to happen has by now (the loops answer, after a settling pause).
	time.Sleep(300 * time.Millisecond)
	h.runner.conv(second).do(func() {})
	h.runner.conv(first).do(func() {})
	return r
}

// The wait for the replays has a real deadline: when it passes while a
// replay is still unresolved, admission opens and the unresolved turn counts
// as running, so a finite-cap worker queues instead of starting beside it.
// With the first conversation's loop blocked as well (holder I/O), the
// deadline still holds.
func TestAgyStartupDeadlineOpensAdmissionAndCountsAnUnresolvedReplay(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		name := "replay never arrives"
		if blocked {
			name = "first conversation's loop blocked"
		}
		t.Run(name, func(t *testing.T) {
			r := startAgyUnresolvedReplay(t, 700*time.Millisecond, blocked, "", "")
			defer r.release()
			eventually(t, "admission opened at the deadline and the unresolved replay counted", func() bool {
				return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
			})
			if got := r.h.holders.opCount("launch"); got != r.launches {
				t.Fatalf("the worker started beside an unresolved replay: launches %d -> %d", r.launches, got)
			}
			// The replay arrives later and shows the turn: it holds the one
			// unit, and its end frees it for the waiting worker.
			r.stopFirst()
			r.release()
			time.Sleep(300 * time.Millisecond)
			if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
				t.Fatalf("the replayed turn holds %d units after the assumption, want 1", got)
			}
			completeRecoveryWorker(t, r.h, BackendAgy, r.holder)
			eventually(t, "the replayed turn's end frees the slot for the waiting worker", func() bool {
				return r.h.state(r.second).QueuePosition == 0 && r.h.holders.opCount("launch") == r.launches+1
			})
		})
	}
}

// The hold on admissions is for finite caps only (S15): a worker whose cap is
// 0 starts at once, while the replay that rebuilds the count is unresolved.
func TestAgyStartupHoldLeavesAnUnlimitedWorkerAlone(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 0, false, "0", "")
	defer r.release()
	eventually(t, "the unlimited worker started during the hold", func() bool {
		return r.h.holders.opCount("launch") == r.launches+1
	})
}

// A worker whose record keeps an open turn, and whose rejoin fails (the
// attach is refused), has no process to end that turn once its holder is
// ended by the first scan: the turn is then recorded as failed by the rejoin, as a dead
// holder's is, it holds no slot, and the worker waiting behind it starts
// (cap 1).
func TestAgyFailedRejoinOfAnOpenTurnReleasesItsSlotToTheQueue(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 0, false, "", rejoinRefused, func(*Record) {})
	defer r.release()
	eventually(t, "the holder ended and the queued worker started", func() bool {
		return r.h.state(r.second).QueuePosition == 0 && r.h.holders.opCount("launch") == r.launches+1
	})
	if got := r.h.holders.opCount("stop " + r.holder); got != 1 {
		t.Fatalf("the failed rejoin's holder was stopped %d times, want 1", got)
	}
	rec, err := readRecord(wsdashboard.SessionDir(r.h.dir, r.first))
	if err != nil {
		t.Fatal(err)
	}
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || !strings.Contains(rec.LastTurn.Result.Error, "rejoin: attach refused") {
		t.Fatalf("the lost turn is not recorded as failed by the rejoin: open=%v last=%+v", rec.TurnOpen, rec.LastTurn)
	}
	// The page's turn ends with the record's: startup showed the restored
	// turn as running, and nothing else ends it.
	c := r.h.runner.conv(r.first)
	var started int64
	c.do(func() { started = c.live.st.Snapshot(time.Now().UnixMilli()).Lead.TurnStartedAt })
	if started != 0 {
		t.Fatalf("the live snapshot still shows the lost turn running since %d", started)
	}
}

// A failed attach proves nothing about the holder: while it is listed and
// cannot be ended, its process may run a turn, so it counts toward the cap
// and the open turn is not recorded as interrupted. The worker queued behind
// it waits. Both staging variants: a record with an open turn, and one with
// none (the replay is what would show it).
func TestAgyFailedRejoinCountsALiveHolderUntilItIsEnded(t *testing.T) {
	for _, open := range []bool{true, false} {
		name := "record without an open turn"
		var edit []func(*Record)
		if open {
			name = "record with an open turn"
			edit = []func(*Record){func(*Record) {}}
		}
		t.Run(name, func(t *testing.T) {
			r := startAgyUnresolvedReplay(t, 0, false, "", rejoinStuck, edit...)
			defer r.release()
			eventually(t, "the live holder counted and the queued worker waiting", func() bool {
				return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
			})
			time.Sleep(500 * time.Millisecond)
			if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
				t.Fatalf("the live holder holds %d units, want 1", got)
			}
			if got := r.h.holders.opCount("launch"); got != r.launches {
				t.Fatalf("a worker started beside a live holder: launches %d -> %d", r.launches, got)
			}
			rec, err := readRecord(wsdashboard.SessionDir(r.h.dir, r.first))
			if err != nil {
				t.Fatal(err)
			}
			if open && (!rec.TurnOpen || (rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnFailed)) {
				t.Fatalf("a turn of a holder still alive was recorded as lost: open=%v last=%+v", rec.TurnOpen, rec.LastTurn)
			}
		})
	}
}

// Only a harness with a turn cap counts a failed rejoin's holder and defers
// the lost turn until it is ended: a worker of any other harness ends its
// recovery at the first scan (checkReattach), failing the open turn at once,
// and leaves the holder to the worker's next start, which ends it first.
func TestFailedRejoinOfAWorkerWithoutATurnCapEndsItsRecoveryAtTheScan(t *testing.T) {
	for _, pending := range []bool{false, true} {
		name := "open turn"
		if pending {
			name = "no open turn, input waiting"
		}
		t.Run(name, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendCodex)
			h.runner.Close()
			h.startAt("http://127.0.0.1:1")
			id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
			h.runner.Close()
			h.holders.restart()
			if pending {
				// A standalone conversation persists no open turn; its running
				// turn's holder is the only sign, and more input waits.
				dir := wsdashboard.SessionDir(h.dir, id)
				rec, err := readRecord(dir)
				if err != nil {
					t.Fatal(err)
				}
				rec.TurnOpen, rec.TurnStartedAt, rec.TurnStartSeq = false, 0, 0
				rec.Queued = []QueuedInput{{Text: "next"}}
				if err := writeRecord(dir, rec); err != nil {
					t.Fatal(err)
				}
			}
			launches := h.holders.opCount("launch")
			reg := h.opts.Backends[BackendCodex]
			reg.Backend = attachRefusingBackend{reg.Backend}
			h.opts.Backends[BackendCodex] = reg
			h.startAt("http://127.0.0.1:1")
			wait(t, "the first holder scan", h.runner.rejoined)
			conv := h.runner.conv(id)
			if pending {
				// The queued input starts the worker, which ends the holder first.
				eventually(t, "the next start ended the holder and launched", func() bool {
					return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == launches+1
				})
				return
			}
			eventually(t, "the failed rejoin ended the recovery", func() bool {
				var replaying, turn bool
				conv.do(func() { replaying, turn = conv.replaying, conv.turn })
				rec := h.record(id)
				return !replaying && !turn && !rec.TurnOpen && rec.LastTurn != nil &&
					rec.LastTurn.Result.Status == TurnFailed && strings.Contains(rec.LastTurn.Result.Error, "rejoin: attach refused")
			})
			conv.do(func() {})
			if got := h.holders.opCount("stop " + holder); got != 0 {
				t.Fatalf("a harness with no turn cap ended the holder with no start asking: stopped %d times", got)
			}
			if got := h.holders.opCount("launch"); got != launches {
				t.Fatalf("a process started with nothing to run: launches %d -> %d", launches, got)
			}
		})
	}
}

// A holder a failed rejoin left that could not be ended is tried again at a
// heartbeat: once it ends, the turn is lost, and the worker waiting behind
// it starts.
func TestAgyFailedRejoinRetriesAHolderItCouldNotEnd(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 0, false, "", rejoinStuck, func(*Record) {})
	defer r.release()
	eventually(t, "the live holder counted and the queued worker waiting", func() bool {
		return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
	})
	r.h.holders.mu.Lock()
	r.h.holders.stopErr = nil
	r.h.holders.mu.Unlock()
	c := r.h.runner.conv(r.first)
	c.do(c.heartbeat)
	eventually(t, "the holder ended at the beat and the queued worker started", func() bool {
		return r.h.holders.opCount("launch") == r.launches+1 && r.h.state(r.second).QueuePosition == 0
	})
	rec, err := readRecord(wsdashboard.SessionDir(r.h.dir, r.first))
	if err != nil {
		t.Fatal(err)
	}
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || !strings.Contains(rec.LastTurn.Result.Error, "rejoin: attach refused") {
		t.Fatalf("the lost turn is not recorded as failed by the rejoin: open=%v last=%+v", rec.TurnOpen, rec.LastTurn)
	}
}

// A finite-cap worker whose admission reads the startup hold set must be woken
// when the hold opens, even when the open runs between its read of the hold
// and anything it does next (a worker spawned after the scan's snapshot).
func TestAgyAdmissionThatReadTheHoldIsWokenWhenItOpens(t *testing.T) {
	// Registered before the harness, so it runs after the harness stops its
	// runner (cleanups run last-in first): a worker still being admitted
	// there keeps the hook until then, and no later test inherits it.
	t.Cleanup(func() { admitHoldHook = nil })
	h, _ := agyGateHarness(t, "1")
	h.runner.countHold.Store(true)
	var once sync.Once
	admitHoldHook = func() {
		once.Do(func() {
			h.runner.countHold.Store(false)
			h.runner.wakeHeldBack(nil)
		})
	}
	procs := h.backend.startCount()
	spawnAgyWorker(h, "one")
	eventually(t, "the worker started after the hold opened", func() bool { return h.backend.startCount() == procs+1 })
}

// The steers an open turn never took stay with the conversation across a
// failed rejoin and block its next turn (canKick). Once the holder is ended
// they are queued again, so the worker starts.
func TestAgyFailedRejoinRequeuesTheSteersOfTheLostTurn(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 0, false, "", rejoinRefused, func(rec *Record) {
		rec.Steered = []steeredReport{{Text: "steered note", Seq: 1}}
		rec.SteerSeq = 1
	})
	defer r.release()
	c := r.h.runner.conv(r.first)
	// Each start the fake backend gets waits for an agy initialize no one
	// answers (5s), so the second launch is the first worker's own start
	// finishing and the slot passing on: two launches mean the first worker
	// started, one means it stayed blocked by its steers.
	deadline := time.Now().Add(30 * time.Second)
	for r.h.holders.opCount("launch") < r.launches+2 {
		if time.Now().After(deadline) {
			steers := -1
			c.do(func() { steers = len(c.steered) })
			t.Fatalf("the first worker never started: launches %d -> %d, steers still held: %d", r.launches, r.h.holders.opCount("launch"), steers)
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.do(func() {
		if len(c.steered) != 0 {
			t.Errorf("the lost turn's steers were not requeued: %d held", len(c.steered))
		}
	})
}

// A rejoin that finds no process (the attach is refused) has no replay to
// wait for: the deadline counts nothing for it. Its holder, whose process
// could still run a turn the count does not show, is ended by the first scan,
// and the worker whose input waits can start its own process.
func TestAgyStartupDeadlineCountsNothingForAWorkerWhoseRejoinFailed(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 700*time.Millisecond, false, "", rejoinRefused)
	defer r.release()
	time.Sleep(1500 * time.Millisecond) // the deadline passes
	r.h.runner.conv(r.first).do(func() {
		if r.h.runner.conv(r.first).replaying {
			t.Error("a failed rejoin left the conversation replaying")
		}
	})
	if got := r.h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a worker with no process holds %d units after the deadline", got)
	}
	if got := r.h.holders.opCount("stop " + r.holder); got != 1 {
		t.Fatalf("the holder of a failed rejoin was stopped %d times, want 1 (it may run a turn nothing counts)", got)
	}
	eventually(t, "the waiting worker started once the holder was ended", func() bool {
		return r.h.state(r.second).QueuePosition == 0 && r.h.holders.opCount("launch") == r.launches+1
	})
}

// A rejoin does not need the agy executable (it attaches to the running
// process and executes nothing): with it gone at startup, the held process is
// still the worker's, its unresolved replay counts at the deadline, and the
// worker waiting behind it queues instead of running beside a live turn.
func TestAgyRejoinOfAHeldProcessNeedsNoExecutable(t *testing.T) {
	r := startAgyUnresolvedReplay(t, 700*time.Millisecond, false, "", rejoinNoExec)
	defer r.release()
	eventually(t, "the held process counted at the deadline", func() bool {
		return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
	})
	if got := r.h.holders.opCount("launch"); got != r.launches {
		t.Fatalf("a worker started beside the held process: launches %d -> %d", r.launches, got)
	}
	if got := r.h.holders.opCount("stop " + r.holder); got != 0 {
		t.Fatalf("the held process was stopped %d times", got)
	}
}

// TestAgyToolCallDuringThePromptSendReleasesTheSlot: a harness may call a ws
// tool while the send of its prompt has not returned (the loop writes records
// after it). The call counts against the turn that is being sent, so its
// slot goes back at once.
func TestAgyToolCallDuringThePromptSendReleasesTheSlot(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	var once sync.Once
	var call *MCPCall
	seen := -1
	h.backend.mu.Lock()
	h.backend.sendHook = func(string) {
		once.Do(func() {
			for _, st := range h.runner.List() {
				if st.Backend == BackendAgy && !st.Lead {
					call = h.runner.BeginMCPCall(st.ID, h.runner.mcpGen(st.ID))
					seen = h.runner.turnGate().active(BackendAgy)
				}
			}
		})
	}
	h.backend.mu.Unlock()
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	if call == nil {
		t.Fatal("the send hook never ran")
	}
	if seen != 0 {
		t.Fatalf("a call made during the send kept the slot: active = %d, want 0", seen)
	}
	call.Ready(context.Background())
	call.End()
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the reply must count the turn again: active = %d", got)
	}
	p.reply("one done")
	eventually(t, "the slot freed once", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })
	_ = id
}

// TestAgyQueuedWorkerKeepsItsCapAcrossRetriesAndReadsItAgainAtARestart: a
// queued worker's retries read no layered config (the cap was read once for
// its process); a restarted process reads it again.
func TestAgyQueuedWorkerKeepsItsCapAcrossRetriesAndReadsItAgainAtARestart(t *testing.T) {
	h, _ := agyGateHarness(t, "1")
	_, p1 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "one", Tier: "agy.small", Authority: "read-only"})
	procs := h.backend.startCount()
	second := spawnAgyWorker(h, "two")
	eventually(t, "second queued", func() bool { return h.state(second).QueuePosition == 1 })

	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "0", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	// Retries of the queued admission (the loop is woken as a move of the
	// queue wakes it) do not read the file again.
	c := h.runner.conv(second)
	for i := 0; i < 3; i++ {
		c.signalSlot()
		c.do(func() {})
	}
	if got := h.state(second).QueuePosition; got != 1 || h.backend.startCount() != procs {
		t.Fatalf("a retry re-read the cap: position %d, starts %d -> %d", got, procs, h.backend.startCount())
	}
	p1.reply("one done")
	p2 := h.backend.waitProc(t, procs)
	p2.nextSent(t)
	p2.reply("two done")
	eventually(t, "idle", func() bool { return h.runner.turnGate().active(BackendAgy) == 0 })

	// Another worker's turn runs (count 1). The config now allows 3, but this
	// worker's process read 1: its next turn queues until the process
	// restarts and reads the config again.
	_, p3 := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "three", Tier: "agy.small", Authority: "read-only"})
	_ = p3
	if err := resolver.Set(wsconfig.ItemAgyMaxConcurrentTurns, "3", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.Send(second, "next"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the next turn queued under the cap read before", func() bool { return h.state(second).QueuePosition == 1 })
	c.do(func() {
		if err := c.restartProcess(); err != nil {
			t.Errorf("restart: %v", err)
		}
	})
	eventually(t, "the restarted process read the new cap and the turn started", func() bool { return h.state(second).QueuePosition == 0 && h.runner.turnGate().active(BackendAgy) == 2 })
}

// TestResolveMCPTokenBindsAProcessGenerationThatAReplacementChanges: the
// generation a connection's hello carries is the one of the token it
// resolved; a replacement process draws a new token, so a request that
// resolved before it carries a generation the successor's turn does not.
func TestResolveMCPTokenBindsAProcessGenerationThatAReplacementChanges(t *testing.T) {
	r := &Runner{endpoint: "http://127.0.0.1:1"}
	first := r.attachMCP("conv", "", nil, "", 1, BackendAgy)
	first.Started(nil, 1)
	h1, _, ok := r.ResolveMCPToken(first.Token)
	if !ok || h1.Conversation != "conv" || h1.ProcessGen == 0 {
		t.Fatalf("first hello = %+v, ok %v", h1, ok)
	}
	second := r.attachMCP("conv", "", nil, "", 1, BackendAgy)
	second.Started(nil, 1)
	h2, _, ok := r.ResolveMCPToken(second.Token)
	if !ok || h2.ProcessGen == h1.ProcessGen || h2.ProcessGen == 0 {
		t.Fatalf("second hello generation %d must differ from the first's %d", h2.ProcessGen, h1.ProcessGen)
	}
	if got := r.mcpGen("conv"); got != h2.ProcessGen {
		t.Fatalf("current generation = %d, want %d", got, h2.ProcessGen)
	}
	if _, _, ok := r.ResolveMCPToken(first.Token); ok {
		t.Fatal("the replaced process's token still resolves")
	}
}

// A late request of a replaced process, with its older generation, releases
// nothing of the successor's running turn.
func TestAgyLeadToolCallOfAReplacedProcessGenerationLeavesTheSlot(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "p1")
	holder := h.holder(id)
	eventually(t, "p1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	eventually(t, "the lead's turn counted", func() bool { return h.runner.turnGate().active(BackendAgy) == 1 })
	gen := h.runner.mcpGen(id)
	if gen == 0 {
		t.Fatal("the hosted lead has no process generation")
	}
	stale := h.runner.BeginMCPCall(id, gen-1)
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("a request of an older process generation released the slot: active = %d", got)
	}
	stale.Ready(context.Background())
	stale.End()
	if got := h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("a stale call changed the count: %d", got)
	}
	live := h.runner.BeginMCPCall(id, gen)
	if got := h.runner.turnGate().active(BackendAgy); got != 0 {
		t.Fatalf("a call of the running process must release: active = %d", got)
	}
	live.Ready(context.Background())
	live.End()
}

// Both accountings fire when a cap-harness worker's rejoin fails while its
// holder cannot be ended: the keep-awake membership drops at once (the dead
// turn must not hold the machine awake while the scan runs), and the slot stays
// counted (the holder may still run a turn) with the worker queued behind it
// waiting, until the holder is ended.
func TestAgyFailedRejoinDropsKeepAwakeButKeepsTheSlotCounted(t *testing.T) {
	fake := &fakeAwake{}
	agyReplayAwake = fake
	agyReplayScanGate = &struct {
		entered <-chan struct{}
		release func()
	}{}
	t.Cleanup(func() { agyReplayAwake, agyReplayScanGate = nil, nil })
	gate := agyReplayScanGate
	r := startAgyUnresolvedReplay(t, 0, false, "", rejoinStuck, func(*Record) {})
	defer r.release()
	// The scan is still gated: the refused attach already took the worker out
	// of the keep-awake count (it never held the assertion past the failure),
	// its holder is not retired before the scan, and it is counted.
	awaitAwake(t, r.h.runner, fake, 0, false)
	if _, acquires := fake.state(); acquires != 0 {
		t.Fatalf("the failed rejoin took the keep-awake assertion before the scan: acquires=%d", acquires)
	}
	if got := r.h.holders.opCount("stop " + r.holder); got != 0 {
		t.Fatalf("the holder was stopped before the scan: stops=%d", got)
	}
	if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the failed rejoin's holder is not counted before the scan: active=%d", got)
	}
	gate.release()
	wait(t, "the holder scan", r.h.runner.rejoined)
	eventually(t, "the stuck holder's stop retried", func() bool { return r.h.holders.opCount("stop "+r.holder) >= 1 })
	eventually(t, "the live holder counted and the queued worker waiting", func() bool {
		return r.h.runner.turnGate().active(BackendAgy) == 1 && r.h.state(r.second).QueuePosition == 1
	})
	// Stays so past the heartbeat's retries of the stuck holder.
	r.h.runner.conv(r.first).do(func() {})
	if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the failed rejoin's holder stopped counting: active=%d", got)
	}
	if n := r.h.runner.awake.Members(); n != 0 {
		t.Fatalf("the failed rejoin's turn is a keep-awake member: %d", n)
	}
	if _, acquires := fake.state(); acquires != 0 {
		t.Fatalf("the failed rejoin took the keep-awake assertion: acquires=%d", acquires)
	}
}

// A holder the last scan could not read the registration of (Incomplete) may
// run unlisted: its absence from the listing is not proof it exited, so a
// failed rejoin's holder stays counted and in the record, and nothing starts
// beside it, until a complete scan shows it gone.
func TestAgyIncompleteScanDoesNotCountAFailedRejoinsHolderGone(t *testing.T) {
	agyReplayPrep = func(h *leadHarness, holder string) {
		h.holders.set(func() { h.holders.holders[holder].unlisted, h.holders.incomplete = true, true })
	}
	t.Cleanup(func() { agyReplayPrep = nil })
	r := startAgyUnresolvedReplay(t, 500*time.Millisecond, false, "", rejoinRefused, func(*Record) {})
	defer r.release()
	c := r.h.runner.conv(r.first)
	c.do(func() {})
	time.Sleep(200 * time.Millisecond) // a few beats' retries
	c.do(func() {})
	if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the unlisted holder stopped counting: active=%d", got)
	}
	if got := r.h.holders.opCount("launch"); got != r.launches {
		t.Fatalf("a process started beside a holder the scan could not read: launches %d -> %d", r.launches, got)
	}
	if rec := r.h.record(r.first); rec.HolderID != r.holder || !rec.TurnOpen {
		t.Fatalf("the record forgot the holder or its turn: holder=%q open=%v", rec.HolderID, rec.TurnOpen)
	}
	if st := r.h.state(r.second); st.QueuePosition != 1 {
		t.Fatalf("the queued worker was admitted: %+v", st)
	}
	// A later complete scan shows the holder absent: now it is gone.
	r.h.holders.set(func() { r.h.holders.incomplete = false })
	eventually(t, "the holder known gone and the queued worker started", func() bool {
		return r.h.holders.opCount("launch") == r.launches+1 && r.h.state(r.second).QueuePosition == 0
	})
	if rec := r.h.record(r.first); rec.HolderID != "" || rec.TurnOpen {
		t.Fatalf("the gone holder stayed in the record: holder=%q open=%v", rec.HolderID, rec.TurnOpen)
	}
}

// The same holds for a rejoin whose transport attached: a holder absent from
// the first scan's incomplete listing is not a process that ended, so its
// unresolved replay keeps counting and nothing starts beside it, until a
// complete scan lacks it.
func TestAgyIncompleteScanDoesNotEndARejoinedHoldersTurn(t *testing.T) {
	agyReplayPrep = func(h *leadHarness, holder string) {
		h.holders.set(func() { h.holders.holders[holder].unlisted, h.holders.incomplete = true, true })
	}
	t.Cleanup(func() { agyReplayPrep = nil })
	r := startAgyUnresolvedReplay(t, 500*time.Millisecond, false, "", "", func(*Record) {})
	defer r.release()
	c := r.h.runner.conv(r.first)
	c.do(func() {})
	time.Sleep(200 * time.Millisecond)
	c.do(func() {})
	if got := r.h.runner.turnGate().active(BackendAgy); got != 1 {
		t.Fatalf("the unlisted holder's turn stopped counting: active=%d", got)
	}
	if got := r.h.holders.opCount("launch"); got != r.launches {
		t.Fatalf("a process started beside a holder the scan could not read: launches %d -> %d", r.launches, got)
	}
	if rec := r.h.record(r.first); rec.HolderID != r.holder || !rec.TurnOpen {
		t.Fatalf("the record forgot the holder or its turn: holder=%q open=%v", rec.HolderID, rec.TurnOpen)
	}
	r.h.holders.set(func() { r.h.holders.incomplete = false })
	eventually(t, "the holder known gone and the queued worker started", func() bool {
		return r.h.holders.opCount("launch") == r.launches+1 && r.h.state(r.second).QueuePosition == 0
	})
}

// A held agy worker that owns a live exec job keeps holding its done report
// when a child's report opens its successor turn: the held turn is superseded
// by the successor, which reports later, not published at the successor's
// send.
func TestAgyHeldWorkerKeepsItsReportForALiveExecJobAtAChildReport(t *testing.T) {
	h, got := workerRecoveryHarness(t, BackendAgy)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	jobs.set(id, 1)
	h.runner.ExecJobsChanged()
	completeRecoveryWorker(t, h, BackendAgy, holder)
	c := h.runner.conv(id)
	eventually(t, "the done turn held for the live job", func() bool {
		var held bool
		c.do(func() { held = c.heldRes != nil })
		return held
	})
	c.do(func() {
		c.update(func(rec *Record) { rec.Reports = append(rec.Reports, "child result") })
		c.signalInbox()
	})
	eventually(t, "the child report's successor turn", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	c.do(func() {})
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("the held report was published at the successor's send while its exec job runs: %+v", reps)
	}
}

package wsagent

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgentSpawnHostedWorkerRows(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.Now = time.Now
	host := &summarySnapshotHost{}
	h.opts.LiveHost = host
	backend := &fakeBackend{}
	h.opts.Backends[BackendCodex] = BackendRegistration{Backend: backend, Permission: builtinPermission(BackendCodex), Lifecycle: builtinLifecycle(BackendCodex), LeadProfile: LeadProfileCodex, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex)}
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "codex-small", BackendCodex, "high"); err != nil {
		t.Fatal(err)
	}
	h.start()
	h.runner.SetEndpoint("http://127.0.0.1:1")
	lead := h.lead(BackendClaude, LeadOptions{})
	h.send(lead.ID, "work")
	h.holder(lead.ID)
	res, err := h.runner.AgentSpawn(LeadCaller(lead.ID, h.root, BackendClaude, h.opts.Config), AgentSpawnRequest{Prompt: "work", Tier: "codex.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	proc := backend.waitProc(t, 0)
	proc.nextSent(t)
	waitStatus := func(status string) {
		t.Helper()
		eventually(t, "spawn row "+status, func() bool {
			snap, _ := host.snapshot(wsdashboard.SessionDir(h.dir, lead.ID))
			for _, row := range snap.Agents {
				if row.ID == "pi:"+id && row.Status == status && row.Harness == BackendCodex {
					return true
				}
			}
			return false
		})
	}
	waitStatus(wslive.StatusRunning)
	proc.reply("done")
	waitStatus(wslive.StatusDone)
}

// The hosted Claude lead has no intake-fed live session: only its runner's
// writer can publish these rows. Exercise real spawn/watch/replay plumbing.
func TestHostedLeadSpawnRowsSurviveDaemonReplacement(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{})
	h.send(lead.ID, "work")
	leadHolder := h.holder(lead.ID)
	other := h.lead(BackendClaude, LeadOptions{})
	spawn := func(parent ParentRef, label string) (State, string) {
		t.Helper()
		st, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: label, Label: label, Tier: "small", Parent: &parent})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(st.ID)
		h.holders.out(holder, `{"type":"agent_start"}`)
		return st, holder
	}
	child, childHolder := spawn(ParentRef{Kind: ParentLead, ReplyID: lead.ID}, "worker")
	leaf, leafHolder := spawn(ParentRef{Kind: ParentConversation, ReplyID: child.ID}, "leaf")
	spawn(ParentRef{Kind: ParentLead, ReplyID: other.ID}, "unrelated")
	rows := func() map[string]wslive.Agent {
		out := map[string]wslive.Agent{}
		for _, a := range h.snapshot(lead.ID).Agents {
			out[a.ID] = a
		}
		return out
	}
	waitRows := func(childStatus, leafStatus string) {
		t.Helper()
		wstestutil.Wait(t, "hosted spawn rows", func() (bool, string) {
			r := rows()
			return len(r) == 2 && r["pi:"+child.ID].Status == childStatus && r["pi:"+leaf.ID].Status == leafStatus,
				fmt.Sprintf("rows=%+v", r)
		})
		r := rows()
		if r["pi:"+leaf.ID].ParentID != "pi:"+child.ID || r["pi:"+child.ID].ReplyID != child.ID || r["pi:"+child.ID].AgentKind != wslive.AgentKindPi {
			t.Fatalf("identity/nesting = %+v", r)
		}
	}
	waitRows(wslive.StatusRunning, wslive.StatusRunning)
	// Native feed duplicates preserve native activity, not a second row.
	nativeKey := h.record(child.ID).WSKey // read on the test goroutine: h.record can t.Fatal
	h.runner.conv(lead.ID).do(func() {
		h.runner.conv(lead.ID).apply(wslive.Event{Kind: wslive.KindAgent, AgentID: "native-worker", SessionKey: nativeKey, Caption: strPtr("native activity")})
	})
	waitRows(wslive.StatusRunning, wslive.StatusRunning)
	if a := rows()["pi:"+child.ID]; a.Caption != "native activity" {
		t.Fatalf("native activity lost: %+v", a)
	}
	// Losing the lead harness must not end independently held workers.
	h.holders.exit(leadHolder, 1)
	wstestutil.Wait(t, "lead process exits", func() (bool, string) {
		st := h.state(lead.ID)
		return !st.Process, fmt.Sprintf("process=%v", st.Process)
	})
	waitRows(wslive.StatusRunning, wslive.StatusRunning)

	h.restart()
	waitRows(wslive.StatusRunning, wslive.StatusRunning)
	if snap := h.snapshot(lead.ID); snap.ReplyID != lead.ID || snap.Adapter != BackendClaude {
		t.Fatalf("wrong authoritative snapshot: %+v", snap)
	}
	beforeInputs := len(h.userInputs(childHolder))
	h.holders.out(leafHolder, recoveryWorkerReply("leaf done")...)
	ctx, _ := wstestutil.WaitContext(t)
	if res, err := h.runner.Wait(ctx, leaf.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "leaf done" {
		t.Fatalf("leaf wait = %+v, err=%v", res, err)
	}
	wstestutil.Wait(t, "leaf mail steers running child", func() (bool, string) {
		mails := got.forRecipient(child.ID)
		inputs := h.userInputs(childHolder)
		return len(mails) == 1 && len(inputs) == beforeInputs+1,
			fmt.Sprintf("mails=%d inputs=%q", len(mails), inputs)
	})
	// The stdin write precedes publication; join the loop step before checking
	// its single live row and the absence of a pending journal or completion.
	h.quiesce(child.ID)
	if inputs := h.userInputs(childHolder); len(inputs) != beforeInputs+1 || !strings.Contains(inputs[beforeInputs], "leaf done") {
		t.Fatalf("leaf steer inputs = %q", inputs)
	}
	mailRows := 0
	for _, row := range h.ring(child.ID) {
		if row.Kind == wslive.RingWake && row.Cause == "mail" && row.Source == "mailbox" && strings.Contains(row.Text, "leaf done") {
			mailRows++
		}
	}
	if mailRows != 1 {
		t.Fatalf("leaf steer rows = %d, want 1", mailRows)
	}
	if rec := h.record(child.ID); len(rec.Mail) != 0 || len(rec.Steered) != 0 || !rec.TurnOpen {
		t.Fatalf("child initial turn after steer = %+v", rec)
	}
	if rep := got.forRecipient(child.ID)[0]; rep.recipient != child.ID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+leaf.ID || rep.env.Content != "leaf done" {
		t.Fatalf("leaf child mail = %+v", rep)
	}
	waitRows(wslive.StatusRunning, wslive.StatusDone)
	if leads := got.lead(); len(leads) != 0 {
		t.Fatalf("child mailed lead during initial turn: %+v", leads)
	}
	// Fail the holder while the initial turn is still running after its steer.
	h.holders.exit(childHolder, 1)
	waitRows(wslive.StatusFailed, wslive.StatusDone)
	// A settled failure is durable; losing lastErr on replacement must not
	// turn an open failed worker into a successful row.
	h.restart()
	waitRows(wslive.StatusFailed, wslive.StatusDone)
	h.send(child.ID, "genuine next turn")
	h.holders.out(h.holder(child.ID), `{"type":"agent_start"}`)
	waitRows(wslive.StatusRunning, wslive.StatusDone)
	if meta, ok := h.runner.SessionMeta(child.ID); !ok || !meta.IsChild || !meta.Active || meta.Closed {
		t.Fatalf("running child SessionMeta = %+v, %v", meta, ok)
	}
	if _, err := h.runner.CloseConversation(child.ID); err != nil {
		t.Fatal(err)
	}
	if meta, ok := h.runner.SessionMeta(child.ID); !ok || !meta.IsChild || meta.Active || !meta.Closed {
		t.Fatalf("closed child SessionMeta = %+v, %v", meta, ok)
	}
	waitRows(wslive.StatusDone, wslive.StatusDone)
}

func TestMappedClaudeFailureReachesRecursiveWatchFeedBeforeAnotherUpdate(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	worker, _ := spawnRecoveryWorker(t, h)
	var mu sync.Mutex
	feed := wslive.NewState("intake-lead")
	var terminal []State
	stop := h.runner.Watch(func(st State) {
		if SpawnLead(st, h.runner.Get) != leadParent.ReplyID {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		feed.Apply(SpawnAgentEvent(st, ""), time.Now().UnixMilli())
		if st.Parent != nil && st.Parent.Kind == ParentConversation && st.Status == StatusIdle && st.Held == 0 {
			terminal = append(terminal, st)
		}
	})
	defer stop()
	leaf, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "fail", Tier: "small", Parent: &ParentRef{Kind: ParentConversation, ReplyID: worker.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(leaf.ID)
	h.holders.out(holder, stateLine(HarnessRunning), `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"mapped failure"}`, stateLine(HarnessIdle))
	eventually(t, "one coherent failed descendant emission", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(terminal) > 0
	})
	mu.Lock()
	defer mu.Unlock()
	if len(terminal) != 1 || terminal[0].Error != "mapped failure" {
		t.Fatalf("terminal emission before later updates: %+v", terminal)
	}
	found := false
	for _, row := range feed.Snapshot(time.Now().UnixMilli()).Agents {
		if row.ID == "pi:"+leaf.ID {
			found = true
			if row.Status != wslive.StatusFailed || row.ParentID != "pi:"+worker.ID {
				t.Fatalf("recursive feed lost mapped failure: %+v", row)
			}
		}
	}
	if !found {
		t.Fatal("recursive feed lost failed leaf")
	}
}

func TestHostedSpawnProjectionListsOncePerInvalidationNotPerStreamWrite(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	var mu sync.Mutex
	counts := map[string]int{}
	h.opts.spawnListed = func(id string) {
		mu.Lock()
		counts[id]++
		mu.Unlock()
	}
	count := func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[id]
	}
	h.start()
	lead := h.lead(BackendClaude, LeadOptions{})
	for range 3 {
		worker, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
		if err != nil {
			t.Fatal(err)
		}
		h.holder(worker.ID)
		leaf, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "leaf", Parent: &ParentRef{Kind: ParentConversation, ReplyID: worker.ID}})
		if err != nil {
			t.Fatal(err)
		}
		h.holder(leaf.ID)
	}
	c := h.runner.conv(lead.ID)
	var refreshDelta, streamDelta int
	c.do(func() {
		// Drain pending coalesced wakes and force one complete tree refresh.
		for len(c.spawnC) > 0 {
			<-c.spawnC
		}
		before := count(lead.ID)
		c.spawnDirty, c.spawnNext = true, time.Time{}
		c.live.writeSnapshot()
		refreshDelta = count(lead.ID) - before
		before = count(lead.ID)
		for range 20 {
			c.apply(wslive.Event{Kind: wslive.KindReply, Text: "streaming"})
			c.live.writeSnapshot() // a heartbeat is cheap too
		}
		streamDelta = count(lead.ID) - before
	})
	if refreshDelta != 1 || streamDelta != 0 {
		t.Fatalf("global listings: one refresh=%d, ordinary stream/heartbeat writes=%d", refreshDelta, streamDelta)
	}
}

func TestHostedUsageWakesDoNotRereadClosedSnapshots(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	var reads atomic.Int64
	h.opts.closedSnapshotRead = func(string) { reads.Add(1) }
	h.start()
	lead := h.lead(BackendClaude, LeadOptions{})
	spawn := func() State {
		t.Helper()
		st, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
		if err != nil {
			t.Fatal(err)
		}
		h.holder(st.ID)
		return st
	}
	setUsage := func(id string, tokens int64, rate float64) {
		t.Helper()
		c := h.runner.conv(id)
		c.do(func() {
			c.apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens}, OutputTps: &rate})
		})
	}
	finished, active := spawn(), spawn()
	setUsage(finished.ID, 1200, 10)
	if _, err := h.runner.CloseConversation(finished.ID); err != nil {
		t.Fatal(err)
	}
	if st := h.state(finished.ID); st.ContextTokens == nil || *st.ContextTokens != 1200 {
		t.Fatalf("closed usage = %+v", st)
	}
	before := reads.Load()
	if before != 0 {
		t.Fatalf("closed state retained in memory should need no snapshot reads, got %d", before)
	}
	for i := range 5 {
		setUsage(active.ID, int64(2000+i), float64(20+i))
		eventually(t, "usage-only wake reaches the hosted row", func() bool {
			for _, a := range h.snapshot(lead.ID).Agents {
				if a.ID == "pi:"+active.ID {
					return a.ContextTokens == int64(2000+i) && a.OutputTps == float64(20+i)
				}
			}
			return false
		})
	}
	if got := reads.Load(); got != before {
		t.Fatalf("usage-only wakes reread closed snapshots: %d -> %d", before, got)
	}
}

// Pi sleep/deleted are dashboard presentation labels, not new reducer
// statuses. Pin the projection consumed by both intake and hosted leads.
func TestSpawnAgentEventLegacyStatusContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		st   State
		want string
	}{
		{"closed", State{Status: StatusClosed}, wslive.StatusDone},
		{"closed stale failure", State{Status: StatusClosed, Error: "old failure", Held: 1}, wslive.StatusDone},
		{"idle", State{Status: StatusIdle}, wslive.StatusDone},
		{"held", State{Status: StatusIdle, Held: 1}, wslive.StatusRunning},
		{"held with old error", State{Status: StatusIdle, Held: 1, Error: "old failure"}, wslive.StatusRunning},
		{"held with dead binding", State{Status: StatusIdle, Held: 1, WakeBlocked: true}, wslive.StatusDone},
		{"held with refused wake", State{Status: StatusIdle, Held: 1, WakeBlocked: true, Error: "launch refused"}, wslive.StatusFailed},
		{"actual turn with dead binding", State{Status: StatusRunning, Held: 1, WakeBlocked: true}, wslive.StatusRunning},
		{"running", State{Status: StatusRunning}, wslive.StatusRunning},
		{"failed", State{Status: StatusIdle, Error: "failure"}, wslive.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.st.ID = "child"
			ev := SpawnAgentEvent(tc.st, "child-key")
			if ev.Status != tc.want || ev.AgentKind != wslive.AgentKindPi {
				t.Fatalf("projection = %+v, want legacy status %q", ev, tc.want)
			}
			feed := wslive.NewState("lead-key")
			if _, err := feed.Apply(ev, 100); err != nil {
				t.Fatal(err)
			}
			rows := feed.Snapshot(100).Agents
			if len(rows) != 1 || rows[0].Status != tc.want || rows[0].AgentKind != wslive.AgentKindPi {
				t.Fatalf("snapshot = %+v", rows)
			}
		})
	}
}

func TestSpawnAgentEventCarriesHarnessAndNeutralLabel(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendAgy, BackendClaude, BackendCodex, BackendPi} {
		t.Run(backend, func(t *testing.T) {
			ev := SpawnAgentEvent(State{ID: "child1", Backend: backend, Status: StatusRunning}, "child-key")
			if ev.Harness != backend || ev.AgentKind != wslive.AgentKindPi {
				t.Fatalf("event = %+v, want harness %q and agentKind %q", ev, backend, wslive.AgentKindPi)
			}
			if backend != BackendPi && strings.Contains(ev.Label, "Pi subagent") {
				t.Fatalf("non-Pi default label should not say Pi subagent: %q", ev.Label)
			}
			feed := wslive.NewState("lead-key")
			if _, err := feed.Apply(ev, 100); err != nil {
				t.Fatal(err)
			}
			rows := feed.Snapshot(100).Agents
			if len(rows) != 1 || rows[0].Harness != backend || rows[0].AgentKind != wslive.AgentKindPi {
				t.Fatalf("snapshot = %+v", rows)
			}
		})
	}
}

// TestSpawnAgentEventClearsDroppedThresholdsOnTheParentRow: a child whose
// model changes to a smaller window loses its absolute thresholds (they lie
// beyond the window), so its state holds the new window and no compaction.
// The parent row must follow, not keep the old scale.
func TestSpawnAgentEventClearsDroppedThresholdsOnTheParentRow(t *testing.T) {
	t.Parallel()
	feed := wslive.NewState("lead-key")
	tokens := float64(100_000)
	big := State{ID: "child1", Backend: BackendPi, Status: StatusRunning, ContextTokens: &tokens, ContextWindow: 272_000,
		ContextCompaction: &wslive.UsageCompaction{Soft: 150_000, Hard: 180_000}}
	if _, err := feed.Apply(SpawnAgentEvent(big, "child-key"), 100); err != nil {
		t.Fatal(err)
	}
	if a := feed.Snapshot(100).Agents[0]; a.ContextCompaction == nil || a.ContextCompaction.Hard != 180_000 {
		t.Fatalf("scale not carried: %+v", a)
	}
	small := big
	small.ContextWindow, small.ContextCompaction = 128_000, nil
	if _, err := feed.Apply(SpawnAgentEvent(small, "child-key"), 200); err != nil {
		t.Fatal(err)
	}
	if a := feed.Snapshot(200).Agents[0]; a.ContextWindow != 128_000 || a.ContextCompaction != nil {
		t.Fatalf("parent row kept the old thresholds: %+v / %+v", a, a.ContextCompaction)
	}
}

func strPtr(s string) *string { return &s }

func TestSpawnLeadRejectsUnknownAndCyclicOwnership(t *testing.T) {
	t.Parallel()
	states := map[string]State{
		"child": {ID: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "lead"}},
		"cycle": {ID: "cycle", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "cycle"}},
	}
	get := func(id string) (State, error) {
		if st, ok := states[id]; ok {
			return st, nil
		}
		return State{}, errUnknown
	}
	for parent, want := range map[string]string{"child": "lead", "cycle": "", "missing": ""} {
		if got := SpawnLead(State{ID: "leaf", Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent}}, get); got != want {
			t.Fatalf("parent %s: got %q, want %q", parent, got, want)
		}
	}
}

func TestSpawnAgentEventProjectsHoldingAndAlive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		st          State
		wantStatus  string
		wantHolding bool
		wantAlive   bool
	}{
		{"holding alive", State{Status: StatusIdle, Process: true, Holding: true}, wslive.StatusDone, true, true},
		{"alive idle", State{Status: StatusIdle, Process: true, Holding: false}, wslive.StatusDone, false, true},
		{"asleep", State{Status: StatusIdle, Process: false, Holding: false}, wslive.StatusDone, false, false},
		{"exec waiting without process", State{Status: StatusIdle, LiveExec: true}, wslive.StatusDone, false, true},
		{"closed exec owner", State{Status: StatusClosed, LiveExec: true}, wslive.StatusDone, false, false},
		{"running", State{Status: StatusRunning, Process: true, Holding: false}, wslive.StatusRunning, false, true},
		{"failed alive", State{Status: StatusIdle, Error: "boom", Process: true}, wslive.StatusFailed, false, true},
		{"closed clears liveness", State{Status: StatusClosed, Process: true, Holding: true}, wslive.StatusDone, false, false},
		{"dead binding clears liveness", State{Status: StatusIdle, Process: true, Holding: true, WakeBlocked: true}, wslive.StatusDone, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.st.ID = "child"
			ev := SpawnAgentEvent(tc.st, "child-key")
			if ev.Status != tc.wantStatus || ev.Holding != tc.wantHolding || ev.Alive != tc.wantAlive {
				t.Fatalf("event = %+v, want status=%q holding=%v alive=%v", ev, tc.wantStatus, tc.wantHolding, tc.wantAlive)
			}
		})
	}
}

func TestConvStateHoldingTracksHeldTurn(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	parentID, parentProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "small", Authority: "read-only"})
	childID, childProc := h.agentRunning(h.holderOf(parentID), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
	parentProc.reply("waiting on child")
	eventually(t, "parent holding", func() bool {
		st, err := h.runner.Get(parentID)
		return err == nil && st.Holding && !st.HoldingShell && st.Process
	})
	childProc.reply("child done")
	eventually(t, "parent releases hold", func() bool {
		st, err := h.runner.Get(parentID)
		return err == nil && !st.Holding
	})
	if _, err := h.runner.CloseConversation(childID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.CloseConversation(parentID); err != nil {
		t.Fatal(err)
	}
	if st, err := h.runner.Get(parentID); err != nil || st.Holding || st.Process {
		t.Fatalf("closed parent kept holding/process: %+v, err=%v", st, err)
	}
}

func TestSpawnAgentEventClearsShellHold(t *testing.T) {
	t.Parallel()
	feed := wslive.NewState("lead-key")
	st := State{ID: "child", Status: StatusIdle, Holding: true, HoldingShell: true}
	if _, err := feed.Apply(SpawnAgentEvent(st, "child-key"), 100); err != nil {
		t.Fatal(err)
	}
	snap := feed.Snapshot(100)
	if row := snap.Agents[0]; !row.Holding || !row.HoldingShell {
		t.Fatalf("shell-only hold was lost: %+v", row)
	}
	reopened := wslive.NewState("lead-key")
	reopened.SeedFinished(snap)
	if row := reopened.Snapshot(100).Agents[0]; row.Holding || row.HoldingShell {
		t.Fatalf("live hold was restored from disk: %+v", row)
	}
	st.HoldingShell = false
	if _, err := feed.Apply(SpawnAgentEvent(st, "child-key"), 101); err != nil {
		t.Fatal(err)
	}
	if row := feed.Snapshot(101).Agents[0]; !row.Holding || row.HoldingShell {
		t.Fatalf("child wait kept stale shell-only hold: %+v", row)
	}
}

func TestShellHoldRequiresNoOpenChild(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}}
	child := &conv{rec: Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "parent"}, TurnOpen: true}}
	r.convs["child"] = child
	jobs := map[string]int{"parent": 1}
	r.exec.live.Store(&jobs)
	parent.refreshHolding()
	if !parent.holding || parent.holdingShell {
		t.Fatal("a live shell job hid the open child wait")
	}
	child.rec.TurnOpen = false
	parent.refreshHolding()
	if !parent.holding || !parent.holdingShell {
		t.Fatal("the remaining shell job did not qualify the hold")
	}
}

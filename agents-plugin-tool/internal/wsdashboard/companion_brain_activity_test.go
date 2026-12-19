package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionBrainActivityPriorityAndOwnTurnClearedWhileAggregateBusy(t *testing.T) {
	if testing.Short() {
		t.Skip("uses full page fixture")
	}
	now := time.Unix(1_700_000_000, 0)
	var hostedJobs atomic.Int32
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.HostedExecJobs = func() map[string]int {
			return map[string]int{"brainprio": int(hostedJobs.Load())}
		}
	})
	d := f.d
	d.SetCompanionBrainReplyID("brainprio")
	defer d.SetCompanionBrainReplyID("")

	slot, ok := d.OpenHostedSlot(SessionDir(d.dir, "brainprio"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()

	// 1. Working turn beats subagent and bg_job priority.
	hostedJobs.Store(2)
	workingSnap := wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		InProcessLive: true,
		Lead: wslive.Lead{
			TurnStartedAt: now.Add(-5 * time.Second).UnixMilli(),
			Activity:      wslive.Activity{Phase: wslive.PhaseThinking},
		},
		Agents: []wslive.Agent{
			{ID: "child-1", Status: wslive.StatusRunning},
			{ID: "child-done", Status: wslive.StatusDone},
		},
	}
	slot.Publish(workingSnap)
	act := d.computeBrainActivity("brainprio", nil)
	if !act.ownWorking || act.phase != companionBrainPhaseWorking || act.runningSubagents != 1 || act.runningExecJobs != 2 {
		t.Fatalf("working priority activity = %+v", act)
	}

	// 2. Own turn ends (TurnStartedAt clears to 0, Lead.Phase = PhaseIdle) while
	// subagent and hosted exec job remain active: ownWorking must clear to false
	// even though rail aggregate Busy/Active stays true.
	waitingSubSnap := wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		InProcessLive: true,
		Lead: wslive.Lead{
			TurnStartedAt: 0,
			Activity:      wslive.Activity{Phase: wslive.PhaseIdle},
		},
		Agents: []wslive.Agent{
			{ID: "child-1", Status: wslive.StatusDone, Holding: true},
		},
	}
	slot.Publish(waitingSubSnap)
	act = d.computeBrainActivity("brainprio", nil)
	if act.ownWorking || act.phase != companionBrainPhaseWaitingSubagent || act.runningSubagents != 1 || act.runningExecJobs != 2 {
		t.Fatalf("waiting_subagent activity = %+v", act)
	}
	snapCopy := waitingSubSnap
	row := railRow(railInput{
		Session:     Session{Registration: Registration{ReplyID: "brainprio", Project: "/repo", Harness: "pi", Hosted: true, HeartbeatAt: now.Format(time.RFC3339)}},
		Snapshot:    &snapCopy,
		OwnExecJobs: 2,
	}, true, now)
	railSetBusy(&row)
	if row.Working || !row.Active || !row.Busy {
		t.Fatalf("rail aggregate busy mismatch while Brain waits: Working=%v Active=%v Busy=%v", row.Working, row.Active, row.Busy)
	}

	// 3. Subagent settles (no Holding) while bg exec remains -> bg_job.
	bgOnlySnap := wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		InProcessLive: true,
		Lead: wslive.Lead{
			TurnStartedAt: 0,
			Activity:      wslive.Activity{Phase: wslive.PhaseIdle},
		},
		Agents: []wslive.Agent{
			{ID: "child-1", Status: wslive.StatusDone, Holding: false},
		},
	}
	slot.Publish(bgOnlySnap)
	act = d.computeBrainActivity("brainprio", nil)
	if act.ownWorking || act.phase != companionBrainPhaseBgJob || act.runningSubagents != 0 || act.runningExecJobs != 2 {
		t.Fatalf("bg_job activity = %+v", act)
	}

	// 4. Permission wait clears ownWorking so subagent/exec/idle takes precedence.
	permSnap := bgOnlySnap
	permSnap.Lead.TurnStartedAt = now.UnixMilli()
	permSnap.Lead.Phase = wslive.PhasePermission
	slot.Publish(permSnap)
	act = d.computeBrainActivity("brainprio", nil)
	if act.ownWorking || act.phase != companionBrainPhaseBgJob {
		t.Fatalf("permission activity = %+v", act)
	}

	// 5. All work ends -> idle.
	hostedJobs.Store(0)
	slot.Publish(bgOnlySnap)
	act = d.computeBrainActivity("brainprio", nil)
	if act.ownWorking || act.phase != companionBrainPhaseIdle || act.runningSubagents != 0 || act.runningExecJobs != 0 {
		t.Fatalf("idle activity = %+v", act)
	}

	// 6. Unassigned / absent Brain -> idle zeros.
	if absent := d.computeBrainActivity("", nil); absent.ownWorking || absent.phase != companionBrainPhaseIdle || absent.runningSubagents != 0 || absent.runningExecJobs != 0 {
		t.Fatalf("absent activity = %+v", absent)
	}
}

func TestCompanionBrainActivityEndpointHydrationAndClear(t *testing.T) {
	if testing.Short() {
		t.Skip("uses full page fixture")
	}
	var hostedJobs atomic.Int32
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.HostedExecJobs = func() map[string]int {
			return map[string]int{
				"brainhttp": int(hostedJobs.Load()),
				"otherlead": 9,
			}
		}
	})
	d := f.d
	var brainID atomic.Value
	brainID.Store("")
	var brainErr atomic.Bool
	d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		if brainErr.Load() {
			return CompanionBrainInfo{ReplyID: brainID.Load().(string), Ready: false}, http.ErrServerClosed
		}
		id := brainID.Load().(string)
		return CompanionBrainInfo{ReplyID: id, Ready: id != ""}, nil
	})
	defer d.SetCompanionBrain(nil)

	client := &http.Client{Transport: localhostTestHTTPTransport()}
	getBrainRaw := func(wantStatus int) (CompanionBrainInfo, map[string]any) {
		t.Helper()
		resp, err := client.Get(f.base + companionBrainRoute)
		if err != nil {
			t.Fatalf("GET %s: %v", companionBrainRoute, err)
		}
		defer resp.Body.Close()
		var rawBytes []byte
		rawBytes, err = io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", companionBrainRoute, err)
		}
		if resp.StatusCode != wantStatus {
			t.Fatalf("GET %s status = %d, want %d (%s)", companionBrainRoute, resp.StatusCode, wantStatus, rawBytes)
		}
		var info CompanionBrainInfo
		if err := json.Unmarshal(rawBytes, &info); err != nil {
			t.Fatalf("decode CompanionBrainInfo: %v", err)
		}
		var raw map[string]any
		if err := json.Unmarshal(rawBytes, &raw); err != nil {
			t.Fatalf("decode raw CompanionBrainInfo: %v", err)
		}
		for _, k := range []string{"ownWorking", "phase", "runningSubagents", "runningExecJobs"} {
			if _, ok := raw[k]; !ok {
				t.Fatalf("CompanionBrainInfo JSON missing %q: %s", k, rawBytes)
			}
		}
		return info, raw
	}

	// Empty replyId -> idle zeros explicitly serialized.
	info, _ := getBrainRaw(http.StatusOK)
	if info.OwnWorking || info.Phase != companionBrainPhaseIdle || info.RunningSubagents != 0 || info.RunningExecJobs != 0 {
		t.Fatalf("empty brain GET = %+v", info)
	}

	// Non-brain activity must not leak into brainhttp.
	otherSlot, ok := d.OpenHostedSlot(SessionDir(d.dir, "otherlead"))
	if !ok {
		t.Fatal("OpenHostedSlot other failed")
	}
	defer otherSlot.Close()
	otherSlot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     1,
		Lead:          wslive.Lead{TurnStartedAt: 100, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents:        []wslive.Agent{{ID: "o1", Status: wslive.StatusRunning}},
	})

	brainID.Store("brainhttp")
	d.SetCompanionBrainReplyID("brainhttp")
	defer d.SetCompanionBrainReplyID("")
	slot, ok := d.OpenHostedSlot(SessionDir(d.dir, "brainhttp"))
	if !ok {
		t.Fatal("OpenHostedSlot brainhttp failed")
	}
	defer slot.Close()
	hostedJobs.Store(1)
	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     2,
		Lead:          wslive.Lead{TurnStartedAt: 0, Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Agents:        []wslive.Agent{{ID: "sub-a", Status: wslive.StatusRunning}},
	})

	info, _ = getBrainRaw(http.StatusOK)
	if info.OwnWorking || info.Phase != companionBrainPhaseWaitingSubagent || info.RunningSubagents != 1 || info.RunningExecJobs != 1 {
		t.Fatalf("mid-wait brain GET = %+v", info)
	}

	// Error response still clears activity to idle zeros.
	brainErr.Store(true)
	info, _ = getBrainRaw(http.StatusServiceUnavailable)
	if info.OwnWorking || info.Phase != companionBrainPhaseIdle || info.RunningSubagents != 0 || info.RunningExecJobs != 0 {
		t.Fatalf("error brain GET = %+v", info)
	}
}

func TestCompanionBrainActivityRailSSEInitialHydrationLiveAndHandoffClear(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}
	var hostedJobs atomic.Int32
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
		o.HostedExecJobs = func() map[string]int {
			return map[string]int{"brainsse1": int(hostedJobs.Load())}
		}
	})
	setCompanionConfig(f.d, CompanionConfig{Enabled: true, Director: "off", Pack: "default"})

	decodeBrainEvents := func(events []sseEvent) []CompanionBrainStateEvent {
		t.Helper()
		var out []CompanionBrainStateEvent
		for _, ev := range events {
			if ev.name != companionBrainEvent {
				continue
			}
			var st CompanionBrainStateEvent
			if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
				t.Fatalf("decode %s: %v (%s)", companionBrainEvent, err, ev.data)
			}
			out = append(out, st)
		}
		return out
	}

	// 1. Initial connect before any Brain exists sends idle brain_phase snapshot.
	rail := openSSE(t, f.base+"/rail/events")
	initEvs, _ := collect(rail)
	initStates := decodeBrainEvents(initEvs)
	if len(initStates) != 1 {
		t.Fatalf("initial companion-brain-state count = %d, want 1 (%+v)", len(initStates), initStates)
	}
	if s := initStates[0]; s.Kind != companionBrainPhaseKind || s.ReplyID != "" || s.OwnWorking || s.Phase != companionBrainPhaseIdle || s.RunningSubagents != 0 || s.RunningExecJobs != 0 {
		t.Fatalf("initial absent snapshot = %+v", s)
	}

	// 2. Bind brainsse1 and transition: working -> waiting_subagent -> bg_job -> idle.
	f.d.SetCompanionBrainReplyID("brainsse1")
	defer f.d.ClearCompanionBrainReplyIDIf("brainsse1")
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "brainsse1"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}

	// Turn starts while subagent + exec job are active.
	hostedJobs.Store(1)
	f.d.ExecJobsChanged()
	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     1,
		Lead:          wslive.Lead{TurnStartedAt: 100, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents:        []wslive.Agent{{ID: "k1", Status: wslive.StatusRunning}},
	})

	evs, _ := collect(rail)
	states := decodeBrainEvents(evs)
	if len(states) == 0 {
		t.Fatal("expected live companion-brain-state events")
	}
	var lastSeq int64
	for _, st := range states {
		if st.Seq <= lastSeq {
			t.Fatalf("non-monotonic companion-brain-state seq: %d <= %d (%+v)", st.Seq, lastSeq, states)
		}
		lastSeq = st.Seq
	}
	if last := states[len(states)-1]; !last.OwnWorking || last.Phase != companionBrainPhaseWorking || last.RunningSubagents != 1 || last.RunningExecJobs != 1 {
		t.Fatalf("working transition = %+v", last)
	}

	// Own turn ends (TurnStartedAt cleared to 0, Lead.Phase = PhaseIdle) while k1 holds -> waiting_subagent.
	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     2,
		Lead:          wslive.Lead{TurnStartedAt: 0, Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Agents:        []wslive.Agent{{ID: "k1", Status: wslive.StatusDone, Holding: true}},
	})
	evs, _ = collect(rail)
	states = decodeBrainEvents(evs)
	if len(states) == 0 {
		t.Fatal("expected waiting_subagent companion-brain-state event")
	}
	if last := states[len(states)-1]; last.Seq <= lastSeq || last.OwnWorking || last.Phase != companionBrainPhaseWaitingSubagent || last.RunningSubagents != 1 || last.RunningExecJobs != 1 {
		t.Fatalf("waiting_subagent transition = %+v (prev seq %d)", last, lastSeq)
	}
	lastSeq = states[len(states)-1].Seq

	// 3. A second rail stream connecting mid-wait (Messenger closed) immediately hydrates waiting_subagent!
	midWaitRail := openSSE(t, f.base+"/rail/events")
	midEvs, _ := collect(midWaitRail)
	midStates := decodeBrainEvents(midEvs)
	if len(midStates) != 1 {
		t.Fatalf("mid-wait initial states = %d, want 1", len(midStates))
	}
	if s := midStates[0]; s.Kind != companionBrainPhaseKind || s.ReplyID != "brainsse1" || s.OwnWorking || s.Phase != companionBrainPhaseWaitingSubagent || s.RunningSubagents != 1 || s.RunningExecJobs != 1 {
		t.Fatalf("mid-wait initial hydration = %+v", s)
	}

	// Subagent finishes -> transitions to bg_job on BOTH open rail streams.
	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     3,
		Lead:          wslive.Lead{TurnStartedAt: 0, Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Agents:        []wslive.Agent{{ID: "k1", Status: wslive.StatusDone, Holding: false}},
	})
	evs, _ = collect(midWaitRail)
	states = decodeBrainEvents(evs)
	if len(states) == 0 || states[len(states)-1].Phase != companionBrainPhaseBgJob || states[len(states)-1].RunningSubagents != 0 || states[len(states)-1].RunningExecJobs != 1 {
		t.Fatalf("bg_job transition = %+v", states)
	}
	collect(rail)

	// Re-connect mid-bg_job to verify bg_job initial hydration as well.
	midBgRail := openSSE(t, f.base+"/rail/events")
	bgEvs, _ := collect(midBgRail)
	bgStates := decodeBrainEvents(bgEvs)
	if len(bgStates) != 1 || bgStates[0].Phase != companionBrainPhaseBgJob || bgStates[0].RunningExecJobs != 1 {
		t.Fatalf("mid-bg_job initial hydration = %+v", bgStates)
	}

	// Stop hosted exec job via ExecJobsChanged alone -> idle.
	hostedJobs.Store(0)
	f.d.ExecJobsChanged()
	evs, _ = collect(midBgRail)
	states = decodeBrainEvents(evs)
	if len(states) == 0 || states[len(states)-1].Phase != companionBrainPhaseIdle || states[len(states)-1].RunningExecJobs != 0 {
		t.Fatalf("ExecJobsChanged idle transition = %+v", states)
	}

	// Clear handoff while activity is still running must reset counts to zero on handoff event.
	hostedJobs.Store(2)
	f.d.ExecJobsChanged()
	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     4,
		Lead:          wslive.Lead{TurnStartedAt: 200, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents:        []wslive.Agent{{ID: "k2", Status: wslive.StatusRunning}},
	})
	collect(rail)
	// Clear handoff while counts remain non-zero must reset to idle/0/0/false.
	defer slot.Close()
	defer hostedJobs.Store(0)
	if !f.d.ClearCompanionBrainReplyIDIf("brainsse1") {
		t.Fatal("ClearCompanionBrainReplyIDIf returned false")
	}
	evs, _ = collect(rail)
	states = decodeBrainEvents(evs)
	if len(states) == 0 {
		t.Fatal("expected handoff event on ClearCompanionBrainReplyIDIf")
	}
	if last := states[len(states)-1]; last.Kind != "handoff" || last.ReplyID != "" || last.OwnWorking || last.Phase != companionBrainPhaseIdle || last.RunningSubagents != 0 || last.RunningExecJobs != 0 {
		t.Fatalf("handoff clear = %+v", last)
	}
}

func TestCompanionBrainActivityTracksMessengerLevelWithoutPuppeteer(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}
	var llm atomic.Int32
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
		o.CompanionPool = fakeCompanionPool{
			exec: func(_ context.Context, _ CompanionEphemeralRequest) (string, error) {
				llm.Add(1)
				return `{"quip":"ok","ttl_ms":2000}`, nil
			},
		}
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	})
	setCompanionConfig(f.d, CompanionConfig{
		Level:                CompanionLevelMessenger,
		Enabled:              true,
		Director:             "agent",
		Pack:                 "default",
		AgentCooldownSeconds: 10,
		AgentHourlyCap:       30,
	})

	rail := openSSE(t, f.base+"/rail/events")
	collect(rail)

	seq0, _ := f.d.companionBrainStates.current()
	f.d.SetCompanionBrainReplyID("msgbrain")
	defer f.d.SetCompanionBrainReplyID("")
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "msgbrain"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()

	slot.Publish(wslive.Snapshot{
		SchemaVersion: 1,
		UpdatedAt:     1,
		Lead:          wslive.Lead{TurnStartedAt: 10, Activity: wslive.Activity{Phase: wslive.PhaseTool}},
		Agents:        []wslive.Agent{{ID: "m1", Status: wslive.StatusRunning}},
	})
	evs, _ := collect(rail)
	var gotPhase *CompanionBrainStateEvent
	for _, ev := range evs {
		if ev.name != companionBrainEvent {
			continue
		}
		var st CompanionBrainStateEvent
		if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
			t.Fatal(err)
		}
		if st.Kind == companionBrainPhaseKind {
			s := st
			gotPhase = &s
		}
	}
	if gotPhase == nil || !gotPhase.OwnWorking || gotPhase.Phase != companionBrainPhaseWorking || gotPhase.RunningSubagents != 1 {
		t.Fatalf("messenger-level brain_phase SSE = %+v", gotPhase)
	}
	if _, ringPayloads, _ := f.d.companionBrainStates.since(seq0); len(ringPayloads) != 1 {
		t.Fatalf("messenger-level ring events = %d, want only handoff", len(ringPayloads))
	}
	if llm.Load() != 0 {
		t.Fatalf("messenger level triggered %d LLM calls", llm.Load())
	}
}

type brainExecJobsBarrier struct {
	armed   atomic.Bool
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	jobs    map[string]int
}

func (b *brainExecJobsBarrier) setJobs(jobs map[string]int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := make(map[string]int, len(jobs))
	for k, v := range jobs {
		next[k] = v
	}
	b.jobs = next
}

func (b *brainExecJobsBarrier) arm() (<-chan struct{}, chan struct{}) {
	entered := make(chan struct{})
	release := make(chan struct{})
	b.mu.Lock()
	b.entered = entered
	b.release = release
	b.mu.Unlock()
	b.armed.Store(true)
	return entered, release
}

func (b *brainExecJobsBarrier) snapshot() map[string]int {
	if b.armed.CompareAndSwap(true, false) {
		b.mu.Lock()
		entered := b.entered
		release := b.release
		b.mu.Unlock()
		close(entered)
		<-release
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]int, len(b.jobs))
	for k, v := range b.jobs {
		out[k] = v
	}
	return out
}

func TestCompanionBrainActivityStaleUpdatesNeverResurrectAfterClearHandoffOrABA(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}
	barrier := &brainExecJobsBarrier{}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
		o.HostedExecJobs = barrier.snapshot
	})
	setCompanionConfig(f.d, CompanionConfig{Enabled: true, Director: "off", Pack: "default"})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		id := f.d.CompanionBrainReplyID()
		return CompanionBrainInfo{ReplyID: id, Ready: id != ""}, nil
	})
	defer f.d.SetCompanionBrain(nil)
	defer f.d.SetCompanionBrainReplyID("")

	client := &http.Client{Transport: localhostTestHTTPTransport()}
	decodeBrain := func(events []sseEvent) []CompanionBrainStateEvent {
		t.Helper()
		var out []CompanionBrainStateEvent
		for _, ev := range events {
			if ev.name != companionBrainEvent {
				continue
			}
			var st CompanionBrainStateEvent
			if err := json.Unmarshal([]byte(ev.data), &st); err != nil {
				t.Fatalf("decode %s: %v (%s)", companionBrainEvent, err, ev.data)
			}
			out = append(out, st)
		}
		return out
	}
	assertIdleState := func(label, wantReplyID string, rail <-chan sseEvent) {
		t.Helper()
		evs, _ := collect(rail)
		states := decodeBrain(evs)
		if len(states) == 0 {
			t.Fatalf("%s: expected handoff event on drained rail SSE", label)
		}
		last := states[len(states)-1]
		if last.Kind != "handoff" || last.ReplyID != wantReplyID || last.OwnWorking || last.Phase != companionBrainPhaseIdle || last.RunningSubagents != 0 || last.RunningExecJobs != 0 {
			t.Fatalf("%s: drained rail last = %+v (all=%+v)", label, last, states)
		}

		freshRail := openSSE(t, f.base+"/rail/events")
		initEvs, _ := collect(freshRail)
		initStates := decodeBrain(initEvs)
		if len(initStates) != 1 {
			t.Fatalf("%s: fresh SSE initial brain events = %+v, want 1", label, initStates)
		}
		init := initStates[0]
		if init.Kind != companionBrainPhaseKind || init.ReplyID != wantReplyID || init.OwnWorking || init.Phase != companionBrainPhaseIdle || init.RunningSubagents != 0 || init.RunningExecJobs != 0 {
			t.Fatalf("%s: fresh SSE initial = %+v", label, init)
		}

		resp, err := client.Get(f.base + companionBrainRoute)
		if err != nil {
			t.Fatalf("%s: GET %s: %v", label, companionBrainRoute, err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("%s: read %s: %v", label, companionBrainRoute, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: GET %s status = %d (%s)", label, companionBrainRoute, resp.StatusCode, raw)
		}
		var info CompanionBrainInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			t.Fatalf("%s: decode CompanionBrainInfo: %v", label, err)
		}
		if info.ReplyID != wantReplyID || info.OwnWorking || info.Phase != companionBrainPhaseIdle || info.RunningSubagents != 0 || info.RunningExecJobs != 0 {
			t.Fatalf("%s: GET %s = %+v", label, companionBrainRoute, info)
		}
	}
	runWithBarrier := func(label string, trigger func(), whilePaused func()) {
		t.Helper()
		entered, release := barrier.arm()
		var releaseOnce sync.Once
		doRelease := func() { releaseOnce.Do(func() { close(release) }) }
		defer doRelease()

		done := make(chan struct{})
		go func() {
			defer close(done)
			trigger()
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: timed out waiting for hostedExecJobs barrier", label)
		}
		whilePaused()
		doRelease()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: timed out waiting for stale updater goroutine", label)
		}
	}

	workingSnap := wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     100,
		InProcessLive: true,
		Lead: wslive.Lead{
			TurnStartedAt: 100,
			Activity:      wslive.Activity{Phase: wslive.PhaseThinking},
		},
		Agents: []wslive.Agent{{ID: "sub-a", Status: wslive.StatusRunning}},
	}

	cases := []struct {
		name        string
		wantReplyID string
		pausedJobs  map[string]int
		trigger     func()
		whilePaused func(t *testing.T)
	}{
		{
			name:        "refresh_stale_dropped_after_clear",
			wantReplyID: "",
			pausedJobs:  map[string]int{"braina": 2},
			trigger:     func() { f.d.ExecJobsChanged() },
			whilePaused: func(t *testing.T) {
				if !f.d.ClearCompanionBrainReplyIDIf("braina") {
					t.Fatal("ClearCompanionBrainReplyIDIf returned false")
				}
			},
		},
		{
			name:        "refresh_stale_dropped_after_handoff_to_B",
			wantReplyID: "brainb",
			pausedJobs:  map[string]int{"braina": 2},
			trigger:     func() { f.d.ExecJobsChanged() },
			whilePaused: func(*testing.T) { f.d.SetCompanionBrainReplyID("brainb") },
		},
		{
			name:        "observe_stale_dropped_after_handoff_to_B",
			wantReplyID: "brainb",
			pausedJobs:  map[string]int{"braina": 1},
			trigger:     func() { f.d.observeBrainActivitySnapshot("braina", &workingSnap) },
			whilePaused: func(*testing.T) { f.d.SetCompanionBrainReplyID("brainb") },
		},
		{
			name:        "observe_stale_dropped_after_ABA_relaunch",
			wantReplyID: "braina",
			pausedJobs:  map[string]int{"braina": 1},
			trigger:     func() { f.d.observeBrainActivitySnapshot("braina", &workingSnap) },
			whilePaused: func(t *testing.T) {
				barrier.setJobs(nil)
				if !f.d.ClearCompanionBrainReplyIDIf("braina") {
					t.Fatal("ClearCompanionBrainReplyIDIf in ABA returned false")
				}
				f.d.SetCompanionBrainReplyID("braina")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			barrier.setJobs(nil)
			f.d.SetCompanionBrainReplyID("")
			f.d.SetCompanionBrainReplyID("braina")
			rail := openSSE(t, f.base+"/rail/events")
			collect(rail)

			barrier.setJobs(tc.pausedJobs)
			runWithBarrier(tc.name, tc.trigger, func() { tc.whilePaused(t) })
			assertIdleState(tc.name, tc.wantReplyID, rail)
		})
	}
}

// The exec callback stalls after lastKnown has captured the working snapshot.
func TestCompanionBrainActivitySameIdentityWatermark(t *testing.T) {
	barrier := &brainExecJobsBarrier{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.HostedExecJobs = barrier.snapshot })
	d := f.d
	d.SetCompanionBrainReplyID("watermark")
	defer d.SetCompanionBrainReplyID("")
	slot, ok := d.OpenHostedSlot(SessionDir(d.dir, "watermark"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	defer slot.Close()
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1, Lead: wslive.Lead{TurnStartedAt: 1, Activity: wslive.Activity{Phase: wslive.PhaseThinking}}})
	entered, release := barrier.arm()
	done := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer func() { unblock(); wstestutil.WaitSignal(t, "refresh completed", done) }()
	go func() { defer close(done); d.refreshBrainActivity() }()
	wstestutil.WaitSignal(t, "refresh captured working", entered)
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 2, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	seq, _ := d.companionBrainStates.current()
	unblock()
	wstestutil.WaitSignal(t, "stale refresh discarded", done)
	gotSeq, payload, _ := d.companionBrainStates.initial("", nil)
	var ev CompanionBrainStateEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		t.Fatal(err)
	}
	if gotSeq != seq || ev.Phase != companionBrainPhaseIdle {
		t.Fatalf("stale refresh changed hub: seq=%d want=%d event=%+v", gotSeq, seq, ev)
	}
	// A delayed Publish callback must re-read the stored idle snapshot rather
	// than promote its old working argument under a new computation ticket.
	d.directorObserveSnapshot("watermark", &wslive.Snapshot{Lead: wslive.Lead{TurnStartedAt: 1, Activity: wslive.Activity{Phase: wslive.PhaseThinking}}}, false)
	_, events, _ := d.companionBrainStates.drainSince(seq)
	if len(events) != 0 {
		t.Fatalf("stale refresh emitted SSE: %s", events)
	}
	d.SetCompanionBrain(func() (CompanionBrainInfo, error) { return CompanionBrainInfo{ReplyID: "watermark", Ready: true}, nil })
	defer d.SetCompanionBrain(nil)
	// A GET which captured working must return the newer published idle pair,
	// rather than attaching a fresh hub cursor to its stale computation.
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 3, Lead: wslive.Lead{TurnStartedAt: 3, Activity: wslive.Activity{Phase: wslive.PhaseThinking}}})
	getEntered, getRelease := barrier.arm()
	getDone := make(chan struct{})
	var getOnce sync.Once
	getUnblock := func() { getOnce.Do(func() { close(getRelease) }) }
	defer func() { getUnblock(); wstestutil.WaitSignal(t, "GET completed", getDone) }()
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, companionBrainRoute, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Host = "localhost"
	go func() { defer close(getDone); d.handleCompanionBrain(recorder, req) }()
	wstestutil.WaitSignal(t, "GET captured working", getEntered)
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 4, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	seq, _ = d.companionBrainStates.current()
	getUnblock()
	wstestutil.WaitSignal(t, "GET reads published idle", getDone)
	var delayed CompanionBrainInfo
	if err := json.Unmarshal(recorder.Body.Bytes(), &delayed); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || delayed.ActivitySeq == nil || *delayed.ActivitySeq != seq || delayed.Phase != companionBrainPhaseIdle {
		t.Fatalf("delayed GET returned inconsistent pair: code=%d info=%+v want seq=%d", recorder.Code, delayed, seq)
	}
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	resp, err := client.Get(f.base + companionBrainRoute)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info CompanionBrainInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	latest, _ := d.companionBrainStates.current()
	if resp.StatusCode != http.StatusOK || info.ActivitySeq == nil || *info.ActivitySeq != latest || latest != seq || info.Phase != ev.Phase {
		t.Fatalf("GET/hub mismatch: status=%d info=%+v hub=%+v seq=%d", resp.StatusCode, info, ev, latest)
	}
}

func TestCompanionBrainActivityGETCallbackHandoffWatermark(t *testing.T) {
	f := startPageFixture(t)
	d := f.d
	defer d.SetCompanionBrain(nil)
	defer d.SetCompanionBrainReplyID("")
	for _, next := range []string{"nextbrain", "", "oldbrain"} {
		t.Run("handoff_"+next, func(t *testing.T) {
			d.SetCompanionBrainReplyID("oldbrain")
			d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
				d.ClearCompanionBrainReplyIDIf("oldbrain")
				if next != "" {
					d.SetCompanionBrainReplyID(next)
				}
				return CompanionBrainInfo{ReplyID: "oldbrain", Ready: true, WSKey: "old-secret"}, nil
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, companionBrainRoute, nil)
			req.RemoteAddr = "127.0.0.1:1234"
			req.Host = "localhost"
			d.handleCompanionBrain(rec, req)
			var info CompanionBrainInfo
			if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			seq, _ := d.companionBrainStates.current()
			if rec.Code != http.StatusOK || info.ReplyID != next || info.ActivitySeq == nil || *info.ActivitySeq != seq || info.Ready != (next != "") || info.Phase != companionBrainPhaseIdle {
				t.Fatalf("handoff GET mismatch code=%d info=%+v seq=%d", rec.Code, info, seq)
			}
			if next != "oldbrain" && info.WSKey != "" {
				t.Fatal("handoff retained old credential")
			}
		})
	}
}

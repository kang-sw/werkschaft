package wslive

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func hostedGenerating(kind string, at int64) Event {
	return Event{Kind: KindAgent, LeadGeneratingSet: true, LeadGenerating: &GeneratingView{Kind: kind, PhaseStartedAt: at}}
}

func lastGenerating(t *testing.T, st *State) *GeneratingView {
	t.Helper()
	batches := st.Snapshot(50_000).Lead.Batches
	if len(batches) == 0 || batches[len(batches)-1].Generating == nil {
		t.Fatalf("missing generating projection: %+v", batches)
	}
	return batches[len(batches)-1].Generating
}

func TestHostedGeneratingPreservesUsageAndBatchAccounting(t *testing.T) {
	st := NewState(ownerKey)
	tokens, background, monitors := int64(1000), 2, 1
	mustApply(t, st, Event{Kind: KindStatus, Context: &UsageContext{Tokens: &tokens, Window: 2000}, Cost: &UsageCost{USD: 1.5}, Limits: []UsageLimit{{Kind: LimitFiveHour, Percent: 25}}, Background: &background, Monitors: &monitors}, 100)
	mustApply(t, st, Event{Kind: KindTurnStart}, 200)
	var batches []map[string]any
	for i := int64(1); i < BatchCap; i++ {
		batches = append(batches, finished(i, 2, 1, "Read"))
	}
	batches = append(batches, running(BatchCap, 2, 1, "Bash", "pwd"))
	mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, batches...)}, 4000)
	before := st.Snapshot(4000)
	telemetry, ended, gap := st.TurnTelemetry(), st.BatchesEnded(), st.ToolGap()

	progress := hostedGenerating(PhaseThinking, 4100)
	progress.LeadGenerating.Tokens = 50
	for _, ev := range []Event{progress, {Kind: KindAgent, LeadLiveAt: 4200}, progress, {Kind: KindAgent, LeadLiveAt: 4300}} {
		res := mustApply(t, st, ev, 4400)
		if !res.Changed || len(res.Ring) != 0 {
			t.Fatalf("progress result = %+v", res)
		}
	}
	after := st.Snapshot(4500)
	if !reflect.DeepEqual(after.Usage, before.Usage) || !reflect.DeepEqual(st.TurnTelemetry(), telemetry) || st.BatchesEnded() != ended || !reflect.DeepEqual(st.ToolGap(), gap) {
		t.Fatalf("progress changed usage/accounting: before=%+v after=%+v telemetry=%+v", before.Usage, after.Usage, st.TurnTelemetry())
	}
	if len(st.lead.batches) != BatchCap || len(after.Lead.Batches) != BatchCap+1 || !reflect.DeepEqual(after.Lead.Batches[:BatchCap], before.Lead.Batches) {
		t.Fatalf("real batch window changed: before=%+v after=%+v", before.Lead.Batches, after.Lead.Batches)
	}
	if after.Lead.Phase != PhaseThinking || after.Lead.PhaseStartedAt != 4100 || after.Lead.LiveAt != 4300 || lastGenerating(t, st).Tokens != 50 {
		t.Fatalf("lead progress = %+v", after.Lead)
	}
	// An unchanged real batch refresh neither counts twice nor consumes thinking.
	mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, batches...)}, 4600)
	if st.BatchesEnded() != ended || !reflect.DeepEqual(st.TurnTelemetry(), telemetry) {
		t.Fatal("batch refresh recounted progress")
	}
	lastGenerating(t, st)
	res := mustApply(t, st, Event{Kind: KindTurnEnd}, 5000)
	if st.BatchesEnded() != ended+1 || st.turnBatches != int(ended)+1 || len(st.lead.batches) != BatchCap {
		t.Fatalf("turn accounting: batches=%d turn=%d real=%d", st.BatchesEnded(), st.turnBatches, len(st.lead.batches))
	}
	turn := res.Ring[len(res.Ring)-1]
	if turn.Kind != RingTurn || turn.Done != BatchCap || turn.Failed != BatchCap {
		t.Fatalf("turn summary = %+v", turn)
	}
}

func TestHostedGeneratingCopiesAndNormalizes(t *testing.T) {
	st := NewState(ownerKey)
	ev := hostedGenerating(PhaseTool, 100)
	ev.LeadGenerating.ToolName = "  Read\n" + ownerKey + strings.Repeat("x", ToolNameRunes)
	ev.LeadGenerating.Chars, ev.LeadGenerating.Tokens = -4, 99
	mustApply(t, st, ev, 150)
	g := lastGenerating(t, st)
	if g.Kind != PhaseTool || g.Chars != 0 || g.Tokens != 0 || strings.Contains(g.ToolName, ownerKey) || len([]rune(g.ToolName)) > ToolNameRunes || strings.Contains(g.ToolName, "\n") {
		t.Fatalf("unclean progress = %+v", g)
	}
	ev.LeadGenerating.ToolName, ev.LeadGenerating.PhaseStartedAt = "mutated input", 900
	g.ToolName, g.PhaseStartedAt = "mutated snapshot", 800
	if got := lastGenerating(t, st); got.ToolName == g.ToolName || got.ToolName == ev.LeadGenerating.ToolName || got.PhaseStartedAt != 100 {
		t.Fatalf("progress pointer aliased: %+v", got)
	}
	for _, kind := range []string{PhaseThinking, PhaseReplying} {
		ev = hostedGenerating(kind, 0)
		ev.LeadGenerating.ToolName, ev.LeadGenerating.Chars, ev.LeadGenerating.Tokens = "Bash", 55, -3
		mustApply(t, st, ev, 200)
		if got := lastGenerating(t, st); got.ToolName != "" || got.Chars != 0 || got.Tokens != 0 || got.PhaseStartedAt != 200 {
			t.Fatalf("normalized %s = %+v", kind, got)
		}
	}
	mustApply(t, st, hostedGenerating(PhaseThinking, 300), 300)
	snap := st.Snapshot(310)
	ev = hostedGenerating(PhaseThinking, 300)
	ev.LeadGenerating.Tokens = 125
	mustApply(t, st, ev, 320)
	if snap.Lead.Batches[0].Generating.Tokens != 0 || lastGenerating(t, st).Tokens != 125 {
		t.Fatal("later token update mutated earlier snapshot")
	}
}

func TestHostedGeneratingPhaseClocksAndPrecedence(t *testing.T) {
	st := NewState(ownerKey)
	mustApply(t, st, Event{Kind: KindTurnStart}, 50)
	mustApply(t, st, hostedGenerating(PhaseThinking, 100), 100)
	mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: 150}, 150)
	if lead := st.Snapshot(160).Lead; lead.PhaseStartedAt != 100 {
		t.Fatalf("pulse restarted block: %+v", lead)
	}
	mustApply(t, st, hostedGenerating(PhaseThinking, 200), 200)
	if lead := st.Snapshot(210).Lead; lead.PhaseStartedAt != 200 {
		t.Fatalf("same-kind block kept old clock: %+v", lead)
	}
	mustApply(t, st, Event{Kind: KindPermission, Tool: "Read"}, 220)
	mustApply(t, st, hostedGenerating(PhaseTool, 230), 230)
	if lead := st.Snapshot(240).Lead; lead.Phase != PhasePermission || lead.PhaseStartedAt != 220 {
		t.Fatalf("generation displaced permission: %+v", lead)
	}
	mustApply(t, st, Event{Kind: KindPermission, Clear: true}, 250)
	if lead := st.Snapshot(260).Lead; lead.Phase != PhaseTool || lead.PhaseStartedAt != 230 {
		t.Fatalf("permission clear lost block clock: %+v", lead)
	}
	mustApply(t, st, Event{Kind: KindCompact, Phase: CompactStart}, 270)
	mustApply(t, st, hostedGenerating(PhaseThinking, 280), 280)
	if lead := st.Snapshot(290).Lead; lead.Phase != PhaseCompacting || lead.PhaseStartedAt != 270 {
		t.Fatalf("generation displaced compaction: %+v", lead)
	}
	mustApply(t, st, Event{Kind: KindPermission, Tool: "Read"}, 300)
	if lead := st.Snapshot(310).Lead; lead.Phase != PhasePermission || lead.PhaseStartedAt != 300 {
		t.Fatalf("compaction displaced permission: %+v", lead)
	}
}

func TestHostedGeneratingClearPathsAndTrailingPulse(t *testing.T) {
	cases := []struct {
		name string
		ev   Event
	}{
		{"explicit", Event{Kind: KindAgent, LeadGeneratingSet: true}},
		{"unknown-kind", hostedGenerating("unknown", 300)},
		{"turn-start", Event{Kind: KindTurnStart}},
		{"turn-end", Event{Kind: KindTurnEnd}},
		{"aborted", Event{Kind: KindTurnEnd, Reason: TurnAborted}},
		{"reset", Event{Kind: KindReset}},
		{"compact-start", Event{Kind: KindCompact, Phase: CompactStart}},
		{"compact-end", Event{Kind: KindCompact, Phase: CompactEnd}},
		{"compact-failed", Event{Kind: KindCompact, Phase: CompactFailed}},
		{"reply", Event{Kind: KindReply, Text: "hello"}},
		{"reply-final", Event{Kind: KindReply, Text: "hello", Final: true}},
		{"reply-final-empty", Event{Kind: KindReply, Final: true}},
	}
	for _, tc := range cases {
		for _, kind := range []string{PhaseThinking, PhaseTool} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				st := NewState(ownerKey)
				mustApply(t, st, Event{Kind: KindTurnStart}, 100)
				mustApply(t, st, hostedGenerating(kind, 200), 200)
				mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: 210}, 210)
				mustApply(t, st, tc.ev, 300)
				mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: 350}, 350)
				if lead := st.Snapshot(400).Lead; len(lead.Batches) != 0 || st.lead.generating != nil || lead.LiveAt != 350 {
					t.Fatalf("clear/pulse restored generation: %+v", lead)
				}
			})
		}
	}
}

func TestHostedGeneratingInternalCarrierOnly(t *testing.T) {
	st := NewState(ownerKey)
	ev := hostedGenerating(PhaseThinking, 100)
	ev.LeadLiveAt = 120
	ev.LeadGeneratingSet = false
	mustApply(t, st, ev, 130)
	if st.lead.generating != nil || st.Snapshot(140).Lead.LiveAt != 120 || st.Snapshot(140).Lead.Phase != PhaseIdle {
		t.Fatal("unset progress or idle pulse opened generation")
	}
	mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: -1}, 150)
	mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: 110}, 150)
	if st.Snapshot(160).Lead.LiveAt != 120 {
		t.Fatal("older/negative pulse regressed liveness")
	}
	for _, kind := range []string{KindStatus, KindUser, KindPermission} {
		ev = hostedGenerating(PhaseTool, 200)
		ev.Kind, ev.Tool, ev.LeadLiveAt = kind, "Read", 300
		mustApply(t, st, ev, 310)
	}
	ev = hostedGenerating(PhaseThinking, 400)
	ev.AgentID, ev.LeadLiveAt = "child", 500
	mustApply(t, st, ev, 510)
	snap := st.Snapshot(520)
	if st.lead.generating != nil || snap.Lead.LiveAt != 120 || len(snap.Agents) != 1 || len(snap.Agents[0].Batches) != 0 {
		t.Fatalf("internal progress escaped carrier: %+v", snap)
	}
	before := st.Snapshot(530)
	ev = hostedGenerating(PhaseTool, 600)
	ev.Status, ev.LeadLiveAt = StatusRunning, 700
	if _, err := st.Apply(ev, 710); err == nil || !reflect.DeepEqual(st.Snapshot(530), before) {
		t.Fatal("invalid lead event accepted or changed progress")
	}
}

func TestHostedGeneratingMatchingToolLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tool    string
		started int64
		calls   bool
		clears  bool
	}{
		{"older-same-name", "Read", 100, false, false},
		{"equal-same-name", "Read", 200, false, false},
		{"other-tool", "Bash", 300, false, false},
		{"matching-running", "Read", 300, false, true},
		{"matching-finished-call", "Read", 300, true, true},
		{"older-finished-call", "Read", 100, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewState(ownerKey)
			ev := hostedGenerating(PhaseTool, 200)
			ev.LeadGenerating.ToolName = "Read"
			mustApply(t, st, ev, 200)
			b := running(1, 1, 0, tc.tool, "")
			b["running"].(map[string]any)["startedAt"] = tc.started
			if tc.calls {
				b = finished(1, 1, 0, tc.tool)
				b["calls"] = []map[string]any{{"name": tc.tool, "startedAt": tc.started, "endedAt": 400}}
			}
			mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, b)}, 450)
			mustApply(t, st, Event{Kind: KindAgent, LeadLiveAt: 500}, 500)
			if (st.lead.generating == nil) != tc.clears || len(st.lead.batches) != 1 {
				t.Fatalf("matching lifecycle: gen=%+v batches=%+v", st.lead.generating, st.lead.batches)
			}
		})
	}
}

func TestHostedGeneratingSerialization(t *testing.T) {
	st := NewState(ownerKey)
	raw, err := json.Marshal(st.Snapshot(100))
	if err != nil || strings.Contains(string(raw), "liveAt") || strings.Contains(string(raw), "generating") {
		t.Fatalf("empty optional fields: %s err=%v", raw, err)
	}
	ev := hostedGenerating(PhaseThinking, 200)
	ev.LeadLiveAt, ev.LeadGenerating.Tokens = 210, 50
	mustApply(t, st, ev, 220)
	raw, err = json.Marshal(st.Snapshot(230))
	if err != nil || !strings.Contains(string(raw), `"liveAt":210`) || !strings.Contains(string(raw), `"tokens":50`) {
		t.Fatalf("optional fields missing: %s err=%v", raw, err)
	}
	var restored Snapshot
	if err := json.Unmarshal(raw, &restored); err != nil || restored.Lead.LiveAt != 210 || restored.Lead.Batches[0].Generating.Tokens != 50 {
		t.Fatalf("snapshot round trip = %+v err=%v", restored.Lead, err)
	}
	ev.LeadGenerating.Tokens = 0
	mustApply(t, st, ev, 240)
	raw, err = json.Marshal(st.Snapshot(250))
	if err != nil || strings.Contains(string(raw), `"tokens"`) {
		t.Fatalf("zero tokens present: %s err=%v", raw, err)
	}
	raw, err = json.Marshal(ev)
	if err != nil || strings.Contains(string(raw), "Generating") || strings.Contains(string(raw), "LiveAt") || strings.Contains(string(raw), "generating") || strings.Contains(string(raw), "liveAt") {
		t.Fatalf("internal fields serialized: %s err=%v", raw, err)
	}
	var decoded Event
	if err := json.Unmarshal([]byte(`{"kind":"agent","LeadGeneratingSet":true,"LeadGenerating":{"kind":"thinking"},"LeadLiveAt":900,"leadGeneratingSet":true,"leadGenerating":{"kind":"tool"},"leadLiveAt":900}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.LeadGeneratingSet || decoded.LeadGenerating != nil || decoded.LeadLiveAt != 0 {
		t.Fatalf("internal fields admitted from wire: %+v", decoded)
	}
}

func TestGeneratingBatchThinkingTokensNormalize(t *testing.T) {
	for _, kind := range []string{PhaseThinking, PhaseReplying, PhaseTool} {
		for _, tokens := range []int64{-10, 0, 50} {
			t.Run(kind+"/"+strconv.FormatInt(tokens, 10), func(t *testing.T) {
				st := NewState(ownerKey)
				b := map[string]any{"seq": 1, "startedAt": 100, "generating": GeneratingView{Kind: kind, PhaseStartedAt: 100, Tokens: tokens}}
				mustApply(t, st, Event{Kind: KindAgent, Batches: batchesJSON(t, b)}, 200)
				want := int64(0)
				if kind == PhaseThinking && tokens > 0 {
					want = tokens
				}
				if got := lastGenerating(t, st).Tokens; got != want {
					t.Fatalf("tokens = %d want %d", got, want)
				}
			})
		}
	}
}

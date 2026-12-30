package wslive

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsredact"
)

func (st *State) applyAgent(ev Event, at int64) error {
	var batches []BatchView
	if ev.Batches != nil {
		batches = st.normalizeBatches(ev.Batches)
	}
	if ev.AgentID == "" {
		if ev.Status != "" || ev.ParentID != "" || ev.Label != "" || ev.SessionKey != "" || ev.AgentKind != "" || ev.Harness != "" || ev.TierBundle != "" || ev.TierBundleTier != "" || ev.ActiveMs != 0 || ev.ActivityStartedAt != 0 || ev.TurnStartedAt != 0 || ev.LastTurnStartedAt != 0 || ev.BackgroundTasks != 0 || ev.Holding || ev.HoldingShell || ev.Alive || ev.Compacting || ev.Compactions != 0 || ev.CompactionWarnings != 0 || ev.CompactOrigin != "" || hasTelemetry(ev) || ev.Observed != nil || ev.OutputRate != nil {
			return fmt.Errorf("the lead takes only batches and caption; set agentId for a subagent")
		}
		st.setActivity(&st.lead, ev, batches)
		if ev.LeadGeneratingSet {
			st.lead.generating = st.normalizeGenerating(ev.LeadGenerating, at)
		} else if g := st.lead.generating; g != nil && g.Kind == PhaseTool {
			// A batch refresh may still describe a previous same-name call.
			// Only a strictly later call start proves this block was consumed;
			// ambiguous/equal clocks rely on the mapper's explicit clear.
			for _, b := range batches {
				if b.Running != nil && b.Running.ToolName == g.ToolName && b.Running.StartedAt > g.PhaseStartedAt {
					st.lead.generating = nil
				}
				for _, c := range b.Calls {
					if c.Name == g.ToolName && c.StartedAt > g.PhaseStartedAt {
						st.lead.generating = nil
					}
				}
			}
		}
		st.leadLiveAt = max(st.leadLiveAt, ev.LeadLiveAt)
		return nil
	}
	switch ev.Status {
	case "", StatusRunning, StatusDone, StatusFailed:
	default:
		return fmt.Errorf("agent status must be %q, %q, or %q", StatusRunning, StatusDone, StatusFailed)
	}
	switch ev.AgentKind {
	case "", AgentKindPi:
	default:
		return fmt.Errorf("agentKind must be %q or absent", AgentKindPi)
	}
	a := st.agent(ev.AgentID, at)
	if ev.AgentKind != "" {
		a.kind = ev.AgentKind
	}
	if h := cleanLine(ev.Harness, 32); h != "" {
		a.harness = h
	}
	if ev.AgentKind == AgentKindPi || ev.TierBundle != "" {
		a.tierBundle = cleanLine(ev.TierBundle, 128)
		if a.tierBundle != "" {
			a.tierBundleTier = cleanLine(ev.TierBundleTier, 128)
		} else {
			a.tierBundleTier = ""
		}
	}
	if ev.ParentID != "" && ev.ParentID != ev.AgentID && agentIDPattern.MatchString(ev.ParentID) {
		a.parentID = ev.ParentID
	}
	if ev.Label != "" {
		a.label = cleanLine(st.scrub.scrub(ev.Label), LabelRunes)
	}
	if ev.SessionKey != "" {
		a.replyID = wsmailbox.ReplyID(strings.TrimSpace(ev.SessionKey))
	}
	st.setActivity(&a.activityState, ev, batches)
	st.setTelemetry(a, ev)
	switch ev.Status {
	case StatusRunning:
		if a.status != StatusRunning && a.kind != AgentKindPi {
			a.turnStartedAt = at
		}
		a.status, a.endedAt, a.endUnknown = StatusRunning, 0, false
	case StatusDone, StatusFailed:
		if a.status == StatusRunning && ev.EndUnknown && a.kind != AgentKindPi {
			// Observation ended, not necessarily the subagent: the end time
			// is the observation's end, flagged unknown, and the unobserved
			// span adds no work. An observation end before the row's start
			// (a row a replay rebuilt, whose start carries the replay's
			// clock, closed at its restored snapshot's time) moves the start
			// to it.
			a.startedAt = min(a.startedAt, at)
			a.endedAt, a.turnStartedAt, a.endUnknown = at, 0, true
		} else if a.status == StatusRunning {
			a.endedAt, a.endUnknown = at, false
			if a.kind != AgentKindPi {
				if a.turnStartedAt > 0 && at > a.turnStartedAt {
					a.activeMs += at - a.turnStartedAt
				}
				a.turnStartedAt = 0
			}
		}
		a.status = ev.Status
		a.permission = nil
		if ev.AgentKind != AgentKindPi {
			a.holding, a.holdingShell, a.alive, a.compacting = false, false, false, false
		}
		st.batchesEnded += uint64(len(closeBatches(&a.activityState, at)))
	}
	if ev.AgentKind == AgentKindPi {
		// Pi's record owns timing and background count, independent of the
		// presentation status: held-but-idle agents can appear running without
		// an active turn, and background work clears back to zero when done.
		a.activityStartedAt = max(ev.ActivityStartedAt, 0)
		a.activeMs = max(ev.ActiveMs, 0)
		a.turnStartedAt = max(ev.TurnStartedAt, 0)
		a.lastTurnStartedAt = max(ev.LastTurnStartedAt, 0)
		a.bgTasks = max(ev.BackgroundTasks, 0)
		a.holding = ev.Holding
		a.holdingShell = ev.Holding && ev.HoldingShell
		a.alive = ev.Alive
		a.compacting = ev.Compacting
		a.compactions = min(max(ev.Compactions, 0), MaxCompactions)
		a.compactionWarnings = max(ev.CompactionWarnings, 0)
		a.compactOrigin = knownCompactOrigin(ev.CompactOrigin)
	} else if ev.BackgroundTasks > 0 || ev.Status == StatusFailed {
		a.bgTasks = max(ev.BackgroundTasks, 0)
	}
	if a.status != StatusRunning {
		// An ended subagent produces no output, so it shows no rate.
		a.outputTps = 0
	}
	return nil
}

// normalizeGenerating copies hosted progress, bounding display fields without
// accepting reply text or tool arguments. A nil or unknown phase clears it.
func (st *State) normalizeGenerating(in *GeneratingView, at int64) *GeneratingView {
	if in == nil {
		return nil
	}
	g := *in
	if g.PhaseStartedAt <= 0 {
		g.PhaseStartedAt = at
	}
	switch g.Kind {
	case PhaseThinking:
		g.ToolName, g.Chars, g.Tokens = "", 0, max(g.Tokens, 0)
	case PhaseReplying:
		g.ToolName, g.Chars, g.Tokens = "", 0, 0
	case PhaseTool:
		g.ToolName = cleanToolName(st.scrub.scrub(g.ToolName))
		g.Chars, g.Tokens = max(g.Chars, 0), 0
	default:
		return nil
	}
	return &g
}

// Agent kinds an agent event's AgentKind takes.
const (
	// AgentKindPi is a Pi subagent the session spawned through ws (the
	// pi.* tools), which the daemon's agent runner hosts.
	AgentKindPi = "pi"
)

// knownCompactOrigin is origin when it is a known compaction origin, else "".
func knownCompactOrigin(origin string) string {
	switch origin {
	case CompactOriginAuto, CompactOriginManual, CompactOriginNative:
		return origin
	}
	return ""
}

// knownAgentKind is kind when it is a known agent kind, else "".
func knownAgentKind(kind string) string {
	if kind == AgentKindPi {
		return kind
	}
	return ""
}

// hasTelemetry reports an event that carries any subagent telemetry field.
func hasTelemetry(ev Event) bool {
	return ev.Model != "" || ev.Effort != "" || ev.ContextTokens != nil || ev.OutputTps != nil || ev.ContextWindow != nil || ev.ContextCompaction != nil
}

// setTelemetry takes the event's telemetry fields that are present and
// valid; the rest keep their held values.
func (st *State) setTelemetry(a *agentState, ev Event) {
	if m := cleanLine(st.scrub.scrub(ev.Model), ModelRunes); m != "" {
		a.model = m
	}
	if e := cleanLine(st.scrub.scrub(ev.Effort), EffortRunes); e != "" {
		a.effort = e
	}
	if n := ev.ContextTokens; n != nil && *n >= 0 && *n <= MaxContextTokens {
		a.contextTokens = int64(math.Round(*n))
	}
	windowKnown := false
	if n := ev.ContextWindow; n != nil && *n >= 0 && *n <= MaxContextTokens {
		a.contextWindow = int64(math.Round(*n))
		windowKnown = a.contextWindow > 0
	}
	// An event that names the window is the whole scale: the compaction
	// thresholds are resolved against that window, so a nil value clears
	// thresholds the new window dropped. Without a window the held scale stays.
	if windowKnown || ev.ContextCompaction != nil {
		a.contextCompaction = normalizeCompaction(ev.ContextCompaction)
	}
	if r := ev.OutputTps; r != nil && *r >= 0 && *r <= MaxOutputTps {
		a.outputTps = *r
	}
}

func (st *State) setActivity(act *activityState, ev Event, batches []BatchView) {
	if ev.Batches != nil {
		fresh := act.setBatches(batches)
		st.batchesEnded += uint64(len(fresh))
		if act == &st.lead {
			st.turnBatches += len(fresh)
			st.completeCalls(batches, fresh, true)
		}
	}
	if ev.Caption != nil {
		act.caption = cleanLine(st.scrub.scrub(*ev.Caption), CaptionRunes)
	}
}

func batchKey(b BatchView) string {
	return b.Epoch + "/" + strconv.FormatInt(b.Seq, 10)
}

// setBatches replaces the batch list, adding every newly finished batch to
// the done and failed totals once, and returns those batches. The whole list
// is counted; only its newest BatchCap are kept.
func (act *activityState) setBatches(batches []BatchView) []BatchView {
	fresh := act.countFinished(batches, true)
	if len(batches) > BatchCap {
		batches = batches[len(batches)-BatchCap:]
	}
	act.batches = batches
	return fresh
}

// flushTools moves pending completions into this intake's ordered ring append.
func (st *State) flushTools(res *Result) {
	res.Ring = append(res.Ring, st.FlushTools()...)
}

// FlushTools returns and clears pending completed-call entries. The owner
// appends them before any external conversation entry, under its ring barrier.
func (st *State) FlushTools() []RingEntry {
	entries := st.pending
	st.pending = nil
	return entries
}

// ToolGap is a copy of the lead's in-flight calls, under the historical name.
// Like every State method it runs on the state's owner goroutine.
func (st *State) ToolGap() *ToolSummary {
	var g toolGap
	for _, b := range st.lead.batches {
		if b.Running == nil {
			continue
		}
		live := BatchView{ToolNames: b.ToolNames, StartedAt: b.StartedAt}
		if len(b.Calls) == 0 {
			r := b.Running
			live.ToolNames = []string{r.ToolName}
			live.CallCount = 1 + r.OthersRunning
			live.Calls = []BatchCall{{Name: r.ToolName, ArgsPreview: r.ArgsPreview}}
		} else {
			for _, c := range b.Calls {
				if !c.ended {
					live.Calls = append(live.Calls, c)
				}
			}
			// Calls is a capped detail window. Running.Done still counts
			// completed calls outside it, so retain the unlisted live count.
			live.CallCount = max(len(live.Calls), b.CallCount-b.Running.Done)
			if len(live.Calls) == 0 && live.CallCount > 0 {
				r := b.Running
				live.ToolNames = []string{r.ToolName}
				live.Calls = []BatchCall{{Name: r.ToolName, ArgsPreview: r.ArgsPreview}}
			}
		}
		if live.CallCount == 0 {
			continue
		}
		g.add(live)
		if len(b.Calls) == 0 && len(g.batches) > 0 {
			g.batches[len(g.batches)-1].CallArgs = []ToolCallArgs{{Name: b.Running.ToolName, ArgsPreview: b.Running.ArgsPreview}}
		}
	}
	return g.summary()
}

// countFinished counts each newly finished batch of list once and returns
// them in list order. With prune, list is the adapter's whole list and the
// batches it no longer holds are forgotten: an adapter drops a finished
// batch only after a delivered call carried it, so a forgotten one never
// comes back to be counted again.
func (act *activityState) countFinished(list []BatchView, prune bool) []BatchView {
	var fresh []BatchView
	if act.counted == nil {
		act.counted = map[string]bool{}
	}
	listed := make(map[string]bool, len(list))
	for _, b := range list {
		key := batchKey(b)
		listed[key] = true
		if b.EndedAt > 0 && !act.counted[key] {
			act.counted[key] = true
			act.done += b.CallCount - b.Failed
			act.failed += b.Failed
			fresh = append(fresh, b)
		}
	}
	if prune {
		for key := range act.counted {
			if !listed[key] {
				delete(act.counted, key)
			}
		}
	}
	return fresh
}

// totals is done and failed including the running batch's finished calls.
func (act *activityState) totals() (int, int) {
	done, failed := act.done, act.failed
	for _, b := range act.batches {
		if b.Running != nil {
			done += max(b.Running.Done-b.Failed, 0)
			failed += b.Failed
		}
	}
	return done, failed
}

// closeBatches ends a running batch and drops a generating message, as the
// host batch model does at a turn's or an agent's end: calls still
// unfinished count as failed. It returns the batches it newly finished.
func closeBatches(act *activityState, at int64) []BatchView {
	act.generating = nil
	kept := act.batches[:0]
	for _, b := range act.batches {
		if b.Generating != nil {
			continue
		}
		if b.Running != nil {
			b.Failed = min(b.Failed+max(b.CallCount-b.Running.Done, 0), b.CallCount)
			for i := range b.Calls {
				c := &b.Calls[i]
				if !c.ended {
					c.EndedAt, c.Failed, c.ended = at, true, true
				}
			}
			b.Running, b.EndedAt = nil, max(at, b.StartedAt)
		}
		kept = append(kept, b)
	}
	act.batches = kept
	return act.countFinished(kept, false)
}

// refreshPhases recomputes each phase, restarting its clock on a change.
func (st *State) refreshPhases(at int64) {
	lead := derivePhase(&st.lead)
	if st.compactStartedAt > 0 && lead != PhasePermission {
		lead = PhaseCompacting
	}
	if lead == "" {
		switch {
		case st.reply != nil:
			lead = PhaseReplying
		case st.turnStartedAt > 0:
			lead = PhaseThinking
		default:
			lead = PhaseIdle
		}
	}
	st.lead.setPhase(lead, at)
	if lead == PhaseCompacting {
		st.lead.phaseStartedAt = st.compactStartedAt
	}
	for _, a := range st.agents {
		phase := derivePhase(&a.activityState)
		if phase == "" {
			phase = PhaseIdle
			if a.status == StatusRunning {
				phase = PhaseThinking
			}
		}
		a.setPhase(phase, at)
	}
}

// derivePhase is the phase the activity shows by itself, or "" when it
// shows none.
func derivePhase(act *activityState) string {
	if act.permission != nil {
		return PhasePermission
	}
	if act.generating != nil {
		return act.generating.Kind
	}
	if n := len(act.batches); n > 0 {
		last := act.batches[n-1]
		if last.Generating != nil {
			return last.Generating.Kind
		}
		if last.Running != nil {
			return PhaseTool
		}
	}
	return ""
}

func (act *activityState) setPhase(phase string, at int64) {
	if g := act.generating; g != nil && g.Kind == phase {
		// Consecutive blocks can have the same kind. Their clock is the
		// block's own start, also when returning from permission/compaction.
		act.phase, act.phaseStartedAt = phase, g.PhaseStartedAt
		return
	}
	if phase == act.phase {
		return
	}
	act.phase, act.phaseStartedAt = phase, at
	if n := len(act.batches); n > 0 && act.batches[n-1].Generating != nil && act.batches[n-1].Generating.Kind == phase {
		act.phaseStartedAt = act.batches[n-1].Generating.PhaseStartedAt
	}
	if phase == PhasePermission {
		act.phaseStartedAt = act.permission.StartedAt
	}
}

// retain keeps every running agent (up to RunningAgentCap, least recently
// updated dropped first) and the FinishedAgentCap most recently finished.
func (st *State) retain() {
	st.refreshSpawnAliases()
	groups := make(map[string][]*agentState, len(st.agents))
	for _, a := range st.agents {
		id := a.id
		if target := st.spawnAliases[id]; st.agents[target] != nil {
			id = target
		}
		groups[id] = append(groups[id], a)
	}
	canonical := func(id string) string {
		if target := st.spawnAliases[id]; st.agents[target] != nil {
			return target
		}
		return id
	}
	protected := make(map[string]bool, len(groups))
	for id := range groups {
		a := st.agents[id]
		if a.status == StatusRunning || a.bgTasks > 0 || a.holding || a.alive {
			protected[id] = true
		}
	}
	seeds := make([]string, 0, len(protected))
	for id := range protected {
		seeds = append(seeds, id)
	}
	visited := make(map[string]bool, len(groups))
	for _, start := range seeds {
		clear(visited)
		visited[start] = true
		cur := start
		for {
			a := st.agents[cur]
			if a == nil || a.parentID == "" {
				break
			}
			p := canonical(a.parentID)
			if visited[p] || st.agents[p] == nil || groups[p] == nil {
				break
			}
			visited[p] = true
			protected[p] = true
			cur = p
		}
	}
	var running, finished []*agentState
	for id := range groups {
		a := st.agents[id]
		if protected[id] {
			running = append(running, a)
		} else {
			finished = append(finished, a)
		}
	}
	drop := func(list []*agentState, keep int, newer func(a, b *agentState) bool) {
		if len(list) <= keep {
			return
		}
		sort.Slice(list, func(i, j int) bool { return newer(list[i], list[j]) })
		for _, a := range list[keep:] {
			for _, producer := range groups[a.id] {
				delete(st.agents, producer.id)
			}
			if a.status != StatusRunning {
				st.pushEvicted(a.id)
			}
		}
	}
	drop(running, RunningAgentCap, func(a, b *agentState) bool {
		if a.touched != b.touched {
			return a.touched > b.touched
		}
		return a.id < b.id
	})
	drop(finished, FinishedAgentCap, func(a, b *agentState) bool {
		if a.endedAt != b.endedAt {
			return a.endedAt > b.endedAt
		}
		return a.id < b.id
	})
	st.trimEvicted()
	// Alias tombstones have the same bounded lifetime as ordinary evictions.
	for _, identities := range []map[string]string{st.spawnAliases, st.spawnReplies} {
		for alias, target := range identities {
			if st.agents[target] == nil && !st.isEvicted(target) {
				delete(identities, alias)
			}
		}
	}
}

// SeedFinished takes the finished subagents (done or failed) of prev, a
// snapshot an earlier writer left for this session, so a restarted writer
// does not lose them; retain still bounds them. A snapshot of another
// session, an agent the state already holds, and an agent prev shows
// running are skipped: no end will come for a running one.
func (st *State) SeedFinished(prev Snapshot) {
	if prev.ReplyID != st.replyID {
		return
	}
	st.workflowModeApplied, st.workflowModeEffective = prev.WorkflowModeApplied, prev.WorkflowModeEffective
	st.workflowModeStale, st.workflowModeFallback = prev.WorkflowModeStale, prev.WorkflowModeFallback
	for _, p := range prev.Agents {
		if p.Status != StatusDone && p.Status != StatusFailed {
			continue
		}
		if _, ok := st.agents[p.ID]; ok || !agentIDPattern.MatchString(p.ID) {
			continue
		}
		tierBundle := cleanLine(p.TierBundle, 128)
		var tierBundleTier string
		if tierBundle != "" {
			tierBundleTier = cleanLine(p.TierBundleTier, 128)
		}
		a := &agentState{
			id:                p.ID,
			label:             cleanLine(st.scrub.scrub(p.Label), LabelRunes),
			replyID:           p.ReplyID,
			kind:              knownAgentKind(p.AgentKind),
			harness:           cleanLine(p.Harness, 32),
			tierBundle:        tierBundle,
			tierBundleTier:    tierBundleTier,
			status:            p.Status,
			startedAt:         p.StartedAt,
			endedAt:           p.EndedAt,
			endUnknown:        p.EndUnknown || AgyObservationEnded(p.ID, p.Status),
			activeMs:          p.ActiveMs,
			lastTurnStartedAt: max(p.LastTurnStartedAt, 0),
			touched:           p.EndedAt,
			// The runner republishes Holding, HoldingShell, Alive, and
			// Compacting from RAM after it restores the conversation.
			// TurnStartedAt and ActivityStartedAt likewise stay zero
			// here: live timing returns only with the authoritative
			// Pi reprojection, never from the seeded snapshot.
			// LastTurnStartedAt is retained on settled rows so HUD cards
			// keep wakeup recency across restart seeding.
			model:              cleanLine(st.scrub.scrub(p.Model), ModelRunes),
			effort:             cleanLine(st.scrub.scrub(p.Effort), EffortRunes),
			contextTokens:      p.ContextTokens,
			contextWindow:      max(p.ContextWindow, 0),
			compactions:        min(max(p.Compactions, 0), MaxCompactions),
			compactionWarnings: max(p.CompactionWarnings, 0),
			compactOrigin:      knownCompactOrigin(p.CompactOrigin),
		}
		a.contextCompaction = normalizeCompaction(p.ContextCompaction)
		if p.ParentID != p.ID && agentIDPattern.MatchString(p.ParentID) {
			a.parentID = p.ParentID
		}
		a.caption = cleanLine(st.scrub.scrub(p.Caption), CaptionRunes)
		a.phase, a.phaseStartedAt = PhaseIdle, p.PhaseStartedAt
		a.done, a.failed = p.Done, p.Failed
		a.counted = map[string]bool{}
		for _, b := range p.Batches {
			if b.Running != nil || b.Generating != nil {
				continue
			}
			a.batches = append(a.batches, b.clone())
			a.counted[batchKey(b)] = true
		}
		st.agents[a.id] = a
		st.unmarkEvicted(a.id)
	}
	st.retain()
}

// Snapshot is the state as a snapshot, stamped with now (epoch ms).
//
// Its observed models (Lead.Observed, Agent.Observed, ObservedAgents values)
// are shared with the state, not cloned: State publishes them read-only
// (summarizeObserved) and replaces them whole, so an earlier snapshot keeps
// the models it was taken with. A caller must not write into one; the
// dashboard's evidence overlay already shares the same models
// (ObservedEvidence). Everything else is the caller's own copy.
func (st *State) Snapshot(now int64) Snapshot {
	snap := Snapshot{
		SchemaVersion:         SchemaVersion,
		ReplyID:               st.replyID,
		Adapter:               st.adapter,
		UpdatedAt:             now,
		HeartbeatMs:           HeartbeatInterval.Milliseconds(),
		WorkflowModeApplied:   st.workflowModeApplied,
		WorkflowModeEffective: st.workflowModeEffective,
		WorkflowModeStale:     st.workflowModeStale,
		WorkflowModeFallback:  st.workflowModeFallback,
		Lead: Lead{
			Observed:         st.observed[""],
			LastTurnOutput:   cloneObservation(st.lastTurnOutput),
			OutputRate:       cloneOutputRate(st.outputRate),
			Activity:         st.lead.view(),
			LiveAt:           st.leadLiveAt,
			TurnStartedAt:    st.turnStartedAt,
			TurnOrigin:       st.turnOrigin,
			TurnAddedTokens:  st.turnAddedTokens,
			PreviousTurnMs:   st.previousTurnMs,
			ReasoningSummary: cloneSummary(st.summary.current),
		},
	}
	if st.reply != nil {
		reply := *st.reply
		snap.Lead.Reply = &reply
	}
	snap.Lead.ToolGap = st.ToolGap()
	snap.Usage = st.usage.clone()
	snap.Host = st.host.clone()
	snap.Commands = append([]SlashCommand(nil), st.commands...)
	for _, a := range st.agents {
		var tierBundleTier string
		if a.tierBundle != "" {
			tierBundleTier = a.tierBundleTier
		}
		snap.Agents = append(snap.Agents, Agent{
			Activity:          a.view(),
			ID:                a.id,
			ParentID:          a.parentID,
			Label:             a.label,
			ReplyID:           a.replyID,
			Status:            a.status,
			StartedAt:         a.startedAt,
			EndedAt:           a.endedAt,
			EndUnknown:        a.endUnknown,
			ActivityStartedAt: a.activityStartedAt,
			ActiveMs:          a.activeMs,
			TurnStartedAt:     a.turnStartedAt,
			LastTurnStartedAt: a.lastTurnStartedAt,
			AgentKind:         a.kind,
			Harness:           a.harness,
			TierBundle:        a.tierBundle,
			TierBundleTier:    tierBundleTier,

			Observed:           st.observed[a.id],
			Model:              a.model,
			Effort:             a.effort,
			ContextTokens:      a.contextTokens,
			OutputTps:          a.outputTps,
			ContextWindow:      a.contextWindow,
			ContextCompaction:  normalizeCompaction(a.contextCompaction),
			BackgroundTasks:    a.bgTasks,
			Holding:            a.holding,
			HoldingShell:       a.holdingShell,
			Alive:              a.alive,
			Compacting:         a.compacting,
			Compactions:        a.compactions,
			CompactionWarnings: a.compactionWarnings,
			CompactOrigin:      a.compactOrigin,
		})
	}
	sort.Slice(snap.Agents, func(i, j int) bool {
		if snap.Agents[i].StartedAt != snap.Agents[j].StartedAt {
			return snap.Agents[i].StartedAt < snap.Agents[j].StartedAt
		}
		return snap.Agents[i].ID < snap.Agents[j].ID
	})
	snap.Agents = mergeSpawnAgents(snap.Agents, st.spawnAliases)
	for id, o := range st.observed {
		if id == "" {
			continue
		}
		if snap.ObservedAgents == nil {
			snap.ObservedAgents = map[string]*ObservedModel{}
		}
		snap.ObservedAgents[id] = o
	}
	return snap
}

func (act *activityState) view() Activity {
	done, failed := act.totals()
	out := Activity{Phase: act.phase, PhaseStartedAt: act.phaseStartedAt, Done: done, Failed: failed, Caption: act.caption}
	if len(act.batches) > 0 {
		out.Batches = make([]BatchView, len(act.batches))
		for i, b := range act.batches {
			out.Batches[i] = b.clone()
		}
	}
	if act.generating != nil {
		g := *act.generating
		out.Batches = append(out.Batches, BatchView{StartedAt: g.PhaseStartedAt, Generating: &g})
	}
	if act.permission != nil {
		p := *act.permission
		out.Permission = &p
	}
	return out
}

func (b BatchView) clone() BatchView {
	b.ToolNames = append([]string(nil), b.ToolNames...)
	b.Calls = append([]BatchCall(nil), b.Calls...)
	if b.Usage != nil {
		u := *b.Usage
		b.Usage = &u
	}
	if b.Running != nil {
		r := *b.Running
		b.Running = &r
	}
	if b.Generating != nil {
		g := *b.Generating
		b.Generating = &g
	}
	return b
}

// batchIn is a batch as an adapter sends it; pointers tell absent from zero.
type batchIn struct {
	Epoch      string          `json:"epoch"`
	Seq        int64           `json:"seq"`
	ToolNames  []any           `json:"toolNames"`
	CallCount  int             `json:"callCount"`
	Failed     int             `json:"failed"`
	StartedAt  int64           `json:"startedAt"`
	EndedAt    *int64          `json:"endedAt"`
	Running    *RunningView    `json:"running"`
	Generating *GeneratingView `json:"generating"`
	// Usage and Calls are optional, and parsed apart so a malformed one is
	// dropped alone and never takes the batch with it.
	Usage json.RawMessage   `json:"usage"`
	Calls []json.RawMessage `json:"calls"`
}

// callIn is one entry of a batch's calls as an adapter sends it.
type callIn struct {
	Name        string `json:"name"`
	StartedAt   int64  `json:"startedAt"`
	EndedAt     int64  `json:"endedAt"`
	Failed      bool   `json:"failed"`
	ArgsPreview string `json:"argsPreview"`
	ID          string `json:"id"`
	InBytes     int    `json:"inBytes"`
	OutBytes    int    `json:"outBytes"`
}

var epochPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// normalizeBatches validates and bounds an adapter's batch list: a
// malformed batch is dropped, names and previews are cleaned and capped, and
// only the newest BatchWireCap are kept (setBatches keeps BatchCap of them).
func (st *State) normalizeBatches(raw []json.RawMessage) []BatchView {
	out := []BatchView{}
	for _, item := range raw {
		if b, ok := st.normalizeBatch(item); ok {
			out = append(out, b)
		}
	}
	if len(out) > BatchWireCap {
		out = out[len(out)-BatchWireCap:]
	}
	return out
}

func (st *State) normalizeBatch(raw json.RawMessage) (BatchView, bool) {
	var in batchIn
	if json.Unmarshal(raw, &in) != nil {
		return BatchView{}, false
	}
	if in.Seq <= 0 || in.CallCount < 0 || in.Failed < 0 || in.Failed > in.CallCount || in.StartedAt < 0 {
		return BatchView{}, false
	}
	present := 0
	for _, set := range []bool{in.EndedAt != nil, in.Running != nil, in.Generating != nil} {
		if set {
			present++
		}
	}
	if present != 1 {
		return BatchView{}, false
	}
	out := BatchView{Seq: in.Seq, ToolNames: []string{}, CallCount: in.CallCount, Failed: in.Failed, StartedAt: in.StartedAt}
	if epochPattern.MatchString(in.Epoch) {
		out.Epoch = in.Epoch
	}
	for _, name := range in.ToolNames {
		s, ok := name.(string)
		if !ok || strings.TrimSpace(s) == "" || len(out.ToolNames) >= ToolNameCap {
			continue
		}
		s = cleanToolName(st.scrub.scrub(s))
		dup := false
		for _, have := range out.ToolNames {
			dup = dup || have == s
		}
		if !dup {
			out.ToolNames = append(out.ToolNames, s)
		}
	}
	switch {
	case in.EndedAt != nil:
		if *in.EndedAt <= 0 {
			return BatchView{}, false
		}
		out.EndedAt = *in.EndedAt
	case in.Running != nil:
		r := *in.Running
		if r.Done < 0 || r.OthersRunning < 0 || r.StartedAt < 0 {
			return BatchView{}, false
		}
		r.ToolName = cleanToolName(r.ToolName)
		r.ArgsPreview = st.argsPreview(r.ArgsPreview)
		out.Running = &r
	default:
		g := *in.Generating
		g.Tokens = max(g.Tokens, 0)
		if g.Kind != PhaseThinking {
			g.Tokens = 0
		}
		switch g.Kind {
		case PhaseThinking, PhaseReplying:
			g.ToolName, g.Chars = "", 0
		case PhaseTool:
			if g.Chars < 0 {
				return BatchView{}, false
			}
			g.ToolName = cleanToolName(g.ToolName)
		default:
			return BatchView{}, false
		}
		if g.PhaseStartedAt < 0 {
			return BatchView{}, false
		}
		out.Generating = &g
	}
	if in.Generating == nil {
		out.Calls = st.normalizeCalls(in.Calls, in.CallCount)
		out.Usage = normalizeTokens(in.Usage)
	}
	return out, true
}

// normalizeCalls is a batch's per-call entries: a malformed entry is
// dropped, names are scrubbed and capped like toolNames, argument previews
// are scrubbed and capped like the running call's, unknown or inconsistent
// clocks read 0, and at most BatchCallCap (and never more than the batch's
// callCount) are kept. nil when none is left.
func (st *State) normalizeCalls(raw []json.RawMessage, callCount int) []BatchCall {
	var out []BatchCall
	for pos, item := range raw {
		if len(out) >= min(BatchCallCap, callCount) {
			break
		}
		var in callIn
		if json.Unmarshal(item, &in) != nil || strings.TrimSpace(in.Name) == "" {
			continue
		}
		c := BatchCall{
			ended:       in.EndedAt > 0,
			pos:         pos,
			Name:        cleanToolName(st.scrub.scrub(in.Name)),
			StartedAt:   max(in.StartedAt, 0),
			Failed:      in.Failed,
			ArgsPreview: st.argsPreview(in.ArgsPreview),
			ID:          callID(in.ID),
			InBytes:     max(in.InBytes, 0),
			OutBytes:    max(in.OutBytes, 0),
		}
		if in.EndedAt >= c.StartedAt {
			c.EndedAt = in.EndedAt
		}
		out = append(out, c)
	}
	return out
}

// callID is an adapter's call ID as a batch keeps it: the adapter already
// normalized it (wsaudit.NormalizeID) and it is kept as sent, never
// normalized again, so it still matches its audit events' call_id. One
// that no normalization yields (over CallIDMaxBytes) or that is not text
// (invalid UTF-8) is dropped.
func callID(id string) string {
	if len(id) > CallIDMaxBytes || !utf8.ValidString(id) {
		return ""
	}
	return id
}

// argsPreviewScanBytes bounds the text argsPreview scans: an adapter may
// send a whole raw argument object, and only its head can reach the
// ArgsPreviewCap-rune display, so the masking rules never run over more.
const argsPreviewScanBytes = 4096

// argsPreview is every argument preview the state keeps (a permission
// wait's, a running call's, a finished call's), whatever adapter sent it:
// session keys scrubbed (before any cut, so none is cut in half), bounded
// to its head, credentials masked (wsredact.Secrets, best-effort), then one
// line capped at ArgsPreviewCap. It is the one place an argument preview
// enters the state, so a preview is never stored, shown, or written to the
// ring unmasked.
func (st *State) argsPreview(s string) string {
	// Older adapters may send the raw input JSON as their preview. Inspect
	// only within the existing scan bound; never parse unbounded payloads.
	if len(s) <= argsPreviewScanBytes && strings.HasPrefix(strings.TrimSpace(s), "{") {
		var input map[string]any
		if json.Unmarshal([]byte(s), &input) == nil {
			if summary := ToolInputSummary(input, nil); summary != "" {
				s = summary
			}
		}
	}
	s = st.scrub.scrub(s)
	if len(s) > argsPreviewScanBytes {
		cut := argsPreviewScanBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return cleanLine(wsredact.Secrets(s), ArgsPreviewCap)
}

// normalizeTokens is a batch's usage: negative counts read 0, and nil when
// absent, malformed, or all zero.
func normalizeTokens(raw json.RawMessage) *TokenUsage {
	if len(raw) == 0 {
		return nil
	}
	var in TokenUsage
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	u := TokenUsage{Input: max(in.Input, 0), Output: max(in.Output, 0), CacheRead: max(in.CacheRead, 0), CacheWrite: max(in.CacheWrite, 0)}
	if u == (TokenUsage{}) {
		return nil
	}
	return &u
}

// normalizeUsage is a status event's figures as the snapshot keeps them:
// negative or out-of-range numbers read as unknown, a limit of another kind
// is dropped (the last of a kind wins, the 5-hour limit first), and nil when
// nothing is left.
func normalizeUsage(ev Event) *Usage {
	u := &Usage{Background: taskCount(ev.Background), Monitors: taskCount(ev.Monitors), LimitsAsOf: max(ev.LimitsAsOf, 0)}
	if c := ev.Context; c != nil {
		ctx := &UsageContext{Window: max(c.Window, 0)}
		if c.Tokens != nil && *c.Tokens >= 0 {
			tokens := *c.Tokens
			ctx.Tokens = &tokens
		}
		switch {
		case ctx.Tokens == nil:
		case c.Percent != nil && *c.Percent >= 0:
			pct := *c.Percent
			ctx.Percent = &pct
		case ctx.Window > 0:
			pct := float64(*ctx.Tokens) / float64(ctx.Window) * 100
			ctx.Percent = &pct
		}
		if c.CacheHit != nil && *c.CacheHit >= 0 && *c.CacheHit <= 100 {
			hit := *c.CacheHit
			ctx.CacheHit = &hit
		}
		if comp := normalizeCompaction(c.Compaction); comp != nil {
			ctx.Compaction = comp
		}
		if ctx.Window > 0 || ctx.Tokens != nil || ctx.Compaction != nil {
			u.Context = ctx
		}
	}
	byKind := map[string]UsageLimit{}
	for _, l := range ev.Limits {
		if (l.Kind != LimitFiveHour && l.Kind != LimitSevenDay) || l.Percent < 0 {
			continue
		}
		byKind[l.Kind] = UsageLimit{Kind: l.Kind, Percent: l.Percent, ResetsAt: max(l.ResetsAt, 0)}
	}
	for _, kind := range []string{LimitFiveHour, LimitSevenDay} {
		if l, ok := byKind[kind]; ok {
			u.Limits = append(u.Limits, l)
		}
	}
	if c := ev.Cost; c != nil && c.USD >= 0 {
		cost := *c
		cost.Incomplete = cost.Incomplete && cost.Estimate
		u.Cost = &cost
	}
	if u.Context == nil && u.Limits == nil && u.Cost == nil && u.Background == nil && u.Monitors == nil {
		return nil
	}
	return u
}

// usageContextTokens returns the reported context token count when present.
func usageContextTokens(u *Usage) (int64, bool) {
	if u == nil || u.Context == nil || u.Context.Tokens == nil {
		return 0, false
	}
	return *u.Context.Tokens, true
}

// clone is a deep copy, so a snapshot never shares the state's pointers.
func (u *Usage) clone() *Usage {
	if u == nil {
		return nil
	}
	out := &Usage{Limits: append([]UsageLimit(nil), u.Limits...), LimitsAsOf: u.LimitsAsOf, Background: taskCount(u.Background), Monitors: taskCount(u.Monitors)}
	if u.Context != nil {
		c := *u.Context
		if c.Tokens != nil {
			v := *c.Tokens
			c.Tokens = &v
		}
		if c.Percent != nil {
			v := *c.Percent
			c.Percent = &v
		}
		if c.CacheHit != nil {
			v := *c.CacheHit
			c.CacheHit = &v
		}
		if c.Compaction != nil {
			comp := *c.Compaction
			if len(comp.Milestones) > 0 {
				comp.Milestones = append([]int64(nil), comp.Milestones...)
			} else {
				comp.Milestones = nil
			}
			c.Compaction = &comp
		}
		out.Context = &c
	}
	if u.Cost != nil {
		c := *u.Cost
		out.Cost = &c
	}
	return out
}

func normalizeCompaction(in *UsageCompaction) *UsageCompaction {
	if in == nil {
		return nil
	}
	out := &UsageCompaction{
		Soft:            max(in.Soft, 0),
		Hard:            max(in.Hard, 0),
		AdvisoryEnabled: in.AdvisoryEnabled,
	}
	for _, m := range in.Milestones {
		if m > 0 {
			out.Milestones = append(out.Milestones, m)
		}
	}
	if out.Soft == 0 && out.Hard == 0 && len(out.Milestones) == 0 && !out.AdvisoryEnabled {
		return nil
	}
	return out
}

// commandNamePattern is a slash command's name without its slash, as the
// board-answer inbox takes it.
var commandNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,199}$`)

// normalizeCommands keeps the commands whose name (one leading slash
// dropped) is a valid name, the first of each name, at most CommandCap,
// with text capped and an unknown layer cleared; nil when none is left.
func normalizeCommands(in []SlashCommand) []SlashCommand {
	var out []SlashCommand
	seen := map[string]bool{}
	for _, c := range in {
		if len(out) == CommandCap {
			break
		}
		c.Name = strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if !commandNamePattern.MatchString(c.Name) || seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		c.Description = cleanLine(c.Description, CommandDescriptionRunes)
		c.Source = cleanLine(c.Source, 32)
		if c.Layer != LayerUser && c.Layer != LayerAgent {
			c.Layer = ""
		}
		out = append(out, c)
	}
	return out
}

// TurnTelemetry is a value-only view of the current turn's in-memory counters.
type TurnTelemetry struct {
	ContextTokens     int64
	HasContextTokens  bool
	ContextWindow     int64
	ContextPercent    float64
	HasContextPercent bool
	TurnAddedTokens   int64
	ToolBatches       int
	ToolCallsDone     int
	ToolCallsFailed   int
}

// TurnTelemetry reads counters without serializing or changing live state.
// Callers use the same synchronization as other State accessors.
func (st *State) TurnTelemetry() TurnTelemetry {
	done, failed := st.lead.totals()
	out := TurnTelemetry{TurnAddedTokens: st.turnAddedTokens, ToolBatches: st.turnBatches, ToolCallsDone: done, ToolCallsFailed: failed}
	if st.usage != nil && st.usage.Context != nil {
		c := st.usage.Context
		out.ContextWindow = c.Window
		if c.Tokens != nil {
			out.ContextTokens, out.HasContextTokens = *c.Tokens, true
		}
		if c.Percent != nil {
			out.ContextPercent, out.HasContextPercent = *c.Percent, true
		}
	}
	return out
}

func (st *State) refreshSpawnAliases() {
	identities := make([]Agent, 0, len(st.agents))
	for _, a := range st.agents {
		identities = append(identities, Agent{ID: a.id, ReplyID: a.replyID, AgentKind: a.kind})
		if a.kind == AgentKindPi && a.replyID != "" {
			if st.spawnReplies == nil {
				st.spawnReplies = map[string]string{}
			}
			st.spawnReplies[a.replyID] = a.id
		}
	}
	for i, j := range spawnAgentTargets(identities, st.spawnAliases) {
		if st.spawnAliases == nil {
			st.spawnAliases = map[string]string{}
		}
		st.spawnAliases[identities[i].ID] = identities[j].ID
	}
}

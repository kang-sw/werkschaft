package wsagent

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Writer-local previous seedSpawnRows projection, used to skip a redundant
// applyQuietBatch when the projected evidence, the writer revision, and the
// current AgentRows all still match. Stored only for the last applied batch
// (bounded by the kept selection and the evidence budget below);
// Evict/Restore/hydration/compaction side effects in seedSpawnRows always
// run before this check.

// seedEvidenceBudget bounds the batch payload bytes (plus a per-event
// allowance) one writer retains for the identical-batch comparison. Past
// it the projection is simply not cached and every pass applies; that
// fallback is correctness-neutral, only slower.
const seedEvidenceBudget = 512 << 10

// seedEvidence is the immutable comparison record of one projected
// SpawnAgentEvents event: only the fields that producer sets, with pointer
// fields snapshotted by value. Batches are shared with the event —
// SpawnAgentEvent marshals fresh JSON per projection and nothing mutates
// RawMessage bytes in place — keeping nil (keep held) distinct from empty
// (clear held).
type seedEvidence struct {
	kind, agentID, parentID, label, sessionKey string
	agentKind, harness, tierBundle             string
	tierBundleTier, status, model, effort      string
	compactOrigin                              string

	activityStartedAt, activeMs              int64
	turnStartedAt, lastTurnStartedAt         int64
	bgTasks, compactions, compactionWarnings int
	holding, holdingShell, alive, compacting bool

	batches    []json.RawMessage
	observed   *wslive.ModelObservation
	compaction *wslive.UsageCompaction

	ctxTokens, outputTps, ctxWindow          float64
	hasCtxTokens, hasOutputTps, hasCtxWindow bool
}

// seedEvidenceOf snapshots ev's projected evidence. ok is false when ev
// carries a field SpawnAgentEvents never sets, so the cache must not elide
// a real apply for it.
func seedEvidenceOf(ev wslive.Event) (seedEvidence, bool) {
	if ev.At != 0 || ev.EndUnknown || ev.Caption != nil || ev.PermissionDenial != nil ||
		ev.Tool != "" || ev.Args != nil || ev.Clear || ev.Text != "" || ev.Final ||
		ev.Origin != "" || ev.Cause != "" || ev.Source != "" || ev.Phase != "" ||
		ev.Trigger != "" || ev.CompactionBytes != 0 || ev.ResetSeq != 0 ||
		ev.Context != nil || len(ev.Limits) != 0 || ev.LimitsAsOf != 0 ||
		ev.Cost != nil || ev.Background != nil || ev.OutputRate != nil ||
		len(ev.Commands) != 0 || ev.Command != "" || ev.Reason != "" ||
		ev.ReasoningSummary != nil {
		return seedEvidence{}, false
	}
	e := seedEvidence{
		kind: ev.Kind, agentID: ev.AgentID, parentID: ev.ParentID, label: ev.Label,
		sessionKey: ev.SessionKey, agentKind: ev.AgentKind, harness: ev.Harness,
		tierBundle: ev.TierBundle, tierBundleTier: ev.TierBundleTier, status: ev.Status,
		model: ev.Model, effort: ev.Effort, compactOrigin: ev.CompactOrigin,
		activityStartedAt: ev.ActivityStartedAt, activeMs: ev.ActiveMs,
		turnStartedAt: ev.TurnStartedAt, lastTurnStartedAt: ev.LastTurnStartedAt,
		bgTasks: ev.BackgroundTasks, compactions: ev.Compactions,
		compactionWarnings: ev.CompactionWarnings, holding: ev.Holding,
		holdingShell: ev.HoldingShell, alive: ev.Alive, compacting: ev.Compacting,
		batches: ev.Batches, compaction: cloneUsageCompaction(ev.ContextCompaction),
	}
	if ev.ContextTokens != nil {
		e.ctxTokens, e.hasCtxTokens = *ev.ContextTokens, true
	}
	if ev.OutputTps != nil {
		e.outputTps, e.hasOutputTps = *ev.OutputTps, true
	}
	if ev.ContextWindow != nil {
		e.ctxWindow, e.hasCtxWindow = *ev.ContextWindow, true
	}
	if ev.Observed != nil {
		o := *ev.Observed
		if o.OutputTps != nil {
			v := *o.OutputTps
			o.OutputTps = &v
		}
		e.observed = &o
	}
	return e, true
}

func equalSeedEvidence(a, b seedEvidence) bool {
	if a.kind != b.kind || a.agentID != b.agentID || a.parentID != b.parentID ||
		a.label != b.label || a.sessionKey != b.sessionKey || a.agentKind != b.agentKind ||
		a.harness != b.harness || a.tierBundle != b.tierBundle ||
		a.tierBundleTier != b.tierBundleTier || a.status != b.status ||
		a.model != b.model || a.effort != b.effort || a.compactOrigin != b.compactOrigin ||
		a.activityStartedAt != b.activityStartedAt || a.activeMs != b.activeMs ||
		a.turnStartedAt != b.turnStartedAt || a.lastTurnStartedAt != b.lastTurnStartedAt ||
		a.bgTasks != b.bgTasks || a.compactions != b.compactions ||
		a.compactionWarnings != b.compactionWarnings || a.holding != b.holding ||
		a.holdingShell != b.holdingShell || a.alive != b.alive ||
		a.compacting != b.compacting {
		return false
	}
	if a.hasCtxTokens != b.hasCtxTokens || a.ctxTokens != b.ctxTokens ||
		a.hasOutputTps != b.hasOutputTps || a.outputTps != b.outputTps ||
		a.hasCtxWindow != b.hasCtxWindow || a.ctxWindow != b.ctxWindow {
		return false
	}
	if (a.batches == nil) != (b.batches == nil) || len(a.batches) != len(b.batches) {
		return false
	}
	for i := range a.batches {
		if !bytes.Equal(a.batches[i], b.batches[i]) {
			return false
		}
	}
	if (a.observed == nil) != (b.observed == nil) {
		return false
	}
	if a.observed != nil {
		x, y := a.observed, b.observed
		if x.ID != y.ID || x.Model != y.Model || x.Source != y.Source || x.At != y.At ||
			x.Effort != y.Effort || x.EffortSource != y.EffortSource ||
			(x.OutputTps == nil) != (y.OutputTps == nil) {
			return false
		}
		if x.OutputTps != nil && *x.OutputTps != *y.OutputTps {
			return false
		}
	}
	if (a.compaction == nil) != (b.compaction == nil) {
		return false
	}
	if a.compaction != nil {
		x, y := a.compaction, b.compaction
		if x.Soft != y.Soft || x.Hard != y.Hard || x.AdvisoryEnabled != y.AdvisoryEnabled ||
			!slices.Equal(x.Milestones, y.Milestones) {
			return false
		}
	}
	return true
}

func seedEvidenceBytes(events []wslive.Event) int {
	n := len(events) * 192
	for _, ev := range events {
		for _, b := range ev.Batches {
			n += len(b)
		}
	}
	return n
}

// sortedAgentRows returns rows in stable ID order; AgentRows is unordered.
func sortedAgentRows(rows []wslive.AgentRow) []wslive.AgentRow {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ID != rows[j].ID {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].ReplyID < rows[j].ReplyID
	})
	return rows
}

// agentRowsMatch reports whether the reply-keyed rows snapshot taken at the
// top of a seed pass still equals the sorted rows the last applied pass
// left.
func agentRowsMatch(rows map[string]wslive.AgentRow, prev []wslive.AgentRow) bool {
	if len(rows) != len(prev) {
		return false
	}
	for _, r := range prev {
		cur, ok := rows[r.ID]
		if !ok || cur != r {
			return false
		}
	}
	return true
}

func (w *liveWriter) invalidateSeedProjection() {
	if w == nil {
		return
	}
	w.seedPrevEvidence, w.seedPrevRows, w.seedPrevRev, w.seedPrevValid = nil, nil, 0, false
}

// seedProjectionUnchanged reports whether applying events would reproduce
// the state the previous seed pass left. rows is the AgentRows snapshot
// from the top of this pass, so a warm hit needs no second AgentRows call;
// evicted and restoreMiss force a real apply because this pass already
// changed row membership or eviction fences. Revision drift, evidence
// difference, an uncovered event field, or AgentRow divergence (external
// eviction/status/compaction) likewise forces a real apply.
func (w *liveWriter) seedProjectionUnchanged(events []wslive.Event, evicted bool, rows map[string]wslive.AgentRow, restoreMiss bool) bool {
	if w == nil || !w.seedPrevValid || evicted || restoreMiss {
		return false
	}
	if w.stateRev != w.seedPrevRev || len(events) != len(w.seedPrevEvidence) {
		return false
	}
	for i := range events {
		cur, ok := seedEvidenceOf(events[i])
		if !ok || !equalSeedEvidence(cur, w.seedPrevEvidence[i]) {
			return false
		}
	}
	return agentRowsMatch(rows, w.seedPrevRows)
}

// storeSeedProjection records the just-applied batch and the rows/revision
// it left, for the next identical-batch comparison. Oversized or
// uncovered projections are not retained.
func (w *liveWriter) storeSeedProjection(events []wslive.Event) {
	if w == nil {
		return
	}
	if len(events) == 0 || seedEvidenceBytes(events) > seedEvidenceBudget {
		w.invalidateSeedProjection()
		return
	}
	evidence := make([]seedEvidence, len(events))
	for i, ev := range events {
		e, ok := seedEvidenceOf(ev)
		if !ok {
			w.invalidateSeedProjection()
			return
		}
		evidence[i] = e
	}
	w.seedPrevEvidence = evidence
	w.seedPrevRows = sortedAgentRows(w.st.AgentRows())
	w.seedPrevRev = w.stateRev
	w.seedPrevValid = true
}

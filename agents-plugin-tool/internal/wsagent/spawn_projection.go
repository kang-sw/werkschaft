package wsagent

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strings"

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

// Bounded per-writer marshaled batch-JSON cache caps: at most 256 child
// entries and at most 1 MiB of marshaled JSON bytes across all entries.
const (
	seedBatchCacheMaxEntries = 256
	seedBatchCacheMaxBytes   = 1 << 20
)

type seedBatchCacheEntry struct {
	views    []wslive.BatchView
	raw      []json.RawMessage
	bytes    int
	seq      uint64
	seenPass uint64
}

// seedBatchCache caches marshaled []json.RawMessage batch payloads per child
// agentID for the owning conversation loop. All cached raw slices are clipped
// (cap == len) and treated as strictly read-only.
type seedBatchCache struct {
	entries map[string]seedBatchCacheEntry
	bytes   int
	seq     uint64
	pass    uint64
}

func (c *seedBatchCache) clear() {
	if c == nil {
		return
	}
	c.entries = nil
	c.bytes = 0
	c.seq = 0
	c.pass = 0
}

func (c *seedBatchCache) beginPass() {
	if c == nil {
		return
	}
	c.pass++
}

func (c *seedBatchCache) delete(agentID string) {
	if c == nil || len(c.entries) == 0 {
		return
	}
	if prev, ok := c.entries[agentID]; ok {
		c.bytes -= prev.bytes
		delete(c.entries, agentID)
	}
}

func (c *seedBatchCache) evictOldest() {
	var oldestID string
	var oldestSeq uint64
	first := true
	for id, e := range c.entries {
		if first || e.seq < oldestSeq || (e.seq == oldestSeq && id < oldestID) {
			oldestID, oldestSeq, first = id, e.seq, false
		}
	}
	if !first {
		c.delete(oldestID)
	}
}

func (c *seedBatchCache) lookup(agentID string, views []wslive.BatchView) ([]json.RawMessage, bool) {
	if c == nil || len(c.entries) == 0 || len(views) == 0 {
		return nil, false
	}
	e, ok := c.entries[agentID]
	if !ok || !equalBatchViews(e.views, views) {
		return nil, false
	}
	c.seq++
	e.seq = c.seq
	c.entries[agentID] = e
	return e.raw, true
}

func (c *seedBatchCache) getOrMarshal(agentID string, views []wslive.BatchView) []json.RawMessage {
	if len(views) == 0 {
		c.delete(agentID)
		return make([]json.RawMessage, 0)
	}
	if c != nil && len(c.entries) > 0 {
		if e, ok := c.entries[agentID]; ok && equalBatchViews(e.views, views) {
			c.seq++
			e.seq = c.seq
			e.seenPass = c.pass
			c.entries[agentID] = e
			return e.raw
		}
	}
	raw := make([]json.RawMessage, 0, len(views))
	entryBytes := 0
	for _, batch := range views {
		b, _ := json.Marshal(batch)
		raw = append(raw, b)
		entryBytes += len(b)
	}
	raw = raw[:len(raw):len(raw)]
	if c == nil {
		return raw
	}
	c.delete(agentID)
	if entryBytes > seedBatchCacheMaxBytes {
		return raw
	}
	for len(c.entries) >= seedBatchCacheMaxEntries || (len(c.entries) > 0 && c.bytes+entryBytes > seedBatchCacheMaxBytes) {
		c.evictOldest()
	}
	if c.entries == nil {
		c.entries = make(map[string]seedBatchCacheEntry)
	}
	c.seq++
	c.entries[agentID] = seedBatchCacheEntry{
		views:    cloneBatchViews(views),
		raw:      raw,
		bytes:    entryBytes,
		seq:      c.seq,
		seenPass: c.pass,
	}
	c.bytes += entryBytes
	return raw
}

func (c *seedBatchCache) pruneUnseen() {
	if c == nil || len(c.entries) == 0 {
		return
	}
	for id, e := range c.entries {
		if e.seenPass != c.pass {
			c.bytes -= e.bytes
			delete(c.entries, id)
		}
	}
	if len(c.entries) == 0 {
		c.bytes = 0
	}
}

func equalBatchViews(a, b []wslive.BatchView) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.Epoch != y.Epoch || x.Seq != y.Seq ||
			x.CallCount != y.CallCount || x.Failed != y.Failed ||
			x.StartedAt != y.StartedAt || x.EndedAt != y.EndedAt {
			return false
		}
		if (x.ToolNames == nil) != (y.ToolNames == nil) || !slices.Equal(x.ToolNames, y.ToolNames) {
			return false
		}
		if (x.Running == nil) != (y.Running == nil) {
			return false
		}
		if x.Running != nil && *x.Running != *y.Running {
			return false
		}
		if (x.Generating == nil) != (y.Generating == nil) {
			return false
		}
		if x.Generating != nil && *x.Generating != *y.Generating {
			return false
		}
		if (x.Calls == nil) != (y.Calls == nil) || !slices.Equal(x.Calls, y.Calls) {
			return false
		}
		if (x.Usage == nil) != (y.Usage == nil) {
			return false
		}
		if x.Usage != nil && *x.Usage != *y.Usage {
			return false
		}
	}
	return true
}

func cloneBatchViews(in []wslive.BatchView) []wslive.BatchView {
	if len(in) == 0 {
		return nil
	}
	out := make([]wslive.BatchView, len(in))
	for i, b := range in {
		b.ToolNames = slices.Clone(b.ToolNames)
		if b.Running != nil {
			r := *b.Running
			b.Running = &r
		}
		if b.Generating != nil {
			g := *b.Generating
			b.Generating = &g
		}
		b.Calls = slices.Clone(b.Calls)
		if b.Usage != nil {
			u := *b.Usage
			b.Usage = &u
		}
		out[i] = b
	}
	return out
}

func equalRawBatches(a, b []json.RawMessage) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func equalModelObservation(a, b *wslive.ModelObservation) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	if a.ID != b.ID || a.Model != b.Model || a.Source != b.Source || a.At != b.At ||
		a.Effort != b.Effort || a.EffortSource != b.EffortSource ||
		(a.OutputTps == nil) != (b.OutputTps == nil) {
		return false
	}
	return a.OutputTps == nil || *a.OutputTps == *b.OutputTps
}

func equalUsageCompaction(a, b *wslive.UsageCompaction) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.Soft == b.Soft && a.Hard == b.Hard && a.AdvisoryEnabled == b.AdvisoryEnabled &&
		slices.Equal(a.Milestones, b.Milestones)
}

func matchSpawnLabel(got, stLabel, stID string) bool {
	if stLabel != "" {
		return got == stLabel
	}
	const prefix = "subagent "
	return len(got) == len(prefix)+len(stID) &&
		strings.HasPrefix(got, prefix) &&
		got[len(prefix):] == stID
}

func matchSpawnParentID(got string, parent *ParentRef) bool {
	if parent == nil || parent.Kind != ParentConversation {
		return got == ""
	}
	return len(got) == len(spawnAgentIDPrefix)+len(parent.ReplyID) &&
		strings.HasPrefix(got, spawnAgentIDPrefix) &&
		got[len(spawnAgentIDPrefix):] == parent.ReplyID
}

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
	if !equalRawBatches(a.batches, b.batches) {
		return false
	}
	if !equalModelObservation(a.observed, b.observed) {
		return false
	}
	return equalUsageCompaction(a.compaction, b.compaction)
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
	w.seedPrevEvidence, w.seedPrevRows, w.seedPrevRev, w.seedPrevValid, w.seedPrevFromSpawn = nil, nil, 0, false, false
}

func (w *liveWriter) clearSeedBatchCache() {
	if w == nil {
		return
	}
	w.seedBatchCache.clear()
}

// seedCandidatesUnchanged reports whether materializing candidates via
// SpawnAgentEvents would reproduce the exact evidence left by the previous
// seedSpawnRows pass, without allocating event slices, marshaling batches, or
// cloning nested payloads. It fails closed on any cache miss, eviction,
// revision drift, AgentRows divergence, or field mismatch.
func (w *liveWriter) seedCandidatesUnchanged(candidates []spawnRowCandidate, evicted bool, rows map[string]wslive.AgentRow, restoreMiss bool) bool {
	if w == nil || !w.seedPrevValid || !w.seedPrevFromSpawn || evicted || restoreMiss {
		return false
	}
	if w.stateRev != w.seedPrevRev {
		return false
	}
	totalEvents := 0
	for i := range candidates {
		totalEvents += 1 + len(candidates[i].st.Observations)
	}
	if totalEvents != len(w.seedPrevEvidence) {
		return false
	}
	if !agentRowsMatch(rows, w.seedPrevRows) {
		return false
	}
	idx := 0
	for i := range candidates {
		nextIdx, ok := w.matchSeedCandidate(&candidates[i], w.seedPrevEvidence, idx)
		if !ok {
			return false
		}
		idx = nextIdx
	}
	return idx == len(w.seedPrevEvidence)
}

func (w *liveWriter) matchSeedCandidate(cand *spawnRowCandidate, evidence []seedEvidence, idx int) (int, bool) {
	st := &cand.st
	status := wslive.StatusDone
	switch {
	case st.Status == StatusClosed:
		status = wslive.StatusDone
	case st.Status == StatusRunning || (!st.WakeBlocked && st.Held > 0):
		status = wslive.StatusRunning
	case st.Error != "":
		status = wslive.StatusFailed
	}
	showLiveness := st.Status != StatusClosed && (!st.WakeBlocked || st.Status == StatusRunning)
	holding := showLiveness && st.Holding
	holdingShell := holding && st.HoldingShell
	alive := showLiveness && (st.Process || st.LiveExec)
	compacting := showLiveness && st.Compacting
	bundleTier := stateBundleTier(*st)
	var turnStartedAt int64
	if st.Status == StatusRunning {
		turnStartedAt = st.TurnStartedAt
	}
	var activityStartedAt int64
	if showLiveness {
		activityStartedAt = st.ActivityStartedAt
	}
	var bgTasks int
	if showLiveness && st.BackgroundTasks > 0 {
		bgTasks = st.BackgroundTasks
	}

	matchShared := func(prev *seedEvidence) bool {
		return prev.kind == wslive.KindAgent &&
			prev.agentID == cand.agentID &&
			matchSpawnParentID(prev.parentID, st.Parent) &&
			matchSpawnLabel(prev.label, st.Label, st.ID) &&
			prev.sessionKey == cand.wsKey &&
			prev.harness == st.Backend &&
			prev.tierBundle == st.TierBundle &&
			prev.tierBundleTier == bundleTier &&
			prev.status == status &&
			prev.compactOrigin == st.CompactOrigin &&
			prev.activityStartedAt == activityStartedAt &&
			prev.activeMs == st.ActiveMs &&
			prev.turnStartedAt == turnStartedAt &&
			prev.lastTurnStartedAt == st.LastTurnStartedAt &&
			prev.bgTasks == bgTasks &&
			prev.compactions == st.Compactions &&
			prev.compactionWarnings == st.CompactionWarnings &&
			prev.holding == holding &&
			prev.holdingShell == holdingShell &&
			prev.alive == alive &&
			prev.compacting == compacting
	}

	prev := &evidence[idx]
	if !matchShared(prev) {
		return idx, false
	}
	if prev.model != st.Model || prev.effort != st.Effort {
		return idx, false
	}
	if (st.ContextTokens != nil) != prev.hasCtxTokens || (st.ContextTokens != nil && *st.ContextTokens != prev.ctxTokens) {
		return idx, false
	}
	if (st.OutputTps != nil) != prev.hasOutputTps || (st.OutputTps != nil && *st.OutputTps != prev.outputTps) {
		return idx, false
	}
	hasWindow := st.ContextWindow > 0
	if hasWindow != prev.hasCtxWindow || (hasWindow && float64(st.ContextWindow) != prev.ctxWindow) {
		return idx, false
	}
	if !equalUsageCompaction(st.ContextCompaction, prev.compaction) {
		return idx, false
	}
	if len(st.Batches) == 0 {
		if prev.batches == nil || len(prev.batches) != 0 {
			return idx, false
		}
	} else {
		cachedRaw, ok := w.seedBatchCache.lookup(cand.agentID, st.Batches)
		if !ok || !equalRawBatches(cachedRaw, prev.batches) {
			return idx, false
		}
	}
	if len(st.Observations) == 0 {
		if !equalModelObservation(st.Observed, prev.observed) {
			return idx, false
		}
		return idx + 1, true
	}
	if prev.observed != nil {
		return idx, false
	}
	for j := range st.Observations {
		obsPrev := &evidence[idx+1+j]
		if !matchShared(obsPrev) {
			return idx, false
		}
		if obsPrev.model != "" || obsPrev.effort != "" ||
			obsPrev.hasCtxTokens || obsPrev.ctxTokens != 0 ||
			obsPrev.hasOutputTps || obsPrev.outputTps != 0 ||
			obsPrev.hasCtxWindow || obsPrev.ctxWindow != 0 ||
			obsPrev.compaction != nil || obsPrev.batches != nil {
			return idx, false
		}
		if !equalModelObservation(&st.Observations[j], obsPrev.observed) {
			return idx, false
		}
	}
	return idx + 1 + len(st.Observations), true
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
	w.storeSeedProjectionWithOrigin(events, false)
}

// storeSpawnSeedProjection records a batch emitted by seedSpawnRows's
// SpawnAgentEvents projection, enabling pre-materialization skip on the next
// identical pass.
func (w *liveWriter) storeSpawnSeedProjection(events []wslive.Event) {
	w.storeSeedProjectionWithOrigin(events, true)
}

func (w *liveWriter) storeSeedProjectionWithOrigin(events []wslive.Event, fromSpawn bool) {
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
	w.seedPrevFromSpawn = fromSpawn
}

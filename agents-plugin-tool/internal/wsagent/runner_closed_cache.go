package wsagent

import (
	"container/list"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const defaultClosedWarmWindow = 24 * time.Hour
const defaultClosedColdCap = 256

// closedSummary retains routing and presentation, never a prompt, definition,
// native session payload, or delivery queue. All access is under r.mu.
type closedSummary struct {
	archiveFacts wsdashboard.ArchiveRuntimeFacts

	// Retain already-resolved binding paths across parking for diagnostics.
	// These are in-memory metadata, never part of the durable record.
	worktreeRoot, worktreeCwd string
	worktreeCreatedNano       int64
	// The identifier alone supports privacy masking after the full record cools.
	privacySessionID                               string
	nativeDiscardedAt                              string
	rootLeadHarness, rootLeadTierBundle            string
	awaitingReport, settledInterruptError          bool
	state                                          State
	wsKey, companionRole, holderID                 string
	miniOwnerReplyID                               string
	companionHandoffHeld                           bool
	companionHandoffSource, companionHandoffTarget string
	openGen                                        uint64
	lastActiveAt                                   string
	retiredAt                                      time.Time
	queuedCount                                    int
	deadBinding                                    bool
	historical                                     bool
	historicalMailPending                          bool
	holderStopped                                  bool
	retiredHistory                                 bool
	hostPID                                        int
	retiredNonRecoverable                          bool
	redirectTo                                     string
	commands                                       []wslive.SlashCommand
	commandsLoaded                                 bool
	hydrated                                       bool
	rev                                            uint64
}

func (s closedSummary) record() Record {
	st := s.state
	activityStartedAt := st.ActivityStartedAt
	if st.ClosedAt != "" {
		activityStartedAt = 0
	}
	return Record{ReplyID: st.ID, Profile: st.Profile, Backend: st.Backend, Root: st.Root,
		Cwd: st.Cwd, Parent: st.Parent, Lead: st.Lead, CreatedAt: st.CreatedAt,
		ClosedAt: st.ClosedAt, NativeDiscardedAt: s.nativeDiscardedAt, HandedOffAt: st.HandedOffAt, Label: st.Label, Tier: st.Tier, TierBundle: st.TierBundle, TierBundleTier: st.TierBundleTier,
		Model: st.Model, Provider: st.Provider, Effort: st.Effort, WSKey: s.wsKey,
		CompanionRole: s.companionRole, MiniOwnerReplyID: s.miniOwnerReplyID, HolderID: s.holderID, HostPID: s.hostPID,
		CompanionHandoffHeld: s.companionHandoffHeld, CompanionHandoffSource: s.companionHandoffSource, CompanionHandoffTarget: s.companionHandoffTarget,
		OpenGen: s.openGen, LastActiveAt: s.lastActiveAt, WhiteboardOnly: st.WhiteboardOnly, UserMessagePreRouter: st.UserMessagePreRouter, BoardSidecarEnabled: st.WhiteboardSidecar,
		CurlSlotGrants: slices.Clone(st.CurlSlotGrants), ComputerUseAccess: st.ComputerUseAccess,
		ComputerUseRemoteAccess: st.ComputerUseRemoteAccess, ComputerUseRemoteProfile: st.ComputerUseRemoteProfile, ConvHistoryAccess: st.ConvHistoryAccess, ExtChatAccess: slices.Clone(st.ExtChatAccess),
		DashboardControlAccess: st.DashboardControlAccess, PluginIsolation: st.PluginIsolation,
		PluginWarning: st.PluginWarning, PermissionMode: st.PermissionMode, ActivityStartedAt: activityStartedAt, ActiveMs: st.ActiveMs, LastTurnStartedAt: st.LastTurnStartedAt,
		InjectedPromptBytes: st.InjectedPromptBytes,
		AccountSlotID:       st.AccountSlotID, PendingAccountSlotID: st.PendingAccountSlotID, RootLeadHarness: s.rootLeadHarness, RootLeadTierBundle: s.rootLeadTierBundle,
		RetiredNonRecoverable: s.retiredNonRecoverable, RedirectTo: s.redirectTo, historicalAssociation: s.historical, retiredHistory: s.retiredHistory}
}

func (r *Runner) closedRecordLocked(id string) (Record, bool) {
	if rec, ok := r.closed[id]; ok {
		return rec, true
	}
	s, ok := r.closedIndex[id]
	return s.record(), ok
}

// historicalLocked reports whether id is an open historical association kept
// only in memory until real fresh work wakes it. Caller holds r.mu.
func (r *Runner) historicalLocked(id string) bool {
	if s, ok := r.closedIndex[id]; ok {
		return s.historical
	}
	rec, ok := r.closed[id]
	return ok && rec.historicalAssociation
}

// applyClosedMemoryMarkers carries summary-only lifecycle markers back onto a
// record hydrated lazily from durable storage, which never persists them.
func applyClosedMemoryMarkers(rec *Record, s closedSummary) {
	rec.historicalAssociation = s.historical
	rec.retiredHistory = s.retiredHistory
}

// closedExecLabelLocked reads only the effective in-memory presentation;
// cold summaries never need hydration or a synthesized full Record here.
func (r *Runner) closedExecLabelLocked(id string) string {
	if rec, ok := r.closed[id]; ok {
		return rec.Label
	}
	return r.closedIndex[id].state.Label
}

// memoryRecordOf serves routing and enumeration without restoring cold records.
func (r *Runner) memoryRecordOf(id string) (Record, bool) {
	r.mu.Lock()
	c := r.convs[id]
	rec, ok := r.closedRecordLocked(id)
	r.mu.Unlock()
	if c != nil {
		return c.record(), true
	}
	rec.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
	rec.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	return rec, ok
}

// memoryWSKeyOf returns id's in-memory WSKey and existence without cloning
// record slices or synthesizing a full Record for cold summaries.
func (r *Runner) memoryWSKeyOf(id string) (string, bool) {
	r.mu.Lock()
	if c := r.convs[id]; c != nil {
		r.mu.Unlock()
		return c.wsKey(), true
	}
	if rec, ok := r.closed[id]; ok {
		r.mu.Unlock()
		return rec.WSKey, true
	}
	if s, ok := r.closedIndex[id]; ok {
		r.mu.Unlock()
		return s.wsKey, true
	}
	r.mu.Unlock()
	return "", false
}

func (r *Runner) recordOf(id string) (Record, bool) {
	r.mu.Lock()
	c := r.convs[id]
	r.mu.Unlock()
	if c != nil {
		return c.record(), true
	}
	return r.loadClosedRecord(id)
}

func cloneClosedState(st State) State {
	st.ExtChatAccess = slices.Clone(st.ExtChatAccess)
	st.ExtChatAccessEffective = slices.Clone(st.ExtChatAccessEffective)
	st.CurlSlotGrants = slices.Clone(st.CurlSlotGrants)
	st.Observations = slices.Clone(st.Observations)
	st.ContextCompaction = cloneUsageCompaction(st.ContextCompaction)
	return st
}

func (r *Runner) indexClosedLocked(rec Record, st State) {
	if r.closedIndex == nil {
		r.closedIndex = map[string]closedSummary{}
	}
	at, _ := time.Parse(time.RFC3339, rec.ClosedAt)
	if at.IsZero() {
		at, _ = time.Parse(time.RFC3339, rec.HandedOffAt)
	}
	prev, hadPrev := r.closedIndex[rec.ReplyID]
	rev := prev.rev
	if !hadPrev {
		rev = r.nextClosedRevLocked()
	}
	holderStopped := hadPrev && prev.holderStopped && rec.ClosedAt != "" && rec.HolderID != "" &&
		prev.openGen == rec.OpenGen && prev.state.ClosedAt == rec.ClosedAt && prev.holderID == rec.HolderID
	historicalMailPending := hadPrev && prev.historicalMailPending && rec.historicalAssociation &&
		prev.openGen == rec.OpenGen && prev.state.ClosedAt == rec.ClosedAt
	if rec.historicalAssociation && rec.ClosedAt == "" {
		historicalMailPending = historicalLegacyMailPending(rec)
	}
	// A lifecycle transition (including historical open -> expired closed)
	// invalidates any cached closed presentation; the next read hydrates the
	// current record instead of serving the previous incarnation's state.
	hydrated := prev.hydrated
	if !hadPrev || prev.openGen != rec.OpenGen || prev.state.ClosedAt != rec.ClosedAt ||
		prev.state.HandedOffAt != rec.HandedOffAt || prev.historical != rec.historicalAssociation ||
		prev.retiredHistory != rec.retiredHistory {
		hydrated = false
		// The mode is durable, but its revision belongs to the live loop
		// that published the previous incarnation.
		if hadPrev {
			st.UserMessagePreRouterRev = 0
		}
		delete(r.closedRows, rec.ReplyID)
	}
	s := closedSummary{archiveFacts: recordArchiveFactsWithProof(rec, holderStopped), worktreeCreatedNano: rec.CreatedUnixNano, worktreeRoot: prev.worktreeRoot, worktreeCwd: prev.worktreeCwd, privacySessionID: rec.SessionID, nativeDiscardedAt: rec.NativeDiscardedAt, state: cloneClosedState(st), wsKey: rec.WSKey, companionRole: rec.CompanionRole, miniOwnerReplyID: rec.MiniOwnerReplyID,
		holderID: rec.HolderID, openGen: rec.OpenGen, lastActiveAt: rec.LastActiveAt, retiredAt: at,
		queuedCount: len(rec.Queued),
		deadBinding: rec.DeadBindingClosure != nil && rec.HolderID != "", hostPID: rec.HostPID,
		retiredNonRecoverable: rec.RetiredNonRecoverable, redirectTo: rec.RedirectTo, historical: rec.historicalAssociation, historicalMailPending: historicalMailPending, holderStopped: holderStopped, retiredHistory: rec.retiredHistory,
		commands: prev.commands, commandsLoaded: prev.commandsLoaded, hydrated: hydrated, rev: rev}
	s.rootLeadHarness, s.rootLeadTierBundle = rec.RootLeadHarness, rec.RootLeadTierBundle
	s.companionHandoffHeld = rec.CompanionHandoffHeld
	s.companionHandoffSource, s.companionHandoffTarget = rec.CompanionHandoffSource, rec.CompanionHandoffTarget
	s.awaitingReport = st.Status != StatusClosed && st.Status != StatusHandedOff && rec.TurnOpen
	if last := rec.LastTurn; last != nil {
		s.settledInterruptError = last.Result.Status == TurnInterrupted && st.Error != ""
	}
	r.closedIndex[rec.ReplyID] = s
	r.updateHistoricalExpiryLocked(rec.ReplyID, s)
	if !s.historical || s.retiredHistory || s.state.ClosedAt != "" || s.state.HandedOffAt != "" || retainedPiBackend(s.state.Backend) {
		delete(r.historicalWatchRetry, rec.ReplyID)
	}
	if rec.Parent != nil {
		r.wakeHistoricalExpiryAncestorsLocked(rec.Parent)
	}
	// Bump childGCRev on every closed-index write (covering open->closed/parked
	// transitions, including storeHydratedClosedLocked).
	r.childGCRev++
	// Cold summaries are the effective tree label once the resident record
	// cools. A replacement may alter every descendant path without an edge
	// change; wake the exec projection independently of descendantRev.
	if !hadPrev || prev.state.Label != st.Label {
		r.execPresentationChangedLocked()
	}
}

func (r *Runner) closedPinnedLocked(id string, s closedSummary) bool {
	window := r.opts.closedWarmWindow
	if window <= 0 {
		window = defaultClosedWarmWindow
	}
	if r.parked[id] || s.deadBinding || r.deadRefusals[id] != nil && s.holderID != "" ||
		r.hasLiveDescendantsLocked(safeStopParent(id, s.state.Lead), nil) {
		return true
	}
	if s.historical || s.retiredHistory {
		// Historical rows have no closure timestamp by construction; their
		// full bodies stay eligible for the bounded cold LRU and hydrate
		// only on explicit access or wake.
		return false
	}
	return (s.state.ClosedAt == "" && s.state.HandedOffAt == "") ||
		s.retiredAt.IsZero() || r.opts.Now().Sub(s.retiredAt) < window
}

func (r *Runner) removeClosedLRULocked(id string) {
	if e := r.closedLRU[id]; e != nil {
		r.closedCold.Remove(e)
		delete(r.closedLRU, id)
	}
}

// Closed writes and detail accesses touch one LRU entry. Only the periodic
// sweep walks warm residents to age them into the cold budget.
func (r *Runner) touchClosedLocked(id string) {
	if r.closedLRU == nil {
		r.closedLRU = map[string]*list.Element{}
	}
	if r.closedPinnedLocked(id, r.closedIndex[id]) {
		r.removeClosedLRULocked(id)
		return
	}
	if e := r.closedLRU[id]; e != nil {
		r.closedCold.MoveToBack(e)
	} else {
		r.closedLRU[id] = r.closedCold.PushBack(id)
	}
}

func (r *Runner) pruneClosedLocked() {
	for id := range r.closed {
		if r.closedPinnedLocked(id, r.closedIndex[id]) {
			r.removeClosedLRULocked(id)
			continue
		}
		if r.closedLRU[id] == nil {
			if r.closedLRU == nil {
				r.closedLRU = map[string]*list.Element{}
			}
			// Aged-out warm residents enter at the eviction frontier so they do
			// not displace more recently accessed cold entries at the back.
			r.closedLRU[id] = r.closedCold.PushFront(id)
		}
	}
	r.evictClosedColdLocked()
}

func (r *Runner) evictClosedColdLocked() {
	cap := r.opts.closedColdCap
	if cap <= 0 {
		cap = defaultClosedColdCap
	}
	for r.closedCold.Len() > cap {
		id := r.closedCold.Front().Value.(string)
		r.removeClosedLRULocked(id)
		// A new descendant or holder fence may have pinned this row since it
		// entered the LRU. Promotion never removes its heavy payload.
		if r.closedPinnedLocked(id, r.closedIndex[id]) {
			continue
		}
		delete(r.scratchRoots, id)
		delete(r.closed, id)
		delete(r.closedRows, id)
		r.queueClosedBasePruneLocked(id)
	}
}

func (r *Runner) queueClosedBasePruneLocked(id string) {
	if r.closedBasePrune == nil {
		r.closedBasePrune = map[string]bool{}
	}
	r.closedBasePrune[id] = true
}

// Never acquire recordBaseMu under r.mu: persistence owns its own lock order.
func (r *Runner) pruneClosedBase() {
	r.mu.Lock()
	ids := r.closedBasePrune
	r.closedBasePrune = nil
	r.mu.Unlock()
	r.recordBaseMu.Lock()
	for id := range ids {
		delete(r.recordBase, id)
	}
	r.recordBaseMu.Unlock()
}

func (r *Runner) storeClosedLocked(rec Record, st State) {
	if r.closed == nil {
		r.closed = map[string]Record{}
	}
	r.closed[rec.ReplyID] = rec
	r.indexClosedLocked(rec, st)
	if r.closedIndex[rec.ReplyID].hydrated {
		if r.closedRows == nil {
			r.closedRows = map[string]State{}
		}
		r.closedRows[rec.ReplyID] = cloneClosedState(r.closedIndex[rec.ReplyID].state)
	}
	r.touchClosedLocked(rec.ReplyID)
	r.evictClosedColdLocked()
}

func (r *Runner) nextClosedRevLocked() uint64 {
	r.closedRev++
	return r.closedRev
}

// bumpClosedRevLocked marks an in-place closed-record mutation so concurrent
// snapshot hydrations merge instead of overwriting live policy or holder fields.
func (r *Runner) bumpClosedRevLocked(id string) {
	if s, ok := r.closedIndex[id]; ok {
		s.rev = r.nextClosedRevLocked()
		r.closedIndex[id] = s
	}
}

func (r *Runner) storeHydratedClosedLocked(rec Record, st State) {
	r.indexClosedLocked(rec, st)
	s := r.closedIndex[rec.ReplyID]
	s.hydrated = true
	r.closedIndex[rec.ReplyID] = s
	r.storeClosedLocked(rec, s.state)
}

// mergeHydratedClosedLocked publishes snapshot-derived hydration fields onto the
// current closed summary without overwriting concurrent closed-record mutations
// in r.closed or r.closedIndex. Caller holds r.mu.
func (r *Runner) mergeHydratedClosedLocked(id string, current closedSummary, hydrated State) State {
	merged := cloneClosedState(current.state)
	if hydrated.Observed != nil {
		observed := *hydrated.Observed
		merged.Observed = &observed
	} else {
		merged.Observed = nil
	}
	merged.Observations = slices.Clone(hydrated.Observations)
	if hydrated.ContextTokens != nil {
		tokens := *hydrated.ContextTokens
		merged.ContextTokens = &tokens
	} else {
		merged.ContextTokens = nil
	}
	merged.ContextWindow = hydrated.ContextWindow
	merged.ContextCompaction = cloneUsageCompaction(hydrated.ContextCompaction)
	if hydrated.ResumeCommand != "" {
		merged.ResumeCommand = hydrated.ResumeCommand
	}
	if hydrated.PermissionLevel != "" {
		merged.PermissionLevel = hydrated.PermissionLevel
		merged.PermissionSource = hydrated.PermissionSource
		merged.PermissionEnforcement = hydrated.PermissionEnforcement
	}
	if hydrated.Error != "" && merged.Error == "" {
		merged.Error = hydrated.Error
	}
	current.state = cloneClosedState(merged)
	current.hydrated = true
	r.closedIndex[id] = current
	if r.closedRows == nil {
		r.closedRows = map[string]State{}
	}
	r.closedRows[id] = cloneClosedState(merged)
	return merged
}

// removeClosedLocked is a lifecycle removal; cache eviction keeps both indexes.
// Bumping childGCRev unconditionally here (alongside indexClosedLocked,
// pendingSpawns acquire/release, and edge-only descendantRev) catches
// parked->open, new live publication, and reopening with an unchanged edge
// identity because startConvWithCursor calls removeClosedLocked unconditionally;
// unparking itself is already protected via r.parked or r.convs.
func (r *Runner) removeClosedLocked(id string) {
	var parent *ParentRef
	if rec, ok := r.closedRecordLocked(id); ok {
		parent = rec.Parent
		r.unindexChildLocked(rec)
	}
	delete(r.scratchRoots, id)
	delete(r.closed, id)
	delete(r.closedRows, id)
	delete(r.closedIndex, id)
	r.removeHistoricalExpiryEntryLocked(id)
	delete(r.historicalWatchRetry, id)
	if parent != nil {
		r.wakeHistoricalExpiryAncestorsLocked(parent)
	}
	r.removeClosedLRULocked(id)
	r.queueClosedBasePruneLocked(id)
	r.childGCRev++
}

// loadClosedRecord performs recovery only for an explicit single-record read.
// Recheck the summary after I/O so forget/reopen cannot resurrect a stale row.
func (r *Runner) loadClosedRecord(id string) (Record, bool) {
	rec, _, ok := r.loadClosedRecordWithRev(id)
	return rec, ok
}

func (r *Runner) readClosedRecordFromStore(id string, s closedSummary) (Record, bool) {
	return r.readAgentRecordFromStore(id, s.state.Backend)
}

// An unknown backend probes the durable store first, then the shared metadata
// or legacy file store; a child backend does not determine its parent store.
func (r *Runner) readAgentRecordFromStore(id, backend string) (Record, bool) {
	var rec Record
	var err error
	if (backend == "" || r.durableProcess(backend)) && r.durableRecords != nil {
		row, found, readErr := r.durableRecords.DurableAgentRecord(context.Background(), id)
		err = readErr
		if found && err == nil {
			rec, err = decodeRecord("durable agent record", id, row.JSON)
		}
	}
	if rec.ReplyID == "" && err == nil {
		if r.meta != nil {
			row, found, readErr := r.meta.Record(context.Background(), id)
			err = readErr
			if found && err == nil {
				rec, err = decodeRecord("sqlite agent record", id, row.JSON)
			}
		} else {
			rec, err = readRecord(wsdashboard.SessionDir(r.opts.Dir, id))
		}
	}
	if err != nil || rec.ReplyID == "" {
		return Record{}, false
	}
	return rec, true
}

func (r *Runner) loadClosedRecordWithRev(id string) (Record, uint64, bool) {
	for {
		r.mu.Lock()
		if rec, ok := r.closed[id]; ok {
			rev := r.closedIndex[id].rev
			r.touchClosedLocked(id)
			r.evictClosedColdLocked()
			r.mu.Unlock()
			r.pruneClosedBase()
			rec.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
			rec.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
			rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
			return rec, rev, true
		}
		s, ok := r.closedIndex[id]
		r.mu.Unlock()
		if !ok {
			return Record{}, 0, false
		}
		rec, ok := r.readClosedRecordFromStore(id, s)
		if !ok {
			return Record{}, 0, false
		}
		r.mu.Lock()
		current, still := r.closedIndex[id]
		if !still || current.openGen != s.openGen || current.state.ClosedAt != s.state.ClosedAt || current.state.HandedOffAt != s.state.HandedOffAt ||
			current.historical != s.historical || current.retiredHistory != s.retiredHistory {
			r.mu.Unlock()
			return Record{}, 0, false
		}
		if resident, exists := r.closed[id]; exists {
			rev := current.rev
			r.touchClosedLocked(id)
			r.evictClosedColdLocked()
			r.mu.Unlock()
			r.pruneClosedBase()
			resident.ExtChatAccess = slices.Clone(resident.ExtChatAccess)
			resident.MCPExtChatAccess = slices.Clone(resident.MCPExtChatAccess)
			resident.CurlSlotGrants = slices.Clone(resident.CurlSlotGrants)
			return resident, rev, true
		}
		if current.rev != s.rev {
			// A concurrent closed-record mutation (such as SetExtChatAccess)
			// updated and evicted the entry before r.mu was reacquired; re-read
			// so the caller never observes or caches the pre-mutation snapshot.
			r.mu.Unlock()
			continue
		}
		applyClosedMemoryMarkers(&rec, current)
		r.storeClosedLocked(rec, current.state)
		rev := r.closedIndex[id].rev
		r.mu.Unlock()
		r.pruneClosedBase()
		rec.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
		rec.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
		rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
		return rec, rev, true
	}
}

func clearTransientQueues(rec *Record) {
	rec.Mail, rec.Queued, rec.Reports, rec.Steered = nil, nil, nil, nil
	rec.QuotaContinuation, rec.PendingCompaction, rec.UnansweredInputs = nil, nil, nil
	rec.PendingRestoreID = ""
}

func (r *Runner) retireExpiredAtStart(rec Record) bool {
	now := r.opts.Now()
	staged := rec.undeliveredStagedIDs()
	stampClosed(&rec, now)
	clearTransientQueues(&rec)
	if !rec.Lead && rec.HolderID == "" {
		r.discardChildNativeSession(&rec, now)
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if err := r.persistAgentRecord(dir, rec); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: expiry record write: %v\n", rec.ReplyID, err)
		return false
	}
	_, _, _ = wsinbox.Interrupt(wsinbox.Dir(dir), now)
	_ = wsinbox.DiscardClaims(wsinbox.Dir(dir))
	r.discardClosedStaged(rec.ReplyID, wsinbox.Dir(dir), staged)
	wslive.DropRing(wslive.RingDir(dir))
	if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, now)); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: expiry registration write: %v\n", rec.ReplyID, err)
	}
	r.loadClosed(rec)
	r.notify(rec.ReplyID, rec.Root)
	return true
}

// Startup has the full inventory already: promote old ancestry bridges only
// after open and parked descendants are known, without extra recovery reads.
func (r *Runner) retainStartupClosed(all []Record) {
	r.mu.Lock()
	for _, rec := range all {
		if summary, ok := r.closedIndex[rec.ReplyID]; ok && rec.ClosedAt == summary.state.ClosedAt && rec.HandedOffAt == summary.state.HandedOffAt && rec.OpenGen == summary.openGen && r.closedPinnedLocked(rec.ReplyID, summary) {
			r.closed[rec.ReplyID] = rec
		}
	}
	r.pruneClosedLocked()
	r.mu.Unlock()
	r.pruneClosedBase()
}

func (r *Runner) rememberClosedCommands(id string, commands []wslive.SlashCommand) {
	r.mu.Lock()
	r.rememberClosedCommandsLocked(id, commands)
	r.mu.Unlock()
}

func (r *Runner) pruneClosedCache() {
	r.mu.Lock()
	r.pruneClosedLocked()
	r.mu.Unlock()
	r.pruneClosedBase()
}

func (r *Runner) closedActivity(id string) (closedSummary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.closedIndex[id]
	return s, ok
}

func (r *Runner) rememberClosedCommandsLocked(id string, commands []wslive.SlashCommand) {
	r.setClosedCommandsLocked(id, commands, true)
}

func (r *Runner) setClosedCommandsLocked(id string, commands []wslive.SlashCommand, loaded bool) {
	if s, ok := r.closedIndex[id]; ok {
		s.commands = slices.Clone(commands)
		if loaded {
			s.commandsLoaded = true
		}
		r.closedIndex[id] = s
	}
}

func (c *conv) cachedCommands() []wslive.SlashCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.offeredCommands)
}

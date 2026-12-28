package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

const migrationSnapshotVersion = 1

// migrationSnapshotMaxBytes is the hard serialized-size ceiling for one
// frozen migration snapshot. It uses the documented rotation audit read
// ceiling (compactionAuditReadBudget), the byte budget that already bounds the
// captured evidence. Freeze enforces this as a single aggregate serialized
// budget (including JSON expansion and the duplicated tool evidence) before
// the first fold, so a supported near-cap audit cannot make the frozen
// snapshot unpersistable; marshal still refuses larger payloads and decode
// refuses to parse them before allocating the decoded snapshot.
const migrationSnapshotMaxBytes = compactionAuditReadBudget

// migrationSnapshotBudgetReason is the partial-evidence token recorded when
// freeze trims oldest evidence to fit the aggregate serialized budget.
const migrationSnapshotBudgetReason = "migration-snapshot-budget"

// A single retained collection must cover its JSON framing plus the
// truncated flag and both partial status/reason pairs, even when those
// fields were omitted from the fixed payload. Reserve 64 bytes for each.
const migrationSnapshotSliceOverhead = 3 * 64

// migrationAuditSnapshot is the bounded audit capture needed by the read-only
// migration fold. It mirrors compactionAuditCapture without retaining live
// store handles.
type migrationAuditSnapshot struct {
	Compaction     *wsaudit.Envelope        `json:"compaction,omitempty"`
	Events         []wsaudit.Envelope       `json:"events,omitempty"`
	Available      bool                     `json:"available,omitempty"`
	Truncated      bool                     `json:"truncated,omitempty"`
	Lost           bool                     `json:"lost,omitempty"`
	HistoryUnknown bool                     `json:"history_unknown,omitempty"`
	Archived       bool                     `json:"archived,omitempty"`
	Cut            bool                     `json:"cut,omitempty"`
	OK             bool                     `json:"ok,omitempty"`
	Status         wscompact.EvidenceStatus `json:"status,omitempty"`
	Reason         string                   `json:"reason,omitempty"`
}

func migrationAuditSnapshotFrom(audit compactionAuditCapture) migrationAuditSnapshot {
	out := migrationAuditSnapshot{
		Compaction:     audit.window.Compaction,
		Events:         slices.Clone(audit.window.Events),
		Available:      audit.window.Available,
		Truncated:      audit.window.Truncated,
		Lost:           audit.window.Lost,
		HistoryUnknown: audit.window.HistoryUnknown,
		Archived:       audit.window.Archived,
		Cut:            audit.window.Cut,
		OK:             audit.ok,
		Status:         audit.tools.Status,
		Reason:         audit.tools.Reason,
	}
	return out
}

func (a migrationAuditSnapshot) capture() compactionAuditCapture {
	return compactionAuditCapture{
		tools: wscompact.ToolEvidenceSet{Status: a.Status, Reason: a.Reason},
		window: wsauditstore.CompactionWindow{
			Compaction:     a.Compaction,
			Events:         a.Events,
			Available:      a.Available,
			Truncated:      a.Truncated,
			Lost:           a.Lost,
			HistoryUnknown: a.HistoryUnknown,
			Archived:       a.Archived,
			Cut:            a.Cut,
		},
		ok: a.OK,
	}
}

// migrationAcquireSpec is the serializable route snapshot of AcquireSpec.
type migrationAcquireSpec struct {
	SummaryConsumer bool          `json:"summary_consumer,omitempty"`
	ImplicitDefault bool          `json:"implicit_default,omitempty"`
	AccountSlotID   string        `json:"account_slot_id,omitempty"`
	Harness         string        `json:"harness,omitempty"`
	Model           string        `json:"model,omitempty"`
	Effort          string        `json:"effort,omitempty"`
	Provider        string        `json:"provider,omitempty"`
	Mode            AcquireMode   `json:"mode,omitempty"`
	MaxTurns        int           `json:"max_turns,omitempty"`
	MaxTokens       int64         `json:"max_tokens,omitempty"`
	SystemPrompt    string        `json:"system_prompt,omitempty"`
	IdleTTL         time.Duration `json:"idle_ttl,omitempty"`
}

func migrationAcquireSpecFrom(spec AcquireSpec) migrationAcquireSpec {
	return migrationAcquireSpec{
		SummaryConsumer: spec.summaryConsumer,
		ImplicitDefault: spec.implicitDefault,
		AccountSlotID:   spec.AccountSlotID,
		Harness:         spec.Harness,
		Model:           spec.Model,
		Effort:          spec.Effort,
		Provider:        spec.Provider,
		Mode:            spec.Mode,
		MaxTurns:        spec.MaxTurns,
		MaxTokens:       spec.MaxTokens,
		SystemPrompt:    spec.SystemPrompt,
		IdleTTL:         spec.IdleTTL,
	}
}

func (s migrationAcquireSpec) acquireSpec() AcquireSpec {
	return AcquireSpec{
		summaryConsumer: s.SummaryConsumer,
		implicitDefault: s.ImplicitDefault,
		AccountSlotID:   s.AccountSlotID,
		Harness:         s.Harness,
		Model:           s.Model,
		Effort:          s.Effort,
		Provider:        s.Provider,
		Mode:            s.Mode,
		MaxTurns:        s.MaxTurns,
		MaxTokens:       s.MaxTokens,
		SystemPrompt:    s.SystemPrompt,
		IdleTTL:         s.IdleTTL,
	}
}

type migrationSummaryRoute struct {
	Enabled bool                 `json:"enabled,omitempty"`
	Spec    migrationAcquireSpec `json:"spec,omitempty"`
	Tier    string               `json:"tier,omitempty"`
	Schema  json.RawMessage      `json:"schema,omitempty"`
}

// migrationSnapshot is the immutable, bounded capture used by the read-only
// migration compaction fold. Source holds the captured launch record so a
// restarted daemon or phase-2 job can publish the destination without
// re-reading post-capture source state.
type migrationSnapshot struct {
	Version              int                       `json:"version"`
	Source               Record                    `json:"source"`
	Dir                  string                    `json:"dir,omitempty"`
	TurnRotations        int                       `json:"turn_rotations,omitempty"`
	ReusedNote           string                    `json:"reused_note,omitempty"`
	HasDelta             bool                      `json:"has_delta,omitempty"`
	DrainTimedOut        bool                      `json:"drain_timed_out,omitempty"`
	BoundKnown           bool                      `json:"bound_known,omitempty"`
	BoundSeq             uint64                    `json:"bound_seq,omitempty"`
	Ring                 []wslive.RingRecord       `json:"ring,omitempty"`
	Audit                migrationAuditSnapshot    `json:"audit,omitempty"`
	Tools                wscompact.ToolEvidenceSet `json:"tools,omitempty"`
	PriorSummary         *wscompact.LeadSummary    `json:"prior_summary,omitempty"`
	SummaryState         string                    `json:"summary_state,omitempty"`
	HeldMail             string                    `json:"held_mail,omitempty"`
	InitialPrompt        string                    `json:"initial_prompt,omitempty"`
	LatestInstruction    string                    `json:"latest_instruction,omitempty"`
	Ticket               string                    `json:"ticket,omitempty"`
	State                wscompact.CompactionState `json:"state,omitempty"`
	CarryoverUnavailable bool                      `json:"carryover_unavailable,omitempty"`
	Route                migrationSummaryRoute     `json:"route,omitempty"`
}

func cloneMigrationRecord(rec Record) Record {
	out := rec
	if rec.ResolvedDefinition != nil {
		profile := cloneProfile(*rec.ResolvedDefinition)
		out.ResolvedDefinition = &profile
	}
	if rec.PlaybookCredential != nil {
		credential := *rec.PlaybookCredential
		out.PlaybookCredential = &credential
	}
	if rec.DeadBindingClosure != nil {
		closure := *rec.DeadBindingClosure
		out.DeadBindingClosure = &closure
	}
	out.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
	out.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	out.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	out.QuotaContinuation = cloneQuotaContinuation(rec.QuotaContinuation)
	out.PendingCompaction = clonePendingCompaction(rec.PendingCompaction)
	out.AccountSlotStamp = cloneAccountSlotStamp(rec.AccountSlotStamp)
	out.Answered = slices.Clone(rec.Answered)
	out.Mail = slices.Clone(rec.Mail)
	out.Queued = cloneMigrationQueued(rec.Queued)
	out.BoardSidecarQueue = slices.Clone(rec.BoardSidecarQueue)
	out.StagedInputs = slices.Clone(rec.StagedInputs)
	if rec.BoardSidecarActive != nil {
		active := *rec.BoardSidecarActive
		active.IDs = slices.Clone(rec.BoardSidecarActive.IDs)
		out.BoardSidecarActive = &active
	}
	if rec.Parent != nil {
		parent := *rec.Parent
		out.Parent = &parent
	}
	out.DurableSteers = cloneMigrationDurableSteers(rec.DurableSteers)
	if rec.DurableTurn != nil {
		turn := *rec.DurableTurn
		turn.stagedIDs = newStagedIDList(turn.stagedIDs.list())
		out.DurableTurn = &turn
	}
	out.DurableInboxClaims = slices.Clone(rec.DurableInboxClaims)
	if rec.HarnessInstructionsApplied != nil {
		stamp := *rec.HarnessInstructionsApplied
		out.HarnessInstructionsApplied = &stamp
	}
	out.Reports = slices.Clone(rec.Reports)
	out.stagedReports = cloneStagedReports(rec.stagedReports)
	if rec.LastTurn != nil {
		last := *rec.LastTurn
		out.LastTurn = &last
	}
	out.AcceptedEvents = slices.Clone(rec.AcceptedEvents)
	out.MCPEnv = maps.Clone(rec.MCPEnv)
	out.Steered = cloneMigrationSteered(rec.Steered)
	out.UnansweredInputs = cloneMigrationUnanswered(rec.UnansweredInputs)
	out.SteerMarks = maps.Clone(rec.SteerMarks)
	if rec.MigrationNotice != nil {
		notice := *rec.MigrationNotice
		out.MigrationNotice = &notice
	}
	if rec.unknown != nil {
		out.unknown = make(map[string]json.RawMessage, len(rec.unknown))
		for key, raw := range rec.unknown {
			out.unknown[key] = slices.Clone(raw)
		}
	}
	return out
}

func cloneMigrationQueued(in []QueuedInput) []QueuedInput {
	if in == nil {
		return nil
	}
	out := make([]QueuedInput, len(in))
	for i, input := range in {
		out[i] = input
		out[i].inboxIDs = slices.Clone(input.inboxIDs)
		out[i].boardInboxIDs = slices.Clone(input.boardInboxIDs)
		out[i].stagedIDs = slices.Clone(input.stagedIDs)
		if input.Command != nil {
			command := *input.Command
			out[i].Command = &command
		}
		out[i].InboxClaims = slices.Clone(input.InboxClaims)
	}
	return out
}

func cloneMigrationDurableSteers(in []durableSteer) []durableSteer {
	if in == nil {
		return nil
	}
	out := make([]durableSteer, len(in))
	for i, steer := range in {
		out[i] = steer
		out[i].stagedIDs = newStagedIDList(steer.stagedIDs.list())
		if steer.board != nil {
			board := *steer.board
			board.IDs = slices.Clone(steer.board.IDs)
			out[i].board = &board
		}
		if steer.passive != nil {
			out[i].passive = &passiveReservation{takes: slices.Clone(steer.passive.takes)}
		}
	}
	return out
}

func cloneMigrationSteered(in []steeredReport) []steeredReport {
	if in == nil {
		return nil
	}
	out := make([]steeredReport, len(in))
	for i, steer := range in {
		out[i] = steer
		out[i].InboxClaims = slices.Clone(steer.InboxClaims)
		out[i].Queued = cloneMigrationQueued(steer.Queued)
		out[i].Senders = slices.Clone(steer.Senders)
		out[i].stagedIDs = slices.Clone(steer.stagedIDs)
	}
	return out
}

func cloneMigrationUnanswered(j *unansweredJournal) *unansweredJournal {
	if j == nil {
		return nil
	}
	out := *j
	if j.Progress != nil {
		progress := *j.Progress
		out.Progress = &progress
	}
	if j.Entries != nil {
		out.Entries = make([]unansweredInput, len(j.Entries))
		for i, entry := range j.Entries {
			out.Entries[i] = entry
			out.Entries[i].InboxIDs = slices.Clone(entry.InboxIDs)
			out.Entries[i].Queued = cloneMigrationQueued(entry.Queued)
		}
	}
	return &out
}

func cloneLeadSummary(s *wscompact.LeadSummary) *wscompact.LeadSummary {
	if s == nil {
		return nil
	}
	return s.Clone()
}

// migrationSummaryRoute captures the current immutable summary route on the
// actor. Route/config changes that notify a generation bump reload first; a
// manually installed snapshot/cache is used as-is.
func (c *conv) migrationSummaryRoute(rec Record) migrationSummaryRoute {
	snap := c.summarySnapshot.Load()
	current := compactionConfigGen.Load()
	if snap == nil {
		if !c.summaryCache.loaded {
			c.loadCompactionSummary(current)
			snap = c.summarySnapshot.Load()
		}
		if snap == nil {
			snap = &c.summaryCache
		}
	} else if snap.loaded && snap.gen != current {
		c.loadCompactionSummary(current)
		if next := c.summarySnapshot.Load(); next != nil {
			snap = next
		} else {
			snap = &c.summaryCache
		}
	}
	w := c.r.compactionSummaryWiring()
	key := summaryTargetKey{rec.Backend, summaryTierCeiling(rec.Tier)}
	spec, ok := snap.targets[key]
	wired := snap.wired && w.Pool != nil && strings.TrimSpace(w.Stage.SystemPrompt) != "" && len(w.Stage.Schema) > 0
	enabled := ok && wired && snap.mode[rec.Backend] &&
		!summaryPolicyRefuses(c.summaryHarnessPolicy(), key.harness, spec.Harness)
	route := migrationSummaryRoute{
		Enabled: enabled,
		Schema:  slices.Clone(w.Stage.Schema),
	}
	if !enabled {
		return route
	}
	c.bindSummaryAccountSlot(&compactRequest{}, &spec)
	route.Spec = migrationAcquireSpecFrom(spec)
	route.Tier = snap.tiers[key]
	if route.Tier == "" {
		route.Tier = summaryStageSize(w.Stage)
	}
	return route
}

func readMigrationRing(dir string) []wslive.RingRecord {
	if dir == "" {
		return nil
	}
	page, err := wslive.ReadRingPage(filepath.Join(dir, "ring"), "", wslive.RingHistoryCap)
	if err != nil {
		return nil
	}
	return page.Records
}

// filterMigrationAudit keeps only evidence at or before the frozen audit
// boundary. A cut newer than the boundary belongs to later activity and is
// dropped with its window marker.
func filterMigrationAudit(audit compactionAuditCapture, bound rotationAuditBound) compactionAuditCapture {
	if !bound.known {
		return audit
	}
	if audit.window.Compaction != nil && audit.window.Compaction.Seq > bound.seq {
		audit.window.Compaction = nil
		audit.window.Cut = false
	}
	if slices.ContainsFunc(audit.window.Events, func(ev wsaudit.Envelope) bool { return ev.Seq > bound.seq }) {
		kept := make([]wsaudit.Envelope, 0, len(audit.window.Events))
		for _, ev := range audit.window.Events {
			if ev.Seq <= bound.seq {
				kept = append(kept, ev)
			}
		}
		audit.window.Events = kept
	}
	return audit
}

// migrationToolEvidence derives the bounded tool evidence set from the same
// frozen audit window instead of a second audit read. The store's tool limits
// (newest records within MaxRecords/MaxBytes) are applied after the boundary
// filter, so later activity cannot displace frozen records.
func migrationToolEvidence(window wsauditstore.CompactionWindow, base wscompact.ToolEvidenceSet) wscompact.ToolEvidenceSet {
	set := base
	set.Records = nil
	if set.Status == wscompact.EvidenceUnavailable || !window.Available {
		return set
	}
	lim := compactionToolEvidenceLimits()
	type sizedEvent struct {
		ev   wsaudit.Envelope
		size int64
	}
	var selected []sizedEvent
	var bytes int64
	truncated := false
	for i := len(window.Events) - 1; i >= 0; i-- {
		ev := window.Events[i]
		if ev.Kind != wsaudit.KindToolCall && ev.Kind != wsaudit.KindToolResult {
			continue
		}
		size := int64(len(ev.In) + len(ev.Out) + len(ev.Raw))
		if raw, err := json.Marshal(ev); err == nil {
			size = int64(len(raw))
		}
		if (lim.MaxRecords > 0 && len(selected) >= lim.MaxRecords) || (lim.MaxBytes > 0 && bytes+size > lim.MaxBytes) {
			truncated = true
			break
		}
		selected = append(selected, sizedEvent{ev: ev, size: size})
		bytes += size
	}
	for i := len(selected) - 1; i >= 0; i-- {
		ev := selected[i].ev
		body := ev.In
		if ev.Kind == wsaudit.KindToolResult {
			body = ev.Out
		}
		parent, _ := ev.Meta["parent_tool"].(string)
		set.Records = append(set.Records, wscompact.ToolEvidence{
			Kind: wscompact.ToolEvidenceKind(ev.Kind), ID: ev.ID, Seq: ev.Seq, At: ev.At,
			CallID: ev.CallID, ParentID: ev.ParentID, ParentTool: parent, Tool: ev.Subkind,
			Body: body, Failed: auditToolFailed(ev.Meta),
			Truncated: ev.Meta["truncated"] == true || ev.StoredTrunc != nil,
			Redacted:  len(ev.Redactions) > 0, Binary: ev.Meta["binary"] == true,
		})
	}
	if truncated {
		set.Status, set.Reason = wscompact.EvidencePartial, "audit-window-incomplete"
	}
	return set
}

// migrationPriorSummary derives the prior cut summary from the frozen audit
// window (the same raw-window cut the rotation carryover reader uses) without
// issuing another audit read. It shares the carryover decoder with
// loadPriorCompactionSummary so both readers apply identical policy.
func migrationPriorSummary(r *Runner, window wsauditstore.CompactionWindow, replyID string) *wscompact.LeadSummary {
	if r == nil || strings.TrimSpace(replyID) == "" || window.Compaction == nil || window.Archived {
		return nil
	}
	return r.decodePriorCompactionSummary(*window.Compaction, replyID, window.HistoryUnknown)
}

// freezeMigration captures the bounded read-only migration snapshot on the
// source actor and fixes its evidence off-actor. Only the bounded drain and
// actor-owned inputs run on the actor; ring reads, dialog parsing and audit
// reads run between the start and end generation checks. The source
// generation is rechecked at freeze completion so later source turns or
// compactions do not alter or veto the frozen fold.
func (c *conv) freezeMigration(ctx context.Context, prior *migrationTurnSnap) (*migrationSnapshot, migrationTurnSnap, error) {
	if c == nil || c.r == nil {
		return nil, migrationTurnSnap{}, errors.New("migration checkpoint: conversation is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, migrationTurnSnap{}, err
	}

	var (
		rec                    Record
		snap                   migrationTurnSnap
		dir                    string
		turnRotations          int
		reusedNote             string
		drainErr               error
		snapshotErr            error
		summaryState, heldMail string
		compState              wscompact.CompactionState
		route                  migrationSummaryRoute
	)
	ok := c.do(func() {
		rec, snap, snapshotErr = c.migrationSourceSnapshot(prior)
		if snapshotErr != nil {
			return
		}
		rec = cloneMigrationRecord(rec)
		dir = c.dir
		turnRotations = c.compactTurnRotations
		if pc := rec.PendingCompaction; pc != nil && (pc.Stage == "" || pc.Stage == compactStageCompleted) {
			if note := strings.TrimSpace(strings.TrimPrefix(pc.Note, compactionRestoreMarker)); note != "" {
				reusedNote = note
				return
			}
		}
		drainCtx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
		drainErr = flushCompactionCapture(drainCtx, c.proc)
		cancel()
		if state := c.r.compactionSummaryWiring().State; state != nil {
			summaryState = state(rec.WSKey)
		}
		heldMail = formatHeldMailRestore(rec.Mail)
		compState = c.r.compactionState(rec.ReplyID)(time.Time{})
		route = c.migrationSummaryRoute(rec)
	})
	if !ok {
		return nil, migrationTurnSnap{}, errClosed
	}
	if snapshotErr != nil {
		return nil, migrationTurnSnap{}, snapshotErr
	}
	if err := ctx.Err(); err != nil {
		return nil, migrationTurnSnap{}, err
	}

	frozen := &migrationSnapshot{
		Version:       migrationSnapshotVersion,
		Source:        rec,
		Dir:           dir,
		TurnRotations: turnRotations,
		ReusedNote:    reusedNote,
		SummaryState:  summaryState,
		HeldMail:      heldMail,
		State:         compState,
		Route:         route,
	}

	if reusedNote == "" {
		ring := readMigrationRing(dir)
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		dialogRes := wscompact.BuildRingDialog(ring, "ring", rec.WSKey)
		ticket := dialogRes.Ticket
		initialPrompt, latestInstr := "", ""
		if !rec.Lead {
			initialPrompt, latestInstr = rec.InitialPrompt, rec.LatestInstruction
			if initialPrompt == "" {
				ringInitial, ringLatest := workerTaskFromRing(ring)
				initialPrompt = ringInitial
				if latestInstr == "" {
					latestInstr = ringLatest
				}
			}
			if ticket == "" {
				if t := wscompact.TicketRefRE.FindString(latestInstr); t != "" {
					ticket = t
				} else if t := wscompact.TicketRefRE.FindString(initialPrompt); t != "" {
					ticket = t
				}
			}
		}

		bound := c.captureRotationBound(rec.ReplyID)
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		readCtx, cancelRead := context.WithTimeout(ctx, compactionAuditReadTimeout)
		audit := c.r.compactionRotationAudit(readCtx, rec.ReplyID)
		cancelRead()
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		audit = filterMigrationAudit(audit, bound)
		if drainErr != nil {
			audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
		}
		tools := migrationToolEvidence(audit.window, audit.tools)
		if drainErr != nil {
			tools.Status, tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
		}
		priorSummary := migrationPriorSummary(c.r, audit.window, rec.ReplyID)
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		frozen.HasDelta = dir == "" || wscompact.HasPostCutDelta(ring) || len(tools.Records) > 0
		frozen.DrainTimedOut = drainErr != nil
		frozen.BoundKnown = bound.known
		frozen.BoundSeq = bound.seq
		frozen.Ring = ring
		frozen.Audit = migrationAuditSnapshotFrom(audit)
		frozen.Tools = tools
		frozen.PriorSummary = cloneLeadSummary(priorSummary)
		frozen.CarryoverUnavailable = wscompact.HasCarryoverUnavailableNote(priorSummary)
		frozen.InitialPrompt = initialPrompt
		frozen.LatestInstruction = latestInstr
		frozen.Ticket = ticket
	}

	// Preserve capture-time interference checks through frozen completion.
	var endErr error
	if !c.do(func() { _, _, endErr = c.migrationSourceSnapshot(&snap) }) {
		return nil, migrationTurnSnap{}, errClosed
	}
	if endErr != nil {
		return nil, migrationTurnSnap{}, endErr
	}
	if err := ctx.Err(); err != nil {
		return nil, migrationTurnSnap{}, err
	}
	if err := frozen.fitSerializedBudget(migrationSnapshotMaxBytes); err != nil {
		return nil, migrationTurnSnap{}, err
	}
	return frozen, snap, nil
}

// migrationJSONSizes measures each element's encoded JSON length once, so
// budget selection stays linear in the serialized payload instead of
// re-marshaling the full snapshot after every trim.
func migrationJSONSizes[T any](items []T) ([]int, error) {
	if len(items) == 0 {
		return nil, nil
	}
	sizes := make([]int, len(items))
	for i := range items {
		raw, err := json.Marshal(items[i])
		if err != nil {
			return nil, err
		}
		sizes[i] = len(raw)
	}
	return sizes, nil
}

func migrationKeptSlice[T any](items []T, keep []bool) []T {
	kept := make([]T, 0, len(items))
	for i, ok := range keep {
		if ok {
			kept = append(kept, items[i])
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// fitSerializedBudget enforces the single aggregate serialized budget on the
// in-memory frozen snapshot before the first fold, so the folded inputs and a
// rehydrated snapshot stay identical. It preserves the prior cut, the newest
// evidence in each collection, and the ring's newest successful cut marker,
// shedding oldest evidence and marking evidence partial when anything is
// trimmed. Selection is linear in the serialized bytes and never reads the
// source or store again.
func (s *migrationSnapshot) fitSerializedBudget(maxBytes int) error {
	if s == nil {
		return errors.New("migration snapshot is nil")
	}
	if maxBytes <= 0 {
		return errors.New("migration snapshot budget is unset")
	}
	// Normalize empty collections so the measured baseline and the decoded
	// round-trip encode them identically (nil rather than [] or null drift).
	if len(s.Ring) == 0 {
		s.Ring = nil
	}
	if len(s.Audit.Events) == 0 {
		s.Audit.Events = nil
	}
	if len(s.Tools.Records) == 0 {
		s.Tools.Records = nil
	}

	base := *s
	base.Ring = nil
	base.Audit.Events = nil
	base.Tools.Records = nil
	baseRaw, err := json.Marshal(&base)
	if err != nil {
		return fmt.Errorf("migration snapshot: measure fixed payload: %w", err)
	}
	remaining := maxBytes - len(baseRaw)
	if remaining < 0 {
		return fmt.Errorf("migration snapshot fixed payload exceeds %d-byte cap (%d bytes)", maxBytes, len(baseRaw))
	}

	ringSizes, err := migrationJSONSizes(s.Ring)
	if err != nil {
		return fmt.Errorf("migration snapshot: measure ring: %w", err)
	}
	toolSizes, err := migrationJSONSizes(s.Tools.Records)
	if err != nil {
		return fmt.Errorf("migration snapshot: measure tools: %w", err)
	}
	eventSizes, err := migrationJSONSizes(s.Audit.Events)
	if err != nil {
		return fmt.Errorf("migration snapshot: measure audit events: %w", err)
	}

	ringKeep := make([]bool, len(s.Ring))
	toolKeep := make([]bool, len(s.Tools.Records))
	eventKeep := make([]bool, len(s.Audit.Events))
	ringCount, toolCount, eventCount := 0, 0, 0
	ringCost := 0

	// Each element is charged its encoded length plus one byte for its comma;
	// the first element in a collection also pays the conservative framing
	// slack. The resulting bound never underestimates encoding/json output.
	add := func(keep []bool, idx, size int, count *int, cost *int) bool {
		if idx < 0 || idx >= len(keep) || keep[idx] {
			return false
		}
		delta := 1 + size
		if *count == 0 {
			delta += migrationSnapshotSliceOverhead
		}
		if delta > remaining {
			return false
		}
		keep[idx] = true
		*count++
		if cost != nil {
			*cost += delta
		}
		remaining -= delta
		return true
	}

	// Reserve the newest evidence from each collection (and the ring's prior
	// cut marker) first so a large lower-priority collection cannot starve a
	// newer one completely.
	ringCut := -1
	for i := len(s.Ring) - 1; i >= 0; i-- {
		if s.Ring[i].Kind == wslive.RingCompact && !s.Ring[i].CompactFailed {
			ringCut = i
			break
		}
	}
	if ringCut >= 0 {
		add(ringKeep, ringCut, ringSizes[ringCut], &ringCount, &ringCost)
	}
	if n := len(s.Ring); n > 0 {
		add(ringKeep, n-1, ringSizes[n-1], &ringCount, &ringCost)
	}
	if n := len(s.Tools.Records); n > 0 {
		add(toolKeep, n-1, toolSizes[n-1], &toolCount, nil)
	}
	if n := len(s.Audit.Events); n > 0 {
		add(eventKeep, n-1, eventSizes[n-1], &eventCount, nil)
	}

	// Keep the full ring when it fits; otherwise keep the newest contiguous
	// suffix after the preserved prior cut marker and drop older records.
	if n := len(s.Ring); n > 0 && ringKeep[n-1] {
		fullCost := migrationSnapshotSliceOverhead + n
		for _, size := range ringSizes {
			fullCost += size
		}
		if fullCost-ringCost <= remaining {
			for i := range ringKeep {
				ringKeep[i] = true
			}
			remaining -= fullCost - ringCost
			ringCount = n
			ringCost = fullCost
		} else {
			stop := 0
			if ringCut >= 0 {
				stop = ringCut + 1
			}
			for i := n - 2; i >= stop; i-- {
				if !add(ringKeep, i, ringSizes[i], &ringCount, &ringCost) {
					break
				}
			}
		}
	}

	// Keep the newest contiguous suffix of tool records and audit events that
	// fits the shared remaining budget.
	if n := len(s.Tools.Records); n > 0 && toolKeep[n-1] {
		for i := n - 2; i >= 0; i-- {
			if !add(toolKeep, i, toolSizes[i], &toolCount, nil) {
				break
			}
		}
	}
	if n := len(s.Audit.Events); n > 0 && eventKeep[n-1] {
		for i := n - 2; i >= 0; i-- {
			if !add(eventKeep, i, eventSizes[i], &eventCount, nil) {
				break
			}
		}
	}

	ringTrimmed := ringCount != len(s.Ring)
	toolTrimmed := toolCount != len(s.Tools.Records)
	eventTrimmed := eventCount != len(s.Audit.Events)
	if (ringTrimmed || toolTrimmed || eventTrimmed) && ringCount+toolCount+eventCount == 0 {
		return errors.New("migration snapshot budget cannot retain any evidence")
	}
	if ringTrimmed {
		s.Ring = migrationKeptSlice(s.Ring, ringKeep)
	}
	if toolTrimmed {
		s.Tools.Records = migrationKeptSlice(s.Tools.Records, toolKeep)
	}
	if eventTrimmed {
		s.Audit.Events = migrationKeptSlice(s.Audit.Events, eventKeep)
	}
	if ringTrimmed || toolTrimmed || eventTrimmed {
		s.Audit.Truncated = true
		s.Audit.Status = wscompact.EvidencePartial
		s.Audit.Reason = migrationSnapshotBudgetReason
		s.Tools.Status = wscompact.EvidencePartial
		s.Tools.Reason = migrationSnapshotBudgetReason
	}
	return nil
}

func (s *migrationSnapshot) marshal() ([]byte, error) {
	if s == nil {
		return nil, errors.New("migration snapshot is nil")
	}
	if s.Version == 0 {
		return nil, errors.New("migration snapshot version is unset")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(raw) > migrationSnapshotMaxBytes {
		return nil, fmt.Errorf("migration snapshot exceeds %d-byte cap (%d bytes)", migrationSnapshotMaxBytes, len(raw))
	}
	return raw, nil
}

func (s *migrationSnapshot) validateDecoded() error {
	if strings.TrimSpace(s.Source.ReplyID) == "" {
		return errors.New("migration snapshot: missing source record")
	}
	if s.Audit.Available != s.Audit.OK {
		return errors.New("migration snapshot: audit evidence availability is inconsistent")
	}
	if s.Audit.Status != "" && s.Audit.Status != wscompact.EvidenceAvailable && s.Audit.Status != wscompact.EvidencePartial && s.Audit.Status != wscompact.EvidenceUnavailable {
		return fmt.Errorf("migration snapshot: invalid audit evidence status %q", s.Audit.Status)
	}
	if s.ReusedNote == "" && s.HasDelta && len(s.Ring) == 0 && !s.Audit.Available && s.Audit.Compaction == nil && len(s.Audit.Events) == 0 && s.Audit.Status == "" && len(s.Tools.Records) == 0 && s.Tools.Status == "" && !s.DrainTimedOut {
		return errors.New("migration snapshot: missing frozen evidence")
	}
	if s.Route.Enabled {
		if s.Route.Spec.Harness == "" || len(s.Route.Schema) == 0 || !json.Valid(s.Route.Schema) {
			// An incomplete route snapshot cannot name a usable summary call;
			// disable it deterministically so the fold uses mechanical fallback.
			s.Route = migrationSummaryRoute{}
		}
	}
	return nil
}

func decodeMigrationSnapshot(raw []byte) (*migrationSnapshot, error) {
	if len(raw) == 0 {
		return nil, errors.New("migration snapshot is empty")
	}
	if len(raw) > migrationSnapshotMaxBytes {
		return nil, fmt.Errorf("migration snapshot exceeds %d-byte cap (%d bytes)", migrationSnapshotMaxBytes, len(raw))
	}
	var snapshot migrationSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("decode migration snapshot: %w", err)
	}
	if snapshot.Version != migrationSnapshotVersion {
		return nil, fmt.Errorf("unsupported migration snapshot version %d", snapshot.Version)
	}
	if err := snapshot.validateDecoded(); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

// foldMigration runs the read-only pooled summary fold over a frozen snapshot.
// It never reads or mutates source conversation state. Cancellation of ctx is
// propagated as an error, never converted into a mechanical fallback.
func (r *Runner) foldMigration(ctx context.Context, frozen *migrationSnapshot, forceMechanical bool) (checkpoint string, fallback bool, err error) {
	if frozen == nil {
		return "", false, errors.New("migration fold: snapshot is nil")
	}
	if r == nil {
		return "", false, errors.New("migration fold: runner is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if note := strings.TrimSpace(frozen.ReusedNote); note != "" {
		return note, false, nil
	}

	rec := cloneMigrationRecord(frozen.Source)
	ring := wscompact.MaskRing(frozen.Ring, r.LiveTokens)
	dialogRes := wscompact.BuildRingDialog(ring, "ring", rec.WSKey)
	dialogRes.Playbook = wscompact.Scrub(dialogRes.Playbook, rec.WSKey)
	postCutDialog := wscompact.BuildPostCutRingDialog(ring, "ring", rec.WSKey)
	priorSummary := cloneLeadSummary(frozen.PriorSummary)

	var summary *wscompact.LeadSummary
	autoFallback := false
	var priorProseSummary *wscompact.LeadSummary
	if !frozen.HasDelta {
		if priorSummary != nil {
			summary = priorSummary.Clone()
		} else {
			summary = emptyWorkerSummary()
		}
	} else {
		priorProse := wscompact.ProseOnlyDraft(priorSummary)
		priorProseSummary = priorProse.Summary()
		fallbackIn := externalRotationInput{rec: rec, dialog: dialogRes, postCutDialog: postCutDialog}
		summary, autoFallback = rotationFallback(ring, rec, rotationFallbackTranscript(fallbackIn, frozen.Tools), priorProse)
	}
	if summary == nil {
		summary = emptyWorkerSummary()
	}

	in := externalRotationInput{
		rec:                  rec,
		dialog:               dialogRes,
		postCutDialog:        postCutDialog,
		priorSummary:         priorProseSummary,
		hasDelta:             frozen.HasDelta,
		initialPrompt:        frozen.InitialPrompt,
		latestInstruction:    frozen.LatestInstruction,
		ticket:               wscompact.Scrub(frozen.Ticket, rec.WSKey),
		summary:              summary,
		autoFallback:         autoFallback,
		summaryState:         frozen.SummaryState,
		heldMail:             frozen.HeldMail,
		state:                frozen.State,
		carryoverUnavailable: frozen.CarryoverUnavailable,
	}
	if frozen.Audit.Compaction != nil {
		in.priorCutID = frozen.Audit.Compaction.ID
	}

	fallback = false
	if frozen.HasDelta {
		routeEnabled := frozen.Route.Enabled && frozen.Route.Spec.Harness != "" && len(frozen.Route.Schema) > 0 && json.Valid(frozen.Route.Schema)
		if forceMechanical {
			fallback = true
		} else if !routeEnabled {
			fallback = true
		} else {
			w := r.compactionSummaryWiring()
			if w.Pool == nil || len(frozen.Route.Schema) == 0 {
				fallback = true
			} else {
				in.span = flattenRotationAudit(frozen.Audit.capture(), ring, rec.WSKey)
				spec := frozen.Route.Spec.acquireSpec()
				spec.SystemPrompt = wscompact.Scrub(spec.SystemPrompt, rec.WSKey)
				foldBudget := summaryFoldBudget(summaryFoldMaxPasses, pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget)
				foldCtx, cancelLadder := context.WithTimeout(ctx, foldBudget)
				result := runSummaryFold(foldCtx, summaryFold{
					Pool: w.Pool, Input: externalFoldInput(in), MaxPasses: summaryFoldMaxPasses,
					Resolved: in.summary, Sleep: w.foldSleep(), LiveTokens: r.LiveTokens,
					Request: EphemeralRequest{
						Acquire:              spec,
						ResponseSchema:       slices.Clone(frozen.Route.Schema),
						ResponseStartTimeout: pooledSummaryResponseStartBudget,
						InferenceTimeout:     pooledSummaryInferenceBudget,
						Attribution:          EphemeralAttribution{Tier: frozen.Route.Tier, Session: rec.ReplyID},
					},
				})
				cancelLadder()
				if err := ctx.Err(); err != nil {
					return "", false, err
				}
				if result.Accepted && result.Summary != nil {
					in.summary = result.Summary
					in.summaryPass = result.Pass
					in.omitted = nil
				} else {
					if result.HadRejection {
						in.omitted = in.span.FullRange()
					}
					fallback = true
				}
			}
		}
	}

	checkpoint, _, _ = buildRotationCheckpoint(in, r.LiveTokens, true, frozen.TurnRotations+1, r.opts.RestoreBundle != nil)
	return checkpoint, fallback, nil
}

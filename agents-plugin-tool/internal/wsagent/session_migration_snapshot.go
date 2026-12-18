package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

const migrationSnapshotVersion = 1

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
	out.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
	out.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	out.Mail = slices.Clone(rec.Mail)
	out.Queued = slices.Clone(rec.Queued)
	if rec.PendingCompaction != nil {
		pc := *rec.PendingCompaction
		out.PendingCompaction = &pc
	}
	if rec.MigrationNotice != nil {
		notice := *rec.MigrationNotice
		out.MigrationNotice = &notice
	}
	return out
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

// freezeMigration captures the bounded read-only migration snapshot on the
// source actor and fixes its evidence off-actor. The source generation is
// rechecked at freeze completion so later source turns or compactions do not
// alter or veto the frozen fold.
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
		rec                        Record
		snap                       migrationTurnSnap
		dir                        string
		turnRotations              int
		reusedNote                 string
		drainErr                   error
		snapshotErr                error
		ring                       []wslive.RingRecord
		summaryState, heldMail     string
		compState                  wscompact.CompactionState
		route                      migrationSummaryRoute
		initialPrompt, latestInstr string
		ticket                     string
	)
	ok := c.do(func() {
		rec, snap, snapshotErr = c.migrationSourceSnapshot(prior)
		if snapshotErr != nil {
			return
		}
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
		ring = c.readRingRecords()
		if state := c.r.compactionSummaryWiring().State; state != nil {
			summaryState = state(rec.WSKey)
		}
		heldMail = formatHeldMailRestore(rec.Mail)
		compState = c.r.compactionState(rec.ReplyID)(time.Time{})
		route = c.migrationSummaryRoute(rec)
		dialogRes := wscompact.BuildRingDialog(ring, "ring", rec.WSKey)
		ticket = dialogRes.Ticket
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
		Version:           migrationSnapshotVersion,
		Source:            cloneMigrationRecord(rec),
		Dir:               dir,
		TurnRotations:     turnRotations,
		ReusedNote:        reusedNote,
		SummaryState:      summaryState,
		HeldMail:          heldMail,
		InitialPrompt:     initialPrompt,
		LatestInstruction: latestInstr,
		Ticket:            ticket,
		State:             compState,
		Route:             route,
	}

	if reusedNote == "" {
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
		if drainErr != nil {
			audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
		}
		if bound.known {
			kept := make([]wsaudit.Envelope, 0, len(audit.window.Events))
			for _, ev := range audit.window.Events {
				if ev.Seq <= bound.seq {
					kept = append(kept, ev)
				}
			}
			audit.window.Events = kept
		}
		toolCtx, cancelTool := context.WithTimeout(ctx, compactionCaptureDrainBudget)
		toolAudit := c.r.readCompactionAudit(toolCtx, rec.ReplyID, compactionToolEvidenceLimits())
		cancelTool()
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		if drainErr != nil {
			toolAudit.tools.Status, toolAudit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
		}
		priorSummary := c.r.loadPriorCompactionSummary(ctx, rec.ReplyID)
		if err := ctx.Err(); err != nil {
			return nil, migrationTurnSnap{}, err
		}
		frozen.HasDelta = dir == "" || wscompact.HasPostCutDelta(ring) || len(toolAudit.tools.Records) > 0
		frozen.DrainTimedOut = drainErr != nil
		frozen.BoundKnown = bound.known
		frozen.BoundSeq = bound.seq
		frozen.Ring = ring
		frozen.Audit = migrationAuditSnapshotFrom(audit)
		frozen.Tools = toolAudit.tools
		frozen.PriorSummary = cloneLeadSummary(priorSummary)
		frozen.CarryoverUnavailable = wscompact.HasCarryoverUnavailableNote(priorSummary)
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
	return frozen, snap, nil
}

func (s *migrationSnapshot) marshal() ([]byte, error) {
	if s == nil {
		return nil, errors.New("migration snapshot is nil")
	}
	if s.Version == 0 {
		return nil, errors.New("migration snapshot version is unset")
	}
	return json.Marshal(s)
}

func decodeMigrationSnapshot(raw []byte) (*migrationSnapshot, error) {
	if len(raw) == 0 {
		return nil, errors.New("migration snapshot is empty")
	}
	var snapshot migrationSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("decode migration snapshot: %w", err)
	}
	if snapshot.Version != migrationSnapshotVersion {
		return nil, fmt.Errorf("unsupported migration snapshot version %d", snapshot.Version)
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
	ring := frozen.Ring
	dialogRes := wscompact.BuildRingDialog(ring, "ring", rec.WSKey)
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
		ticket:               frozen.Ticket,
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
		if forceMechanical {
			fallback = true
		} else if !frozen.Route.Enabled {
			fallback = true
		} else {
			w := r.compactionSummaryWiring()
			if w.Pool == nil || len(frozen.Route.Schema) == 0 {
				fallback = true
			} else {
				in.span = flattenRotationAudit(frozen.Audit.capture(), ring, rec.WSKey)
				spec := frozen.Route.Spec.acquireSpec()
				foldBudget := summaryFoldBudget(summaryFoldMaxPasses, pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget)
				foldCtx, cancelLadder := context.WithTimeout(ctx, foldBudget)
				result := runSummaryFold(foldCtx, summaryFold{
					Pool: w.Pool, Input: externalFoldInput(in), MaxPasses: summaryFoldMaxPasses,
					Resolved: in.summary,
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

	checkpoint, _, _ = buildRotationCheckpoint(in, true, frozen.TurnRotations+1, r.opts.RestoreBundle != nil)
	return checkpoint, fallback, nil
}

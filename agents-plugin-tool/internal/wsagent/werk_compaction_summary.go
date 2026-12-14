package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Werk summary budgets (D3). Each ladder attempt (a pass or its one repair)
// gets its own response-start + inference budget; the ladder as a whole gets
// summaryLadderBudget of them. Variables so tests can substitute budgets.
var (
	werkPooledSummaryResponseStartBudget = 30 * time.Second
	werkPooledSummaryInferenceBudget     = 3 * time.Minute
)

// errWerkSummaryUnavailable reports that no pooled summary route exists; the
// Werk agent then lands on its deterministic fallback, never on its own model.
var errWerkSummaryUnavailable = errors.New("pooled compaction summary: unavailable")

// werkSummaryLadderBudget is the ladder-wide bound for all five passes.
func werkSummaryLadderBudget() time.Duration {
	return summaryLadderBudget(werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget)
}

// werkSummarySpanBudget bounds werkSummarySpan, which runs inside the
// dispatched compaction before the ladder starts: the audit-tap drain plus the
// full-window read's own time cap.
func werkSummarySpanBudget() time.Duration {
	return compactionCaptureDrainBudget + compactionAuditReadTimeout
}

// werkCompactWatchdogTimeout bounds a dispatched Werk compaction. Invariant: it
// exceeds the span capture plus the ladder-wide budget by the whole native
// command timeout, so the watchdog never fires while the span read or the
// ladder is still inside its budget, and the deterministic fallback and the
// checkpoint commit keep the headroom they had before the ladder existed.
func werkCompactWatchdogTimeout() time.Duration {
	return werkSummarySpanBudget() + werkSummaryLadderBudget() + compactCommandTimeout
}

// compactWatchdogTimeout is the compact-command watchdog for this session.
func (c *conv) compactWatchdogTimeout() time.Duration {
	if c.rec.Backend == BackendWerk {
		return werkCompactWatchdogTimeout()
	}
	return compactCommandTimeout
}

// compactionSummaryFunc keeps the adapter request type behind the backend seam.
// flush drains the Werk loop's audit tap before the window is read.
type compactionSummaryFunc = func(context.Context, werk.CompactionSummaryRequest, func(context.Context) error) (werk.CompactionSummaryResult, error)

func (c *conv) werkCompactionSummarizer() compactionSummaryFunc {
	ringDir := c.dir // Immutable after construction; captured on the actor.
	return func(ctx context.Context, req werk.CompactionSummaryRequest, flush func(context.Context) error) (werk.CompactionSummaryResult, error) {
		rec := c.record()
		// Capture once: every pass renders from this immutable span.
		span := c.r.werkSummarySpan(ctx, rec, ringDir, flush)
		res := werk.CompactionSummaryResult{Link: werk.CompactionCutLink{PrevCutID: span.PriorCutID()}}
		snap := c.summarySnapshot.Load()
		w := c.r.compactionSummaryWiring()
		if snap == nil || !snap.mode[rec.Backend] || !snap.wired || w.Pool == nil {
			return res, errWerkSummaryUnavailable
		}
		bindSlot := func(spec *AcquireSpec) {
			if wscred.SupportedSlotHarness(spec.Harness) && c.r.opts.AccountSlots != nil {
				slot, _ := c.r.effectiveHarnessSlotTarget(spec.Harness)
				if slot == "" {
					slot = c.r.opts.AccountSlots.ActiveSlot(spec.Harness).ID
				}
				spec.AccountSlotID = wscred.NormalizeAccountSlotID(slot)
			}
		}
		// Primary is capped at <= medium; large is compaction-summary:large.
		// The session's own (possibly xlarge) tuple is never a candidate.
		key := summaryTargetKey{rec.Backend, summaryTierCeiling(rec.Tier)}
		var primary, large *AcquireSpec
		if spec, ok := snap.targets[key]; ok {
			bindSlot(&spec)
			primary = &spec
		}
		if spec, ok := snap.large[rec.Backend]; ok {
			bindSlot(&spec)
			large = &spec
		}
		if primary == nil && large == nil {
			return res, errWerkSummaryUnavailable
		}
		state := ""
		if w.State != nil {
			// Agenda/todo JSON is authored state: never byte-slice it into invalid JSON.
			state = wscompact.Scrub(w.State(rec.WSKey), rec.WSKey)
		}
		responseStart, inference := werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget
		hintSection := wscompact.HintSection(req.Hint, rec.WSKey) // Scrubbed once, not per pass.
		ladderCtx, cancel := context.WithTimeout(ctx, summaryLadderBudget(responseStart, inference))
		defer cancel()
		result := runSummaryLadder(ladderCtx, summaryLadder{
			Primary: primary, Large: large, Prior: req.PriorSummary,
			Render: func(share int) (string, *wscompact.OmittedRange) {
				return werkSummaryPromptWithHint(req, span, state, rec.WSKey, hintSection, share)
			},
			Log: func(step, class string) {
				fmt.Fprintf(c.r.opts.Log, "agent %s: werk compaction summary: %s: %s\n", rec.ReplyID, step, class)
			},
			Attempt: func(ctx context.Context, target AcquireSpec, prompt, role string) (string, error) {
				attemptCtx, cancel := context.WithTimeout(ctx, responseStart+inference)
				defer cancel()
				raw, err := w.Pool.Execute(attemptCtx, EphemeralRequest{
					Acquire: target, Prompt: prompt, ResponseSchema: append(json.RawMessage(nil), w.Stage.Schema...),
					ResponseStartTimeout: responseStart, InferenceTimeout: inference,
					Attribution: EphemeralAttribution{Role: role, Tier: werkSummaryTier(snap, key, role), Session: rec.ReplyID},
				})
				return raw, werkAttemptError(ctx, attemptCtx, err)
			},
		})
		if !result.Accepted || result.Summary == nil {
			err := result.Err
			if err == nil {
				err = fmt.Errorf("pooled compaction summary: %s", result.Class)
			}
			return res, err
		}
		res.Prose = result.Summary.Prose
		res.Link.Pass, res.Link.Omitted = result.Pass, result.Omitted
		return res, nil
	}
}

// werkAttemptError marks an attempt whose own budget expired while the ladder
// is still live as a per-pass timeout, so the ladder advances to the next pass
// instead of reading it as ladder cancellation.
func werkAttemptError(ladder, attempt context.Context, err error) error {
	if err == nil || ladder.Err() != nil || attempt.Err() == nil ||
		errors.Is(err, ErrResponseStartTimeout) || errors.Is(err, ErrInferenceTimeout) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrInferenceTimeout, err)
}

// werkSummarySpan captures the Werk compaction delta off the actor, exactly as
// the external rotation flattens it: drain the loop's audit tap, then read the
// current audit window and the persisted ring (which dashboards also read
// concurrently). Failures degrade evidence, never the compaction.
//
// Only the drain shares compactionCaptureDrainBudget. The full-window read has
// the external rotation's own bounds: compactionAuditReadBudget bytes (partial
// beyond it) and compactionAuditReadTimeout under the summarizer's ctx, so a
// large window stays whole and a cancelled compaction stops reading.
func (r *Runner) werkSummarySpan(ctx context.Context, rec Record, ringDir string, flush func(context.Context) error) *wscompact.FlatSpan {
	var flushErr error
	if flush != nil {
		drainCtx, cancel := context.WithTimeout(ctx, compactionCaptureDrainBudget)
		flushErr = flush(drainCtx)
		cancel()
	}
	readCtx, cancel := context.WithTimeout(ctx, compactionAuditReadTimeout)
	defer cancel()
	audit := r.compactionRotationAudit(readCtx, rec.ReplyID)
	if flushErr != nil {
		audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
	}
	var records []wslive.RingRecord
	if ringDir != "" {
		if page, err := wslive.ReadRingPage(filepath.Join(ringDir, "ring"), "", wslive.RingHistoryCap); err == nil {
			records = page.Records
		}
	}
	return wscompact.FlattenSpan(wscompact.FlattenInput{
		PriorCut: audit.window.Compaction, Audit: audit.window.Events, AuditOK: audit.ok,
		Ring: records, Secrets: []string{rec.WSKey}, Status: audit.tools.Status, Reason: audit.tools.Reason,
	})
}

// werkSummaryPrompt renders one ladder pass from captured inputs only. This is
// pure formatting: the callback runs off the conversation actor and must not
// resolve actor-owned tuples or reread config, audit, ring or worktree files.
func werkSummaryPrompt(req werk.CompactionSummaryRequest, span *wscompact.FlatSpan, state, secret string, share int) (string, *wscompact.OmittedRange) {
	return werkSummaryPromptWithHint(req, span, state, secret, wscompact.HintSection(req.Hint, secret), share)
}

// werkSummaryPromptWithHint is werkSummaryPrompt with a pre-framed hint section,
// so the ladder scrubs a caller-sized hint once per compaction, not per pass.
func werkSummaryPromptWithHint(req werk.CompactionSummaryRequest, span *wscompact.FlatSpan, state, secret, hintSection string, share int) (string, *wscompact.OmittedRange) {
	var priorSnap *wscompact.SummarySnapshot
	if req.PriorSummary != nil {
		priorSnap = wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: req.PriorSummary.Prose}, secret)
	}
	transcript, omitted := werkSummaryStream(req, span, share)
	return wscompact.SummaryInput(struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
		Task         werkSummaryTask            `json:"task"`
		State        string                     `json:"state"`
		RereadPaths  []string                   `json:"reread_paths"`
	}{PriorSummary: priorSnap,
		Task:        werkSummaryTask{wscompact.Scrub(req.Ticket, secret), wscompact.Scrub(req.Phase, secret), wscompact.Scrub(req.Playbook, secret)},
		State:       new(wscompact.MailProjection).Project(wscompact.EscapeFramingCloseTags(wscompact.Scrub(state, secret))),
		RereadPaths: []string{},
	}, hintSection, transcript), omitted
}

// werkSummaryStream is the unified flattened delta (prior compaction output,
// omitted-range notice, newest 1/share of the events). Only a session with
// neither audit nor a persisted ring, whose span is empty, renders Werk's
// in-process journal transcript instead, so the summarizer never sees an empty
// delta the agent itself observed.
func werkSummaryStream(req werk.CompactionSummaryRequest, span *wscompact.FlatSpan, share int) (string, *wscompact.OmittedRange) {
	if span.HasDelta() || req.Transcript == nil {
		return rotationSummaryStream(span, share)
	}
	return priorCompactionOutputBlock(span) + req.Transcript.Stream(werkShareRetainPercent(share)), nil
}

type werkSummaryTask struct {
	Ticket   string `json:"ticket,omitempty"`
	Phase    string `json:"phase,omitempty"`
	Playbook string `json:"playbook,omitempty"`
}

// werkShareRetainPercent maps a ladder share onto the journal transcript's
// retained tool-body percentage for the empty-span degradation only.
func werkShareRetainPercent(share int) int {
	if share <= 1 {
		return 100
	}
	return 100 / share
}

func werkSummaryTier(snap *compactionSummaryCache, key summaryTargetKey, role string) string {
	if role == summaryRoleLarge {
		if tier := snap.largeTiers[key.harness]; tier != "" {
			return tier
		}
		return "large"
	}
	return snap.tiers[key]
}

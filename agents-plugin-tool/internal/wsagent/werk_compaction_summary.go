package wsagent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Each Werk summary attempt, including repairs, has its own deadline.
var (
	werkPooledSummaryResponseStartBudget = 30 * time.Second
	werkPooledSummaryInferenceBudget     = 3 * time.Minute
)

// errWerkSummaryUnavailable reports that no pooled summary route exists; the
// Werk agent then lands on its deterministic fallback, never on its own model.
var errWerkSummaryUnavailable = errors.New("pooled compaction summary: unavailable")

// isWerkSummaryTurnError reports a Werk turn failure that already exhausted
// the Werk turn loop's own retries. Common summary classification reads it
// through this seam instead of importing the adapter package.
func isWerkSummaryTurnError(err error) bool {
	return werk.IsTurnError(err)
}

// werkSummaryFoldBudget is the bound for discovery, windows and repairs.
func werkSummaryFoldBudget() time.Duration {
	return summaryFoldBudget(summaryFoldMaxPasses, werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget)
}

// werkSummarySpanBudget bounds werkSummarySpan, which runs inside the
// dispatched compaction before folding starts: the audit-tap drain plus the
// full-window read's own time cap.
func werkSummarySpanBudget() time.Duration {
	return compactionCaptureDrainBudget + compactionAuditReadTimeout
}

// werkCompactWatchdogTimeout bounds a dispatched Werk compaction. Invariant: it
// exceeds the span capture plus the fold budget by the whole native
// command timeout, so the watchdog never fires while the span read or the
// fold is still inside its budget, and the deterministic fallback and the
// checkpoint commit keep the headroom they had before folding.
func werkCompactWatchdogTimeout() time.Duration {
	return werkSummarySpanBudget() + werkSummaryFoldBudget() + compactCommandTimeout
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
		key := summaryTargetKey{rec.Backend, summaryTierCeiling(rec.Tier)}
		spec, ok := snap.targets[key]
		if !ok {
			return res, errWerkSummaryUnavailable
		}
		c.r.bindActiveSummarySlot(&spec)
		state := ""
		if w.State != nil {
			state = w.State(rec.WSKey)
		}
		responseStart, inference := werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget
		foldCtx, cancel := context.WithTimeout(ctx, werkSummaryFoldBudget())
		defer cancel()
		result := runSummaryFold(foldCtx, summaryFold{
			Pool: w.Pool, Input: werkFoldInput(req, span, state, rec.WSKey),
			AttemptTimeout: responseStart + inference, Sleep: w.foldSleep(), LiveTokens: c.r.LiveTokens,
			Request: EphemeralRequest{
				Acquire: spec, ResponseSchema: w.Stage.Schema,
				ResponseStartTimeout: responseStart, InferenceTimeout: inference,
				Attribution: EphemeralAttribution{Tier: snap.tiers[key], Session: rec.ReplyID},
			},
			Log: func(step, class string) {
				fmt.Fprintf(c.r.opts.Log, "agent %s: werk compaction summary: %s: %s\n", rec.ReplyID, step, class)
			},
		})
		if !result.Accepted || result.Summary == nil {
			if result.HadRejection {
				res.Link.Omitted = span.FullRange()
				res.FallbackEvidence = res.Link.Omitted != nil
			}
			err := result.Err
			if err == nil {
				err = fmt.Errorf("pooled compaction summary: %s", result.Class)
			}
			return res, err
		}
		res.Prose = result.Summary.Prose
		res.Link.Pass = result.Pass
		return res, nil
	}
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
			records = wscompact.MaskRing(page.Records, r.LiveTokens)
		}
	}
	return wscompact.FlattenSpan(wscompact.FlattenInput{
		PriorCut: audit.window.Compaction, Audit: audit.window.Events, AuditOK: audit.ok,
		Ring: records, Secrets: []string{rec.WSKey}, Status: audit.tools.Status, Reason: audit.tools.Reason,
		StripMedia: true,
	})
}

// The journal is already selected and scrubbed. Keep its structured records
// and dialog grouping when no post-cut audit or ring records were available.
func werkFoldInput(req werk.CompactionSummaryRequest, span *wscompact.FlatSpan, state, secret string) summaryFoldInput {
	delta := span.FoldInput()
	if delta.Len() == 0 && req.Transcript != nil {
		delta = req.Transcript.FoldInput()
	}
	task := werkSummaryTask{
		Ticket:   summaryField(req.Ticket, secret),
		Phase:    summaryField(req.Phase, secret),
		Playbook: summaryField(req.Playbook, secret),
	}
	return newSummaryFoldInput(span, delta, req.PriorSummary, req.Hint, secret, summarySnapshotFields{
		Task: task, State: new(wscompact.MailProjection).Project(summaryField(state, secret)),
	})
}

type werkSummaryTask struct {
	Ticket   string `json:"ticket,omitempty"`
	Phase    string `json:"phase,omitempty"`
	Playbook string `json:"playbook,omitempty"`
}

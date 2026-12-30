package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const companionHandoffTriggerPath = "companion_handoff"

// CompanionFold owns one frozen companion handoff. Prepare it after stopping
// the predecessor's input and process, before releasing the caller's launch
// lock. Fold runs off the actor and outside that lock. A completed fold changes
// no conversation; only RecordCut acknowledges a published replacement.
type CompanionFold struct {
	r             *Runner
	rec           Record
	route         migrationSummaryRoute
	w             CompactionSummaryWiring
	ring          []wslive.RingRecord
	audit         compactionAuditCapture
	bound         rotationAuditBound
	drainTimedOut bool
	input         wscompact.CheckpointInput
	carry         []wslive.RingRecord
	control       *companionHandoffControl

	mu         sync.Mutex
	folded     bool
	recorded   bool
	checkpoint string
	result     summaryFoldResult
	err        error
	omitted    *wscompact.OmittedRange
}

// PrepareCompanionFold captures routing, prior prose, ring and audit evidence
// once with bounded tool and boundary reads, without inference or waking a
// parked predecessor. The full audit read belongs to Fold. The caller must keep
// the stopped predecessor quiescent until publication or abandonment. A nil
// fold means pooled summaries are disabled or unwired; CompanionHandoffCarry
// remains the synchronous path in that case.
func (r *Runner) PrepareCompanionFold(id string) (*CompanionFold, error) {
	rec, ok := r.recordOf(id)
	if !ok || rec.CompanionRole == "" {
		return nil, fmt.Errorf("%s is not a companion conversation", id)
	}
	w := r.compactionSummaryWiring()
	if w.Pool == nil {
		return nil, nil
	}
	f := &CompanionFold{r: r, w: w}
	var tools wscompact.ToolEvidenceSet
	captured := false
	if c := r.resident(id); c != nil {
		captured = c.do(func() {
			snapshot := cloneMigrationRecord(c.record())
			f.rec = snapshot
			f.route = c.migrationSummaryRoute(snapshot)
			if !f.route.Enabled {
				return
			}
			f.audit, f.drainTimedOut = c.captureRotationEvidence(id)
			tools = f.audit.tools
			f.ring = c.readRingRecords()
			f.bound = c.captureRotationBound(id)
		})
	}
	if !captured {
		f.rec = cloneMigrationRecord(rec)
		// A private, unstarted actor supplies the same route, policy and
		// account binding as a resident actor without unparking the source.
		c := &conv{r: r, rec: f.rec}
		f.route = c.migrationSummaryRoute(f.rec)
		if f.route.Enabled {
			ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
			f.audit = r.readCompactionAudit(ctx, id, compactionToolEvidenceLimits())
			tools = f.audit.tools
			cancel()
			if page, err := wslive.ReadRingPage(wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, id)), "", wslive.RingHistoryCap); err == nil {
				f.ring = page.Records
			}
			f.bound = c.captureRotationBound(id)
		}
	}
	if !f.route.Enabled {
		return nil, nil
	}
	// Keep the prior cut and mechanical checkpoint fixed while the source is
	// quiescent. This lookup must share the short capture budget: Begin still
	// holds the runner lifecycle and caller launch locks here.
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	prior := cloneLeadSummary(r.loadPriorCompactionSummary(ctx, id))
	cancel()
	f.input = companionHandoffInput(f.rec, f.ring, tools, prior, "", r.LiveTokens)
	f.carry = companionCarryHistory(f.ring, CompanionCarryEntries, CompanionCarryBytes)
	return f, nil
}

// Fold attempts the bounded pooled summary once. Repeated calls return the
// same result and independent carry slices. Caller cancellation is an error;
// the internal handoff deadline or any fold failure retains the byte-compatible
// mechanical checkpoint captured by PrepareCompanionFold.
func (f *CompanionFold) Fold(ctx context.Context) (checkpoint string, carry []wslive.RingRecord, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.folded {
		f.folded = true
		f.checkpoint, f.err = f.fold(ctx)
	}
	if f.err != nil {
		return "", nil, f.err
	}
	return f.checkpoint, slices.Clone(f.carry), nil
}

func (f *CompanionFold) fold(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if f.control != nil {
		if err := f.control.ctx.Err(); err != nil {
			return "", err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		stop := context.AfterFunc(f.control.ctx, cancel)
		defer stop()
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		f.log("outcome", "aborted")
		return "", err
	}
	foldCtx, cancel := context.WithTimeout(ctx, handoffSummaryWallClockBudget)
	defer cancel()
	// Only this off-actor phase may read the full audit window. Both the
	// caller/hold cancellation and total handoff budget cover that I/O.
	audit := f.audit
	if f.bound.known {
		readCtx, cancelRead := context.WithTimeout(foldCtx, compactionAuditReadTimeout)
		audit = f.r.compactionRotationAudit(readCtx, f.rec.ReplyID)
		cancelRead()
		if err := ctx.Err(); err != nil {
			f.log("outcome", "aborted")
			return "", err
		}
		audit = filterMigrationAudit(audit, f.bound)
		// A later cut can change CurrentWindow while the fold is queued. Its
		// events may be gone, but its cut must never replace the frozen link.
		if audit.window.Compaction == nil && f.audit.window.Compaction != nil && audit.ok {
			audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "audit-window-incomplete"
		}
		audit.window.Compaction = f.audit.window.Compaction
	}
	// If the boundary probe failed, retain only the already captured evidence
	// rather than allowing post-freeze activity into an unbounded-by-seq read.
	if f.drainTimedOut {
		audit.tools.Status, audit.tools.Reason = wscompact.EvidencePartial, "capture-drain-timeout"
	}
	span := flattenRotationAudit(audit, wscompact.MaskRing(f.ring, f.r.LiveTokens), f.rec.WSKey)
	prior := &wscompact.LeadSummary{Prose: slices.Clone(f.input.Prose)}
	in := externalRotationInput{rec: f.rec, span: span, priorSummary: prior, summary: prior}
	spec := f.route.Spec.acquireSpec()
	spec.SystemPrompt = wscompact.Scrub(wsredact.LiveLookup(f.r.LiveTokens).Mask(spec.SystemPrompt), f.rec.WSKey)
	f.result = runSummaryFold(foldCtx, summaryFold{
		Pool: f.w.Pool, Input: externalFoldInput(in), Resolved: prior,
		MaxPasses: handoffSummaryMaxPasses, Sleep: f.w.foldSleep(), LiveTokens: f.r.LiveTokens,
		Log: f.log,
		Request: EphemeralRequest{
			Acquire: spec, ResponseSchema: slices.Clone(f.route.Schema),
			ResponseStartTimeout: handoffSummaryResponseStartBudget,
			InferenceTimeout:     handoffSummaryInferenceBudget,
			Attribution:          EphemeralAttribution{Tier: f.route.Tier, Session: f.rec.ReplyID},
		},
	})
	if err := ctx.Err(); err != nil {
		f.log("outcome", "aborted")
		return "", err
	}
	if f.result.Accepted && f.result.Summary != nil {
		f.input.Prose = wscompact.WithCarryoverUnavailableNote(f.result.Summary.Prose,
			wscompact.HasCarryoverUnavailableNote(prior))
	} else if f.result.HadRejection {
		f.omitted = span.FullRange()
	}
	checkpoint := wscompact.BuildCheckpoint(f.input)
	if err := ctx.Err(); err != nil {
		f.log("outcome", "aborted")
		return "", err
	}
	return checkpoint, nil
}

func (f *CompanionFold) log(step, class string) {
	if log := f.r.opts.Log; log != nil {
		fmt.Fprintf(log, "agent %s: compaction summary %s: %s mode=%s trigger=%s trigger_path=%s\n",
			f.rec.ReplyID, step, class, wsconfig.CompactionModeWS, wslive.TriggerAuto, companionHandoffTriggerPath)
	}
}

// RecordCut records the completed handoff's audit cut and outcome once. Call
// only after publishing the replacement, while publication is still fenced
// against close/disable. An abandoned or canceled fold must never call it.
// An audit append failure is returned and may be retried without duplicating
// an already recorded cut.
func (f *CompanionFold) RecordCut() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.folded || f.err != nil || strings.TrimSpace(f.checkpoint) == "" {
		return errors.New("companion handoff fold has no publishable checkpoint")
	}
	if f.recorded {
		return nil
	}
	at := time.Now()
	if f.r.opts.Now != nil {
		at = f.r.opts.Now()
	}
	cut, err := wsaudit.NewEnvelope(f.rec.ReplyID, f.rec.Backend, at, wsaudit.KindCompaction)
	if err != nil {
		return fmt.Errorf("build companion handoff audit cut: %w", err)
	}
	cut.Subkind, cut.Out = wslive.TriggerAuto, f.checkpoint
	cut.Meta = map[string]any{
		"mode": wsconfig.CompactionModeWS, "trigger": wslive.TriggerAuto,
		"trigger_path": companionHandoffTriggerPath,
	}
	if meta, ok := wscompact.EncodeCompactionSummaryMeta(&wscompact.LeadSummary{Prose: f.input.Prose}); ok {
		cut.Meta[wsaudit.MetaCompactionSummary] = meta
	}
	prevCutID := ""
	if f.audit.window.Compaction != nil {
		prevCutID = f.audit.window.Compaction.ID
	}
	addCutLinkMeta(cut.Meta, prevCutID, f.result.Pass, f.omitted)
	if sink := f.r.opts.AuditSink; sink != nil {
		if err := sink.Append(context.Background(), cut); err != nil {
			return fmt.Errorf("record companion handoff audit cut: %w", err)
		}
	}
	f.recorded = true
	f.log("outcome", f.result.Outcome)
	return nil
}

package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Locked cutover orchestration ladder (decision 6684/6685/6730-6733 as
// narrowed by the Phase-1 spine).
//
// runCutoverLadder is called exactly once per StartDaemon, under
// dashboard.lock, after minor-floor admission (checkMinorFloorForIntent)
// has passed. It replaces the old inline stage/stop ordering in
// daemon_start.go. The spine, in order:
//
//  1. Resolve the trusted floor fence. A readable physical floor, a
//     corrupt floor with reconstruction evidence, or established legacy
//     absence decides the dynamic crossing (candidate > floor, gated by
//     the historical 0.56 minimum). A corrupt floor with evidence is
//     repaired only after OS zero-survivor proof, and the physical
//     floor is re-read before any intent marker is consulted. No proof
//     of a crossing, no force: an ordinary same-minor start never kills.
//  2. Resolve the intent marker. A committed marker (physical floor
//     reaches the marker floor) is pending recovery and is honored
//     only when the candidate does not cross further; an older
//     committed marker never skips a future crossing's preflight. A
//     marker above the committed floor is a pre-floor crash remnant —
//     cleared, never consent. A corrupt marker is preserved intact in
//     quarantine only after zero-survivor proof, before overwriting.
//  3. No-consent crossing: the strict read-only preflight is preserved
//     verbatim, plus a read-only process census so CLI ws-mcp survivors
//     invisible to the record inventory still refuse (with survivors in
//     the diagnostic). Nothing is ever killed without consent.
//  4. Consented crossing: bounded targeted stop first (never a
//     fabricated Ack), then Census verification; any survivors or stop
//     failure — including a writer race that reappears between attempts
//     — escalates to wsproctree.ForceStop under the same lock, bounded,
//     and staging is retried. Only verified zero survivors proceed.
//  5. Recoverable stage failure after retries (consented crossing):
//     persist a valid v1 intent (even empty) before the floor, commit
//     and verify the floor, quarantine only the offending artifacts
//     post-floor, rebuild the strict stage, persist the union of intent
//     IDs before any mutation, then normal settlement (in daemon_start).
//  6. Pending committed recovery: verify quiescence, stage, settle. On
//     failure it may remediate dead remnants after census zero proof —
//     still with no kill; live survivors refuse.
//
// All process access goes through the injected census/forceStop hooks.
// Production delegates to wsproctree.Census/ForceStop; tests inject
// synthetic backends. The ladder logs every quarantine batch path and
// attaches sub_reason/survivors/quarantine_path diagnostics to errors;
// the detached successor handoff (ensure.go) is unaffected.

const (
	// cutoverStageAttempts bounds stage retries on the consented path,
	// including retries after a writer race reintroduces work.
	cutoverStageAttempts = 3
	// cutoverForceStopTimeout bounds one wsproctree.ForceStop escalation.
	cutoverForceStopTimeout = 45 * time.Second
)

type cutoverLadderResult struct {
	staged         holderCutoverStage
	stagedOK       bool
	pending        bool
	agentIDs       []string
	floor          MinorVersion
	hasFloor       bool
	floorCommitted bool
	crossing       bool
}

type cutoverLadder struct {
	hooks          holderCutoverStartHooks
	dir            string
	candidate      string
	candidateMinor MinorVersion
	candidateOK    bool
	consent        bool
	belowFloor     bool
	logw           io.Writer
	progress       func(string)

	floor         MinorVersion
	hasFloor      bool
	diagFloor     string
	crossing      bool
	zeroProof     bool
	lastSurvivors []wsproctree.Survivor

	batch          *wsquarantine.Batch
	quarantinePath string
}

func runCutoverLadder(ctx context.Context, dir, candidateVersion string, consent, belowFloor bool, hooks holderCutoverStartHooks, logw io.Writer, reportProgress func(string)) (cutoverLadderResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	l := &cutoverLadder{
		hooks:      hooks,
		dir:        dir,
		candidate:  candidateVersion,
		consent:    consent,
		belowFloor: belowFloor,
		logw:       logw,
		progress:   reportProgress,
	}
	l.candidateMinor, l.candidateOK = parseMinorFromVersion(candidateVersion)

	floor, hasFloor, floorErr := hooks.readFloor(dir)
	l.floor, l.hasFloor = floor, hasFloor
	corrupt := floorErr != nil
	if corrupt {
		state := hooks.readFloorState(dir)
		eff, hasEff := state.EffectiveFloor()
		if !hasEff {
			cause := state.PhysicalError
			if cause == nil {
				cause = floorErr
			}
			return cutoverLadderResult{}, l.typed("cutover_records_unresolved", CutoverSubReasonFloorUnknown, cause)
		}
		l.diagFloor = eff.String()
		l.crossing = l.candidateOK && candidateCrosses(l.candidateMinor, eff, true)
		if err := l.repairCorruptFloor(ctx, state); err != nil {
			return cutoverLadderResult{}, err
		}
	} else {
		l.resolveCrossing()
	}

	var carryIDs []string
	intent, hasIntent, intentErr := hooks.readIntent(dir)
	if intentErr != nil {
		if !errors.Is(intentErr, errHolderCutoverIntentCorrupt) {
			return cutoverLadderResult{}, holderCutoverIntentReadError(intentErr)
		}
		if err := l.backupCorruptIntent(ctx); err != nil {
			return cutoverLadderResult{}, err
		}
		hasIntent = false
	}
	if hasIntent {
		intentFloor, ferr := intentFloorMinor(intent)
		if ferr != nil {
			if err := l.backupCorruptIntent(ctx); err != nil {
				return cutoverLadderResult{}, err
			}
		} else if !l.hasFloor || l.floor.Compare(intentFloor) < 0 {
			// Pre-floor crash remnant (including an older committed
			// floor below the marker): never consent, never honored.
			if err := hooks.clearIntent(dir); err != nil {
				return cutoverLadderResult{}, holderCutoverIntentReadError(err)
			}
			l.logf("dashboard: cutover: cleared pre-floor intent remnant below committed floor %s\n", l.diagFloorString())
		} else if !l.candidateOK || l.candidateMinor.Compare(intentFloor) < 0 {
			return cutoverLadderResult{}, holderCutoverPendingError(errors.New("candidate minor is below the pending cutover intent floor"))
		} else if l.crossing {
			// Older committed intent cannot skip this crossing's
			// preflight; carry its IDs into the crossing settlement.
			carryIDs = intent.AgentIDs
		} else {
			return l.pendingFlow(ctx, intent, intentFloor)
		}
	}

	if l.crossing {
		return l.crossingFlow(ctx, carryIDs)
	}
	return cutoverLadderResult{floor: l.floor, hasFloor: l.hasFloor}, nil
}

func (l *cutoverLadder) resolveCrossing() {
	if !l.candidateOK {
		return
	}
	if l.hasFloor {
		l.diagFloor = l.floor.String()
		l.crossing = candidateCrosses(l.candidateMinor, l.floor, true)
		return
	}
	// Absent floor: only established legacy state crosses; a fresh
	// install directory never triggers preflight, census or any kill.
	l.crossing = candidateCrosses(l.candidateMinor, MinorVersion{}, false) && establishedCutoverState(l.dir)
}

func (l *cutoverLadder) diagFloorString() string {
	if l.diagFloor != "" {
		return l.diagFloor
	}
	if l.hasFloor {
		return l.floor.String()
	}
	return "absent"
}

func (l *cutoverLadder) logf(format string, args ...any) {
	if l.logw != nil {
		fmt.Fprintf(l.logw, format, args...)
	}
}

func (l *cutoverLadder) report(stage string) {
	if l.progress != nil {
		l.progress(stage)
	}
}

func (l *cutoverLadder) typed(reason, subReason string, cause error) error {
	return newCutoverDiagnosticError(reason, subReason, cutoverSurvivors(l.lastSurvivors), l.quarantinePath, l.diagFloor, cause)
}

func (l *cutoverLadder) batchRef() *wsquarantine.Batch {
	if l.batch == nil {
		l.batch = newCutoverQuarantineBatch(l.dir, "cutover", nil)
	}
	return l.batch
}

// finishBatch closes the lazy batch and captures its path for logs and
// diagnostics. An untouched batch has no directory and no path.
func (l *cutoverLadder) finishBatch() string {
	if l.batch == nil {
		return ""
	}
	p := l.batch.Dir()
	_ = l.batch.Close()
	if p != "" {
		l.quarantinePath = p
		l.logf("dashboard: cutover quarantine quarantine_path=%s\n", p)
	}
	return p
}

func (l *cutoverLadder) census(ctx context.Context) ([]wsproctree.Survivor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return l.hooks.census(ctx, l.dir)
}

func (l *cutoverLadder) forceStop(ctx context.Context) ([]wsproctree.Survivor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	fctx, cancel := context.WithTimeout(ctx, cutoverForceStopTimeout)
	defer cancel()
	return l.hooks.forceStop(fctx, l.dir)
}

// requireZeroProof verifies OS zero survivors by census. Force-stop is
// permitted only when allowForce is true (a confirmed crossing with
// consent); otherwise survivors refuse without any signal.
func (l *cutoverLadder) requireZeroProof(ctx context.Context, allowForce bool) error {
	survivors, cerr := l.census(ctx)
	if cerr == nil && len(survivors) == 0 {
		l.zeroProof = true
		l.lastSurvivors = nil
		return nil
	}
	if len(survivors) > 0 && allowForce {
		fsurvivors, ferr := l.forceStop(ctx)
		if ferr == nil && len(fsurvivors) == 0 {
			l.zeroProof = true
			l.lastSurvivors = nil
			l.logf("dashboard: cutover: force-stop verified zero survivors\n")
			return nil
		}
		if len(fsurvivors) > 0 {
			survivors = fsurvivors
		}
		l.lastSurvivors = survivors
		cause := ferr
		if cause == nil {
			cause = cerr
		}
		if cause == nil {
			cause = errors.New("cutover survivors remain after force stop")
		}
		return l.typed("cutover_records_unresolved", CutoverSubReasonTerminationFailed, cause)
	}
	l.lastSurvivors = survivors
	if cerr != nil && len(survivors) == 0 {
		return l.typed("cutover_records_unresolved", CutoverSubReasonCensusIncomplete, cerr)
	}
	cause := cerr
	if cause == nil {
		cause = errors.New("cutover survivors remain")
	}
	return l.typed("cutover_records_unresolved", CutoverSubReasonSurvivorsPresent, cause)
}

// targetedStopAndZeroProof runs the bounded targeted stop, then verifies
// zero survivors by census; any failure or surviving process (including
// a writer race) escalates to ForceStop. No Ack is ever fabricated: the
// targeted stop retires only under its own proof rules, and force-stop
// is the census-verified termination path.
func (l *cutoverLadder) targetedStopAndZeroProof(ctx context.Context) error {
	sctx := withCutoverCandidateVersion(ctx, l.candidate)
	serr := l.hooks.stopPriorMinorHolders(sctx, l.dir)
	survivors, cerr := l.census(ctx)
	if serr == nil && cerr == nil && len(survivors) == 0 {
		l.zeroProof = true
		l.lastSurvivors = nil
		return nil
	}
	fsurvivors, ferr := l.forceStop(ctx)
	if ferr == nil && len(fsurvivors) == 0 {
		l.zeroProof = true
		l.lastSurvivors = nil
		l.logf("dashboard: cutover: targeted stop insufficient; force-stop verified zero survivors\n")
		return nil
	}
	if len(fsurvivors) > 0 {
		l.lastSurvivors = fsurvivors
	} else {
		l.lastSurvivors = survivors
	}
	cause := errors.Join(nonNilErrors(serr, cerr, ferr)...)
	if cause == nil {
		cause = errors.New("cutover survivors remain after targeted stop and force stop")
	}
	diag := l.typed("cutover_records_unresolved", CutoverSubReasonTerminationFailed, cause)
	return holderCutoverOptInError(diag)
}

func nonNilErrors(errs ...error) []error {
	var out []error
	for _, e := range errs {
		if e != nil {
			out = append(out, e)
		}
	}
	return out
}

func (l *cutoverLadder) repairCorruptFloor(ctx context.Context, state MinorFloorState) error {
	eff, _ := state.EffectiveFloor()
	// Zero proof first. On a confirmed crossing with consent the bounded
	// targeted stop runs before any force-stop escalation; a same-minor
	// or unconsented start only ever censuses read-only.
	if l.crossing && l.consent {
		if err := l.targetedStopAndZeroProof(ctx); err != nil {
			return err
		}
	} else if err := l.requireZeroProof(ctx, false); err != nil {
		return err
	}
	res, rerr := l.hooks.repairFloor(l.dir, MinorFloorRepairOptions{
		ZeroProofVerified: true,
		CandidateVersion:  l.candidate,
	})
	if rerr != nil {
		return l.typed("cutover_records_unresolved", CutoverSubReasonFloorRecoveryRequired, rerr)
	}
	if res.BatchDir != "" {
		l.quarantinePath = res.BatchDir
		l.logf("dashboard: cutover: minor floor repaired quarantine_path=%s floor=%s\n", res.BatchDir, eff.String())
	}
	// Re-check the physical floor before using any marker: repair must
	// have replaced the corrupt bytes with the trusted effective value.
	floor, hasFloor, err := l.hooks.readFloor(l.dir)
	if err != nil {
		return l.typed("cutover_records_unresolved", CutoverSubReasonFloorRecoveryRequired, err)
	}
	l.floor, l.hasFloor = floor, hasFloor
	l.diagFloor = eff.String()
	if hasFloor {
		l.crossing = l.candidateOK && candidateCrosses(l.candidateMinor, floor, true)
	}
	return nil
}

// backupCorruptIntent preserves a corrupt marker intact in quarantine.
// It runs only after OS zero-survivor proof (force-stop only on a
// confirmed crossing with consent), so the move never races a live
// predecessor and never destroys the only evidence. The marker's
// claimed floor is never treated as consent.
func (l *cutoverLadder) backupCorruptIntent(ctx context.Context) error {
	allowForce := l.crossing && l.consent
	if err := l.requireZeroProof(ctx, allowForce); err != nil {
		return withCutoverDiagnostic(err, CutoverSubReasonIntentCorrupt, cutoverSurvivors(l.lastSurvivors), l.quarantinePath, l.diagFloor)
	}
	batch := l.batchRef()
	path := filepath.Join(l.dir, holderCutoverIntentFile)
	if _, err := batch.AddFile(path, map[string]string{"source": "cutover-intent", "reason": "corrupt"}); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return l.typed("cutover_records_unresolved", CutoverSubReasonIntentCorrupt, err)
	}
	l.finishBatch()
	l.logf("dashboard: cutover: corrupt intent preserved quarantine_path=%s\n", l.quarantinePath)
	return nil
}

// remediate runs the post-floor quarantine remediators under the
// caller's dashboard.lock. Each helper plans only its offending
// artifacts; healthy state is untouched and reruns converge.
func (l *cutoverLadder) remediate(ctx context.Context) error {
	batch := l.batchRef()
	var errs []error
	if err := l.hooks.quarantineRecords(ctx, l.dir, batch); err != nil {
		errs = append(errs, err)
	}
	if err := l.hooks.quarantineHolders(ctx, l.dir, batch); err != nil {
		errs = append(errs, err)
	}
	if err := l.hooks.quarantineHosted(ctx, l.dir, batch); err != nil {
		errs = append(errs, err)
	}
	l.finishBatch()
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (l *cutoverLadder) commitFloor() error {
	if err := l.hooks.updateFloor(l.dir, l.candidate, l.floor, l.hasFloor, l.belowFloor); err != nil {
		return err
	}
	if err := verifyDurableMinorFloor(l.hooks.readFloor, l.dir, l.candidate); err != nil {
		return err
	}
	if l.candidateOK {
		l.floor, l.hasFloor = l.candidateMinor, true
		l.diagFloor = l.candidateMinor.String()
	}
	return nil
}

func (l *cutoverLadder) pendingFlow(ctx context.Context, intent holderCutoverIntent, intentFloor MinorVersion) (cutoverLadderResult, error) {
	l.report(successorStageCutover)
	verr := l.hooks.verifyQuiescent(ctx, l.dir)
	var stage holderCutoverStage
	var serr error
	if verr == nil {
		stage, serr = l.hooks.stage(ctx, l.dir)
	}
	if verr != nil || serr != nil {
		cause := verr
		if cause == nil {
			cause = serr
		}
		// Dead remnants may be remediated with no kill after census
		// zero proof; live survivors refuse pending recovery.
		if err := l.requireZeroProof(ctx, false); err != nil {
			return cutoverLadderResult{}, holderCutoverPendingError(err)
		}
		if err := l.remediate(ctx); err != nil {
			diag := withCutoverDiagnostic(err, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
			return cutoverLadderResult{}, holderCutoverPendingError(diag)
		}
		if verr2 := l.hooks.verifyQuiescent(ctx, l.dir); verr2 != nil {
			diag := withCutoverDiagnostic(verr2, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
			return cutoverLadderResult{}, holderCutoverPendingError(diag)
		}
		var rerr error
		stage, rerr = l.hooks.stage(ctx, l.dir)
		if rerr != nil {
			diag := withCutoverDiagnostic(rerr, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
			return cutoverLadderResult{}, holderCutoverPendingError(diag)
		}
		union, uerr := unionCutoverAgentIDs(intent.AgentIDs, stage.agentIDs())
		if uerr != nil {
			return cutoverLadderResult{}, holderCutoverPendingError(uerr)
		}
		// Persist union IDs before any settlement mutation.
		if err := l.hooks.writeIntent(l.dir, holderCutoverIntent{
			SchemaVersion: holderCutoverIntentSchemaVersion,
			Floor:         intentFloor.String(),
			AgentIDs:      union,
		}); err != nil {
			return cutoverLadderResult{}, holderCutoverPendingError(err)
		}
		return cutoverLadderResult{
			staged: stage, stagedOK: true, pending: true, agentIDs: union,
			floor: l.floor, hasFloor: l.hasFloor,
		}, nil
	}
	union, uerr := unionCutoverAgentIDs(intent.AgentIDs, stage.agentIDs())
	if uerr != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(uerr)
	}
	return cutoverLadderResult{
		staged: stage, stagedOK: true, pending: true, agentIDs: union,
		floor: l.floor, hasFloor: l.hasFloor,
	}, nil
}

func (l *cutoverLadder) crossingFlow(ctx context.Context, carryIDs []string) (cutoverLadderResult, error) {
	l.report(successorStageCutover)
	if !l.consent {
		return l.crossingNoConsent(ctx, carryIDs)
	}
	return l.crossingConsented(ctx, carryIDs)
}

func (l *cutoverLadder) crossingNoConsent(ctx context.Context, carryIDs []string) (cutoverLadderResult, error) {
	perr := l.hooks.preflight(ctx, l.dir)
	survivors, cerr := l.census(ctx)
	if perr != nil {
		l.lastSurvivors = survivors
		guided := holderCutoverLockedRecheckError(perr)
		if len(survivors) > 0 || cerr != nil {
			sub := ""
			if cerr != nil && len(survivors) == 0 {
				sub = CutoverSubReasonCensusIncomplete
			}
			guided = withCutoverDiagnostic(guided, sub, cutoverSurvivors(survivors), "", l.diagFloor)
		}
		return cutoverLadderResult{}, guided
	}
	if cerr != nil && len(survivors) == 0 {
		return cutoverLadderResult{}, l.typed("cutover_records_unresolved", CutoverSubReasonCensusIncomplete, cerr)
	}
	if len(survivors) > 0 {
		// CLI / stdio ws-mcp survivors the record preflight cannot see:
		// refuse in the consent-requesting class, never kill.
		l.lastSurvivors = survivors
		cause := fmt.Errorf("cutover census reports surviving processes: %w", ErrCutoverHoldersActive)
		diag := l.typed("cutover_holders_active", CutoverSubReasonSurvivorsPresent, cause)
		return cutoverLadderResult{}, holderCutoverLockedRecheckError(diag)
	}
	if carryIDs != nil {
		stage, serr := l.hooks.stage(ctx, l.dir)
		if serr != nil {
			return cutoverLadderResult{}, holderCutoverLockedRecheckError(serr)
		}
		union, uerr := unionCutoverAgentIDs(carryIDs, stage.agentIDs())
		if uerr != nil {
			return cutoverLadderResult{}, holderCutoverLockedRecheckError(uerr)
		}
		if err := l.hooks.writeIntent(l.dir, holderCutoverIntent{
			SchemaVersion: holderCutoverIntentSchemaVersion,
			Floor:         l.candidateMinor.String(),
			AgentIDs:      union,
		}); err != nil {
			return cutoverLadderResult{}, holderCutoverLockedRecheckError(err)
		}
		return cutoverLadderResult{
			staged: stage, stagedOK: true, pending: true, agentIDs: union,
			floor: l.floor, hasFloor: l.hasFloor, crossing: true,
		}, nil
	}
	return cutoverLadderResult{floor: l.floor, hasFloor: l.hasFloor, crossing: true}, nil
}

func (l *cutoverLadder) crossingConsented(ctx context.Context, carryIDs []string) (cutoverLadderResult, error) {
	var stage holderCutoverStage
	var stageErr error
	for attempt := 0; attempt < cutoverStageAttempts; attempt++ {
		if err := l.targetedStopAndZeroProof(ctx); err != nil {
			return cutoverLadderResult{}, err
		}
		s, err := l.hooks.stage(ctx, l.dir)
		if err == nil {
			stage, stageErr = s, nil
			break
		}
		stageErr = err
		// Writer-race retry: the next attempt re-runs the targeted stop
		// and census zero proof before staging again.
	}
	if stageErr == nil {
		union := stage.agentIDs()
		if carryIDs != nil {
			u, uerr := unionCutoverAgentIDs(carryIDs, union)
			if uerr != nil {
				return cutoverLadderResult{}, holderCutoverOptInError(uerr)
			}
			union = u
		}
		pending := stage.hasWork() || carryIDs != nil || len(union) > 0
		if pending {
			it := holderCutoverIntentFromStage(l.candidate, stage)
			it.AgentIDs = union
			if err := l.hooks.writeIntent(l.dir, it); err != nil {
				return cutoverLadderResult{}, holderCutoverOptInError(err)
			}
		}
		return cutoverLadderResult{
			staged: stage, stagedOK: true, pending: pending, agentIDs: union,
			floor: l.floor, hasFloor: l.hasFloor, crossing: true,
		}, nil
	}

	// Recoverable stage failure after retries: zero proof first, then a
	// valid v1 intent (even empty) before the floor commit.
	if err := l.requireZeroProof(ctx, true); err != nil {
		return cutoverLadderResult{}, holderCutoverOptInError(err)
	}
	initial := carryIDs
	if err := l.hooks.writeIntent(l.dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         l.candidateMinor.String(),
		AgentIDs:      initial,
	}); err != nil {
		return cutoverLadderResult{}, holderCutoverOptInError(err)
	}
	if err := l.commitFloor(); err != nil {
		diag := withCutoverDiagnostic(err, CutoverSubReasonStageFailed, cutoverSurvivors(l.lastSurvivors), l.quarantinePath, l.diagFloor)
		return cutoverLadderResult{}, holderCutoverOptInError(diag)
	}
	// Floor committed and verified: quarantine offending artifacts only.
	if err := l.remediate(ctx); err != nil {
		diag := withCutoverDiagnostic(err, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
		return cutoverLadderResult{}, holderCutoverPendingError(diag)
	}
	restage, rerr := l.hooks.stage(ctx, l.dir)
	if rerr != nil {
		diag := withCutoverDiagnostic(rerr, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
		return cutoverLadderResult{}, holderCutoverPendingError(diag)
	}
	union, uerr := unionCutoverAgentIDs(initial, restage.agentIDs())
	if uerr != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(uerr)
	}
	// Persist union intent IDs before settlement mutations.
	if err := l.hooks.writeIntent(l.dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         l.candidateMinor.String(),
		AgentIDs:      union,
	}); err != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(err)
	}
	return cutoverLadderResult{
		staged: restage, stagedOK: true, pending: true, agentIDs: union,
		floor: l.floor, hasFloor: l.hasFloor, floorCommitted: true, crossing: true,
	}, nil
}

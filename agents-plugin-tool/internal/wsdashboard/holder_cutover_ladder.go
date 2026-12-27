package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
//     corrupt floor with reconstruction evidence, or legacy absence
//     decides the strict crossing (candidate > floor, gated by the
//     historical cutover minimum; an absent floor always strictly
//     crosses, like the old first-crossing predicate). Destructive
//     permission is narrower: a known floor crosses destructively,
//     an absent floor only for established legacy state with no
//     known endpoint at or above the candidate (see
//     absentFloorDestructiveCrossing, shared with
//     InspectCutoverAdmission). A corrupt floor with evidence is
//     repaired only after OS zero-survivor proof, and the physical
//     floor is re-read before any intent marker is consulted. No
//     destructive permission, no force: an ordinary same-minor or
//     fresh-install start never kills.
//  2. Resolve the intent marker. A committed marker (physical floor
//     reaches the marker floor) is pending recovery and is honored
//     only when the candidate does not cross further; an older
//     committed marker never skips a future crossing's preflight. A
//     marker above the committed floor is a pre-floor crash remnant —
//     never consent; its IDs are carried into the forward crossing
//     (and the marker file kept) instead of being discarded, so a
//     failed or crashed forward crossing cannot lose the prior
//     committed settlement set. A corrupt marker after a committed
//     floor is preserved until a read-only restage verifies recovery
//     (see corruptIntentRecoveryFlow); elsewhere it is preserved
//     intact in quarantine only after zero-survivor proof, before
//     overwriting.
//  3. No-consent (or non-destructive) crossing: the strict read-only
//     preflight always runs. Unless the floorless cache is proven
//     pristine, a read-only process census also catches CLI ws-mcp
//     survivors invisible to the record inventory.
//     Nothing is ever killed without consent and destructive
//     permission.
//  4. Consented destructive crossing: bounded targeted stop first
//     (never a fabricated Ack), then Census verification and Go
//     quiescence verification; any survivors or stop failure —
//     including a writer race that reappears between attempts —
//     escalates to wsproctree.ForceStop under the same lock, bounded,
//     and staging is retried. A static verify/stage failure with a
//     zero census does not re-spend the targeted stop: it goes
//     straight to remediation. Only verified zero survivors and Go
//     quiescence proceed.
//  5. Recoverable stage/quiescence failure (consented crossing):
//     persist a valid v1 intent (even empty) before the floor, commit
//     and verify the floor, quarantine only the offending artifacts
//     post-floor, re-verify Go quiescence, rebuild the strict stage,
//     persist the union of intent IDs before any mutation, then
//     normal settlement (in daemon_start). Each quarantine phase uses
//     a fresh batch; a closed batch is never reused.
//  6. Pending committed recovery: verify quiescence, stage, settle.
//     On failure it may remediate dead remnants after census zero
//     proof — still with no kill; live survivors refuse. A changed
//     union of intent IDs is persisted before settlement mutations.
//
// All process access goes through the injected census/forceStop hooks.
// Production uses wsproctree with ScopeCacheIsolated; tests inject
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
	// quarantinePath is the last non-empty quarantine batch directory
	// produced by this ladder run (corrupt-intent backup, floor
	// repair, or remediation), for successful-start diagnostics.
	quarantinePath string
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

	floor     MinorVersion
	hasFloor  bool
	diagFloor string
	// crossing is the strict preflight crossing (absent floor always
	// crosses); destructiveCrossing is the narrower stop permission.
	crossing            bool
	destructiveCrossing bool
	mayBePristine       bool
	lastSurvivors       []wsproctree.Survivor

	batch          *wsquarantine.Batch
	quarantinePath string
}

func runCutoverLadder(ctx context.Context, dir, candidateVersion string, consent, belowFloor bool, hooks holderCutoverStartHooks, logw io.Writer, reportProgress func(string)) (res cutoverLadderResult, err error) {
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
	// Close any still-open batch at ladder exit and snapshot its path
	// into the result, so a successful start can report
	// quarantine_path and an error-after-backup keeps the path-backed
	// diagnostic built from typed errors. Each phase closes (and
	// nils) its own batch, so this only fires for an untouched lazy
	// batch or a phase that returned early.
	defer func() {
		l.finishBatch()
		if res.quarantinePath == "" {
			res.quarantinePath = l.quarantinePath
		}
	}()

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
		l.destructiveCrossing = l.crossing
		if err := l.repairCorruptFloor(ctx, state); err != nil {
			return cutoverLadderResult{}, err
		}
	} else {
		l.resolveCrossing()
	}

	var carryIDs []string
	intent, hasIntent, intentErr := hooks.readIntent(dir)
	// Remember even a pre-floor intent that is cleared or quarantined
	// below. Its removal cannot turn recovery into a fresh install.
	l.mayBePristine = !corrupt && !hasFloor && !hasIntent && intentErr == nil && !l.destructiveCrossing
	if intentErr != nil {
		if !errors.Is(intentErr, errHolderCutoverIntentCorrupt) {
			return cutoverLadderResult{}, holderCutoverIntentReadError(intentErr)
		}
		if l.committedFloorRecovery() {
			// Corrupt marker after a committed floor: the marker may
			// be the only evidence of pending settlement, so verify
			// recovery by read-only restage before discarding it.
			return l.corruptIntentRecoveryFlow(ctx, nil)
		}
		if err := l.backupCorruptIntent(ctx); err != nil {
			return cutoverLadderResult{}, err
		}
		hasIntent = false
	}
	if hasIntent {
		intentFloor, ferr := intentFloorMinor(intent)
		if ferr != nil {
			if l.committedFloorRecovery() {
				return l.corruptIntentRecoveryFlow(ctx, intent.AgentIDs)
			}
			if err := l.backupCorruptIntent(ctx); err != nil {
				return cutoverLadderResult{}, err
			}
		} else if !l.hasFloor || l.floor.Compare(intentFloor) < 0 {
			// Pre-floor crash remnant: never consent, never honored
			// as pending recovery. When this candidate can carry
			// the remnant forward (candidate reaches the marker
			// floor, so this is a forward crossing), keep the
			// marker file and carry its IDs: a forward crossing
			// that fails or crashes before its floor commit then
			// preserves the prior committed settlement set instead
			// of discarding it with the remnant. The crossing
			// writes a superset intent before its floor commit.
			if len(intent.AgentIDs) > 0 && l.candidateOK && l.candidateMinor.Compare(intentFloor) >= 0 {
				carryIDs = intent.AgentIDs
				l.logf("dashboard: cutover: carried pre-floor intent ids into forward crossing below committed floor %s\n", l.diagFloorString())
			} else if err := hooks.clearIntent(dir); err != nil {
				return cutoverLadderResult{}, holderCutoverIntentReadError(err)
			} else {
				l.logf("dashboard: cutover: cleared pre-floor intent remnant below committed floor %s\n", l.diagFloorString())
			}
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
		l.destructiveCrossing = l.crossing
		return
	}
	// Absent floor: the strict preflight always crosses (legacy
	// records are never skipped on absence), but destructive
	// permission additionally requires established legacy state and
	// no known endpoint at or above the candidate. A fresh install
	// therefore preflights read-only and never forces workers.
	l.crossing = candidateCrosses(l.candidateMinor, MinorVersion{}, false)
	l.destructiveCrossing = l.crossing && absentFloorDestructiveCrossing(l.dir, l.candidateMinor)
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

// finishBatch closes the lazy batch, drops the reference so no later
// phase can reuse a closed batch (ErrClosed), and captures its path
// for logs and diagnostics. An untouched batch has no directory and
// no path; the previously captured path is preserved across an
// untouched follow-up batch. The next batchRef call lazily creates a
// fresh batch for the next phase.
func (l *cutoverLadder) finishBatch() string {
	if l.batch == nil {
		return ""
	}
	p := l.batch.Dir()
	_ = l.batch.Close()
	l.batch = nil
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
	return l.hooks.census(withCutoverLadderAudit(ctx, cutoverAuditAction, l.logw), l.dir)
}

func (l *cutoverLadder) forceStop(ctx context.Context) ([]wsproctree.Survivor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	fctx, cancel := context.WithTimeout(ctx, cutoverForceStopTimeout)
	defer cancel()
	return l.hooks.forceStop(withCutoverLadderAudit(fctx, cutoverAuditAction, l.logw), l.dir)
}

// requireZeroProof verifies OS zero survivors by census. Force-stop is
// permitted only when allowForce is true (a confirmed crossing with
// consent); otherwise survivors refuse without any signal.
func (l *cutoverLadder) requireZeroProof(ctx context.Context, allowForce bool) error {
	survivors, cerr := l.census(ctx)
	if cerr == nil && len(survivors) == 0 {
		l.lastSurvivors = nil
		return nil
	}
	if len(survivors) > 0 && allowForce {
		fsurvivors, ferr := l.forceStop(ctx)
		if ferr == nil && len(fsurvivors) == 0 {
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
	sctx := withCutoverLadderAudit(withCutoverCandidateVersion(ctx, l.candidate), cutoverAuditAction, l.logw)
	serr := l.hooks.stopPriorMinorHolders(sctx, l.dir)
	survivors, cerr := l.census(ctx)
	if serr == nil && cerr == nil && len(survivors) == 0 {
		l.lastSurvivors = nil
		return nil
	}
	fsurvivors, ferr := l.forceStop(ctx)
	if ferr == nil && len(fsurvivors) == 0 {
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
	if l.destructiveCrossing && l.consent {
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
		l.destructiveCrossing = l.crossing
	}
	return nil
}

// backupCorruptIntent preserves a corrupt marker intact in quarantine.
// It runs only after OS zero-survivor proof (force-stop only on a
// confirmed crossing with consent), so the move never races a live
// predecessor and never destroys the only evidence. The marker's
// claimed floor is never treated as consent.
func (l *cutoverLadder) backupCorruptIntent(ctx context.Context) error {
	allowForce := l.destructiveCrossing && l.consent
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

// committedFloorRecovery reports whether a corrupt intent marker may
// be the remnant of a committed pending recovery: a physical floor
// exists at or above the candidate (so the candidate does not cross
// further) and the candidate itself reaches the historical cutover
// minimum (mirrors the committed-intent floor bound). On such a
// start the corrupt marker is not discarded until read-only restage
// verifies recovery (corruptIntentRecoveryFlow).
func (l *cutoverLadder) committedFloorRecovery() bool {
	return l.candidateOK && l.hasFloor && !l.crossing &&
		l.candidateMinor.Compare(holderCutoverFloor) >= 0 &&
		l.floor.Compare(l.candidateMinor) >= 0
}

// corruptIntentRecoveryFlow handles a corrupt intent marker after a
// committed floor with possible dead remnants. It first verifies
// recovery read-only (Go quiescence + stage, remediating dead
// remnants after census zero proof with no kill, then re-verifying
// quiescence and re-staging). Only after that verified restage does
// it discard the corrupt marker into quarantine and persist a fresh
// valid intent carrying the recomputed union (plus any readable
// original IDs), so settlement in daemon_start can proceed. On any
// failure the corrupt marker stays in place for the next attempt.
func (l *cutoverLadder) corruptIntentRecoveryFlow(ctx context.Context, originalIDs []string) (cutoverLadderResult, error) {
	l.report(successorStageCutover)
	verr := l.hooks.verifyQuiescent(ctx, l.dir)
	var stage holderCutoverStage
	var serr error
	if verr == nil {
		stage, serr = l.hooks.stage(ctx, l.dir)
	}
	if verr != nil || serr != nil {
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
	}
	// Verified restage: compute the union before discarding anything,
	// then it is safe to discard the corrupt marker.
	union, uerr := unionCutoverAgentIDs(originalIDs, stage.agentIDs())
	if uerr != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(uerr)
	}
	if err := l.backupCorruptIntent(ctx); err != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(err)
	}
	if err := l.hooks.writeIntent(l.dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         l.floor.String(),
		AgentIDs:      union,
	}); err != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(err)
	}
	return cutoverLadderResult{
		staged: stage, stagedOK: true, pending: true, agentIDs: union,
		floor: l.floor, hasFloor: l.hasFloor,
	}, nil
}

// persistChangedUnion writes the pending intent union only when it
// differs from the IDs already persisted, before any settlement
// mutation in daemon_start. An unchanged union leaves the existing
// committed marker byte-for-byte intact (still pending until
// settlement clears it).
func (l *cutoverLadder) persistChangedUnion(original []string, floor MinorVersion, union []string) error {
	if slices.Equal(original, union) {
		return nil
	}
	return l.hooks.writeIntent(l.dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         floor.String(),
		AgentIDs:      union,
	})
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
		// Persist a changed union before any settlement mutation; an
		// unchanged union keeps the committed marker as-is.
		if err := l.persistChangedUnion(intent.AgentIDs, intentFloor, union); err != nil {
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
	// Persist a changed union before any settlement mutation in
	// daemon_start, so a crash during settlement cannot lose IDs
	// that only this restage recomputed. The marker itself is kept
	// (pending) until settlement completes and clears it there.
	if err := l.persistChangedUnion(intent.AgentIDs, intentFloor, union); err != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(err)
	}
	return cutoverLadderResult{
		staged: stage, stagedOK: true, pending: true, agentIDs: union,
		floor: l.floor, hasFloor: l.hasFloor,
	}, nil
}

func (l *cutoverLadder) crossingFlow(ctx context.Context, carryIDs []string) (cutoverLadderResult, error) {
	l.report(successorStageCutover)
	if !l.consent || !l.destructiveCrossing {
		// Strict read-only preflight only: without consent nothing
		// is stopped, and without destructive permission (absent
		// floor without established state, or vetoed by a
		// same/higher endpoint) a fresh or same-minor start never
		// forces unrelated workers even when consent was given.
		return l.crossingNoConsent(ctx, carryIDs)
	}
	return l.crossingConsented(ctx, carryIDs)
}

// pristineCutoverDir accepts only the staging directories, locks and logs
// that can exist before a first startup. Any other entry (including a DB
// sidecar, legacy tree or floor witness) or incomplete read requires census.
// This is deliberately stricter than absence of destructive permission,
// which can also mean an established cache with a same-minor endpoint.
func pristineCutoverDir(dir string) bool {
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	// More than the complete allowlist. Never enumerate history.
	const limit = 24
	entries, err := d.ReadDir(limit)
	if (err != nil && err != io.EOF) || len(entries) == limit {
		return false
	}
	for _, entry := range entries {
		switch entry.Name() {
		case stagedBinDir, "launcher":
			if !entry.IsDir() {
				return false
			}
		case "companion":
			// The ephemeral pool creates companion/scratch before StartDaemon.
			if !entry.IsDir() || !emptyCompanionScratch(filepath.Join(dir, entry.Name())) {
				return false
			}
		case lockFileName, "launcher-start.lock", "dashboard.log", "dashboard.stderr.log", "dashboard.crash.log",
			"dashboard.log.1", "dashboard.stderr.log.1", "dashboard.crash.log.1",
			wsproctree.CutoverAuditLogFileName, wsproctree.CutoverAuditLogRotatedName:
			if !entry.Type().IsRegular() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func emptyCompanionScratch(dir string) bool {
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	entries, err := d.ReadDir(2)
	if err != nil || len(entries) != 1 || entries[0].Name() != "scratch" || !entries[0].IsDir() {
		return false
	}
	scratch, err := os.Open(filepath.Join(dir, "scratch"))
	if err != nil {
		return false
	}
	defer scratch.Close()
	_, err = scratch.Readdirnames(1)
	return err == io.EOF
}

func (l *cutoverLadder) crossingNoConsent(ctx context.Context, carryIDs []string) (cutoverLadderResult, error) {
	perr := l.hooks.preflight(ctx, l.dir)
	if perr == nil && l.mayBePristine && pristineCutoverDir(l.dir) {
		// On the real default root the census also counts processes with
		// no cache-root marker, and none of those can belong to a cache
		// that has never had a predecessor.
		return cutoverLadderResult{crossing: true}, nil
	}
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
		// Go quiescence verification post-stop: the stage plans only
		// legacy/records/hosted, so a malformed or dead-pending Go
		// holder that the targeted stop could not retire (and that
		// ForceStop cannot see as a survivor) must fail here and go
		// through post-floor holder quarantine, never silently stage.
		if verr := l.hooks.verifyQuiescent(ctx, l.dir); verr != nil {
			stageErr = verr
		} else if s, err := l.hooks.stage(ctx, l.dir); err != nil {
			stageErr = err
		} else {
			stage, stageErr = s, nil
			break
		}
		// Classify the failure before spending another targeted
		// stop. A writer race that reintroduces survivors during
		// staging is proven by a fresh census: retry (the next
		// attempt re-runs targeted stop + zero proof before any
		// mutation). A static failure (corrupt/dead record) with a
		// verified zero census will not change under a repeated
		// targeted stop, so break straight to remediation instead
		// of repeatedly spending a bounded stop on it.
		survivors, cerr := l.census(ctx)
		if cerr == nil && len(survivors) == 0 {
			l.lastSurvivors = nil
			break
		}
		l.lastSurvivors = survivors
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

	// Recoverable stage/quiescence failure: zero proof first, then a
	// valid v1 intent (even empty) before the floor commit. The fresh
	// census inside requireZeroProof also catches a writer race that
	// reappeared after the last attempt, before any mutation.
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
	// Floor committed and verified: quarantine offending artifacts only
	// (including dead Go holder remnants). Then re-prove zero
	// survivors (a race may have reappeared during remediation) and
	// re-verify Go quiescence before re-staging for settlement.
	if err := l.remediate(ctx); err != nil {
		diag := withCutoverDiagnostic(err, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
		return cutoverLadderResult{}, holderCutoverPendingError(diag)
	}
	if err := l.requireZeroProof(ctx, true); err != nil {
		return cutoverLadderResult{}, holderCutoverPendingError(err)
	}
	if verr := l.hooks.verifyQuiescent(ctx, l.dir); verr != nil {
		diag := withCutoverDiagnostic(verr, CutoverSubReasonStageFailed, nil, l.quarantinePath, l.diagFloor)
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

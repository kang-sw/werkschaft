package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
)

// holderCutoverFloor is the first minor that requires the read-only holder
// cutover census before the durable floor advances.
var holderCutoverFloor = MinorVersion{Major: 0, Minor: 56}

// holderCutoverStartHooks are package-local deterministic seams for startup
// tests. Production always uses defaultHolderCutoverStartHooks; no global
// state is mutated.
type holderCutoverStartHooks struct {
	preflight func(context.Context, string) error
	// stopPriorMinorHolders is the opt-in (--cutover-stop-holders) stop routine
	// run under dashboard.lock before the post-stop re-preflight. Production
	// uses stopPriorMinorHolders (holder_cutover_stop.go), which never issues
	// Ack and retires a holder only after observed original-consumer Ack,
	// except a holder retired under validated dead-owner proof with an
	// exclusively exited, fully detached inventory.
	stopPriorMinorHolders func(context.Context, string) error
	updateFloor           func(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool) error
	readFloor             func(dir string) (MinorVersion, bool, error)
	// stage builds the consented read-only cutover plan (records + hosted
	// exec) after the opt-in stop on a fresh crossing, and recomputes it
	// on a pending-floor restart. It performs no persistent writes.
	stage func(context.Context, string) (holderCutoverStage, error)
	// verifyQuiescent is the read-only post-stop quiescence proof. On a
	// pending-floor restart it runs before recomputation so live or new
	// holder work is refused, never misclassified as dead candidates. On
	// a fresh opt-in crossing the production stop already quiesces.
	verifyQuiescent func(context.Context, string) error
	// reconcileRegistrations applies staged registration-only repairs;
	// invoked only after the verified floor commit.
	reconcileRegistrations func(dir string, plan holderRecordPlan, logw io.Writer) error
	// reconcileHosted settles staged hosted-exec running rows; invoked
	// only after the verified floor commit.
	reconcileHosted func(context.Context, execjob.HostedCutoverPlan, io.Writer) error
	// writeIntent/readIntent/clearIntent own the bounded pending-recovery
	// marker beside the minor floor (see holder_cutover_recovery.go).
	writeIntent func(dir string, intent holderCutoverIntent) error
	readIntent  func(dir string) (holderCutoverIntent, bool, error)
	clearIntent func(dir string) error
	// afterStartupResources is an optional package-local seam invoked once the
	// pre-publish resources (companion messenger ring, plan usage, foreign
	// schedule) are open, before archive-layout restoration can fail.
	afterStartupResources func(*Daemon)
}

func defaultHolderCutoverStartHooks() holderCutoverStartHooks {
	return holderCutoverStartHooks{
		preflight:              preflightHolderCutover,
		stopPriorMinorHolders:  stopPriorMinorHolders,
		updateFloor:            updateMinorFloor,
		readFloor:              ReadMinorFloor,
		stage:                  stageHolderCutover,
		verifyQuiescent:        holderhub.VerifyCutoverQuiescent,
		reconcileRegistrations: reconcileHolderCutoverRegistrations,
		reconcileHosted:        reconcileHolderCutoverHosted,
		writeIntent:            writeHolderCutoverIntent,
		readIntent:             readHolderCutoverIntent,
		clearIntent:            clearHolderCutoverIntent,
	}
}

func (h holderCutoverStartHooks) normalize() holderCutoverStartHooks {
	def := defaultHolderCutoverStartHooks()
	if h.preflight == nil {
		h.preflight = def.preflight
	}
	if h.stopPriorMinorHolders == nil {
		h.stopPriorMinorHolders = def.stopPriorMinorHolders
	}
	if h.updateFloor == nil {
		h.updateFloor = def.updateFloor
	}
	if h.readFloor == nil {
		h.readFloor = def.readFloor
	}
	if h.stage == nil {
		h.stage = def.stage
	}
	if h.verifyQuiescent == nil {
		h.verifyQuiescent = def.verifyQuiescent
	}
	if h.reconcileRegistrations == nil {
		h.reconcileRegistrations = def.reconcileRegistrations
	}
	if h.reconcileHosted == nil {
		h.reconcileHosted = def.reconcileHosted
	}
	if h.writeIntent == nil {
		h.writeIntent = def.writeIntent
	}
	if h.readIntent == nil {
		h.readIntent = def.readIntent
	}
	if h.clearIntent == nil {
		h.clearIntent = def.clearIntent
	}
	return h
}

// firstHolderCutoverCrossing reports whether starting candidateVersion crosses
// into the 0.56 minor boundary for the first time. A committed 0.56+ floor is a
// compatible restart and skips the cutover census.
func firstHolderCutoverCrossing(candidateVersion string, floor MinorVersion, hasFloor bool) bool {
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok || candidate.Compare(holderCutoverFloor) < 0 {
		return false
	}
	if hasFloor && floor.Compare(holderCutoverFloor) >= 0 {
		return false
	}
	return true
}

// ValidateCommandVersion rejects an unparseable production command version so
// daemon-start and direct dashboard serving cannot silently bypass floor
// admission or the first holder-cutover crossing. Package tests may still pass
// legacy fixture versions directly to StartDaemon/Ensure.
func ValidateCommandVersion(version string) error {
	if _, ok := parseMinorFromVersion(version); !ok {
		return fmt.Errorf("daemon command requires a valid major.minor.patch version, got %q", version)
	}
	return nil
}

// verifyDurableMinorFloor confirms that an admitted parseable candidate left
// the expected durable minor on disk. Unparseable legacy fixture versions keep
// their previous no-op behavior.
func verifyDurableMinorFloor(readFloor func(string) (MinorVersion, bool, error), dir, candidateVersion string) error {
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		return nil
	}
	floor, exists, err := readFloor(dir)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s is absent after startup", MinorFloorFile)
	}
	if floor.Compare(candidate) != 0 {
		return fmt.Errorf("%s is %s after startup, want %s", MinorFloorFile, floor, candidate)
	}
	return nil
}

// holderCutoverClassificationTimeout bounds the detached failure-path
// classification census. The wait context may already be canceled when the
// census runs, so it never reuses that context.
const holderCutoverClassificationTimeout = 45 * time.Second

// cutoverStopHoldersHint is the exact actionable suffix appended at the end
// of non-opt-in holders-active refusals. It is shared so the hint text lives
// in one place and never repeats inside a single message.
const cutoverStopHoldersHint = "; or re-run with --cutover-stop-holders to stop prior-minor holders first"

func holderCutoverPreliminaryError(err error) error {
	err = classifyCutoverError(err)
	if errors.Is(err, ErrCutoverHoldersActive) {
		return fmt.Errorf("dashboard: holder cutover preflight before predecessor replacement failed; predecessor, minor floor, and original data are unchanged; finish or complete outstanding old-owner work and retry: %w%s", err, cutoverStopHoldersHint)
	}
	return fmt.Errorf("dashboard: holder cutover preflight before predecessor replacement failed; predecessor, minor floor, and original data are unchanged; finish or complete outstanding old-owner work and retry: %w", err)
}

func holderCutoverLockedRecheckError(err error) error {
	err = classifyCutoverError(err)
	if errors.Is(err, ErrCutoverHoldersActive) {
		return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w%s", lockFileName, err, cutoverStopHoldersHint)
	}
	return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w", lockFileName, err)
}

// holderCutoverOptInError guides a refused opt-in (--cutover-stop-holders)
// attempt. Its message deliberately makes no unchanged-data claim: an opt-in
// attempt may have stopped holders before the refusal. Any failure class
// (including still-active holders found after the stop attempt) is converted
// to ErrCutoverRecordsUnresolved so it never re-opens the confirmation modal.
func holderCutoverOptInError(err error) error {
	classified := asCutoverRecordsUnresolved(classifyCutoverError(err))
	return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement after --cutover-stop-holders was requested; no holder was retired or acknowledged without observed original-consumer Ack proof for every affected exit, except an exclusively exited holder retired under validated dead-owner proof with no foreign attachment; finish or complete outstanding old-owner work, restart the original owner to complete normal durable consumption, then retry the upgrade: %w", lockFileName, classified)
}

func holderCutoverPrecommitWaitError() error {
	return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; restart the original owner to complete normal durable consumption before retrying the upgrade (no automatic old-version start or acknowledgement was attempted)", MinorFloorFile, holderCutoverFloor)
}

// holderCutoverDetachedWaitError guides a detached successor that never
// became ready, using the failure-path classification census result. Without
// the opt-in flag, identified active holders keep the holders-active class
// (and the actionable CLI hint); with the flag, still-active holders are
// converted to the non-modal unresolved class. The opt-in variant makes no
// unchanged-data claim.
func holderCutoverDetachedWaitError(err error, cutoverStopHolders bool) error {
	if cutoverStopHolders {
		classified := asCutoverRecordsUnresolved(classifyCutoverError(err))
		return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s after --cutover-stop-holders was requested; finish or complete outstanding old-owner work, restart the original owner to complete normal durable consumption, then retry the upgrade: %w", MinorFloorFile, holderCutoverFloor, classified)
	}
	classified := classifyCutoverError(err)
	if errors.Is(classified, ErrCutoverHoldersActive) {
		return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w%s", MinorFloorFile, holderCutoverFloor, classified, cutoverStopHoldersHint)
	}
	return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w", MinorFloorFile, holderCutoverFloor, classified)
}

// ensurePrecommitWaitGuidanceFor additionally runs the bounded, read-only
// failure-path classification census (the same preflight inventory) when the
// floor check confirms a first crossing, so a detached successor refusal is
// deterministically classified without parsing successor stderr. The wait
// context may be canceled by now, so the census uses a fresh bounded
// context. A passing census (the successor failed for another reason before
// advancing the floor) keeps the generic precommit guidance.
func (h holderCutoverStartHooks) ensurePrecommitWaitGuidanceFor(dir, candidateVersion string, cutoverStopHolders bool) error {
	return h.ensurePrecommitWaitGuidanceWithFailure(dir, candidateVersion, cutoverStopHolders, nil, false)
}

// ensurePrecommitWaitGuidanceWithFailure is ensurePrecommitWaitGuidanceFor
// with an already-known successor failure (in-process serve): when one is
// supplied, its typed classification is reused and the classification
// census does not run again. A nil failure keeps the bounded census,
// unless successorInFlight reports that the successor is still running
// (admitted cutover in progress, or the observer wait ended first):
// then no typed failure exists yet and a census would duplicate the
// successor's own locked scan, so the generic precommit guidance is
// returned without scanning.
func (h holderCutoverStartHooks) ensurePrecommitWaitGuidanceWithFailure(dir, candidateVersion string, cutoverStopHolders bool, knownErr error, successorInFlight bool) error {
	if candidateVersion == "" {
		return nil
	}
	floor, hasFloor, err := h.readFloor(dir)
	if err != nil {
		return nil
	}
	if !firstHolderCutoverCrossing(candidateVersion, floor, hasFloor) {
		return nil
	}
	if knownErr != nil {
		return holderCutoverDetachedWaitError(knownErr, cutoverStopHolders)
	}
	if successorInFlight {
		return holderCutoverPrecommitWaitError()
	}
	ctx, cancel := context.WithTimeout(context.Background(), holderCutoverClassificationTimeout)
	censusErr := h.preflight(ctx, dir)
	cancel()
	if censusErr == nil {
		return holderCutoverPrecommitWaitError()
	}
	return holderCutoverDetachedWaitError(censusErr, cutoverStopHolders)
}

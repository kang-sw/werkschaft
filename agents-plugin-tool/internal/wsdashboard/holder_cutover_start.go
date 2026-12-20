package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"time"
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
	// uses the fail-closed stub stopPriorMinorHolders until the proof-gated
	// stop implementation replaces it.
	stopPriorMinorHolders func(context.Context, string) error
	updateFloor           func(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool) error
	readFloor             func(dir string) (MinorVersion, bool, error)
	// afterStartupResources is an optional package-local seam invoked once the
	// pre-publish resources (companion messenger ring, plan usage, foreign
	// schedule) are open, before archive-layout restoration can fail.
	afterStartupResources func(*Daemon)
}

func defaultHolderCutoverStartHooks() holderCutoverStartHooks {
	return holderCutoverStartHooks{
		preflight:             preflightHolderCutover,
		stopPriorMinorHolders: stopPriorMinorHolders,
		updateFloor:           updateMinorFloor,
		readFloor:             ReadMinorFloor,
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

// stopPriorMinorHolders is the opt-in stop routine run under dashboard.lock
// on a first crossing when CutoverStopHolders is set, before the fail-closed
// re-preflight and any minor-floor advancement.
//
// This leaf intentionally lands the fail-closed stub only: durable
// owner/consumer consumption proof for every affected exit is not
// established here, so it always refuses as ErrCutoverRecordsUnresolved
// without stopping, retiring, or acknowledging any holder. The next leaf
// replaces this body with the real proof-gated stop implementation.
func stopPriorMinorHolders(context.Context, string) error {
	return fmt.Errorf("%w: stopping prior-minor holders requires durable owner/consumer consumption proof for every affected exit", ErrCutoverRecordsUnresolved)
}

func holderCutoverPreliminaryError(err error) error {
	err = classifyCutoverError(err)
	if errors.Is(err, ErrCutoverHoldersActive) {
		return fmt.Errorf("dashboard: holder cutover preflight before predecessor replacement failed; predecessor, minor floor, and original data are unchanged; finish or complete outstanding old-owner work and retry; or re-run with --cutover-stop-holders to stop prior-minor holders first: %w", err)
	}
	return fmt.Errorf("dashboard: holder cutover preflight before predecessor replacement failed; predecessor, minor floor, and original data are unchanged; finish or complete outstanding old-owner work and retry: %w", err)
}

func holderCutoverLockedRecheckError(err error) error {
	err = classifyCutoverError(err)
	if errors.Is(err, ErrCutoverHoldersActive) {
		return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade; or re-run with --cutover-stop-holders to stop prior-minor holders first: %w", lockFileName, err)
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
	return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement after --cutover-stop-holders was requested; prior-minor holders were not stopped without durable owner/consumer consumption proof for every affected exit; finish or complete outstanding old-owner work, restart the original owner to complete normal durable consumption, then retry the upgrade: %w", lockFileName, classified)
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
		return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade; or re-run with --cutover-stop-holders to stop prior-minor holders first: %w", MinorFloorFile, holderCutoverFloor, classified)
	}
	return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w", MinorFloorFile, holderCutoverFloor, classified)
}

// ensurePrecommitWaitGuidance returns guidance only when candidate is a first
// crossing and re-reading the durable floor confirms the fence was not advanced.
func (h holderCutoverStartHooks) ensurePrecommitWaitGuidance(dir, candidateVersion string) error {
	return h.ensurePrecommitWaitGuidanceFor(dir, candidateVersion, false)
}

// ensurePrecommitWaitGuidanceFor additionally runs the bounded, read-only
// failure-path classification census (the same preflight inventory) when the
// floor check confirms a first crossing, so a detached successor refusal is
// deterministically classified without parsing successor stderr. The wait
// context may be canceled by now, so the census uses a fresh bounded
// context. A passing census (the successor failed for another reason before
// advancing the floor) keeps the generic precommit guidance.
func (h holderCutoverStartHooks) ensurePrecommitWaitGuidanceFor(dir, candidateVersion string, cutoverStopHolders bool) error {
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
	ctx, cancel := context.WithTimeout(context.Background(), holderCutoverClassificationTimeout)
	censusErr := h.preflight(ctx, dir)
	cancel()
	if censusErr == nil {
		return holderCutoverPrecommitWaitError()
	}
	return holderCutoverDetachedWaitError(censusErr, cutoverStopHolders)
}

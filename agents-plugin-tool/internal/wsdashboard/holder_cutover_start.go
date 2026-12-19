package wsdashboard

import (
	"context"
	"fmt"
)

// holderCutoverFloor is the first minor that requires the read-only holder
// cutover census before the durable floor advances.
var holderCutoverFloor = MinorVersion{Major: 0, Minor: 56}

// holderCutoverStartHooks are package-local deterministic seams for startup
// tests. Production always uses defaultHolderCutoverStartHooks; no global
// state is mutated.
type holderCutoverStartHooks struct {
	preflight   func(context.Context, string) error
	updateFloor func(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool) error
	readFloor   func(dir string) (MinorVersion, bool, error)
	// afterStartupResources is an optional package-local seam invoked once the
	// pre-publish resources (companion messenger ring, plan usage, foreign
	// schedule) are open, before archive-layout restoration can fail.
	afterStartupResources func(*Daemon)
}

func defaultHolderCutoverStartHooks() holderCutoverStartHooks {
	return holderCutoverStartHooks{
		preflight:   preflightHolderCutover,
		updateFloor: updateMinorFloor,
		readFloor:   ReadMinorFloor,
	}
}

func (h holderCutoverStartHooks) normalize() holderCutoverStartHooks {
	def := defaultHolderCutoverStartHooks()
	if h.preflight == nil {
		h.preflight = def.preflight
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

func holderCutoverPreliminaryError(err error) error {
	return fmt.Errorf("dashboard: holder cutover preflight before predecessor replacement failed; predecessor, minor floor, and original data are unchanged; finish or complete outstanding old-owner work and retry: %w", err)
}

func holderCutoverLockedRecheckError(err error) error {
	return fmt.Errorf("dashboard: holder cutover recheck under %s failed before minor floor advancement; minor floor and original data are unchanged; restart the original owner to complete normal durable consumption, then retry the upgrade: %w", lockFileName, err)
}

func holderCutoverPrecommitWaitError() error {
	return fmt.Errorf("dashboard: successor did not become ready and %s is still below minor %s; restart the original owner to complete normal durable consumption before retrying the upgrade (no automatic old-version start or acknowledgement was attempted)", MinorFloorFile, holderCutoverFloor)
}

// ensurePrecommitWaitGuidance returns guidance only when candidate is a first
// crossing and re-reading the durable floor confirms the fence was not advanced.
func (h holderCutoverStartHooks) ensurePrecommitWaitGuidance(dir, candidateVersion string) error {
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
	return holderCutoverPrecommitWaitError()
}

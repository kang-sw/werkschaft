package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// MinorFloorFile is the plain-text file beside dashboard.lock and last-port
// holding the highest daemon minor that has started in this state directory
// (storage type 5 in performance.md, read raw by the Python launchers).
const MinorFloorFile = "daemon-minor-floor"

// MinorFloorHighWaterFile is the plain "major.minor\n" evidence sibling
// beside MinorFloorFile. Older binaries never read it, so it is
// transparent (T0) across versions. Its semantics are deliberately
// narrow: it is a write-ahead *pending* hint for an advance (written
// before the floor rename) and a reconstruction hint when the floor
// file itself is corrupt. It is NEVER a committed floor by itself:
// the physical floor file governs admission, cutover crossing, and
// commit everywhere (see ReadMinorFloorState in
// minor_floor_recovery.go), so a crash that leaves only a pending
// witness advances nothing, and an old writer that advanced the
// physical floor past a stale witness is never fenced by that
// witness. updateMinorFloor reconciles the witness to the physical
// committed value after every commit.
const MinorFloorHighWaterFile = "daemon-minor-floor.highwater"

// ErrBelowMinorFloor is wrapped by MinorFloorError when a candidate daemon's
// minor is lower than the state directory's recorded floor.
var ErrBelowMinorFloor = errors.New("daemon candidate is below the state directory minor floor")

// StartIntent records why Ensure started or replaced a daemon so StartDaemon
// applies the same minor-floor admission rule under the singleton lock.
type StartIntent string

const (
	// StartIntentAbsence starts a daemon when no healthy daemon answered.
	StartIntentAbsence StartIntent = "absence"
	// StartIntentUpgrade replaces a healthy daemon running an older version.
	StartIntentUpgrade StartIntent = "upgrade"
	// StartIntentReplace explicitly replaces a healthy equal-core daemon
	// (--replace or a LAN-mode change).
	StartIntentReplace StartIntent = "replace"
)

// ParseStartIntent validates a CLI --start-intent value. Empty defaults to
// StartIntentAbsence (for direct manual `ws-mcp dashboard` runs).
func ParseStartIntent(raw string) (StartIntent, error) {
	switch StartIntent(strings.TrimSpace(raw)) {
	case "", StartIntentAbsence:
		return StartIntentAbsence, nil
	case StartIntentUpgrade:
		return StartIntentUpgrade, nil
	case StartIntentReplace:
		return StartIntentReplace, nil
	default:
		return "", fmt.Errorf("invalid start intent %q (want absence, upgrade, or replace)", raw)
	}
}

// MinorVersion is a numeric major.minor pair stored in daemon-minor-floor.
type MinorVersion struct {
	Major int
	Minor int
}

// String formats m as "major.minor".
func (m MinorVersion) String() string {
	return fmt.Sprintf("%d.%d", m.Major, m.Minor)
}

// Compare orders m against other, returning -1, 0, or 1.
func (m MinorVersion) Compare(other MinorVersion) int {
	if m.Major != other.Major {
		return sign(m.Major - other.Major)
	}
	return sign(m.Minor - other.Minor)
}

// MinorFloorError reports a candidate refused by daemon-minor-floor. Its
// message follows the existing "update this plugin" error shape.
type MinorFloorError struct {
	Floor     MinorVersion
	Candidate string
	Intent    StartIntent
}

func (e *MinorFloorError) Error() string {
	return fmt.Sprintf(
		"the shared daemon state directory requires minor %s or newer, a newer minor than this plugin (%s); update this plugin and restart this session (or run daemon-start --below-floor to roll back)",
		e.Floor, e.Candidate,
	)
}

func (e *MinorFloorError) Unwrap() error { return ErrBelowMinorFloor }

// ParseMinorFloor parses a daemon-minor-floor file's content: one numeric
// major.minor pair with optional surrounding whitespace.
func ParseMinorFloor(raw string) (MinorVersion, error) {
	trimmed := strings.TrimSpace(raw)
	parts := strings.Split(trimmed, ".")
	if len(parts) != 2 {
		return MinorVersion{}, fmt.Errorf("malformed %s: %q", MinorFloorFile, trimmed)
	}
	major, ok1 := parseUnsignedDecimal(parts[0])
	minor, ok2 := parseUnsignedDecimal(parts[1])
	if !ok1 || !ok2 {
		return MinorVersion{}, fmt.Errorf("malformed %s: %q", MinorFloorFile, trimmed)
	}
	return MinorVersion{Major: major, Minor: minor}, nil
}

func parseUnsignedDecimal(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func parseMinorFromVersion(v string) (MinorVersion, bool) {
	core, _, ok := parseVersion(v)
	if !ok {
		return MinorVersion{}, false
	}
	return MinorVersion{Major: core[0], Minor: core[1]}, true
}

// ReadMinorFloor reads dir/daemon-minor-floor. An absent file returns
// (zero, false, nil) as legacy state. An unreadable or malformed existing file
// returns an error and never admits.
func ReadMinorFloor(dir string) (MinorVersion, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, MinorFloorFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MinorVersion{}, false, nil
		}
		return MinorVersion{}, true, fmt.Errorf("read %s: %w", MinorFloorFile, err)
	}
	floor, err := ParseMinorFloor(string(raw))
	if err != nil {
		return MinorVersion{}, true, err
	}
	return floor, true, nil
}

// CheckMinorFloor checks whether candidateVersion is admitted by dir's minor
// floor for the given start intent. Both Ensure (before any drain or spawn)
// and StartDaemon (under the singleton lock, before side effects) call this
// rule so their admission decisions agree for every intent.
//
// Admission fence selection (see ReadMinorFloorState):
//   - a valid physical floor file is the fence, exactly as older
//     binaries read it; the witness and quarantine audit are ignored
//     while it is readable (a pending witness above it never blocks,
//     a stale witness below it never lowers);
//   - an absent floor file is true legacy and admits, even with a
//     valid witness: a pending witness alone never masquerades as a
//     committed floor;
//   - a corrupt or unreadable floor file falls back to trusted
//     reconstruction evidence (witness / verified quarantine audit)
//     for the admission decision only; with no evidence it refuses
//     with MinorFloorUnknownProvenanceError even under explicit
//     rollback, because --below-floor may lower a known fence but
//     never an unknown one. Admission on evidence does not commit
//     anything: locked repair must still replace the corrupt file
//     before any crossing or writable step (see RepairMinorFloor).
func CheckMinorFloor(dir, candidateVersion string, intent StartIntent, belowFloor bool) error {
	_, _, err := checkMinorFloorForIntent(dir, candidateVersion, intent, belowFloor)
	return err
}

// checkMinorFloorForIntent returns the PHYSICAL floor (the valid
// daemon-minor-floor file value, or zero/false when it is absent or
// corrupt) alongside the admission decision. Callers must use that
// physical pair for committed-floor and crossing decisions:
// StartDaemon's committed-floor/intent handling and Ensure's crossing
// gate both consume it, and neither may treat reconstruction evidence
// or a pending witness as a commit. Orchestration that also needs the
// evidence fence calls ReadMinorFloorState directly.
func checkMinorFloorForIntent(dir, candidateVersion string, intent StartIntent, belowFloor bool) (MinorVersion, bool, error) {
	parsedIntent, err := ParseStartIntent(string(intent))
	if err != nil {
		return MinorVersion{}, false, err
	}
	state := ReadMinorFloorState(dir)
	fence, hasFence := state.EffectiveFloor()
	if state.PhysicalError != nil && !state.HasEvidence {
		return MinorVersion{}, false, &MinorFloorUnknownProvenanceError{
			Candidate: candidateVersion, Cause: state.PhysicalError,
		}
	}
	if !hasFence {
		// Absent physical floor: true legacy, exactly like every older
		// reader. A witness or audit record alone never fences here.
		return MinorVersion{}, false, nil
	}
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		return state.Physical, state.HasPhysical, fmt.Errorf("cannot verify candidate version %q against minor floor %s", candidateVersion, fence)
	}
	if candidate.Compare(fence) < 0 && !belowFloor {
		return state.Physical, state.HasPhysical, &MinorFloorError{
			Floor:     fence,
			Candidate: candidateVersion,
			Intent:    parsedIntent,
		}
	}
	return state.Physical, state.HasPhysical, nil
}

// updateMinorFloor is the only routine floor writer, run under the
// singleton lock after the first-crossing cutover preflight and before
// any writable store open, session binding, recovery, cleanup, or
// endpoint publication. It freshly re-reads the PHYSICAL floor file
// and governs commit by that file alone (the floor/hasFloor parameters
// are the caller's check-time snapshot and never override the file):
//
//   - absent physical floor: write-ahead witness = candidate, then the
//     durable floor rename commits the candidate's minor. A crash
//     after the witness leaves a pending hint only; absent stays
//     legacy for every reader, old and new.
//   - physical == candidate (same-minor unchanged start): no floor
//     write at all; a stale or pending witness is reconciled to the
//     physical value. This runs under the lock on every healthy start
//     and needs no process proof.
//   - physical < candidate (advance): witness = candidate first
//     (pending), then the durable floor rename commits. A crash
//     between them leaves the old physical value governing; the
//     pending witness can only serve as over-fence reconstruction
//     evidence if the physical file later corrupts.
//   - physical > candidate (explicit --below-floor rollback only):
//     the durable floor rename commits the rollback FIRST, then the
//     witness is lowered to match. A crash between them leaves the
//     committed lower physical floor governing admission, while the
//     still-higher witness preserves the old fence as reconstruction
//     evidence if the physical file later corrupts — the rollback
//     crash never destroys trusted fence evidence, and the next
//     same-minor start reconciles the witness down.
//
// A corrupt physical file is never overwritten here: updateMinorFloor
// refuses with MinorFloorRecoveryRequiredError so the locked repair in
// RepairMinorFloor (verified backup, then atomic replacement) is the
// only path that replaces corrupt bytes. Every floor write is a
// durable atomic replacement (synced temp file, rename, directory
// sync as the OS allows) — writeMinorFloorDurable.
func updateMinorFloor(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool) error {
	return updateMinorFloorWithHooks(dir, candidateVersion, floor, hasFloor, belowFloor, minorFloorHooks)
}

func updateMinorFloorWithHooks(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool, hooks minorFloorCrashHooks) error {
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		return nil
	}
	_ = floor
	_ = hasFloor
	// Fresh physical re-read under the same lock governs commit. The
	// check-time snapshot parameters are advisory only: a snapshot
	// taken from evidence or a pending witness must never commit, and
	// a physical floor an old writer advanced past a stale witness is
	// observed here before any witness write, so the witness can
	// never be rewritten below the physical value except by the
	// explicit rollback branch (which commits the floor first).
	fileFloor, fileExists, fileErr := ReadMinorFloor(dir)
	if fileErr != nil {
		recErr := &MinorFloorRecoveryRequiredError{Candidate: candidateVersion, Cause: fileErr}
		if ev, found := ResolveMinorFloorEvidence(dir); found {
			recErr.EffectiveFloor, recErr.HasEffectiveFloor = ev.Floor, true
		}
		return recErr
	}
	witness, witnessOK := readHighWaterWitness(dir)
	writeWitness := func(value MinorVersion) error {
		if witnessOK && witness.Compare(value) == 0 {
			return nil
		}
		if err := writeHighWaterWitness(dir, value); err != nil {
			return fmt.Errorf("write minor floor high-water witness: %w", err)
		}
		witness, witnessOK = value, true
		return runMinorFloorHook(hooks.afterWitnessWrite, dir)
	}
	writeFloor := func(value MinorVersion) error {
		if err := writeMinorFloorDurable(dir, value); err != nil {
			return err
		}
		return runMinorFloorHook(hooks.afterFloorWrite, dir)
	}
	switch {
	case !fileExists:
		// First commit from legacy absence. Witness (pending) first,
		// then the floor rename is the commit.
		if err := writeWitness(candidate); err != nil {
			return err
		}
		return writeFloor(candidate)
	case candidate.Compare(fileFloor) == 0:
		// Same-minor unchanged start: the physical floor is untouched;
		// reconcile a stale-low (old writer advanced) or pending-high
		// (crashed advance) witness to the committed value.
		return writeWitness(fileFloor)
	case candidate.Compare(fileFloor) > 0:
		// Advance: pending witness first, floor rename commits.
		if err := writeWitness(candidate); err != nil {
			return err
		}
		return writeFloor(candidate)
	default:
		// Candidate below the physical floor: explicit rollback only.
		if !belowFloor {
			return &MinorFloorError{Floor: fileFloor, Candidate: candidateVersion}
		}
		// Floor FIRST: the rename is the rollback commit. Lowering the
		// witness beforehand would, on crash, leave a lowered witness
		// as the only evidence of the old higher fence; writing it
		// after preserves that fence as reconstruction evidence until
		// the next same-minor start reconciles it down.
		if err := writeFloor(candidate); err != nil {
			return err
		}
		return writeWitness(candidate)
	}
}

// writeMinorFloorDurable atomically and durably replaces the physical
// floor file with value: owner-only temp file in the same directory,
// write, fsync, close, atomic rename over the existing path (never a
// remove-then-create gap, so no reader can observe a missing floor
// where a committed one existed), then a directory sync where the OS
// allows it. The caller verifies the result by re-reading.
func writeMinorFloorDurable(dir string, value MinorVersion) error {
	tmp, err := os.CreateTemp(dir, MinorFloorFile+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	abort := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write([]byte(value.String() + "\n")); err != nil {
		return abort(err)
	}
	if err := tmp.Sync(); err != nil {
		return abort(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := wsstate.AtomicReplaceFile(tmpName, filepath.Join(dir, MinorFloorFile)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncMinorFloorDir(dir)
	return nil
}

// syncMinorFloorDir best-effort fsyncs dir so a rename into it is
// durable where the platform supports directory sync.
func syncMinorFloorDir(dir string) {
	dirFile, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = dirFile.Sync() // best effort; unsupported on some platforms
	_ = dirFile.Close()
}

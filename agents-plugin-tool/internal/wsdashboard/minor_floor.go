package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MinorFloorFile is the plain-text file beside dashboard.lock and last-port
// holding the highest daemon minor that has started in this state directory
// (storage type 5 in performance.md, read raw by the Python launchers).
const MinorFloorFile = "daemon-minor-floor"

// MinorFloorHighWaterFile is the write-ahead high-water witness beside
// MinorFloorFile: the same plain "major.minor\n" format, durably written
// BEFORE every floor write (see minor_floor_recovery.go). Older binaries
// never read it, so it is transparent (T0) across versions; when the floor
// file is absent it distinguishes true legacy (no witness) from a lost or
// not-yet-written floor (valid witness), and when the floor is corrupt it
// is the primary trusted reconstruction source.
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
// The check is read-only and evidence-aware (see
// minor_floor_recovery.go): a readable witness above the floor raises the
// effective fence to the witness; a corrupt floor falls back to trusted
// evidence (witness or verified quarantine audit) and admits or refuses
// against that effective floor while the corrupt file itself remains for
// locked repair; a corrupt floor with no trusted evidence refuses with
// MinorFloorUnknownProvenanceError even under explicit rollback, because
// --below-floor may lower a known fence but never an unknown one.
func CheckMinorFloor(dir, candidateVersion string, intent StartIntent, belowFloor bool) error {
	_, _, err := checkMinorFloorForIntent(dir, candidateVersion, intent, belowFloor)
	return err
}

func checkMinorFloorForIntent(dir, candidateVersion string, intent StartIntent, belowFloor bool) (MinorVersion, bool, error) {
	parsedIntent, err := ParseStartIntent(string(intent))
	if err != nil {
		return MinorVersion{}, false, err
	}
	floor, exists, err := ReadMinorFloor(dir)
	if err != nil {
		ev, found := ResolveMinorFloorEvidence(dir)
		if !found {
			return MinorVersion{}, true, &MinorFloorUnknownProvenanceError{
				Candidate: candidateVersion, Cause: err,
			}
		}
		floor, exists = ev.Floor, true
	} else if exists {
		if witness, ok := readHighWaterWitness(dir); ok && witness.Compare(floor) > 0 {
			floor = witness
		}
	} else if witness, ok := readHighWaterWitness(dir); ok {
		// Absent floor with a valid witness is not legacy: the witness
		// is the fence (crash between witness and floor write, or a
		// deleted floor file).
		floor, exists = witness, true
	}
	if !exists {
		return MinorVersion{}, false, nil
	}
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		return floor, true, fmt.Errorf("cannot verify candidate version %q against minor floor %s", candidateVersion, floor)
	}
	if candidate.Compare(floor) < 0 && !belowFloor {
		return floor, true, &MinorFloorError{
			Floor:     floor,
			Candidate: candidateVersion,
			Intent:    parsedIntent,
		}
	}
	return floor, true, nil
}

// updateMinorFloor updates dir/daemon-minor-floor atomically under the
// singleton lock, after the first-crossing cutover preflight and before any
// writable store open, session binding, recovery, cleanup, or endpoint
// publication:
//   - when belowFloor is set and the candidate is below an existing floor, it
//     lowers the floor to the candidate's minor before the advance check;
//   - when the floor is absent or lower than the candidate's minor, it writes
//     the candidate's minor atomically;
//   - when the floor already equals the candidate's minor, it performs no write.
//
// Every write is write-ahead witnessed: the high-water witness
// (MinorFloorHighWaterFile) is durably replaced BEFORE the floor file, at
// the value this update is about to commit. A crash between the two leaves
// witness >= floor (or, for an explicit rollback, witness <= floor), and
// admission always takes the effective max — so the fence is never lowered
// by a crash. The rollback exemption is the only witness-lowering path and
// requires the same explicit belowFloor authorization as the floor
// lowering itself; unknown provenance (corrupt floor file) is never
// overwritten here at all: updateMinorFloor refuses with
// MinorFloorRecoveryRequiredError so the locked repair in
// RepairMinorFloor (verified quarantine backup, then atomic replacement)
// is the only path that replaces corrupt floor bytes.
func updateMinorFloor(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool) error {
	return updateMinorFloorWithHooks(dir, candidateVersion, floor, hasFloor, belowFloor, minorFloorHooks)
}

func updateMinorFloorWithHooks(dir, candidateVersion string, floor MinorVersion, hasFloor bool, belowFloor bool, hooks minorFloorCrashHooks) error {
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		return nil
	}
	rollback := false
	if hasFloor {
		cmp := candidate.Compare(floor)
		if cmp < 0 {
			if !belowFloor {
				// Guarded by checkMinorFloorForIntent on lock entry; refuse defensively.
				return &MinorFloorError{Floor: floor, Candidate: candidateVersion}
			}
			rollback = true
		}
	}
	// Re-read the floor file under the same lock: the write decision must
	// reflect what is actually on disk (including a stale valid floor left
	// by a write-ahead crash), and a corrupt file must refuse here rather
	// than be silently overwritten without a verified backup.
	fileFloor, fileExists, fileErr := ReadMinorFloor(dir)
	if fileErr != nil {
		return &MinorFloorRecoveryRequiredError{Candidate: candidateVersion, Cause: fileErr}
	}
	if fileExists && candidate.Compare(fileFloor) < 0 && !belowFloor {
		return &MinorFloorError{Floor: fileFloor, Candidate: candidateVersion}
	}
	desired := candidate
	// Witness target: the value being committed, except that a normal
	// (non-rollback) update never lowers a higher trusted witness — a
	// same-minor start under a crashed advance keeps the higher fence.
	witness, witnessOK := readHighWaterWitness(dir)
	target := desired
	if !rollback && witnessOK && witness.Compare(target) > 0 {
		target = witness
	}
	if !witnessOK || witness.Compare(target) != 0 {
		if err := writeHighWaterWitness(dir, target); err != nil {
			return fmt.Errorf("write minor floor high-water witness: %w", err)
		}
		if err := runMinorFloorHook(hooks.afterWitnessWrite, dir); err != nil {
			return err
		}
	}
	if !fileExists || fileFloor.Compare(desired) != 0 {
		if err := writePrivateFile(dir, MinorFloorFile, []byte(desired.String()+"\n")); err != nil {
			return err
		}
		if err := runMinorFloorHook(hooks.afterFloorWrite, dir); err != nil {
			return err
		}
	}
	return nil
}

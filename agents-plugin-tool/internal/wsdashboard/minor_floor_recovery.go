package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Minor-floor evidence and recovery.
//
// daemon-minor-floor is the ONLY committed fence: a valid physical
// file governs admission, crossing, and commit exactly as older
// binaries read it. Two evidence siblings exist solely to reconstruct
// that file after corruption, never to replace it while it is
// readable or absent:
//
//   - The high-water witness (daemon-minor-floor.highwater) is a
//     pending hint for an advance (written before the floor rename)
//     reconciled back to the physical value after every commit by
//     updateMinorFloor. While the physical file is readable or
//     absent the witness is ignored — a pending witness above the
//     floor never blocks, and a stale witness below it (an old
//     writer advanced the physical floor; old writers never touch
//     the witness) never lowers the fence. The fresh re-read in
//     updateMinorFloor reconciles such a stale witness upward to
//     the observed physical value before any later evidence use.
//   - Verified quarantine audit records (scanQuarantineFloorEvidence)
//     from an earlier locked repair. Only entries whose preserved
//     backup artifact still verifies (recorded SHA-256 re-hash for
//     copies, size + regular-file identity for hardlinks) count;
//     unverified, truncated, or arbitrary lines never count.
//
// Reconstruction evidence is consulted ONLY when the physical file
// is corrupt or unreadable. A live endpoint file and a cutover intent
// marker are never evidence (stale or planted, and an intent records
// an attempt, not a commit). True legacy is a physically absent
// floor, witness or not — identical to the v0.56.0 Go reader and the
// Python launchers, which admit absence and ignore the witness, so
// repair must never manufacture an absent-floor window either: the
// corrupt original stays at its path until the atomic replacement
// rename lands (verified copy or hardlink backup first; never a
// rename-away, never a remove).
//
// Compatibility: daemon-minor-floor keeps its exact plain
// "major.minor\n" format; the witness and quarantine/ tree are
// siblings older binaries ignore. Both are transparent (T0): an old
// reader sees valid, corrupt, or absent exactly as before this
// code, and an old writer's advance is adopted as the physical
// fence on the next new-binary start.

// ErrMinorFloorUnknownProvenance marks a corrupt or unreadable minor floor
// whose historical high-water mark cannot be established from any trusted
// source. --below-floor does not bypass it: an explicit rollback may lower
// a KNOWN fence, never an unknown one.
var ErrMinorFloorUnknownProvenance = errors.New("daemon minor floor provenance is unknown")

// ErrMinorFloorRecoveryRequired marks admission reached a minor floor that
// must first be repaired under the singleton lock after OS zero-survivor
// proof (verified quarantine backup, then atomic replacement).
// updateMinorFloor returns it instead of overwriting corrupt bytes.
var ErrMinorFloorRecoveryRequired = errors.New("daemon minor floor recovery is required before admission")

// MinorFloorUnknownProvenanceError is the actionable refusal for a floor
// whose high-water mark is genuinely unknowable. It never echoes raw floor
// content.
type MinorFloorUnknownProvenanceError struct {
	Candidate string
	Cause     error
}

func (e *MinorFloorUnknownProvenanceError) Error() string {
	return fmt.Sprintf(
		"cannot establish the highest daemon minor that ever ran in this state directory from trusted evidence: %s is unreadable or corrupt and no verified high-water witness or quarantine record exists; refusing to start plugin %s because guessing or lowering the fence could admit a rollback across incompatible state. Recovery: update this plugin to the newest available minor and retry, or restore %s to the highest major.minor that ever ran here (one numeric major.minor line, owner-only), then restart. A live endpoint or an uncommitted cutover intent is not trusted evidence, and daemon-start --below-floor cannot bypass unknown provenance",
		MinorFloorFile, e.Candidate, MinorFloorFile,
	)
}

func (e *MinorFloorUnknownProvenanceError) Unwrap() []error {
	if e.Cause != nil {
		return []error{ErrMinorFloorUnknownProvenance, e.Cause}
	}
	return []error{ErrMinorFloorUnknownProvenance}
}

// MinorFloorRecoveryRequiredError tells admission that locked repair must
// run first. It carries the trusted effective floor when one is known.
type MinorFloorRecoveryRequiredError struct {
	EffectiveFloor    MinorVersion
	HasEffectiveFloor bool
	Candidate         string
	Cause             error
}

func (e *MinorFloorRecoveryRequiredError) Error() string {
	fence := "unknown"
	if e.HasEffectiveFloor {
		fence = e.EffectiveFloor.String()
	}
	return fmt.Sprintf(
		"%s is unreadable or corrupt and must be repaired under the dashboard lock after OS zero-survivor proof before admission (trusted effective floor %s, candidate %s); refusing to overwrite it without a verified quarantine backup — daemon-start --below-floor lowers only a known, readable fence and cannot bypass a corrupt floor",
		MinorFloorFile, fence, e.Candidate,
	)
}

func (e *MinorFloorRecoveryRequiredError) Unwrap() []error {
	if e.Cause != nil {
		return []error{ErrMinorFloorRecoveryRequired, e.Cause}
	}
	return []error{ErrMinorFloorRecoveryRequired}
}

// MinorFloorEvidenceSource identifies the trusted source of a reconstructed
// floor.
type MinorFloorEvidenceSource string

const (
	// MinorFloorEvidenceWitness is the write-ahead high-water witness file.
	MinorFloorEvidenceWitness MinorFloorEvidenceSource = "high-water-witness"
	// MinorFloorEvidenceQuarantineAudit is a verified quarantine audit
	// record from an earlier recovery.
	MinorFloorEvidenceQuarantineAudit MinorFloorEvidenceSource = "quarantine-audit"
	// MinorFloorEvidenceFloorFile is the readable floor file itself
	// (reported by repair when no reconstruction was needed).
	MinorFloorEvidenceFloorFile MinorFloorEvidenceSource = "floor-file"
)

// MinorFloorEvidence is a trusted historical high-water mark.
type MinorFloorEvidence struct {
	Floor  MinorVersion
	Source MinorFloorEvidenceSource
}

// MinorFloorState separates the physical (committed) floor from
// reconstruction evidence so orchestration never mistakes one for
// the other:
//
//   - Physical/HasPhysical: the valid daemon-minor-floor file value.
//     This pair alone governs committed-floor and crossing decisions
//     (checkMinorFloorForIntent returns exactly it).
//   - PhysicalError: non-nil iff the floor file exists but is
//     unreadable or malformed (corrupt); nil with HasPhysical=false
//     means true legacy absence.
//   - Evidence/HasEvidence/EvidenceSource: the reconstruction fence
//     from witness + verified quarantine audit, consulted only when
//     the physical file is corrupt. Evidence is never a commit: it
//     authorizes locked repair to restore that value, nothing more.
//   - Witness/HasWitness: the raw pending/stale witness hint for
//     diagnostics; never a fence by itself.
type MinorFloorState struct {
	Physical       MinorVersion
	HasPhysical    bool
	PhysicalError  error
	Evidence       MinorVersion
	HasEvidence    bool
	EvidenceSource MinorFloorEvidenceSource
	Witness        MinorVersion
	HasWitness     bool
}

// EffectiveFloor returns the admission fence: the physical value when
// readable, otherwise the reconstruction evidence when the physical
// file is corrupt, otherwise no fence (true legacy).
func (s MinorFloorState) EffectiveFloor() (MinorVersion, bool) {
	if s.HasPhysical {
		return s.Physical, true
	}
	if s.PhysicalError != nil && s.HasEvidence {
		return s.Evidence, true
	}
	return MinorVersion{}, false
}

// ReadMinorFloorState read-only snapshots the physical floor, the
// witness hint, and the reconstruction evidence for dir. It writes
// nothing and never consults the endpoint file or a cutover intent.
func ReadMinorFloorState(dir string) MinorFloorState {
	state := MinorFloorState{}
	physical, exists, err := ReadMinorFloor(dir)
	switch {
	case err != nil:
		state.PhysicalError = err
		if ev, found := ResolveMinorFloorEvidence(dir); found {
			state.Evidence, state.HasEvidence, state.EvidenceSource = ev.Floor, true, ev.Source
		}
	case exists:
		state.Physical, state.HasPhysical = physical, true
	}
	if witness, ok := readHighWaterWitness(dir); ok {
		state.Witness, state.HasWitness = witness, true
	}
	return state
}

// ResolveMinorFloorEvidence read-only resolves reconstruction
// evidence for dir from the witness and verified quarantine audit
// records (the maximum of the two). It writes nothing and never
// consults the endpoint file or a cutover intent marker. The result
// is a reconstruction fence for a CORRUPT physical floor only: it
// never overrides a readable physical floor, never fences an absent
// one, and is a commit in neither case. found is false when no
// trusted source exists; the caller then applies unknown-provenance
// refusal (corrupt floor) — absent floors stay true legacy
// regardless of this result.
func ResolveMinorFloorEvidence(dir string) (MinorFloorEvidence, bool) {
	var best MinorVersion
	var source MinorFloorEvidenceSource
	found := false
	if witness, ok := readHighWaterWitness(dir); ok {
		best, source, found = witness, MinorFloorEvidenceWitness, true
	}
	if audited, ok := scanQuarantineFloorEvidence(dir); ok && (!found || audited.Compare(best) > 0) {
		best, source, found = audited, MinorFloorEvidenceQuarantineAudit, true
	}
	if !found {
		return MinorFloorEvidence{}, false
	}
	return MinorFloorEvidence{Floor: best, Source: source}, true
}

// readHighWaterWitness reads the witness hint. Absent, unreadable,
// non-regular, oversized, or non-canonical content all read as "no
// witness": a corrupt witness is simply not evidence (when the floor file
// is also corrupt the result is unknown provenance, never a guess).
func readHighWaterWitness(dir string) (MinorVersion, bool) {
	path := filepath.Join(dir, MinorFloorHighWaterFile)
	stamp, exists, err := statHolderCutoverRegular(path)
	if err != nil || !exists || stamp.size > 128 {
		return MinorVersion{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 128 {
		return MinorVersion{}, false
	}
	floor, err := ParseMinorFloor(string(raw))
	if err != nil || strings.TrimSpace(string(raw)) != floor.String() {
		return MinorVersion{}, false
	}
	return floor, true
}

// writeHighWaterWitness durably replaces the witness: temp file, write,
// fsync, owner-only chmod, atomic rename, directory sync (best effort).
// Callers write it before an advance commit (pending hint) and after a
// rollback commit (reconciliation); the physical floor file, once
// renamed, is the only commit either way.
func writeHighWaterWitness(dir string, floor MinorVersion) error {
	tmp, err := os.CreateTemp(dir, MinorFloorHighWaterFile+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	abort := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write([]byte(floor.String() + "\n")); err != nil {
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
	if err := wsstate.AtomicReplaceFile(tmpName, filepath.Join(dir, MinorFloorHighWaterFile)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync() // best effort; unsupported on some platforms
		_ = dirFile.Close()
	}
	return nil
}

// minorFloorCrashHooks are package-local deterministic seams for tests.
// The zero value is the production behavior (no hooks fire). Tests assign
// and restore minorFloorHooks; no goroutine-safety is promised because
// floor writes already run under the singleton lock.
type minorFloorCrashHooks struct {
	afterWitnessWrite func(dir string) error
	afterFloorWrite   func(dir string) error
	afterBackup       func(dir string) error
	afterReplacement  func(dir string) error
}

var minorFloorHooks minorFloorCrashHooks

func (h minorFloorCrashHooks) withDefaults() minorFloorCrashHooks {
	if h.afterWitnessWrite == nil {
		h.afterWitnessWrite = minorFloorHooks.afterWitnessWrite
	}
	if h.afterFloorWrite == nil {
		h.afterFloorWrite = minorFloorHooks.afterFloorWrite
	}
	if h.afterBackup == nil {
		h.afterBackup = minorFloorHooks.afterBackup
	}
	if h.afterReplacement == nil {
		h.afterReplacement = minorFloorHooks.afterReplacement
	}
	return h
}

func runMinorFloorHook(hook func(dir string) error, dir string) error {
	if hook == nil {
		return nil
	}
	return hook(dir)
}

// MinorFloorRepairOptions controls RepairMinorFloor.
type MinorFloorRepairOptions struct {
	// ZeroProofVerified is the caller's OS zero-survivor proof. Repair
	// refuses to WRITE anything (backup, witness, floor) without it;
	// read-only no-op results (valid physical floor, true legacy
	// absence) need no proof — a same-minor unchanged healthy start
	// never censuses processes just to reconcile the witness hint,
	// which updateMinorFloor does under the lock instead.
	ZeroProofVerified bool
	// CandidateVersion is the admitting candidate, recorded in typed
	// errors for actionable diagnostics. Repair never writes it as the
	// floor: reconstruction restores the trusted effective floor only, and
	// a higher candidate advances through the normal updateMinorFloor
	// path afterwards.
	CandidateVersion string
	// Now optionally supplies the quarantine batch clock.
	Now func() time.Time
	// Crash hooks (tests). Nil fields fall back to the package seam.
	AfterBackup       func(dir string) error
	AfterWitnessWrite func(dir string) error
	AfterReplacement  func(dir string) error
}

// MinorFloorRepairResult reports what RepairMinorFloor found and did.
type MinorFloorRepairResult struct {
	EffectiveFloor    MinorVersion
	HasEffectiveFloor bool
	// Repaired reports the corrupt floor file was replaced.
	Repaired bool
	// AlreadyValid reports the physical floor needed no reconstruction
	// (a readable committed value, or true legacy absence). Witness
	// reconciliation is updateMinorFloor's job, not repair's.
	AlreadyValid bool
	Source       MinorFloorEvidenceSource
	// BackupDest is the batch-relative quarantined corrupt artifact.
	BackupDest string
	// BatchDir is the quarantine batch directory; "" when nothing was
	// preserved (lazy batch).
	BatchDir       string
	BackupVerified bool
	BackupMode     string
}

// RepairMinorFloor reconstructs a corrupt or unreadable minor floor
// from trusted evidence under the caller's lock and zero-survivor
// proof. Exact contract for orchestration:
//
//   - Readable physical floor: AlreadyValid, no writes, no proof
//     needed, whatever the witness says. The physical value is the
//     fence (a pending witness above it is not a commit; a stale
//     witness below it, left by an old writer's advance, is adopted
//     upward by the next updateMinorFloor).
//   - Absent physical floor: AlreadyValid true legacy, no writes,
//     no proof — a pending witness alone never recreates a floor.
//   - Corrupt physical floor: evidence is resolved read-only
//     (witness / verified quarantine audit); none means
//     MinorFloorUnknownProvenanceError. With proof, the corrupt
//     artifact is preserved intact in a timestamped quarantine batch
//     (SHA-256-verified copy when readable, os.Link+os.SameFile
//     hardlink when unreadable; the original is NEVER renamed or
//     removed — older readers admit absence, so an absent window
//     would silently drop the fence). Unsupported shapes
//     (directory, symlink, missing, other) refuse safely with the
//     original untouched. The source identity is then re-verified
//     against raced changes, the witness is durably written at the
//     effective value, and the floor is atomically (durably)
//     replaced and re-read. A crash at any hook leaves either the
//     corrupt original at its path (old readers fail closed on
//     corrupt, never admit) or the replaced effective value.
//     Repair before any crossing/stop/stage decision that consumes
//     the committed floor; updateMinorFloor afterwards advances a
//     higher candidate through the normal path.
func RepairMinorFloor(dir string, opts MinorFloorRepairOptions) (MinorFloorRepairResult, error) {
	if dir == "" {
		return MinorFloorRepairResult{}, errors.New("minor floor repair: empty dashboard directory")
	}
	hooks := minorFloorCrashHooks{
		afterBackup:       opts.AfterBackup,
		afterWitnessWrite: opts.AfterWitnessWrite,
		afterReplacement:  opts.AfterReplacement,
	}.withDefaults()

	fileFloor, exists, readErr := ReadMinorFloor(dir)
	witness, witnessOK := readHighWaterWitness(dir)

	switch {
	case readErr == nil && exists:
		// Readable physical floor: it is the fence, full stop. A
		// pending witness above it never committed; a stale witness
		// below it (old writer advanced the file) is reconciled by
		// updateMinorFloor under the lock. No writes, no proof.
		return MinorFloorRepairResult{
			EffectiveFloor: fileFloor, HasEffectiveFloor: true,
			AlreadyValid: true, Source: MinorFloorEvidenceFloorFile,
		}, nil

	case readErr == nil && !exists:
		// Physically absent: true legacy for every reader, witness
		// or not. A pending witness alone never recreates a floor.
		return MinorFloorRepairResult{AlreadyValid: true}, nil

	default:
		// Corrupt or unreadable floor file: the repair path.
		ev, found := ResolveMinorFloorEvidence(dir)
		if !opts.ZeroProofVerified {
			recErr := &MinorFloorRecoveryRequiredError{Candidate: opts.CandidateVersion, Cause: readErr}
			if found {
				recErr.EffectiveFloor, recErr.HasEffectiveFloor = ev.Floor, true
			}
			return MinorFloorRepairResult{}, recErr
		}
		if !found {
			return MinorFloorRepairResult{}, &MinorFloorUnknownProvenanceError{
				Candidate: opts.CandidateVersion, Cause: readErr,
			}
		}
		effective := ev.Floor
		floorPath := filepath.Join(dir, MinorFloorFile)
		// Pin the corrupt source identity before backup so a raced
		// replacement (or disappearance) is detected before the
		// replacement rename and refused with the raced file intact.
		sourceInfo, err := os.Lstat(floorPath)
		if err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("backup corrupt minor floor: %w", err)
		}
		batch := newCutoverQuarantineBatch(dir, "minor-floor-recovery", opts.Now)
		meta := map[string]string{
			"floor":    effective.String(),
			"artifact": MinorFloorFile,
			"source":   string(ev.Source),
		}
		entry, err := backupCorruptFloorArtifact(batch, floorPath, meta)
		if err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("backup corrupt minor floor: %w", err)
		}
		if !entry.Verified {
			return MinorFloorRepairResult{}, fmt.Errorf("backup corrupt minor floor: %w: backup is not verified", ErrMinorFloorRecoveryRequired)
		}
		if err := runMinorFloorHook(hooks.afterBackup, dir); err != nil {
			return MinorFloorRepairResult{}, err
		}
		if err := verifyCorruptFloorSourceUnchanged(floorPath, sourceInfo, entry); err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: %w", err)
		}
		if !witnessOK || witness.Compare(effective) != 0 {
			if err := writeHighWaterWitness(dir, effective); err != nil {
				return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor witness: %w", err)
			}
			if err := runMinorFloorHook(hooks.afterWitnessWrite, dir); err != nil {
				return MinorFloorRepairResult{}, err
			}
		}
		if err := verifyCorruptFloorSourceUnchanged(floorPath, sourceInfo, entry); err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: %w", err)
		}
		if err := writeMinorFloorDurable(dir, effective); err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: %w", err)
		}
		if err := runMinorFloorHook(hooks.afterReplacement, dir); err != nil {
			return MinorFloorRepairResult{}, err
		}
		verify, verifyExists, verifyErr := ReadMinorFloor(dir)
		if verifyErr != nil || !verifyExists || verify.Compare(effective) != 0 {
			return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: verification failed: %v (floor %s, exists %v, err %v)", effective, verify, verifyExists, verifyErr)
		}
		return MinorFloorRepairResult{
			EffectiveFloor: effective, HasEffectiveFloor: true,
			Repaired: true, Source: ev.Source,
			BackupDest: entry.Dest, BatchDir: batch.Dir(),
			BackupVerified: entry.Verified, BackupMode: entry.VerifyMode,
		}, nil
	}
}

// backupCorruptFloorArtifact preserves the floor path's current bytes
// in the batch WITHOUT ever renaming or removing the original: older
// readers (v0.56.0 Go, Python launchers) admit absence as legacy and
// ignore the witness, so a rename-away would open a missing-floor
// window where the fence silently vanishes. A readable regular file
// is copied and SHA-256-verified (original stays for the atomic
// replacement); an unreadable regular file is hardlinked
// (os.Link + os.SameFile) — same inode, same bytes, no read needed,
// original still in place. Anything else — a directory squatting on
// the path, a symlink, a missing path, other file types — refuses
// safely: no backup is claimed, nothing is renamed or removed, and
// the caller must not replace the original.
func backupCorruptFloorArtifact(batch *wsquarantine.Batch, path string, meta map[string]string) (wsquarantine.Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return wsquarantine.Entry{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return wsquarantine.Entry{}, fmt.Errorf("%w: %s is not a regular file", wsquarantine.ErrUnsupportedArtifact, MinorFloorFile)
	}
	entry, copyErr := batch.BackupFile(path, MinorFloorFile, meta)
	if copyErr == nil {
		return entry, nil
	}
	// Unreadable (or otherwise uncopyable) regular file: preserve by
	// hardlink instead of failing the repair outright. The link needs
	// no read permission and leaves the original name untouched.
	return batch.HardlinkFile(path, MinorFloorFile, meta)
}

// verifyCorruptFloorSourceUnchanged re-stats the corrupt source and
// requires the same identity captured before backup (os.SameFile),
// plus — for copy-mode backups — a fresh hash equal to the recorded
// backup hash. A raced replacement, in-place resize, or disappearance
// fails here, before any floor rename, leaving the raced file intact
// for a fresh repair attempt. Hardlink-mode backups share the inode,
// so SameFile against the captured info is their identity proof.
func verifyCorruptFloorSourceUnchanged(path string, before os.FileInfo, entry wsquarantine.Entry) error {
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) {
		return fmt.Errorf("%w: %s changed during repair", ErrMinorFloorRecoveryRequired, MinorFloorFile)
	}
	if entry.VerifyMode == wsquarantine.VerifyCopySHA256 && entry.SHA256 != "" {
		sum, err := hashMinorFloorFile(path)
		if err != nil {
			return err
		}
		if sum != entry.SHA256 {
			return fmt.Errorf("%w: %s changed during repair", ErrMinorFloorRecoveryRequired, MinorFloorFile)
		}
	}
	return nil
}

func hashMinorFloorFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

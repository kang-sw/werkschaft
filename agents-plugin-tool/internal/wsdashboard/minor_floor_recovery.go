package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Minor-floor evidence and recovery.
//
// daemon-minor-floor records the highest daemon minor that has committed in
// this state directory. When that file is unreadable or malformed, recovery
// may reconstruct the fence only from trusted evidence of the historical
// high-water mark — never from guessing, and never by lowering it:
//
//   - Trusted: the write-ahead high-water witness
//     (daemon-minor-floor.highwater), durably written BEFORE every floor
//     write by updateMinorFloor, and verified quarantine audit records that
//     carry a reconstructed floor (see scanQuarantineFloorEvidence).
//   - Not trusted, alone or combined: a live endpoint file (it can be stale
//     or planted, and its mere presence does not prove a floor commit) and
//     a cutover intent marker whose floor never committed (by design it is
//     written before the floor advance, so it records an attempt, not a
//     commit). Neither is consulted here.
//   - True legacy: floor absent AND witness absent (or only a corrupt
//     witness). Pre-floor state directories admit exactly as before. A
//     valid witness with an absent floor is NOT legacy: the witness is the
//     fence (crash between witness and floor write, or a deleted floor).
//
// Evidence validity precise-to-the-writer: the witness is only written by
// binaries that implement updateMinorFloor's write-ahead order, with the
// candidate at write time. A witness therefore proves "a daemon at this
// minor passed floor admission and began its commit", for normal advances
// and for explicit --below-floor rollbacks alike (a rollback writes the
// witness down to the rollback target before lowering the floor, so a crash
// there leaves floor > witness and the max still fences at the old value).
// Binaries older than this code never wrote a witness; for their state
// directories the quarantine audit trail left by a repair is the only
// out-of-band evidence, and without either source a corrupt floor is
// genuinely unknowable and admission is refused (see
// MinorFloorUnknownProvenanceError).
//
// Compatibility: daemon-minor-floor keeps its exact plain "major.minor\n"
// format and the witness is an additional sibling file older binaries never
// read. Both are transparent (T0) to v0.56.0 readers/writers: the Go reader
// returns legacy-absent only when the floor file itself is absent, and the
// Python launcher (agents-plugin-wsflow/bin/ws-mcp-launcher.py
// read_daemon_minor_floor/parse_minor_floor) parses only the floor file.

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

// ResolveMinorFloorEvidence read-only resolves the trusted high-water mark
// for dir from the witness and verified quarantine audit records. It never
// consults the endpoint file or a cutover intent marker, and it writes
// nothing, so the unlocked Ensure path may use the result to decide consent
// or successor admission while the floor file itself is still corrupt.
// found is false when no trusted source exists; the caller then applies
// true-legacy or unknown-provenance rules based on whether the floor file
// is absent or corrupt.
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

// readHighWaterWitness reads the write-ahead witness. Absent, unreadable,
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
// Callers write it BEFORE the floor file so a crash can leave the witness
// ahead of the floor (safe: admission takes the max) but never behind a
// floor advance it should have witnessed.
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
	// refuses to WRITE anything (backup move, witness, floor) without it;
	// read-only no-op results (already valid, true legacy) need no proof.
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
	// Repaired reports a floor-file or witness write happened.
	Repaired bool
	// AlreadyValid reports the floor needed no reconstruction (a valid
	// floor at the effective value, or true legacy absence).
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

// RepairMinorFloor reconstructs a corrupt, unreadable, stale, or missing
// minor floor from trusted evidence under the caller's lock and
// zero-survivor proof. Ordering for the corrupt case, which never exposes
// a missing-floor admission window:
//
//  1. Evidence is resolved read-only (witness / quarantine audit). No
//     evidence anywhere means MinorFloorUnknownProvenanceError — the fence
//     is never reset, lowered, or guessed.
//  2. The corrupt artifact is preserved intact in a timestamped quarantine
//     batch: a SHA-256-verified copy when readable (original stays until
//     replacement), otherwise a rename move (unreadable files and
//     directories preserve by rename; a symlink moves as a link). The
//     audit entry records the reconstructed floor, so the audit itself
//     becomes evidence from this instant on.
//  3. The witness is durably written (when not already at the effective
//     value) BEFORE the floor replacement.
//  4. The floor is atomically replaced with the effective value and
//     re-read for verification.
//
// A crash after step 2 (copy path) leaves the corrupt original in place; a
// crash after a rename leaves the floor absent but the witness/audit
// evidence resolves it as non-legacy. Every step is idempotent: a retry
// re-resolves the same effective floor and completes the repair.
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

	requireZeroProof := func(effective MinorVersion, hasEffective bool) error {
		if opts.ZeroProofVerified {
			return nil
		}
		return &MinorFloorRecoveryRequiredError{
			EffectiveFloor: effective, HasEffectiveFloor: hasEffective,
			Candidate: opts.CandidateVersion, Cause: readErr,
		}
	}

	switch {
	case readErr == nil && exists:
		// Valid floor file. The effective fence is the max of file and
		// witness; repair only backfills a missing/stale witness or
		// raises a stale file to a higher trusted witness (crash window
		// of the write-ahead order). Content is never lowered here.
		effective := fileFloor
		source := MinorFloorEvidenceFloorFile
		if witnessOK && witness.Compare(effective) > 0 {
			effective, source = witness, MinorFloorEvidenceWitness
		}
		needsWitness := !witnessOK || witness.Compare(effective) < 0
		needsFloor := fileFloor.Compare(effective) < 0
		if !needsWitness && !needsFloor {
			return MinorFloorRepairResult{
				EffectiveFloor: effective, HasEffectiveFloor: true,
				AlreadyValid: true, Source: source,
			}, nil
		}
		if err := requireZeroProof(effective, true); err != nil {
			return MinorFloorRepairResult{}, err
		}
		if needsWitness {
			if err := writeHighWaterWitness(dir, effective); err != nil {
				return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor witness: %w", err)
			}
			if err := runMinorFloorHook(hooks.afterWitnessWrite, dir); err != nil {
				return MinorFloorRepairResult{}, err
			}
		}
		if needsFloor {
			if err := writePrivateFile(dir, MinorFloorFile, []byte(effective.String()+"\n")); err != nil {
				return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: %w", err)
			}
			if err := runMinorFloorHook(hooks.afterReplacement, dir); err != nil {
				return MinorFloorRepairResult{}, err
			}
		}
		return MinorFloorRepairResult{
			EffectiveFloor: effective, HasEffectiveFloor: true,
			Repaired: true, Source: source,
		}, nil

	case readErr == nil && !exists:
		if !witnessOK {
			// True legacy: no floor was ever committed here.
			return MinorFloorRepairResult{AlreadyValid: true}, nil
		}
		// Absent floor with a trusted witness: recreate the fence the
		// witness proves (deleted floor, or crash after a rename during
		// an earlier repair). The witness is already durable; this
		// write only restores the file it witnessed.
		if err := requireZeroProof(witness, true); err != nil {
			return MinorFloorRepairResult{}, err
		}
		if err := writePrivateFile(dir, MinorFloorFile, []byte(witness.String()+"\n")); err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor: %w", err)
		}
		if err := runMinorFloorHook(hooks.afterReplacement, dir); err != nil {
			return MinorFloorRepairResult{}, err
		}
		return MinorFloorRepairResult{
			EffectiveFloor: witness, HasEffectiveFloor: true,
			Repaired: true, Source: MinorFloorEvidenceWitness,
		}, nil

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
		batch := newCutoverQuarantineBatch(dir, "minor-floor-recovery", opts.Now)
		meta := map[string]string{
			"floor":    effective.String(),
			"artifact": MinorFloorFile,
			"source":   string(ev.Source),
		}
		entry, err := backupCorruptFloorArtifact(batch, filepath.Join(dir, MinorFloorFile), meta)
		if err != nil {
			return MinorFloorRepairResult{}, fmt.Errorf("backup corrupt minor floor: %w", err)
		}
		if err := runMinorFloorHook(hooks.afterBackup, dir); err != nil {
			return MinorFloorRepairResult{}, err
		}
		if !witnessOK || witness.Compare(effective) != 0 {
			if err := writeHighWaterWitness(dir, effective); err != nil {
				return MinorFloorRepairResult{}, fmt.Errorf("repair minor floor witness: %w", err)
			}
			if err := runMinorFloorHook(hooks.afterWitnessWrite, dir); err != nil {
				return MinorFloorRepairResult{}, err
			}
		}
		if err := writePrivateFile(dir, MinorFloorFile, []byte(effective.String()+"\n")); err != nil {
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

// backupCorruptFloorArtifact preserves the current floor path intact in the
// batch. A readable regular file is copied and hash-verified (the original
// stays in place for the atomic replacement). Anything that cannot be
// copied — an unreadable regular file, a directory squatting on the floor
// path, or a symlink — is preserved by rename, which needs no read
// permission and moves links as links. If the path vanished between the
// failed read and the backup, there is nothing to preserve and the caller
// proceeds to write the effective floor.
func backupCorruptFloorArtifact(batch *wsquarantine.Batch, path string, meta map[string]string) (wsquarantine.Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return wsquarantine.Entry{Kind: wsquarantine.KindFile, Verified: true, VerifyMode: wsquarantine.VerifyRename, Meta: meta}, nil
		}
		return wsquarantine.Entry{}, err
	}
	if info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		entry, copyErr := batch.BackupFile(path, MinorFloorFile, meta)
		if copyErr == nil {
			return entry, nil
		}
		// Unreadable (or otherwise uncopyable) regular file: preserve by
		// rename instead of failing the repair outright.
		return batch.AddFile(path, meta)
	}
	return batch.AddFile(path, meta)
}

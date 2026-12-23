package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsquarantine"
)

func writeTestWitness(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, MinorFloorHighWaterFile), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestWitness(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, MinorFloorHighWaterFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMinorFloorWitnessWriteAheadAndCrashHooks(t *testing.T) {
	t.Run("advance writes witness then floor", func(t *testing.T) {
		dir := t.TempDir()
		if err := updateMinorFloor(dir, "0.52.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		if got := readTestWitness(t, dir); got != "0.52\n" {
			t.Fatalf("witness = %q, want 0.52\\n", got)
		}
		if got := readTestMinorFloor(t, dir); got != "0.52\n" {
			t.Fatalf("floor = %q, want 0.52\\n", got)
		}
	})

	t.Run("crash after witness leaves a pending witness only, never a fence", func(t *testing.T) {
		dir := t.TempDir()
		crash := errors.New("crash after witness")
		minorFloorHooks = minorFloorCrashHooks{
			afterWitnessWrite: func(string) error { return crash },
		}
		defer func() { minorFloorHooks = minorFloorCrashHooks{} }()

		err := updateMinorFloor(dir, "0.52.0", MinorVersion{}, false, false)
		if !errors.Is(err, crash) {
			t.Fatalf("updateMinorFloor err = %v, want crash", err)
		}
		minorFloorHooks = minorFloorCrashHooks{}
		if _, statErr := os.Stat(filepath.Join(dir, MinorFloorFile)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("floor written despite witness crash (stat err %v)", statErr)
		}
		if got := readTestWitness(t, dir); got != "0.52\n" {
			t.Fatalf("witness = %q, want durable pending 0.52\\n", got)
		}
		// The pending witness alone never fences: the physical floor
		// is absent (true legacy for old and new readers alike), so a
		// lower candidate is admitted and commits its own floor.
		if err := CheckMinorFloor(dir, "0.51.9", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.51.9) under pending witness = %v, want legacy admit", err)
		}
		if _, hasPhysical, err := checkMinorFloorForIntent(dir, "0.51.9", StartIntentAbsence, false); err != nil || hasPhysical {
			t.Fatalf("checkMinorFloorForIntent = (hasPhysical=%v, %v), want physical-pair (false, nil)", hasPhysical, err)
		}
	})

	t.Run("crash after floor write keeps committed fence", func(t *testing.T) {
		dir := t.TempDir()
		if err := updateMinorFloor(dir, "0.51.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		crash := errors.New("crash after floor")
		err := updateMinorFloorWithHooks(dir, "0.52.0", MinorVersion{Major: 0, Minor: 51}, true, false, minorFloorCrashHooks{
			afterFloorWrite: func(string) error { return crash },
		})
		if !errors.Is(err, crash) {
			t.Fatalf("updateMinorFloor err = %v, want crash", err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.52\n" {
			t.Fatalf("floor = %q, want committed 0.52\\n", got)
		}
		if got := readTestWitness(t, dir); got != "0.52\n" {
			t.Fatalf("witness = %q, want 0.52\\n", got)
		}
	})

	t.Run("pending advance witness over a valid floor never blocks or commits", func(t *testing.T) {
		dir := t.TempDir()
		if err := updateMinorFloor(dir, "0.51.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		crash := errors.New("crash after pending witness")
		err := updateMinorFloorWithHooks(dir, "0.52.0", MinorVersion{Major: 0, Minor: 51}, true, false, minorFloorCrashHooks{
			afterWitnessWrite: func(string) error { return crash },
		})
		if !errors.Is(err, crash) {
			t.Fatalf("updateMinorFloor err = %v, want crash", err)
		}
		// Physical floor (0.51) governs: 0.51 admitted, crossing into
		// 0.56 still computed from the physical pair, and a same-minor
		// start reconciles the pending witness back to 0.51.
		if got := readTestMinorFloor(t, dir); got != "0.51\n" {
			t.Fatalf("floor = %q, want uncommitted 0.51\\n", got)
		}
		if err := CheckMinorFloor(dir, "0.51.9", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.51.9) = %v, want admit from physical floor", err)
		}
		floor, hasFloor, err := checkMinorFloorForIntent(dir, "0.56.0", StartIntentAbsence, false)
		if err != nil || !hasFloor || floor != (MinorVersion{Major: 0, Minor: 51}) {
			t.Fatalf("checkMinorFloorForIntent(0.56.0) = (%v, %v, %v), want physical 0.51", floor, hasFloor, err)
		}
		if !firstHolderCutoverCrossing("0.56.0", floor, hasFloor) {
			t.Fatal("pending witness suppressed the 0.56 crossing")
		}
		if err := updateMinorFloor(dir, "0.51.9", floor, hasFloor, false); err != nil {
			t.Fatal(err)
		}
		if got := readTestWitness(t, dir); got != "0.51\n" {
			t.Fatalf("witness after same-minor reconcile = %q, want 0.51\\n", got)
		}
	})

	t.Run("rollback crash after floor preserves the old fence as evidence", func(t *testing.T) {
		dir := t.TempDir()
		if err := updateMinorFloor(dir, "0.52.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		crash := errors.New("crash after rollback floor")
		err := updateMinorFloorWithHooks(dir, "0.51.9", MinorVersion{Major: 0, Minor: 52}, true, true, minorFloorCrashHooks{
			afterFloorWrite: func(string) error { return crash },
		})
		if !errors.Is(err, crash) {
			t.Fatalf("updateMinorFloor err = %v, want crash", err)
		}
		// Floor-first rollback: the physical floor committed 0.51 and
		// governs admission, while the witness still carries the old
		// 0.52 fence as reconstruction evidence (never the lowered
		// pre-commit witness the old ordering left behind).
		if got := readTestMinorFloor(t, dir); got != "0.51\n" {
			t.Fatalf("floor = %q, want committed rollback 0.51\\n", got)
		}
		if got := readTestWitness(t, dir); got != "0.52\n" {
			t.Fatalf("witness = %q, want preserved fence 0.52\\n", got)
		}
		if err := CheckMinorFloor(dir, "0.51.9", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.51.9) = %v, want admit from committed rollback", err)
		}
		if err := updateMinorFloor(dir, "0.51.9", MinorVersion{Major: 0, Minor: 51}, true, false); err != nil {
			t.Fatal(err)
		}
		if got := readTestWitness(t, dir); got != "0.51\n" {
			t.Fatalf("witness after reconcile = %q, want 0.51\\n", got)
		}
	})

	t.Run("stale witness below an old-writer-advanced floor is adopted upward", func(t *testing.T) {
		dir := t.TempDir()
		// Old writer (ignores the witness) advanced the physical
		// floor to 0.56; the witness still says 0.55.
		writeTestMinorFloor(t, dir, "0.56\n")
		writeTestWitness(t, dir, "0.55\n")
		if err := CheckMinorFloor(dir, "0.55.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
			t.Fatalf("CheckMinorFloor(0.55.9) = %v, want refusal from physical 0.56", err)
		}
		if err := updateMinorFloor(dir, "0.56.1", MinorVersion{Major: 0, Minor: 56}, true, false); err != nil {
			t.Fatal(err)
		}
		if got := readTestWitness(t, dir); got != "0.56\n" {
			t.Fatalf("witness = %q, want reconciled upward to physical 0.56\\n", got)
		}
	})
}

func TestMinorFloorAbsentPendingWitnessIsLegacy(t *testing.T) {
	t.Run("valid pending witness does not fence an absent floor", func(t *testing.T) {
		dir := t.TempDir()
		writeTestWitness(t, dir, "0.56\n")
		// Identical to every older reader: absent physical floor is
		// true legacy (the witness is ignored), so a lower candidate
		// admits and its own commit becomes the fence.
		if err := CheckMinorFloor(dir, "0.55.9", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.55.9) = %v, want legacy admit", err)
		}
		if err := CheckMinorFloor(dir, "0.56.1", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.56.1) = %v, want admit", err)
		}
		state := ReadMinorFloorState(dir)
		if state.HasPhysical || state.PhysicalError != nil || !state.HasWitness {
			t.Fatalf("state = %+v, want absent physical with witness hint", state)
		}
		if _, hasFence := state.EffectiveFloor(); hasFence {
			t.Fatalf("state EffectiveFloor fenced an absent floor: %+v", state)
		}
		// Repair is a no-proof no-op for true legacy absence.
		result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{})
		if err != nil || !result.AlreadyValid || result.HasEffectiveFloor {
			t.Fatalf("RepairMinorFloor(absent+witness) = %+v, %v, want AlreadyValid legacy", result, err)
		}
	})

	t.Run("corrupt witness with absent floor stays true legacy", func(t *testing.T) {
		dir := t.TempDir()
		writeTestWitness(t, dir, "junk\n")
		if err := CheckMinorFloor(dir, "0.51.0", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor under corrupt witness = %v, want legacy admit", err)
		}
	})
}

func TestMinorFloorCorruptWithWitnessEvidenceAdmission(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "garbage\n")
	writeTestWitness(t, dir, "0.56\n")

	if err := CheckMinorFloor(dir, "0.55.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
		t.Fatalf("CheckMinorFloor(0.55.9) = %v, want ErrBelowMinorFloor from evidence", err)
	}
	if err := CheckMinorFloor(dir, "0.56.0", StartIntentAbsence, false); err != nil {
		t.Fatalf("CheckMinorFloor(0.56.0) = %v, want early admit from evidence", err)
	}
	if err := CheckMinorFloor(dir, "0.55.9", StartIntentAbsence, true); err != nil {
		t.Fatalf("CheckMinorFloor(0.55.9, belowFloor) = %v, want early admit for explicit rollback consent", err)
	}
	// Admission on evidence never masquerades as a physical commit:
	// the returned pair is (zero, false) so crossing/intent handling
	// cannot treat the corrupt file as committed.
	if floor, hasPhysical, err := checkMinorFloorForIntent(dir, "0.56.0", StartIntentAbsence, false); err != nil || hasPhysical || floor != (MinorVersion{}) {
		t.Fatalf("checkMinorFloorForIntent(corrupt+evidence) = (%v, %v, %v), want physical (zero, false, nil)", floor, hasPhysical, err)
	}
	state := ReadMinorFloorState(dir)
	if state.HasPhysical || state.PhysicalError == nil || !state.HasEvidence || state.Evidence != (MinorVersion{Major: 0, Minor: 56}) {
		t.Fatalf("state = %+v, want corrupt physical with 0.56 evidence", state)
	}
	// Locked floor update must still refuse to overwrite the corrupt file:
	// repair (verified backup, then replacement) is the only such path.
	err := updateMinorFloor(dir, "0.55.9", MinorVersion{Major: 0, Minor: 56}, true, true)
	if !errors.Is(err, ErrMinorFloorRecoveryRequired) {
		t.Fatalf("updateMinorFloor(corrupt) = %v, want ErrMinorFloorRecoveryRequired", err)
	}
	if got := readTestMinorFloor(t, dir); got != "garbage\n" {
		t.Fatalf("corrupt floor changed: %q", got)
	}
}

func TestMinorFloorUnknownProvenanceRejectsEndpointAndIntent(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "garbage\n")
	// A committed-looking endpoint and an uncommitted cutover intent are
	// both present; neither is trusted evidence of the high-water mark.
	if err := os.WriteFile(filepath.Join(dir, endpointFileName), []byte(`{"version":"0.57.0"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.56",
		AgentIDs:      []string{"abc123"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, below := range []bool{false, true} {
		err := CheckMinorFloor(dir, "0.56.0", StartIntentAbsence, below)
		if !errors.Is(err, ErrMinorFloorUnknownProvenance) {
			t.Fatalf("CheckMinorFloor(belowFloor=%v) = %v, want ErrMinorFloorUnknownProvenance", below, err)
		}
		if !errors.Is(err, ErrMinorFloorUnknownProvenance) || errors.Is(err, ErrBelowMinorFloor) {
			t.Fatalf("typed error misclassified: %v", err)
		}
		msg := err.Error()
		for _, want := range []string{"highest daemon minor", "update this plugin", "--below-floor cannot bypass"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("unknown-provenance guidance missing %q: %s", want, msg)
			}
		}
	}
}

func TestMinorFloorRepairRequiresZeroProofAndPreservesCorrupt(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "junk\n")
	writeTestWitness(t, dir, "0.56\n")

	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{CandidateVersion: "0.56.0"})
	if !errors.Is(err, ErrMinorFloorRecoveryRequired) {
		t.Fatalf("RepairMinorFloor without zero proof = %+v, %v, want RecoveryRequired", result, err)
	}
	var recErr *MinorFloorRecoveryRequiredError
	if !errors.As(err, &recErr) || !recErr.HasEffectiveFloor || recErr.EffectiveFloor != (MinorVersion{Major: 0, Minor: 56}) {
		t.Fatalf("recovery error = %+v, want effective floor 0.56 attached", err)
	}
	if got := readTestMinorFloor(t, dir); got != "junk\n" {
		t.Fatalf("floor changed without zero proof: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, wsquarantine.DirName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("quarantine created without zero proof (stat err %v)", statErr)
	}

	result, err = RepairMinorFloor(dir, MinorFloorRepairOptions{
		CandidateVersion:  "0.56.0",
		ZeroProofVerified: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Repaired || result.EffectiveFloor != (MinorVersion{Major: 0, Minor: 56}) ||
		result.Source != MinorFloorEvidenceWitness || !result.BackupVerified {
		t.Fatalf("repair result = %+v", result)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("repaired floor = %q, want 0.56\\n", got)
	}
	if got := readTestWitness(t, dir); got != "0.56\n" {
		t.Fatalf("witness = %q, want 0.56\\n", got)
	}
	backupPath := filepath.Join(result.BatchDir, filepath.FromSlash(result.BackupDest))
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "junk\n" {
		t.Fatalf("preserved corrupt floor = %q, want intact %q", raw, "junk\n")
	}
	auditRaw, err := os.ReadFile(filepath.Join(result.BatchDir, wsquarantine.AuditFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(auditRaw), `"floor":"0.56"`) {
		t.Fatalf("audit missing floor evidence: %s", auditRaw)
	}
}

func TestMinorFloorRepairCrashAfterBackupKeepsOriginal(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "junk\n")
	writeTestWitness(t, dir, "0.56\n")
	crash := errors.New("crash after backup")

	_, err := RepairMinorFloor(dir, MinorFloorRepairOptions{
		ZeroProofVerified: true,
		AfterBackup:       func(string) error { return crash },
	})
	if !errors.Is(err, crash) {
		t.Fatalf("RepairMinorFloor err = %v, want crash", err)
	}
	// Verified-copy path: the corrupt original is still in place.
	if got := readTestMinorFloor(t, dir); got != "junk\n" {
		t.Fatalf("floor after crash = %q, want untouched corrupt original", got)
	}

	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
	if err != nil {
		t.Fatalf("retry repair: %v", err)
	}
	if !result.Repaired {
		t.Fatalf("retry result = %+v, want repaired", result)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor after retry = %q, want 0.56\\n", got)
	}
}

func TestMinorFloorRepairDirectoryAndUnreadableFloor(t *testing.T) {
	t.Run("directory squatting on the floor path refuses safely, original intact", func(t *testing.T) {
		dir := t.TempDir()
		floorPath := filepath.Join(dir, MinorFloorFile)
		if err := os.Mkdir(floorPath, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(floorPath, "marker"), []byte("inside"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeTestWitness(t, dir, "0.56\n")

		// A directory cannot be copy- or hardlink-backed, and the
		// original must never be renamed/removed to make room (older
		// readers would see absence and admit). Refuse safely.
		_, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
		if err == nil {
			t.Fatal("repair of directory floor succeeded, want safe refusal")
		}
		info, statErr := os.Lstat(floorPath)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("floor path after refused repair = (%v, %v), want intact directory", info, statErr)
		}
		raw, err := os.ReadFile(filepath.Join(floorPath, "marker"))
		if err != nil {
			t.Fatalf("quarantined directory lost its content: %v", err)
		}
		if string(raw) != "inside" {
			t.Fatalf("marker after refused repair = %q, want intact", raw)
		}
	})

	t.Run("unreadable regular floor is hardlink-preserved and raw path exists at every hook", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("chmod-based unreadability is POSIX-only")
		}
		dir := t.TempDir()
		floorPath := filepath.Join(dir, MinorFloorFile)
		writeTestMinorFloor(t, dir, "unreadable-junk\n")
		if err := os.Chmod(floorPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(floorPath, 0o600) })
		writeTestWitness(t, dir, "0.56\n")

		// Old-reader invariant at every crash hook: the raw floor
		// path exists (never a manufactured absence window), first
		// with the corrupt original bytes, finally with the
		// replacement. Lstat is used because the file is unreadable.
		rawExists := func(hookDir string) error {
			if _, err := os.Lstat(filepath.Join(hookDir, MinorFloorFile)); err != nil {
				return err
			}
			return nil
		}
		result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{
			ZeroProofVerified: true,
			AfterBackup:       rawExists,
			AfterWitnessWrite: rawExists,
			AfterReplacement:  rawExists,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.BackupMode != wsquarantine.VerifyHardlink || !result.BackupVerified {
			t.Fatalf("repair result = %+v, want hardlink-verified backup", result)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("repaired floor = %q, want 0.56\\n", got)
		}
		backupPath := filepath.Join(result.BatchDir, filepath.FromSlash(result.BackupDest))
		if err := os.Chmod(backupPath, 0o600); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != "unreadable-junk\n" {
			t.Fatalf("preserved unreadable floor = %q, want intact", raw)
		}
	})
}

func TestMinorFloorRepairUnknownProvenanceKeepsFloorAndCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "junk\n")

	_, err := RepairMinorFloor(dir, MinorFloorRepairOptions{
		CandidateVersion:  "0.56.0",
		ZeroProofVerified: true,
	})
	if !errors.Is(err, ErrMinorFloorUnknownProvenance) {
		t.Fatalf("RepairMinorFloor err = %v, want unknown provenance", err)
	}
	if got := readTestMinorFloor(t, dir); got != "junk\n" {
		t.Fatalf("floor changed on unknown provenance: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, wsquarantine.DirName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("quarantine created for unrepairable floor (stat err %v)", statErr)
	}
}

func TestMinorFloorRepairValidFloorNeedsNoProofAndUpdateReconciles(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	floorPath := filepath.Join(dir, MinorFloorFile)
	oldTime := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(floorPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// A readable physical floor needs no reconstruction and no
	// process proof, even with the witness missing: same-minor
	// unchanged healthy starts must never census processes.
	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{})
	if err != nil {
		t.Fatalf("RepairMinorFloor(valid, no proof) = %v, want nil", err)
	}
	if !result.AlreadyValid || result.Repaired || result.EffectiveFloor != (MinorVersion{Major: 0, Minor: 55}) {
		t.Fatalf("result = %+v, want AlreadyValid physical 0.55", result)
	}
	if _, statErr := os.Stat(filepath.Join(dir, MinorFloorHighWaterFile)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("repair wrote a witness (stat err %v), want updateMinorFloor to own reconciliation", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(dir, wsquarantine.DirName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("repair created quarantine for a valid floor (stat err %v)", statErr)
	}
	// The locked routine update backfills the witness without
	// rewriting the unchanged physical floor file.
	if err := updateMinorFloor(dir, "0.55.3", MinorVersion{Major: 0, Minor: 55}, true, false); err != nil {
		t.Fatal(err)
	}
	if got := readTestWitness(t, dir); got != "0.55\n" {
		t.Fatalf("backfilled witness = %q, want 0.55\\n", got)
	}
	st, err := os.Stat(floorPath)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(oldTime) {
		t.Fatalf("same-minor update rewrote %s (mtime %v != %v)", MinorFloorFile, st.ModTime(), oldTime)
	}
}

func TestMinorFloorQuarantineAuditEvidence(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "junk\n")
	writeTestWitness(t, dir, "0.57\n")
	if _, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true}); err != nil {
		t.Fatal(err)
	}

	// Simulate a pre-witness-era loss: witness gone, floor corrupt again.
	// The verified quarantine audit from the first repair is the evidence.
	if err := os.Remove(filepath.Join(dir, MinorFloorHighWaterFile)); err != nil {
		t.Fatal(err)
	}
	writeTestMinorFloor(t, dir, "junk-again\n")
	if err := CheckMinorFloor(dir, "0.56.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
		t.Fatalf("CheckMinorFloor(0.56.9) = %v, want ErrBelowMinorFloor from audit evidence", err)
	}

	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source != MinorFloorEvidenceQuarantineAudit {
		t.Fatalf("repair source = %q, want quarantine-audit", result.Source)
	}
	if got := readTestMinorFloor(t, dir); got != "0.57\n" {
		t.Fatalf("repaired floor = %q, want 0.57\\n", got)
	}
	if got := readTestWitness(t, dir); got != "0.57\n" {
		t.Fatalf("rewritten witness = %q, want 0.57\\n", got)
	}
}

func TestMinorFloorRollbackPersistsThroughWitness(t *testing.T) {
	dir := t.TempDir()
	if err := updateMinorFloor(dir, "0.52.0", MinorVersion{}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := updateMinorFloor(dir, "0.51.9", MinorVersion{Major: 0, Minor: 52}, true, true); err != nil {
		t.Fatal(err)
	}
	if got := readTestMinorFloor(t, dir); got != "0.51\n" {
		t.Fatalf("floor after rollback = %q, want 0.51\\n", got)
	}
	if got := readTestWitness(t, dir); got != "0.51\n" {
		t.Fatalf("witness after rollback = %q, want explicit rollback target 0.51\\n", got)
	}
	if err := CheckMinorFloor(dir, "0.51.9", StartIntentAbsence, false); err != nil {
		t.Fatalf("CheckMinorFloor(0.51.9 after rollback) = %v, want admit", err)
	}
	if err := CheckMinorFloor(dir, "0.50.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
		t.Fatalf("CheckMinorFloor(0.50.9) = %v, want ErrBelowMinorFloor", err)
	}
}

// TestMinorFloorRepairRefusesRacedSourceChange proves the replacement
// rename is identity-checked against the backed-up source: a writer
// racing the repair (simulated at the after-backup hook by atomically
// replacing the floor file) makes repair refuse with the raced file
// intact and no witness written yet.
func TestMinorFloorRepairRefusesRacedSourceChange(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "junk\n")
	writeTestWitness(t, dir, "0.57\n")
	if _, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true}); err != nil {
		t.Fatal(err)
	}
	// Second corruption era: witness gone, audit is the evidence.
	if err := os.Remove(filepath.Join(dir, MinorFloorHighWaterFile)); err != nil {
		t.Fatal(err)
	}
	writeTestMinorFloor(t, dir, "junk-again\n")
	floorPath := filepath.Join(dir, MinorFloorFile)
	raceReplace := func(string) error {
		tmp := floorPath + ".raced.tmp"
		if err := os.WriteFile(tmp, []byte("raced\n"), 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, floorPath)
	}
	_, err := RepairMinorFloor(dir, MinorFloorRepairOptions{
		ZeroProofVerified: true,
		AfterBackup:       raceReplace,
	})
	if !errors.Is(err, ErrMinorFloorRecoveryRequired) {
		t.Fatalf("RepairMinorFloor(raced) = %v, want RecoveryRequired refusal", err)
	}
	if got := readTestMinorFloor(t, dir); got != "raced\n" {
		t.Fatalf("floor after refused repair = %q, want raced bytes intact", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, MinorFloorHighWaterFile)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("witness written despite raced-source refusal (stat err %v)", statErr)
	}
	// A fresh repair attempt against the raced bytes now succeeds
	// (the audit evidence still resolves the same fence).
	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
	if err != nil {
		t.Fatalf("retry repair: %v", err)
	}
	if !result.Repaired || result.EffectiveFloor != (MinorVersion{Major: 0, Minor: 57}) {
		t.Fatalf("retry result = %+v, want repaired at 0.57", result)
	}
}

// TestMinorFloorUnverifiedAuditLinesNotTrusted proves quarantine
// audit evidence is only as good as its preserved artifact: planted,
// hash-mismatched, unverified, and non-newline-terminated (torn)
// audit lines never establish a fence.
func TestMinorFloorUnverifiedAuditLinesNotTrusted(t *testing.T) {
	const backupContent = "junk-content"
	sum := sha256.Sum256([]byte(backupContent))
	genuine := wsquarantine.Entry{
		Kind: wsquarantine.KindBackup, Name: MinorFloorFile,
		Source: filepath.Join("state", MinorFloorFile), Dest: "backups/" + MinorFloorFile,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(backupContent)),
		Verified: true, VerifyMode: wsquarantine.VerifyCopySHA256,
		Meta: map[string]string{"floor": "0.57", "artifact": MinorFloorFile},
	}
	cases := []struct {
		name    string
		entry   wsquarantine.Entry
		backup  *string
		newline bool
	}{
		{name: "arbitrary verified line without artifact", entry: genuine, backup: nil, newline: true},
		{name: "verified line with hash-mismatched artifact", entry: genuine, backup: strPtr("XXXX-content"), newline: true},
		{name: "genuine line without trailing newline", entry: genuine, backup: strPtr(backupContent), newline: false},
		{name: "unverified line with genuine artifact", entry: auditEntryWithVerified(genuine, false), backup: strPtr(backupContent), newline: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "junk\n")
			batchDir := filepath.Join(dir, wsquarantine.DirName, "planted-batch")
			if tc.backup != nil {
				backupPath := filepath.Join(batchDir, "backups", MinorFloorFile)
				if err := os.MkdirAll(filepath.Dir(backupPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(backupPath, []byte(*tc.backup), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(batchDir, 0o700); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(tc.entry)
			if err != nil {
				t.Fatal(err)
			}
			line := string(raw)
			if tc.newline {
				line += "\n"
			}
			if err := os.WriteFile(filepath.Join(batchDir, wsquarantine.AuditFileName), []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := CheckMinorFloor(dir, "0.56.0", StartIntentAbsence, false); !errors.Is(err, ErrMinorFloorUnknownProvenance) {
				t.Fatalf("CheckMinorFloor = %v, want unknown provenance (planted audit must not fence)", err)
			}
		})
	}
}

func auditEntryWithVerified(e wsquarantine.Entry, verified bool) wsquarantine.Entry {
	e.Verified = verified
	return e
}

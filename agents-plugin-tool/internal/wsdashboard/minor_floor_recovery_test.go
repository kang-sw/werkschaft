package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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

	t.Run("crash after witness leaves witness as the fence and no floor", func(t *testing.T) {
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
			t.Fatalf("witness = %q, want durable 0.52\\n", got)
		}
		// The witness alone fences the next lower candidate.
		if err := CheckMinorFloor(dir, "0.51.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
			t.Fatalf("CheckMinorFloor(0.51.9) = %v, want ErrBelowMinorFloor", err)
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
}

func TestMinorFloorAbsentWithWitnessIsNotLegacy(t *testing.T) {
	t.Run("valid witness fences an absent floor", func(t *testing.T) {
		dir := t.TempDir()
		writeTestWitness(t, dir, "0.56\n")
		if err := CheckMinorFloor(dir, "0.55.9", StartIntentAbsence, false); !errors.Is(err, ErrBelowMinorFloor) {
			t.Fatalf("CheckMinorFloor(0.55.9) = %v, want ErrBelowMinorFloor", err)
		}
		if err := CheckMinorFloor(dir, "0.56.1", StartIntentAbsence, false); err != nil {
			t.Fatalf("CheckMinorFloor(0.56.1) = %v, want admit", err)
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
	t.Run("directory squatting on the floor path moves intact", func(t *testing.T) {
		dir := t.TempDir()
		floorPath := filepath.Join(dir, MinorFloorFile)
		if err := os.Mkdir(floorPath, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(floorPath, "marker"), []byte("inside"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeTestWitness(t, dir, "0.56\n")

		result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("repaired floor = %q, want 0.56\\n", got)
		}
		backupPath := filepath.Join(result.BatchDir, filepath.FromSlash(result.BackupDest))
		raw, err := os.ReadFile(filepath.Join(backupPath, "marker"))
		if err != nil {
			t.Fatalf("quarantined directory lost its content: %v", err)
		}
		if string(raw) != "inside" {
			t.Fatalf("quarantined marker = %q", raw)
		}
	})

	t.Run("unreadable regular floor is preserved", func(t *testing.T) {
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

		result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
		if err != nil {
			t.Fatal(err)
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

func TestMinorFloorRepairValidFloorBackfillsWitness(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")

	_, err := RepairMinorFloor(dir, MinorFloorRepairOptions{})
	if !errors.Is(err, ErrMinorFloorRecoveryRequired) {
		t.Fatalf("backfill without zero proof = %v, want RecoveryRequired", err)
	}
	result, err := RepairMinorFloor(dir, MinorFloorRepairOptions{ZeroProofVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Repaired || result.AlreadyValid {
		t.Fatalf("result = %+v, want witness backfill repair", result)
	}
	if got := readTestWitness(t, dir); got != "0.55\n" {
		t.Fatalf("backfilled witness = %q, want 0.55\\n", got)
	}
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor = %q, want unchanged 0.55\\n", got)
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

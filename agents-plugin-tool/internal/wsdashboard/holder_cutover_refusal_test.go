package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestHolderCutoverRefusalClassificationAndHints(t *testing.T) {
	activeErr := fmt.Errorf("holder child is still running: %w", ErrCutoverHoldersActive)
	recordsErr := fmt.Errorf("unresolved row: %w", ErrCutoverRecordsUnresolved)
	genericErr := errors.New("store unreadable")

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"generic", genericErr, ""},
		{"holders active", activeErr, "cutover_holders_active"},
		{"records unresolved", recordsErr, "cutover_records_unresolved"},
		{"both sentinels fail closed", fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, ErrCutoverHoldersActive), "cutover_records_unresolved"},
	} {
		if got := CutoverReason(tc.err); got != tc.want {
			t.Errorf("CutoverReason(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	classified := classifyCutoverError(genericErr)
	if !errors.Is(classified, ErrCutoverRecordsUnresolved) || errors.Is(classified, ErrCutoverHoldersActive) {
		t.Fatalf("generic error classified as %v, want records-unresolved only", classified)
	}
	if got := classifyCutoverError(activeErr); !errors.Is(got, ErrCutoverHoldersActive) {
		t.Fatalf("active error reclassified as %v", got)
	}
	// Hosted-exec running rows are the recoverable dead-holder case: they
	// classify holders-active (consent-requesting), never unresolved.
	execRunningErr := fmt.Errorf("hosted exec: %w", execjob.ErrCutoverRunning)
	classifiedExec := classifyCutoverError(execRunningErr)
	if !errors.Is(classifiedExec, ErrCutoverHoldersActive) || errors.Is(classifiedExec, ErrCutoverRecordsUnresolved) {
		t.Fatalf("exec-running error classified as %v, want holders-active only", classifiedExec)
	}
	if got := CutoverReason(classifiedExec); got != "cutover_holders_active" {
		t.Fatalf("exec-running reason = %q, want cutover_holders_active", got)
	}
	convertedExec := asCutoverRecordsUnresolved(classifiedExec)
	if !errors.Is(convertedExec, ErrCutoverRecordsUnresolved) || errors.Is(convertedExec, ErrCutoverHoldersActive) || errors.Is(convertedExec, execjob.ErrCutoverRunning) {
		t.Fatalf("exec-running opt-in conversion = %v, want records-unresolved without active/exec chains", convertedExec)
	}
	if got := classifyCutoverError(nil); got != nil {
		t.Fatalf("nil classification = %v, want nil", got)
	}
	converted := asCutoverRecordsUnresolved(activeErr)
	if !errors.Is(converted, ErrCutoverRecordsUnresolved) || errors.Is(converted, ErrCutoverHoldersActive) {
		t.Fatalf("active conversion = %v, want records-unresolved without the active sentinel chain", converted)
	}
	// The cause text is retained with %v by design; only the sentinel chain
	// (checked above) is dropped, so CutoverReason cannot classify it active.
	if got := CutoverReason(converted); got != "cutover_records_unresolved" {
		t.Fatalf("converted reason = %q, want cutover_records_unresolved", got)
	}

	preliminary := holderCutoverPreliminaryError(activeErr)
	if !errors.Is(preliminary, ErrCutoverHoldersActive) || strings.Count(preliminary.Error(), cutoverStopHoldersHint) != 1 {
		t.Fatalf("preliminary active error = %v, want active with exactly one hint", preliminary)
	}
	for _, want := range []string{"holder cutover preflight before predecessor replacement failed", "predecessor, minor floor, and original data are unchanged", "finish or complete outstanding old-owner work"} {
		if !strings.Contains(preliminary.Error(), want) {
			t.Fatalf("preliminary active error = %q, want %q", preliminary, want)
		}
	}
	preliminaryRecords := holderCutoverPreliminaryError(recordsErr)
	if !errors.Is(preliminaryRecords, ErrCutoverRecordsUnresolved) || errors.Is(preliminaryRecords, ErrCutoverHoldersActive) ||
		strings.Contains(preliminaryRecords.Error(), cutoverStopHoldersHint) {
		t.Fatalf("preliminary records error = %v, want records-unresolved without hint", preliminaryRecords)
	}

	locked := holderCutoverLockedRecheckError(activeErr)
	if !errors.Is(locked, ErrCutoverHoldersActive) || strings.Count(locked.Error(), cutoverStopHoldersHint) != 1 ||
		!strings.Contains(locked.Error(), "holder cutover recheck under "+lockFileName) {
		t.Fatalf("locked active error = %v, want active with locked-recheck guidance and one hint", locked)
	}

	optIn := holderCutoverOptInError(activeErr)
	if !errors.Is(optIn, ErrCutoverRecordsUnresolved) || errors.Is(optIn, ErrCutoverHoldersActive) ||
		strings.Contains(optIn.Error(), cutoverStopHoldersHint) {
		t.Fatalf("opt-in active error = %v, want records-unresolved without active chain or hint", optIn)
	}
	for _, want := range []string{"after --cutover-stop-holders was requested", "consented stop/census ladder did not verify cutover admission", "may already have retired prior-minor holders", "retry the upgrade with a daemon at or above the committed minor floor"} {
		if !strings.Contains(optIn.Error(), want) {
			t.Fatalf("opt-in error = %q, want %q", optIn, want)
		}
	}
	if strings.Contains(optIn.Error(), "unchanged") {
		t.Fatalf("opt-in error claims unchanged data: %q", optIn)
	}
	// The opt-in ladder may retire holders without original-consumer Ack
	// (targeted stop, validated dead-owner proof, or OS force-stop census),
	// so the guidance must not claim Ack-proof-only retirement or send the
	// user back to restart an owner the ladder may already have retired.
	for _, unwanted := range []string{"Ack proof", "restart the original owner", "before minor floor advancement"} {
		if strings.Contains(optIn.Error(), unwanted) {
			t.Fatalf("opt-in error = %q, must not contain %q", optIn, unwanted)
		}
	}
	optInGeneric := holderCutoverOptInError(genericErr)
	if !errors.Is(optInGeneric, ErrCutoverRecordsUnresolved) || !strings.Contains(optInGeneric.Error(), genericErr.Error()) {
		t.Fatalf("opt-in generic error = %v, want records-unresolved retaining cause text", optInGeneric)
	}

	detached := holderCutoverDetachedWaitError(activeErr, false)
	if !errors.Is(detached, ErrCutoverHoldersActive) || strings.Count(detached.Error(), cutoverStopHoldersHint) != 1 ||
		!strings.Contains(detached.Error(), "minor floor and original data are unchanged") {
		t.Fatalf("detached active error = %v, want active with one hint", detached)
	}
	detachedOptIn := holderCutoverDetachedWaitError(activeErr, true)
	if !errors.Is(detachedOptIn, ErrCutoverRecordsUnresolved) || errors.Is(detachedOptIn, ErrCutoverHoldersActive) ||
		strings.Contains(detachedOptIn.Error(), cutoverStopHoldersHint) ||
		!strings.Contains(detachedOptIn.Error(), "after --cutover-stop-holders was requested") {
		t.Fatalf("detached opt-in error = %v, want records-unresolved with opt-in guidance", detachedOptIn)
	}
	detachedRecords := holderCutoverDetachedWaitError(recordsErr, false)
	if !errors.Is(detachedRecords, ErrCutoverRecordsUnresolved) || strings.Contains(detachedRecords.Error(), cutoverStopHoldersHint) {
		t.Fatalf("detached records error = %v, want records-unresolved without hint", detachedRecords)
	}
}

func TestHolderCutoverFirstCrossingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		candidate string
		floor     MinorVersion
		hasFloor  bool
		want      bool
	}{
		{"first 0.56 over 0.55", "0.56.0", MinorVersion{Major: 0, Minor: 55}, true, true},
		{"later minor over old floor", "0.57.2", MinorVersion{Major: 0, Minor: 55}, true, true},
		{"dynamic 0.57 over committed 0.56", "0.57.0", MinorVersion{Major: 0, Minor: 56}, true, true},
		{"0.57 patch restart skips", "0.57.1", MinorVersion{Major: 0, Minor: 57}, true, false},
		{"0.56 below committed 0.57", "0.56.9", MinorVersion{Major: 0, Minor: 57}, true, false},
		{"next major over old floor", "1.0.0", MinorVersion{Major: 0, Minor: 55}, true, true},
		{"committed floor skips", "0.56.0", MinorVersion{Major: 0, Minor: 56}, true, false},
		{"post-crossing restart skips", "0.56.1", MinorVersion{Major: 0, Minor: 56}, true, false},
		{"below floor candidate", "0.55.9", MinorVersion{Major: 0, Minor: 55}, true, false},
		{"absent floor at candidate", "0.56.0", MinorVersion{}, false, true},
		{"unparseable candidate", "dev", MinorVersion{Major: 0, Minor: 55}, true, false},
	} {
		if got := firstHolderCutoverCrossing(tc.candidate, tc.floor, tc.hasFloor); got != tc.want {
			t.Errorf("%s: firstHolderCutoverCrossing(%q, %v, %v) = %v, want %v",
				tc.name, tc.candidate, tc.floor, tc.hasFloor, got, tc.want)
		}
	}
}

func TestHolderCutoverDetachedCensusGuardNonCrossing(t *testing.T) {
	activeErr := fmt.Errorf("holder child is still running: %w", ErrCutoverHoldersActive)
	for _, tc := range []struct {
		name      string
		candidate string
		floor     string
		optIn     bool
		wantCalls int32
		wantIs    error
		wantHint  bool
	}{
		{"crossing census runs without opt-in", "0.56.0-dev", "0.55\n", false, 1, ErrCutoverHoldersActive, true},
		{"crossing census runs with opt-in", "0.56.0-dev", "0.55\n", true, 1, ErrCutoverRecordsUnresolved, false},
		{"post-crossing census skipped", "0.56.1", "0.56\n", true, 0, nil, false},
		{"below-floor candidate census skipped", "0.55.9-dev", "0.55\n", true, 0, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, tc.floor)
			var calls atomic.Int32
			hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
				calls.Add(1)
				return activeErr
			}}.normalize()

			err := hooks.ensurePrecommitWaitGuidanceFor(dir, tc.candidate, tc.optIn)
			if calls.Load() != tc.wantCalls {
				t.Fatalf("census calls = %d, want %d", calls.Load(), tc.wantCalls)
			}
			if tc.wantIs == nil {
				if err != nil {
					t.Fatalf("guidance = %v, want nil on non-crossing", err)
				}
				return
			}
			if !errors.Is(err, tc.wantIs) {
				t.Fatalf("guidance = %v, want %v", err, tc.wantIs)
			}
			if tc.wantHint && strings.Count(err.Error(), cutoverStopHoldersHint) != 1 {
				t.Fatalf("guidance = %q, want exactly one opt-in hint", err)
			}
			if !tc.wantHint && strings.Contains(err.Error(), cutoverStopHoldersHint) {
				t.Fatalf("guidance = %q, must not carry the opt-in hint", err)
			}
		})
	}

	t.Run("empty candidate skips census", func(t *testing.T) {
		var calls atomic.Int32
		hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
			calls.Add(1)
			return activeErr
		}}.normalize()
		if err := hooks.ensurePrecommitWaitGuidanceFor(t.TempDir(), "", false); err != nil {
			t.Fatalf("empty candidate guidance = %v, want nil", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("census calls = %d, want 0", calls.Load())
		}
	})
}

func TestHolderCutoverDetachedCensusRealLegacyClassification(t *testing.T) {
	for _, tc := range []struct {
		name    string
		optIn   bool
		wantIs  error
		want    []string
		notWant []string
	}{
		{
			name:    "without opt-in legacy is records-unresolved",
			optIn:   false,
			wantIs:  ErrCutoverRecordsUnresolved,
			want:    []string{"legacy holder descriptor remains", "still below minor 0.56"},
			notWant: []string{cutoverStopHoldersHint},
		},
		{
			name:    "with opt-in legacy stays records-unresolved",
			optIn:   true,
			wantIs:  ErrCutoverRecordsUnresolved,
			want:    []string{"legacy holder descriptor remains", "after --cutover-stop-holders was requested"},
			notWant: []string{cutoverStopHoldersHint},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			legacyDir := filepath.Join(dir, "holders")
			if err := os.MkdirAll(legacyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(legacyDir, "legacy.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			hooks := defaultHolderCutoverStartHooks()
			err := hooks.ensurePrecommitWaitGuidanceFor(dir, "0.56.0-dev", tc.optIn)
			if !errors.Is(err, tc.wantIs) || errors.Is(err, ErrCutoverHoldersActive) {
				t.Fatalf("guidance = %v, want records-unresolved only", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("guidance = %q, want %q", err, want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(err.Error(), notWant) {
					t.Fatalf("guidance = %q, must not contain %q", err, notWant)
				}
			}
		})
	}
}

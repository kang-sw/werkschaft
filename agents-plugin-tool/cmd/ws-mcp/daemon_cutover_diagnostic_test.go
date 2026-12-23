package main

// Synthetic-seam suites for the detached cutover diagnostic transfer.
// No test here spawns a process, enumerates the host process table, or
// touches anything outside its own t.TempDir(): the child side is the
// writer function, the starter side is the slot reader, and the
// spawn/prepare wiring is exercised only through the fake
// prepareDashboardSuccessor seam. Waits use the transfer's injected
// fake clock/sleep, never real timers.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const daemonCutoverDiagTestID = "0123456789abcdef0123456789abcdef"
const daemonCutoverDiagTestOtherID = "fedcba9876543210fedcba9876543210"

func daemonCutoverDiagTestTransfer(dir string, excludePID int) *daemonCutoverDiagnosticTransfer {
	tr := newDaemonCutoverDiagnosticTransfer(dir)
	tr.excludePID = excludePID
	return tr
}

func daemonCutoverDiagSlot(t *testing.T, dir string) string {
	t.Helper()
	path := daemonCutoverDiagSlotPath(dir)
	if path == "" {
		t.Fatal("empty slot path")
	}
	return path
}

// CLI-only survivors: the starter preflight (records/holders) is clean,
// but the detached child's locked census refused because standalone
// ws-mcp processes survive. The typed diagnostic must still reach the
// starter result.
func TestDaemonCutoverDiagnosticTransferCLIOnlySurvivors(t *testing.T) {
	dir := t.TempDir()
	tr := daemonCutoverDiagTestTransfer(dir, 777777)

	// A stale slot from a previous attempt is removed at mint time and
	// never reads back.
	stale := newDaemonCutoverDiagnosticWriter(dir, daemonCutoverDiagTestOtherID)
	if !stale.write(wsdashboard.CutoverDiagnostic{Reason: "cutover_holders_active", SubReason: "holders_active"}) {
		t.Fatal("stale fixture write failed")
	}
	id := tr.mint()
	if !validDaemonCutoverDiagID(id) || id == daemonCutoverDiagTestOtherID {
		t.Fatalf("minted id = %q, want a fresh valid nonce", id)
	}
	if _, err := os.Stat(daemonCutoverDiagSlot(t, dir)); !os.IsNotExist(err) {
		t.Fatalf("slot after mint: err=%v, want absent (stale removed)", err)
	}
	if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
		t.Fatalf("readLatest after mint = %+v, want empty", got)
	}

	child := newDaemonCutoverDiagnosticWriter(dir, id)
	diag := wsdashboard.CutoverDiagnostic{
		Reason:    "cutover_records_unresolved",
		SubReason: "survivors_present",
		Survivors: []wsdashboard.CutoverSurvivor{
			{PID: 424242, Image: "ws-mcp.exe"},
			{PID: 424243, Image: "/synthetic/path/ws-mcp"},
		},
		Floor: "0.55",
	}
	if !child.write(diag) {
		t.Fatal("child diagnostic write failed")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(daemonCutoverDiagSlot(t, dir))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("slot mode = %v, want 0600", info.Mode().Perm())
		}
	}

	got := tr.readLatest()
	want := wsdashboard.CutoverDiagnostic{
		Reason:    "cutover_records_unresolved",
		SubReason: "survivors_present",
		Survivors: []wsdashboard.CutoverSurvivor{
			{PID: 424242, Image: "ws-mcp.exe"},
			{PID: 424243, Image: "ws-mcp"},
		},
		Floor: "0.55",
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("readLatest = %+v, want %+v", got, want)
	}

	// Merge over the generic precommit guidance the starter produced
	// from its clean preflight, then build the starter result.
	genericErr := errors.New("dashboard: successor did not become ready and daemon-minor-floor is still below minor 0.56")
	merged := mergeDaemonCutoverDiagnostic(wsdashboard.ExtractCutoverDiagnostic(genericErr), got)
	ep := wsdashboard.Endpoint{Port: 999, PID: 888, Version: "0.55.0"}
	result, reason := daemonStartResultMapDiagnostic(wsdashboard.OutcomeUnavailable, ep, "0.56.0", genericErr, merged)
	if reason != "cutover_records_unresolved" || result["reason"] != "cutover_records_unresolved" {
		t.Fatalf("reason = %q result %v, want cutover_records_unresolved", reason, result)
	}
	if result["sub_reason"] != "survivors_present" || result["floor"] != "0.55" {
		t.Fatalf("diagnostics missing: %v", result)
	}
	survivors, _ := result["survivors"].([]wsdashboard.CutoverSurvivor)
	if len(survivors) != 2 || survivors[0].PID != 424242 || survivors[0].Image != "ws-mcp.exe" {
		t.Fatalf("survivors = %v, want the CLI survivors with pid/image", result["survivors"])
	}
	if result["outcome"] != wsdashboard.OutcomeUnavailable || result["port"] != 0 || result["pid"] != 0 || result["version"] != "0.56.0" {
		t.Fatalf("refusal identity not normalized: %v", result)
	}
}

func TestDaemonCutoverDiagnosticTransferQuarantineSuccess(t *testing.T) {
	dir := t.TempDir()
	tr := daemonCutoverDiagTestTransfer(dir, 777777)
	id := tr.mint()
	child := newDaemonCutoverDiagnosticWriter(dir, id)

	qpath := filepath.Join(dir, "quarantine", "synthetic-batch")
	if !child.write(wsdashboard.CutoverDiagnostic{QuarantinePath: qpath}) {
		t.Fatal("quarantine diagnostic write failed")
	}
	got := tr.readLatest()
	if got.QuarantinePath != qpath || got.Reason != "" {
		t.Fatalf("readLatest = %+v, want quarantine only", got)
	}

	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.56.0"}
	result, reason := daemonStartResultMapDiagnostic(wsdashboard.OutcomeStarted, ep, "0.56.0", nil,
		mergeDaemonCutoverDiagnostic(daemonStartSuccessorDiagnostic(nil, ""), got))
	if reason != "" || result["quarantine_path"] != qpath || result["pid"] != 222 {
		t.Fatalf("success result = %q %v, want quarantine_path with live identity", reason, result)
	}

	// A quarantine path escaping the dashboard directory is dropped at
	// the boundary and never overwrites the good payload.
	escape := filepath.Join(dir, "..", "escape-batch")
	if child.write(wsdashboard.CutoverDiagnostic{QuarantinePath: escape}) {
		t.Fatalf("escaping quarantine path %q accepted", escape)
	}
	if again := tr.readLatest(); again.QuarantinePath != qpath {
		t.Fatalf("slot after rejected write = %+v, want previous quarantine", again)
	}
}

func TestDaemonCutoverDiagnosticIgnoresStaleMalformedAndInvalidIDs(t *testing.T) {
	writeRaw := func(t *testing.T, dir, raw string) {
		t.Helper()
		if err := os.WriteFile(daemonCutoverDiagSlot(t, dir), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("stale_nonce", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		tr.mint()
		other := newDaemonCutoverDiagnosticWriter(dir, daemonCutoverDiagTestOtherID)
		if !other.write(wsdashboard.CutoverDiagnostic{Reason: "cutover_holders_active"}) {
			t.Fatal("other-attempt write failed")
		}
		if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("stale read = %+v, want empty", got)
		}
	})

	t.Run("malformed_json", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		tr.mint()
		writeRaw(t, dir, "{not json")
		if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("malformed read = %+v, want empty", got)
		}
	})

	t.Run("unknown_fields", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		id := tr.mint()
		writeRaw(t, dir, fmt.Sprintf(`{"id":%q,"diagnostic":{"bogus":1}}`, id))
		if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("unknown-field read = %+v, want empty", got)
		}
	})

	t.Run("oversized_slot", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		tr.mint()
		writeRaw(t, dir, strings.Repeat("x", daemonCutoverDiagMaxBytes+1))
		if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("oversized read = %+v, want empty", got)
		}
	})

	t.Run("symlink_slot", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink fixture needs privilege on Windows")
		}
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		id := tr.mint()
		target := filepath.Join(dir, "elsewhere.json")
		raw := fmt.Sprintf(`{"id":%q,"diagnostic":{"reason":"cutover_holders_active"}}`, id)
		if err := os.WriteFile(target, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, daemonCutoverDiagSlot(t, dir)); err != nil {
			t.Fatal(err)
		}
		if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("symlink read = %+v, want empty", got)
		}
	})

	t.Run("invalid_ids_never_write", func(t *testing.T) {
		dir := t.TempDir()
		for _, bad := range []string{"", "xyz", "../escape", strings.Repeat("a", 31), strings.ToUpper(daemonCutoverDiagTestID)} {
			if w := newDaemonCutoverDiagnosticWriter(dir, bad); w != nil {
				t.Fatalf("writer for id %q = %+v, want nil (disabled)", bad, w)
			}
		}
		var nilWriter *daemonCutoverDiagnosticWriter
		if nilWriter.write(wsdashboard.CutoverDiagnostic{Reason: "cutover_holders_active"}) {
			t.Fatal("nil writer wrote a slot")
		}
		if _, err := os.Stat(daemonCutoverDiagSlot(t, dir)); !os.IsNotExist(err) {
			t.Fatalf("slot exists after invalid writes: err=%v", err)
		}
	})
}

func TestDaemonCutoverDiagnosticBudgetBoundsSurvivorsAndAwait(t *testing.T) {
	t.Run("survivor_budget", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		id := tr.mint()
		survivors := make([]wsdashboard.CutoverSurvivor, 0, daemonCutoverDiagMaxSurv+8)
		for i := 0; i < daemonCutoverDiagMaxSurv+8; i++ {
			survivors = append(survivors, wsdashboard.CutoverSurvivor{PID: 100000 + i, Image: "ws-mcp.exe"})
		}
		survivors = append(survivors,
			wsdashboard.CutoverSurvivor{PID: 100000, Image: "duplicate.exe"},
			wsdashboard.CutoverSurvivor{PID: 777777, Image: "ws-mcp.exe"},
			wsdashboard.CutoverSurvivor{PID: 424242, Image: "bad name.exe"},
			wsdashboard.CutoverSurvivor{PID: -1, Image: "ws-mcp.exe"},
		)
		child := newDaemonCutoverDiagnosticWriter(dir, id)
		if !child.write(wsdashboard.CutoverDiagnostic{
			Reason: "cutover_records_unresolved", SubReason: "survivors_present", Survivors: survivors,
		}) {
			t.Fatal("budget fixture write failed")
		}
		got := tr.readLatest()
		if len(got.Survivors) != daemonCutoverDiagMaxSurv {
			t.Fatalf("survivors = %d, want cap %d", len(got.Survivors), daemonCutoverDiagMaxSurv)
		}
		if got.Survivors[0].PID != 100000 || got.Survivors[0].Image != "ws-mcp.exe" {
			t.Fatalf("first survivor = %+v, want deduped first entry", got.Survivors[0])
		}
		for _, s := range got.Survivors {
			if s.PID == 777777 || s.PID == 424242 || s.Image == "bad name.exe" {
				t.Fatalf("excluded/invalid survivor leaked: %+v", s)
			}
		}
	})

	t.Run("await_budget_exhausted", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		epoch := time.Unix(1700000000, 0)
		var elapsed time.Duration
		sleeps := 0
		tr.now = func() time.Time { return epoch.Add(elapsed) }
		tr.sleep = func(d time.Duration) { elapsed += d; sleeps++ }
		tr.mint()
		if got := tr.awaitLatest(100*time.Millisecond, 25*time.Millisecond); !daemonCutoverDiagnosticEmpty(got) {
			t.Fatalf("await = %+v, want empty", got)
		}
		if sleeps != 4 || elapsed != 100*time.Millisecond {
			t.Fatalf("sleeps=%d elapsed=%v, want bounded 4 sleeps / 100ms", sleeps, elapsed)
		}
	})

	t.Run("await_observes_late_write", func(t *testing.T) {
		dir := t.TempDir()
		tr := daemonCutoverDiagTestTransfer(dir, 777777)
		epoch := time.Unix(1700000000, 0)
		var elapsed time.Duration
		sleeps := 0
		id := tr.mint()
		child := newDaemonCutoverDiagnosticWriter(dir, id)
		tr.now = func() time.Time { return epoch.Add(elapsed) }
		tr.sleep = func(d time.Duration) {
			elapsed += d
			sleeps++
			if sleeps == 2 {
				// The just-exiting child writes before its exit;
				// the bounded poll must observe it.
				child.write(wsdashboard.CutoverDiagnostic{Reason: "cutover_records_unresolved", SubReason: "termination_failed"})
			}
		}
		got := tr.awaitLatest(time.Second, 25*time.Millisecond)
		if got.Reason != "cutover_records_unresolved" || got.SubReason != "termination_failed" {
			t.Fatalf("await late = %+v, want termination_failed diagnostic", got)
		}
		if sleeps != 2 {
			t.Fatalf("sleeps=%d, want 2", sleeps)
		}
	})
}

func TestDaemonCutoverDiagnosticUnknownErrorsStayReasonless(t *testing.T) {
	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.55.0"}
	ordinary := errors.New("synthetic ordinary startup failure")

	// Ordinary failure with nothing transferred: baseline preserved.
	result, reason := daemonStartResultMap(wsdashboard.OutcomeUnavailable, ep, "0.56.0", ordinary)
	if reason != "" {
		t.Fatalf("ordinary reason = %q, want empty", reason)
	}
	if _, present := result["reason"]; present {
		t.Fatalf("ordinary result carries reason %v; want omission (stderr fatal contract)", result["reason"])
	}

	// Unknown reason/sub_reason values are dropped at the slot
	// boundary; the write sanitizes to empty and stores nothing.
	dir := t.TempDir()
	tr := daemonCutoverDiagTestTransfer(dir, 777777)
	id := tr.mint()
	child := newDaemonCutoverDiagnosticWriter(dir, id)
	if child.write(wsdashboard.CutoverDiagnostic{Reason: "kill_everything", SubReason: "bogus_reason"}) {
		t.Fatal("bogus-only diagnostic wrote a slot")
	}
	if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
		t.Fatalf("bogus read = %+v, want empty", got)
	}

	// A quarantine-only payload on an ordinary failure surfaces the
	// path as advisory data but never a reason/kill trigger.
	qpath := filepath.Join(dir, "quarantine", "synthetic-batch")
	if !child.write(wsdashboard.CutoverDiagnostic{QuarantinePath: qpath}) {
		t.Fatal("quarantine-only write failed")
	}
	merged := mergeDaemonCutoverDiagnostic(wsdashboard.ExtractCutoverDiagnostic(ordinary), tr.readLatest())
	result, reason = daemonStartResultMapDiagnostic(wsdashboard.OutcomeUnavailable, ep, "0.56.0", ordinary, merged)
	if reason != "" {
		t.Fatalf("quarantine-only reason = %q, want empty", reason)
	}
	if _, present := result["reason"]; present {
		t.Fatalf("quarantine-only result carries reason %v; want omission", result["reason"])
	}
	if result["quarantine_path"] != qpath {
		t.Fatalf("quarantine_path = %v, want %q", result["quarantine_path"], qpath)
	}

	// floor_unknown transferred without a reason still yields the
	// non-modal reason on the otherwise-unclassified refusal.
	dir2 := t.TempDir()
	tr2 := daemonCutoverDiagTestTransfer(dir2, 777777)
	id2 := tr2.mint()
	child2 := newDaemonCutoverDiagnosticWriter(dir2, id2)
	if !child2.write(wsdashboard.CutoverDiagnostic{SubReason: "floor_unknown", Floor: "0.55"}) {
		t.Fatal("floor_unknown write failed")
	}
	merged2 := mergeDaemonCutoverDiagnostic(wsdashboard.ExtractCutoverDiagnostic(ordinary), tr2.readLatest())
	result, reason = daemonStartResultMapDiagnostic(wsdashboard.OutcomeUnavailable, ep, "0.56.0", ordinary, merged2)
	if reason != "cutover_records_unresolved" || result["reason"] != "cutover_records_unresolved" {
		t.Fatalf("floor_unknown reason = %q result %v, want non-modal synthesis", reason, result)
	}
	if result["sub_reason"] != "floor_unknown" || result["floor"] != "0.55" {
		t.Fatalf("floor_unknown diagnostics missing: %v", result)
	}
}

func TestDaemonCutoverDiagnosticFloorReasonsSynthesized(t *testing.T) {
	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.55.0"}

	// below_floor in-process: MinorFloorError infers the sub_reason
	// but carries no cutover sentinel reason.
	below := &wsdashboard.MinorFloorError{
		Floor:     wsdashboard.MinorVersion{Major: 0, Minor: 57},
		Candidate: "0.56.0",
		Intent:    wsdashboard.StartIntentAbsence,
	}
	result, reason := daemonStartResultMap(wsdashboard.OutcomeStarted, ep, "0.56.0", below)
	if reason != "cutover_records_unresolved" || result["reason"] != "cutover_records_unresolved" {
		t.Fatalf("below_floor reason = %q result %v, want non-modal synthesis", reason, result)
	}
	if result["sub_reason"] != "below_floor" || result["floor"] != "0.57" {
		t.Fatalf("below_floor diagnostics missing: %v", result)
	}
	if result["outcome"] != wsdashboard.OutcomeUnavailable || result["pid"] != 0 {
		t.Fatalf("below_floor identity not normalized: %v", result)
	}

	// floor_unknown via its sentinel on an otherwise plain wrap.
	unknown := fmt.Errorf("synthetic floor refusal: %w", wsdashboard.ErrMinorFloorUnknownProvenance)
	result, reason = daemonStartResultMap(wsdashboard.OutcomeStarted, ep, "0.56.0", unknown)
	if reason != "cutover_records_unresolved" || result["sub_reason"] != "floor_unknown" {
		t.Fatalf("floor_unknown reason=%q result %v, want non-modal synthesis", reason, result)
	}

	// A non-floor ordinary wrap gains nothing.
	result, reason = daemonStartResultMap(wsdashboard.OutcomeUnavailable, ep, "0.56.0", errors.New("synthetic ordinary"))
	if reason != "" {
		t.Fatalf("ordinary reason = %q, want empty", reason)
	}
	if _, present := result["reason"]; present {
		t.Fatalf("ordinary result carries reason %v; want omission", result["reason"])
	}
}

func TestDaemonCutoverDiagnosticMergePrimaryWins(t *testing.T) {
	primary := wsdashboard.CutoverDiagnostic{
		Reason:    "cutover_records_unresolved",
		SubReason: "stage_failed",
		Survivors: []wsdashboard.CutoverSurvivor{{PID: 1, Image: "primary.exe"}},
		Floor:     "0.55",
	}
	detached := wsdashboard.CutoverDiagnostic{
		Reason:         "cutover_holders_active",
		SubReason:      "survivors_present",
		Survivors:      []wsdashboard.CutoverSurvivor{{PID: 2, Image: "detached.exe"}},
		QuarantinePath: "/synthetic/detached-batch",
		Floor:          "0.56",
	}
	merged := mergeDaemonCutoverDiagnostic(primary, detached)
	if merged.Reason != primary.Reason || merged.SubReason != primary.SubReason || merged.Floor != primary.Floor {
		t.Fatalf("merged = %+v, want primary fields to win", merged)
	}
	if len(merged.Survivors) != 1 || merged.Survivors[0].PID != 1 {
		t.Fatalf("merged survivors = %v, want primary", merged.Survivors)
	}
	if merged.QuarantinePath != detached.QuarantinePath {
		t.Fatalf("merged quarantine = %q, want filled from detached", merged.QuarantinePath)
	}
}

func TestDaemonCutoverDiagnosticStartersAppendPrivateFlag(t *testing.T) {
	origPrepare := prepareDashboardSuccessor
	t.Cleanup(func() { prepareDashboardSuccessor = origPrepare })

	var captured [][]string
	prepareDashboardSuccessor = func(_ context.Context, _ string, args []string, _ string, _ bool) (func(bool) error, error) {
		cp := make([]string, len(args))
		copy(cp, args)
		captured = append(captured, cp)
		return func(bool) error { return nil }, nil
	}

	dir := t.TempDir()
	tr := daemonCutoverDiagTestTransfer(dir, 777777)
	_, prepare, _ := dashboardStartersWithCutoverDiagnostic(context.Background(), dir,
		func() (string, error) { return "synthetic-candidate", nil }, false, tr)

	admit, err := prepare(wsdashboard.DaemonArgs(0, false, 123))
	if err != nil || admit == nil {
		t.Fatalf("prepare = (%v, %v), want admit", admit != nil, err)
	}
	if len(captured) != 1 {
		t.Fatalf("prepare seam calls = %d, want 1", len(captured))
	}
	flagID := func(args []string) string {
		for _, a := range args {
			if id, ok := strings.CutPrefix(a, "--"+daemonCutoverDiagFlag+"="); ok {
				return id
			}
		}
		return ""
	}
	if id := flagID(captured[0]); !validDaemonCutoverDiagID(id) {
		t.Fatalf("prepared args %v carry no valid private diag flag", captured[0])
	}
	if got := tr.readLatest(); !daemonCutoverDiagnosticEmpty(got) {
		t.Fatalf("readLatest with fake seam = %+v, want empty (seam wrote nothing)", got)
	}

	// Every attempt mints a fresh nonce.
	if _, err := prepare(wsdashboard.DaemonArgs(0, false, 123)); err != nil {
		t.Fatal(err)
	}
	if len(captured) != 2 || flagID(captured[1]) == flagID(captured[0]) || !validDaemonCutoverDiagID(flagID(captured[1])) {
		t.Fatalf("second prepare args = %v, want a fresh diag nonce", captured)
	}

	// appendDaemonCutoverDiagFlag copies, dedupes, and validates.
	base := []string{"dashboard", "--port", "0"}
	out := appendDaemonCutoverDiagFlag(base, daemonCutoverDiagTestID)
	out = appendDaemonCutoverDiagFlag(out, daemonCutoverDiagTestOtherID)
	count := 0
	for _, a := range out {
		if strings.HasPrefix(a, "--"+daemonCutoverDiagFlag+"=") {
			count++
			if a != "--"+daemonCutoverDiagFlag+"="+daemonCutoverDiagTestOtherID {
				t.Fatalf("flag = %q, want replacement with latest id", a)
			}
		}
	}
	if count != 1 {
		t.Fatalf("flag count = %d, want exactly 1 in %v", count, out)
	}
	if len(base) != 3 {
		t.Fatalf("base args mutated: %v", base)
	}
	if got := appendDaemonCutoverDiagFlag(base, ""); len(got) != 3 {
		t.Fatalf("empty id appended args: %v", got)
	}
}

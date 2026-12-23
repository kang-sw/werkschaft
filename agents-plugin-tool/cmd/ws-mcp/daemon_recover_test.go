package main

// Synthetic-seam suites for daemon-recover and the T0 starter JSON
// diagnostics. Every process-touching seam is a fake: no test here
// enumerates, signals, or probes any real process, and the only
// filesystem access is the test's own t.TempDir() state fixtures.
// Waits are unnecessary: every fake completes synchronously.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

type daemonRecoverRecorder struct {
	inspectCalls   int
	lockCalls      int
	forceCalls     int
	held           bool
	heldAtForce    bool
	forceSurvivors []wsproctree.Survivor
	forceErr       error
}

func daemonRecoverFakeDeps(rec *daemonRecoverRecorder) daemonRecoverDeps {
	return daemonRecoverDeps{
		candidateVersion: "0.56.0",
		inspect: func(dir, candidate string) wsdashboard.CutoverAdmission {
			rec.inspectCalls++
			return wsdashboard.CutoverAdmission{Candidate: candidate, Crossing: true, Floor: "0.55"}
		},
		readFloorState: func(string) wsdashboard.MinorFloorState {
			return wsdashboard.MinorFloorState{Physical: wsdashboard.MinorVersion{Major: 0, Minor: 55}, HasPhysical: true}
		},
		readEndpoint: func(string) (wsdashboard.Endpoint, error) {
			return wsdashboard.Endpoint{}, errors.New("synthetic absent endpoint")
		},
		forceStop: func(context.Context, string) ([]wsproctree.Survivor, error) {
			rec.forceCalls++
			rec.heldAtForce = rec.held
			return rec.forceSurvivors, rec.forceErr
		},
		withLock: func(_ context.Context, _ string, fn func() error) error {
			rec.lockCalls++
			rec.held = true
			defer func() { rec.held = false }()
			return fn()
		},
	}
}

func TestDaemonRecoverParseExactAction(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--action=inspect"}, "inspect"},
		{[]string{"--action=cutover"}, "cutover"},
		{[]string{"--action=full-quit"}, "full-quit"},
		{[]string{"--action=uninstall"}, "uninstall"},
		{[]string{"--action=locked-install"}, "locked-install"},
	} {
		got, err := parseDaemonRecoverArgs(tc.args)
		if err != nil || got != tc.want {
			t.Fatalf("parseDaemonRecoverArgs(%q) = %q, %v; want %q, nil", tc.args, got, err, tc.want)
		}
	}
	for _, args := range [][]string{
		nil,
		{},
		{"--action"},
		{"--action="},
		{"--action", "inspect"},
		{"--action=inspect", "extra"},
		{"--action=inspect", "--force"},
		{"--action=bogus"},
		{"--action=INSPECT"},
		{"--action=inspect "},
		{"--action=cutover=true"},
		{"inspect"},
		{"--help"},
	} {
		if got, err := parseDaemonRecoverArgs(args); err == nil {
			t.Fatalf("parseDaemonRecoverArgs(%q) = %q, nil; want error (bad parameters must never act)", args, got)
		}
	}
}

func TestDaemonRecoverMinorParsing(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    wsdashboard.MinorVersion
		ok      bool
	}{
		{"0.56.0-dev", wsdashboard.MinorVersion{Major: 0, Minor: 56}, true},
		{"0.55.9", wsdashboard.MinorVersion{Major: 0, Minor: 55}, true},
		{"1.2.3", wsdashboard.MinorVersion{Major: 1, Minor: 2}, true},
		{"bogus", wsdashboard.MinorVersion{}, false},
		{"0", wsdashboard.MinorVersion{}, false},
		{"0.x.0", wsdashboard.MinorVersion{}, false},
		{"", wsdashboard.MinorVersion{}, false},
	} {
		got, ok := daemonRecoverMinor(tc.version)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("daemonRecoverMinor(%q) = %+v, %v; want %+v, %v", tc.version, got, ok, tc.want, tc.ok)
		}
	}
}

func TestDaemonRecoverInspectIsReadOnlyNoProcessAccess(t *testing.T) {
	rec := &daemonRecoverRecorder{}
	res, code := runDaemonRecover(context.Background(), daemonRecoverActionInspect, t.TempDir(), daemonRecoverFakeDeps(rec))
	if code != 0 || !res.OK || !res.Crossing || res.Floor != "0.55" || res.SubReason != "" {
		t.Fatalf("inspect = %+v code %d; want ok crossing floor 0.55", res, code)
	}
	if rec.forceCalls != 0 || rec.lockCalls != 0 {
		t.Fatalf("inspect touched process/lock seams: force=%d lock=%d, want 0/0", rec.forceCalls, rec.lockCalls)
	}
}

func TestDaemonRecoverCutoverRequiresProvenCrossing(t *testing.T) {
	cases := []struct {
		name      string
		adm       wsdashboard.CutoverAdmission
		floor     wsdashboard.MinorFloorState
		wantSub   string
		wantFloor string
	}{
		{
			name:      "not crossing same minor",
			adm:       wsdashboard.CutoverAdmission{Candidate: "0.56.0", Floor: "0.56", SubReason: "not_crossing"},
			floor:     wsdashboard.MinorFloorState{Physical: wsdashboard.MinorVersion{Major: 0, Minor: 56}, HasPhysical: true},
			wantSub:   "not_crossing",
			wantFloor: "0.56",
		},
		{
			name:      "candidate below floor",
			adm:       wsdashboard.CutoverAdmission{Candidate: "0.56.0", Floor: "0.57", SubReason: "not_crossing"},
			floor:     wsdashboard.MinorFloorState{Physical: wsdashboard.MinorVersion{Major: 0, Minor: 57}, HasPhysical: true},
			wantSub:   "below_floor",
			wantFloor: "0.57",
		},
		{
			name:      "floor unknown provenance",
			adm:       wsdashboard.CutoverAdmission{Candidate: "0.56.0", SubReason: "floor_unknown"},
			floor:     wsdashboard.MinorFloorState{PhysicalError: errors.New("synthetic corrupt floor")},
			wantSub:   "floor_unknown",
			wantFloor: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &daemonRecoverRecorder{}
			deps := daemonRecoverFakeDeps(rec)
			deps.inspect = func(dir, candidate string) wsdashboard.CutoverAdmission {
				rec.inspectCalls++
				return tc.adm
			}
			deps.readFloorState = func(string) wsdashboard.MinorFloorState { return tc.floor }
			res, code := runDaemonRecover(context.Background(), daemonRecoverActionCutover, t.TempDir(), deps)
			if code != 1 || res.OK || res.Crossing || res.SubReason != tc.wantSub || res.Floor != tc.wantFloor {
				t.Fatalf("cutover = %+v code %d; want refused %q floor %q", res, code, tc.wantSub, tc.wantFloor)
			}
			if rec.forceCalls != 0 || rec.lockCalls != 0 {
				t.Fatalf("unproven crossing reached lock/force-stop: force=%d lock=%d, want 0/0", rec.forceCalls, rec.lockCalls)
			}
		})
	}
}

func TestDaemonRecoverCutoverRechecksUnderLockBeforeForceStop(t *testing.T) {
	rec := &daemonRecoverRecorder{}
	deps := daemonRecoverFakeDeps(rec)
	res, code := runDaemonRecover(context.Background(), daemonRecoverActionCutover, t.TempDir(), deps)
	if code != 0 || !res.OK || !res.Crossing || res.Floor != "0.55" {
		t.Fatalf("cutover = %+v code %d; want ok crossing", res, code)
	}
	if rec.inspectCalls != 2 || rec.lockCalls != 1 || rec.forceCalls != 1 {
		t.Fatalf("inspect=%d lock=%d force=%d; want exactly 2/1/1 (pre-check + under-lock recheck)", rec.inspectCalls, rec.lockCalls, rec.forceCalls)
	}
	if !rec.heldAtForce {
		t.Fatal("ForceStop ran without launcher-start lock held")
	}
}

func TestDaemonRecoverCutoverRecheckRefusalNeverKills(t *testing.T) {
	rec := &daemonRecoverRecorder{}
	deps := daemonRecoverFakeDeps(rec)
	seq := []wsdashboard.CutoverAdmission{
		{Candidate: "0.56.0", Crossing: true, Floor: "0.55"},
		{Candidate: "0.56.0", Crossing: false, Floor: "0.55", SubReason: "not_crossing"},
	}
	deps.inspect = func(dir, candidate string) wsdashboard.CutoverAdmission {
		rec.inspectCalls++
		adm := seq[0]
		if len(seq) > 1 {
			seq = seq[1:]
		}
		return adm
	}
	res, code := runDaemonRecover(context.Background(), daemonRecoverActionCutover, t.TempDir(), deps)
	if code != 1 || res.OK || res.Crossing || res.SubReason != "not_crossing" {
		t.Fatalf("cutover recheck refusal = %+v code %d; want refused not_crossing", res, code)
	}
	if rec.forceCalls != 0 {
		t.Fatalf("ForceStop called %d times after recheck refusal, want 0", rec.forceCalls)
	}

	// Lock acquisition failure also never kills.
	rec2 := &daemonRecoverRecorder{}
	deps2 := daemonRecoverFakeDeps(rec2)
	deps2.withLock = func(context.Context, string, func() error) error {
		rec2.lockCalls++
		return errors.New("synthetic lock unavailable")
	}
	res, code = runDaemonRecover(context.Background(), daemonRecoverActionCutover, t.TempDir(), deps2)
	if code != 1 || res.OK || res.SubReason != daemonRecoverSubLockUnavailable || rec2.forceCalls != 0 {
		t.Fatalf("cutover lock failure = %+v code %d force=%d; want lock_unavailable refusal", res, code, rec2.forceCalls)
	}
}

func TestDaemonRecoverCutoverSurvivorsReported(t *testing.T) {
	rec := &daemonRecoverRecorder{
		forceSurvivors: []wsproctree.Survivor{{PID: 424242, Image: "ws-mcp.exe"}, {PID: 424243, Image: "ws-mcp-dashboard.exe"}},
		forceErr:       errors.New("synthetic survivors remain"),
	}
	res, code := runDaemonRecover(context.Background(), daemonRecoverActionCutover, t.TempDir(), daemonRecoverFakeDeps(rec))
	if code != 1 || res.OK || !res.Crossing || res.SubReason != "termination_failed" || res.Floor != "0.55" {
		t.Fatalf("cutover survivors = %+v code %d; want termination_failed with floor", res, code)
	}
	if len(res.Survivors) != 2 || res.Survivors[0].PID != 424242 || res.Survivors[1].Image != "ws-mcp-dashboard.exe" {
		t.Fatalf("survivors = %+v; want both synthetic survivors in order", res.Survivors)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	survivors, _ := decoded["survivors"].([]any)
	if len(survivors) != 2 {
		t.Fatalf("JSON survivors = %v; want 2 entries", decoded["survivors"])
	}
	first, _ := survivors[0].(map[string]any)
	if first["pid"] != float64(424242) || first["image"] != "ws-mcp.exe" {
		t.Fatalf("JSON survivor[0] = %v; want pid/image shape", first)
	}
}

func TestDaemonRecoverExplicitActionsForceStopWithoutCrossingGate(t *testing.T) {
	for _, action := range []string{daemonRecoverActionFullQuit, daemonRecoverActionUninstall, daemonRecoverActionLockedInstall} {
		rec := &daemonRecoverRecorder{}
		deps := daemonRecoverFakeDeps(rec)
		// Even floor_unknown evidence must not gate an explicit
		// user-confirmed action; it is reported, then ForceStop runs.
		deps.inspect = func(dir, candidate string) wsdashboard.CutoverAdmission {
			rec.inspectCalls++
			return wsdashboard.CutoverAdmission{Candidate: candidate, SubReason: "floor_unknown"}
		}
		deps.readFloorState = func(string) wsdashboard.MinorFloorState {
			return wsdashboard.MinorFloorState{PhysicalError: errors.New("synthetic corrupt floor")}
		}
		res, code := runDaemonRecover(context.Background(), action, t.TempDir(), deps)
		if code != 0 || !res.OK || rec.forceCalls != 1 || rec.lockCalls != 0 {
			t.Fatalf("%s = %+v code %d force=%d lock=%d; want ok via direct ForceStop", action, res, code, rec.forceCalls, rec.lockCalls)
		}
		if res.SubReason != "" {
			t.Fatalf("%s sub_reason = %q after successful force-stop, want omitted", action, res.SubReason)
		}
	}
	// Survivor refusal on an explicit action reports termination_failed.
	rec := &daemonRecoverRecorder{
		forceSurvivors: []wsproctree.Survivor{{PID: 7, Image: "ws-mcp"}},
		forceErr:       errors.New("synthetic survivors remain"),
	}
	res, code := runDaemonRecover(context.Background(), daemonRecoverActionFullQuit, t.TempDir(), daemonRecoverFakeDeps(rec))
	if code != 1 || res.OK || res.SubReason != "termination_failed" || len(res.Survivors) != 1 {
		t.Fatalf("full-quit survivors = %+v code %d; want termination_failed + survivor", res, code)
	}
}

func TestDaemonRecoverInvalidActionNeverActs(t *testing.T) {
	rec := &daemonRecoverRecorder{}
	res, code := runDaemonRecover(context.Background(), "bogus", t.TempDir(), daemonRecoverFakeDeps(rec))
	if code != 1 || res.OK || res.SubReason != daemonRecoverSubInvalidAction {
		t.Fatalf("bogus action = %+v code %d; want invalid_action refusal", res, code)
	}
	if rec.forceCalls != 0 || rec.lockCalls != 0 || rec.inspectCalls != 0 {
		t.Fatalf("bogus action touched seams: force=%d lock=%d inspect=%d, want all 0", rec.forceCalls, rec.lockCalls, rec.inspectCalls)
	}
	// The writer emits exactly one JSON line.
	var buf bytes.Buffer
	writeDaemonRecoverResult(&buf, res)
	out := buf.String()
	if strings.Count(strings.TrimSuffix(out, "\n"), "\n") != 0 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("result output %q is not exactly one line", out)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || decoded["ok"] != false {
		t.Fatalf("result line %q decoded=%v err=%v", out, decoded, err)
	}
}

func writeDaemonRecoverStateFixture(t *testing.T, dir string, floor string, endpointVersion string) {
	t.Helper()
	if floor != "" {
		if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte(floor), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if endpointVersion != "" {
		raw := []byte(`{"schema_version":1,"port":29417,"pid":424242,"version":"` + endpointVersion + `","token":"synthetic-token","started_at":"2026-01-01T00:00:00Z"}` + "\n")
		if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDaemonRecoverRealFloorAdmissionGates(t *testing.T) {
	// Production inspect/readFloorState/readEndpoint defaults over
	// synthetic state-dir fixtures only. Force-stop and the lock are
	// fakes, so no host process is ever enumerated or signalled.
	newDeps := func(rec *daemonRecoverRecorder) daemonRecoverDeps {
		return daemonRecoverDeps{
			candidateVersion: "0.56.0",
			forceStop: func(context.Context, string) ([]wsproctree.Survivor, error) {
				rec.forceCalls++
				rec.heldAtForce = rec.held
				return nil, nil
			},
			withLock: func(_ context.Context, _ string, fn func() error) error {
				rec.lockCalls++
				rec.held = true
				defer func() { rec.held = false }()
				return fn()
			},
		}
	}
	for _, tc := range []struct {
		name        string
		floor       string
		endpointVer string
		inspectOK   bool
		inspectSub  string
		crossing    bool
		cutoverOK   bool
		cutoverSub  string
		forceCalls  int
	}{
		{
			name:  "corrupt floor refuses despite stale endpoint",
			floor: "garbage\n", endpointVer: "0.55.9-dev",
			inspectOK: false, inspectSub: "floor_unknown", crossing: false,
			cutoverOK: false, cutoverSub: "floor_unknown", forceCalls: 0,
		},
		{
			name:  "candidate below trusted floor",
			floor: "0.57\n", endpointVer: "0.55.9-dev",
			inspectOK: true, inspectSub: "below_floor", crossing: false,
			cutoverOK: false, cutoverSub: "below_floor", forceCalls: 0,
		},
		{
			name:        "absent floor with same-minor valid endpoint never kills",
			endpointVer: "0.56.0-dev",
			inspectOK:   true, inspectSub: "not_crossing", crossing: false,
			cutoverOK: false, cutoverSub: "not_crossing", forceCalls: 0,
		},
		{
			name:        "absent floor with prior-minor endpoint is legacy crossing",
			endpointVer: "0.55.9-dev",
			inspectOK:   true, inspectSub: "", crossing: true,
			cutoverOK: true, cutoverSub: "", forceCalls: 1,
		},
		{
			name:      "absent floor fresh install is not crossing",
			inspectOK: true, inspectSub: "not_crossing", crossing: false,
			cutoverOK: false, cutoverSub: "not_crossing", forceCalls: 0,
		},
		{
			name:  "readable prior floor crosses dynamically",
			floor: "0.55\n", endpointVer: "0.55.9-dev",
			inspectOK: true, inspectSub: "", crossing: true,
			cutoverOK: true, cutoverSub: "", forceCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDaemonRecoverStateFixture(t, dir, tc.floor, tc.endpointVer)
			rec := &daemonRecoverRecorder{}
			res, code := runDaemonRecover(context.Background(), daemonRecoverActionInspect, dir, newDeps(rec))
			if res.OK != tc.inspectOK || res.Crossing != tc.crossing || res.SubReason != tc.inspectSub {
				t.Fatalf("inspect = %+v code %d; want ok=%v crossing=%v sub=%q", res, code, tc.inspectOK, tc.crossing, tc.inspectSub)
			}
			wantInspectCode := 0
			if !tc.inspectOK {
				wantInspectCode = 1
			}
			if code != wantInspectCode {
				t.Fatalf("inspect code = %d, want %d", code, wantInspectCode)
			}
			if rec.forceCalls != 0 || rec.lockCalls != 0 {
				t.Fatalf("inspect touched seams: force=%d lock=%d", rec.forceCalls, rec.lockCalls)
			}

			rec2 := &daemonRecoverRecorder{}
			res, code = runDaemonRecover(context.Background(), daemonRecoverActionCutover, dir, newDeps(rec2))
			wantCode := 0
			if !tc.cutoverOK {
				wantCode = 1
			}
			if res.OK != tc.cutoverOK || res.SubReason != tc.cutoverSub || code != wantCode {
				t.Fatalf("cutover = %+v code %d; want ok=%v sub=%q code=%d", res, code, tc.cutoverOK, tc.cutoverSub, wantCode)
			}
			if rec2.forceCalls != tc.forceCalls {
				t.Fatalf("cutover force calls = %d, want %d", rec2.forceCalls, tc.forceCalls)
			}
			if tc.forceCalls > 0 && !rec2.heldAtForce {
				t.Fatal("cutover ForceStop ran without the starter lock held")
			}
			if tc.endpointVer == "0.55.9-dev" && tc.floor == "0.55\n" && res.Floor != "0.55" {
				t.Fatalf("crossing floor = %q, want 0.55", res.Floor)
			}
		})
	}
}

func TestDaemonRecoverStarterResultMapFields(t *testing.T) {
	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.55.9-dev"}
	cause := errors.New("synthetic cutover cause")
	typed := &wsdashboard.CutoverError{
		Reason:         "cutover_records_unresolved",
		SubReason:      "termination_failed",
		Survivors:      []wsdashboard.CutoverSurvivor{{PID: 424242, Image: "ws-mcp.exe"}},
		QuarantinePath: "/synthetic/quarantine/batch",
		Floor:          "0.55",
		Err:            cause,
	}
	result, reason := daemonStartResultMap(wsdashboard.OutcomeStarted, ep, "0.56.0", typed)
	if reason != "cutover_records_unresolved" {
		t.Fatalf("reason = %q, want cutover_records_unresolved", reason)
	}
	if result["outcome"] != wsdashboard.OutcomeUnavailable || result["port"] != 0 || result["pid"] != 0 || result["version"] != "0.56.0" {
		t.Fatalf("classified refusal identity not normalized: %v", result)
	}
	if result["sub_reason"] != "termination_failed" || result["quarantine_path"] != "/synthetic/quarantine/batch" || result["floor"] != "0.55" {
		t.Fatalf("T0 diagnostic fields missing: %v", result)
	}
	survivors, _ := result["survivors"].([]wsdashboard.CutoverSurvivor)
	if len(survivors) != 1 || survivors[0].PID != 424242 || survivors[0].Image != "ws-mcp.exe" {
		t.Fatalf("survivors = %v; want the synthetic survivor", result["survivors"])
	}

	// Fallback: a plain sentinel wrap with no typed diagnostic still
	// yields the preserved reason plus the inferred sub_reason.
	result, reason = daemonStartResultMap(wsdashboard.OutcomeStarted, ep, "0.56.0", errors.Join(errors.New("synthetic wrap"), wsdashboard.ErrCutoverHoldersActive))
	if reason != "cutover_holders_active" || result["reason"] != "cutover_holders_active" || result["sub_reason"] != "holders_active" {
		t.Fatalf("fallback = reason %q result %v; want holders_active class", reason, result)
	}
	if _, present := result["survivors"]; present {
		t.Fatalf("fallback survivors present %v, want omitted when none known", result["survivors"])
	}

	// Success with a known quarantine path includes it (T0).
	result, reason = daemonStartResultMapDiagnostic(wsdashboard.OutcomeStarted, ep, "0.56.0", nil, wsdashboard.CutoverDiagnostic{QuarantinePath: "/synthetic/quarantine/batch"})
	if reason != "" || result["quarantine_path"] != "/synthetic/quarantine/batch" || result["pid"] != 222 {
		t.Fatalf("success quarantine = %q %v; want quarantine_path with live identity", reason, result)
	}

	// Unclassified failures keep the baseline: no reason field, so
	// the caller keeps the stderr-only breakaway fatal contract and
	// no unknown error can become a downstream kill trigger.
	result, reason = daemonStartResultMap(wsdashboard.OutcomeUnavailable, ep, "0.56.0", errors.New("synthetic ordinary failure"))
	if reason != "" {
		t.Fatalf("unclassified reason = %q, want empty", reason)
	}
	if _, present := result["reason"]; present {
		t.Fatalf("unclassified result carries reason %v; want baseline omission", result["reason"])
	}
	if result["error"] != "synthetic ordinary failure" || result["pid"] != 222 {
		t.Fatalf("unclassified identity changed: %v", result)
	}
}

// The successful in-process successor quarantine path recorded by
// daemonStartServe merges into the typed diagnostic so the starter
// result carries quarantine_path on success (T0), while an
// error-carried path keeps winning on failure.
func TestDaemonRecoverQuarantinePathPlumbingMerge(t *testing.T) {
	serving := &daemonStartServe{}
	if got := serving.quarantine(); got != "" {
		t.Fatalf("fresh serving quarantine = %q, want empty", got)
	}
	serving.recordQuarantine("")
	serving.recordQuarantine("/synthetic/quarantine/batch")
	if got := serving.quarantine(); got != "/synthetic/quarantine/batch" {
		t.Fatalf("serving quarantine = %q, want recorded batch", got)
	}
	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.57.0"}
	result, reason := daemonStartResultMapDiagnostic(wsdashboard.OutcomeStarted, ep, "0.57.0", nil,
		daemonStartSuccessorDiagnostic(nil, serving.quarantine()))
	if reason != "" || result["quarantine_path"] != "/synthetic/quarantine/batch" || result["pid"] != 222 {
		t.Fatalf("success quarantine plumbing = %q %v, want quarantine_path with live identity", reason, result)
	}
	typed := &wsdashboard.CutoverError{
		Reason:         "cutover_records_unresolved",
		SubReason:      "stage_failed",
		QuarantinePath: "/synthetic/error-batch",
		Err:            errors.New("synthetic cause"),
	}
	result, reason = daemonStartResultMapDiagnostic(wsdashboard.OutcomeUnavailable, ep, "0.57.0", typed,
		daemonStartSuccessorDiagnostic(typed, serving.quarantine()))
	if reason != "cutover_records_unresolved" || result["quarantine_path"] != "/synthetic/error-batch" {
		t.Fatalf("failure quarantine = %q %v, want error-carried path to win", reason, result)
	}
}

func TestDaemonRecoverOldDecodingCompat(t *testing.T) {
	// Baseline (0.56.0) starter-JSON readers decode only
	// outcome/port/pid/version/error/reason and ignore unknown
	// fields; prove the new optional members do not disturb them.
	type baselineResult struct {
		Outcome string `json:"outcome"`
		Port    int    `json:"port"`
		PID     int    `json:"pid"`
		Version string `json:"version"`
		Error   string `json:"error"`
		Reason  string `json:"reason"`
	}
	ep := wsdashboard.Endpoint{Port: 111, PID: 222, Version: "0.55.9-dev"}
	typed := &wsdashboard.CutoverError{
		Reason:         "cutover_holders_active",
		SubReason:      "holders_active",
		QuarantinePath: "/synthetic/quarantine/batch",
		Floor:          "0.55",
		Err:            errors.New("synthetic cause"),
	}
	result, _ := daemonStartResultMap(wsdashboard.OutcomeStarted, ep, "0.56.0", typed)
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var old baselineResult
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatalf("baseline decoding failed: %v (%s)", err, raw)
	}
	if old.Outcome != "unavailable" || old.Port != 0 || old.PID != 0 || old.Version != "0.56.0" || old.Reason != "cutover_holders_active" {
		t.Fatalf("baseline decoding = %+v; want normalized refusal identity", old)
	}
	// And the new fields really are present for new readers.
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"sub_reason", "quarantine_path", "floor"} {
		if _, present := full[key]; !present {
			t.Fatalf("new-reader field %q missing from %s", key, raw)
		}
	}
}

func TestDaemonRecoverDiagnosticLogLine(t *testing.T) {
	line := formatCutoverDiagnosticForLog(wsdashboard.CutoverDiagnostic{
		Reason:         "cutover_records_unresolved",
		SubReason:      "termination_failed",
		Floor:          "0.55",
		QuarantinePath: "/synthetic/quarantine/batch",
		Survivors:      []wsdashboard.CutoverSurvivor{{PID: 424242, Image: "ws-mcp.exe"}},
	})
	for _, want := range []string{
		"reason=cutover_records_unresolved",
		"sub_reason=termination_failed",
		"floor=0.55",
		"quarantine_path=/synthetic/quarantine/batch",
		"survivors=424242:ws-mcp.exe",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line %q missing %q", line, want)
		}
	}
	if strings.Contains(line, "token") {
		t.Fatalf("log line %q must never carry credential material", line)
	}
	if got := formatCutoverDiagnosticForLog(wsdashboard.CutoverDiagnostic{}); got != "" {
		t.Fatalf("empty diagnostic line = %q, want empty", got)
	}
}

func TestDaemonRecoverEmptyCutoverBackendStub(t *testing.T) {
	// The synthetic backend is the only process seam this binary
	// test may use: Census and ForceStop over its empty table prove
	// zero without enumerating or signalling anything.
	restore := wsproctree.InstallCutoverBackend(emptyCutoverBackend{})
	defer restore()
	dir := t.TempDir()
	survivors, err := wsproctree.Census(context.Background(), dir)
	if err != nil || len(survivors) != 0 {
		t.Fatalf("stub Census = %v, %v; want zero survivors, nil", survivors, err)
	}
	survivors, err = wsproctree.ForceStop(context.Background(), dir)
	if err != nil || len(survivors) != 0 {
		t.Fatalf("stub ForceStop = %v, %v; want zero survivors, nil", survivors, err)
	}
	if err := (emptyCutoverBackend{}).Terminate(context.Background(), wsproctree.ProcInfo{PID: 424242}, true); err == nil {
		t.Fatal("stub Terminate succeeded; it must refuse so no signal path exists")
	}
}

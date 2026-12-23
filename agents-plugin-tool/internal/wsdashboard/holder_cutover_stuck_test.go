package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Regression for the v0.56.0 upgrade trap: a 0.55-era store whose cutover
// is permanently blocked (corrupt record + dead legacy descriptor, or a
// stale registration hiding a corrupt hosted-exec DB) must self-heal on
// the first 0.56.1 launch — unflagged refusal first on a crossing, then
// exactly one consented launch; a committed-floor pending intent recovers
// with no consent at all. Synthetic temp-dir fixtures only: the process
// seams are injected empty here (and by TestMain), the targeted stop is
// stubbed nil, and every other ladder/stage/quarantine/settlement step is
// the real file-backed production path under dashboard.lock. No live
// process, endpoint, or owner proof is ever touched.

func stuck0560RequirePreserved(t *testing.T, dir string, wants ...[]byte) {
	t.Helper()
	found := make([]bool, len(wants))
	check := func(raw []byte) {
		for i, want := range wants {
			if bytes.Equal(raw, want) {
				found[i] = true
			}
		}
	}
	root := filepath.Join(dir, wsquarantine.DirName)
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		check(raw)
		for _, line := range strings.Split(string(raw), "\n") {
			var row struct {
				Payload string `json:"payload_b64"`
			}
			if json.Unmarshal([]byte(line), &row) != nil || row.Payload == "" {
				continue
			}
			if decoded, derr := base64.StdEncoding.DecodeString(row.Payload); derr == nil {
				check(decoded)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk quarantine: %v", err)
	}
	for i, ok := range found {
		if !ok {
			t.Fatalf("quarantine lacks byte-exact evidence %q", wants[i])
		}
	}
}

func stuck0560QuarantineFiles(t *testing.T, dir string) int {
	t.Helper()
	root := filepath.Join(dir, wsquarantine.DirName)
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return 0
	}
	n := 0
	if err := filepath.WalkDir(root, func(_ string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			n++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHolderCutoverStuck0560FirstLaunch(t *testing.T) {
	const ended = "2026-12-01T00:00:01Z"
	const malformed = "{broken-record"
	const legacyBytes = "dead-legacy-python-descriptor"
	const corruptHosted = "corrupt-hosted-db-bytes"
	const corruptIntent = "{broken-intent"

	// No owner proof may leak into the fixture: the production stop that
	// would consume it is stubbed, so drop it (restoring after) instead of
	// ever presenting a credential.
	if raw, ok := os.LookupEnv(cutoverOwnerEnv); ok {
		_ = os.Unsetenv(cutoverOwnerEnv)
		t.Cleanup(func() { _ = os.Setenv(cutoverOwnerEnv, raw) })
	}

	for _, tc := range []struct {
		name       string
		floor      string // "" absent, else exact file content
		intent     string // "", "valid", "corrupt"
		unflagged  bool   // first launch refuses, consent launch recovers
		wantReason string // CutoverReason of the unflagged refusal
		twoClass   bool   // stale registration + corrupt hosted DB, no legacy file
	}{
		{"055-uncommitted-absent-marker", "0.55\n", "", true, "cutover_records_unresolved", false},
		{"055-uncommitted-prefloor-intent", "0.55\n", "valid", true, "cutover_records_unresolved", false},
		{"absent-floor-established-legacy", "", "", true, "cutover_records_unresolved", false},
		{"056-committed-pending-intent", "0.56\n", "valid", false, "", false},
		{"056-committed-corrupt-intent", "0.56\n", "corrupt", false, "", false},
		{"two-refusal-classes-stale-reg-corrupt-hosted", "0.55\n", "", true, "cutover_holders_active", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			regEnded := func(id string) string {
				return holderCutoverRegJSON(t, id, map[string]any{"ended_at": ended})
			}
			healthy := holderCutoverRecordJSON(t, "gamma", map[string]any{"holder_id": "h-gamma", "closed_at": ended})
			var rows []holderCutoverPlanCompleteRow
			if tc.twoClass {
				rows = []holderCutoverPlanCompleteRow{
					{id: "alpha", record: holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "host_pid": 77, "turn_open": true}),
						reg: holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})},
					{id: "gamma", record: healthy, reg: regEnded("gamma")},
				}
			} else {
				rows = []holderCutoverPlanCompleteRow{
					{id: "alpha", record: malformed, reg: regEnded("alpha")},
					{id: "gamma", record: healthy, reg: regEnded("gamma")},
				}
			}
			dir := seedHolderCutoverPlanCompleteRows(t, rows)
			if tc.twoClass {
				staleReg := holderCutoverRegJSON(t, "alpha", map[string]any{"host_pid": 77})
				holderCutoverWriteSession(t, dir, "alpha", "", staleReg)
				holderCutoverWriteSession(t, dir, "gamma", "", regEnded("gamma"))
				holderCutoverWriteFile(t, filepath.Join(dir, "exec-jobs.db"), corruptHosted)
				// Direct preconditions, both read-only: the stale
				// registration refuses holders-active before the hosted
				// store is consulted, while the consented stage reaches
				// the corrupt hosted DB and fails there unresolved.
				ctx := context.Background()
				if perr := preflightHolderCutoverRecords(ctx, dir); !errors.Is(perr, ErrCutoverHoldersActive) || errors.Is(perr, ErrCutoverRecordsUnresolved) {
					t.Fatalf("unconsented records preflight = %v, want holders-active only", perr)
				}
				if _, serr := stageHolderCutover(ctx, dir); serr == nil || !strings.Contains(serr.Error(), "hosted exec") || errors.Is(serr, ErrCutoverHoldersActive) {
					t.Fatalf("consented stage = %v, want hosted-exec failure without holders-active", serr)
				}
			} else {
				holderCutoverWriteSession(t, dir, "alpha", "", regEnded("alpha"))
				holderCutoverWriteSession(t, dir, "gamma", "", regEnded("gamma"))
				holderCutoverWriteFile(t, filepath.Join(dir, "holders", "legacy-descriptor"), legacyBytes)
			}
			if tc.floor != "" {
				writeTestMinorFloor(t, dir, tc.floor)
			}
			switch tc.intent {
			case "valid":
				if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
					SchemaVersion: holderCutoverIntentSchemaVersion, Floor: "0.56",
				}); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				holderCutoverWriteFile(t, filepath.Join(dir, holderCutoverIntentFile), corruptIntent)
			}
			if _, err := os.Stat(filepath.Join(dir, endpointFileName)); !os.IsNotExist(err) {
				t.Fatalf("fixture unexpectedly has a current endpoint (err=%v)", err)
			}

			agent := &cutoverRecoveryAgentHost{}
			hooks := holderCutoverStartHooks{
				stopPriorMinorHolders: func(context.Context, string) error { return nil },
				census: func(context.Context, string) ([]wsproctree.Survivor, error) {
					return nil, nil
				},
				forceStop: func(context.Context, string) ([]wsproctree.Survivor, error) {
					return nil, nil
				},
			}
			start := func(consent bool) (*Daemon, error) {
				return startDaemonWithHooks(DaemonOptions{
					Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.1", LockWait: 200 * time.Millisecond,
					CutoverStopHolders: consent, Agents: agent, Harnesses: testHarnessTraits(),
				}, func(*planUsageStore) {}, hooks)
			}

			if tc.unflagged {
				d, err := start(false)
				if d != nil {
					d.Close()
					waitDone(t, d)
					t.Fatalf("unflagged launch succeeded (%v), want refusal", err)
				}
				if got := CutoverReason(err); got != tc.wantReason {
					t.Fatalf("unflagged reason = %q, want %q (err=%v)", got, tc.wantReason, err)
				}
				if tc.floor != "" {
					if got := readTestMinorFloor(t, dir); got != tc.floor {
						t.Fatalf("floor after unflagged refusal = %q, want untouched %q", got, tc.floor)
					}
				}
				if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !os.IsNotExist(statErr) {
					t.Fatalf("endpoint published on unflagged refusal: %v", statErr)
				}
			}

			// The recovering launch: consented on a crossing, automatic
			// (unflagged) once the 0.56 floor is already committed.
			d, err := start(tc.unflagged)
			if err != nil {
				t.Fatalf("0.56.1 recovering launch: %v", err)
			}
			requireIntentAbsent(t, dir)
			if got := readTestMinorFloor(t, dir); got != "0.56\n" {
				t.Fatalf("floor after recovery = %q, want 0.56 fence", got)
			}
			if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); statErr != nil {
				t.Fatalf("endpoint missing after recovery: %v", statErr)
			}
			if tc.twoClass {
				if calls := agent.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
					t.Fatalf("settlement calls = %v, want [[alpha]]", calls)
				}
				if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 0 || reg["host_stopped"] != true {
					t.Fatalf("stale registration not repaired in place: %v", reg)
				}
				if _, statErr := os.Stat(filepath.Join(dir, "exec-jobs.db")); !os.IsNotExist(statErr) {
					t.Fatalf("corrupt hosted DB still at store root: %v", statErr)
				}
				stuck0560RequirePreserved(t, dir, []byte(corruptHosted))
			} else {
				if calls := agent.cutoverCallIDs(); len(calls) != 0 {
					t.Fatalf("settlement calls = %v, want none after quarantine restage", calls)
				}
				stuck0560RequirePreserved(t, dir, []byte(malformed), []byte(legacyBytes))
				if tc.intent == "corrupt" {
					stuck0560RequirePreserved(t, dir, []byte(corruptIntent))
				}
			}
			d.Close()
			waitDone(t, d)

			// Row-retention counts read the meta store only once the
			// daemon has released it (its open store would busy them).
			if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id = 'gamma'`); n != 1 {
				t.Fatalf("healthy gamma rows = %d, want retained", n)
			}
			wantAlpha := 0
			if tc.twoClass {
				wantAlpha = 1 // recoverable candidate retained for settlement
			}
			if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id = 'alpha'`); n != wantAlpha {
				t.Fatalf("alpha rows = %d, want %d", n, wantAlpha)
			}

			// No repeated loop: an ordinary unflagged 0.56.1 restart now
			// succeeds immediately and quarantines nothing further.
			before := stuck0560QuarantineFiles(t, dir)
			d2, err := start(false)
			if err != nil {
				t.Fatalf("unflagged restart after recovery: %v", err)
			}
			requireIntentAbsent(t, dir)
			if got := stuck0560QuarantineFiles(t, dir); got != before {
				t.Fatalf("quarantine files %d -> %d across plain restart, want stable (no loop)", before, got)
			}
			d2.Close()
			waitDone(t, d2)
		})
	}
}

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
)

// cutoverRecoveryAgentHost records which publication path the daemon took
// and can fail settlement once. It also satisfies AgentRecordValidatorHost
// so legacy agent.json fixtures import into metadata.sqlite.
type cutoverRecoveryAgentHost struct {
	stubAgentHost
	mu                  sync.Mutex
	cutoverCalls        [][]string
	ordinaryCalls       int
	cutoverErr          error
	onCutover           func(ids []string)
	validateLegacyCalls int
}

func (h *cutoverRecoveryAgentHost) StartForPublication(func(string, string), <-chan struct{}) {
	h.mu.Lock()
	h.ordinaryCalls++
	h.mu.Unlock()
}

func (h *cutoverRecoveryAgentHost) StartForCutoverPublication(_ func(string, string), _ <-chan struct{}, ids []string) error {
	h.mu.Lock()
	h.cutoverCalls = append(h.cutoverCalls, append([]string(nil), ids...))
	err := h.cutoverErr
	onCutover := h.onCutover
	h.mu.Unlock()
	if onCutover != nil {
		onCutover(ids)
	}
	return err
}

func (h *cutoverRecoveryAgentHost) ValidateLegacyRecord(string, string, []byte) error {
	h.mu.Lock()
	h.validateLegacyCalls++
	h.mu.Unlock()
	return nil
}

func (h *cutoverRecoveryAgentHost) cutoverCallIDs() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([][]string(nil), h.cutoverCalls...)
}

func seedDeadCutoverSession(t *testing.T, dir, id string) {
	t.Helper()
	holderCutoverWriteSession(t, dir, id,
		holderCutoverRecordJSON(t, id, map[string]any{"holder_id": "h-" + id, "host_pid": 77, "turn_open": true}),
		holderCutoverRegJSON(t, id, map[string]any{"host_pid": 77}))
}

func seedRunningHostedExec(t *testing.T, dir, id string) {
	t.Helper()
	store, err := execjob.OpenHostedStore(filepath.Join(dir, "exec-jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	row := execjob.HostedJobRow{
		ID: id, Owner: "alpha", Gen: 1, Tool: "exec.shell", Root: "/repo", Cwd: "/repo",
		Argv: []string{"true"}, HolderID: "h-alpha", PID: 42,
		State: execjob.HostedRunning, StartedAt: 1700000000000, Notify: true,
	}
	if err := store.Put(row); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func readHostedExecRow(t *testing.T, dir, id string) execjob.HostedJobRow {
	t.Helper()
	store, err := execjob.OpenHostedStore(filepath.Join(dir, "exec-jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.LoadMeta()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("hosted exec row %s missing from %v", id, rows)
	return execjob.HostedJobRow{}
}

func readCutoverRegistrationMap(t *testing.T, dir, id string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, sessionsDirName, id, registrationFileName))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func requireIntentAbsent(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, holderCutoverIntentFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("intent marker present (err=%v), want absent", err)
	}
}

func requireIntentPresent(t *testing.T, dir string) holderCutoverIntent {
	t.Helper()
	intent, ok, err := readHolderCutoverIntent(dir)
	if err != nil || !ok {
		t.Fatalf("intent read = (%+v, %v, %v), want present", intent, ok, err)
	}
	return intent
}

// TestHolderCutoverRecoveryFreshOptInOrderAndClear pins the ordered
// fresh-crossing commit: read-only stage -> intent -> floor -> verified
// floor -> registration/hosted reconciliation -> agent settlement ->
// intent clear -> endpoint publication, with progress reported immediately
// before cutover work and right after recovery.
func TestHolderCutoverRecoveryFreshOptInOrderAndClear(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")
	seedRunningHostedExec(t, dir, "exec_dead")

	var mu sync.Mutex
	var events []string
	record := func(event string) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}
	assertFloor := func(want string) {
		if got := readTestMinorFloor(t, dir); got != want {
			t.Errorf("floor during %s = %q, want %q", "hook", got, want)
		}
	}
	assertNoEndpoint := func() {
		if _, err := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("endpoint published before recovery completed: %v", err)
		}
	}
	agent := &cutoverRecoveryAgentHost{
		onCutover: func(ids []string) {
			record("agentCutover")
			assertFloor("0.56\n")
			assertNoEndpoint()
			requireIntentPresent(t, dir)
			reg := readCutoverRegistrationMap(t, dir, "alpha")
			if reg["host_pid"].(float64) != 0 || reg["host_stopped"] != true {
				t.Errorf("registration at settlement = %v, want repaired", reg)
			}
			row := readHostedExecRow(t, dir, "exec_dead")
			if row.State != execjob.HostedLost || row.Notice != execjob.NoticePending {
				t.Errorf("hosted row at settlement = %+v, want lost+pending notice", row)
			}
		},
	}
	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error {
			record("stop")
			assertFloor("0.55\n")
			return nil
		},
		stage: func(ctx context.Context, gotDir string) (holderCutoverStage, error) {
			record("stage")
			assertFloor("0.55\n")
			assertNoEndpoint()
			requireIntentAbsent(t, gotDir)
			if _, err := os.Stat(filepath.Join(gotDir, "metadata.sqlite")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("metadata opened before floor commit: %v", err)
			}
			if reg := readCutoverRegistrationMap(t, gotDir, "alpha"); reg["host_pid"].(float64) != 77 {
				t.Errorf("registration mutated during read-only stage: %v", reg)
			}
			return stageHolderCutover(ctx, gotDir)
		},
		writeIntent: func(gotDir string, intent holderCutoverIntent) error {
			record("writeIntent")
			assertFloor("0.55\n")
			if !reflect.DeepEqual(intent.AgentIDs, []string{"alpha"}) {
				t.Errorf("intent = %+v, want alpha only (repair/exec ids are recomputed, never persisted)", intent)
			}
			return writeHolderCutoverIntent(gotDir, intent)
		},
		updateFloor: func(gotDir, version string, floor MinorVersion, hasFloor, belowFloor bool) error {
			record("updateFloor")
			requireIntentPresent(t, gotDir)
			return updateMinorFloor(gotDir, version, floor, hasFloor, belowFloor)
		},
		reconcileRegistrations: func(gotDir string, plan holderRecordPlan, logw io.Writer) error {
			record("reconcileRegistrations")
			assertFloor("0.56\n")
			assertNoEndpoint()
			return plan.reconcileRegistrations(gotDir, logw)
		},
		reconcileHosted: func(ctx context.Context, plan execjob.HostedCutoverPlan, logw io.Writer) error {
			record("reconcileHosted")
			assertFloor("0.56\n")
			if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 0 {
				t.Errorf("hosted reconciled before registration repair: %v", reg)
			}
			return plan.Reconcile(ctx, logw)
		},
		clearIntent: func(gotDir string) error {
			record("clearIntent")
			assertNoEndpoint()
			return clearHolderCutoverIntent(gotDir)
		},
	}
	var stageMu sync.Mutex
	var stages []string
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
		OnStartupProgress: func(stage string) {
			stageMu.Lock()
			stages = append(stages, stage)
			stageMu.Unlock()
		},
	}, func(*planUsageStore) {}, hooks)
	if err != nil {
		t.Fatalf("fresh opt-in cutover: %v", err)
	}
	wantEvents := []string{"stop", "stage", "writeIntent", "updateFloor", "reconcileRegistrations", "reconcileHosted", "agentCutover", "clearIntent"}
	mu.Lock()
	gotEvents := append([]string(nil), events...)
	mu.Unlock()
	if !reflect.DeepEqual(gotEvents, wantEvents) {
		t.Fatalf("cutover event order = %v, want %v", gotEvents, wantEvents)
	}
	stageMu.Lock()
	gotStages := append([]string(nil), stages...)
	stageMu.Unlock()
	wantStages := []string{"lock", "cutover", "metadata", "subsystems", "agents", "cutover-recovered", "server"}
	if !reflect.DeepEqual(gotStages, wantStages) {
		t.Fatalf("progress stages = %v, want %v", gotStages, wantStages)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want 0.56", got)
	}
	requireIntentAbsent(t, dir)
	if _, err := os.Stat(filepath.Join(dir, endpointFileName)); err != nil {
		t.Fatalf("endpoint missing after recovery: %v", err)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
		t.Fatalf("cutover settlement calls = %v, want [[alpha]]", calls)
	}
	d.Close()
	waitDone(t, d)

	// Normal same-minor restart: no cutover hooks, no cutover progress,
	// ordinary publication path only.
	agent2 := &cutoverRecoveryAgentHost{}
	var calls int
	hooks2 := holderCutoverStartHooks{
		preflight: func(context.Context, string) error { calls++; return errors.New("preflight must be skipped") },
		stage: func(context.Context, string) (holderCutoverStage, error) {
			calls++
			return holderCutoverStage{}, errors.New("stage must be skipped")
		},
		stopPriorMinorHolders: func(context.Context, string) error { calls++; return errors.New("stop must be skipped") },
		verifyQuiescent:       func(context.Context, string) error { calls++; return errors.New("quiescence must be skipped") },
	}
	var stages2 []string
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.1", LockWait: 200 * time.Millisecond,
		Agents: agent2, Harnesses: testHarnessTraits(),
		OnStartupProgress: func(stage string) { stages2 = append(stages2, stage) },
	}, func(*planUsageStore) {}, hooks2)
	if err != nil {
		t.Fatalf("same-minor restart: %v", err)
	}
	if calls != 0 {
		t.Fatalf("same-minor restart ran %d cutover hooks, want 0", calls)
	}
	for _, s := range stages2 {
		if s == "cutover" || s == "cutover-recovered" {
			t.Fatalf("same-minor stages = %v, must not contain cutover stages", stages2)
		}
	}
	agent2.mu.Lock()
	ordinary, cutoverN := agent2.ordinaryCalls, len(agent2.cutoverCalls)
	agent2.mu.Unlock()
	if ordinary != 1 || cutoverN != 0 {
		t.Fatalf("same-minor agent calls ordinary=%d cutover=%d, want 1/0", ordinary, cutoverN)
	}
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverRecoveryCrashAfterFloorResumesWithoutConsentOrStop
// crashes after the floor commit (reconciliation failure) and proves the
// restart finishes recovery idempotently with neither the opt-in flag nor
// a destructive stop.
func TestHolderCutoverRecoveryCrashAfterFloorResumesWithoutConsentOrStop(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")
	seedRunningHostedExec(t, dir, "exec_dead")
	agent := &cutoverRecoveryAgentHost{}
	boom := errors.New("simulated crash during registration repair")

	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
		reconcileRegistrations: func(string, holderRecordPlan, io.Writer) error {
			return boom
		},
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) || errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("crashed start err = %v, want records-unresolved only", err)
	}
	if !strings.Contains(err.Error(), "intent is retained") || !strings.Contains(err.Error(), "no endpoint was published") {
		t.Fatalf("crashed start err = %q, want retained-intent guidance", err)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor after crash = %q, want committed 0.56", got)
	}
	intent := requireIntentPresent(t, dir)
	if !reflect.DeepEqual(intent.AgentIDs, []string{"alpha"}) {
		t.Fatalf("intent agent ids = %v, want [alpha]", intent.AgentIDs)
	}
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after crash: %v", statErr)
	}
	if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 77 {
		t.Fatalf("registration repaired despite crash hook: %v", reg)
	}
	if row := readHostedExecRow(t, dir, "exec_dead"); row.State != execjob.HostedRunning {
		t.Fatalf("hosted row settled despite crash: %+v", row)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 0 {
		t.Fatalf("settlement ran before crash point: %v", calls)
	}

	// Restart: no opt-in flag, stop hook fails the test if called.
	var stopCalls int
	hooks2 := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error {
			stopCalls++
			return errors.New("destructive stop must not run on pending restart")
		},
		preflight: func(context.Context, string) error {
			return errors.New("strict preflight must not run on pending restart")
		},
	}
	var stages []string
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
		OnStartupProgress: func(stage string) { stages = append(stages, stage) },
	}, func(*planUsageStore) {}, hooks2)
	if err != nil {
		t.Fatalf("pending restart: %v", err)
	}
	if stopCalls != 0 {
		t.Fatalf("pending restart ran destructive stop %d times", stopCalls)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
		t.Fatalf("pending settlement calls = %v, want [[alpha]]", calls)
	}
	requireIntentAbsent(t, dir)
	if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 0 || reg["host_stopped"] != true {
		t.Fatalf("registration after resume = %v, want repaired", reg)
	}
	if row := readHostedExecRow(t, dir, "exec_dead"); row.State != execjob.HostedLost || row.Notice != execjob.NoticePending {
		t.Fatalf("hosted row after resume = %+v, want lost+pending", row)
	}
	if !reflect.DeepEqual(stages, []string{"lock", "cutover", "metadata", "subsystems", "agents", "cutover-recovered", "server"}) {
		t.Fatalf("pending restart stages = %v", stages)
	}
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverRecoveryCrashMidRepairKeepsOriginalCandidatesProtected
// simulates a crash after registration repairs AND partial agent
// settlement (bindings cleared, turn settled, queued payloads left), where
// recomputation alone would drop the candidates. The persisted original
// IDs must be unioned back in.
func TestHolderCutoverRecoveryCrashMidRepairKeepsOriginalCandidatesProtected(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")
	seedDeadCutoverSession(t, dir, "beta")
	agent := &cutoverRecoveryAgentHost{}
	boom := errors.New("simulated crash after partial settlement")

	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
		reconcileRegistrations: func(gotDir string, plan holderRecordPlan, logw io.Writer) error {
			if err := plan.reconcileRegistrations(gotDir, logw); err != nil {
				return err
			}
			// Partial wsagent settlement before the crash: dead bindings
			// cleared and ordinary turn settled in both records. Only
			// queued-class payloads remain, so each record now recomputes
			// as settled.
			for _, id := range []string{"alpha", "beta"} {
				holderCutoverWriteSession(t, gotDir, id,
					holderCutoverRecordJSON(t, id, map[string]any{"holder_id": "", "host_pid": 0, "turn_open": false}), "")
			}
			return boom
		},
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if err == nil {
		t.Fatal("mid-repair crash start succeeded, want failure")
	}
	// Sanity: recomputation alone now sees settled records.
	plan, planErr := planHolderCutoverRecords(context.Background(), dir, true)
	if planErr != nil {
		t.Fatal(planErr)
	}
	if len(plan.agentIDs) != 0 {
		t.Fatalf("recomputed plan after partial settlement = %v, want empty (union must restore)", plan.agentIDs)
	}

	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if err != nil {
		t.Fatalf("mid-repair resume: %v", err)
	}
	calls := agent.cutoverCallIDs()
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha", "beta"}) {
		t.Fatalf("settlement calls = %v, want original union [[alpha beta]]", calls)
	}
	requireIntentAbsent(t, dir)
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverRecoverySettlementFailureRetainsIntent covers a crash
// after settlement failure (agent lifecycle error): nothing publishes, the
// marker is retained, and the next start retries settlement idempotently.
func TestHolderCutoverRecoverySettlementFailureRetainsIntent(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")
	agent := &cutoverRecoveryAgentHost{cutoverErr: errors.New("shard scan incomplete")}
	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) || !strings.Contains(err.Error(), "shard scan incomplete") {
		t.Fatalf("settlement failure err = %v, want unresolved retaining cause", err)
	}
	requireIntentPresent(t, dir)
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after settlement failure: %v", statErr)
	}

	agent.mu.Lock()
	agent.cutoverErr = nil
	agent.mu.Unlock()
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if err != nil {
		t.Fatalf("settlement retry: %v", err)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 2 {
		t.Fatalf("settlement attempts = %v, want 2 (failure + retry)", calls)
	}
	requireIntentAbsent(t, dir)
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverPreFloorIntentCleanedNotHonored proves a marker left by
// a crash between intent write and floor advance never authorizes a later
// crossing as pending recovery: the unconsented start keeps the marker
// (carrying its IDs toward a forward crossing instead of discarding the
// only settlement evidence), refuses strictly with no repair, settlement,
// metadata open, or floor advance, and only a fresh opt-in proceeds,
// carrying the preserved IDs into its settlement union.
func TestHolderCutoverPreFloorIntentCleanedNotHonored(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.56",
		AgentIDs:      []string{"alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	agent := &cutoverRecoveryAgentHost{}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("unconsented start with stale marker err = %v, want holders-active only", err)
	}
	if got := CutoverReason(err); got != "cutover_holders_active" {
		t.Fatalf("reason = %q, want cutover_holders_active", got)
	}
	// The pre-floor remnant is kept intact, never honored as consent or
	// pending recovery: a later forward crossing carries these IDs into
	// its own union instead of losing them.
	kept := requireIntentPresent(t, dir)
	if kept.SchemaVersion != holderCutoverIntentSchemaVersion || kept.Floor != "0.56" || !reflect.DeepEqual(kept.AgentIDs, []string{"alpha"}) {
		t.Fatalf("kept pre-floor intent = %+v, want v1 floor 0.56 ids [alpha]", kept)
	}
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor = %q, want untouched 0.55", got)
	}
	if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 77 {
		t.Fatalf("registration repaired by stale marker: %v", reg)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 0 {
		t.Fatalf("stale marker settled candidates: %v", calls)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("metadata opened on refused unconsented start: %v", statErr)
	}

	// Fresh consent now proceeds and completes the crossing.
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatalf("consented start after stale-marker cleanup: %v", err)
	}
	requireIntentAbsent(t, dir)
	if calls := agent.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
		t.Fatalf("consented settlement calls = %v, want [[alpha]]", calls)
	}
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverUnconsentedExecRunningClassifiesActive proves the strict
// unconsented path classifies hosted-exec running rows (recoverable dead
// holder association) as holders-active — the consent-requesting class —
// with no writes and no floor advance.
func TestHolderCutoverUnconsentedExecRunningClassifiesActive(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedRunningHostedExec(t, dir, "exec_dead")

	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Harnesses: testHarnessTraits(),
	})
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("unconsented exec-running err = %v, want holders-active only", err)
	}
	if !errors.Is(err, execjob.ErrCutoverRunning) {
		t.Fatalf("err = %v, want execjob.ErrCutoverRunning chain retained", err)
	}
	if got := CutoverReason(err); got != "cutover_holders_active" {
		t.Fatalf("reason = %q, want cutover_holders_active", got)
	}
	if !strings.Contains(err.Error(), cutoverStopHoldersHint) {
		t.Fatalf("err = %q, want stop-holders hint", err)
	}
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor = %q, want untouched 0.55", got)
	}
	requireIntentAbsent(t, dir)
	if row := readHostedExecRow(t, dir, "exec_dead"); row.State != execjob.HostedRunning {
		t.Fatalf("hosted row mutated by unconsented start: %+v", row)
	}
}

// TestHolderCutoverPendingQuiescenceRefusalRetainsIntent proves live/new
// holder work on a pending-floor restart refuses settlement (never
// misclassified as dead candidates), retains the marker, and publishes
// nothing.
func TestHolderCutoverPendingQuiescenceRefusalRetainsIntent(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	seedDeadCutoverSession(t, dir, "alpha")
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.56", AgentIDs: []string{"alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	agent := &cutoverRecoveryAgentHost{}
	hooks := holderCutoverStartHooks{
		verifyQuiescent: func(context.Context, string) error {
			return errors.New("live holder record remains")
		},
		stage: func(context.Context, string) (holderCutoverStage, error) {
			return holderCutoverStage{}, errors.New("stage must not run before quiescence")
		},
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) || errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("quiescence refusal err = %v, want records-unresolved only", err)
	}
	requireIntentPresent(t, dir)
	if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 77 {
		t.Fatalf("registration repaired despite quiescence refusal: %v", reg)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 0 {
		t.Fatalf("settlement ran despite quiescence refusal: %v", calls)
	}
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after quiescence refusal: %v", statErr)
	}
}

// TestHolderCutoverIntentCorruptionGuards proves malformed, truncated,
// future-schema, mismatched and duplicate markers after a committed floor
// fail closed with the marker retained intact: the recovery flow may
// restage read-only (stage twice: initial + post-remediation retry after
// census zero proof, with no kill) but never stops holders, never runs
// the crossing preflight, and never quarantines the marker until a
// restage actually verifies recovery.
func TestHolderCutoverIntentCorruptionGuards(t *testing.T) {
	valid := "ws-cutover-intent 1 0.56\nalpha\n#end 1\n"
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"malformed header", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte("{bad\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"trailing data", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(valid+"extra\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"future schema", func(t *testing.T, dir string) {
			body := strings.Replace(valid, "intent 1 ", "intent 99 ", 1)
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"floor below cutover", func(t *testing.T, dir string) {
			body := strings.Replace(valid, "intent 1 0.56", "intent 1 0.55", 1)
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"duplicate ids", func(t *testing.T, dir string) {
			body := "ws-cutover-intent 1 0.56\nalpha\nalpha\n#end 2\n"
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"invalid id line", func(t *testing.T, dir string) {
			body := strings.Replace(valid, "alpha\n", "bad-id\n", 1)
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"truncated mid-line", func(t *testing.T, dir string) {
			body := valid[:len(valid)-3] // cuts the sentinel line
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"truncated before sentinel", func(t *testing.T, dir string) {
			body := "ws-cutover-intent 1 0.56\nalpha\n"
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"overlong record", func(t *testing.T, dir string) {
			body := "ws-cutover-intent 1 0.56\n" + strings.Repeat("x", holderCutoverIntentMaxLineBytes+1) + "\n#end 1\n"
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink marker", func(t *testing.T, dir string) {
			target := filepath.Join(dir, "intent-target.txt")
			if err := os.WriteFile(target, []byte(valid), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, holderCutoverIntentFile)); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.56\n")
			tc.setup(t, dir)
			var stopCalls, stageCalls, preflightCalls int
			hooks := holderCutoverStartHooks{
				stopPriorMinorHolders: func(context.Context, string) error { stopCalls++; return nil },
				stage: func(context.Context, string) (holderCutoverStage, error) {
					stageCalls++
					return holderCutoverStage{}, errors.New("stage must be skipped")
				},
				preflight: func(context.Context, string) error { preflightCalls++; return nil },
			}
			markerBefore, markerErr := os.ReadFile(filepath.Join(dir, holderCutoverIntentFile))
			if markerErr != nil {
				t.Fatal(markerErr)
			}
			d, err := startDaemonWithHooks(DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
				CutoverStopHolders: true, Harnesses: testHarnessTraits(),
			}, func(*planUsageStore) {}, hooks)
			if d != nil {
				d.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "intent") {
				t.Fatalf("corrupt marker err = %v, want intent refusal", err)
			}
			if !errors.Is(err, ErrCutoverRecordsUnresolved) || errors.Is(err, ErrCutoverHoldersActive) {
				t.Fatalf("corrupt marker err = %v, want records-unresolved only", err)
			}
			// Read-only restage only: initial stage plus the post-remediation
			// retry after census zero proof. No targeted stop, no kill, and
			// no crossing preflight may run on an unverified corrupt marker.
			if stageCalls != 2 || stopCalls != 0 || preflightCalls != 0 {
				t.Fatalf("corrupt marker hooks stop/stage/preflight = %d/%d/%d, want 0/2/0", stopCalls, stageCalls, preflightCalls)
			}
			if got := readTestMinorFloor(t, dir); got != "0.56\n" {
				t.Fatalf("floor = %q, want untouched committed 0.56", got)
			}
			markerAfter, markerErr := os.ReadFile(filepath.Join(dir, holderCutoverIntentFile))
			if markerErr != nil || string(markerAfter) != string(markerBefore) {
				t.Fatalf("corrupt marker changed in place: after=%q err=%v, want byte-identical %q", markerAfter, markerErr, markerBefore)
			}
			if _, statErr := os.Lstat(filepath.Join(dir, holderCutoverIntentFile)); statErr != nil {
				t.Fatalf("corrupt marker was deleted: %v", statErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("endpoint published with corrupt marker: %v", statErr)
			}
		})
	}
}

// TestHolderCutoverIntentRoundTripBounds unit-checks the marker codec:
// normalization on write, strict reads, and union semantics.
func TestHolderCutoverIntentRoundTripBounds(t *testing.T) {
	dir := t.TempDir()
	intent := holderCutoverIntent{
		SchemaVersion: 1, Floor: "0.56",
		AgentIDs: []string{"beta", "alpha"},
	}
	if err := writeHolderCutoverIntent(dir, intent); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dir, holderCutoverIntentFile)); err != nil {
			t.Fatal(err)
		} else if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("intent mode = %o, want 0600", perm)
		}
	}
	got, ok, err := readHolderCutoverIntent(dir)
	if err != nil || !ok {
		t.Fatalf("read = (%+v,%v,%v)", got, ok, err)
	}
	if !reflect.DeepEqual(got.AgentIDs, []string{"alpha", "beta"}) || got.Floor != "0.56" || got.SchemaVersion != 1 {
		t.Fatalf("round trip = %+v, want sorted ids at floor 0.56", got)
	}
	union, err := unionCutoverAgentIDs(got.AgentIDs, []string{"beta", "gamma"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(union, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("union = %v, want [alpha beta gamma]", union)
	}
	if _, err := unionCutoverAgentIDs([]string{"bad/id"}, nil); !errors.Is(err, errHolderCutoverIntentCorrupt) {
		t.Fatalf("union invalid id err = %v, want corrupt", err)
	}
	if err := clearHolderCutoverIntent(dir); err != nil {
		t.Fatal(err)
	}
	if err := clearHolderCutoverIntent(dir); err != nil {
		t.Fatalf("second clear = %v, want idempotent nil", err)
	}
	if _, ok, err := readHolderCutoverIntent(dir); ok || err != nil {
		t.Fatalf("read after clear = (%v,%v), want absent", ok, err)
	}
}

// TestHolderCutoverPendingGuidanceFutureMinorAndTypedReason is a pure
// synthetic test: it constructs typed diagnostic errors in memory and
// never touches the process table, the filesystem, or a daemon. A
// committed 0.57 recovery must be told to restart a daemon at or above
// 0.57, never the historical 0.56 minimum, and the typed diagnostic
// (sub_reason, survivors, quarantine path, floor) must survive the
// pending/opt-in guidance wrappers with the holders-active chain severed.
func TestHolderCutoverPendingGuidanceFutureMinorAndTypedReason(t *testing.T) {
	diag := &CutoverError{
		Reason:         "cutover_records_unresolved",
		SubReason:      CutoverSubReasonStageFailed,
		Survivors:      []CutoverSurvivor{{PID: 4242, Image: "ws-mcp"}},
		QuarantinePath: filepath.Join("synthetic", "quarantine"),
		Floor:          "0.57",
		Err:            fmt.Errorf("synthetic post-commit stage failure: %w", ErrCutoverHoldersActive),
	}

	pending := holderCutoverPendingError(diag)
	if !errors.Is(pending, ErrCutoverRecordsUnresolved) || errors.Is(pending, ErrCutoverHoldersActive) {
		t.Fatalf("pending future-minor error = %v, want records-unresolved only", pending)
	}
	if got := CutoverReason(pending); got != "cutover_records_unresolved" {
		t.Fatalf("pending future-minor reason = %q, want cutover_records_unresolved", got)
	}
	extracted := ExtractCutoverDiagnostic(pending)
	if extracted.Reason != "cutover_records_unresolved" || extracted.SubReason != CutoverSubReasonStageFailed || extracted.Floor != "0.57" || extracted.QuarantinePath != diag.QuarantinePath {
		t.Fatalf("pending diagnostic = %+v, want typed 0.57 stage-failed diagnostic preserved", extracted)
	}
	if len(extracted.Survivors) != 1 || extracted.Survivors[0].PID != 4242 || extracted.Survivors[0].Image != "ws-mcp" {
		t.Fatalf("pending diagnostic survivors = %+v, want synthetic ws-mcp survivor", extracted.Survivors)
	}
	for _, want := range []string{"after minor floor 0.57 was committed", "restart a daemon at or above minor 0.57 (the committed minor floor)", "pending cutover intent is retained", "no endpoint was published"} {
		if !strings.Contains(pending.Error(), want) {
			t.Fatalf("pending future-minor error = %q, want %q", pending, want)
		}
	}
	if strings.Contains(pending.Error(), "0.56") {
		t.Fatalf("pending future-minor error = %q, must not name the historical 0.56 minimum", pending)
	}

	// An explicit committed floor wins over any diagnostic, and a bare
	// failure with no floor evidence stays generic instead of inventing
	// the historical minimum.
	explicit := holderCutoverPendingErrorFor(errors.New("synthetic settlement failure"), MinorVersion{Major: 0, Minor: 58}, true)
	if !errors.Is(explicit, ErrCutoverRecordsUnresolved) || CutoverReason(explicit) != "cutover_records_unresolved" {
		t.Fatalf("explicit-floor pending error = %v, want records-unresolved", explicit)
	}
	for _, want := range []string{"minor floor 0.58", "at or above minor 0.58"} {
		if !strings.Contains(explicit.Error(), want) {
			t.Fatalf("explicit-floor pending error = %q, want %q", explicit, want)
		}
	}
	if strings.Contains(explicit.Error(), "0.56") {
		t.Fatalf("explicit-floor pending error = %q, must not name 0.56", explicit)
	}

	generic := holderCutoverPendingError(errors.New("synthetic settlement failure"))
	if !errors.Is(generic, ErrCutoverRecordsUnresolved) || CutoverReason(generic) != "cutover_records_unresolved" {
		t.Fatalf("generic pending error = %v, want records-unresolved", generic)
	}
	for _, want := range []string{"after the minor floor was committed", "restart a daemon at or above the committed minor floor"} {
		if !strings.Contains(generic.Error(), want) {
			t.Fatalf("generic pending error = %q, want %q", generic, want)
		}
	}
	if strings.Contains(generic.Error(), "0.56") || strings.Contains(generic.Error(), "minor floor 0.") {
		t.Fatalf("generic pending error = %q, must name no minor", generic)
	}

	// The opt-in wrapper preserves the same typed diagnostic while
	// severing the holders-active chain and avoiding proof-only guidance.
	optIn := holderCutoverOptInError(diag)
	if !errors.Is(optIn, ErrCutoverRecordsUnresolved) || errors.Is(optIn, ErrCutoverHoldersActive) || CutoverReason(optIn) != "cutover_records_unresolved" {
		t.Fatalf("opt-in future-minor error = %v, want records-unresolved only", optIn)
	}
	optInDiag := ExtractCutoverDiagnostic(optIn)
	if optInDiag.SubReason != CutoverSubReasonStageFailed || optInDiag.Floor != "0.57" || len(optInDiag.Survivors) != 1 {
		t.Fatalf("opt-in diagnostic = %+v, want typed 0.57 diagnostic preserved", optInDiag)
	}
	for _, unwanted := range []string{"Ack proof", "restart the original owner"} {
		if strings.Contains(optIn.Error(), unwanted) {
			t.Fatalf("opt-in error = %q, must not contain %q", optIn, unwanted)
		}
	}
}

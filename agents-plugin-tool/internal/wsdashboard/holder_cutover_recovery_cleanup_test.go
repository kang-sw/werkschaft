package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// captureStartedListener records the pre-publication listener address via
// OnMetaReady so a failed start can prove the listener was released by
// binding the same address again.
func captureStartedListener(addr *string) func(*Daemon, *wsmeta.Store, *wsmeta.Snapshot) {
	return func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
		if d.listener != nil {
			*addr = d.listener.Addr().String()
		}
	}
}

func requireListenerReleased(t *testing.T, addr string) {
	t.Helper()
	if addr == "" {
		t.Fatal("listener address was not captured via OnMetaReady")
	}
	probe, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listener at %s still bound after failed start: %v", addr, err)
	}
	_ = probe.Close()
}

// TestHolderCutoverAgentFailureRunsFullCleanupBeforePublish proves an agent
// settlement failure routes through the same complete cleanup as an endpoint
// publication failure: listener released, BeforeUnlock drain run, no
// endpoint published, intent retained for the retry that then succeeds.
func TestHolderCutoverAgentFailureRunsFullCleanupBeforePublish(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")

	agent := &cutoverRecoveryAgentHost{cutoverErr: errors.New("shard scan incomplete")}
	var listenerAddr string
	var beforeUnlockCalls atomic.Int32
	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
		OnMetaReady:  captureStartedListener(&listenerAddr),
		BeforeUnlock: func() { beforeUnlockCalls.Add(1) },
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) || !strings.Contains(err.Error(), "shard scan incomplete") {
		t.Fatalf("agent failure err = %v, want records-unresolved retaining cause", err)
	}
	requireListenerReleased(t, listenerAddr)
	if got := beforeUnlockCalls.Load(); got == 0 {
		t.Fatal("BeforeUnlock drain did not run on agent settlement failure")
	}
	requireIntentPresent(t, dir)
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want committed 0.56", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after agent failure: %v", statErr)
	}

	// Retry with a healthy host resumes from the retained intent.
	healthy := &cutoverRecoveryAgentHost{}
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: healthy, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if err != nil {
		t.Fatalf("pending retry after agent failure: %v", err)
	}
	requireIntentAbsent(t, dir)
	if calls := healthy.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
		t.Fatalf("retry settlement calls = %v, want [[alpha]]", calls)
	}
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverClearIntentFailureRunsFullCleanupBeforePublish proves a
// clearIntent failure after successful settlement also runs the full
// pre-publication cleanup (never a hand-close of agents only): listener
// released, BeforeUnlock run, intent retained, nothing published.
func TestHolderCutoverClearIntentFailureRunsFullCleanupBeforePublish(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	seedDeadCutoverSession(t, dir, "alpha")

	agent := &cutoverRecoveryAgentHost{}
	var listenerAddr string
	var beforeUnlockCalls atomic.Int32
	hooks := holderCutoverStartHooks{
		stopPriorMinorHolders: func(context.Context, string) error { return nil },
		clearIntent: func(string) error {
			return errors.New("simulated intent clear failure")
		},
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		CutoverStopHolders: true, Agents: agent, Harnesses: testHarnessTraits(),
		OnMetaReady:  captureStartedListener(&listenerAddr),
		BeforeUnlock: func() { beforeUnlockCalls.Add(1) },
	}, func(*planUsageStore) {}, hooks)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) || !strings.Contains(err.Error(), "simulated intent clear failure") {
		t.Fatalf("clear failure err = %v, want records-unresolved retaining cause", err)
	}
	if calls := agent.cutoverCallIDs(); len(calls) != 1 {
		t.Fatalf("settlement calls before clear failure = %v, want 1 attempt", calls)
	}
	requireListenerReleased(t, listenerAddr)
	if got := beforeUnlockCalls.Load(); got == 0 {
		t.Fatal("BeforeUnlock drain did not run on clearIntent failure")
	}
	requireIntentPresent(t, dir)
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after clear failure: %v", statErr)
	}

	// Retry with production hooks completes and clears the marker.
	d2, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Agents: agent, Harnesses: testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if err != nil {
		t.Fatalf("pending retry after clear failure: %v", err)
	}
	requireIntentAbsent(t, dir)
	d2.Close()
	waitDone(t, d2)
}

// TestHolderCutoverPendingNilAgentHostRefusesNonemptyCandidates proves
// nonempty durable candidates can never silently skip settlement when no
// agent host is installed: startup refuses, retains the intent, and
// publishes nothing. (Production cmd installs the runner; registration-only
// pending work with no candidate ids is unaffected.)
func TestHolderCutoverPendingNilAgentHostRefusesNonemptyCandidates(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	seedDeadCutoverSession(t, dir, "alpha")
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.56", AgentIDs: []string{"alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	d, err := startDaemonWithHooks(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		// No Agents host at all; the validator only lets the metadata
		// legacy cutover reach agent startup, where the nil host must refuse.
		AgentRecordValidator: (&cutoverRecoveryAgentHost{}).ValidateLegacyRecord,
		Harnesses:            testHarnessTraits(),
	}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("nil-host err = %v, want records-unresolved", err)
	}
	if !strings.Contains(err.Error(), "agent host is unavailable") {
		t.Fatalf("nil-host err = %q, want unavailable-host guidance", err)
	}
	requireIntentPresent(t, dir)
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want untouched committed 0.56", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("endpoint published after nil-host refusal: %v", statErr)
	}
}

// TestHolderCutoverPendingMarkerSurvivesBelowFloor pins the committed-floor
// marker contract: compatible candidates at or above the marker floor honor
// the marker even when BelowFloor is requested (including forward retries
// under a newer committed floor), while candidates below the marker floor
// refuse with the marker retained and the committed floor untouched.
func TestHolderCutoverPendingMarkerSurvivesBelowFloor(t *testing.T) {
	for _, tc := range []struct {
		name           string
		committedFloor string
		intentFloor    string
		version        string
		wantOK         bool
		wantFloor      string
	}{
		{"compatible at intent floor with BelowFloor honored", "0.56\n", "0.56", "0.56.0-dev", true, "0.56\n"},
		{"forward retry under newer committed floor honored", "0.57\n", "0.56", "0.57.0-dev", true, "0.57\n"},
		{"below intent floor with BelowFloor refused and retained", "0.56\n", "0.56", "0.55.0-dev", false, "0.56\n"},
		{"below intent under forward floor refused and retained", "0.57\n", "0.56", "0.55.0-dev", false, "0.57\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, tc.committedFloor)
			seedDeadCutoverSession(t, dir, "alpha")
			if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
				SchemaVersion: holderCutoverIntentSchemaVersion,
				Floor:         tc.intentFloor, AgentIDs: []string{"alpha"},
			}); err != nil {
				t.Fatal(err)
			}
			agent := &cutoverRecoveryAgentHost{}
			d, err := startDaemonWithHooks(DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: tc.version, LockWait: 200 * time.Millisecond,
				BelowFloor: true, Agents: agent, Harnesses: testHarnessTraits(),
			}, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
			if tc.wantOK {
				if err != nil {
					t.Fatalf("compatible pending start: %v", err)
				}
				requireIntentAbsent(t, dir)
				if calls := agent.cutoverCallIDs(); len(calls) != 1 || !reflect.DeepEqual(calls[0], []string{"alpha"}) {
					t.Fatalf("settlement calls = %v, want [[alpha]]", calls)
				}
				if got := readTestMinorFloor(t, dir); got != tc.wantFloor {
					t.Fatalf("floor = %q, want %q", got, tc.wantFloor)
				}
				d.Close()
				waitDone(t, d)
				return
			}
			if d != nil {
				d.Close()
			}
			if !errors.Is(err, ErrCutoverRecordsUnresolved) || errors.Is(err, ErrCutoverHoldersActive) {
				t.Fatalf("below-intent err = %v, want records-unresolved only", err)
			}
			requireIntentPresent(t, dir)
			if got := readTestMinorFloor(t, dir); got != tc.wantFloor {
				t.Fatalf("floor = %q, want untouched %q", got, tc.wantFloor)
			}
			if calls := agent.cutoverCallIDs(); len(calls) != 0 {
				t.Fatalf("settlement ran for below-intent candidate: %v", calls)
			}
			if reg := readCutoverRegistrationMap(t, dir, "alpha"); reg["host_pid"].(float64) != 77 {
				t.Fatalf("registration repaired by refused below-intent start: %v", reg)
			}
			if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("endpoint published after below-intent refusal: %v", statErr)
			}
		})
	}
}

// TestHolderCutoverRecoveredStageOnEmptyCrossings proves the timing-leaf
// boundary still holds after the cleanup refactor: a strict (unconsented)
// clean crossing and an opt-in crossing with an empty staged plan both emit
// "cutover" then "cutover-recovered".
func TestHolderCutoverRecoveredStageOnEmptyCrossings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		optIn bool
	}{
		{"strict clean crossing", false},
		{"opt-in empty staged plan", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			var stages []string
			opts := DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
				Harnesses:         testHarnessTraits(),
				OnStartupProgress: func(stage string) { stages = append(stages, stage) },
			}
			var d *Daemon
			var err error
			if tc.optIn {
				opts.CutoverStopHolders = true
				hooks := holderCutoverStartHooks{
					stopPriorMinorHolders: func(context.Context, string) error { return nil },
				}
				d, err = startDaemonWithHooks(opts, func(*planUsageStore) {}, hooks)
			} else {
				d, err = startDaemonWithHooks(opts, func(*planUsageStore) {}, defaultHolderCutoverStartHooks())
			}
			if err != nil {
				t.Fatalf("empty crossing start: %v (stages=%v)", err, stages)
			}
			cutoverAt, recoveredAt := -1, -1
			for i, stage := range stages {
				switch stage {
				case successorStageCutover:
					cutoverAt = i
				case successorStageCutoverRecovered:
					recoveredAt = i
				}
			}
			if cutoverAt < 0 || recoveredAt < 0 || recoveredAt < cutoverAt {
				t.Fatalf("stages = %v, want cutover before cutover-recovered", stages)
			}
			requireIntentAbsent(t, dir)
			d.Close()
			waitDone(t, d)
		})
	}
}

// TestHolderCutoverIntentLargeRoundTrip proves a consented candidate set
// beyond the old arbitrary 4096-id bound round-trips through the marker
// (write normalization sorts; read returns the complete sorted set).
func TestHolderCutoverIntentLargeRoundTrip(t *testing.T) {
	dir := t.TempDir()
	const total = 5001
	want := make([]string, 0, total)
	for i := 0; i < total; i++ {
		// 60-char valid reply ids: agent000000xxxx... (zero-padded prefix
		// keeps lexicographic order identical to numeric order).
		want = append(want, fmt.Sprintf("%06d", i)+strings.Repeat("x", 54))
	}
	// Reverse input: write normalization must sort.
	input := make([]string, 0, total)
	for i := total - 1; i >= 0; i-- {
		input = append(input, want[i])
	}
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion, Floor: "0.56", AgentIDs: input,
	}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := readHolderCutoverIntent(dir)
	if err != nil || !ok {
		t.Fatalf("large read = (%v,%v)", ok, err)
	}
	if !reflect.DeepEqual(got.AgentIDs, want) {
		t.Fatalf("large round trip mismatch: got %d ids, want %d sorted ids", len(got.AgentIDs), len(want))
	}
	union, err := unionCutoverAgentIDs(got.AgentIDs, []string{"zzzzzz"})
	if err != nil {
		t.Fatal(err)
	}
	if len(union) != total+1 || union[total] != "zzzzzz" {
		t.Fatalf("large union = %d ids, want %d ending in zzzzzz", len(union), total+1)
	}
}

// TestHolderCutoverIntentCorruptMarkersUnit covers corrupt-marker reads at
// the codec level (truncation, count mismatch, ordering, trailing data,
// empty files) and proves diagnostics never echo raw marker content.
func TestHolderCutoverIntentCorruptMarkersUnit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		leakage string
	}{
		{"empty file", "", ""},
		{"header only", "ws-cutover-intent 1 0.56\n", ""},
		{"count mismatch", "ws-cutover-intent 1 0.56\nalpha\n#end 2\n", ""},
		{"sentinel without newline", "ws-cutover-intent 1 0.56\nalpha\n#end 1", ""},
		{"out of order ids", "ws-cutover-intent 1 0.56\nbeta\nalpha\n#end 2\n", "beta"},
		{"trailing blank line", "ws-cutover-intent 1 0.56\nalpha\n#end 1\n\n", ""},
		{"invalid id leaks nothing", "ws-cutover-intent 1 0.56\nbad-secret-id\nalpha\n#end 2\n", "bad-secret-id"},
		{"noncanonical floor leaks nothing", "ws-cutover-intent 1 00.56\nalpha\n#end 1\n", "00.56"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, ok, err := readHolderCutoverIntent(dir)
			if !ok {
				t.Fatal("corrupt marker read reported absent, want present-but-corrupt")
			}
			if !errors.Is(err, errHolderCutoverIntentCorrupt) {
				t.Fatalf("corrupt marker err = %v, want corrupt class", err)
			}
			if tc.leakage != "" && strings.Contains(err.Error(), tc.leakage) {
				t.Fatalf("diagnostic leaked raw marker content %q: %v", tc.leakage, err)
			}
			if _, statErr := os.Lstat(filepath.Join(dir, holderCutoverIntentFile)); statErr != nil {
				t.Fatalf("corrupt marker was deleted by read: %v", statErr)
			}
		})
	}
	if _, err := unionCutoverAgentIDs([]string{"bad-secret"}, nil); err == nil || strings.Contains(err.Error(), "bad-secret") {
		t.Fatalf("union diagnostic = %v, want corrupt class without raw id", err)
	}
}

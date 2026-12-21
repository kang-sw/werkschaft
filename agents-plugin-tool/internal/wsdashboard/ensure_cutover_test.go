package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A healthy prior-minor predecessor on a first crossing must refuse as
// holders-active without any disk census, spawn, successor preparation, or
// predecessor shutdown on the unconsented path: the caller requests
// explicit --cutover-stop-holders consent and the successor's locked
// stop/stage owns the real classification afterwards.
func TestEnsureCutoverLivePredecessorSkipsCensusAndDrain(t *testing.T) {
	for _, spawnBefore := range []bool{false, true} {
		mode := "direct"
		if spawnBefore {
			mode = "prepared"
		}
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			var shutdownCalled atomic.Bool
			srv, _ := cutoverOldServer(t, dir, &shutdownCalled)
			defer srv.Close()

			var preflightCalls, spawnCalls, prepareCalls atomic.Int32
			hooks := holderCutoverStartHooks{
				preflight: func(context.Context, string) error {
					preflightCalls.Add(1)
					return errors.New("census must not run while a healthy predecessor serves")
				},
			}
			opts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
				spawnCalls.Add(1)
				return errors.New("spawn must not run on the unconsented live-predecessor path")
			})
			opts.HTTP = srv.Client()
			opts.SpawnBeforeShutdown = spawnBefore
			opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
				prepareCalls.Add(1)
				return nil, errors.New("prepare must not run on the unconsented live-predecessor path")
			}
			outcome, err := ensureWithHooks(context.Background(), opts, hooks)
			if outcome != OutcomeUnavailable || err == nil ||
				!errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) ||
				strings.Count(err.Error(), cutoverStopHoldersHint) != 1 ||
				!strings.Contains(err.Error(), "healthy prior-minor predecessor is running") ||
				!strings.Contains(err.Error(), "predecessor, minor floor, and original data are unchanged") {
				t.Fatalf("Ensure = (%s, %v), want typed holders-active live-predecessor refusal", outcome, err)
			}
			if preflightCalls.Load() != 0 {
				t.Fatalf("preflight census calls = %d, want 0 while predecessor is healthy", preflightCalls.Load())
			}
			if spawnCalls.Load() != 0 || prepareCalls.Load() != 0 {
				t.Fatalf("spawn/prepare calls = %d/%d, want 0/0", spawnCalls.Load(), prepareCalls.Load())
			}
			if shutdownCalled.Load() {
				t.Fatal("predecessor was drained on the unconsented path")
			}
			if got := readTestMinorFloor(t, dir); got != "0.55\n" {
				t.Fatalf("floor after live-predecessor refusal = %q, want 0.55\\n", got)
			}
		})
	}
}

// The cutover phase is a bounded window of its own: entering it at the
// "cutover" stage neither consumes nor extends the startup window, repeat
// observations never re-arm it, "cutover-recovered" arms the ordinary
// startup window once, and a stalled cutover times out as cutover.
func TestWaitForSuccessorBudgetCutoverPhase(t *testing.T) {
	now := time.Unix(0, 0)
	startup := 10 * time.Second

	t.Run("progression arms each phase once", func(t *testing.T) {
		b := newSuccessorWaitBudgetCutover(now, startup, true, time.Minute)
		if got := b.observeStage(now.Add(9*time.Second), false, "lock"); got != "" {
			t.Fatalf("lock stage = %q, want no transition", got)
		}
		if rearmed := b.consumeRearm(); rearmed != 0 {
			t.Fatalf("lock stage rearmed %s, want 0", rearmed)
		}
		cutoverAt := now.Add(9 * time.Second)
		if got := b.observeStage(cutoverAt, true, successorStageCutover); got != "" {
			t.Fatalf("cutover stage = %q", got)
		}
		if rearmed := b.consumeRearm(); rearmed != time.Minute {
			t.Fatalf("cutover rearmed %s, want %s", rearmed, time.Minute)
		}
		if !b.deadline.Equal(cutoverAt.Add(time.Minute)) {
			t.Fatalf("cutover deadline = %v, want %v", b.deadline, cutoverAt.Add(time.Minute))
		}
		// The same stage reported again must not extend the window.
		if got := b.observeStage(cutoverAt.Add(30*time.Second), false, successorStageCutover); got != "" {
			t.Fatalf("repeat cutover stage = %q", got)
		}
		if rearmed := b.consumeRearm(); rearmed != 0 {
			t.Fatalf("repeat cutover rearmed %s, want 0", rearmed)
		}
		if !b.deadline.Equal(cutoverAt.Add(time.Minute)) {
			t.Fatalf("deadline extended by repeat observation: %v", b.deadline)
		}
		recoveredAt := cutoverAt.Add(30 * time.Second)
		if got := b.observeStage(recoveredAt, false, successorStageCutoverRecovered); got != "" {
			t.Fatalf("recovered stage = %q", got)
		}
		if rearmed := b.consumeRearm(); rearmed != startup {
			t.Fatalf("recovered rearmed %s, want startup %s", rearmed, startup)
		}
		if !b.deadline.Equal(recoveredAt.Add(startup)) {
			t.Fatalf("startup deadline = %v, want %v", b.deadline, recoveredAt.Add(startup))
		}
		// A second recovered report is not a new window.
		if got := b.observeStage(recoveredAt.Add(time.Second), false, successorStageCutoverRecovered); got != "" {
			t.Fatalf("repeat recovered stage = %q", got)
		}
		if rearmed := b.consumeRearm(); rearmed != 0 {
			t.Fatalf("repeat recovered rearmed %s, want 0", rearmed)
		}
	})

	t.Run("stalled cutover times out in its own phase", func(t *testing.T) {
		b := newSuccessorWaitBudgetCutover(now, startup, false, time.Minute)
		if got := b.observeStage(now, false, successorStageCutover); got != "" {
			t.Fatalf("cutover stage = %q", got)
		}
		if got := b.observeStage(now.Add(time.Minute), false, successorStageCutover); !strings.Contains(got, "cutover timeout") {
			t.Fatalf("stalled cutover = %q, want cutover timeout", got)
		}
	})

	t.Run("same-minor stages never enter the cutover phase", func(t *testing.T) {
		b := newSuccessorWaitBudgetCutover(now, startup, false, time.Minute)
		for _, stage := range []string{"", "lock", "metadata", "subsystems", "agents", "server"} {
			if got := b.observeStage(now.Add(time.Second), false, stage); got != "" {
				t.Fatalf("stage %q = %q, want no timeout", stage, got)
			}
			if rearmed := b.consumeRearm(); rearmed != 0 {
				t.Fatalf("stage %q rearmed %s, want 0", stage, rearmed)
			}
		}
		if got := b.observeStage(now.Add(startup), false, "server"); !strings.Contains(got, "startup timeout") {
			t.Fatalf("same-minor stall = %q, want startup timeout", got)
		}
	})
}

// Drive the observed successor wait with a fake clock: cutover work that
// outlasts the whole post-handoff startup window still succeeds when the
// successor keeps reporting progress, a stalled cutover fails in its own
// phase, and cancellation ends the wait promptly.
func TestWaitForSuccessorCutoverPhaseProgress(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Unix(0, 0)

	type observation struct {
		at    time.Duration
		ep    Endpoint
		err   error
		stage string
	}
	run := func(t *testing.T, ctx context.Context, observations []observation, wantArms []time.Duration, fillTicks bool) (bool, string) {
		t.Helper()
		ticks := make(chan time.Time, len(observations))
		if fillTicks {
			for range observations {
				ticks <- now
			}
		}
		i := 0
		stageCalls := 0
		var arms []time.Duration
		var log strings.Builder
		opts := EnsureOptions{
			Version: "1.0.0",
			SuccessorProgress: func() (string, uint64) {
				idx := stageCalls
				stageCalls++
				if idx >= len(observations) {
					idx = len(observations) - 1
				}
				return observations[idx].stage, uint64(idx + 1)
			},
		}
		got := waitForSuccessorObserved(ctx, testClient(), opts, "old", false, &log,
			newSuccessorWaitBudget(now, DefaultStartWait, true), ticks, nil, func(wait time.Duration) {
				arms = append(arms, wait)
			},
			func() (Endpoint, error, time.Time) {
				if i >= len(observations) {
					t.Fatal("wait consumed all fixture events")
				}
				event := observations[i]
				i++
				return event.ep, event.err, now.Add(event.at)
			})
		if fmt.Sprint(arms) != fmt.Sprint(wantArms) {
			t.Fatalf("arms = %v, want %v (log %s)", arms, wantArms, log.String())
		}
		return got, log.String()
	}

	t.Run("progression outlasts the startup window", func(t *testing.T) {
		// Handoff+cutover at 100s, recovered at 270s, healthy at 400s: far
		// past handoff+DefaultStartWait (295s), so only the distinct
		// cutover phase plus the recovered-armed startup window can pass.
		got, log := run(t, context.Background(), []observation{
			{0, Endpoint{Token: "old"}, nil, "lock"},
			{100 * time.Second, Endpoint{}, os.ErrNotExist, successorStageCutover},
			{270 * time.Second, Endpoint{}, os.ErrNotExist, successorStageCutoverRecovered},
			{400 * time.Second, d.endpoint, nil, "server"},
		}, []time.Duration{CutoverPhaseWait, DefaultStartWait}, true)
		if !got {
			t.Fatalf("progressing cutover successor rejected (log %s)", log)
		}
	})

	t.Run("stalled cutover readiness fails in cutover phase", func(t *testing.T) {
		got, log := run(t, context.Background(), []observation{
			{0, Endpoint{Token: "old"}, nil, "lock"},
			{100 * time.Second, Endpoint{}, os.ErrNotExist, successorStageCutover},
			{100*time.Second + CutoverPhaseWait, Endpoint{}, os.ErrNotExist, successorStageCutover},
		}, []time.Duration{CutoverPhaseWait}, true)
		if got || !strings.Contains(log, "cutover timeout") {
			t.Fatalf("stalled cutover = %v (log %s), want cutover timeout", got, log)
		}
	})

	t.Run("cancel ends the wait during cutover", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// No ticks are filled: with a tick also ready the select could pick
		// it over the already-closed Done channel and loop past the single
		// fixture observation.
		got, log := run(t, ctx, []observation{
			{0, Endpoint{Token: "old"}, nil, successorStageCutover},
		}, []time.Duration{CutoverPhaseWait}, false)
		if got || !strings.Contains(log, "context canceled") {
			t.Fatalf("canceled cutover wait = %v (log %s), want context canceled", got, log)
		}
	})
}

// A crossing with no pending work still emits the recovery boundary:
// strict preflight success and an opt-in empty staged plan both report
// "cutover" before "cutover-recovered" before publication.
func TestHolderCutoverRecoveredStageForCrossingWithoutPendingWork(t *testing.T) {
	run := func(t *testing.T, optIn bool, hooks holderCutoverStartHooks) []string {
		t.Helper()
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		var mu sync.Mutex
		var stages []string
		d, err := startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
			CutoverStopHolders: optIn, Harnesses: testHarnessTraits(),
			OnStartupProgress: func(stage string) {
				mu.Lock()
				stages = append(stages, stage)
				mu.Unlock()
			},
		}, func(*planUsageStore) {}, hooks)
		if err != nil {
			t.Fatalf("no-work crossing start: %v", err)
		}
		defer func() {
			d.Close()
			waitDone(t, d)
		}()
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor after no-work crossing = %q, want 0.56\\n", got)
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); statErr != nil {
			t.Fatalf("endpoint missing after no-work crossing: %v", statErr)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), stages...)
	}
	assertStages := func(t *testing.T, stages []string) {
		t.Helper()
		cutoverAt, recoveredAt := -1, -1
		for i, stage := range stages {
			switch stage {
			case successorStageCutover:
				if cutoverAt >= 0 {
					t.Fatalf("cutover stage emitted twice: %v", stages)
				}
				cutoverAt = i
			case successorStageCutoverRecovered:
				if recoveredAt >= 0 {
					t.Fatalf("cutover-recovered stage emitted twice: %v", stages)
				}
				recoveredAt = i
			}
		}
		if cutoverAt < 0 || recoveredAt < 0 || cutoverAt > recoveredAt {
			t.Fatalf("stages = %v, want cutover before cutover-recovered", stages)
		}
	}

	t.Run("strict preflight", func(t *testing.T) {
		var preflightCalls atomic.Int32
		stages := run(t, false, holderCutoverStartHooks{
			preflight: func(context.Context, string) error {
				preflightCalls.Add(1)
				return nil
			},
			stopPriorMinorHolders: func(context.Context, string) error {
				t.Error("stop ran on the unconsented strict path")
				return errors.New("stop must be skipped")
			},
			stage: func(context.Context, string) (holderCutoverStage, error) {
				t.Error("stage ran on the unconsented strict path")
				return holderCutoverStage{}, errors.New("stage must be skipped")
			},
		})
		if preflightCalls.Load() != 1 {
			t.Fatalf("locked preflight calls = %d, want 1", preflightCalls.Load())
		}
		assertStages(t, stages)
	})

	t.Run("opt-in empty plan", func(t *testing.T) {
		var stopCalls, stageCalls atomic.Int32
		stages := run(t, true, holderCutoverStartHooks{
			preflight: func(context.Context, string) error {
				t.Error("preflight ran on the opt-in path")
				return errors.New("preflight must be skipped")
			},
			stopPriorMinorHolders: func(context.Context, string) error {
				stopCalls.Add(1)
				return nil
			},
			stage: func(context.Context, string) (holderCutoverStage, error) {
				stageCalls.Add(1)
				return holderCutoverStage{}, nil
			},
			writeIntent: func(string, holderCutoverIntent) error {
				t.Error("intent written for an empty staged plan")
				return errors.New("intent must be skipped")
			},
		})
		if stopCalls.Load() != 1 || stageCalls.Load() != 1 {
			t.Fatalf("stop/stage calls = %d/%d, want 1/1", stopCalls.Load(), stageCalls.Load())
		}
		assertStages(t, stages)
	})
}

// When the in-process successor already recorded its typed failure, the
// failed-wait guidance reuses it instead of repeating the classification
// census; without a known failure the bounded census still runs.
func TestEnsureWaitGuidanceReusesSuccessorFailureWithoutCensus(t *testing.T) {
	activeErr := fmt.Errorf("holder child is still running: %w", ErrCutoverHoldersActive)
	for _, tc := range []struct {
		name     string
		optIn    bool
		known    bool
		wantIs   error
		wantHint bool
	}{
		{"known failure without opt-in", false, true, ErrCutoverHoldersActive, true},
		{"known failure with opt-in", true, true, ErrCutoverRecordsUnresolved, false},
		{"unknown failure keeps census", false, false, ErrCutoverHoldersActive, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			var censusCalls atomic.Int32
			hooks := holderCutoverStartHooks{
				preflight: func(context.Context, string) error {
					censusCalls.Add(1)
					return activeErr
				},
			}.normalize()
			opts := EnsureOptions{Dir: dir, Version: "0.56.0-dev", CutoverStopHolders: tc.optIn}
			if tc.known {
				opts.SuccessorFailure = func() error { return activeErr }
			}
			outcome, err := ensureWaitUnavailable(context.Background(), opts, hooks, io.Discard)
			if outcome != OutcomeUnavailable || err == nil || !errors.Is(err, tc.wantIs) {
				t.Fatalf("guidance = (%s, %v), want %v", outcome, err, tc.wantIs)
			}
			if tc.wantHint && strings.Count(err.Error(), cutoverStopHoldersHint) != 1 {
				t.Fatalf("guidance = %q, want exactly one opt-in hint", err)
			}
			if !tc.wantHint && strings.Contains(err.Error(), cutoverStopHoldersHint) {
				t.Fatalf("guidance = %q, must not carry the opt-in hint", err)
			}
			wantCalls := int32(0)
			if !tc.known {
				wantCalls = 1
			}
			if censusCalls.Load() != wantCalls {
				t.Fatalf("classification census calls = %d, want %d", censusCalls.Load(), wantCalls)
			}
		})
	}
}

// While an admitted in-process successor is still inside its cutover
// phase (latched "cutover" progress, no failure recorded yet), and
// while the observer context has already ended, the failed-wait
// guidance must not repeat the classification census: the successor's
// own locked scan is in flight and a second scan would duplicate it
// (and race its writes). Typed classification is preserved for a
// recorded failure and for a normally-expired detached wait.
func TestEnsureWaitGuidanceSkipsCensusWhileSuccessorInFlight(t *testing.T) {
	activeErr := fmt.Errorf("holder child is still running: %w", ErrCutoverHoldersActive)
	newHooks := func(calls *atomic.Int32) holderCutoverStartHooks {
		return holderCutoverStartHooks{
			preflight: func(context.Context, string) error {
				calls.Add(1)
				return activeErr
			},
		}.normalize()
	}
	assertGeneric := func(t *testing.T, outcome Outcome, err error) {
		t.Helper()
		if outcome != OutcomeUnavailable || err == nil ||
			!strings.Contains(err.Error(), "successor did not become ready") ||
			!strings.Contains(err.Error(), "restart the original owner") ||
			errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) {
			t.Fatalf("guidance = (%s, %v), want generic precommit guidance without typed census class", outcome, err)
		}
	}

	t.Run("admitted cutover in progress skips census", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		var censusCalls atomic.Int32
		opts := EnsureOptions{
			Dir:              dir,
			Version:          "0.56.0-dev",
			SuccessorFailure: func() error { return nil },
			SuccessorProgress: func() (string, uint64) {
				return successorStageCutover, 3
			},
		}
		outcome, err := ensureWaitUnavailable(context.Background(), opts, newHooks(&censusCalls), io.Discard)
		assertGeneric(t, outcome, err)
		if censusCalls.Load() != 0 {
			t.Fatalf("census calls = %d, want 0 while admitted cutover is in progress", censusCalls.Load())
		}
	})

	t.Run("ended observer context skips census", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var censusCalls atomic.Int32
		opts := EnsureOptions{Dir: dir, Version: "0.56.0-dev"}
		outcome, err := ensureWaitUnavailable(ctx, opts, newHooks(&censusCalls), io.Discard)
		assertGeneric(t, outcome, err)
		if censusCalls.Load() != 0 {
			t.Fatalf("census calls = %d, want 0 after the observer ended", censusCalls.Load())
		}
	})

	t.Run("recorded failure still wins over in-flight signals", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var censusCalls atomic.Int32
		opts := EnsureOptions{
			Dir:              dir,
			Version:          "0.56.0-dev",
			SuccessorFailure: func() error { return activeErr },
			SuccessorProgress: func() (string, uint64) {
				return successorStageCutover, 3
			},
		}
		outcome, err := ensureWaitUnavailable(ctx, opts, newHooks(&censusCalls), io.Discard)
		if outcome != OutcomeUnavailable || !errors.Is(err, ErrCutoverHoldersActive) {
			t.Fatalf("guidance = (%s, %v), want typed recorded failure", outcome, err)
		}
		if censusCalls.Load() != 0 {
			t.Fatalf("census calls = %d, want 0 with a recorded failure", censusCalls.Load())
		}
	})
}

// zeroSuccessorProgress models an in-process successor that never
// reports a cutover stage. Fake timeout tests install it so a tiny
// StartWait keeps the legacy short budget and expires into census
// classification; the genuine detached budget is exercised directly
// below and by the binary-level detached CLI test.
func zeroSuccessorProgress() (string, uint64) { return "", 0 }

// A detached successor (no progress callback) known to cross the floor
// or resume a pending recovery gets the phased detached budget: the
// drain window first when draining, then handoff re-arms the remaining
// cutover+startup span. Detection reads only the floor marker and
// Lstat-s the intent marker.
func TestWaitForSuccessorBudgetDetachedCutoverPhase(t *testing.T) {
	now := time.Unix(0, 0)
	startup := 10 * time.Second
	cutover := time.Minute

	t.Run("draining budget starts with drain window and re-arms remaining phases", func(t *testing.T) {
		b := newSuccessorWaitBudgetDetachedCutover(now, startup, true, cutover)
		wantDeadline := now.Add(SuccessorLockWait)
		if !b.deadline.Equal(wantDeadline) {
			t.Fatalf("deadline = %v, want %v", b.deadline, wantDeadline)
		}
		if reason := b.observeStage(now.Add(SuccessorLockWait-1*time.Second), false, ""); reason != "" {
			t.Fatalf("during drain = %q, want no timeout", reason)
		}
		handoffAt := now.Add(SuccessorLockWait / 2)
		if reason := b.observeStage(handoffAt, true, ""); reason != "" {
			t.Fatalf("at handoff = %q, want no timeout", reason)
		}
		if rearmed := b.consumeRearm(); rearmed != cutover+startup {
			t.Fatalf("handoff rearm = %s, want %s", rearmed, cutover+startup)
		}
		if want := handoffAt.Add(cutover + startup); !b.deadline.Equal(want) {
			t.Fatalf("post-handoff deadline = %v, want %v", b.deadline, want)
		}
		if reason := b.observeStage(handoffAt.Add(cutover+startup-1*time.Second), false, ""); reason != "" {
			t.Fatalf("inside cutover+startup span = %q, want no timeout", reason)
		}
		if reason := b.observeStage(handoffAt.Add(cutover+startup), false, ""); !strings.Contains(reason, "cutover timeout") {
			t.Fatalf("expiry = %q, want cutover timeout", reason)
		}
	})

	t.Run("draining without handoff expires as handoff timeout", func(t *testing.T) {
		b := newSuccessorWaitBudgetDetachedCutover(now, startup, true, cutover)
		if reason := b.observeStage(now.Add(SuccessorLockWait), false, ""); !strings.Contains(reason, "predecessor handoff timeout") {
			t.Fatalf("drain expiry = %q, want predecessor handoff timeout", reason)
		}
	})

	t.Run("absence budget is cutover plus startup", func(t *testing.T) {
		b := newSuccessorWaitBudgetDetachedCutover(now, startup, false, cutover)
		if want := now.Add(cutover + startup); !b.deadline.Equal(want) {
			t.Fatalf("deadline = %v, want %v", b.deadline, want)
		}
		if reason := b.observeStage(now.Add(cutover+startup-time.Second), false, ""); reason != "" {
			t.Fatalf("inside span = %q, want no timeout", reason)
		}
		if reason := b.observeStage(now.Add(cutover+startup), false, ""); !strings.Contains(reason, "cutover timeout") {
			t.Fatalf("expiry = %q, want cutover timeout", reason)
		}
	})
}

// The linker-injected test override shortens only the detached
// cutover phase for binary-level tests; invalid or oversized values
// fall back to the production phase so it can never widen a budget.
// The parser is pure, so this table mutates no shared test state.
func TestDetachedCutoverPhaseWaitForTestParsing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{
		{"", CutoverPhaseWait},
		{"1ms", time.Millisecond},
		{"2s", 2 * time.Second},
		{"bogus", CutoverPhaseWait},
		{"0s", CutoverPhaseWait},
		{"-1s", CutoverPhaseWait},
		{"3s", CutoverPhaseWait},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			if got := parseDetachedCutoverPhaseWait(tc.raw); got != tc.want {
				t.Fatalf("parseDetachedCutoverPhaseWait(%q) = %s, want %s", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSuccessorCutoverPendingDetection(t *testing.T) {
	t.Run("crossing candidate is pending", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		if !successorCutoverPending(EnsureOptions{Dir: dir, Version: "0.56.0-dev"}) {
			t.Fatal("crossing candidate not detected as cutover-pending")
		}
	})
	t.Run("post-crossing candidate without intent is not pending", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		if successorCutoverPending(EnsureOptions{Dir: dir, Version: "0.56.1"}) {
			t.Fatal("post-crossing candidate without intent detected as pending")
		}
	})
	t.Run("pending intent counts after the floor advanced", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
			SchemaVersion: holderCutoverIntentSchemaVersion,
			Floor:         "0.56", AgentIDs: []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}
		if !successorCutoverPending(EnsureOptions{Dir: dir, Version: "0.56.1"}) {
			t.Fatal("pending intent not detected")
		}
	})
	t.Run("unreadable intent content still counts by presence alone", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		// Presence is Lstat-only: garbage (or a large streamed intent)
		// counts as pending without ever reading the content.
		if err := os.WriteFile(filepath.Join(dir, holderCutoverIntentFile), []byte("not a valid intent\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !successorCutoverPending(EnsureOptions{Dir: dir, Version: "0.56.1"}) {
			t.Fatal("present intent with unreadable content not detected as pending")
		}
	})
}

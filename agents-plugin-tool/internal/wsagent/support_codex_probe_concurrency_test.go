package wsagent

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSupportChoicesColdCodexProbeAllowsConcurrentSelectorsAndInvalidation verifies
// that a cold foreground Codex model probe does not hold Support's mutex across
// the subprocess: concurrent selector reads return pending immediately,
// InvalidateChoices supersedes/clears state synchronously without waiting on the
// gated process, fresh post-invalidation results resolve cleanly, and releasing
// the superseded process never overwrites the newer post-invalidation state.
func TestSupportChoicesColdCodexProbeAllowsConcurrentSelectorsAndInvalidation(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })

	srv := startCodexProbeTestServer(t)
	home := filepath.Join(t.TempDir(), "homeA")
	writeValidCodexAuth(t, home)

	t.Setenv("CODEX_HOME", home)
	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, "hold_models")

	gate := srv.holdNext("gate_models")
	var gateOnce sync.Once
	releaseGate := func() {
		gateOnce.Do(func() { close(gate) })
	}
	t.Cleanup(releaseGate)

	now := time.Now()
	r := NewRunner(Options{
		Dir:    t.TempDir(),
		Config: testConfig(t),
		Backends: map[string]BackendRegistration{
			BackendCodex: {
				Backend: CodexBackend{
					Command:          fakeCodexCommand(t),
					ResolveCodexHome: func() string { return home },
				},
				LeadProfile:     LeadProfileCodex,
				PermissionModes: CodexPermissionModes,
			},
		},
	})
	s := NewSupport(SupportOptions{
		Runner: r,
		Dir:    t.TempDir(),
		Now:    func() time.Time { return now },
	})

	// 1. Start the foreground cold Support.Choices call and wait until the real
	//    fake Codex app-server child blocks on gate_models.
	fgDone := make(chan ChoicesAnswer, 1)
	fgSettled := make(chan struct{})
	go func() {
		defer close(fgSettled)
		fgDone <- s.Choices(context.Background())
	}()
	t.Cleanup(func() {
		releaseGate()
		wstestutil.WaitSignal(t, "foreground probe cleanup", fgSettled)
	})
	srv.waitEvent(t, "gate_models")

	// 2. While the cold subprocess is still gated, a concurrent selector read
	//    must finish immediately without blocking on choicesMu and report pending.
	selCh := make(chan ChoicesAnswer, 1)
	go func() {
		selCh <- s.Choices(context.Background())
	}()
	selAns := waitCodexProbeResult(t, selCh, "concurrent selector read during cold codex probe")
	if !selAns.PickersPending {
		t.Fatalf("expected PickersPending=true while cold codex probe is gated, got %+v", selAns)
	}

	// 3. Switch the fixture mode to post-invalidation state ("codex-a-only") and
	//    run InvalidateChoices while the gated subprocess is still held;
	//    invalidation must return synchronously without waiting on gate release.
	t.Setenv(envCodexProbeMode, "by_home")
	invDone := make(chan struct{})
	go func() {
		s.InvalidateChoices(BackendCodex)
		close(invDone)
	}()
	wstestutil.WaitSignal(t, "InvalidateChoices completes before gated codex release", invDone)

	// 4. A fresh request completes while the old process gate remains held.
	// Keep the bounded wait outside Choices: a wait predicate must not itself
	// block in a subprocess.
	freshCh := make(chan ChoicesAnswer, 1)
	go func() { freshCh <- s.Choices(context.Background()) }()
	freshAns := waitCodexProbeResult(t, freshCh, "fresh post-invalidation choices")
	fresh := harnessByName(t, freshAns, BackendCodex)
	if freshAns.PickersPending || fresh.Error != "" || len(fresh.Models) != 1 || fresh.Models[0].ID != "codex-a-only" {
		t.Fatalf("fresh post-invalidation choices = %+v, pending=%v", fresh, freshAns.PickersPending)
	}

	// 5. Release the superseded process gate and wait for the original foreground
	//    call to finish; its stale result must never overwrite fresh state.
	releaseGate()
	_ = waitCodexProbeResult(t, fgDone, "superseded foreground Choices return")

	finalAns := s.Choices(context.Background())
	if finalAns.PickersPending {
		t.Fatalf("unexpected PickersPending=true after settling: %+v", finalAns)
	}
	codex := harnessByName(t, finalAns, BackendCodex)
	if codex.Error != "" || len(codex.Models) != 1 || codex.Models[0].ID != "codex-a-only" {
		t.Fatalf("stale result overwrote fresh post-invalidation codex state: %+v", codex)
	}
}

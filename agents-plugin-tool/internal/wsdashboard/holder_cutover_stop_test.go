package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cutoverStopRun struct {
	done chan struct{}
	err  error
}

func launchCutoverStop(ctx context.Context, dir string) *cutoverStopRun {
	r := &cutoverStopRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.err = stopPriorMinorHolders(ctx, dir)
	}()
	return r
}

func waitCutoverStop(t *testing.T, r *cutoverStopRun) error {
	t.Helper()
	wstestutil.WaitSignal(t, "cutover stop returned", r.done)
	return r.err
}

func requireCutoverStopRefusal(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("stop refusal = %v, want ErrCutoverRecordsUnresolved", err)
	}
	if errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("stop refusal = %v, must not wrap ErrCutoverHoldersActive", err)
	}
	if strings.Contains(err.Error(), cutoverStopHoldersHint) {
		t.Fatalf("stop refusal = %q, must not carry the non-opt-in hint", err)
	}
}

func requireCutoverRecordPresent(t *testing.T, f *cutoverHolderFixture) {
	t.Helper()
	if _, err := os.Stat(f.recordPath); err != nil {
		t.Fatalf("holder record missing while refusal must preserve it: %v", err)
	}
}

func requireCutoverRecordGone(t *testing.T, f *cutoverHolderFixture) {
	t.Helper()
	if _, err := os.Stat(f.recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after successful stop: %v", err)
	}
}

// spawnOrphanCutoverChild reserves and spawns a child on a short-lived
// connection and closes that connection, leaving the child running with no
// consuming attachment. Only then can the stop routine's AttachOrphan claim
// succeed; a Hub-owned child is never orphan-stolen.
func spawnOrphanCutoverChild(t *testing.T, f *cutoverHolderFixture) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	spawner, err := core.Dial(ctx, f.svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := spawner.Reserve(ctx)
	if err != nil {
		_ = spawner.Close()
		t.Fatal(err)
	}
	if _, err := spawner.Spawn(ctx, core.SpawnSpec{
		ChildID: raw, Kind: "worker", Mode: "pipe", Argv: []string{"fixture"},
		Cwd: f.dir, Env: []string{},
	}); err != nil {
		_ = spawner.Close()
		t.Fatal(err)
	}
	if err := spawner.Close(); err != nil {
		t.Fatal(err)
	}
	f.waitChild(func(st core.Status) bool {
		return st.ChildID == raw && st.State == "running" && !st.Acked
	}, "orphaned running child")
	return raw
}

func TestHolderCutoverStopOrphanedChildRecoversViaOwnerAck(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	fixture := startCutoverHolderFixture(t, dir)
	raw := spawnOrphanCutoverChild(t, fixture)

	runCtx, runCancel := wstestutil.WaitContext(t)
	defer runCancel()
	ctx, cancel := context.WithCancel(runCtx)
	defer cancel()
	run := launchCutoverStop(ctx, dir)

	// Causal barrier: the exit below exists only because the stop routine
	// orphan-stopped the previously running child.
	fixture.waitChild(func(st core.Status) bool {
		return st.ChildID == raw && st.State == "exited" && !st.Acked
	}, "orphan-stopped child exit awaiting original-owner Ack")
	requireCutoverRecordPresent(t, fixture)
	if got := fixture.exits.Load(); got != 0 {
		t.Fatalf("durable exits before owner adoption = %d, want 0", got)
	}
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor advanced during refused stop = %q, want 0.55\\n", got)
	}

	// Without original-consumer Ack proof the routine must not shut the
	// holder down, retire the record, or fabricate an Ack.
	cancel()
	err := waitCutoverStop(t, run)
	requireCutoverStopRefusal(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled in chain", err)
	}
	requireCutoverRecordPresent(t, fixture)
	fixture.waitChild(func(st core.Status) bool {
		return st.ChildID == raw && st.State == "exited" && !st.Acked
	}, "preserved unacked exit after canceled stop")

	// The original owner re-adopts through its normal Hub census, which
	// durably persists the exit before issuing its own Ack.
	fixture.hub.Scan()
	fixture.waitChild(func(st core.Status) bool {
		return st.ChildID == raw && st.State == "exited" && st.Acked
	}, "original owner durable exit and Ack for orphan-stopped child")
	wstestutil.Wait(t, "durable exit persisted before Ack", func() (bool, string) {
		return fixture.exits.Load() == 1, "exits=" + strconv.Itoa(int(fixture.exits.Load()))
	})
	durable := filepath.Join(dir, "durable-exits")
	entries, err := os.ReadDir(durable)
	if err != nil || len(entries) != 1 {
		t.Fatalf("durable exit files = %v (%v), want exactly one", entries, err)
	}
	durableRaw, err := os.ReadFile(filepath.Join(durable, entries[0].Name()))
	if err != nil || !strings.Contains(string(durableRaw), `"code":7`) {
		t.Fatalf("durable exit = %q (%v), want the fake child exit code 7", durableRaw, err)
	}

	// A fresh stop now observes Ack proof for every affected exit, retires
	// the holder, and awaits the record unlink. The floor still has not moved.
	ctx2, cancel2 := wstestutil.WaitContext(t)
	defer cancel2()
	if err := stopPriorMinorHolders(ctx2, dir); err != nil {
		t.Fatalf("retry stop after owner Ack: %v", err)
	}
	requireCutoverRecordGone(t, fixture)
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor advanced by stop alone = %q, want 0.55\\n", got)
	}

	// Only the subsequent daemon start may advance the floor.
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.0-dev", LockWait: 200 * time.Millisecond,
		Harnesses: testHarnessTraits(),
	})
	if err != nil {
		t.Fatalf("StartDaemon after proven stop: %v", err)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor after StartDaemon = %q, want 0.56\\n", got)
	}
	d.Close()
	waitDone(t, d)
}

func TestHolderCutoverStopRefusesReservedAndUnackedUntilOwnerSettles(t *testing.T) {
	for _, kind := range []string{"reserved", "unacked"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			fixture := startCutoverHolderFixture(t, dir)
			id := fixture.startRacing(kind)

			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			requireCutoverStopRefusal(t, stopPriorMinorHolders(ctx, dir))
			requireCutoverRecordPresent(t, fixture)
			if got := readTestMinorFloor(t, dir); got != "0.55\n" {
				t.Fatalf("floor after refusal = %q, want 0.55\\n", got)
			}
			wantState := "reserved"
			if kind == "unacked" {
				wantState = "exited"
				if got := fixture.exits.Load(); got != 0 {
					t.Fatalf("durable exits while owner gated = %d, want 0 (no fabricated proof)", got)
				}
			}
			fixture.waitChild(func(st core.Status) bool {
				return st.State == wantState && !st.Acked
			}, "preserved "+kind+" child after refusal")

			// Recoverable: the original owner settles through its normal
			// durable path, then a retry may retire the idle holder.
			fixture.consumeRacing(kind, id)
			if err := stopPriorMinorHolders(ctx, dir); err != nil {
				t.Fatalf("retry stop after owner settlement: %v", err)
			}
			requireCutoverRecordGone(t, fixture)
		})
	}
}

func TestHolderCutoverStopMixedUnackedAndRunningPreservesSiblings(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	fixture := startCutoverHolderFixture(t, dir)

	gate := &cutoverExitGate{gate: make(chan struct{}), entered: make(chan struct{})}
	fixture.mu.Lock()
	fixture.gate = gate
	fixture.mu.Unlock()
	fixture.launch(true)
	fixture.launch(true)
	wstestutil.Wait(t, "two running children", func() (bool, string) {
		children := fixture.children()
		return len(children) == 2, sprintChildren(children)
	})

	fixture.mu.Lock()
	first := fixture.procs[0]
	fixture.mu.Unlock()
	first.finish()
	wstestutil.WaitSignal(t, "original owner entered durable exit gate", gate.entered)

	countState := func(state string, acked bool) int {
		n := 0
		for _, st := range fixture.children() {
			if st.State == state && st.Acked == acked {
				n++
			}
		}
		return n
	}
	wstestutil.Wait(t, "one unacked exit beside one running sibling", func() (bool, string) {
		return countState("exited", false) == 1 && countState("running", false) == 1,
			"children=" + sprintChildren(fixture.children())
	})

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	requireCutoverStopRefusal(t, stopPriorMinorHolders(ctx, dir))
	requireCutoverRecordPresent(t, fixture)
	if got := countState("running", false); got != 1 {
		t.Fatalf("running siblings after refusal = %d, want 1 (no orphan stop beside unacked exit)", got)
	}
	if got := countState("exited", false); got != 1 {
		t.Fatalf("unacked exits after refusal = %d, want 1 preserved", got)
	}
	if got := fixture.exits.Load(); got != 0 {
		t.Fatalf("durable exits while owner gated = %d, want 0", got)
	}

	// Both results stay recoverable: finish the sibling, release the
	// owner's durable gate, and require both Ack proofs before retiring.
	fixture.finishLatest()
	close(gate.gate)
	wstestutil.Wait(t, "both children durably exited and Acked", func() (bool, string) {
		children := fixture.children()
		acked := 0
		for _, st := range children {
			if st.State == "exited" && st.Acked {
				acked++
			}
		}
		return acked == 2, sprintChildren(children)
	})
	wstestutil.Wait(t, "two durable exits persisted", func() (bool, string) {
		return fixture.exits.Load() == 2, strconv.Itoa(int(fixture.exits.Load()))
	})
	if err := stopPriorMinorHolders(ctx, dir); err != nil {
		t.Fatalf("retry stop after both settlements: %v", err)
	}
	requireCutoverRecordGone(t, fixture)
}

func sprintChildren(children []core.Status) string {
	parts := make([]string, 0, len(children))
	for _, st := range children {
		parts = append(parts, st.ChildID+":"+st.State)
	}
	return strings.Join(parts, ",")
}

func TestHolderCutoverStopHubOwnedRunningChildIsNotOrphanStopped(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	fixture := startCutoverHolderFixture(t, dir)
	id := fixture.launch(true)
	running := fixture.waitChild(func(st core.Status) bool {
		return st.State == "running" && !st.Acked
	}, "Hub-owned running child")

	// Causal ownership proof: while the Hub connection holds the child,
	// an orphan-only claim is refused pre-admission.
	probeCtx, probeCancel := wstestutil.WaitContext(t)
	defer probeCancel()
	if _, err := fixture.client.AttachOrphan(probeCtx, running.ChildID, 0); err == nil {
		t.Fatal("AttachOrphan succeeded on a Hub-owned child, want refusal")
	}

	runCtx, runCancel := wstestutil.WaitContext(t)
	defer runCancel()
	ctx, cancel := context.WithCancel(runCtx)
	defer cancel()
	run := launchCutoverStop(ctx, dir)
	cancel()
	err := waitCutoverStop(t, run)
	requireCutoverStopRefusal(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled in chain", err)
	}
	requireCutoverRecordPresent(t, fixture)
	fixture.waitChild(func(st core.Status) bool {
		return st.ChildID == running.ChildID && st.State == "running" && !st.Acked
	}, "Hub-owned child still running after canceled stop")

	// The owner settles normally and a retry stops the idle holder.
	fixture.consumeRacing("live", id)
	ctx2, cancel2 := wstestutil.WaitContext(t)
	defer cancel2()
	if err := stopPriorMinorHolders(ctx2, dir); err != nil {
		t.Fatalf("retry stop after owner settlement: %v", err)
	}
	requireCutoverRecordGone(t, fixture)
}

func TestHolderCutoverStopLegacyRecordsRefuseWithoutMutation(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	legacyDir := filepath.Join(dir, "holders")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyDir, "legacy.json")
	if err := os.WriteFile(legacyPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := cutoverOldTreeSnapshot(t, dir)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	err := stopPriorMinorHolders(ctx, dir)
	requireCutoverStopRefusal(t, err)
	if !strings.Contains(err.Error(), "legacy holder descriptor remains") {
		t.Fatalf("legacy stop refusal = %v, want legacy descriptor evidence", err)
	}
	if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
		t.Fatalf("legacy refusal changed the tree:\nbefore %v\nafter  %v", before, after)
	}
	if got := readTestMinorFloor(t, dir); got != "0.55\n" {
		t.Fatalf("floor after legacy refusal = %q, want 0.55\\n", got)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := stopPriorMinorHolders(ctx2, dir); !errors.Is(err, ErrCutoverRecordsUnresolved) || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled stop = %v, want records-unresolved wrapping context canceled before any scan", err)
	}
}

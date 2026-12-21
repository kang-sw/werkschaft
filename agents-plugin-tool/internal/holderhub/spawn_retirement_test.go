package holderhub

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Regression coverage for the Launch-to-Spawn reservation handoff
// (261222-bug-holderhub-spawn-retiring-generation-errstopping-gap, items
// 1-3): a reserved entry keeps its generation admission pin
// (pendingSpawn, g.inflight == 1) from Launch* until Spawn consumes it,
// Stop, Close, or a fence sweep releases it exactly once.
//
// retireOtherHashes is synchronous, so assertions immediately after it
// are a causal barrier: no sleep or poll proves the sweep stayed out.

type srEnv struct {
	mode  string
	h     *Hub
	g     *generation
	svc   *core.Service
	clock *coreShardClock
	wire  *coreShardWire
	root  string
	id    string
	procs func() []*process
}

// srSetup launches a real reservation through the named production
// path. Native/PTY services get a fake clock so remote reservation
// expiry cannot race an assertion; only the tenant expiry test
// advances it.
func srSetup(t *testing.T, mode string) *srEnv {
	t.Helper()
	env := &srEnv{mode: mode}
	switch mode {
	case "launchWith":
		env.clock = newCoreShardClock()
		clock := env.clock
		h, svc, _, g, _, _ := fixture(t, nil, func(o *core.Options) { o.Clock = clock })
		env.h, env.svc, env.g = h, svc, g
		id, err := h.LaunchWith(lrWorker)
		if err != nil {
			t.Fatal(err)
		}
		env.id = id
	case "launchShard":
		f := newCoreShardFixture(t)
		env.h, env.g, env.svc = f.h, f.g, f.s
		env.clock, env.wire, env.root = f.clock, f.wire, f.root
		env.procs = func() []*process {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]*process(nil), f.processes...)
		}
		env.id = coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	case "ptyLaunch":
		env.clock = newCoreShardClock()
		clock := env.clock
		h, svc, g, _ := retirementFixture(t, "pty", nil, func(o *core.Options) { o.Clock = clock })
		env.h, env.svc, env.g = h, svc, g
		env.id = launchPTY(t, h, "terminal")
	default:
		t.Fatalf("unknown sr mode %q", mode)
	}
	return env
}

func (env *srEnv) state() (inflight int, pending, present, retiring bool) {
	env.h.mu.Lock()
	defer env.h.mu.Unlock()
	inflight = env.g.inflight
	retiring = env.g.retiring
	if e := env.h.entries[env.id]; e != nil {
		present = true
		pending = e.pendingSpawn
	}
	return inflight, pending, present, retiring
}

func srRequirePin(t *testing.T, env *srEnv, msg string, wantInflight int, wantPending, wantPresent bool) {
	t.Helper()
	inflight, pending, present, _ := env.state()
	if inflight != wantInflight || pending != wantPending || present != wantPresent {
		t.Fatalf("%s: inflight=%d pending=%v present=%v, want inflight=%d pending=%v present=%v",
			msg, inflight, pending, present, wantInflight, wantPending, wantPresent)
	}
	if present && entryOf(env.h, env.id).generation != env.g {
		t.Fatalf("%s: entry generation is not the launched generation", msg)
	}
}

func (env *srEnv) spawnSpec() wsholder.SpawnSpec {
	if env.mode == "ptyLaunch" {
		return wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pty", Rows: 31, Cols: 97, Env: map[string]string{}}
	}
	return wsholder.SpawnSpec{Argv: []string{"fixture"}, Cwd: env.root, Env: map[string]string{}, Mode: "pipe"}
}

func srSpawn(t *testing.T, env *srEnv) {
	t.Helper()
	if _, err := env.h.Spawn(env.id, env.spawnSpec()); err != nil {
		t.Fatalf("Spawn on launched reservation: %v", err)
	}
}

// srSweepBlocked asserts the synchronous retirement sweep stayed out:
// the pin kept g.retiring false and the entry present.
func srSweepBlocked(t *testing.T, env *srEnv, msg string) {
	t.Helper()
	env.h.retireOtherHashes() // Synchronous pass is the negative barrier.
	_, _, _, retiring := env.state()
	srRequirePin(t, env, msg, 1, true, true)
	if retiring {
		t.Fatalf("%s: sweep set retiring despite the pendingSpawn pin", msg)
	}
	if env.svc.State() != "accepting" {
		t.Fatalf("%s: sweep closed the generation: %s", msg, env.svc.State())
	}
}

func srStopUnknown(t *testing.T, env *srEnv, msg string) {
	t.Helper()
	if err := env.h.Stop(env.id); !errors.Is(err, wsholder.ErrUnknownHolder) {
		t.Fatalf("%s: Stop=%v, want ErrUnknownHolder", msg, err)
	}
	srRequirePin(t, env, msg, 0, false, false)
}

// TestSpawnRetirementLaunchShardPinBlocksSweepUntilSpawn is verification
// item 1 for the Core tenant LaunchShard path.
func TestSpawnRetirementLaunchShardPinBlocksSweepUntilSpawn(t *testing.T) {
	env := srSetup(t, "launchShard")
	srRequirePin(t, env, "after LaunchShard", 1, true, true)

	env.h.mu.Lock()
	env.h.drainOnly[env.g.record.ID] = true
	env.h.mu.Unlock()
	srSweepBlocked(t, env, "retirement sweep during Launch-to-Spawn handoff")

	srSpawn(t, env)
	srRequirePin(t, env, "after Spawn consumed the pin", 0, false, true)
	// Let the child exit naturally: a hub Stop racing the retirement
	// worker's claim would be refused as ErrStopping by persistExit
	// while generation.retiring is set, so the exit (whose Ack the
	// exit-retry path settles) is the deterministic clean ending.
	procs := env.procs()
	if len(procs) == 0 {
		t.Fatal("tenant Spawn started no process")
	}
	procs[len(procs)-1].finish()
	env.h.retireOtherHashes()
	wstestutil.WaitSignal(t, "old tenant generation retired after child exit", env.svc.Done())
	if n := env.wire.count("shutdown"); n != 1 {
		t.Fatalf("physical shutdowns=%d, want 1", n)
	}
}

// TestSpawnRetirementLaunchWithPinBlocksSweepUntilSpawn is verification
// item 1 for the native LaunchWith path.
func TestSpawnRetirementLaunchWithPinBlocksSweepUntilSpawn(t *testing.T) {
	env := srSetup(t, "launchWith")
	srRequirePin(t, env, "after LaunchWith", 1, true, true)

	expectedHash(t, env.h, "core", strings.Repeat("b", 64))
	srSweepBlocked(t, env, "retirement sweep during Launch-to-Spawn handoff")

	srSpawn(t, env)
	srRequirePin(t, env, "after Spawn consumed the pin", 0, false, true)
	if err := env.h.Stop(env.id); err != nil {
		t.Fatal(err)
	}
	env.h.retireOtherHashes()
	waitRetired(t, env.h, env.svc, env.g)
}

// TestSpawnRetirementPTYLaunchPinBlocksSweepUntilSpawn is verification
// item 1 for the PTY Launch path.
func TestSpawnRetirementPTYLaunchPinBlocksSweepUntilSpawn(t *testing.T) {
	env := srSetup(t, "ptyLaunch")
	srRequirePin(t, env, "after PTY Launch", 1, true, true)

	expectedHash(t, env.h, "pty", strings.Repeat("b", 64))
	srSweepBlocked(t, env, "retirement sweep during Launch-to-Spawn handoff")

	srSpawn(t, env)
	srRequirePin(t, env, "after Spawn consumed the pin", 0, false, true)
	if err := env.h.Stop(env.id); err != nil {
		t.Fatal(err)
	}
	env.h.retireOtherHashes()
	waitRetired(t, env.h, env.svc, env.g)
}

// TestSpawnRetirementSpawnErrorSplit is verification item 2, plus
// Stop-after-failed-Spawn: live-hub draining/replaced refusals are
// ErrHolderDraining (never ErrStopping), missing entries keep their
// unknown/detached errors, and a failed Spawn leaves nothing to stop.
func TestSpawnRetirementSpawnErrorSplit(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		h, _, _, _, _, _ := fixture(t, nil)
		h.mu.Lock()
		stopping := h.stopping || h.closed
		h.mu.Unlock()
		if stopping {
			t.Fatal("hub unexpectedly stopping")
		}
		_, err := h.Spawn(mapped("missing:1"), wsholder.SpawnSpec{})
		if !errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrStopping) {
			t.Fatalf("missing core Spawn=%v, want ErrUnknownHolder", err)
		}
		var draining *core.ErrHolderDraining
		if errors.As(err, &draining) {
			t.Fatalf("missing core Spawn reported draining: %v", err)
		}
		_, err = h.Spawn(mappedKind("pty", "missing:1"), wsholder.SpawnSpec{})
		if !errors.Is(err, wsholder.ErrDetached) || errors.Is(err, wsholder.ErrStopping) {
			t.Fatalf("missing PTY Spawn=%v, want ErrDetached", err)
		}
	})

	for _, mode := range []string{"launchWith", "launchShard", "ptyLaunch"} {
		t.Run("retiring-"+mode, func(t *testing.T) {
			env := srSetup(t, mode)
			srRequirePin(t, env, "after Launch", 1, true, true)
			raw := entryOf(env.h, env.id).raw
			lrRetiring(env.h, env.g, true)

			_, err := env.h.Spawn(env.id, env.spawnSpec())
			var draining *core.ErrHolderDraining
			if !errors.As(err, &draining) || draining.HolderID != raw {
				t.Fatalf("retiring Spawn=%v, want ErrHolderDraining(%s)", err, raw)
			}
			if errors.Is(err, wsholder.ErrStopping) || errors.Is(err, wsholder.ErrUnknownHolder) {
				t.Fatalf("retiring Spawn conflated its refusal: %v", err)
			}
			srRequirePin(t, env, "after draining Spawn retired the reservation", 0, false, false)
			srStopUnknown(t, env, "Stop after failed Spawn")
		})
	}

	t.Run("replaced-launchWith", func(t *testing.T) {
		env := srSetup(t, "launchWith")
		raw := entryOf(env.h, env.id).raw
		env.h.mu.Lock()
		replacement := &generation{record: env.g.record, clients: env.g.clients, coreShardCapable: env.g.coreShardCapable}
		env.h.generations[env.g.record.ID] = replacement
		env.h.mu.Unlock()
		t.Cleanup(func() {
			env.h.mu.Lock()
			if env.h.generations[env.g.record.ID] == replacement {
				env.h.generations[env.g.record.ID] = env.g
			}
			env.h.mu.Unlock()
		})

		_, err := env.h.Spawn(env.id, env.spawnSpec())
		var draining *core.ErrHolderDraining
		if !errors.As(err, &draining) || draining.HolderID != raw {
			t.Fatalf("replaced Spawn=%v, want ErrHolderDraining(%s)", err, raw)
		}
		if errors.Is(err, wsholder.ErrStopping) {
			t.Fatalf("replaced Spawn conflated ErrStopping: %v", err)
		}
		srRequirePin(t, env, "after replaced Spawn retired the reservation", 0, false, false)
		srStopUnknown(t, env, "Stop after failed Spawn")
	})
}

// TestSpawnRetirementStoppingReleasesPendingWithoutStop is the genuine
// shutdown half of item 2: h.stopping set directly (no Stop call) makes
// Spawn refuse with ErrStopping and release the transferred pin.
func TestSpawnRetirementStoppingReleasesPendingWithoutStop(t *testing.T) {
	for _, mode := range []string{"launchWith", "launchShard", "ptyLaunch"} {
		t.Run(mode, func(t *testing.T) {
			env := srSetup(t, mode)
			srRequirePin(t, env, "after Launch", 1, true, true)
			t.Cleanup(func() {
				env.h.mu.Lock()
				env.h.stopping = false
				env.h.mu.Unlock()
			})
			env.h.mu.Lock()
			env.h.stopping = true
			env.h.mu.Unlock()

			_, err := env.h.Spawn(env.id, env.spawnSpec())
			if !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("stopping Spawn=%v, want ErrStopping", err)
			}
			var draining *core.ErrHolderDraining
			if errors.As(err, &draining) {
				t.Fatalf("stopping Spawn reported draining: %v", err)
			}
			// No Stop was called: the refusal itself released the pin.
			srRequirePin(t, env, "after stopping Spawn refusal", 0, false, false)
		})
	}
}

// TestSpawnRetirementStopReleasesPinAndRetiresAfterRemoteExpiry is the
// Stop half of item 3: Stop (and double-Stop) release the pin exactly
// once, and the old generation then retires - for the tenant-capable
// Core only after the remote reservation expires on the fake clock,
// because its final inventory pins physical shutdown until expiry.
func TestSpawnRetirementStopReleasesPinAndRetiresAfterRemoteExpiry(t *testing.T) {
	for _, mode := range []string{"launchWith", "launchShard", "ptyLaunch"} {
		t.Run(mode, func(t *testing.T) {
			env := srSetup(t, mode)
			srRequirePin(t, env, "after Launch", 1, true, true)

			if err := env.h.Stop(env.id); err != nil {
				t.Fatalf("Stop reserved=%v", err)
			}
			srRequirePin(t, env, "after Stop", 0, false, false)
			srStopUnknown(t, env, "double Stop")

			switch mode {
			case "launchShard":
				env.h.mu.Lock()
				env.h.drainOnly[env.g.record.ID] = true
				env.h.mu.Unlock()
				env.h.retireOtherHashes() // Synchronous barrier.
				if n := env.wire.count("shutdown"); n != 0 || env.svc.State() != "accepting" {
					t.Fatalf("unexpired remote reservation allowed shutdown: count=%d state=%s", n, env.svc.State())
				}
				env.clock.advance(20 * time.Second)
				env.h.mu.Lock()
				env.h.dirtyShardLocked(env.g)
				env.h.mu.Unlock()
				env.h.retireOtherHashes()
				wstestutil.WaitSignal(t, "tenant retired after remote expiry", env.svc.Done())
				if n := env.wire.count("shutdown"); n != 1 {
					t.Fatalf("physical shutdowns=%d, want 1", n)
				}
			case "launchWith":
				// Legacy/native retirement treats a reserved remote
				// child as eligible (generation_retirement_test.go),
				// so no fake-clock expiry is needed here.
				expectedHash(t, env.h, "core", strings.Repeat("b", 64))
				env.h.retireOtherHashes()
				waitRetired(t, env.h, env.svc, env.g)
			case "ptyLaunch":
				expectedHash(t, env.h, "pty", strings.Repeat("b", 64))
				env.h.retireOtherHashes()
				waitRetired(t, env.h, env.svc, env.g)
			}
		})
	}
}

// TestSpawnRetirementAbandonedCloseAndStopAllFenced is the abandoned
// half of item 3: a Launch* caller that never calls Spawn or Stop
// cannot deadlock Close or a fenced stop; both sweep the pin.
func TestSpawnRetirementAbandonedCloseAndStopAllFenced(t *testing.T) {
	for _, mode := range []string{"launchWith", "launchShard", "ptyLaunch"} {
		t.Run("close-"+mode, func(t *testing.T) {
			env := srSetup(t, mode)
			srRequirePin(t, env, "after Launch", 1, true, true)
			done := make(chan struct{})
			go func() {
				defer close(done)
				env.h.Close()
			}()
			wstestutil.WaitSignal(t, "abandoned Close completed", done)
			srRequirePin(t, env, "after Close swept the reservation", 0, false, false)
			if _, err := env.h.Spawn(env.id, env.spawnSpec()); !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("post-Close Spawn=%v, want ErrStopping", err)
			}
		})
		t.Run("stopAll-"+mode, func(t *testing.T) {
			env := srSetup(t, mode)
			srRequirePin(t, env, "after Launch", 1, true, true)
			stopped := make(chan struct{})
			var releaseFence func()
			var releaseOnce sync.Once
			release := func() {
				releaseOnce.Do(func() {
					if releaseFence != nil {
						releaseFence()
					}
				})
			}
			t.Cleanup(func() {
				wstestutil.WaitSignal(t, "StopAllFenced joined", stopped)
				release()
			})
			go func() {
				defer close(stopped)
				_, releaseFence = env.h.StopAllFenced()
			}()
			wstestutil.WaitSignal(t, "abandoned StopAllFenced completed", stopped)
			release()
			srRequirePin(t, env, "after StopAllFenced swept the reservation", 0, false, false)
			env.h.mu.Lock()
			stopping := env.h.stopping
			env.h.mu.Unlock()
			if stopping {
				t.Fatal("fence release left the hub stopping")
			}
		})
	}
}

// TestSpawnRetirementManagedPostReserveClose parks launchManaged after
// a successful Reserve (the launchReserved hook runs outside locks,
// immediately before publication), lets Close set closed and sweep,
// then resumes publication: no entry may appear and the launch
// admission is released exactly once.
func TestSpawnRetirementManagedPostReserveClose(t *testing.T) {
	for _, mode := range []string{"launchWith", "ptyLaunch"} {
		t.Run(mode, func(t *testing.T) {
			var h *Hub
			var g *generation
			if mode == "ptyLaunch" {
				hh, gg, _, _, _ := ptyHub(t)
				h, g = hh, gg
			} else {
				hh, _, _, gg, _, _ := fixture(t, nil)
				h, g = hh, gg
			}
			entered := make(chan struct{})
			releaseCh := make(chan struct{})
			var enterOnce, releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(releaseCh) }) }
			h.launchReserved = func() {
				enterOnce.Do(func() { close(entered) })
				<-releaseCh
			}
			launchDone := make(chan struct{})
			closeDone := make(chan struct{})
			var closeStarted atomic.Bool
			var launchID string
			var launchErr error
			t.Cleanup(func() {
				unblock()
				wstestutil.WaitSignal(t, "post-Reserve launch joined", launchDone)
				if closeStarted.Load() {
					wstestutil.WaitSignal(t, "post-Reserve Close joined", closeDone)
				}
			})
			go func() {
				defer close(launchDone)
				if mode == "ptyLaunch" {
					launchID, launchErr = h.Launch(json.RawMessage(`{"kind":"terminal"}`))
				} else {
					launchID, launchErr = h.LaunchWith(lrWorker)
				}
			}()
			wstestutil.WaitSignal(t, "launch parked after Reserve", entered)

			closeStarted.Store(true)
			go func() {
				defer close(closeDone)
				h.Close()
			}()
			// Causal barrier: Close holds mu through closed=true and the
			// pending sweep, so observing closed under mu proves both ran.
			wstestutil.Wait(t, "hub closed before publication", func() (bool, string) {
				h.mu.Lock()
				defer h.mu.Unlock()
				return h.closed, "closed=false"
			})
			unblock()
			wstestutil.WaitSignal(t, "post-Reserve launch returned", launchDone)
			wstestutil.WaitSignal(t, "Close completed after late publication refusal", closeDone)
			if launchID != "" || !errors.Is(launchErr, wsholder.ErrStopping) {
				t.Fatalf("late publication launch=(%q,%v), want ErrStopping", launchID, launchErr)
			}
			h.mu.Lock()
			entries, inflight, selecting := len(h.entries), g.inflight, h.selecting
			h.mu.Unlock()
			if entries != 0 || inflight != 0 || selecting != 0 {
				t.Fatalf("late publication left entries=%d inflight=%d selecting=%d", entries, inflight, selecting)
			}
		})
	}
}

// TestSpawnRetirementAttemptedAmbiguousRetainsCensus covers an
// attempted Spawn whose outcome is ambiguous (mirroring
// TestAmbiguousSpawnDoesNotAllocateReplacement): a repeated Spawn on
// the retiring generation is a non-retryable ErrDetached that retains
// the census entry, and Stop on the native attempted reservation goes
// through the RPC proof path instead of silently forgetting it.
func TestSpawnRetirementAttemptedAmbiguousRetainsCensus(t *testing.T) {
	t.Run("native-ambiguous", func(t *testing.T) {
		env := srSetup(t, "launchWith")
		e := entryOf(env.h, env.id)
		raw := e.raw
		h := env.h
		h.mu.Lock()
		client := e.clientLocked()
		h.mu.Unlock()
		client.Close()

		_, err := h.Spawn(env.id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}})
		var protocol *core.Error
		if err == nil || !errors.As(err, &protocol) || !protocol.Uncertain {
			t.Fatalf("expected uncertain transport error: %v", err)
		}
		h.mu.Lock()
		retained := h.entries[env.id] == e && e.raw == raw && e.spawnAttempted && !e.pendingSpawn
		h.mu.Unlock()
		srRequirePin(t, env, "after ambiguous Spawn", 0, false, true)
		if !retained {
			t.Fatal("ambiguous Spawn did not retain the attempted reservation")
		}

		lrRetiring(h, env.g, true)
		_, err = h.Spawn(env.id, env.spawnSpec())
		var draining *core.ErrHolderDraining
		if !errors.Is(err, wsholder.ErrDetached) || errors.As(err, &draining) || errors.Is(err, wsholder.ErrStopping) {
			t.Fatalf("repeated retiring Spawn=%v, want non-retryable ErrDetached", err)
		}
		srRequirePin(t, env, "after repeated retiring Spawn", 0, false, true)

		if err := h.Stop(env.id); !errors.Is(err, wsholder.ErrDetached) {
			t.Fatalf("Stop attempted reservation=%v, want ErrDetached", err)
		}
		srRequirePin(t, env, "after Stop on attempted reservation", 0, false, true)
		found := false
		for _, holder := range h.List().Holders {
			found = found || holder.ID == env.id
		}
		if !found {
			t.Fatal("attempted reservation vanished from census")
		}
	})

	t.Run("tenant-synthetic-attempted", func(t *testing.T) {
		env := srSetup(t, "launchShard")
		e := entryOf(env.h, env.id)
		// Synthetic attempted status (an ambiguous outcome cannot be
		// produced on the tenant transport without breaking its
		// shared client): set it under transportMu -> Hub.mu, the
		// same order Spawn records its attempt under.
		e.transportMu.Lock()
		env.h.mu.Lock()
		e.spawnAttempted = true
		env.h.mu.Unlock()
		e.transportMu.Unlock()
		lrRetiring(env.h, env.g, true)

		_, err := env.h.Spawn(env.id, env.spawnSpec())
		var draining *core.ErrHolderDraining
		if !errors.Is(err, wsholder.ErrDetached) || errors.As(err, &draining) || errors.Is(err, wsholder.ErrStopping) {
			t.Fatalf("repeated retiring Spawn=%v, want non-retryable ErrDetached", err)
		}
		// The attempted branch neither consumes nor releases the pin.
		srRequirePin(t, env, "after repeated retiring Spawn", 1, true, true)
	})
}

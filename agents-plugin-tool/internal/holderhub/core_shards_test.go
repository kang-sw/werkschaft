package holderhub

import (
	"context"
	"encoding/json"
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

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var _ wsholder.ShardHost = (*CoreShardHost)(nil)

func TestCoreShardSharingUsesActualIdentityAndPhysicalOwner(t *testing.T) {
	f := newCoreShardFixture(t)
	key := wsholder.ShardKey{Harness: "agy", Slot: "account", Profile: "profile"}
	ids := []string{coreShardLaunch(t, f.h, key), coreShardLaunch(t, f.h, key)}
	launches, _ := f.wire.snapshot()
	actual := launches[0].CandidateInstanceID
	if ids[0] != mappedKind("shard", actual+":1") || ids[1] != mappedKind("shard", actual+":2") || launches[1].CandidateInstanceID == actual {
		t.Fatalf("IDs=%v candidates=%+v", ids, launches)
	}
	if f.factories.Load() != 1 {
		t.Fatalf("factories=%d", f.factories.Load())
	}
	for i, id := range ids {
		f.h.mu.Lock()
		e := f.h.entries[id]
		correct := e != nil && e.generation == f.g && e.raw == fmt.Sprintf("%s:%d", actual, i+1) && e.clientLocked() == f.g.clients[harnessRole]
		f.h.mu.Unlock()
		if !correct {
			t.Fatalf("physical ownership for %s is incorrect", id)
		}
		st, err := f.h.CoreShardHost().Spawn(id, wsholder.SpawnSpec{Argv: []string{"fake-adapter"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
		if err != nil || st.PID != 4321 {
			t.Fatalf("Spawn(%s)=%+v %v", id, st, err)
		}
		if err := f.h.Input(id, []byte("payload"), false); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	processes := append([]*process(nil), f.processes...)
	specs := append([]core.SpawnSpec(nil), f.specs...)
	f.mu.Unlock()
	for i, p := range processes {
		p.input.mu.Lock()
		data := string(p.input.data)
		p.input.mu.Unlock()
		if data != "payload" || specs[i].ChildID != actual+fmt.Sprintf(":%d", i+1) || specs[i].Cwd != f.root {
			t.Fatalf("routed data=%q spec=%+v", data, specs[i])
		}
	}
	inv := coreShardInventory(t, f.c)
	if len(inv.Tenants) != 1 || len(inv.Tenants[0].Children) != 2 || inv.State != "accepting" {
		t.Fatalf("inventory=%+v", inv)
	}
	f.h.mu.Lock()
	generations, buckets := len(f.h.generations), len(f.h.shards)
	f.h.mu.Unlock()
	if generations != 1 || buckets != 0 || f.native.Load() != 0 {
		t.Fatalf("generations=%d standalone buckets=%d native=%d", generations, buckets, f.native.Load())
	}
	if _, err := os.Stat(filepath.Join(f.root, "holders-go", "shards")); !os.IsNotExist(err) {
		t.Fatalf("tenant discovery created: %v", err)
	}
	files, err := os.ReadDir(filepath.Join(f.root, "holders-go"))
	if err != nil {
		t.Fatal(err)
	}
	records := 0
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".json") {
			records++
		}
	}
	if records != 1 {
		t.Fatalf("physical Core discovery records=%d", records)
	}
}

func TestCoreShardSameKeyOverflowAndLifetimeReplacement(t *testing.T) {
	t.Run("live capacity", func(t *testing.T) {
		f := newCoreShardFixture(t)
		key := wsholder.ShardKey{Harness: "codex"}
		counts := map[string]int{}
		for n := 0; n < 64; n++ {
			id := coreShardLaunch(t, f.h, key)
			f.h.mu.Lock()
			raw := f.h.entries[id].raw
			f.h.mu.Unlock()
			counts[strings.SplitN(raw, ":", 2)[0]]++
		}
		if len(counts) != 8 {
			t.Fatalf("tenants=%v", counts)
		}
		for _, n := range counts {
			if n != 8 {
				t.Fatalf("reservations=%v", counts)
			}
		}
		_, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, key)
		coreShardError(t, err, "capacity", false)
		launches, _ := f.wire.snapshot()
		if len(launches) != 65 || f.factories.Load() != 8 {
			t.Fatalf("launches=%d factories=%d", len(launches), f.factories.Load())
		}
	})
	t.Run("lifetime", func(t *testing.T) {
		f := newCoreShardFixture(t)
		key := wsholder.ShardKey{Harness: "agy"}
		var original string
		for n := 1; n <= 64; n++ {
			id := coreShardLaunch(t, f.h, key)
			f.h.mu.Lock()
			raw := f.h.entries[id].raw
			f.h.mu.Unlock()
			if n == 1 {
				original = strings.SplitN(raw, ":", 2)[0]
			}
			if raw != fmt.Sprintf("%s:%d", original, n) {
				t.Fatalf("allocation[%d]=%s", n, raw)
			}
			f.clock.advance(20 * time.Second)
		}
		id := coreShardLaunch(t, f.h, key)
		launches, _ := f.wire.snapshot()
		want := launches[64].CandidateInstanceID + ":1"
		if id != mappedKind("shard", want) || strings.HasPrefix(want, original) {
			t.Fatalf("replacement=%s want=%s", id, want)
		}
	})
}

func coreShardNewBoot(t *testing.T, f *coreShardFixture, boot string) *Hub {
	t.Helper()
	m, err := core.NewManager(core.EnsureOptions{CacheDir: f.root, Executable: core.ExecutableIdentity{Path: os.Args[0], Hash: f.s.Endpoint().BinaryHash}, PrepareLaunch: func(context.Context) (core.ExecutableIdentity, func(), error) {
		return core.ExecutableIdentity{}, nil, errors.New("fixture forbids subprocesses")
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := New(Options{Core: m, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()})})
	h.shardBoot = boot
	t.Cleanup(h.Close)
	return h
}

func TestCoreShardOverlappingBootsAndGenerationReplacement(t *testing.T) {
	f := newCoreShardFixture(t)
	f.h.shardBoot = "aaaabbbbccccdddd"
	key := wsholder.ShardKey{Harness: "agy"}
	first := coreShardLaunch(t, f.h, key)
	other := coreShardNewBoot(t, f, "eeeeffff00001111")
	second := coreShardLaunch(t, other, key)
	if first == second || len(coreShardInventory(t, f.c).Tenants) != 2 {
		t.Fatalf("boot overlap IDs=%s %s", first, second)
	}
	// A replacement physical Core gets a fresh manager. The original Hub keeps
	// its sequence, boot and old generation while selecting the successor.
	successor := newCoreShardFixture(t)
	manager := coreShardNewBoot(t, successor, "9999888877776666").opts.Core
	f.h.scanMu.Lock()
	f.h.opts.Core = manager
	f.h.scanMu.Unlock()
	t.Cleanup(f.h.Close)
	third := coreShardLaunch(t, f.h, key)
	launches, _ := successor.wire.snapshot()
	if launches[0].CandidateInstanceID != "aaaabbbbccccdddd0000000000000002" || third == first {
		t.Fatalf("replacement candidate=%+v ID=%s", launches, third)
	}
	f.h.mu.Lock()
	g := f.h.entries[third].generation
	n := len(f.h.generations)
	f.h.mu.Unlock()
	if g.record.ID != successor.s.Endpoint().ID || n != 2 {
		t.Fatalf("replacement generation=%s count=%d", g.record.ID, n)
	}
}

func TestCoreShardFailureSpendsCandidateAndExhaustion(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	f := newCoreShardFixture(t, func(o *core.Options) {
		o.ShardAdapters = func(string, string, io.Writer) (core.ShardStarter, error) {
			if fail.Load() {
				return nil, errors.New("injected factory failure")
			}
			return newShardFakeStarter(4444), nil
		}
	})
	key := wsholder.ShardKey{Harness: "agy"}
	_, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, key)
	coreShardError(t, err, "adapter", false)
	fail.Store(false)
	coreShardLaunch(t, f.h, key)
	launches, _ := f.wire.snapshot()
	if len(launches) != 2 || launches[0].CandidateInstanceID == launches[1].CandidateInstanceID {
		t.Fatalf("failed candidate reused: %+v", launches)
	}
	if launches[0].CandidateInstanceID[:16] != launches[1].CandidateInstanceID[:16] || !strings.HasSuffix(launches[0].CandidateInstanceID, "0000000000000001") || !strings.HasSuffix(launches[1].CandidateInstanceID, "0000000000000002") {
		t.Fatalf("candidate sequence=%+v", launches)
	}
	f.h.mu.Lock()
	f.h.coreShardSequence = ^uint64(0) - 1
	f.h.mu.Unlock()
	coreShardLaunch(t, f.h, key)
	_, err = f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, key)
	if err == nil || !strings.Contains(err.Error(), "incarnation exhausted") {
		t.Fatalf("exhaustion=%v", err)
	}
	launches, _ = f.wire.snapshot()
	if len(launches) != 3 || !strings.HasSuffix(launches[2].CandidateInstanceID, "ffffffffffffffff") {
		t.Fatalf("overflow reached wire: %+v", launches)
	}
}

func TestCoreShardExactProfileAndCredentialFloors(t *testing.T) {
	f := newCoreShardFixture(t)
	f.h.shardBoot = "aaaabbbbccccdddd"
	keys := []wsholder.ShardKey{{Harness: "agy", Profile: ""}, {Harness: "agy", Profile: "p"}, {Harness: "agy", Slot: "other", Profile: ""}, {Harness: "codex", Profile: ""}}
	ids := make([]string, len(keys))
	for i, key := range keys {
		ids[i] = coreShardLaunch(t, f.h, key)
		if _, err := f.h.Spawn(ids[i], wsholder.SpawnSpec{Argv: []string{"fake"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"}); err != nil {
			t.Fatal(err)
		}
	}
	f.h.CoreShardHost().DrainShardProfile("agy", "", "")
	_, drains := f.wire.snapshot()
	if len(drains) != 1 || drains[0].Profile == nil || *drains[0].Profile != "" || drains[0].CredGen != 0 || drains[0].Slot != "" {
		t.Fatalf("exact profile drain=%+v", drains)
	}
	states := map[string]string{}
	for _, tenant := range coreShardInventory(t, f.c).Tenants {
		states[mappedKind("shard", tenant.TenantID+":1")] = tenant.State
	}
	for i, id := range ids {
		want := "accepting"
		if i == 0 {
			want = "draining"
		}
		if states[id] != want {
			t.Fatalf("tenant[%d]=%s want=%s", i, states[id], want)
		}
	}
	f.h.CoreShardHost().DrainShards("agy", "", 7)
	f.h.CoreShardHost().DrainShards("agy", "", 3)
	coreShardLaunch(t, f.h, keys[1])
	launches, _ := f.wire.snapshot()
	if launches[len(launches)-1].CredGen != 7 {
		t.Fatalf("floor regressed: %+v", launches)
	}
	// Another daemon boot neither inherits this floor nor reuses old tenants.
	other := coreShardNewBoot(t, f, "eeeeffff00001111")
	coreShardLaunch(t, other, keys[1])
	launches, _ = f.wire.snapshot()
	if launches[len(launches)-1].CredGen != 0 {
		t.Fatalf("floor crossed boot: %+v", launches)
	}
	for _, tenant := range coreShardInventory(t, f.c).Tenants {
		if strings.HasPrefix(tenant.TenantID, "eeeeffff00001111") && tenant.Key.CredGen != 0 {
			t.Fatalf("Core floor crossed boot: %+v", tenant)
		}
	}
	successor := newCoreShardFixture(t)
	manager := coreShardNewBoot(t, successor, "9999888877776666").opts.Core
	f.h.scanMu.Lock()
	f.h.opts.Core = manager
	f.h.scanMu.Unlock()
	t.Cleanup(f.h.Close)
	coreShardLaunch(t, f.h, keys[0])
	launches, drains = successor.wire.snapshot()
	if len(drains) != 1 || drains[0].CredGen != 7 || drains[0].DaemonBootNonce != "aaaabbbbccccdddd" || launches[0].CredGen != 7 {
		t.Fatalf("successor floor: drains=%+v launches=%+v", drains, launches)
	}
}

func TestCoreShardBlockedFactoryAllowsSiblingAndDrain(t *testing.T) {
	for _, credential := range []bool{false, true} {
		t.Run(fmt.Sprint(credential), func(t *testing.T) {
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var blocked atomic.Bool
			var f *coreShardFixture
			f = newCoreShardFixture(t, func(o *core.Options) {
				o.ShardAdapters = func(adapter string, _ string, _ io.Writer) (core.ShardStarter, error) {
					if adapter == "agy" && blocked.CompareAndSwap(false, true) {
						close(entered)
						<-release
					}
					return &coreShardStarter{fixture: f}, nil
				}
			})
			var id string
			var err error
			go func() {
				defer close(done)
				id, err = f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy", Profile: "p"})
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "blocked launch joined", done) })
			wstestutil.WaitSignal(t, "factory entered", entered)
			sibling := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "codex"})
			if sibling == "" {
				t.Fatal("sibling not admitted")
			}
			if _, err := f.h.Spawn(sibling, wsholder.SpawnSpec{Argv: []string{"fake"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"}); err != nil {
				t.Fatal(err)
			}
			if err := f.h.Input(sibling, []byte("sibling-progress"), false); err != nil {
				t.Fatal(err)
			}
			if credential {
				f.h.CoreShardHost().DrainShards("agy", "", 9)
			} else {
				f.h.CoreShardHost().DrainShardProfile("agy", "", "p")
			}
			unblock()
			wstestutil.WaitSignal(t, "drained factory returned", done)
			if id != "" {
				t.Fatalf("fenced reservation exposed=%s", id)
			}
			coreShardError(t, err, "draining", false)
			coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy", Profile: "p"})
			launches, _ := f.wire.snapshot()
			if len(launches) != 3 || launches[0].CandidateInstanceID == launches[2].CandidateInstanceID {
				t.Fatalf("retry or reused candidate: %+v", launches)
			}
			if credential && launches[2].CredGen != 9 {
				t.Fatalf("in-flight floor missing: %+v", launches)
			}
		})
	}
}

func TestCoreShardCandidateWindowRetainsOldestUntilCompletion(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newCoreShardFixture(t, func(o *core.Options) {
		o.ShardAdapters = func(string, string, io.Writer) (core.ShardStarter, error) {
			close(entered)
			<-release
			return newShardFakeStarter(4444), nil
		}
	})
	key := wsholder.ShardKey{Harness: "agy"}
	var launchErr error
	go func() { defer close(done); _, launchErr = f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, key) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "oldest launch joined", done) })
	wstestutil.WaitSignal(t, "oldest candidate submitted", entered)
	// Advance later completed candidates at the allocator boundary. Sending
	// 1023 real concurrent RPCs would hit Core's independent connection and
	// tenant caps before reaching this daemon-wide replay window.
	for i := 1; i < coreShardCandidateWindow; i++ {
		f.h.mu.Lock()
		sequence, _, _, err := f.h.beginCoreShardCandidateLocked(key)
		f.h.mu.Unlock()
		if err != nil {
			t.Fatalf("candidate %d: %v", i, err)
		}
		f.h.endCoreShardCandidate(sequence)
	}
	_, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, key)
	coreShardError(t, err, "capacity", false)
	f.h.mu.Lock()
	highwater := f.h.coreShardSequence
	f.h.mu.Unlock()
	launches, _ := f.wire.snapshot()
	if highwater != coreShardCandidateWindow || len(launches) != 1 {
		t.Fatalf("cap consumed sequence or sent RPC: highwater=%d launches=%d", highwater, len(launches))
	}
	unblock()
	wstestutil.WaitSignal(t, "oldest candidate completed", done)
	if launchErr != nil {
		t.Fatal(launchErr)
	}
	coreShardLaunch(t, f.h, key)
	launches, _ = f.wire.snapshot()
	if len(launches) != 2 || launches[1].CandidateInstanceID != fmt.Sprintf("%s%016x", f.h.shardBoot, coreShardCandidateWindow+1) {
		t.Fatalf("window failed to reopen: %+v", launches)
	}
}

func TestCoreShardUncertainOrUnsupportedOutcomeDoesNotRetry(t *testing.T) {
	for _, mode := range []string{"missing", "lost", "unsupported", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			f := newCoreShardFixture(t, func(o *core.Options) {
				if mode == "unsupported" {
					o.ShardAdapters = nil
				}
				if mode == "canceled" {
					o.ShardAdapters = func(string, string, io.Writer) (core.ShardStarter, error) {
						close(entered)
						<-release
						return newShardFakeStarter(5555), nil
					}
				}
			})
			f.wire.mu.Lock()
			f.wire.fault = mode
			f.wire.mu.Unlock()
			var id string
			var err error
			go func() {
				defer close(done)
				id, err = f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{}, wsholder.ShardKey{Harness: "agy"})
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "faulted launch joined", done) })
			if mode == "canceled" {
				wstestutil.WaitSignal(t, "launch submitted before cancellation", entered)
				f.h.cancel()
			}
			wstestutil.WaitSignal(t, "faulted launch returned", done)
			if id != "" {
				t.Fatalf("uncertain child published=%s", id)
			}
			if mode == "unsupported" {
				coreShardError(t, err, "unsupported_feature", false)
			} else {
				coreShardError(t, err, "outcome_unknown", true)
			}
			unblock()
			if mode != "unsupported" {
				wstestutil.Wait(t, "remote reservation confirms mutation", func() (bool, string) {
					v := coreShardInventory(t, f.c)
					return len(v.Tenants) == 1 && len(v.Tenants[0].Children) == 1, fmt.Sprintf("%+v", v)
				})
			}
			launches, _ := f.wire.snapshot()
			want := 1
			if mode == "unsupported" {
				want = 0
			}
			if len(launches) != want || f.native.Load() != 0 {
				t.Fatalf("launch attempts=%d native=%d", len(launches), f.native.Load())
			}
		})
	}
}

func TestCoreShardExpiredReservationNeverReroutesNative(t *testing.T) {
	f := newCoreShardFixture(t)
	id := coreShardLaunch(t, f.h, wsholder.ShardKey{Harness: "agy"})
	f.clock.advance(20 * time.Second)
	_, err := f.h.CoreShardHost().Spawn(id, wsholder.SpawnSpec{Argv: []string{"fake"}, Cwd: f.root, Env: map[string]string{}, Mode: "pipe"})
	if err == nil {
		t.Fatal("expired reservation spawned")
	}
	var e *core.Error
	if !errors.As(err, &e) || e.Code != "result_expired" || !e.Uncertain || e.PreAdmission {
		t.Fatalf("expiry=%v", err)
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != 1 || f.native.Load() != 0 {
		t.Fatalf("expiry retried: launches=%d native=%d", len(launches), f.native.Load())
	}
}

func TestCoreShardLaunchCarriesBoundedSessionAndRing(t *testing.T) {
	f := newCoreShardFixture(t)
	spec := wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"lead","reply_id":"fixture"}`), RingBytes: 2048, RingCeilingBytes: 4096, RingSkip: "skip", RingPulse: "pulse", ExitCopy: "unused-sidecar"}
	if _, err := f.h.CoreShardHost().LaunchShard(spec, wsholder.ShardKey{Harness: "pi-rpc"}); err != nil {
		t.Fatal(err)
	}
	launches, _ := f.wire.snapshot()
	got := launches[0]
	if string(got.Session) != string(spec.Session) || got.RingBytes != spec.RingBytes || got.RingCeilingBytes != spec.RingCeilingBytes || got.RingSkip != spec.RingSkip || got.RingPulse != spec.RingPulse || got.ExitCopy != spec.ExitCopy {
		t.Fatalf("launch metadata=%+v", got)
	}
	_, err := f.h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{Session: make([]byte, 16<<10+1)}, wsholder.ShardKey{Harness: "agy"})
	if err == nil {
		t.Fatal("oversize admitted")
	}
	launches, _ = f.wire.snapshot()
	if len(launches) != 1 {
		t.Fatalf("oversize reached wire: %d", len(launches))
	}
}

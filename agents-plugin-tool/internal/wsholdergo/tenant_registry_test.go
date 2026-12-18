package wsholdergo

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantRegistryReplayWindowAndFailures(t *testing.T) {
	var fail atomic.Bool
	f := newTenantTestFixture(t, func(o *Options) {
		o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) {
			if fail.Load() {
				return nil, errors.New("fixture factory failure")
			}
			return newFakeShardStarter(77), nil
		}
	})
	ctx := testContext(t)
	key := ShardKey{Harness: "agy"}
	first := f.launch(t, 100, key)
	// Concurrent daemon allocations may arrive out of order within the window.
	second := f.launch(t, 99, key)
	if first != tenantTestID(tenantTestBoot, 100)+":1" || second != tenantTestID(tenantTestBoot, 100)+":2" {
		t.Fatalf("sharing=%s %s", first, second)
	}
	for _, n := range []uint64{99, 100} {
		_, err := f.c.ShardLaunch(ctx, tenantTestLaunch(n, key))
		assertWireErrorCode(t, err, "id_conflict", true)
	}
	invalid := tenantTestLaunch(101, key)
	invalid.Session = nil
	_, err := f.c.ShardLaunch(ctx, invalid)
	assertWireErrorCode(t, err, "validation", true)
	_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(101, key))
	assertWireErrorCode(t, err, "id_conflict", true)

	fail.Store(true)
	o := tenantTestLaunch(102, ShardKey{Harness: "codex"})
	_, err = f.c.ShardLaunch(ctx, o)
	assertWireErrorCode(t, err, "adapter", true)
	fail.Store(false)
	_, err = f.c.ShardLaunch(ctx, o)
	assertWireErrorCode(t, err, "id_conflict", true)
	replacement := f.launch(t, 103, ShardKey{Harness: "codex"})
	if tenantTestPrefix(replacement) != tenantTestID(tenantTestBoot, 103) {
		t.Fatalf("factory failure reused identity: %s", replacement)
	}

	// A large forward jump clears stale bitmap slots, but never re-admits old IDs.
	jump := uint64(100 + tenantReplayWindow + 5)
	f.launch(t, jump, key)
	_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(100, key))
	assertWireErrorCode(t, err, "id_conflict", true)
	f.launch(t, jump-tenantReplayWindow+1, key)
	_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(jump-tenantReplayWindow, key))
	assertWireErrorCode(t, err, "id_conflict", true)
	max := ^uint64(0)
	f.launch(t, max, key)
	f.launch(t, max-1, key)
	_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(max, key))
	assertWireErrorCode(t, err, "id_conflict", true)
	// Bitmap bounds and highwater survive tenant deletion and adapter failure.
	f.s.mu.Lock()
	b := f.s.tenantBoots[tenantTestBoot]
	if b.maxSequence != max || len(b.spent) != tenantReplayWindow/64 {
		t.Errorf("registry highwater=%d", b.maxSequence)
	}
	f.s.mu.Unlock()
}

func TestTenantSameKeyOverflowAndIndependentBoots(t *testing.T) {
	f := newTenantTestFixture(t)
	key := ShardKey{Harness: "agy"}
	counts := map[string]int{}
	for n := uint64(1); n <= 64; n++ {
		id := f.launch(t, n, key)
		counts[tenantTestPrefix(id)]++
	}
	if len(counts) != 8 {
		t.Fatalf("same-key tenants=%v", counts)
	}
	for id, n := range counts {
		if n != 8 {
			t.Fatalf("%s reservations=%d", id, n)
		}
	}
	_, err := f.c.ShardLaunch(testContext(t), tenantTestLaunch(65, key))
	assertWireErrorCode(t, err, "capacity", true)
	other := tenantTestLaunch(1, key)
	other.CandidateInstanceID = tenantTestID("eeeeffff00001111", 1)
	id, err := f.c.ShardLaunch(testContext(t), other)
	if err != nil || tenantTestPrefix(id) != other.CandidateInstanceID {
		t.Fatalf("successor boot=%s %v", id, err)
	}
	inv, err := f.c.ShardInventory(testContext(t), ShardInventoryOptions{})
	if err != nil || len(inv.Tenants) != 9 || inv.State != "accepting" {
		t.Fatalf("overlap=%+v %v", inv, err)
	}
}

func TestTenantLifetimeReplacementDoesNotReuseAllocations(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	key := ShardKey{Harness: "agy"}
	original := ""
	// Expire only reservations, using the injected clock. This exercises the
	// real allocation/lifetime accounting without synthetic active children.
	for n := uint64(1); n <= 64; n++ {
		id := f.launch(t, n, key)
		if original == "" {
			original = tenantTestPrefix(id)
		}
		if id != fmt.Sprintf("%s:%d", original, n) {
			t.Fatalf("allocation[%d]=%s", n, id)
		}
		f.clock.Advance(20 * time.Second)
	}
	replacement := f.launch(t, 65, key)
	if replacement != tenantTestID(tenantTestBoot, 65)+":1" {
		t.Fatalf("replacement=%s", replacement)
	}
	_, err := f.c.ShardLaunch(ctx, tenantTestLaunch(1, key))
	assertWireErrorCode(t, err, "id_conflict", true)
	if f.s.State() != "accepting" {
		t.Fatal("tenant lifetime drained Core")
	}
}

func TestTenantDrainFencesBlockedFactory(t *testing.T) {
	for _, positive := range []bool{false, true} {
		t.Run(fmt.Sprintf("credential-floor-%v", positive), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once atomic.Bool
			f := newTenantTestFixture(t, func(o *Options) {
				o.ShardAdapters = func(string, string, io.Writer) (ShardStarter, error) {
					if once.CompareAndSwap(false, true) {
						close(entered)
						<-release
					}
					return newFakeShardStarter(91), nil
				}
			})
			var releaseOnce atomic.Bool
			unblock := func() {
				if releaseOnce.CompareAndSwap(false, true) {
					close(release)
				}
			}
			t.Cleanup(unblock)
			ctx := testContext(t)
			errCh := make(chan error, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, err := f.c.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy", Profile: "p"}))
				errCh <- err
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "blocked launch joined", done) })
			wstestutil.WaitSignal(t, "factory entered outside lifecycle lock", entered)
			drainer := testClient(t, f.s)
			profile := "p"
			o := ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Profile: &profile}
			if positive {
				o.CredGen = 7
			}
			if err := drainer.ShardDrain(ctx, o); err != nil {
				t.Fatal(err)
			}
			unblock()
			wstestutil.WaitSignal(t, "fenced launch returned", done)
			assertWireErrorCode(t, <-errCh, "draining", true)
			inv, err := drainer.ShardInventory(ctx, ShardInventoryOptions{})
			if err != nil || len(inv.Tenants) != 0 {
				t.Fatalf("blocked candidate admitted: %+v %v", inv, err)
			}
			_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy", Profile: "p"}))
			assertWireErrorCode(t, err, "id_conflict", true)
			id := f.launch(t, 2, ShardKey{Harness: "agy", Profile: "p"})
			if !strings.HasPrefix(id, tenantTestID(tenantTestBoot, 2)+":") {
				t.Fatalf("fresh identity=%s", id)
			}
			inv, err = drainer.ShardInventory(ctx, ShardInventoryOptions{})
			if err != nil || len(inv.Tenants) != 1 {
				t.Fatalf("fresh inventory=%+v %v", inv, err)
			}
			want := uint64(0)
			if positive {
				want = 7
			}
			if inv.Tenants[0].Key.CredGen != want {
				t.Fatalf("floor=%d want=%d", inv.Tenants[0].Key.CredGen, want)
			}
		})
	}
}

func TestTenantIdleReplacementNeverReusesCandidate(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	owner := tenantTestOwner(t, f.s, id)
	f.clock.Advance(20 * time.Second)
	f.clock.Advance(DefaultIdleGrace)
	wstestutil.WaitSignal(t, "idle tenant retired", owner.Done())
	replacement := f.launch(t, 2, ShardKey{Harness: "agy"})
	if replacement != tenantTestID(tenantTestBoot, 2)+":1" {
		t.Fatalf("idle replacement=%s", replacement)
	}
	_, err := f.c.ShardLaunch(testContext(t), tenantTestLaunch(1, ShardKey{Harness: "agy"}))
	assertWireErrorCode(t, err, "id_conflict", true)
}

func TestTenantDrainReplacementPreservesActiveIdentity(t *testing.T) {
	f := newTenantTestFixture(t)
	ctx := testContext(t)
	key := ShardKey{Harness: "agy"}
	first := f.launch(t, 1, key)
	tenantTestSpawn(t, f.c, first)
	if err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy"}); err != nil {
		t.Fatal(err)
	}
	second := f.launch(t, 2, key)
	tenantTestSpawn(t, f.c, second)
	if first != tenantTestID(tenantTestBoot, 1)+":1" || second != tenantTestID(tenantTestBoot, 2)+":1" {
		t.Fatalf("replacement aliased: %s %s", first, second)
	}
	for _, id := range []string{first, second} {
		status, err := f.c.Status(ctx, id)
		if err != nil || status.State != "running" {
			t.Fatalf("replacement lost owner of %s: %+v %v", id, status, err)
		}
	}
	_, err := f.c.ShardLaunch(ctx, tenantTestLaunch(1, key))
	assertWireErrorCode(t, err, "id_conflict", true)
}

func TestTenantRegistryBootAndFloorBounds(t *testing.T) {
	t.Run("boots", func(t *testing.T) {
		f := newTenantTestFixture(t)
		ctx := testContext(t)
		for n := 1; n <= maxTenantBoots; n++ {
			err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: fmt.Sprintf("%016x", n), Harness: "agy", CredGen: 1})
			if err != nil {
				t.Fatal(err)
			}
		}
		err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", CredGen: 1})
		assertWireErrorCode(t, err, "capacity", true)
		_, err = f.c.ShardLaunch(ctx, tenantTestLaunch(1, ShardKey{Harness: "agy"}))
		assertWireErrorCode(t, err, "capacity", true)
		f.s.mu.Lock()
		n := len(f.s.tenantBoots)
		f.s.mu.Unlock()
		if n != maxTenantBoots {
			t.Fatalf("boot metadata=%d", n)
		}
	})
	t.Run("floors", func(t *testing.T) {
		f := newTenantTestFixture(t)
		ctx := testContext(t)
		for n := 0; n < maxTenantFloors; n++ {
			err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Slot: fmt.Sprintf("slot-%d", n), CredGen: 2})
			if err != nil {
				t.Fatal(err)
			}
		}
		err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Slot: "overflow", CredGen: 1})
		assertWireErrorCode(t, err, "capacity", true)
		for _, gen := range []uint64{7, 3} {
			if err := f.c.ShardDrain(ctx, ShardDrainOptions{DaemonBootNonce: tenantTestBoot, Harness: "agy", Slot: "slot-0", CredGen: gen}); err != nil {
				t.Fatal(err)
			}
		}
		id := f.launch(t, 1, ShardKey{Harness: "agy", Slot: "slot-0"})
		f.s.mu.Lock()
		key := f.s.tenants[tenantTestPrefix(id)].key
		n := len(f.s.tenantBoots[tenantTestBoot].floors)
		f.s.mu.Unlock()
		if key.CredGen != 7 || n != maxTenantFloors {
			t.Fatalf("floor=%d count=%d", key.CredGen, n)
		}
	})
}

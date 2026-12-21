package wsagent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// Regression coverage for the Launch-to-Spawn reservation handoff
// (ticket 261222-bug-holderhub-spawn-retiring-generation-errstopping-gap,
// verification item 4): a definite pre-admission draining refusal must bind
// the process to a fresh reservation on the shard and the non-shard paths
// alike, while shutdown fences, cancellation, unknown holders, expiry on
// the non-shard path, and ambiguous wire outcomes stay single-attempt.
//
// Every start below is the synchronous holderChild.start, so no test waits
// on scheduler timing: attempt counts, launch IDs, bindings, and Stop calls
// are all settled by the time start returns. The existing shutdown test
// (TestAgyShardAdmissionShutdownBeforeRetry) is intentionally untouched.

type holderSpawnAdmissionHost struct {
	*admissionShardHost
	lock            sync.Mutex
	launchWithErr   func(call int) error
	launchWithCalls int
	launchWithIDs   []string
	stopIDs         []string
}

var (
	_ HolderHost         = (*holderSpawnAdmissionHost)(nil)
	_ wsholder.ShardHost = (*holderSpawnAdmissionHost)(nil)
)

func newHolderSpawnAdmissionHost(t *testing.T) (*holderSpawnAdmissionHost, *shardFakeHolders) {
	t.Helper()
	base := newShardFakeHolders(t)
	inner := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
	return &holderSpawnAdmissionHost{admissionShardHost: inner}, base
}

func (h *holderSpawnAdmissionHost) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	h.lock.Lock()
	h.launchWithCalls++
	call := h.launchWithCalls
	fn := h.launchWithErr
	h.lock.Unlock()
	if fn != nil {
		if err := fn(call); err != nil {
			return "", err
		}
	}
	id, err := h.admissionShardHost.LaunchWith(spec)
	if err == nil {
		h.lock.Lock()
		h.launchWithIDs = append(h.launchWithIDs, id)
		h.lock.Unlock()
	}
	return id, err
}

func (h *holderSpawnAdmissionHost) Stop(id string) error {
	h.lock.Lock()
	h.stopIDs = append(h.stopIDs, id)
	h.lock.Unlock()
	return h.admissionShardHost.Stop(id)
}

func (h *holderSpawnAdmissionHost) spawnAttempts() int {
	h.admissionShardHost.mu.Lock()
	defer h.admissionShardHost.mu.Unlock()
	return h.admissionShardHost.attempts
}

func (h *holderSpawnAdmissionHost) stopCallIDs() []string {
	h.lock.Lock()
	defer h.lock.Unlock()
	return slices.Clone(h.stopIDs)
}

func (h *holderSpawnAdmissionHost) launchWithCallCount() int {
	h.lock.Lock()
	defer h.lock.Unlock()
	return h.launchWithCalls
}

func (h *holderSpawnAdmissionHost) launchWithLaunchIDs() []string {
	h.lock.Lock()
	defer h.lock.Unlock()
	return slices.Clone(h.launchWithIDs)
}

func holderSpawnAdmissionChild(host HolderHost, shard bool, slot string) (*holderChild, *holderTable) {
	table := &holderTable{}
	child := &holderChild{host: host, table: table}
	if shard {
		key := wsholder.ShardKey{Harness: BackendAgy, Slot: slot}
		child.shardKey = &key
	}
	return child, table
}

func holderSpawnAdmissionLaunchIDs(base *shardFakeHolders, shard bool, host *holderSpawnAdmissionHost) []string {
	if !shard {
		return host.launchWithLaunchIDs()
	}
	launches := base.launches()
	ids := make([]string, len(launches))
	for i, l := range launches {
		ids[i] = l.holderID
	}
	return ids
}

func holderSpawnAdmissionAssertDistinct(t *testing.T, ids []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Fatalf("launch ids = %v, want distinct non-empty reservations", ids)
		}
		seen[id] = true
	}
}

func holderSpawnAdmissionAssertNoBindings(t *testing.T, table *holderTable) {
	t.Helper()
	table.mu.Lock()
	defer table.mu.Unlock()
	if len(table.procs) != 0 {
		t.Fatalf("start retained bindings %v, want none", table.procs)
	}
}

func holderSpawnAdmissionAssertBinding(t *testing.T, table *holderTable, child *holderChild, present string, absent []string) {
	t.Helper()
	table.mu.Lock()
	defer table.mu.Unlock()
	if got := table.procs[present]; got != child {
		t.Fatalf("binding for live holder %q = %p, want child %p (bindings=%v)", present, got, child, table.procs)
	}
	if len(table.procs) != 1 {
		t.Fatalf("bindings = %v, want only %q", table.procs, present)
	}
	for _, id := range absent {
		if table.procs[id] != nil {
			t.Fatalf("rejected reservation %q retained binding %p", id, table.procs[id])
		}
	}
}

func holderSpawnAdmissionPaths() []struct {
	name  string
	shard bool
	slot  string
} {
	return []struct {
		name  string
		shard bool
		slot  string
	}{
		{"shard", true, "holder-spawn-admission-shard"},
		{"nonshard", false, "holder-spawn-admission-nonshard"},
	}
}

// TestHolderSpawnAdmissionTypedDrainingFreshRetry: first Spawn returns the
// typed ErrHolderDraining for the reserved ID (the live-hub retiring
// generation split); start must Stop that reservation exactly once, launch
// a fresh reservation, and bind only the fresh ID.
func TestHolderSpawnAdmissionTypedDrainingFreshRetry(t *testing.T) {
	t.Parallel()
	for _, path := range holderSpawnAdmissionPaths() {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			var firstID string
			host.onSpawn = func(id string, n int) error {
				if n == 1 {
					firstID = id
					return &wsholdergo.ErrHolderDraining{HolderID: id}
				}
				return nil
			}
			child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
			if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
				t.Fatalf("start: %v", err)
			}
			defer func() { _ = host.Stop(child.id) }()

			ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
			if host.spawnAttempts() != 2 || len(ids) != 2 {
				t.Fatalf("attempts=%d launches=%v, want 2 attempts over 2 fresh reservations", host.spawnAttempts(), ids)
			}
			holderSpawnAdmissionAssertDistinct(t, ids)
			if ids[0] != firstID {
				t.Fatalf("first launch %q != drained reservation %q", ids[0], firstID)
			}
			if child.id != ids[1] || child.pid == 0 {
				t.Fatalf("child id=%q pid=%d, want fresh reservation %q spawned", child.id, child.pid, ids[1])
			}
			if path.shard {
				launches := base.launches()
				if launches[0].key != launches[1].key {
					t.Fatalf("retry changed shard key: %+v -> %+v", launches[0].key, launches[1].key)
				}
				if got := base.opCount("launch "); got != 0 {
					t.Fatalf("shard retry fell back to one-shot launch: ops=%v", base.opList())
				}
			} else if got := base.opCount("launch-shard "); got != 0 {
				t.Fatalf("non-shard start used shard launch: ops=%v", base.opList())
			}
			holderSpawnAdmissionAssertBinding(t, table, child, ids[1], []string{ids[0]})
			if got := host.stopCallIDs(); !slices.Equal(got, []string{ids[0]}) {
				t.Fatalf("Stop calls = %v, want only drained reservation [%q]", got, ids[0])
			}
			if got := base.opCount("stop " + ids[0]); got != 1 {
				t.Fatalf("drained reservation stop count=%d ops=%v", got, base.opList())
			}
			if got := base.opCount("stop " + ids[1]); got != 0 {
				t.Fatalf("fresh reservation stopped %d times ops=%v", got, base.opList())
			}
		})
	}
}

// TestHolderSpawnAdmissionWireDrainingAndShardExpiryRetry: the wire
// pre-admission draining form retries on the non-shard path too, and the
// authoritative result_expired form keeps its shard-only replacement.
func TestHolderSpawnAdmissionWireDrainingAndShardExpiryRetry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		shard  bool
		slot   string
		refuse func(id string) error
	}{
		{"nonshard_wire_draining", false, "holder-spawn-admission-wire", func(string) error {
			return &wsholdergo.Error{Code: "draining", PreAdmission: true}
		}},
		{"shard_result_expired", true, "holder-spawn-admission-expiry", func(id string) error {
			return &wsholdergo.Error{Code: "result_expired", Message: "reservation expired", Uncertain: true, ChildID: id}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			host.onSpawn = func(id string, n int) error {
				if n == 1 {
					return tc.refuse(id)
				}
				return nil
			}
			child, table := holderSpawnAdmissionChild(host, tc.shard, tc.slot)
			if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
				t.Fatalf("start: %v", err)
			}
			defer func() { _ = host.Stop(child.id) }()

			ids := holderSpawnAdmissionLaunchIDs(base, tc.shard, host)
			if host.spawnAttempts() != 2 || len(ids) != 2 {
				t.Fatalf("attempts=%d launches=%v, want 2", host.spawnAttempts(), ids)
			}
			holderSpawnAdmissionAssertDistinct(t, ids)
			if child.id != ids[1] {
				t.Fatalf("child id=%q, want fresh %q", child.id, ids[1])
			}
			holderSpawnAdmissionAssertBinding(t, table, child, ids[1], []string{ids[0]})
			if got := host.stopCallIDs(); !slices.Equal(got, []string{ids[0]}) {
				t.Fatalf("Stop calls = %v, want [%q]", got, ids[0])
			}
		})
	}
}

// TestHolderSpawnAdmissionBoundedTypedDraining: a persistent typed
// draining refusal stops at maxAttempts on both paths, stopping every
// reservation exactly once and retaining no binding.
func TestHolderSpawnAdmissionBoundedTypedDraining(t *testing.T) {
	t.Parallel()
	for _, path := range holderSpawnAdmissionPaths() {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			var refusals []*wsholdergo.ErrHolderDraining
			host.onSpawn = func(id string, n int) error {
				err := &wsholdergo.ErrHolderDraining{HolderID: id}
				refusals = append(refusals, err)
				return err
			}
			child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if err == nil {
				t.Fatal("start succeeded, want bounded draining refusal")
			}
			var drained *wsholdergo.ErrHolderDraining
			if !errors.As(err, &drained) {
				t.Fatalf("start=%v, want typed ErrHolderDraining", err)
			}
			ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
			if host.spawnAttempts() != 3 || len(ids) != 3 {
				t.Fatalf("attempts=%d launches=%v, want bounded 3", host.spawnAttempts(), ids)
			}
			holderSpawnAdmissionAssertDistinct(t, ids)
			if drained.HolderID != ids[2] || !errors.Is(err, refusals[2]) {
				t.Fatalf("final refusal holder=%q err=%v, want last reservation %q", drained.HolderID, err, ids[2])
			}
			if got := host.stopCallIDs(); !slices.Equal(got, ids) {
				t.Fatalf("Stop calls = %v, want each reservation once %v", got, ids)
			}
			for _, id := range ids {
				if got := base.opCount("stop " + id); got != 1 {
					t.Fatalf("reservation %q stop count=%d ops=%v", id, got, base.opList())
				}
			}
			holderSpawnAdmissionAssertNoBindings(t, table)
		})
	}
}

// TestHolderSpawnAdmissionNonShardLaunchDraining: a draining refusal from
// LaunchWith itself (no reservation was published, so Spawn is never
// entered and nothing is Stopped) retries boundedly on the non-shard path;
// launch-level shutdown/cancellation/unknown fences stay single-attempt.
func TestHolderSpawnAdmissionNonShardLaunchDraining(t *testing.T) {
	t.Parallel()

	t.Run("retry_then_success", func(t *testing.T) {
		t.Parallel()
		host, base := newHolderSpawnAdmissionHost(t)
		host.onSpawn = func(string, int) error { return nil }
		host.launchWithErr = func(call int) error {
			if call == 1 {
				return &wsholdergo.ErrHolderDraining{HolderID: "launch-draining"}
			}
			return nil
		}
		child, table := holderSpawnAdmissionChild(host, false, "holder-spawn-admission-launch")
		if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
			t.Fatalf("start: %v", err)
		}
		defer func() { _ = host.Stop(child.id) }()

		ids := host.launchWithLaunchIDs()
		if host.launchWithCallCount() != 2 || host.spawnAttempts() != 1 || len(ids) != 1 {
			t.Fatalf("launch calls=%d spawn attempts=%d launches=%v, want 2/1/1", host.launchWithCallCount(), host.spawnAttempts(), ids)
		}
		if child.id != ids[0] {
			t.Fatalf("child id=%q, want launched %q", child.id, ids[0])
		}
		if got := host.stopCallIDs(); len(got) != 0 {
			t.Fatalf("Stop calls = %v, want none before success", got)
		}
		if got := base.opCount("launch-shard "); got != 0 {
			t.Fatalf("non-shard start used shard launch: ops=%v", base.opList())
		}
		holderSpawnAdmissionAssertBinding(t, table, child, ids[0], nil)
	})

	t.Run("bounded", func(t *testing.T) {
		t.Parallel()
		host, _ := newHolderSpawnAdmissionHost(t)
		host.launchWithErr = func(int) error {
			return &wsholdergo.ErrHolderDraining{HolderID: "launch-draining"}
		}
		child, table := holderSpawnAdmissionChild(host, false, "holder-spawn-admission-launch-bound")
		err := child.start(&streamProcess{}, exec.Command("agy-test"))
		var drained *wsholdergo.ErrHolderDraining
		if !errors.As(err, &drained) {
			t.Fatalf("start=%v, want typed ErrHolderDraining", err)
		}
		if host.launchWithCallCount() != 3 || host.spawnAttempts() != 0 {
			t.Fatalf("launch calls=%d spawn attempts=%d, want bounded 3/0", host.launchWithCallCount(), host.spawnAttempts())
		}
		if got := host.stopCallIDs(); len(got) != 0 {
			t.Fatalf("Stop calls = %v, want none (no reservation published)", got)
		}
		holderSpawnAdmissionAssertNoBindings(t, table)
	})

	for _, tc := range []struct {
		name string
		err  func() error
	}{
		{"launch_stopping", func() error { return wsholder.ErrStopping }},
		{"launch_unknown", func() error { return wsholder.ErrUnknownHolder }},
		{"launch_runner_stopping", func() error { return errRunnerStopping }},
		{"launch_canceled_join", func() error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: "launch-draining"}, context.Canceled)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host, _ := newHolderSpawnAdmissionHost(t)
			want := tc.err()
			host.launchWithErr = func(int) error { return want }
			child, table := holderSpawnAdmissionChild(host, false, "holder-spawn-admission-launch-fence")
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, want) {
				t.Fatalf("start=%v, want %v", err, want)
			}
			if host.launchWithCallCount() != 1 || host.spawnAttempts() != 0 {
				t.Fatalf("launch calls=%d spawn attempts=%d, want single 1/0", host.launchWithCallCount(), host.spawnAttempts())
			}
			if got := host.stopCallIDs(); len(got) != 0 {
				t.Fatalf("Stop calls = %v, want none", got)
			}
			holderSpawnAdmissionAssertNoBindings(t, table)
		})
	}
}

// TestHolderSpawnAdmissionTerminalSpawnErrors: every non-definite-draining
// Spawn outcome — shutdown fences, unknown holder, non-shard
// result_expired, and ambiguous wire outcomes — is single-attempt with the
// failed reservation Stopped once and no binding retained, on both paths.
func TestHolderSpawnAdmissionTerminalSpawnErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  func(id string) error
	}{
		{"draining_joined_unknown", func(id string) error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: id}, wsholder.ErrUnknownHolder)
		}},
		{"unknown_holder", func(string) error { return wsholder.ErrUnknownHolder }},
		{"draining_joined_stopping", func(id string) error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: id}, wsholder.ErrStopping)
		}},
		{"draining_joined_runner_stopping", func(id string) error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: id}, errRunnerStopping)
		}},
		{"runner_stopping", func(string) error { return errRunnerStopping }},
		{"draining_joined_canceled", func(id string) error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: id}, context.Canceled)
		}},
		{"draining_joined_deadline", func(id string) error {
			return errors.Join(&wsholdergo.ErrHolderDraining{HolderID: id}, context.DeadlineExceeded)
		}},
		{"result_expired_pre_admission", func(id string) error {
			return &wsholdergo.Error{Code: "result_expired", PreAdmission: true, ChildID: id}
		}},
		{"outcome_unknown", func(id string) error {
			return &wsholdergo.Error{Code: "outcome_unknown", Message: "reply lost", Uncertain: true, ChildID: id}
		}},
		{"disconnected", func(id string) error {
			return &wsholdergo.Error{Code: "disconnected", Message: "connection closed", Uncertain: true, ChildID: id}
		}},
		{"draining_uncertain", func(string) error {
			return &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true}
		}},
		{"draining_not_pre_admission", func(string) error {
			return &wsholdergo.Error{Code: "draining"}
		}},
		{"busy_pre_admission", func(string) error {
			return &wsholdergo.Error{Code: "busy", PreAdmission: true}
		}},
		{"ordinary", func(string) error { return errors.New("spawn failed") }},
	}
	for _, path := range holderSpawnAdmissionPaths() {
		for _, tc := range cases {
			t.Run(path.name+"_"+tc.name, func(t *testing.T) {
				t.Parallel()
				host, base := newHolderSpawnAdmissionHost(t)
				var spawnedErr error
				var spawnedID string
				host.onSpawn = func(id string, n int) error {
					spawnedID = id
					spawnedErr = tc.err(id)
					return spawnedErr
				}
				child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
				err := child.start(&streamProcess{}, exec.Command("agy-test"))
				if !errors.Is(err, spawnedErr) {
					t.Fatalf("start=%v, want wrapped spawn error %v", err, spawnedErr)
				}
				ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
				if host.spawnAttempts() != 1 || len(ids) != 1 || ids[0] != spawnedID {
					t.Fatalf("attempts=%d launches=%v spawned=%q, want single attempt", host.spawnAttempts(), ids, spawnedID)
				}
				if got := host.stopCallIDs(); !slices.Equal(got, []string{spawnedID}) {
					t.Fatalf("Stop calls = %v, want [%q]", got, spawnedID)
				}
				if got := base.opCount("stop " + spawnedID); got != 1 {
					t.Fatalf("failed reservation stop count=%d ops=%v", got, base.opList())
				}
				holderSpawnAdmissionAssertNoBindings(t, table)
			})
		}
	}

	// Decision (6469): result_expired replacement is shard-only. The same
	// authoritative expiry that retries a shard start (above) must be
	// single-attempt on the non-shard path added for this ticket.
	t.Run("nonshard_result_expired_single_attempt", func(t *testing.T) {
		t.Parallel()
		host, base := newHolderSpawnAdmissionHost(t)
		var spawnedErr error
		var spawnedID string
		host.onSpawn = func(id string, n int) error {
			spawnedID = id
			spawnedErr = &wsholdergo.Error{Code: "result_expired", Message: "reservation expired", Uncertain: true, ChildID: id}
			return spawnedErr
		}
		child, table := holderSpawnAdmissionChild(host, false, "holder-spawn-admission-expiry-nonshard")
		err := child.start(&streamProcess{}, exec.Command("agy-test"))
		if !errors.Is(err, spawnedErr) {
			t.Fatalf("start=%v, want %v", err, spawnedErr)
		}
		ids := holderSpawnAdmissionLaunchIDs(base, false, host)
		if host.spawnAttempts() != 1 || len(ids) != 1 || ids[0] != spawnedID {
			t.Fatalf("attempts=%d launches=%v, want single non-shard attempt", host.spawnAttempts(), ids)
		}
		if got := host.stopCallIDs(); !slices.Equal(got, []string{spawnedID}) {
			t.Fatalf("Stop calls = %v, want [%q]", got, spawnedID)
		}
		holderSpawnAdmissionAssertNoBindings(t, table)
	})
}

// TestHolderSpawnAdmissionFencesBeforeRetry: shutdown or cancellation that
// begins during a definite draining refusal fences the next reservation —
// no second Launch on either path. The non-shard variant mirrors
// production, where shardStartErr is the start context's Err.
func TestHolderSpawnAdmissionFencesBeforeRetry(t *testing.T) {
	t.Parallel()
	for _, path := range holderSpawnAdmissionPaths() {
		t.Run(path.name+"_runner_stopping_fence", func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			stopping := false
			host.onSpawn = func(id string, n int) error {
				stopping = true
				return &wsholdergo.ErrHolderDraining{HolderID: id}
			}
			child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
			child.shardStartErr = func() error {
				if stopping {
					return errRunnerStopping
				}
				return nil
			}
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, errRunnerStopping) {
				t.Fatalf("start=%v, want errRunnerStopping fence", err)
			}
			ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
			if host.spawnAttempts() != 1 || len(ids) != 1 {
				t.Fatalf("attempts=%d launches=%v, want fenced single attempt", host.spawnAttempts(), ids)
			}
			if got := host.stopCallIDs(); !slices.Equal(got, ids) {
				t.Fatalf("Stop calls = %v, want drained reservation %v", got, ids)
			}
			holderSpawnAdmissionAssertNoBindings(t, table)
		})

		t.Run(path.name+"_context_canceled_fence", func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			ctx, cancel := context.WithCancel(context.Background())
			host.onSpawn = func(id string, n int) error {
				cancel()
				return &wsholdergo.ErrHolderDraining{HolderID: id}
			}
			child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
			child.shardStartErr = ctx.Err
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("start=%v, want context.Canceled fence", err)
			}
			ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
			if host.spawnAttempts() != 1 || len(ids) != 1 {
				t.Fatalf("attempts=%d launches=%v, want fenced single attempt", host.spawnAttempts(), ids)
			}
			if got := host.stopCallIDs(); !slices.Equal(got, ids) {
				t.Fatalf("Stop calls = %v, want drained reservation %v", got, ids)
			}
			holderSpawnAdmissionAssertNoBindings(t, table)
		})
	}
}

// TestHolderSpawnAdmissionShutdownStopJoin: when the draining refusal is
// joined with the Stop cleanup's genuine ErrStopping, the joined error
// keeps both facts and the start terminates in one attempt (decision
// 6466: the Stop-join guard stays). A retiring-only live hub never
// produces that Stop error, so the retry above is unaffected.
func TestHolderSpawnAdmissionShutdownStopJoin(t *testing.T) {
	t.Parallel()
	for _, path := range holderSpawnAdmissionPaths() {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()
			host, base := newHolderSpawnAdmissionHost(t)
			base.stopErr = wsholder.ErrStopping
			var firstID string
			host.onSpawn = func(id string, n int) error {
				firstID = id
				return &wsholdergo.ErrHolderDraining{HolderID: id}
			}
			child, table := holderSpawnAdmissionChild(host, path.shard, path.slot)
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("start=%v, want joined ErrStopping from Stop cleanup", err)
			}
			var drained *wsholdergo.ErrHolderDraining
			if !errors.As(err, &drained) || drained.HolderID != firstID {
				t.Fatalf("start=%v, want typed draining for %q joined with ErrStopping", err, firstID)
			}
			ids := holderSpawnAdmissionLaunchIDs(base, path.shard, host)
			if host.spawnAttempts() != 1 || len(ids) != 1 || ids[0] != firstID {
				t.Fatalf("attempts=%d launches=%v, want single attempt", host.spawnAttempts(), ids)
			}
			if got := host.stopCallIDs(); !slices.Equal(got, []string{firstID}) {
				t.Fatalf("Stop calls = %v, want [%q]", got, firstID)
			}
			if got := base.opCount("stop " + firstID); got != 1 {
				t.Fatalf("stop op count=%d ops=%v", got, base.opList())
			}
			holderSpawnAdmissionAssertNoBindings(t, table)
			// The ErrStopping Stop left the fake holder live; end its
			// stream now that assertions are done.
			base.stopErr = nil
			_ = host.Stop(firstID)
		})
	}
}

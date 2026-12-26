package wsagent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

type launchErrHost struct {
	*admissionShardHost
	launchErr func(call int) error
	calls     int
}

func (h *launchErrHost) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	h.calls++
	if err := h.launchErr(h.calls); err != nil {
		return "", err
	}
	return h.admissionShardHost.LaunchWith(spec)
}

func holderSpawnSetup(t *testing.T, shard bool, refuse func(string, int) error) (*launchErrHost, *shardFakeHolders, *holderChild, *holderTable, *[]string) {
	t.Helper()
	base := newShardFakeHolders(t)
	host := &launchErrHost{admissionShardHost: &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}, launchErr: func(int) error { return nil }}
	spawned := &[]string{}
	host.onSpawn = func(id string, n int) error {
		*spawned = append(*spawned, id)
		if refuse != nil {
			return refuse(id, n)
		}
		return nil
	}
	table := &holderTable{}
	child := &holderChild{host: host, table: table}
	if shard {
		key := wsholder.ShardKey{Harness: BackendAgy, Slot: "holder-spawn-admission"}
		child.shardKey = &key
	}
	return host, base, child, table, spawned
}

func holderSpawnLaunchIDs(base *shardFakeHolders, shard bool) []string {
	if shard {
		ids := []string{}
		for _, l := range base.launches() {
			ids = append(ids, l.holderID)
		}
		return ids
	}
	var ids []string
	for _, op := range base.opList() {
		if id, ok := strings.CutPrefix(op, "launch "); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// holderSpawnAssertRefused checks want distinct refused reservations, each stopped once with no binding kept.
func holderSpawnAssertRefused(t *testing.T, base *shardFakeHolders, table *holderTable, shard bool, spawned []string, want int) []string {
	t.Helper()
	ids := holderSpawnLaunchIDs(base, shard)
	if len(ids) != want || !slices.Equal(spawned, ids) {
		t.Fatalf("spawned=%v launches=%v, want %d attempts", spawned, ids, want)
	}
	for i, id := range ids {
		if id == "" || slices.Contains(ids[:i], id) {
			t.Fatalf("launch ids = %v, want distinct non-empty", ids)
		}
		if n := base.opCount("stop " + id); n != 1 {
			t.Fatalf("reservation %q stops=%d, want 1 (ops=%v)", id, n, base.opList())
		}
	}
	if n := len(table.procs); n != 0 {
		t.Fatalf("bindings=%d, want none", n)
	}
	return ids
}

var holderSpawnPaths = []struct {
	name  string
	shard bool
}{{"shard", true}, {"nonshard", false}}

func holderSpawnTypedDraining(id string) error {
	return &wsholdergo.ErrHolderDraining{HolderID: id}
}

func holderSpawnAlwaysDraining(id string, _ int) error { return holderSpawnTypedDraining(id) }

func TestHolderSpawnAdmissionDrainingFreshRetry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		refuse func(string) error
	}{
		{"typed", holderSpawnTypedDraining},
		{"wire", func(id string) error { return &wsholdergo.Error{Code: "draining", PreAdmission: true, ChildID: id} }},
	} {
		for _, path := range holderSpawnPaths {
			t.Run(path.name+"_"+tc.name, func(t *testing.T) {
				host, base, child, table, spawned := holderSpawnSetup(t, path.shard, func(id string, n int) error {
					if n == 1 {
						return tc.refuse(id)
					}
					return nil
				})
				if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
					t.Fatalf("start: %v", err)
				}
				defer func() { _ = host.Stop(child.id) }()
				ids := holderSpawnLaunchIDs(base, path.shard)
				if len(ids) != 2 || !slices.Equal(*spawned, ids) || ids[0] == ids[1] || child.id != ids[1] || len(table.procs) != 1 || table.procs[ids[1]] != child {
					t.Fatalf("spawned=%v launches=%v child=%q bindings=%v, want 2 distinct reservations with only the fresh bound", *spawned, ids, child.id, table.procs)
				}
				if base.opCount("stop "+ids[0]) != 1 || base.opCount("stop "+ids[1]) != 0 {
					t.Fatalf("ops=%v, want only first reservation stopped once", base.opList())
				}
			})
		}
	}
}

func TestHolderSpawnAdmissionDrainingBoundedAndFences(t *testing.T) {
	t.Parallel()
	for _, path := range holderSpawnPaths {
		t.Run(path.name+"_bounded", func(t *testing.T) {
			_, base, child, table, spawned := holderSpawnSetup(t, path.shard, holderSpawnAlwaysDraining)
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			ids := holderSpawnAssertRefused(t, base, table, path.shard, *spawned, 3)
			var drained *wsholdergo.ErrHolderDraining
			if !errors.As(err, &drained) || drained.HolderID != ids[2] {
				t.Fatalf("start=%v, want typed draining for last reservation %q", err, ids[2])
			}
		})
		for _, stop := range []struct {
			name string
			err  error
		}{{"stopping", wsholder.ErrStopping}, {"exit_ack_pending", wsholder.ErrExitAckPending}} {
			t.Run(path.name+"_stop_"+stop.name+"_join", func(t *testing.T) {
				_, base, child, table, spawned := holderSpawnSetup(t, path.shard, holderSpawnAlwaysDraining)
				base.stopErr = stop.err
				err := child.start(&streamProcess{}, exec.Command("agy-test"))
				ids := holderSpawnAssertRefused(t, base, table, path.shard, *spawned, 1)
				var drained *wsholdergo.ErrHolderDraining
				if !errors.Is(err, stop.err) || !errors.As(err, &drained) || drained.HolderID != ids[0] {
					t.Fatalf("start=%v, want draining joined with %v", err, stop.err)
				}
				base.stopErr = nil
				_ = base.Stop(ids[0])
			})
		}
		t.Run(path.name+"_canceled_between_attempts", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, base, child, table, spawned := holderSpawnSetup(t, path.shard, func(id string, _ int) error {
				cancel()
				return holderSpawnTypedDraining(id)
			})
			child.shardStartErr = ctx.Err
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("start=%v, want context.Canceled fence", err)
			}
			holderSpawnAssertRefused(t, base, table, path.shard, *spawned, 1)
		})
	}
}

func TestHolderSpawnAdmissionNonShardTerminal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		refuse func(string) error
	}{
		{"plain_stopping", func(string) error { return wsholder.ErrStopping }},
		{"plain_exit_ack_pending", func(string) error { return wsholder.ErrExitAckPending }},
		{"joined_exit_ack_pending_draining", func(id string) error {
			return errors.Join(holderSpawnTypedDraining(id), wsholder.ErrExitAckPending)
		}},
		{"plain_canceled", func(string) error { return context.Canceled }},
		{"joined_unknown_draining", func(id string) error { return errors.Join(holderSpawnTypedDraining(id), wsholder.ErrUnknownHolder) }},
		{"runner_stopping", func(string) error { return errRunnerStopping }},
		{"uncertain_draining", func(id string) error {
			return &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true, ChildID: id}
		}},
		{"outcome_unknown", func(id string) error { return &wsholdergo.Error{Code: "outcome_unknown", Uncertain: true, ChildID: id} }},
		{"post_admit_draining", func(id string) error { return &wsholdergo.Error{Code: "draining", ChildID: id} }},
		{"result_expired", func(id string) error { return &wsholdergo.Error{Code: "result_expired", Uncertain: true, ChildID: id} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refused error
			_, base, child, table, spawned := holderSpawnSetup(t, false, func(id string, _ int) error {
				refused = tc.refuse(id)
				return refused
			})
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, refused) {
				t.Fatalf("start=%v, want %v", err, refused)
			}
			holderSpawnAssertRefused(t, base, table, false, *spawned, 1)
		})
	}
}

func TestHolderSpawnAdmissionLaunchDraining(t *testing.T) {
	t.Parallel()
	t.Run("retry_then_success", func(t *testing.T) {
		host, base, child, table, spawned := holderSpawnSetup(t, false, nil)
		host.launchErr = func(call int) error {
			if call == 1 {
				return holderSpawnTypedDraining("launch-draining")
			}
			return nil
		}
		if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
			t.Fatalf("start: %v", err)
		}
		defer func() { _ = host.Stop(child.id) }()
		ids := holderSpawnLaunchIDs(base, false)
		if host.calls != 2 || len(*spawned) != 1 || len(ids) != 1 || child.id != ids[0] || len(table.procs) != 1 || table.procs[ids[0]] != child {
			t.Fatalf("calls=%d spawned=%v launches=%v child=%q bindings=%v, want one launched spawn bound", host.calls, *spawned, ids, child.id, table.procs)
		}
		if n := base.opCount("stop "); n != 0 {
			t.Fatalf("stops=%d (ops=%v), want none before success", n, base.opList())
		}
	})
	t.Run("bounded", func(t *testing.T) {
		host, base, child, table, spawned := holderSpawnSetup(t, false, nil)
		host.launchErr = func(int) error { return holderSpawnTypedDraining("launch-draining") }
		err := child.start(&streamProcess{}, exec.Command("agy-test"))
		var drained *wsholdergo.ErrHolderDraining
		if !errors.As(err, &drained) {
			t.Fatalf("start=%v, want typed draining", err)
		}
		if host.calls != 3 || len(*spawned) != 0 || len(holderSpawnLaunchIDs(base, false)) != 0 {
			t.Fatalf("calls=%d spawned=%v, want capped launches and no spawn", host.calls, *spawned)
		}
		holderSpawnAssertRefused(t, base, table, false, nil, 0)
	})
}

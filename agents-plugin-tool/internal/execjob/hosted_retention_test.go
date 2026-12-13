package execjob

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// Drive admission and completion directly: no process, clock, or notice
// scheduling is involved in the retention policy.
func admitRetentionJob(t *testing.T, h *Hosted, owner, id string, ended, started int64, finish bool) {
	t.Helper()
	// Synthetic epoch timestamps isolate count/byte policy from TTL.
	h.opts.HistoryTTL = 100 * 365 * 24 * time.Hour
	j := &hostedJob{row: HostedJobRow{ID: id, Owner: owner, State: HostedRunning, StartedAt: started}, out: h.rings.NewJob(""), done: make(chan struct{})}
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	if finish {
		h.mu.Lock()
		j.row.State, j.row.EndedAt = HostedExited, ended
		h.retentionRefreshLocked(j)
		close(j.done)
		h.mu.Unlock()
	}
	h.mu.Lock()
	n := 0
	for _, have := range h.jobs {
		if have.row.Terminal() {
			n++
		}
	}
	h.mu.Unlock()
	if n > h.opts.MaxHistoryJobs+1 {
		t.Fatalf("retained %d jobs, history ceiling %d", n, h.opts.MaxHistoryJobs)
	}
}

func TestHostedRetentionOwnerBurst(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
	admitRetentionJob(t, fx.h, "quiet", "quiet", 1, 1, true)
	for i := 0; i < HostedMaxJobs+30; i++ {
		admitRetentionJob(t, fx.h, "busy", fmt.Sprintf("busy-%03d", i), int64(i+2), int64(i+2), true)
	}
	if _, _, err := fx.h.Tail("quiet", "quiet", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= 30; i++ {
		id := fmt.Sprintf("busy-%03d", i)
		if _, _, err := fx.h.Tail("busy", id, 0); !errors.Is(err, ErrExecEvicted) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, _, err := fx.h.Tail("busy", "busy-031", 0); err != nil {
		t.Fatal(err)
	}
}

func TestHostedRetentionMultipleOwners(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
	admitRetentionJob(t, fx.h, "quiet", "quiet", 1, 1, true)
	for _, owner := range []string{"a", "b", "c"} {
		for i := 0; i < HostedMaxJobs; i++ {
			admitRetentionJob(t, fx.h, owner, fmt.Sprintf("%s-%03d", owner, i), int64(i+2), int64(i+2), true)
		}
	}
	fx.h.mu.Lock()
	counts := map[string]int{}
	for _, j := range fx.h.jobs {
		counts[j.row.Owner]++
	}
	fx.h.mu.Unlock()
	if counts["quiet"] != 1 {
		t.Fatalf("quiet owner lost: %v", counts)
	}
	for _, owner := range []string{"a", "b", "c"} {
		if counts[owner] < 66 || counts[owner] > 67 {
			t.Fatalf("unfair shares: %v", counts)
		}
	}
}

func TestHostedRetentionAgeTies(t *testing.T) {
	for _, tc := range []struct {
		name       string
		end, start int64
		victim     string
	}{
		{"completion", 1, 9, "z"},
		{"start", 5, 1, "z"},
		{"id", 5, 5, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
			admitRetentionJob(t, fx.h, "lead", "z", tc.end, tc.start, true)
			admitRetentionJob(t, fx.h, "lead", "a", 5, 5, true)
			for i := 2; i < HostedMaxJobs; i++ {
				admitRetentionJob(t, fx.h, "lead", fmt.Sprint(i), 10, 10, true)
			}
			admitRetentionJob(t, fx.h, "lead", "new", 20, 20, true)
			if _, _, err := fx.h.Tail("lead", tc.victim, 0); !errors.Is(err, ErrExecEvicted) {
				t.Fatalf("victim %s: %v", tc.victim, err)
			}
		})
	}
}

func TestHostedRetentionRunningProtected(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
	admitRetentionJob(t, fx.h, "quiet", "running", 0, 1, false)
	for i := 0; i < HostedMaxJobs+10; i++ {
		admitRetentionJob(t, fx.h, "busy", fmt.Sprint(i), int64(i+2), int64(i+2), true)
	}
	if v, _, err := fx.h.Tail("quiet", "running", 0); err != nil || v.State != HostedRunning {
		t.Fatalf("running job: %+v, %v", v, err)
	}
}

// Small injected byte budgets cover policy without allocating large output.
func TestHostedRetentionByteBudget(t *testing.T) {
	t.Run("more than 200", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		fx.h.opts.MaxHistoryJobs = HostedMaxHistoryJobs
		fx.h.opts.MaxResidentBytes = 4 << 20
		for i := 0; i < 250; i++ {
			admitRetentionJob(t, fx.h, "owner", fmt.Sprint(i), int64(i), int64(i), true)
		}
		if len(fx.h.jobs) != 250 {
			t.Fatalf("retained %d jobs", len(fx.h.jobs))
		}
	})
	t.Run("quiet owner floor and oldest noisy eviction", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		fx.h.opts.MaxHistoryJobs = HostedMaxHistoryJobs
		fx.h.opts.MinOwnerRetained = 2
		for i := 0; i < 2; i++ {
			admitRetentionJob(t, fx.h, "quiet", fmt.Sprintf("q%d", i), int64(i), 1, true)
		}
		fx.h.opts.MaxResidentBytes = 6 * fx.h.residentBytesLocked(fx.h.jobs["q0"])
		for i := 0; i < 20; i++ {
			admitRetentionJob(t, fx.h, "busy", fmt.Sprintf("b%02d", i), int64(i+10), 1, true)
		}
		for _, id := range []string{"q0", "q1", "b19"} {
			if fx.h.jobs[id] == nil {
				t.Fatalf("lost recent job %s", id)
			}
		}
		if fx.h.jobs["b00"] != nil {
			t.Fatal("old noisy job retained")
		}
	})
	t.Run("hard budget overrides floor preserving guards", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		fx.h.opts.MaxHistoryJobs = HostedMaxHistoryJobs
		fx.h.opts.MinOwnerRetained = 10
		for i := 0; i < 8; i++ {
			admitRetentionJob(t, fx.h, fmt.Sprint(i), fmt.Sprint(i), int64(i), 1, true)
		}
		fx.h.retentionRemoveLocked(fx.h.jobs["0"])
		fx.h.jobs["0"].row.State = HostedRunning
		fx.h.retentionRefreshLocked(fx.h.jobs["0"])
		fx.h.jobs["1"].holderPinned = true
		fx.h.jobs["2"].row.Notice = NoticePending
		fx.h.retentionRefreshLocked(fx.h.jobs["2"])
		fx.h.jobs["3"].delivering = true
		fx.h.jobs["4"].userStopped, fx.h.jobs["4"].stopOwed = true, true
		fx.h.opts.MaxResidentBytes = 6 * fx.h.residentBytesLocked(fx.h.jobs["0"])
		fx.h.pruneBeforeAdmit()
		for _, id := range []string{"0", "1", "2", "3", "4"} {
			if fx.h.jobs[id] == nil {
				t.Fatalf("evicted guarded %s", id)
			}
		}
		if fx.h.jobs["5"] != nil {
			t.Fatal("old protected history survived hard budget")
		}
		var used int64
		for _, j := range fx.h.jobs {
			used += fx.h.residentBytesLocked(j)
		}
		if used > fx.h.opts.MaxResidentBytes {
			t.Fatalf("resident bytes %d exceed %d", used, fx.h.opts.MaxResidentBytes)
		}
	})
	t.Run("running admission cap", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		for i := 0; i < HostedMaxJobs; i++ {
			admitRetentionJob(t, fx.h, "owner", fmt.Sprint(i), 0, 1, false)
		}
		j := &hostedJob{row: HostedJobRow{ID: "overflow", Owner: "owner", State: HostedRunning}, out: fx.h.rings.NewJob("")}
		defer fx.h.rings.Release(j.out)
		if err := fx.h.admit(j); err == nil {
			t.Fatal("admitted over active cap")
		}
	})
	t.Run("terminal save prunes immediately", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		admitRetentionJob(t, fx.h, "owner", "old", 1, 1, true)
		admitRetentionJob(t, fx.h, "owner", "new", 2, 2, true)
		fx.h.opts.MaxResidentBytes = fx.h.residentBytesLocked(fx.h.jobs["new"])
		j := fx.h.jobs["new"]
		fx.h.mu.Lock()
		row, rev := fx.h.snapLocked(j)
		fx.h.mu.Unlock()
		if err := fx.h.save(j, row, rev); err != nil {
			t.Fatal(err)
		}
		if fx.h.jobs["old"] != nil {
			t.Fatal("terminal save left old history above budget")
		}
	})
}

func TestHostedRetentionAccounting(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	j := &hostedJob{row: HostedJobRow{ID: "job", State: HostedExited}, out: fx.h.rings.NewJob("")}
	defer fx.h.rings.Release(j.out)
	empty := fx.h.residentBytesLocked(j)
	if empty < 2048 {
		t.Fatalf("empty job charged %d", empty)
	}
	j.row.Tails[0] = make([]byte, 10, 64)
	j.row.Argv = []string{"command", "argument"}
	j.row.Command = "command argument"
	metadata := fx.h.residentBytesLocked(j)
	want := int64(64 + cap(j.row.Argv)*16 + len("command") + len("argument") + len(j.row.Command))
	if metadata-empty != want {
		t.Fatalf("metadata charge delta %d, want %d", metadata-empty, want)
	}
	fx.h.rings.Append(j.out, StreamStdout, []byte("output"))
	if got := fx.h.residentBytesLocked(j); got != metadata {
		t.Fatalf("output changed metadata budget: %d -> %d", metadata, got)
	}
}

func TestHostedRetentionStartupCeiling(t *testing.T) {
	store := newMemHostedStore()
	for i := 0; i < 350; i++ {
		if err := store.Put(HostedJobRow{ID: fmt.Sprintf("old-%03d", i), Owner: "lead", State: HostedExited, EndedAt: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	holders := newFakeExecHolders()
	h, err := NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), HistoryTTL: 100 * 365 * 24 * time.Hour, ExitDir: t.TempDir(), MaxHistoryJobs: 20, MinOwnerRetained: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	holders.sink = h
	h.Start()
	if len(h.jobs) != 20 {
		t.Fatalf("startup retained %d jobs", len(h.jobs))
	}
	rows, err := store.Load()
	if err != nil || len(rows) != 20 {
		t.Fatalf("startup durable history: %d rows, %v", len(rows), err)
	}
	for i := 330; i < 350; i++ {
		if h.jobs[fmt.Sprintf("old-%03d", i)] == nil {
			t.Fatalf("startup lost recent row %d", i)
		}
	}
	if len(h.deleting) != 0 {
		t.Fatal("successful startup pruning left pending deletes")
	}
}

func TestHostedRetentionStartupCeilingCountOnly(t *testing.T) {
	store := newMemHostedStore()
	for i := 0; i < HostedMaxHistoryJobs+1; i++ {
		if err := store.Put(HostedJobRow{ID: fmt.Sprintf("old-%04d", i), Owner: fmt.Sprint(i / 10), State: HostedExited, EndedAt: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	for reload := 0; reload < 2; reload++ {
		holders := newFakeExecHolders()
		h, err := NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), HistoryTTL: 100 * 365 * 24 * time.Hour, ExitDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		holders.sink = h
		h.Start()
		if len(h.jobs) != HostedMaxHistoryJobs || h.jobs["old-0000"] != nil {
			t.Fatalf("reload %d: retained %d, oldest=%v", reload, len(h.jobs), h.jobs["old-0000"] != nil)
		}
		rows, err := store.Load()
		if err != nil || len(rows) != HostedMaxHistoryJobs {
			t.Fatalf("durable count %d: %v", len(rows), err)
		}
		var used int64
		for _, j := range h.jobs {
			used += h.residentBytesLocked(j)
		}
		if used >= h.opts.MaxResidentBytes {
			t.Fatal("fixture exceeds byte budget")
		}
		admitRetentionJob(t, h, "new", fmt.Sprintf("launch-%d", reload), 0, 1, false)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHostedRetentionProtectedHistoryBackpressure(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("guarded=%v", guarded), func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			fx.h.opts.MaxHistoryJobs = 2
			fx.h.opts.MinOwnerRetained = 2
			for _, id := range []string{"a", "b", "c"} {
				admitRetentionJob(t, fx.h, id, id, 1, 1, true)
				fx.h.jobs[id].holderPinned = guarded
			}
			j := &hostedJob{row: HostedJobRow{ID: "overflow", Owner: "other", State: HostedRunning}, out: fx.h.rings.NewJob("")}
			defer fx.h.rings.Release(j.out)
			err := fx.h.admit(j)
			if guarded {
				if err == nil || len(fx.h.jobs) != 3 || fx.h.jobs["overflow"] != nil {
					t.Fatal("guarded history did not refuse admission")
				}
				fx.h.jobs["a"].holderPinned = false
				err = fx.h.admit(j)
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(fx.h.jobs) != 3 || fx.h.jobs["a"] != nil || fx.h.jobs["b"] == nil || fx.h.jobs["c"] == nil || fx.h.jobs["overflow"] != j {
				t.Fatal("count pressure did not evict oldest eligible history and admit")
			}
		})
	}
}

func TestHostedRetentionFailedSaveDoesNotPrune(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	admitRetentionJob(t, fx.h, "lead", "old", 1, 1, true)
	admitRetentionJob(t, fx.h, "lead", "new", 2, 2, true)
	fx.h.opts.MaxResidentBytes = 1
	fx.store.failPut = func(HostedJobRow) bool { return true }
	j := fx.h.jobs["new"]
	fx.h.mu.Lock()
	row, rev := fx.h.snapLocked(j)
	fx.h.mu.Unlock()
	if err := fx.h.save(j, row, rev); err == nil {
		t.Fatal("expected store error")
	}
	if len(fx.h.jobs) != 2 {
		t.Fatal("failed terminal commit pruned recovery state")
	}
	fx.store.failPut = nil
	fx.h.mu.Lock()
	row, rev = fx.h.snapLocked(j)
	fx.h.mu.Unlock()
	if err := fx.h.save(j, row, rev); err != nil {
		t.Fatal(err)
	}
	if len(fx.h.jobs) != 0 {
		t.Fatal("successful terminal commit did not enforce hard budget")
	}
}

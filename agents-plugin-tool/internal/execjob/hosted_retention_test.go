package execjob

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Drive admission and completion directly: no process, clock, or notice
// scheduling is involved in the retention policy.
func admitRetentionJob(t *testing.T, h *Hosted, owner, id string, ended, started int64, finish bool) {
	t.Helper()
	j := &hostedJob{row: HostedJobRow{ID: id, Owner: owner, State: HostedRunning, StartedAt: started}, out: h.rings.NewJob(), done: make(chan struct{})}
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	if finish {
		h.mu.Lock()
		j.row.State, j.row.EndedAt = HostedExited, ended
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
		fx.h.jobs["0"].row.State = HostedRunning
		fx.h.jobs["1"].holderPinned = true
		fx.h.jobs["2"].row.Notice = NoticePending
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
		j := &hostedJob{row: HostedJobRow{ID: "overflow", Owner: "owner", State: HostedRunning}, out: fx.h.rings.NewJob()}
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
	j := &hostedJob{row: HostedJobRow{ID: "job", State: HostedExited}, out: fx.h.rings.NewJob()}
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
	if got := fx.h.residentBytesLocked(j); got <= metadata+int64(len("output")) {
		t.Fatalf("ring storage/records not charged: %d -> %d", metadata, got)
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
	h, err := NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), ExitDir: t.TempDir(), MaxHistoryJobs: 20, MinOwnerRetained: 2})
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

func TestHostedRetentionProtectedHistoryBackpressure(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.h.opts.MaxHistoryJobs = 2
	fx.h.opts.MinOwnerRetained = 2
	for _, id := range []string{"a", "b", "c"} {
		admitRetentionJob(t, fx.h, id, id, 1, 1, true)
	}
	j := &hostedJob{row: HostedJobRow{ID: "overflow", Owner: "other", State: HostedRunning}, out: fx.h.rings.NewJob()}
	defer fx.h.rings.Release(j.out)
	if err := fx.h.admit(j); err == nil {
		t.Fatal("protected history allowed unbounded admission")
	}
	if len(fx.h.jobs) != 3 || fx.h.jobs["overflow"] != nil {
		t.Fatal("refused admission changed protected history")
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

// MCP normalization admits at most 512 bytes; charge that retained payload
// independently of the string header already included in the fixed job size.
func TestHostedRetentionCallReasonPayload(t *testing.T) {
	for _, reason := range []string{"verify retention", strings.Repeat("a", 512)} {
		t.Run(fmt.Sprint(len(reason)), func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			admitRetentionJob(t, fx.h, "owner", "job", 1, 1, true)
			fx.h.mu.Lock()
			j := fx.h.jobs["job"]
			baseline := fx.h.residentBytesLocked(j)
			j.row.CallReason = reason
			if delta := fx.h.residentBytesLocked(j) - baseline; delta != int64(len(reason)) {
				fx.h.mu.Unlock()
				t.Fatalf("reason payload delta=%d, want %d", delta, len(reason))
			}
			// Equality fits; one byte less invokes the existing hard budget override,
			// even with the per-owner floor protecting this owner's only row.
			fx.h.opts.MaxResidentBytes = baseline + int64(len(reason))
			fx.h.mu.Unlock()
			fx.h.pruneBeforeAdmit()
			if fx.h.jobs["job"] == nil {
				t.Fatal("evicted at exact budget")
			}
			fx.h.opts.MaxResidentBytes--
			fx.h.pruneBeforeAdmit()
			if fx.h.jobs["job"] != nil {
				t.Fatal("reason payload did not trigger byte-budget eviction")
			}
		})
	}
}

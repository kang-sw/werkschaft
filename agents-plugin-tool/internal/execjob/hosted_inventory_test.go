package execjob

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedInventoryUnavailable(t *testing.T) {
	for name, h := range map[string]*Hosted{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			if got := h.Inventory(); got != (HostedInventory{}) {
				t.Fatalf("inventory=%+v, want zero", got)
			}
		})
	}
}

func TestHostedInventoryMeanings(t *testing.T) {
	h, store := hudChangesStoredFixture(t, nil, nil)
	var metadata int64
	states := []string{HostedRunning, HostedExited, HostedStopped, HostedFailed, HostedLost, HostedTimedOut}
	for i, state := range states {
		j := hudChangesJob(t, h, "owner", fmt.Sprint(i), OriginAgent, "", false)
		h.mu.Lock()
		j.row.Argv = []string{"command", "argument"}
		j.row.Tails[0] = make([]byte, 3, 64)
		if state != HostedRunning {
			j.row.State = state
			// This terminal row still keeps its owner live until notice admission.
			j.row.Notify = state == HostedExited
			h.endLocked(j)
		}
		h.retentionRefreshLocked(j)
		metadata += h.residentBytesLocked(j)
		h.mu.Unlock()
	}
	if got := h.RunningOwners()["owner"]; got != 2 {
		t.Fatalf("fixture HUD liveness=%d, want running row plus pending notice", got)
	}
	// Output residency and metadata residency are deliberately different sets.
	extra := h.rings.NewJob("output-only")
	h.rings.Append(extra, StreamStdout, []byte("payload"))
	h.mu.Lock()
	h.deleting["deleted-a"] = &tombstone{}
	h.deleting["deleted-b"] = &tombstone{}
	h.retiring["predecessor-a"], h.retiring["predecessor-b"] = 3, 2
	h.mu.Unlock()
	t.Cleanup(func() {
		// Synthetic reservations must not make fixture shutdown retry holders.
		h.mu.Lock()
		clear(h.deleting)
		clear(h.retiring)
		h.mu.Unlock()
	})
	want := HostedInventory{ResidentJobs: 6, RunningJobs: 1, FinishedJobs: 5,
		TombstoneJobs: 2, RetiringJobs: 2, MetadataBytes: metadata, RingRAMBytes: 7, RingJobs: 2}
	if got := h.Inventory(); got != want {
		t.Fatalf("inventory=%+v, want %+v", got, want)
	}
	// Force retention pressure and leave an idle preview unswept. A metrics
	// request must neither evict that preview nor prune old metadata/tombstones.
	now := time.Unix(1700000000, 0)
	h.rings.opts.Now = func() time.Time { return now }
	h.rings.opts.IdleTTL = time.Second
	h.rings.Restore(extra, [3]int64{4, 4, 0}, []byte("tail"), nil, nil)
	want = h.Inventory()
	h.rings.mu.Lock()
	front, back, at := h.rings.front, h.rings.back, h.rings.back.at
	h.rings.mu.Unlock()
	now = now.Add(time.Hour)
	h.opts.MaxResidentBytes, h.opts.MaxHistoryJobs, h.opts.HistoryTTL = 1, 1, time.Second
	for i := 0; i < 3; i++ {
		if got := h.Inventory(); got != want {
			t.Fatalf("read mutated stale inventory: %+v, want %+v", got, want)
		}
	}
	if h.rings.front != front || h.rings.back != back || back.at != at || h.retention.visits != 0 {
		t.Fatal("inventory changed LRU or visited retention candidates")
	}
	if store.puts != 0 || len(store.deleted) != 0 {
		t.Fatal("inventory wrote metadata")
	}
	if got := h.rings.Used(); got >= want.RingRAMBytes {
		t.Fatalf("fixture was not sweepable: used=%d before=%d", got, want.RingRAMBytes)
	}
}

func TestHostedInventoryRestoredCold(t *testing.T) {
	s, _, path := coldFixture(t)
	source := spillRings(t, s, RingOptions{RAMBytes: -1})
	out := source.NewJob("restored")
	payload := bytes.Repeat([]byte("x"), 128)
	source.Append(out, StreamStdout, payload)
	source.Seal(out)
	source.CloseCold()
	coldCheck(t, s.Close())
	reopened, err := OpenColdOutputStore(path, ColdStoreOptions{})
	coldCheck(t, err)
	t.Cleanup(func() { reopened.Close() })
	h := hudChangesFixture(t, nil, nil)
	hydrations := 0
	h.rings = spillRings(t, reopened, RingOptions{RAMBytes: -1, Hydrate: func(string) (ColdHydration, error) {
		hydrations++
		return ColdHydration{}, fmt.Errorf("unexpected hydration")
	}})
	h.opts.ColdStore = reopened
	out = h.rings.NewRestoredJob("restored", [3]int64{128, 128, 0})
	j := &hostedJob{row: HostedJobRow{ID: "restored", State: HostedExited}, out: out}
	h.jobs[j.row.ID] = j
	h.retentionRefreshLocked(j)
	// Read through Hosted while the real cold-store mutex is held. Cleanup
	// releases it before joining even if a regressed reader blocks on it.
	reopened.mu.Lock()
	var once sync.Once
	unlock := func() { once.Do(reopened.mu.Unlock) }
	var got HostedInventory
	read := make(chan struct{})
	go func() { got = h.Inventory(); close(read) }()
	t.Cleanup(func() {
		unlock()
		wstestutil.WaitSignal(t, "cold inventory reader joined", read)
	})
	wstestutil.WaitSignal(t, "Hosted inventory bypassed cold mutex", read)
	unlock()
	// Only head and rolling tail remain; this geometry keeps three 4-byte
	// chunks out of the 128-byte write, independently of compression.
	want := HostedInventory{ResidentJobs: 1, FinishedJobs: 1, MetadataBytes: h.residentBytesLocked(j), RingJobs: 1, RingColdBytes: 12}
	if got != want {
		t.Fatalf("restored inventory=%+v, want %+v", got, want)
	}
	if out.hydrated || out.head != nil || out.roll != nil || hydrations != 0 || h.rings.committedBytes != 0 {
		t.Fatal("Hosted inventory hydrated output or used cumulative put accounting")
	}
	// Existing ColdOutputStore adapters need not implement the optional gauge.
	h.opts.ColdStore = &coldReadFault{ColdOutputStore: reopened}
	want.RingColdBytes = 0
	if got := h.Inventory(); got != want {
		t.Fatalf("missing optional provider=%+v, want %+v", got, want)
	}
}

func TestHostedInventoryLockOrder(t *testing.T) {
	h := hudChangesFixture(t, nil, nil)
	j := hudChangesJob(t, h, "owner", "job", OriginAgent, "", false)
	h.rings.Append(j.out, StreamStdout, []byte("output"))
	want := h.Inventory()
	h.rings.mu.Lock()
	var once sync.Once
	release := func() { once.Do(h.rings.mu.Unlock) }
	read := make(chan struct{})
	var got HostedInventory
	go func() { got = h.Inventory(); close(read) }()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "lock order reader joined", read)
	})
	// With no other Hosted user, failure to acquire h.mu proves Inventory
	// acquired it before waiting for the ring mutex we still hold.
	wstestutil.Wait(t, "Hosted acquired before blocked OutputRings", func() (bool, string) {
		if h.mu.TryLock() {
			h.mu.Unlock()
			return false, "Hosted mutex still available"
		}
		return true, ""
	})
	release()
	wstestutil.WaitSignal(t, "inventory completed after ring release", read)
	if got != want {
		t.Fatalf("contended snapshot=%+v, want %+v", got, want)
	}
}

func TestHostedInventoryConcurrentChurn(t *testing.T) {
	h := hudChangesFixture(t, nil, nil)
	ready, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	go func() {
		defer close(done)
		for i := 0; i < 256; i++ {
			j := &hostedJob{row: HostedJobRow{ID: "churn", Owner: "owner", State: HostedRunning}, done: make(chan struct{})}
			h.mu.Lock()
			j.out = h.rings.NewJob(j.row.ID)
			h.jobs[j.row.ID] = j
			h.retentionRefreshLocked(j)
			h.hudTouchLocked(j)
			h.rings.Append(j.out, StreamStdout, []byte("output"))
			h.mu.Unlock()
			if i == 0 {
				close(ready)
				<-resume
			}
			h.mu.Lock()
			j.row.State = HostedExited
			h.endLocked(j)
			h.mu.Unlock()
			h.mu.Lock()
			h.retentionRemoveLocked(j)
			h.hudRemoveLocked(j)
			delete(h.jobs, j.row.ID)
			h.rings.Release(j.out)
			h.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "churn writer joined", done)
	})
	wstestutil.WaitSignal(t, "first running output published", ready)
	if got := h.Inventory(); got.ResidentJobs != 1 || got.RunningJobs != 1 || got.FinishedJobs != 0 || got.RingRAMBytes != 6 {
		t.Fatalf("initial running snapshot=%+v", got)
	}
	release()
	for i := 0; i < 512; i++ {
		got := h.Inventory()
		if got.ResidentJobs != got.RunningJobs+got.FinishedJobs || got.ResidentJobs != got.RingJobs || got.ResidentJobs < 0 || got.ResidentJobs > 1 {
			t.Fatalf("incoherent job snapshot: %+v", got)
		}
		if got.ResidentJobs == 0 && got != (HostedInventory{}) || got.ResidentJobs == 1 && (got.MetadataBytes <= 0 || got.RingRAMBytes != 6) {
			t.Fatalf("incoherent byte snapshot: %+v", got)
		}
	}
	wstestutil.WaitSignal(t, "all job/output churn completed", done)
	if got := h.Inventory(); got != (HostedInventory{}) {
		t.Fatalf("churn leaked inventory: %+v", got)
	}
}

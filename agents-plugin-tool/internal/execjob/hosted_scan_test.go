package execjob

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The full census cannot finish until cleanup. Each exec-only pass can
// independently change which jobs it found and whether it proved absence.
type hostedScanHolders struct {
	*fakeExecHolders
	shards        chan struct{}
	scans, lists  atomic.Int32
	retry, resume chan struct{}
}

func (f *hostedScanHolders) Scan() { <-f.shards }
func (f *hostedScanHolders) List() wsholder.Listing {
	return wsholder.Listing{Incomplete: true}
}

func (f *hostedScanHolders) ScanForExec() {
	if f.scans.Add(1) == 3 {
		close(f.retry)
		<-f.resume
	}
}

func (f *hostedScanHolders) ListForStartup(shards bool) wsholder.Listing {
	if shards {
		return f.List()
	}
	f.lists.Add(1)
	return f.fakeExecHolders.List()
}

func startHostedScan(t *testing.T, incomplete bool) (*Hosted, *hostedScanHolders) {
	t.Helper()
	f := &hostedScanHolders{
		fakeExecHolders: newFakeExecHolders(),
		shards:          make(chan struct{}), retry: make(chan struct{}), resume: make(chan struct{}, 1),
	}
	f.incomplete = incomplete
	store := newMemHostedStore()
	for _, id := range []string{"live", "gone"} {
		if err := store.Put(HostedJobRow{ID: "exec_" + id, Owner: "lead", Gen: 1, HolderID: id, State: HostedRunning}); err != nil {
			t.Fatal(err)
		}
	}
	if !incomplete {
		f.live["live"] = []byte(`{"kind":"exec","exec_id":"exec_live"}`)
		f.spawned["live"] = wsholder.SpawnSpec{}
	}
	h, err := NewHosted(HostedOptions{Store: store, Holders: f, Sessions: newFakeExecSessions(),
		ExitDir: t.TempDir(), RetireRetryMin: time.Millisecond, RetireRetryMax: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	t.Cleanup(func() {
		close(f.shards)
		close(f.resume)
		wstestutil.WaitSignal(t, "hosted startup joined", ready)
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	go func() { defer close(ready); h.Start() }()
	wstestutil.WaitSignal(t, "hosted startup before shard discovery", ready)
	return h, f
}

func checkHostedScan(t *testing.T, h *Hosted, f *hostedScanHolders, passes int32) {
	t.Helper()
	if scans, lists := f.scans.Load(), f.lists.Load(); scans != passes || lists != passes {
		t.Fatalf("exec scans=%d listings=%d, want %d paired passes", scans, lists, passes)
	}
	for id, want := range map[string]string{"exec_live": HostedRunning, "exec_gone": HostedLost} {
		if job, err := h.Get("lead", id); err != nil || job.State != want {
			t.Fatalf("%s state=%s err=%v, want %s", id, job.State, err, want)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.replays) != 1 || f.replays[0] != "live" {
		t.Fatalf("replayed %q, want live once", f.replays)
	}
}

func TestHostedStartupDuringShardScan(t *testing.T) {
	h, f := startHostedScan(t, false)
	checkHostedScan(t, h, f, 1)
}

func TestHostedReconcileDuringShardScan(t *testing.T) {
	h, f := startHostedScan(t, true)
	wstestutil.WaitSignal(t, "retry after two incomplete exec inventories", f.retry)
	if n := h.RunningOwners()["lead"]; n != 2 || f.lists.Load() != 2 {
		t.Fatalf("running=%d listings=%d, want both jobs fenced through both passes", n, f.lists.Load())
	}
	f.mu.Lock()
	f.live["live"] = []byte(`{"kind":"exec","exec_id":"exec_live"}`)
	f.spawned["live"] = wsholder.SpawnSpec{}
	f.incomplete = false
	f.mu.Unlock()
	f.resume <- struct{}{}
	wstestutil.Wait(t, "complete exec inventory reconciled during stalled shard scan", func() (bool, string) {
		job, err := h.Get("lead", "exec_gone")
		f.mu.Lock()
		n := len(f.replays)
		f.mu.Unlock()
		return job.State == HostedLost && n > 0, fmt.Sprintf("state=%s err=%v replays=%d", job.State, err, n)
	})
	checkHostedScan(t, h, f, 3)
}

package wslock

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMultiSlotConcurrentAdmission(t *testing.T) {
	dir := t.TempDir()
	start := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-start:
		default:
			close(start)
		}
	})
	runs := make([]*slotRun, 8)
	entered := make(chan *slotRun, len(runs))
	for i := range runs {
		runs[i] = startSlotRunAt(t, dir, AcquireOptions{Capacity: 3}, start)
		r := runs[i]
		go func() { <-r.done; entered <- r }()
	}
	close(start)
	active := make(map[int]*slotRun)
	receive := func() *slotRun {
		t.Helper()
		var r *slotRun
		wstestutil.Wait(t, "next nonoverlapping slot admission", func() (bool, string) {
			select {
			case r = <-entered:
				return true, "entered"
			default:
				return false, "waiting for admission"
			}
		})
		a := r.acquired(t)
		if a.Slot < 0 || a.Slot >= 3 || active[a.Slot] != nil {
			t.Fatalf("overlap at slot=%d active=%v", a.Slot, active)
		}
		active[a.Slot] = r
		return r
	}
	// Critical sections must finish independently of how many peers have
	// entered. A late tentative claim can collide with an already committed
	// higher-ticket holder and must wait for that holder's release. Requiring
	// all three slots to enter first would deadlock this valid interleaving.
	// TestMultiSlotParallelAndSteadyState separately proves full N=3 capacity.
	received := 0
	for completed := 0; completed < len(runs); completed++ {
		if len(active) == 0 {
			receive()
			received++
		}
		// Include every admission already reported before releasing a holder.
		for received < len(runs) && len(entered) > 0 {
			receive()
			received++
		}
		if len(active) > 3 {
			t.Fatalf("capacity exceeded: %d", len(active))
		}
		var slot int
		var r *slotRun
		for slot, r = range active {
			break
		}
		if r == nil {
			t.Fatal("no active holder")
		}
		r.release(t)
		delete(active, slot)
	}
	if len(active) != 0 {
		t.Fatal(fmt.Sprint(active))
	}
}

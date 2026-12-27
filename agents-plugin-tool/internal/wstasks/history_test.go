package wstasks

import (
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

func TestTaskHistoryAggregate(t *testing.T) {
	ring := wsostelemetry.NewRing(wsostelemetry.RingBucket, 100)
	put := func(bucket int) {
		ring.Put(wsostelemetry.SeriesPoint{TS: epoch.Add(time.Duration(bucket) * 5 * second).UnixMilli(), CPUPct: float64(bucket)})
	}
	for bucket := 1; bucket <= 40; bucket++ {
		put(bucket)
	}
	check := func(now time.Time, want ...int) []wsostelemetry.SeriesPoint {
		t.Helper()
		got, step := aggregateWindow(ring, now)
		if step != 5000 || len(got) != len(want) {
			t.Fatalf("%d points with step %d, want %d with 5000", len(got), step, len(want))
		}
		for i, bucket := range want {
			if got[i].CPUPct != float64(bucket) || got[i].TS != epoch.UnixMilli()+int64(bucket)*5000 {
				t.Errorf("point %d is %+v, want raw bucket %d", i, got[i], bucket)
			}
		}
		return got
	}
	// Older and newer buckets than (now-60s, now] stay out.
	check(epoch.Add(150*second), 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30)
	check(epoch.Add(153*second), 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30)

	// Buckets 41, 42 and 44 to 49 were never written.
	put(43)
	put(50)
	got := check(epoch.Add(250*second), 39, 40, 43, 50)
	if got[2].GapBefore || !got[3].GapBefore {
		t.Errorf("gap marks %+v", got)
	}
	check(epoch.Add(time.Hour))
	if got, step := aggregateWindow(nil, epoch); got == nil || len(got) != 0 || step != 5000 {
		t.Errorf("no ring: %v, step %d", got, step)
	}
}

func TestTaskHistoryLive(t *testing.T) {
	r := newTaskRig(t)
	r.onHost = func(h *hostReading) {
		if r.now.Equal(epoch.Add(4 * second)) {
			h.cores, h.networkOK = nil, false
		}
	}
	var s Snapshot
	for range 4 {
		s = r.snapshot(false, true)
		r.advance(2 * second)
	}
	live := s.History.Live
	if s.History.DiskValidityKnown || len(live) != 4 {
		t.Fatalf("history %+v", s.History)
	}
	for i, p := range live {
		if p.TS != epoch.Add(time.Duration(i)*2*second).UnixMilli() {
			t.Errorf("point %d at %d", i, p.TS)
		}
		// Point 0 is cold, 2 failed, and 3 is cold again after the failure.
		if i != 1 && (p.RX != nil || p.TX != nil || len(p.Cores) > 0 && p.Cores[0] != nil) {
			t.Errorf("point %d has values: %+v", i, p)
		}
	}
	if p := live[1]; *p.Cores[0] != 25 || *p.Cores[1] != 50 || *p.RX != 50 || *p.TX != 50 {
		t.Errorf("measured point %+v", p)
	}
	// Without new samples the window still moves on.
	if got := r.c.view.live.window(epoch.Add(62 * second)); len(got) != 2 || got[0].TS != live[2].TS {
		t.Errorf("window after 62s %+v", got)
	}
}

func TestTaskHistoryBounds(t *testing.T) {
	r := newTaskRig(t)
	cores := 8
	r.onHost = func(h *hostReading) {
		tick := h.cores[0].total
		h.cores = make([]cpuTicks, cores)
		for i := range h.cores {
			h.cores[i] = cpuTicks{total: tick, busy: tick / 3}
		}
	}
	var s Snapshot
	for i := range 200 {
		if i == 70 {
			cores = 600 // the storage of each point grows once
		}
		s = r.snapshot(false, true)
		r.advance(reuseWindow + time.Millisecond)
	}
	live := s.History.Live
	if len(live) != 60 || live[59].TS != s.Host.TS || live[0].TS <= s.Host.TS-60_000 {
		t.Fatalf("%d points from %d to %d, host %d", len(live), live[0].TS, live[len(live)-1].TS, s.Host.TS)
	}
	for i, p := range live {
		if len(p.Cores) != maxCores || i > 0 && p.TS <= live[i-1].TS {
			t.Fatalf("point %d at %d has %d cores", i, p.TS, len(p.Cores))
		}
	}
	// The history keeps the exact values that the live answers had.
	if *live[59].Cores[511] != *s.Host.Cores[511] || *live[59].RX != *s.Host.RX {
		t.Errorf("last point %v and %v, host %v and %v", *live[59].Cores[511], *live[59].RX, *s.Host.Cores[511], *s.Host.RX)
	}

	ring := &r.c.view.live
	size := uintptr(cap(ring.points)) * unsafe.Sizeof(livePoint{})
	for _, p := range ring.points[:cap(ring.points)] {
		size += uintptr(cap(p.cores)) * unsafe.Sizeof(uint16(0))
	}
	t.Logf("live ring storage: %d bytes", size)
	if size > 64<<10 {
		t.Errorf("live ring uses %d bytes", size)
	}

	// Setting the wall clock back starts over instead of mixing two orders.
	ring.add(LivePoint{TS: epoch.UnixMilli()})
	if got := ring.window(epoch); len(got) != 1 {
		t.Errorf("%d points after the clock was set back", len(got))
	}
}

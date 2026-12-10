package wsostelemetry

import (
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestRingWraparoundAndOverwrite(t *testing.T) {
	r := NewRing(time.Second, 3)
	if p, ok := r.Latest(); ok {
		t.Fatalf("empty latest %v", p)
	}
	if p := r.Window(time.Unix(10, 0), time.Hour, 10); p == nil || len(p) != 0 {
		t.Fatalf("empty window %v", p)
	}
	for i := int64(1); i <= 4; i++ {
		r.Put(SeriesPoint{TS: i * 1000, CPUPct: float64(i)})
	}
	r.Put(SeriesPoint{TS: 4500, CPUPct: 40})
	r.Put(SeriesPoint{TS: 1000, CPUPct: 999}) // Exactly capacity behind newest.
	r.Put(SeriesPoint{TS: -1000, CPUPct: 999})
	p := r.Window(time.Unix(5, 0), time.Hour, 10000)
	if len(p) != 3 || p[0].TS != 2000 || p[1].TS != 3000 || p[2].TS != 4000 {
		t.Fatalf("wrap window %v", p)
	}
	latest, ok := r.Latest()
	if !ok || latest.TS != 4000 || latest.CPUPct != 40 {
		t.Fatalf("latest %v/%v", latest, ok)
	}
	if got := r.Window(time.Unix(3, 0), time.Second, 10); len(got) != 1 || got[0].TS != 3000 {
		t.Fatalf("exclusive lower/inclusive upper: %v", got)
	}
}

func TestRingFineTicksPreserve24Hours(t *testing.T) {
	r := NewRing(RingBucket, RingCapacity)
	if size := unsafe.Sizeof(ringEntry{}); size != 24 {
		t.Fatalf("entry size %d want 24", size)
	}
	base := time.Unix(200000, 0)
	// Populate 23 hours, then keep the modal fine tick on for a full hour.
	for elapsed := time.Duration(0); elapsed < 23*time.Hour; elapsed += RingBucket {
		r.Put(SeriesPoint{TS: base.Add(elapsed).UnixMilli(), CPUPct: 1})
	}
	for elapsed := 23 * time.Hour; elapsed < 24*time.Hour; elapsed += 1500 * time.Millisecond {
		r.Put(SeriesPoint{TS: base.Add(elapsed).UnixMilli(), CPUPct: 2})
	}
	now := base.Add(24*time.Hour - time.Millisecond)
	points := r.Window(now, 24*time.Hour, RingCapacity)
	if len(points) != RingCapacity {
		t.Fatalf("got %d buckets want %d", len(points), RingCapacity)
	}
	if points[0].TS != base.UnixMilli() {
		t.Fatalf("lost oldest data: %v", points[0])
	}
	if points[len(points)-1].TS != base.Add(24*time.Hour-RingBucket).UnixMilli() {
		t.Fatal("missing last bucket")
	}
	for _, tc := range []struct {
		name   string
		window time.Duration
		count  int
	}{
		{"15m", 15 * time.Minute, 180}, {"1h", time.Hour, 720}, {"6h", 6 * time.Hour, 4320}, {"24h", 24 * time.Hour, RingCapacity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := r.Window(now, tc.window, RingCapacity)
			if len(full) != tc.count {
				t.Fatalf("got %d want %d", len(full), tc.count)
			}
			for _, cap := range []int{1, 7, SeriesMaxPoints} {
				got := r.Window(now, tc.window, cap)
				if len(got) == 0 || len(got) > cap {
					t.Fatalf("cap %d got %d", cap, len(got))
				}
				for i, p := range got {
					if p.TS <= now.Add(-tc.window).UnixMilli() || p.TS > now.UnixMilli() {
						t.Fatalf("outside window: %v", p)
					}
					if i > 0 && p.TS <= got[i-1].TS {
						t.Fatal("not ascending")
					}
				}
			}
		})
	}
}

func TestRingDownsampleAndGaps(t *testing.T) {
	r := NewRing(time.Second, 20)
	for _, i := range []int64{1, 2, 3, 7, 8, 9} {
		r.Put(SeriesPoint{TS: i * 1000, CPUPct: float64(i), MemPct: float64(i * 2), DiskReadBps: float64(i * 3), DiskWriteBps: float64(i * 4)})
	}
	// 1..9 groups in threes; the entirely empty 4..6 group stays absent.
	got := r.Window(time.Unix(9, 0), 9*time.Second, 3)
	if len(got) != 2 || got[0].TS != 3000 || got[1].TS != 9000 {
		t.Fatalf("group timestamps/gaps %v", got)
	}
	for i, want := range []float64{2, 8} {
		near(t, got[i].CPUPct, want)
		near(t, got[i].MemPct, want*2)
		near(t, got[i].DiskReadBps, want*3)
		near(t, got[i].DiskWriteBps, want*4)
	}
	// Partial groups average existing samples, without treating gaps as zeros.
	got = r.Window(time.Unix(8, 0), 8*time.Second, 3)
	if len(got) != 2 {
		t.Fatalf("partial group %v", got)
	}
	near(t, got[1].CPUPct, 7.5)
	// Advance more than a lap with sparse writes: stale entries never reappear.
	r.Put(SeriesPoint{TS: 25000, CPUPct: 25})
	r.Put(SeriesPoint{TS: 45000, CPUPct: 45})
	got = r.Window(time.Unix(45, 0), 20*time.Second, 20)
	if len(got) != 1 || got[0].TS != 45000 {
		t.Fatalf("lap resurrected stale slots: %v", got)
	}
	r.Put(SeriesPoint{TS: 41000, CPUPct: 41})
	got = r.Window(time.Unix(45, 0), 20*time.Second, 20)
	if len(got) != 2 || got[0].TS != 41000 || got[1].TS != 45000 {
		t.Fatalf("sparse wrap: %v", got)
	}
}

func TestRingNegativeTimestampsAndDefaults(t *testing.T) {
	r := NewRing(time.Second, 3)
	r.Put(SeriesPoint{TS: -1, CPUPct: 10})
	p, ok := r.Latest()
	if !ok || p.TS != -1000 {
		t.Fatalf("negative bucket: %v %v", p, ok)
	}
	if got := r.Window(time.Unix(0, 0), 2*time.Second, 0); len(got) != 1 {
		t.Fatalf("negative window %v", got)
	}
	if got := r.Window(time.Unix(0, 0), 0, 1); got == nil || len(got) != 0 {
		t.Fatalf("zero window %v", got)
	}
	r = NewRing(0, 0)
	if len(r.entries) != RingCapacity || r.bucketMS != RingBucket.Milliseconds() {
		t.Fatal("invalid defaults")
	}
}

func TestRingConcurrent(t *testing.T) {
	r := NewRing(time.Second, 20)
	var wg sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int64(1); i <= 100; i++ {
				r.Put(SeriesPoint{TS: i * 1000})
				r.Latest()
				r.Window(time.Unix(100, 0), time.Minute, 10)
			}
		}()
	}
	wg.Wait()
	if p, ok := r.Latest(); !ok || p.TS != 100000 {
		t.Fatalf("latest %v %v", p, ok)
	}
}

func TestParseWindow(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"", time.Hour, true}, {"15m", 15 * time.Minute, true}, {"1h", time.Hour, true}, {"6h", 6 * time.Hour, true}, {"24h", 24 * time.Hour, true},
		{"5m", 0, false}, {"60m", 0, false}, {"1H", 0, false}, {" 1h", 0, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			got, ok := ParseWindow(tc.value)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("%v %v want %v %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestWindowStep(t *testing.T) {
	r := NewRing(RingBucket, RingCapacity)
	now := time.Unix(1700000000, 0)
	for _, tc := range []struct {
		window time.Duration
		step   int64
	}{{15 * time.Minute, 5000}, {time.Hour, 5000}, {6 * time.Hour, 30000}, {24 * time.Hour, 120000}} {
		if got := r.WindowStep(now, tc.window, SeriesMaxPoints); got != tc.step {
			t.Fatalf("%v: step=%d want %d", tc.window, got, tc.step)
		}
	}
}

func TestWindowPartialGroupGap(t *testing.T) {
	for _, window := range []time.Duration{6 * time.Hour, 24 * time.Hour} {
		now := time.Unix(1700000000, 0)
		r := NewRing(RingBucket, RingCapacity)
		step := r.WindowStep(now, window, SeriesMaxPoints)
		base := now.Add(-window).Truncate(RingBucket).Add(RingBucket).UnixMilli()
		// Continuous first group, empty second group, one member in third group.
		for ts := base; ts < base+step; ts += RingBucket.Milliseconds() {
			r.Put(SeriesPoint{TS: ts})
		}
		r.Put(SeriesPoint{TS: base + 2*step})
		points := r.Window(now, window, SeriesMaxPoints)
		if len(points) != 2 || points[0].GapBefore || !points[1].GapBefore || points[1].TS != base+2*step {
			t.Fatalf("step=%d points=%+v", step, points)
		}
		for ts := base + step; ts < base+2*step; ts += RingBucket.Milliseconds() {
			r.Put(SeriesPoint{TS: ts})
		}
		for _, p := range r.Window(now, window, SeriesMaxPoints) {
			if p.GapBefore {
				t.Fatalf("continuous bucket marked gap: %+v", p)
			}
		}
	}
}

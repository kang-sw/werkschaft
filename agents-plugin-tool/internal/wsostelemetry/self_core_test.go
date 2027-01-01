package wsostelemetry

import (
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"math"
	"reflect"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestSelfDeltas(t *testing.T) {
	var d SelfDeltas
	at := time.Unix(100, 0)
	os := SelfReading{CPU: time.Second, ReadOps: 10, WriteOps: 20, OtherOps: 30, ReadBytes: 40, WriteBytes: 50, OtherBytes: 60, RSSBytes: 99}
	c := SelfCounters{10, 20, 30}
	if _, ok := d.Next(at, SelfReading{}, true, SelfCounters{}, SelfRuntime{}); ok {
		t.Fatal("baseline")
	}
	s, ok := d.Next(at.Add(2*time.Second), os, true, c, SelfRuntime{HeapAllocBytes: 88, Goroutines: 7})
	if !ok || s.CPUPct != 50 || s.IOReadOpsS != 5 || s.IOWriteOpsS != 10 || s.IOOtherOpsS != 15 || s.IOReadBytesS != 20 || s.IOWriteBytesS != 25 || s.IOOtherBytesS != 30 || s.WSFileIOOpsS != 5 || s.AuditRetentionPasses != 20 || s.AuditRingReloads != 30 || s.RSSBytes != 99 || s.HeapAllocBytes != 88 || s.Goroutines != 7 {
		t.Fatalf("%+v", s)
	}
	s, _ = d.Next(at.Add(4*time.Second), SelfReading{ReadOps: 12}, true, SelfCounters{}, SelfRuntime{})
	if s.CPUPct != 0 || s.IOReadOpsS != 1 || s.IOWriteOpsS != 0 || s.WSFileIOOpsS != 0 {
		t.Fatalf("reset %+v", s)
	}
	s, _ = d.Next(at.Add(6*time.Second), os, false, c, SelfRuntime{})
	if s.RSSBytes != 0 || s.CPUPct != 0 || s.IOReadOpsS != 0 || s.WSFileIOOpsS != 5 {
		t.Fatal(s)
	}
	s, _ = d.Next(at.Add(8*time.Second), os, true, SelfCounters{20, 30, 40}, SelfRuntime{})
	if s.CPUPct != 0 || s.IOReadOpsS != 0 || s.RSSBytes != 99 || s.WSFileIOOpsS != 5 {
		t.Fatal(s)
	}
	for _, delta := range []time.Duration{8 * time.Second, 7 * time.Second} {
		if _, ok = d.Next(at.Add(delta), os, true, c, SelfRuntime{}); ok {
			t.Fatal("clock")
		}
	}
	d.Reset()
	if _, ok = d.Next(at, os, true, c, SelfRuntime{}); ok {
		t.Fatal("reset")
	}
}

// testRuntime fills every SelfRuntime field with a distinct value from n.
func testRuntime(n uint64) SelfRuntime {
	return SelfRuntime{
		HeapAllocBytes: n, HeapInuseBytes: n + 1, HeapIdleBytes: n + 2, HeapReleasedBytes: n + 3,
		HeapStacksBytes: n + 4, GCHeapGoalBytes: n + 5, GCCyclesTotal: n + 6, Goroutines: n + 7,
		RuntimeTotalBytes: n + 8, HeapSysBytes: n + 9, MSpanInuseBytes: n + 10, MSpanFreeBytes: n + 11,
		MCacheInuseBytes: n + 12, MCacheFreeBytes: n + 13, MetadataOtherBytes: n + 14,
		OSStacksBytes: n + 15, ProfilingBucketBytes: n + 16, OtherSysBytes: n + 17,
		GCHeapLiveBytes: n + 18, AllocBytesTotal: n + 19,
		GOGCPercent: n + 20, GOMEMLIMITBytes: n + 21,
	}
}

func TestSelfRuntime(t *testing.T) {
	r := NewRuntimeStats()
	r.Read()
	if n := testing.AllocsPerRun(100, func() { r.Read() }); n != 0 {
		t.Fatal(n)
	}
	v := r.Read()
	if v.HeapInuseBytes < v.HeapAllocBytes || v.HeapAllocBytes == 0 || v.HeapIdleBytes < v.HeapReleasedBytes || v.HeapStacksBytes == 0 || v.GCHeapGoalBytes == 0 || v.Goroutines == 0 {
		t.Fatalf("%+v", v)
	}
	runtime.GC()
	if after := r.Read(); after.AllocBytesTotal == 0 || after.GCHeapLiveBytes == 0 {
		t.Fatalf("after GC %+v", after)
	}
	if len(r.samples) != rtSampleCount || rtSampleCount != 21 {
		t.Fatal(len(r.samples))
	}
	// Class-sum invariant over the 13 leaves, from one Read snapshot.
	leaves := []int{rtHeapObjects, rtHeapUnused, rtHeapFree, rtHeapReleased, rtHeapStacks, rtMSpanInuse, rtMSpanFree, rtMCacheInuse, rtMCacheFree, rtMetadataOther, rtOSStacks, rtProfBuckets, rtOtherSys}
	v = r.Read()
	var sum uint64
	for _, i := range append(leaves, rtTotal) {
		if r.samples[i].Value.Kind() != metrics.KindUint64 {
			t.Fatalf("%s kind %v", runtimeSampleNames[i], r.samples[i].Value.Kind())
		}
	}
	for _, i := range leaves {
		sum += r.samples[i].Value.Uint64()
	}
	if sum == 0 || sum != v.RuntimeTotalBytes || v.HeapSysBytes != v.HeapInuseBytes+v.HeapIdleBytes {
		t.Fatalf("sum=%d %+v", sum, v)
	}
	if v.HeapSysBytes+v.HeapStacksBytes+v.MSpanInuseBytes+v.MSpanFreeBytes+v.MCacheInuseBytes+v.MCacheFreeBytes+v.MetadataOtherBytes+v.OSStacksBytes+v.ProfilingBucketBytes+v.OtherSysBytes != v.RuntimeTotalBytes {
		t.Fatalf("struct sum %+v", v)
	}
	for i := range r.samples {
		r.samples[i].Name = "/unknown"
	}
	if s := r.Read(); s != (SelfRuntime{}) {
		t.Fatal(s)
	}
}

func TestSelfRuntimeGCSettings(t *testing.T) {
	r := NewRuntimeStats()
	v := r.Read()
	for _, metric := range []struct {
		idx  int
		name string
		got  uint64
	}{
		{rtGOGC, "/gc/gogc:percent", v.GOGCPercent},
		{rtGOMEMLIMIT, "/gc/gomemlimit:bytes", v.GOMEMLIMITBytes},
	} {
		sample := r.samples[metric.idx]
		if sample.Name != metric.name || sample.Value.Kind() != metrics.KindUint64 {
			t.Fatalf("metric %s: %+v", metric.name, sample)
		}
		// Compare the same snapshot without assuming or mutating GC settings.
		if want := sample.Value.Uint64(); metric.got != want {
			t.Fatalf("%s = %d, runtime supplied %d", metric.name, metric.got, want)
		}
	}
	for _, tc := range []struct {
		name string
		kind metrics.ValueKind
	}{
		{"/unsupported", metrics.KindBad},
		{"/cpu/classes/total:cpu-seconds", metrics.KindFloat64},
		{"/gc/pauses:seconds", metrics.KindFloat64Histogram},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRuntimeStats()
			r.samples[rtGOGC].Name = tc.name
			r.samples[rtGOMEMLIMIT].Name = tc.name
			v := r.Read()
			if r.samples[rtGOGC].Value.Kind() != tc.kind || r.samples[rtGOMEMLIMIT].Value.Kind() != tc.kind {
				t.Fatalf("fixture kind: %v, %v; want %v", r.samples[rtGOGC].Value.Kind(), r.samples[rtGOMEMLIMIT].Value.Kind(), tc.kind)
			}
			if v.GOGCPercent != 0 || v.GOMEMLIMITBytes != 0 {
				t.Fatalf("non-uint64 settings: %+v", v)
			}
		})
	}
}

func TestSelfRingRuntime(t *testing.T) {
	if unsafe.Sizeof(selfEntry{}) != 96 {
		t.Fatal(unsafe.Sizeof(selfEntry{}))
	}
	r := NewSelfRing(time.Second, 3)
	if s, rt, ok := r.LatestWithRuntime(); ok || s != (SelfSample{}) || rt != (SelfRuntime{}) {
		t.Fatal(s, rt, ok)
	}
	rtA := testRuntime(1)
	// Settings remain raw uint64 values rather than normalized usage gauges.
	rtA.GOGCPercent, rtA.GOMEMLIMITBytes = math.MaxUint64, math.MaxInt64
	r.PutWithRuntime(SelfSample{TS: 3000, CPUPct: 4, HeapAllocBytes: 1, Goroutines: 8, PhysFootprintBytes: 101}, rtA)
	s, rt, ok := r.LatestWithRuntime()
	if !ok || rt != rtA || s.TS != 3000 || s.CPUPct != 4 || s.HeapAllocBytes != 1 || s.Goroutines != 8 || s.PhysFootprintBytes != 101 {
		t.Fatal(s, rt, ok)
	}
	// Same bucket: newest runtime wins.
	rtB := testRuntime(11)
	r.PutWithRuntime(SelfSample{TS: 3500, CPUPct: 9, PhysFootprintBytes: 202}, rtB)
	if s, rt, ok = r.LatestWithRuntime(); !ok || rt != rtB || s.TS != 3000 || s.CPUPct != 9 || s.PhysFootprintBytes != 202 {
		t.Fatal(s, rt, ok)
	}
	// Newer bucket advances.
	rtC := testRuntime(21)
	r.PutWithRuntime(SelfSample{TS: 5000, CPUPct: 1, PhysFootprintBytes: 303}, rtC)
	if s, rt, ok = r.LatestWithRuntime(); !ok || rt != rtC || s.PhysFootprintBytes != 303 || s.TS != 5000 {
		t.Fatal(s, rt, ok)
	}
	// Out-of-order but in capacity: runtime unchanged, newest bucket still returned.
	r.PutWithRuntime(SelfSample{TS: 4000, CPUPct: 50, PhysFootprintBytes: 404}, testRuntime(99))
	if s, rt, ok = r.LatestWithRuntime(); !ok || rt != rtC || s.TS != 5000 || s.CPUPct != 1 || s.PhysFootprintBytes != 303 {
		t.Fatal(s, rt, ok)
	}
	// Stale (idx <= newest-capacity): ignored.
	r.PutWithRuntime(SelfSample{TS: 2000, CPUPct: 60, PhysFootprintBytes: 505}, testRuntime(98))
	if s, rt, ok = r.LatestWithRuntime(); !ok || rt != rtC || s.TS != 5000 || s.PhysFootprintBytes != 303 {
		t.Fatal(s, rt, ok)
	}
	if latest, latestOK := r.Latest(); !latestOK || latest != s {
		t.Fatal(latest, latestOK, s)
	}
	// A valid zero replaces an older nonzero footprint and settings.
	r.PutWithRuntime(SelfSample{TS: 5500}, SelfRuntime{})
	if s, rt, ok = r.LatestWithRuntime(); !ok || s.PhysFootprintBytes != 0 || rt != (SelfRuntime{}) {
		t.Fatal(s, rt, ok)
	}
	// Put delegates with rt from the sample.
	r2 := NewSelfRing(time.Second, 3)
	r2.Put(SelfSample{TS: 1000, HeapAllocBytes: 77, Goroutines: 5, PhysFootprintBytes: 606})
	if s, rt, ok = r2.LatestWithRuntime(); !ok || s.PhysFootprintBytes != 606 || rt != (SelfRuntime{HeapAllocBytes: 77, Goroutines: 5}) {
		t.Fatal(rt, ok)
	}
	n := 0
	if a := testing.AllocsPerRun(100, func() {
		n++
		r.PutWithRuntime(SelfSample{TS: 5000}, rtC)
		r.LatestWithRuntime()
	}); a != 0 {
		t.Fatal(a)
	}
}
func TestSelfRing(t *testing.T) {
	if unsafe.Sizeof(selfEntry{}) != 96 {
		t.Fatal(unsafe.Sizeof(selfEntry{}))
	}
	r := NewSelfRing(time.Second, 3)
	if v := r.Window(time.Unix(10, 0), time.Hour, 1); v == nil || len(v) != 0 {
		t.Fatal(v)
	}
	for i := int64(-2); i < 6; i++ {
		r.Put(SelfSample{TS: i * 1000, CPUPct: float64(i + 2)})
	}
	r.Put(SelfSample{TS: 0, CPUPct: 999})
	v := r.Window(time.Unix(5, 0), time.Hour, 10000)
	if len(v) != 3 || v[0].TS != 3000 || v[2].TS != 5000 {
		t.Fatal(v)
	}
	if n := testing.AllocsPerRun(100, func() { r.Put(SelfSample{TS: 5000}); r.Latest() }); n != 0 {
		t.Fatal(n)
	}
	r.Put(SelfSample{TS: 5000, AuditRetentionPasses: math.MaxUint64, AuditRingReloads: 1})
	r.Put(SelfSample{TS: 5999, CPUPct: 17, AuditRetentionPasses: 1, AuditRingReloads: 2})
	s, _ := r.Latest()
	if s.CPUPct != 17 || s.AuditRetentionPasses != math.MaxUint32 || s.AuditRingReloads != 3 {
		t.Fatal(s)
	}
}
func TestSelfRingPeaks(t *testing.T) {
	for _, w := range []time.Duration{6 * time.Hour, 24 * time.Hour} {
		r := NewSelfRing(0, 0)
		now := time.Unix(86400, 0)
		for i := int64(1); i <= int64(w/RingBucket); i++ {
			s := SelfSample{TS: now.Add(-w).Add(time.Duration(i) * RingBucket).UnixMilli(), CPUPct: 1, IOReadOpsS: 2, IOWriteOpsS: 3, IOOtherOpsS: 4, WSFileIOOpsS: 5, AuditRetentionPasses: 1, AuditRingReloads: 2, RSSBytes: 100}
			if i == 2 || i == 3 {
				s.CPUPct = 100
				s.IOReadOpsS = 50
				s.IOWriteOpsS = 60
				s.IOOtherOpsS = 70
				s.WSFileIOOpsS = 200
			}
			r.Put(s)
		}
		v := r.Window(now, w, int(w/(2*time.Minute)))
		if len(v) != int(w/(2*time.Minute)) {
			t.Fatal(len(v))
		}
		s := v[0]
		if s.CPUPctMax != 100 || s.IOOpsSMax != 180 || s.WSFileIOOpsSMax != 200 || s.AuditRetentionPasses != 24 || s.AuditRingReloads != 48 || s.CPUPct != 9.25 || s.RSSBytes != 100 {
			t.Fatalf("%+v", s)
		}
		single := r.Window(now, 5*time.Second, 1)[0]
		if single.CPUPctMax != single.CPUPct || single.IOOpsSMax != single.IOReadOpsS+single.IOWriteOpsS+single.IOOtherOpsS || single.WSFileIOOpsSMax != single.WSFileIOOpsS {
			t.Fatal(single)
		}
	}
}

type fakeSelfCollector struct {
	reads, closes int
	err           error
}

func (f *fakeSelfCollector) Capabilities() SelfCapabilities {
	return SelfCapabilities{OSCPU: true, PhysFootprint: true}
}
func (f *fakeSelfCollector) Read() (SelfReading, error) {
	f.reads++
	return SelfReading{CPU: time.Duration(f.reads) * time.Second, PhysFootprintBytes: uint64(f.reads) * 100}, f.err
}
func (f *fakeSelfCollector) Close() error { f.closes++; return errors.New("close") }
func TestSelfSampler(t *testing.T) {
	f := &fakeSelfCollector{}
	s := NewSelfSampler(SelfSources{Collector: f}, 0, 0)
	at := time.Unix(100, 0)
	if _, ok := s.Sample(at); ok {
		t.Fatal("baseline")
	}
	before := wsstate.FileIOCounters()
	for i := 1; i < 100; i++ {
		s.Sample(at.Add(time.Duration(i) * RingBucket))
		s.Latest()
		s.Window(at.Add(time.Duration(i)*RingBucket), time.Hour, 100)
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatal("file I/O changed", before, after)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				s.Sample(at.Add(time.Duration(j) * RingBucket))
				s.Latest()
				s.Window(at, time.Hour, 10)
				s.Capabilities()
			}
		}()
	}
	wg.Wait()
	if s.Close() == nil || s.Close() != nil || f.closes != 1 {
		t.Fatal("close")
	}
	reads := f.reads
	if _, ok := s.Sample(at); ok || f.reads != reads {
		t.Fatal("read after close")
	}
}

func TestSelfSamplerRuntime(t *testing.T) {
	f := &fakeSelfCollector{}
	var n uint64
	src := func() SelfRuntime {
		n++
		return testRuntime(n)
	}
	s := NewSelfSampler(SelfSources{Collector: f, Runtime: src}, time.Second, 10)
	at := time.Unix(100, 0)
	if _, ok := s.Sample(at); ok {
		t.Fatal("baseline")
	}
	if v, rt, ok := s.LatestWithRuntime(); ok || v != (SelfSample{}) || rt != (SelfRuntime{}) {
		t.Fatal(v, rt, ok)
	}
	if _, ok := s.Sample(at.Add(time.Second)); !ok {
		t.Fatal("tick")
	}
	want := testRuntime(2)
	if v, rt, ok := s.LatestWithRuntime(); !ok || rt != want || v.HeapAllocBytes != 2 || v.Goroutines != 9 || v.PhysFootprintBytes != 200 {
		t.Fatal(v, rt, ok)
	}
	i := 2
	if a := testing.AllocsPerRun(100, func() {
		i++
		s.Sample(at.Add(time.Duration(i) * time.Second))
	}); a != 0 {
		t.Fatal(a)
	}
}

func TestSelfSamplerRuntimeCoherent(t *testing.T) {
	f := &fakeSelfCollector{}
	var n uint64
	src := func() SelfRuntime {
		n++
		return SelfRuntime{HeapAllocBytes: n, Goroutines: n, GOGCPercent: n + 1, GOMEMLIMITBytes: n + 2}
	}
	s := NewSelfSampler(SelfSources{Collector: f, Runtime: src}, time.Second, 10)
	at := time.Unix(100, 0)
	bad := make(chan string, 4)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			s.Sample(at.Add(time.Duration(i) * time.Second))
		}
	}()
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				v, rt, ok := s.LatestWithRuntime()
				if ok && (rt.HeapAllocBytes != v.HeapAllocBytes || rt.Goroutines != v.Goroutines || v.PhysFootprintBytes != rt.HeapAllocBytes*100 || rt.GOGCPercent != rt.HeapAllocBytes+1 || rt.GOMEMLIMITBytes != rt.HeapAllocBytes+2) {
					select {
					case bad <- "incoherent":
					default:
					}
					return
				}
			}
		}()
	}
	wg.Wait()
	select {
	case m := <-bad:
		t.Fatal(m)
	default:
	}
}

func TestSelfRingBoundsAndGauges(t *testing.T) {
	r := NewSelfRing(time.Second, 10)
	// Exact left edge is excluded, right edge included; unwritten gaps stay absent.
	for _, s := range []SelfSample{
		{TS: -1000, CPUPct: 99},
		{TS: 1000, CPUPct: 2, RSSBytes: 100, HeapAllocBytes: 200, Goroutines: 3},
		{TS: 2000, CPUPct: 4, RSSBytes: 101, HeapAllocBytes: 201, Goroutines: 4},
		{TS: 5000, CPUPct: 99},
	} {
		r.Put(s)
	}
	now := time.Unix(4, 0)
	v := r.Window(now, 5*time.Second, 1)
	if len(v) != 1 || v[0].TS != 2000 || v[0].CPUPct != 3 || v[0].RSSBytes != 101 || v[0].HeapAllocBytes != 201 || v[0].Goroutines != 4 {
		t.Fatal(v)
	}
	v = r.Window(now, 5*time.Second, 100)
	if len(v) != 2 || v[0].TS != 1000 || v[1].TS != 2000 {
		t.Fatal(v)
	}
	if got := r.WindowStep(now, 5*time.Second, 1); got != 5000 {
		t.Fatal(got)
	}
	if got := r.WindowStep(now, 0, 0); got != 1000 {
		t.Fatal(got)
	}
}

func TestSelfSamplerErrorsAndSources(t *testing.T) {
	f := &fakeSelfCollector{}
	var counters, runtimeReads uint64
	s := NewSelfSampler(SelfSources{Collector: f, Counters: func() SelfCounters { counters++; return SelfCounters{FileIOTotal: counters} }, Runtime: func() SelfRuntime { runtimeReads++; return SelfRuntime{HeapAllocBytes: runtimeReads} }}, time.Second, 10)
	at := time.Unix(100, 0)
	s.Sample(at)
	f.err = errors.New("read")
	v, ok := s.Sample(at.Add(time.Second))
	if !ok || v.CPUPct != 0 || v.WSFileIOOpsS != 1 || v.HeapAllocBytes != 2 || v.PhysFootprintBytes != 0 {
		t.Fatal(v, ok)
	}
	f.err = nil
	v, ok = s.Sample(at.Add(2 * time.Second))
	if !ok || v.CPUPct != 0 || v.WSFileIOOpsS != 1 || v.PhysFootprintBytes != 300 {
		t.Fatal(v, ok)
	}
	v, ok = s.Sample(at.Add(3 * time.Second))
	if !ok || v.CPUPct != 100 || v.PhysFootprintBytes != 400 {
		t.Fatal(v, ok)
	}
	tick := 3
	if n := testing.AllocsPerRun(100, func() { tick++; s.Sample(at.Add(time.Duration(tick) * time.Second)) }); n != 0 {
		t.Fatal(n)
	}
	s.Close()
	c, rt := counters, runtimeReads
	s.Sample(at)
	if counters != c || runtimeReads != rt {
		t.Fatal("sources read after close")
	}
}

func TestSelfDeltasAllocBytes(t *testing.T) {
	var d SelfDeltas
	at := time.Unix(100, 0)
	// Baseline total 0, then: unknown previous, growth, unknown current,
	// unknown previous, backwards, growth with a failed OS read.
	d.Next(at, SelfReading{}, true, SelfCounters{}, SelfRuntime{})
	for i, step := range []struct {
		total, want uint64
		osOK        bool
	}{{100, 0, true}, {250, 150, true}, {0, 0, true}, {400, 0, true}, {300, 0, true}, {360, 60, false}} {
		s, ok := d.Next(at.Add(time.Duration(i+1)*time.Second), SelfReading{}, step.osOK, SelfCounters{}, SelfRuntime{AllocBytesTotal: step.total})
		if !ok || s.AllocBytesDelta != step.want {
			t.Fatalf("step %d: %d want %d", i, s.AllocBytesDelta, step.want)
		}
	}
}

func TestSelfRingRSSSpikeSurvivesDownsampling(t *testing.T) {
	const base, spike = uint64(100 << 20), uint64(800 << 20)
	now := time.Unix(86400, 0)
	for _, w := range []time.Duration{time.Hour, 24 * time.Hour} {
		r := NewSelfRing(0, 0)
		n := int(w / RingBucket)
		for i := 1; i <= n; i++ {
			s := SelfSample{TS: now.Add(-w).Add(time.Duration(i) * RingBucket).UnixMilli(), RSSBytes: base}
			if i == n/2 {
				s.RSSBytes = spike
			}
			r.Put(s)
		}
		v := r.Window(now, w, 240)
		if len(v) != 240 {
			t.Fatal(w, len(v))
		}
		spiked := 0
		for _, p := range v {
			switch p.RSSMaxBytes {
			case spike:
				spiked++
				if p.RSSBytes <= base || p.RSSBytes >= spike {
					t.Fatalf("%v: average %+v", w, p)
				}
			case base:
			default:
				t.Fatalf("%v: %+v", w, p)
			}
		}
		if spiked != 1 {
			t.Fatal(w, spiked)
		}
	}
}

func TestSelfRingGCHistory(t *testing.T) {
	r := NewSelfRing(time.Second, 4)
	// Two samples share the first bucket: gauges are replaced, alloc adds up.
	r.PutWithRuntime(SelfSample{TS: 1000, AllocBytesDelta: 5}, SelfRuntime{GCHeapGoalBytes: 1000, GCHeapLiveBytes: 900})
	r.PutWithRuntime(SelfSample{TS: 1500, AllocBytesDelta: 7}, SelfRuntime{GCHeapGoalBytes: 100, GCHeapLiveBytes: 40})
	if s, ok := r.Latest(); !ok || s.AllocBytesDelta != 12 {
		t.Fatal(s, ok)
	}
	r.PutWithRuntime(SelfSample{TS: 2000, AllocBytesDelta: 30}, SelfRuntime{GCHeapGoalBytes: 300, GCHeapLiveBytes: 60})
	v := r.Window(time.Unix(2, 0), 2*time.Second, 1)
	if len(v) != 1 || v[0].GCHeapGoalBytes != 200 || v[0].GCHeapLiveBytes != 50 || v[0].AllocBytesDelta != 42 {
		t.Fatalf("%+v", v)
	}
	// Put carries no runtime reading.
	r.Put(SelfSample{TS: 3000, AllocBytesDelta: 1})
	v = r.Window(time.Unix(3, 0), time.Second, 1)
	if len(v) != 1 || v[0].GCHeapGoalBytes != 0 || v[0].GCHeapLiveBytes != 0 || v[0].AllocBytesDelta != 1 {
		t.Fatalf("%+v", v)
	}
}

func TestSelfSeriesSchema(t *testing.T) {
	data, err := json.Marshal(SelfSeriesPoint{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	want := []string{"ts_ms", "cpu_pct", "cpu_pct_max", "io_read_ops_s", "io_write_ops_s", "io_other_ops_s", "io_ops_s_max", "io_read_bytes_s", "io_write_bytes_s", "rss_bytes", "heap_alloc_bytes", "rss_max_bytes", "gc_heap_goal_bytes", "gc_heap_live_bytes", "alloc_bytes_delta", "goroutines", "ws_file_io_ops_s", "ws_file_io_ops_s_max", "audit_retention_passes", "audit_ring_reloads"}
	if len(fields) != len(want) {
		t.Fatalf("series fields: %s", data)
	}
	for _, key := range want {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing series field %s: %s", key, data)
		}
	}
}

func TestSelfDeltasFootprint(t *testing.T) {
	var d SelfDeltas
	at := time.Unix(100, 0)
	d.Next(at, SelfReading{PhysFootprintBytes: 900}, true, SelfCounters{}, SelfRuntime{})
	for i, tc := range []struct {
		footprint     uint64
		osOK          bool
		wantCPU       float64
		wantFootprint uint64
	}{
		{800, true, 100, 800}, // Gauge is copied, not a counter delta.
		{0, true, 100, 0},     // Missing footprint leaves CPU, RSS and I/O usable.
		{700, false, 0, 0},    // Failed OS reading must not leak its footprint.
		{600, true, 0, 600},   // Gauges recover before a new CPU/I/O baseline.
		{500, true, 100, 500},
	} {
		n := uint64(i + 1)
		reading := SelfReading{CPU: time.Duration(n) * time.Second, ReadOps: n, ReadBytes: n * 10, RSSBytes: 99, PhysFootprintBytes: tc.footprint}
		s, ok := d.Next(at.Add(time.Duration(n)*time.Second), reading, tc.osOK, SelfCounters{FileIOTotal: n}, SelfRuntime{HeapAllocBytes: 88, Goroutines: 7})
		wantRSS := uint64(0)
		if tc.osOK {
			wantRSS = 99
		}
		wantOps := tc.wantCPU / 100
		if !ok || s.PhysFootprintBytes != tc.wantFootprint || s.RSSBytes != wantRSS || s.CPUPct != tc.wantCPU || s.IOReadOpsS != wantOps || s.IOReadBytesS != wantOps*10 || s.WSFileIOOpsS != 1 || s.HeapAllocBytes != 88 || s.Goroutines != 7 {
			t.Fatalf("step %d: %+v", i, s)
		}
	}
}

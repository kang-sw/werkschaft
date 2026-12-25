package wsostelemetry

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"math"
	"reflect"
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
func TestSelfRuntime(t *testing.T) {
	r := NewRuntimeStats()
	r.Read()
	if n := testing.AllocsPerRun(100, func() { r.Read() }); n != 0 {
		t.Fatal(n)
	}
	r.samples[0].Name = "/unknown"
	r.samples[1].Name = "/unknown"
	if s := r.Read(); s != (SelfRuntime{}) {
		t.Fatal(s)
	}
}
func TestSelfRing(t *testing.T) {
	if unsafe.Sizeof(selfEntry{}) != 72 {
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

func (f *fakeSelfCollector) Capabilities() SelfCapabilities { return SelfCapabilities{OSCPU: true} }
func (f *fakeSelfCollector) Read() (SelfReading, error) {
	f.reads++
	return SelfReading{CPU: time.Duration(f.reads) * time.Second}, f.err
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
	if !ok || v.CPUPct != 0 || v.WSFileIOOpsS != 1 || v.HeapAllocBytes != 2 {
		t.Fatal(v, ok)
	}
	f.err = nil
	v, ok = s.Sample(at.Add(2 * time.Second))
	if !ok || v.CPUPct != 0 || v.WSFileIOOpsS != 1 {
		t.Fatal(v, ok)
	}
	v, ok = s.Sample(at.Add(3 * time.Second))
	if !ok || v.CPUPct != 100 {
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

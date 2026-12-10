package wsostelemetry

import (
	"sync"
	"time"
)

// SelfSources are a SelfSampler's inputs.
type SelfSources struct {
	Collector SelfCollector
	Counters  func() SelfCounters
	Runtime   func() SelfRuntime
}

// SelfSampler serializes source reads and keeps rates in memory.
type SelfSampler struct {
	mu     sync.Mutex
	src    SelfSources
	caps   SelfCapabilities
	d      SelfDeltas
	ring   *SelfRing
	closed bool
}

func NewSelfSampler(src SelfSources, bucket time.Duration, capacity int) *SelfSampler {
	if src.Collector == nil {
		panic("SelfSampler requires a collector")
	}
	if src.Runtime == nil {
		src.Runtime = NewRuntimeStats().Read
	}
	return &SelfSampler{src: src, caps: src.Collector.Capabilities(), ring: NewSelfRing(bucket, capacity)}
}

// Sample reads every source unless closed; baseline readings are not stored.
func (s *SelfSampler) Sample(now time.Time) (SelfSample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return SelfSample{}, false
	}
	os, err := s.src.Collector.Read()
	var c SelfCounters
	if s.src.Counters != nil {
		c = s.src.Counters()
	}
	v, ok := s.d.Next(now, os, err == nil, c, s.src.Runtime())
	if ok {
		s.ring.Put(v)
	}
	return v, ok
}
func (s *SelfSampler) Capabilities() SelfCapabilities { return s.caps }
func (s *SelfSampler) Latest() (SelfSample, bool)     { return s.ring.Latest() }
func (s *SelfSampler) WindowStep(now time.Time, w time.Duration, n int) int64 {
	return s.ring.WindowStep(now, w, n)
}
func (s *SelfSampler) Window(now time.Time, w time.Duration, n int) []SelfSeriesPoint {
	return s.ring.Window(now, w, n)
}

// Close closes the collector once and returns its error only on the first call.
func (s *SelfSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.src.Collector.Close()
}

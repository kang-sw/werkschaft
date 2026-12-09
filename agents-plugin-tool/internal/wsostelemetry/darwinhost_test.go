package wsostelemetry

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestDarwinHostRates(t *testing.T) {
	r := darwinHostReading{ticks: [4]uint32{10, 10, 70, 10}, total: 1000, pageSize: 1}
	s := &darwinHostSampler{read: func() (darwinHostReading, error) { return r, nil }}
	t0 := time.Unix(1000, 0)
	for _, tc := range []struct {
		dt    time.Duration
		ticks [4]uint32
		want  float64
	}{
		{0, [4]uint32{10, 10, 70, 10}, 0},
		{time.Second, [4]uint32{20, 20, 140, 20}, 30},
		{time.Second + time.Millisecond, [4]uint32{21, 21, 141, 21}, 30},
		{2 * time.Second, [4]uint32{1, 1, 7, 1}, 30},
		{3 * time.Second, [4]uint32{1, 1, 7, 1}, 30},
		{4 * time.Second, [4]uint32{11, 11, 0, 11}, 100},
	} {
		r.ticks = tc.ticks
		got := s.Sample(t0.Add(tc.dt), false)
		if got.Status != StatusOK || got.CPUPct != tc.want {
			t.Fatalf("%v: %+v want %v", tc.dt, got, tc.want)
		}
	}
}
func TestDarwinHostMemoryAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		internal, purgeable, wired, compressed uint32
		total, pageSize, want                  uint64
		fail                                   bool
	}{
		{"normal", 100, 20, 30, 40, 1000, 2, 300, false},
		{"underflow", 10, 20, 30, 40, 1000, 2, 140, false},
		{"clamp", 100, 0, 30, 40, 100, 2, 100, false},
		{"overflow", 100, 0, 30, 40, 100, ^uint64(0), 100, false},
		{"zero total", 100, 0, 0, 0, 0, 2, 0, false},
		{"zero page", 100, 0, 0, 0, 100, 0, 0, false},
		{"probe error", 100, 0, 0, 0, 100, 2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &darwinHostSampler{read: func() (darwinHostReading, error) {
				if tc.fail {
					return darwinHostReading{}, errors.New("probe")
				}
				return darwinHostReading{ticks: [4]uint32{1, 1, 1, 1}, internal: tc.internal, purgeable: tc.purgeable, wired: tc.wired, compressed: tc.compressed, total: tc.total, pageSize: tc.pageSize}, nil
			}}
			got := s.Sample(time.Unix(1, 0), true)
			if got.MemUsedBytes != tc.want || got.DiskUnavailableReason != DiskUnsupported || !got.Disk {
				t.Fatalf("%+v", got)
			}
			if tc.total == 0 || tc.pageSize == 0 || tc.fail {
				if got.Status != StatusUnavailable {
					t.Fatal(got)
				}
			} else if got.Status != StatusOK || got.MemPct != float64(tc.want)/float64(tc.total)*100 {
				t.Fatal(got)
			}
		})
	}
	s := &darwinHostSampler{read: func() (darwinHostReading, error) { return darwinHostReading{total: 100, pageSize: 1}, nil }}
	if got := s.Sample(time.Time{}, false); got.Status != StatusUnavailable {
		t.Fatal(got)
	}
}
func TestDarwinHostConcurrentClose(t *testing.T) {
	s := &darwinHostSampler{read: func() (darwinHostReading, error) {
		return darwinHostReading{ticks: [4]uint32{1}, total: 100, pageSize: 1}, nil
	}}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Sample(time.Unix(1, 0), true)
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := s.Sample(time.Time{}, false); got.Status != StatusUnavailable {
		t.Fatal(got)
	}
}

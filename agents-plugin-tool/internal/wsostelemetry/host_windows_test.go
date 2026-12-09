//go:build windows

package wsostelemetry

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestWindowsFiletimeTicks(t *testing.T) {
	ft := windows.Filetime{HighDateTime: 0x01d9a2b3, LowDateTime: 0x4c5d6e7f}
	want := uint64(0x01d9a2b3)<<32 | uint64(0x4c5d6e7f)
	if got := filetimeTicks(ft); got != want {
		t.Fatalf("filetimeTicks = %#x, want %#x", got, want)
	}
}

func TestWindowsHostSampler(t *testing.T) {
	s := NewHostSampler().(*winHostSampler)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})

	now := time.Unix(100, 0)
	p := s.Sample(now, false)
	if p.Status != StatusOK || p.MemTotalBytes == 0 || p.MemUsedBytes == 0 || p.MemUsedBytes > p.MemTotalBytes {
		t.Fatalf("disk=false sample: %+v", p)
	}
	if p.MemPct <= 0 || p.MemPct > 100 || p.CPUPct < 0 || p.CPUPct > 100 {
		t.Fatalf("disk=false percentages: %+v", p)
	}
	if p.Disk || p.DiskUnavailableReason != "" || s.query != 0 || s.attempted {
		t.Fatalf("disk=false touched PDH: sample=%+v query=%v attempted=%v", p, s.query, s.attempted)
	}

	now = now.Add(time.Second)
	p = s.Sample(now, true)
	if p.Status != StatusOK || !p.Disk || p.MemTotalBytes == 0 {
		t.Fatalf("first disk=true sample: %+v", p)
	}
	if p.DiskUnavailableReason != DiskWarmingUp || s.query == 0 {
		t.Fatalf("first PDH collect did not warm up: sample=%+v query=%v", p, s.query)
	}

	// Sub-interval call reuses warm-up without collecting again.
	reuse := s.Sample(now.Add(100*time.Millisecond), true)
	if reuse.DiskUnavailableReason != DiskWarmingUp {
		t.Fatalf("warmup reuse: %+v", reuse)
	}

	// PDH rate counters divide by the kernel's own performance counter delta
	// between two PdhCollectQueryData calls; wait for real time to advance so
	// the second collect cannot observe a zero denominator.
	collectedAt := time.Now()
	wstestutil.Wait(t, "real clock advances before second PDH collect", func() (bool, string) {
		elapsed := time.Since(collectedAt)
		return elapsed >= 20*time.Millisecond, elapsed.String()
	})

	now = now.Add(time.Second)
	p = s.Sample(now, true)
	if p.Status != StatusOK || !p.Disk || p.DiskUnavailableReason != "" {
		t.Fatalf("second PDH collect failed: %+v", p)
	}
	if p.CPUPct < 0 || p.CPUPct > 100 || math.IsNaN(p.DiskReadBps) || math.IsInf(p.DiskReadBps, 0) || p.DiskReadBps < 0 ||
		math.IsNaN(p.DiskWriteBps) || math.IsInf(p.DiskWriteBps, 0) || p.DiskWriteBps < 0 {
		t.Fatalf("invalid live metrics: %+v", p)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.query != 0 {
		t.Fatalf("query handle not cleared on Close: %v", s.query)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	closed := s.Sample(now.Add(time.Second), true)
	if closed.Status != StatusUnavailable || closed.DiskUnavailableReason != DiskOpenFailed {
		t.Fatalf("closed sample: %+v", closed)
	}
}

func TestWindowsHostConcurrentClose(t *testing.T) {
	s := NewHostSampler()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				s.Sample(time.Unix(100+int64(j), 0), j%2 == 0)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

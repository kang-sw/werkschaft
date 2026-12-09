package wsostelemetry

import (
	"sync"
	"testing"
	"time"
)

func TestLinuxHostSampler(t *testing.T) {
	s := NewHostSampler().(*hostSampler)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	// A tiny buffer forces ReadAt growth without a machine-size assumption.
	s.stat.buf = make([]byte, 1)
	now := time.Unix(100, 0)
	for _, disk := range []bool{false, true} {
		p := s.Sample(now, disk)
		if p.Status != StatusOK || p.MemTotalBytes == 0 || p.MemUsedBytes > p.MemTotalBytes {
			t.Fatalf("sample: %+v", p)
		}
		if p.CPUPct < 0 || p.CPUPct > 100 {
			t.Fatalf("cpu: %v", p.CPUPct)
		}
		if !disk && (p.Disk || p.DiskUnavailableReason != "" || s.disk.seeded) {
			t.Fatalf("disk=false touched disk: %+v", p)
		}
		if disk && (!p.Disk || p.DiskUnavailableReason != DiskWarmingUp) {
			t.Fatalf("disk baseline: %+v", p)
		}
		now = now.Add(time.Second)
	}
	if len(s.stat.buf) <= 1 {
		t.Fatal("buffer did not grow")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if p := s.Sample(now, true); p.Status != StatusUnavailable || p.DiskUnavailableReason != DiskOpenFailed {
		t.Fatalf("closed sample %+v", p)
	}
}

func TestLinuxHostDegradesIndependently(t *testing.T) {
	s := NewHostSampler().(*hostSampler)
	defer s.Close()
	if err := s.disks.close(); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	p := s.Sample(now, true)
	if p.Status != StatusOK || p.DiskUnavailableReason != DiskOpenFailed {
		t.Fatalf("disk failure affected host: %+v", p)
	}
	if err := s.stat.close(); err != nil {
		t.Fatal(err)
	}
	p = s.Sample(now.Add(time.Second), false)
	if p.Status != StatusUnavailable || p.MemTotalBytes == 0 || p.DiskUnavailableReason != "" {
		t.Fatalf("cpu failure: %+v", p)
	}
	s2 := NewHostSampler().(*hostSampler)
	defer s2.Close()
	if err := s2.mem.close(); err != nil {
		t.Fatal(err)
	}
	p = s2.Sample(now, true)
	if p.Status != StatusUnavailable || p.DiskUnavailableReason != DiskWarmingUp || !s2.cpu.seeded {
		t.Fatalf("memory failure: %+v", p)
	}
}

func TestLinuxHostConcurrentClose(t *testing.T) {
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

//go:build darwin

package wsostelemetry

import (
	"testing"
	"time"
)

func TestSelfCollectorDarwin(t *testing.T) {
	smokeSelfCollector(t, NewSelfCollector(), SelfCapabilities{
		OSCPU: true, OSIOBytes: true, IOBytesKind: IOBytesStorage, RSS: true, PhysFootprint: true,
	})
}

// Steady-state Read must not heap-allocate: proc_pid_rusage writes into the
// collector-owned scratch buffer and the mach bridge does not allocate.
func TestSelfCollectorDarwinReadAllocs(t *testing.T) {
	s := NewSelfCollector()
	defer s.Close()
	if !s.Capabilities().RSS {
		t.Skip("proc_pid_rusage unavailable")
	}
	var err error
	if n := testing.AllocsPerRun(50, func() { _, err = s.Read() }); n != 0 {
		t.Fatalf("steady-state Read: %v allocs/run, want 0", n)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestSelfMachDuration(t *testing.T) {
	for _, tt := range []struct {
		ticks        uint64
		numer, denom uint32
		want         time.Duration
	}{
		{123, 1, 1, 123},
		{25, 125, 3, 1041},
		// The product overflows uint64 but its quotient fits a duration.
		{1 << 60, 125, 3, time.Duration(1<<63 - 1)},
		{1 << 58, 125, 6, time.Duration((uint64(1)<<58)/6*125 + ((uint64(1)<<58)%6)*125/6)},
		{^uint64(0), ^uint32(0), 1, time.Duration(1<<63 - 1)},
	} {
		if got := selfMachDuration(tt.ticks, tt.numer, tt.denom); got != tt.want {
			t.Fatalf("selfMachDuration(%d, %d, %d) = %v, want %v", tt.ticks, tt.numer, tt.denom, got, tt.want)
		}
	}
}

func TestSelfCollectorDarwinFootprint(t *testing.T) {
	s := NewSelfCollector().(*darwinSelfCollector)
	defer s.Close()
	if !s.Capabilities().PhysFootprint {
		t.Fatal("physical footprint unavailable")
	}
	r, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	// Compare each gauge to its own field from this exact syscall snapshot;
	// RSS and physical footprint need not have any particular ordering.
	if r.PhysFootprintBytes == 0 || r.PhysFootprintBytes != s.info.physFootprint || r.RSSBytes != s.info.residentSize {
		t.Fatalf("reading %+v, scratch %+v", r, s.info)
	}
	// An unavailable footprint leaves the other proc_pid_rusage fields usable.
	s.caps.PhysFootprint = false
	r, err = s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if r.PhysFootprintBytes != 0 || r.RSSBytes == 0 || r.RSSBytes != s.info.residentSize || r.CPU != selfMachDuration(s.info.userTime+s.info.systemTime, s.numer, s.denom) || r.ReadBytes != s.info.diskIOBytesRead || r.WriteBytes != s.info.diskIOBytesWritten {
		t.Fatalf("reading without footprint %+v, scratch %+v", r, s.info)
	}
}

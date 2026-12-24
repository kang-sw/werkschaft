//go:build darwin

package cpubudget

import (
	"errors"
	"math"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCPUDarwinMachDuration(t *testing.T) {
	for _, tc := range []struct {
		ticks        uint64
		numer, denom uint32
		want         time.Duration
	}{
		{123, 1, 1, 123}, {5, 125, 3, 208}, {math.MaxUint64, 1, 1, time.Duration(math.MaxInt64)},
		{math.MaxUint64, math.MaxUint32, 1, time.Duration(math.MaxInt64)},
		{uint64(1) << 63, 2, 4, time.Duration(uint64(1) << 62)},
	} {
		if got := groupMachDuration(tc.ticks, tc.numer, tc.denom); got != tc.want {
			t.Fatalf("%+v: got %v", tc, got)
		}
	}
}

func TestCPUDarwinGroupSampler(t *testing.T) {
	if _, err := NewProcessGroupSampler(0); err == nil {
		t.Fatal("accepted invalid group")
	}
	pgid, err := unix.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewProcessGroupSampler(pgid)
	if err != nil {
		t.Fatal(err)
	}
	if cpu, err := s.CPUTime(); err != nil || cpu < 0 {
		t.Fatalf("self group CPU=%v err=%v", cpu, err)
	}
	s, err = NewProcessGroupSampler(math.MaxInt32)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CPUTime(); !errors.Is(err, ErrTreeGone) {
		t.Fatalf("absent group: %v", err)
	}
}

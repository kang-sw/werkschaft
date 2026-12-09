//go:build darwin

package wsostelemetry

import (
	"testing"
	"time"
	"unsafe"
)

func TestDarwinHostNative(t *testing.T) {
	if unsafe.Sizeof(vmStatistics64{}) != hostVMInfo64Count*4 {
		t.Fatal("VM ABI size")
	}
	if unsafe.Offsetof(vmStatistics64{}.internal) != 140 || unsafe.Offsetof(vmStatistics64{}.purgeable) != 88 || unsafe.Offsetof(vmStatistics64{}.compressed) != 128 {
		t.Fatal("VM ABI offsets")
	}
	s := NewHostSampler()
	defer s.Close()
	t0 := time.Unix(1000, 0)
	for i := 0; i < 100; i++ {
		p := s.Sample(t0.Add(time.Duration(i)*time.Second), i%2 == 0)
		if p.Status != StatusOK || p.MemTotalBytes == 0 || p.MemUsedBytes == 0 || p.MemUsedBytes > p.MemTotalBytes || p.MemPct < 0 || p.MemPct > 100 || p.CPUPct < 0 || p.CPUPct > 100 {
			t.Fatalf("%+v", p)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

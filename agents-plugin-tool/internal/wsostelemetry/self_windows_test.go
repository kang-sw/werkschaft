//go:build windows

package wsostelemetry

import "testing"

func TestSelfCollectorWindows(t *testing.T) {
	smokeSelfCollector(t, NewSelfCollector(), SelfCapabilities{
		OSCPU: true, OSIOOps: true, OSIOOther: true, OSIOBytes: true,
		IOBytesKind: IOBytesTransfer, RSS: true,
	})
}

// Exercise all native bindings, including their collector-owned scratch buffers.
func TestSelfCollectorWindowsReadAllocs(t *testing.T) {
	s := NewSelfCollector()
	defer s.Close()
	if caps := s.Capabilities(); !caps.OSCPU || !caps.OSIOOps || !caps.RSS {
		t.Fatalf("native counters unavailable: %+v", caps)
	}
	var err error
	n := testing.AllocsPerRun(50, func() { _, err = s.Read() })
	t.Logf("steady-state Read: %v allocs/run", n)
	if n != 0 {
		t.Fatalf("steady-state Read: %v allocs/run, want 0", n)
	}
	if err != nil {
		t.Fatal(err)
	}
}

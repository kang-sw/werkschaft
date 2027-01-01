package wsostelemetry

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

var selfCollectorWork [32]byte

// Exercise real process CPU and I/O without depending on elapsed-time waits.
func exerciseSelfCollector(t *testing.T) {
	t.Helper()
	data := make([]byte, 1024*1024)
	for i := 0; i < 8192; i++ {
		selfCollectorWork = sha256.Sum256(data[:8192])
		data[i%len(data)] ^= selfCollectorWork[0]
	}
	path := filepath.Join(t.TempDir(), "self-io")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	// Storage-byte counters on Darwin require flushing; cached reads need not
	// advance storage reads, so only transfer counters require read progress.
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
}

func smokeSelfCollector(t *testing.T, s SelfCollector, want SelfCapabilities) {
	t.Helper()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if got := s.Capabilities(); got != want {
		t.Fatalf("capabilities = %+v, want %+v", got, want)
	}
	exerciseSelfCollector(t)
	first, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	exerciseSelfCollector(t)
	second, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []SelfReading{first, second} {
		if want.OSCPU && r.CPU <= 0 {
			t.Fatalf("CPU = %v", r.CPU)
		}
		if want.RSS && r.RSSBytes == 0 {
			t.Fatal("RSS = 0")
		}
		if want.PhysFootprint && r.PhysFootprintBytes == 0 {
			t.Fatal("physical footprint = 0")
		}
		if !want.PhysFootprint && r.PhysFootprintBytes != 0 {
			t.Fatalf("unsupported physical footprint = %d", r.PhysFootprintBytes)
		}
		if !want.OSCPU && r.CPU != 0 {
			t.Fatalf("unsupported CPU = %v", r.CPU)
		}
		if !want.RSS && r.RSSBytes != 0 {
			t.Fatalf("unsupported RSS = %d", r.RSSBytes)
		}
		if !want.OSIOOps && (r.ReadOps != 0 || r.WriteOps != 0) {
			t.Fatalf("unsupported ops: %+v", r)
		}
		if !want.OSIOOther && (r.OtherOps != 0 || r.OtherBytes != 0) {
			t.Fatalf("unsupported other: %+v", r)
		}
		if !want.OSIOBytes && (r.ReadBytes != 0 || r.WriteBytes != 0) {
			t.Fatalf("unsupported bytes: %+v", r)
		}
	}
	if second.CPU < first.CPU || second.ReadOps < first.ReadOps || second.WriteOps < first.WriteOps ||
		second.OtherOps < first.OtherOps || second.ReadBytes < first.ReadBytes ||
		second.WriteBytes < first.WriteBytes || second.OtherBytes < first.OtherBytes {
		t.Fatalf("cumulative counters decreased: first %+v, second %+v", first, second)
	}
	if want.OSCPU && second.CPU <= first.CPU {
		t.Fatalf("CPU did not advance: %v -> %v", first.CPU, second.CPU)
	}
	if want.OSIOOps && (second.ReadOps <= first.ReadOps || second.WriteOps <= first.WriteOps) {
		t.Fatalf("I/O operations did not advance: %+v -> %+v", first, second)
	}
	if want.OSIOBytes && second.WriteBytes <= first.WriteBytes {
		t.Fatalf("I/O writes did not advance: %+v -> %+v", first, second)
	}
	if want.OSIOBytes && want.IOBytesKind == IOBytesTransfer && second.ReadBytes <= first.ReadBytes {
		t.Fatalf("I/O reads did not advance: %+v -> %+v", first, second)
	}
	if _, err := s.Read(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := s.Read(); err == nil {
		t.Fatal("Read after Close succeeded")
	}
}

package wsstate

import (
	"path/filepath"
	"testing"
)

// TestFileIOTotalTracksCountersTotal checks the allocation-free total grows by
// exactly the delta FileIOCounters reports as file_io_total across a counted
// wrapper call. The call fails (a missing path): attempts count, failures too.
func TestFileIOTotalTracksCountersTotal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	totalBefore := FileIOTotal()
	sumBefore := FileIOCounters()["file_io_total"]
	if _, err := Stat(path); err == nil {
		t.Fatal("Stat of a missing path succeeded")
	}
	totalDelta := FileIOTotal() - totalBefore
	sumDelta := FileIOCounters()["file_io_total"] - sumBefore
	if totalDelta != sumDelta {
		t.Fatalf("FileIOTotal grew by %d, file_io_total grew by %d", totalDelta, sumDelta)
	}
	if totalDelta != 1 {
		t.Fatalf("one counted Stat grew the total by %d, want 1", totalDelta)
	}
}

func TestFileIOTotalAllocationFree(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { _ = FileIOTotal() }); n != 0 {
		t.Fatalf("FileIOTotal allocated %v per run, want 0", n)
	}
}

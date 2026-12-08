package wslive

import (
	"os"
	"testing"
	"time"
)

// An unchanged evidence directory must cost no listing and no record open at
// the old 5-minute cadence, and a real append must still be seen at once.
func TestObservedCacheSkipsListingBeforeDeepResweep(t *testing.T) {
	if observedResweep < 30*time.Minute {
		t.Fatalf("observedResweep=%s, want a deep bound well past 5 minutes", observedResweep)
	}
	dir := t.TempDir()
	if err := writeLegacyRecords(t, dir, []ObservedRecord{observedCacheRecord("one", "first")}); err != nil {
		t.Fatal(err)
	}
	opens, lists := 0, 0
	clock := time.Now().Add(time.Hour)
	cache := ObservedCache{
		open:    func(path string) (*os.File, error) { opens++; return os.Open(path) },
		readDir: func(path string) ([]os.DirEntry, error) { lists++; return os.ReadDir(path) },
		now:     func() time.Time { return clock },
	}
	first := cache.Load(dir)
	if opens != 1 || lists != 1 {
		t.Fatalf("cold opens=%d lists=%d, want 1, 1", opens, lists)
	}
	for range 8 { // 40 minutes in 5-minute steps: eight old resweeps
		clock = clock.Add(5 * time.Minute)
		if cache.Load(dir) != first {
			t.Fatal("unchanged projection rebuilt")
		}
	}
	if opens != 1 || lists != 1 {
		t.Fatalf("unchanged directory re-read: opens=%d lists=%d, want 1, 1", opens, lists)
	}

	// A new session record moves the directory mtime: it is listed, only the
	// new name is opened, and the evidence refreshes without a deep sweep.
	if err := writeLegacyRecords(t, dir, []ObservedRecord{{ModelObservation: ModelObservation{ID: "two", Model: "second", Source: "pi.assistant", At: 2000}}}); err != nil {
		t.Fatal(err)
	}
	evidenceDir := dir + string(os.PathSeparator) + ObservedDirName
	old := time.Now().Add(-time.Hour) // the fake clock trusts file times as old
	if err := os.Chtimes(evidenceDir, old, old); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(observedValidationInterval)
	got := cache.Load(dir)
	if got == first || got.models[""] == nil || got.models[""].Current.Model != "second" {
		t.Fatalf("appended evidence not refreshed: %+v", got.models)
	}
	if opens != 2 || lists != 2 {
		t.Fatalf("append opens=%d lists=%d, want 2, 2", opens, lists)
	}

	// The deep bound still lists once.
	clock = clock.Add(observedResweep)
	cache.Load(dir)
	if lists != 3 {
		t.Fatalf("deep resweep lists=%d, want 3", lists)
	}
}

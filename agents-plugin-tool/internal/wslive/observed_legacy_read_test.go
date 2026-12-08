package wslive

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestObservedCacheSeesRecordCompletedAfterEmptyRead: a loader that reads the
// created-but-unwritten file must not keep it invalid until the re-sweep.
func TestObservedCacheSeesRecordCompletedAfterEmptyRead(t *testing.T) {
	dir := t.TempDir()
	r := logRecord("a", 1, "late")
	path := evidencePath(dir, r)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	cache := ObservedCache{now: func() time.Time { return clock }}
	if m := cache.Load(dir).models["a"]; m != nil {
		t.Fatalf("empty file loaded as %+v", m)
	}
	raw, _ := json.Marshal(r)
	if err := os.WriteFile(path, raw, 0600); err != nil { // same inode, no dir mtime change
		t.Fatal(err)
	}
	clock = clock.Add(2 * observedValidationInterval)
	if m := cache.Load(dir).models["a"]; m == nil || m.Current.Model != "late" {
		t.Fatalf("completed record not seen: %+v", m)
	}
}

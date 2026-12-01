package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"reflect"
	"testing"
)

func TestWhiteboardCompactionCountMemoryOnly(t *testing.T) {
	c := &conv{cmpCount: 0}
	r := &Runner{convs: map[string]*conv{"lead": c}, parked: map[string]bool{"parked": true}}
	before := wsstate.FileIOCounters()
	for _, id := range []string{"missing", "parked"} {
		if _, ok := r.CompactionCount(id); ok {
			t.Fatalf("%s should have no resident count", id)
		}
	}
	if n, ok := r.CompactionCount("lead"); !ok || n != 0 {
		t.Fatalf("initial=%d/%v", n, ok)
	}
	c.mu.Lock()
	c.cmpCount = 1
	c.mu.Unlock()
	if n, ok := r.CompactionCount("lead"); !ok || n != 1 {
		t.Fatalf("advanced=%d/%v", n, ok)
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatalf("file I/O: %v -> %v", before, after)
	}
	t.Log("resident, missing and parked compaction reads: 0 additional instrumented file operations")
}

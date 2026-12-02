package main

import (
	"sync"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// TestProductionCoreWarmPathFileOperations runs the zero-file-operation and
// single-generation assertions of TestTimingProductionHolderConsumers (build
// tag timing) in an ordinary go test, without its inotify trace or samples:
// once the production Hub started its Core generation, a lead's and an agent
// worker's spawn, input, output and stop/exit acknowledgement touch no
// launcher file, and every child shares one generation.
func TestProductionCoreWarmPathFileOperations(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	var mu sync.Mutex
	operations := map[string]int{}
	observe := func(op core.FileOperation) {
		mu.Lock()
		operations[op.Category+"/"+op.Operation]++
		mu.Unlock()
	}
	f := newCutoverFixture(t, dir, identity, observe)
	// The cold start: the first exec job starts the generation.
	cold := f.launch("printf 'out\\n'; exit 0", false, false)
	f.ended(cold.ID, 0)
	if err := f.host.Stop(cold.HolderID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	operations = map[string]int{}
	mu.Unlock()

	for _, kind := range []string{"lead", "agent-worker"} {
		id, _ := f.pipe(kind)
		if err := f.host.Input(id, []byte("measured\n"), false); err != nil {
			t.Fatal(err)
		}
		f.waitOutput(id, "measured\n")
		if err := f.host.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	warm := operations
	mu.Unlock()
	for key, n := range warm {
		if n > 0 {
			t.Errorf("warm launcher operation %s=%d", key, n)
		}
	}
	if records := cutoverRecords(t, dir); len(records) != 1 {
		t.Fatalf("Core generations=%d", len(records))
	}
}

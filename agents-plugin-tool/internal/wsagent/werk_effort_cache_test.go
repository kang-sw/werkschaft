package wsagent

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWerkEffortCacheMemoryReadsAndChangedWrites(t *testing.T) {
	c := newWerkEffortCache()
	key := wsmeta.WerkEffortKey{Provider: "local/a", Endpoint: "http://a/v1", Model: "m"}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var writes atomic.Int32
	c.save = func(got wsmeta.WerkEffortKey, efforts []string) error {
		if got != key {
			t.Error("wrong persisted key")
		}
		if writes.Add(1) == 1 {
			close(entered)
			<-release
		}
		return nil
	}
	c.learn(key, []string{"HIGH", "low", "low", "off"})
	wstestutil.WaitSignal(t, "async writer entered", entered)
	// The real persistence boundary is blocked. Reads, normalizations, and
	// unchanged learning must all complete without waiting for that boundary.
	before := wsstate.FileIOCounters()
	for i := 0; i < 1000; i++ {
		efforts, known := c.lookup(key)
		if !known || !slices.Equal(efforts, []string{"off", "low", "high"}) {
			t.Fatalf("lookup=%v %v", efforts, known)
		}
		efforts[0] = "mutated"
		c.learn(key, []string{"high", "off", "low"})
	}
	after := wsstate.FileIOCounters()
	if !maps.Equal(before, after) {
		t.Fatal("cache reads touched instrumented files")
	}
	if _, known := c.lookup(wsmeta.WerkEffortKey{Provider: "local/b", Endpoint: key.Endpoint, Model: key.Model}); known {
		t.Fatal("provider collision")
	}
	if _, known := c.lookup(wsmeta.WerkEffortKey{Provider: key.Provider, Endpoint: "other", Model: key.Model}); known {
		t.Fatal("endpoint collision")
	}
	unblock()
	c.close()
	if writes.Load() != 1 {
		t.Fatalf("unchanged learn wrote %d times", writes.Load())
	}
	t.Log("1000 cache reads + unchanged learns: zero instrumented file operations; one async changed-state commit")
}

func TestWerkEffortCacheRunnerStartupPersistence(t *testing.T) {
	sh := newSupportHarness(t)
	store, snap := openCutoverTestMeta(t, sh.dir)
	_, reg := (WerkBackend{}).registration()
	sh.runner.opts.Backends[BackendWerk] = reg
	runner := NewRunner(sh.runner.opts)
	defer runner.Close()
	runner.SetMeta(store, snap)
	b := reg.Backend.(WerkBackend)
	b.learnEfforts("", "m", []string{"low", "high"})
	b.efforts.close() // Runner.Close drains this same boundary before SQLite closes.
	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, reg2 := (WerkBackend{}).registration()
	opts := sh.runner.opts
	opts.Backends = map[string]BackendRegistration{BackendWerk: reg2}
	next := NewRunner(opts)
	next.SetMeta(store, loaded)
	defer next.Close()
	recovered := reg2.Backend.(WerkBackend)
	if got := recovered.normalizeEffort("", "m", "medium"); got != "low" {
		t.Fatalf("recovered effort=%q", got)
	}
	if got := recovered.normalizeEffort("openai", "m", "medium"); got != "medium" {
		t.Fatalf("provider bleed=%q", got)
	}
}

func TestWerkLearnedEffortsOverlayLiveChoices(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"data":[{"id":"m"}]}`)
	}))
	defer server.Close()
	sh := newSupportHarness(t)
	_, reg := (WerkBackend{modelsURL: server.URL}).registration()
	sh.runner.opts.Backends[BackendWerk] = reg
	b := reg.Backend.(WerkBackend)
	first := harnessByName(t, choicesWithPickers(t, sh.support), BackendWerk)
	if len(first.Models) != 1 || len(first.Models[0].Efforts) != 0 {
		t.Fatalf("unlearned=%+v", first.Models)
	}
	count := requests.Load()
	b.learnEfforts("", "m", []string{"high", "low", "off"})
	second := harnessByName(t, sh.support.Choices(context.Background()), BackendWerk)
	if !slices.Equal(second.Models[0].Efforts, []string{"off", "low", "high"}) || requests.Load() != count {
		t.Fatalf("learn was not immediate/memory-only: %+v requests=%d", second.Models, requests.Load())
	}
	if len(first.Models[0].Efforts) != 0 {
		t.Fatal("mutated old snapshot")
	}
	wire, err := json.Marshal(second.Models[0])
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]json.RawMessage
	json.Unmarshal(wire, &entry)
	if len(entry["efforts"]) == 0 {
		t.Fatalf("missing wire efforts: %s", wire)
	}
	b.learnEfforts("", "m", nil)
	third := harnessByName(t, sh.support.Choices(context.Background()), BackendWerk)
	if !slices.Equal(third.Models[0].Efforts, []string{"off"}) {
		t.Fatalf("unsupported should offer omit-reasoning off: %+v", third.Models)
	}
	if got := b.normalizeEffort("", "m", "off"); got != "" {
		t.Fatalf("unsupported off was sent: %q", got)
	}
}

package wsstate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStartupObservabilityDelta(t *testing.T) {
	p := StartupPhase{started: time.Unix(0, 0), finished: time.Unix(0, 12000000), before: map[string]int64{"file_io_total": 5, "file_io_stat": 3, "file_io_open": 9}, after: map[string]int64{"file_io_site:test": 99, "file_io_total": 7, "file_io_stat": 5, "file_io_open": 1}}
	var b bytes.Buffer
	p.Log(&b, "dashboard", "test")
	if strings.Contains(b.String(), "file_io_site:") {
		t.Fatal("source sites must not inflate phase summaries")
	}
	for _, want := range []string{"phase=test ms=12 file_io_total=2", "file_io_stat=2", "file_io_open=0", "file_io_atomic_replace=0"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %s: %s", want, b.String())
		}
	}
}

func TestStartupPhaseIterations(t *testing.T) {
	var zero StartupPhase
	zero.Count("ignored", 1)
	if len(zero.Iterations()) != 0 {
		t.Fatal("zero phase counted")
	}
	p := BeginStartupPhase()
	copy := p.Finish()
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); copy.Count("decoded", 1) }()
	}
	wg.Wait()
	if p.Iterations()["decoded"] != 10 {
		t.Fatal(p.Iterations())
	}
	snapshot := p.Iterations()
	snapshot["decoded"] = 100
	if p.Iterations()["decoded"] != 10 {
		t.Fatal("snapshot aliases counters")
	}
}

func TestStartupPhaseSiteDeltas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		p := BeginStartupPhase()
		if _, err := Stat(path); err != nil {
			t.Fatal(err)
		}
		p = p.Finish()
		sites := p.SiteDeltas()
		if len(sites) != 1 {
			t.Fatalf("sites=%v", sites)
		}
		for site, n := range sites {
			if !strings.Contains(site, "wsstate/startup_phase_test.go:") || !strings.HasSuffix(site, ":stat") || n != 1 {
				t.Fatal(sites)
			}
		}
	}
}

func TestStartupPhaseLogSitesCap(t *testing.T) {
	p := BeginStartupPhase()
	p = p.Finish()
	p.before = map[string]int64{}
	p.after = map[string]int64{}
	for i := range 35 {
		p.after[fmt.Sprintf("file_io_site:pkg/file:%02d:stat", i)] = int64(35 - i)
	}
	p.Count("z", 2)
	p.Count("a", 1)
	var b bytes.Buffer
	p.Log(&b, "agents", "cap")
	got := b.String()
	if !strings.Contains(got, " iter_a=1 iter_z=2 site[pkg/file:00:stat]=35") ||
		strings.Count(got, " site[") != 32 || !strings.HasSuffix(got, " sites_omitted=3\n") {
		t.Fatal(got)
	}
}

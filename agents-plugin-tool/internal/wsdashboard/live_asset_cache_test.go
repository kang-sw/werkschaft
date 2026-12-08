package wsdashboard

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestLiveAssetCacheWarmRequestsAndRecovery(t *testing.T) {
	dash, wb := devSource(t)
	f := startPageFixture(t)
	snap := wsdevassets.Current()
	var reads, templateReads atomic.Int32
	restore := wsdevassets.ObserveReads(func(rel string) {
		reads.Add(1)
		if rel == devAssetDir+"/dashboard.tmpl" {
			templateReads.Add(1)
		}
	})
	defer restore()
	const workers = 12
	var wg sync.WaitGroup
	answers := make(chan *dashboardAssets, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); a, _ := loadDashboardAssetsFor(snap); answers <- a }()
	}
	wg.Wait()
	good := <-answers
	if good == nil {
		t.Fatal("live build failed")
	}
	for i := 1; i < workers; i++ {
		if a := <-answers; a != good {
			t.Fatal("concurrent loaders did not share compiled output")
		}
	}
	if templateReads.Load() != 1 {
		t.Fatalf("template reads=%d, want one", templateReads.Load())
	}
	before := reads.Load()
	assetFileOps := func() int64 {
		var total int64
		for site, n := range wsstate.FileIOCounters() {
			if strings.HasPrefix(site, "file_io_site:wsdevassets/") {
				total += n
			}
		}
		return total
	}
	ioBefore := assetFileOps()
	for i := 0; i < 3; i++ {
		if a, err := loadDashboardAssetsFor(snap); err != nil || a != good {
			t.Fatalf("warm assets=%p, %v", a, err)
		}
		if _, err := wswhiteboard.PageAssetsFor(snap); err != nil {
			t.Fatal(err)
		}
		if _, _, err := wswhiteboard.PageScriptFragmentsFor(snap); err != nil {
			t.Fatal(err)
		}
	}
	if delta := assetFileOps() - ioBefore; delta != 0 {
		t.Fatalf("warm loaders performed %d file operations", delta)
	}
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	for i := 0; i < 2; i++ {
		for _, route := range []string{"/s/livesession?frame=1", "/s/livesession/fragment", "/s/" + good.data.FrameCSSFile, "/s/" + good.data.StageWindowFile} {
			if w := serve(f.d, local, http.MethodGet, route, ""); w.Code != 200 {
				t.Fatalf("warm %s = %d", route, w.Code)
			}
		}
	}
	if reads.Load() != before {
		t.Fatalf("warm HTTP requests read %d live files", reads.Load()-before)
	}
	editFile(t, dash("dashboard.css"), "{", "{/*revision-cache*/")
	next := wsdevassets.Current()
	updated, err := loadDashboardAssetsFor(next)
	if err != nil || next == snap || next.Revision <= snap.Revision || updated.data.ID == good.data.ID || !strings.Contains(string(updated.data.CSS), "revision-cache") {
		t.Fatalf("edit not served: revision=%d err=%v", next.Revision, err)
	}
	path := dash("dashboard.tmpl")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLiveAsset(t, path, []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := wsdevassets.Current()
	if a, err := loadDashboardAssetsFor(broken); err != nil || a != updated {
		t.Fatalf("lost last-good dashboard: %p %v", a, err)
	}
	if w := serve(f.d, local, http.MethodGet, "/dev/ems", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Last live build error") {
		t.Fatal("recovery did not expose failed edit")
	}
	if err := writeLiveAsset(t, path, source, 0o644); err != nil {
		t.Fatal(err)
	}
	if a, err := loadDashboardAssetsFor(wsdevassets.Current()); err != nil || a.data.ID != updated.data.ID {
		t.Fatalf("fixed edit did not recover: %v", err)
	}
	// Whiteboard failures also keep their compiled topic templates and report
	// the error through the independent EMS page.
	if err := writeLiveAsset(t, wb("page.tmpl"), []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wswhiteboard.PageAssetsFor(wsdevassets.Current()); err != nil {
		t.Fatalf("lost last-good whiteboard: %v", err)
	}
	if w := serve(f.d, local, http.MethodGet, "/dev/ems", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Last live build error") {
		t.Fatal("whiteboard error missing from EMS")
	}
}

func TestLiveGeneratedAssetCache(t *testing.T) {
	dash, _ := devSource(t)
	const module = "cache-probe.mjs"
	if err := writeLiveAsset(t, dash("generated/"+module), []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := wsdevassets.Current()
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	first, err := generatedAssetFor(snap, module)
	if err != nil || string(first) != "first" {
		t.Fatalf("first module = %q %v", first, err)
	}
	first[0] = 'X'
	for i := 0; i < 3; i++ {
		raw, err := generatedAssetFor(snap, module)
		if err != nil || string(raw) != "first" {
			t.Fatalf("warm module = %q %v", raw, err)
		}
	}
	if reads.Load() != 1 {
		t.Fatalf("unchanged generated module reads=%d, want one", reads.Load())
	}
	if err := writeLiveAsset(t, dash("generated/"+module), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := generatedAssetFor(wsdevassets.Current(), module)
	if err != nil || string(raw) != "second" || reads.Load() != 2 {
		t.Fatalf("edited module = %q %v; reads=%d", raw, err, reads.Load())
	}
	if raw, err := generatedAssetFor(snap, module); err != nil || string(raw) != "first" {
		t.Fatal("new revision mutated captured module bytes")
	}
}

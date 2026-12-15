//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type railHistoryBrowserSeed struct {
	id         string
	label      string
	bucket     string
	activityMS int64
	loc        wsmeta.ArchiveLocation
	transcript string
}

type railHistoryBrowserFixture struct {
	t       *testing.T
	dir     string
	project string
	src     *pageFake
	rt      *archiveRuntimeFake
	d       *Daemon
	base    string
	ctrlURL string
}

func prepareBrowserEnv(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if origHome := os.Getenv("HOME"); origHome != "" {
			var cached string
			if runtime.GOOS == "darwin" {
				cached = filepath.Join(origHome, "Library", "Caches", "ms-playwright")
			} else {
				cached = filepath.Join(origHome, ".cache", "ms-playwright")
			}
			if info, statErr := os.Stat(cached); statErr == nil && info.IsDir() {
				t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cached)
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	return node
}

func startRailHistoryBrowserFixture(t *testing.T, hotIDs []string, cold []railHistoryBrowserSeed) *railHistoryBrowserFixture {
	t.Helper()
	dir, root := t.TempDir(), t.TempDir()
	project := filepath.Join(root, "devenv")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	src := newPageFake()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	for i, id := range hotIDs {
		at := now.Add(-time.Duration(i+1) * time.Minute)
		reg := Registration{
			ReplyID:        id,
			Project:        project,
			Harness:        "claude",
			Hosted:         true,
			RegisteredAt:   stampFor(at),
			HeartbeatAt:    stampFor(time.Now()),
			HostStopped:    true,
			HostExitReason: "stop",
		}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		if err := writeSessionLabel(SessionDir(dir, id), "Hot "+id); err != nil {
			t.Fatal(err)
		}
		snap := &wslive.Snapshot{
			SchemaVersion: 1,
			ReplyID:       id,
			Adapter:       "claude",
			UpdatedAt:     time.Now().UnixMilli(),
			HeartbeatMs:   3600000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		}
		writeSnapshot(t, dir, id, snap)
		src.putPage(id, PageContent{})
		src.set(id, SessionData{Fingerprint: at.String(), SnapshotUpdatedAt: at})
	}

	// Pre-seed archived catalog rows + archive directories in SQLite before daemon start.
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		_ = store.Close()
		t.Fatalf("wsmeta.Cutover: %v", err)
	}
	rows := make([]wsmeta.CatalogRow, 0, len(cold))
	for _, c := range cold {
		loc := c.loc
		if loc == "" {
			loc = wsmeta.ArchiveArchived
		}
		coldDir := ArchivedSessionDir(dir, c.bucket, c.id)
		if err := os.MkdirAll(coldDir, 0o700); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		at := time.UnixMilli(c.activityMS).UTC()
		reg := Registration{
			ReplyID:        c.id,
			Project:        project,
			Harness:        "claude",
			Hosted:         true,
			RegisteredAt:   stampFor(at),
			HeartbeatAt:    stampFor(at),
			HostStopped:    true,
			HostExitReason: "stop",
		}
		regRaw, _ := json.Marshal(reg)
		if err := os.WriteFile(filepath.Join(coldDir, registrationFileName), regRaw, 0o600); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		if c.label != "" {
			if err := writeSessionLabel(coldDir, c.label); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
		}
		if c.transcript != "" {
			if err := wslive.AppendRing(wslive.RingDir(coldDir), []wslive.RingEntry{{Kind: wslive.RingReply, Text: c.transcript}}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
		}
		src.putPage(c.id, PageContent{})
		if loc == wsmeta.ArchiveConflict {
			// Conflict rows have both an archived dir and a hot registration dir.
			if err := WriteRegistration(dir, reg); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, c.id)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "hot conflict copy"}}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
		}
		sessRaw, _ := json.Marshal(Session{
			Registration: reg,
			Label:        c.label,
			Lifecycle:    SessionArchived,
		})
		rows = append(rows, wsmeta.CatalogRow{
			ReplyID:         c.id,
			Location:        loc,
			BucketDate:      c.bucket,
			ArchiveActivity: c.activityMS,
			DateSource:      "activity",
			RowJSON:         sessRaw,
		})
	}
	ctx := context.Background()
	for start := 0; start < len(rows); start += 500 {
		end := min(start+500, len(rows))
		var mig *wsmeta.ArchiveMigration
		if end == len(rows) {
			mig = &wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}
		}
		if _, err := store.CatalogPutBatchSeq(ctx, rows[start:end], mig); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if len(rows) == 0 {
		if err := store.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if err := store.CatalogPutHot(ctx, nil, nil, nil, &wsmeta.HotBackfill{Version: archiveBackfillVersion, Complete: true}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	rt := &archiveRuntimeFake{}
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.noGitBadge = true
		o.ArchiveRuntime = rt
	})
	base := endpointURL(d.Endpoint(), "")
	if u, err := url.Parse(base); err != nil || u.Port() == "29417" {
		t.Fatal("fixture must use an ephemeral port, never the shared daemon port")
	}

	wstestutil.Wait(t, "browser fixture hot sessions indexed and archive classified", func() (bool, string) {
		if !d.Index().Loaded() {
			return false, "index not loaded"
		}
		if !d.archive.classified.Load() {
			return false, "archive not classified"
		}
		for _, id := range hotIDs {
			if _, ok := d.Index().Session(id); !ok {
				return false, fmt.Sprintf("hot session %s not indexed", id)
			}
		}
		return true, ""
	})

	f := &railHistoryBrowserFixture{
		t:       t,
		dir:     dir,
		project: project,
		src:     src,
		rt:      rt,
		d:       d,
		base:    base,
	}

	var mu sync.Mutex
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/stats":
			d.archive.coldReads.mu.Lock()
			coldLoads := d.archive.coldReads.loads
			d.archive.coldReads.mu.Unlock()
			rt.mu.Lock()
			adopted := append([]string(nil), rt.adopted...)
			detached := append([]string(nil), rt.detached...)
			rt.mu.Unlock()
			if adopted == nil {
				adopted = []string{}
			}
			if detached == nil {
				detached = []string{}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"coldReaderCalls":   d.archive.coldReaderCalls.Load(),
				"coldReadsLoads":    coldLoads,
				"registrationReads": d.archive.registrationReads.Load(),
				"factsCollected":    d.archive.factsCollected.Load(),
				"sessionsCalls":     d.index.sessionsCalls.Load(),
				"adopted":           adopted,
				"detached":          detached,
				"railRenders":       d.stats.RailRenders.Load(),
			})
		case "/indexing":
			on := r.URL.Query().Get("on") == "1"
			d.archive.classified.Store(!on)
			mig := wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}
			if on {
				mig = wsmeta.ArchiveMigration{Phase: "classify", Classified: false, Complete: false}
			}
			if err := d.meta.PutArchiveMigration(r.Context(), mig); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/hot-update":
			id := r.URL.Query().Get("id")
			label := r.URL.Query().Get("label")
			if err := d.setSessionLabel(id, label); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			src.set(id, SessionData{Fingerprint: "sse-" + label, SnapshotUpdatedAt: time.Now()})
			d.index.RefreshSession(id)
			w.WriteHeader(http.StatusNoContent)
		case "/promote":
			id := r.URL.Query().Get("id")
			payload, _ := json.Marshal(metaSessionPromoteRequest{ReplyID: id})
			req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, base+MetaSessionPromotePath, bytes.NewReader(payload))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
			req.Header.Set("Content-Type", "application/json")
			client := testClient()
			resp, err := client.Do(req)
			client.CloseIdleConnections()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				http.Error(w, fmt.Sprintf("promote status %d", resp.StatusCode), http.StatusInternalServerError)
				return
			}
			// Also populate src page content so the promoted hot row renders smoothly.
			src.putPage(id, PageContent{})
			src.set(id, SessionData{Fingerprint: "promoted-" + id, SnapshotUpdatedAt: time.Now()})
			w.WriteHeader(http.StatusNoContent)
		case "/archive-new":
			id := r.URL.Query().Get("id")
			bucket := r.URL.Query().Get("bucket")
			label := r.URL.Query().Get("label")
			actMS, err := strconv.ParseInt(r.URL.Query().Get("act"), 10, 64)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			coldDir := ArchivedSessionDir(dir, bucket, id)
			if err := os.MkdirAll(coldDir, 0o700); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			reg := Registration{
				ReplyID:        id,
				Project:        project,
				Harness:        "claude",
				Hosted:         true,
				RegisteredAt:   stampFor(time.UnixMilli(actMS).UTC()),
				HeartbeatAt:    stampFor(time.UnixMilli(actMS).UTC()),
				HostStopped:    true,
				HostExitReason: "stop",
			}
			regRaw, _ := json.Marshal(reg)
			if err := os.WriteFile(filepath.Join(coldDir, registrationFileName), regRaw, 0o600); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if err := writeSessionLabel(coldDir, label); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			sessRaw, _ := json.Marshal(Session{Registration: reg, Label: label, Lifecycle: SessionArchived})
			row := wsmeta.CatalogRow{
				ReplyID:         id,
				Location:        wsmeta.ArchiveArchived,
				BucketDate:      bucket,
				ArchiveActivity: actMS,
				DateSource:      "activity",
				RowJSON:         sessRaw,
			}
			if err := d.meta.ArchiveBegin(r.Context(), []wsmeta.ArchiveIntent{{
				ReplyID: id, GroupID: "ctrl-" + id, Op: "archive",
				Src: "sessions/" + id, Dst: "sessions-archive/" + bucket + "/" + id, BucketDate: bucket, CreatedAt: actMS,
			}}, nil); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			seq, err := d.meta.ArchiveCommit(r.Context(), "ctrl-"+id, []wsmeta.CatalogRow{row})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			d.archive.raiseSeqHigh(seq)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ctrl.Close)
	f.ctrlURL = ctrl.URL
	return f
}

func makeDescendingColdSeeds(n int) []railHistoryBrowserSeed {
	buckets := []string{"20261212", "20261211", "20261210"}
	baseDay := time.Date(2026, 12, 12, 23, 0, 0, 0, time.UTC)
	out := make([]railHistoryBrowserSeed, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("histrow%04d", n-i)
		bucketIdx := (i * len(buckets)) / n
		if bucketIdx >= len(buckets) {
			bucketIdx = len(buckets) - 1
		}
		act := baseDay.Add(-time.Duration(i+1) * time.Minute).UnixMilli()
		out[i] = railHistoryBrowserSeed{
			id:         id,
			label:      fmt.Sprintf("Archived %04d", n-i),
			bucket:     buckets[bucketIdx],
			activityMS: act,
			loc:        wsmeta.ArchiveArchived,
		}
	}
	return out
}

func runBrowserScenario(t *testing.T, node, scenario string, f *railHistoryBrowserFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/rail-history.browser.cjs", scenario, f.base, f.ctrlURL)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium rail-history %s: %v", scenario, err)
	}
}

func TestRailHistoryBrowser(t *testing.T) {
	node := prepareBrowserEnv(t)

	t.Run("FirstPagePaginationDedupRetryAndIndexing", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, makeDescendingColdSeeds(115))
		runBrowserScenario(t, node, "FirstPagePaginationDedupRetryAndIndexing", f)
	})

	t.Run("AppendOnlyDomPatching", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01", "hotmain02"}, makeDescendingColdSeeds(110))
		runBrowserScenario(t, node, "AppendOnlyDomPatching", f)
	})

	t.Run("ResidencyCapProtectionGapReloadAndLedger", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, makeDescendingColdSeeds(320))
		runBrowserScenario(t, node, "ResidencyCapProtectionGapReloadAndLedger", f)
	})

	t.Run("DeepLinkReadOnlyInShellAndNoHydration", func(t *testing.T) {
		baseMS := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC).UnixMilli()
		cold := []railHistoryBrowserSeed{
			{id: "coldclick02", label: "Cold Click", bucket: "20261212", activityMS: baseMS, loc: wsmeta.ArchiveArchived, transcript: "cold click transcript"},
			{id: "coldconf03", label: "Cold Conflict", bucket: "20261212", activityMS: baseMS - 60000, loc: wsmeta.ArchiveConflict, transcript: "cold conflict transcript"},
			{id: "colddeep01", label: "Cold Deep", bucket: "20261210", activityMS: baseMS - 120000, loc: wsmeta.ArchiveArchived, transcript: "cold deep transcript"},
		}
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, cold)
		runBrowserScenario(t, node, "DeepLinkReadOnlyInShellAndNoHydration", f)
	})

	t.Run("PromoteSSEResilienceAndSinceCatchup", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, makeDescendingColdSeeds(120))
		runBrowserScenario(t, node, "PromoteSSEResilienceAndSinceCatchup", f)
	})

	t.Run("KeyboardNavigationAndFocus", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, makeDescendingColdSeeds(110))
		runBrowserScenario(t, node, "KeyboardNavigationAndFocus", f)
	})

	t.Run("EmptyArchiveThenSinceInsert", func(t *testing.T) {
		f := startRailHistoryBrowserFixture(t, []string{"hotmain01"}, nil)
		runBrowserScenario(t, node, "EmptyArchiveThenSinceInsert", f)
	})
}

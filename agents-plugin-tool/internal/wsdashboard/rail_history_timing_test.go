//go:build timing

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type railHistoryScaleResult struct {
	coldCount        int
	startup          time.Duration
	railRender       time.Duration
	firstPage        time.Duration
	deepPage         time.Duration
	sinceQuery       time.Duration
	expiryPass       time.Duration
	candidatesRead   int64
	factsCollected   int64
	dirsTouched      int64
	deleted          int
	sessionsCalls    int64
	heapInuseBefore  uint64
	heapInuseAfter   uint64
	heapInuseDeltaMB float64
	peakHeapInuse    uint64
	sysBefore        uint64
	sysAfter         uint64
	peakSys          uint64
}

func sampleMemStats(peakHeap, peakSys *uint64) runtime.MemStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapInuse > *peakHeap {
		*peakHeap = m.HeapInuse
	}
	if m.Sys > *peakSys {
		*peakSys = m.Sys
	}
	return m
}

func measureRailHistoryScale(t *testing.T, hotCount, coldCount int) railHistoryScaleResult {
	t.Helper()
	dir, root := t.TempDir(), t.TempDir()
	project := filepath.Join(root, "devenv")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	src := newPageFake()
	now := time.Now().UTC()

	for i := 0; i < hotCount; i++ {
		id := fmt.Sprintf("hot%03d", i)
		at := now.Add(-time.Duration(i+1) * time.Minute)
		reg := Registration{
			ReplyID:        id,
			Project:        project,
			Harness:        "claude",
			Hosted:         true,
			RegisteredAt:   stampFor(at),
			HeartbeatAt:    stampFor(now),
			HostStopped:    true,
			HostExitReason: "stop",
		}
		shadowOK(t, WriteRegistration(dir, reg))
		shadowOK(t, writeSessionLabel(SessionDir(dir, id), "Hot "+id))
		snap := &wslive.Snapshot{
			SchemaVersion: 1,
			ReplyID:       id,
			Adapter:       "claude",
			UpdatedAt:     now.UnixMilli(),
			HeartbeatMs:   3600000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		}
		writeSnapshot(t, dir, id, snap)
		src.putPage(id, PageContent{})
		src.set(id, SessionData{Fingerprint: at.String(), SnapshotUpdatedAt: at})
	}

	store, err := wsmeta.Open(dir, wsmeta.Options{})
	shadowOK(t, err)
	_, err = store.Cutover(context.Background(), wsmeta.CutoverOptions{})
	shadowOK(t, err)

	ctx := context.Background()
	expiredBasisBase := now.Add(-RegistryRetention - 48*time.Hour)
	recentBasisBase := now.Add(-24 * time.Hour)
	const expiredSeedCount = 32
	var deepCursorRow wsmeta.CatalogRow
	deepIndex := int(float64(coldCount) * 0.90)

	rows := make([]wsmeta.CatalogRow, 0, coldCount)
	for i := 0; i < coldCount; i++ {
		id := fmt.Sprintf("cold%05d", i)
		var bucket string
		var basis time.Time
		if i < expiredSeedCount {
			bucket = expiredBasisBase.Format("20060102")
			basis = expiredBasisBase.Add(time.Duration(i) * time.Second)
		} else {
			dayOffset := (i - expiredSeedCount) % 30
			basis = recentBasisBase.Add(-time.Duration(dayOffset)*24*time.Hour - time.Duration(i)*time.Millisecond)
			bucket = basis.UTC().Format("20060102")
		}
		reg := Registration{
			ReplyID:      id,
			Project:      project,
			Harness:      "claude",
			EndedAt:      basis.UTC().Format(time.RFC3339),
			RegisteredAt: basis.Add(-time.Hour).UTC().Format(time.RFC3339),
		}
		sessRaw, _ := json.Marshal(Session{Registration: reg, Label: "Cold " + id, Lifecycle: SessionArchived})
		if i < expiredSeedCount {
			coldDir := ArchivedSessionDir(dir, bucket, id)
			shadowOK(t, os.MkdirAll(coldDir, 0o700))
			regRaw, _ := json.Marshal(reg)
			shadowOK(t, os.WriteFile(filepath.Join(coldDir, registrationFileName), regRaw, 0o600))
		}
		row := wsmeta.CatalogRow{
			ReplyID:         id,
			Location:        wsmeta.ArchiveArchived,
			BucketDate:      bucket,
			ArchiveActivity: basis.UnixMilli(),
			DateSource:      "activity",
			Tier:            2,
			ExpiryClass:     "ended_cli",
			ExpiryBasisAt:   basis.UnixMilli(),
			RowJSON:         sessRaw,
			UpdatedAt:       now.UnixMilli(),
		}
		rows = append(rows, row)
	}
	for start := 0; start < len(rows); start += 1000 {
		end := min(start+1000, len(rows))
		var mig *wsmeta.ArchiveMigration
		if end == len(rows) {
			mig = &wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}
		}
		_, err = store.CatalogPutBatchSeq(ctx, rows[start:end], mig)
		shadowOK(t, err)
	}
	shadowOK(t, store.CatalogPutHot(ctx, nil, nil, nil, &wsmeta.HotBackfill{Version: archiveBackfillVersion, Complete: true}))

	// Drop seeding slice before capturing baseline HeapInuse.
	rows = nil

	// Find exact row at ~90% catalog order via a keyset walk in batches of 500
	// before timing starts so the deep-page request targets a real deep cursor.
	var cur *wsmeta.CatalogCursor
	walked := 0
	for walked < deepIndex {
		pageLimit := min(500, deepIndex-walked)
		pageRows, err := store.CatalogPage(ctx, cur, pageLimit)
		shadowOK(t, err)
		if len(pageRows) == 0 {
			break
		}
		deepCursorRow = pageRows[len(pageRows)-1]
		cur = &wsmeta.CatalogCursor{
			BucketDate:      deepCursorRow.BucketDate,
			ArchiveActivity: deepCursorRow.ArchiveActivity,
			ReplyID:         deepCursorRow.ReplyID,
		}
		walked += len(pageRows)
	}
	shadowOK(t, store.Close())

	runtime.GC()
	runtime.GC()
	var peakHeap, peakSys uint64
	memBefore := sampleMemStats(&peakHeap, &peakSys)

	rt := newExpiryTestRuntime()
	startAt := time.Now()
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.noGitBadge = true
		o.Agents = rt
		o.ArchiveRuntime = rt
		o.Support = rt
	})
	<-d.InitialRefreshDone()
	waitFor(t, "timing daemon rail ready and archive classified", func() bool {
		return d.Index().Loaded() && d.archive.classified.Load()
	})
	startupWall := time.Since(startAt)

	base := endpointURL(d.Endpoint(), "")
	if u, err := url.Parse(base); err != nil || u.Port() == "29417" {
		t.Fatal("timing fixture must use ephemeral port")
	}

	// 1. Rail render latency at fixed hot count.
	railStart := time.Now()
	railRes := d.railSource(d.pagesIn("en"), "en", "").render(nil)
	railRenderWall := time.Since(railStart)
	if !railRes.ok {
		t.Fatal("rail render failed")
	}
	sampleMemStats(&peakHeap, &peakSys)

	// 2. /rail/history first page latency.
	firstStart := time.Now()
	resp, body := railHistoryGET(t, base+railHistoryPath+"?limit=50", nil)
	firstPageWall := time.Since(firstStart)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first page status %d: %s", resp.StatusCode, body)
	}
	var p1 railHistoryPage
	shadowOK(t, json.Unmarshal(body, &p1))
	if p1.State != railHistoryStateOK || len(p1.Rows) != 50 {
		t.Fatalf("unexpected first page: state=%s len=%d", p1.State, len(p1.Rows))
	}

	// 3. /rail/history deep page latency (~90% depth via keyset cursor).
	deepTok := encodeRailHistoryCursor(wsmeta.CatalogCursor{
		BucketDate:      deepCursorRow.BucketDate,
		ArchiveActivity: deepCursorRow.ArchiveActivity,
		ReplyID:         deepCursorRow.ReplyID,
	})
	deepStart := time.Now()
	resp, body = railHistoryGET(t, base+railHistoryPath+"?limit=50&cursor="+deepTok, nil)
	deepPageWall := time.Since(deepStart)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deep page status %d: %s", resp.StatusCode, body)
	}
	var pDeep railHistoryPage
	shadowOK(t, json.Unmarshal(body, &pDeep))
	wantDeep := min(50, coldCount-deepIndex)
	if pDeep.State != railHistoryStateOK || len(pDeep.Rows) != wantDeep {
		t.Fatalf("unexpected deep page: state=%s len=%d want=%d", pDeep.State, len(pDeep.Rows), wantDeep)
	}

	// 4. /rail/history?since=<seq> latency after a single archival delta.
	prevSeq := p1.Seq
	deltaRow := railHistoryCatalogRow("sinceadd01", "Since Delta", project, now.Format("20060102"), now.UnixMilli(), wsmeta.ArchiveArchived)
	newSeq, err := d.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{deltaRow}, nil)
	shadowOK(t, err)
	d.archive.raiseSeqHigh(newSeq)

	sinceStart := time.Now()
	resp, body = railHistoryGET(t, fmt.Sprintf("%s%s?since=%d&limit=50", base, railHistoryPath, prevSeq), nil)
	sinceWall := time.Since(sinceStart)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("since status %d: %s", resp.StatusCode, body)
	}
	var pSince railHistorySince
	shadowOK(t, json.Unmarshal(body, &pSince))
	if pSince.State != railHistoryStateOK || len(pSince.Rows) != 1 || pSince.Rows[0].ID != "sinceadd01" {
		t.Fatalf("unexpected since response: %+v", pSince)
	}
	sampleMemStats(&peakHeap, &peakSys)

	// 5. One expiry pass wall time and bounded counters.
	d.archive.expiryCandidatesRead.Store(0)
	d.archive.expiryFactsCollected.Store(0)
	d.archive.expiryDirsTouched.Store(0)
	d.archive.expiryDeleted.Store(0)
	d.index.sessionsCalls.Store(0)
	d.archive.expiryCursor = nil

	expiryStart := time.Now()
	del, err := d.archive.expiryPass(ctx)
	expiryWall := time.Since(expiryStart)
	shadowOK(t, err)

	candidatesRead := d.archive.expiryCandidatesRead.Load()
	factsCollected := d.archive.expiryFactsCollected.Load()
	dirsTouched := d.archive.expiryDirsTouched.Load()
	sessionsCalls := d.index.sessionsCalls.Load()
	sampleMemStats(&peakHeap, &peakSys)

	runtime.GC()
	memAfter := sampleMemStats(&peakHeap, &peakSys)
	deltaMB := float64(int64(memAfter.HeapInuse)-int64(memBefore.HeapInuse)) / (1024 * 1024)

	// Generous ceilings & strict boundedness assertions.
	if candidatesRead <= 0 || candidatesRead > archiveExpiryScanBudget {
		t.Fatalf("cold=%d expiryCandidatesRead=%d, want 1..%d", coldCount, candidatesRead, archiveExpiryScanBudget)
	}
	if del != archiveExpiryDelBudget {
		t.Fatalf("cold=%d expiryPass deleted=%d, want %d", coldCount, del, archiveExpiryDelBudget)
	}
	if dirsTouched <= 0 || dirsTouched > archiveExpiryScanBudget {
		t.Fatalf("cold=%d dirsTouched=%d, want 1..%d", coldCount, dirsTouched, archiveExpiryScanBudget)
	}
	if sessionsCalls != 0 {
		t.Fatalf("cold=%d Index.Sessions() calls=%d, want 0", coldCount, sessionsCalls)
	}
	if startupWall > 15*time.Second || railRenderWall > time.Second || firstPageWall > time.Second || deepPageWall > time.Second || sinceWall > time.Second || expiryWall > 3*time.Second {
		t.Fatalf("cold=%d latency ceiling exceeded: startup=%s rail=%s p1=%s deep=%s since=%s expiry=%s",
			coldCount, startupWall, railRenderWall, firstPageWall, deepPageWall, sinceWall, expiryWall)
	}

	return railHistoryScaleResult{
		coldCount:        coldCount,
		startup:          startupWall,
		railRender:       railRenderWall,
		firstPage:        firstPageWall,
		deepPage:         deepPageWall,
		sinceQuery:       sinceWall,
		expiryPass:       expiryWall,
		candidatesRead:   candidatesRead,
		factsCollected:   factsCollected,
		dirsTouched:      dirsTouched,
		deleted:          del,
		sessionsCalls:    sessionsCalls,
		heapInuseBefore:  memBefore.HeapInuse,
		heapInuseAfter:   memAfter.HeapInuse,
		heapInuseDeltaMB: deltaMB,
		peakHeapInuse:    peakHeap,
		sysBefore:        memBefore.Sys,
		sysAfter:         memAfter.Sys,
		peakSys:          peakSys,
	}
}

// TestRailHistoryPhase2ScaleTiming compares startup, rail render, /rail/history
// first/deep/since queries, one expiry pass, and HeapInuse/Sys across 7,515 and
// 20,000 cold catalog rows at a fixed 50-hot-session working set, after an
// unmeasured warm-up run so global template/asset/allocator init is excluded.
func TestRailHistoryPhase2ScaleTiming(t *testing.T) {
	t.Run("warmup", func(t *testing.T) {
		_ = measureRailHistoryScale(t, 10, 600)
	})
	const fixedHot = 50
	for _, coldCount := range []int{7515, 20000} {
		t.Run(fmt.Sprintf("cold_%d", coldCount), func(t *testing.T) {
			r := measureRailHistoryScale(t, fixedHot, coldCount)
			const mb = 1024 * 1024
			t.Logf(
				"scale hot=%d cold=%d | startup=%s rail_render=%s first_page=%s deep_page=%s since=%s expiry=%s | candidates_read=%d facts=%d dirs_touched=%d deleted=%d index_sessions_calls=%d | heap_before_mb=%.2f heap_after_mb=%.2f heap_delta_mb=%.2f peak_heap_mb=%.2f | sys_before_mb=%.2f sys_after_mb=%.2f peak_sys_mb=%.2f",
				fixedHot, r.coldCount, r.startup, r.railRender, r.firstPage, r.deepPage, r.sinceQuery, r.expiryPass,
				r.candidatesRead, r.factsCollected, r.dirsTouched, r.deleted, r.sessionsCalls,
				float64(r.heapInuseBefore)/mb, float64(r.heapInuseAfter)/mb, r.heapInuseDeltaMB, float64(r.peakHeapInuse)/mb,
				float64(r.sysBefore)/mb, float64(r.sysAfter)/mb, float64(r.peakSys)/mb,
			)
		})
	}
}

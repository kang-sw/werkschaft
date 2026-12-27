//go:build timing

package wsrationale

import (
	"context"
	"os"
	"runtime"
	"runtime/metrics"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// TestMeasureUncachedScanSplit reports the uncached pathless scan cost split
// into the git walk, the ticket scan, and record build + assemble (BM25) for
// the repository at WS_RATIONALE_MEASURE_ROOT. It never asserts a duration.
func TestMeasureUncachedScanSplit(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	prev := scanTimeout
	scanTimeout = 0 // measure the whole walk, not the 20s guard
	t.Cleanup(func() { scanTimeout = prev })
	runner := wsgit.ExecRunner{}
	for run := 1; run <= 3; run++ {
		start := time.Now()
		commits, truncated, err := scanCommits(context.Background(), runner, root, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		gitDur := time.Since(start)
		start = time.Now()
		tickets, err := scanTickets(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		ticketDur := time.Since(start)
		start = time.Now()
		records, err := buildRecords(context.Background(), commits, tickets)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := assemble(context.Background(), records, Options{Query: "cache sqlite rationale"}, "", ""); err != nil {
			t.Fatal(err)
		}
		assembleDur := time.Since(start)
		t.Logf("run %d: git_walk=%s commits=%d truncated=%v scan_tickets=%s tickets=%d build+assemble(bm25)=%s records=%d",
			run, gitDur, len(commits), truncated, ticketDur, len(tickets), assembleDur, len(records))
	}
}

func readMetricsHeap() (heapObj, totalAlloc uint64) {
	s := [2]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
	}
	metrics.Read(s[:])
	return s[0].Value.Uint64(), s[1].Value.Uint64()
}

func settleMetricsHeap() (heapObj, totalAlloc uint64) {
	runtime.GC()
	runtime.GC()
	return readMetricsHeap()
}

// TestMeasureCorpusBuildBreakout breaks out digestTicketFiles, digestCommits,
// readTicketFiles, parseLiveTickets, buildRecords, newBM25, and retained corpusCacheEntry
// post-GC live heap vs corpusEntrySize on WS_RATIONALE_MEASURE_ROOT.
func TestMeasureCorpusBuildBreakout(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	prev := scanTimeout
	scanTimeout = 0
	t.Cleanup(func() { scanTimeout = prev })
	ctx := context.Background()
	runner := wsgit.ExecRunner{}

	commits, truncated, err := scanCommits(ctx, runner, root, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("git_scan: commits=%d truncated=%v", len(commits), truncated)

	h0, a0 := settleMetricsHeap()
	t0 := time.Now()
	liveTickets, err := readTicketFiles(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	readDur := time.Since(t0)
	h1, a1 := settleMetricsHeap()
	var rawTicketBytes int64
	for _, tk := range liveTickets {
		rawTicketBytes += int64(len(tk.body))
	}
	t.Logf("readTicketFiles: files=%d raw_bytes=%.2fMiB wall=%s alloc=%.2fMiB retained=%.2fMiB",
		len(liveTickets), float64(rawTicketBytes)/(1<<20), readDur, float64(a1-a0)/(1<<20), float64(int64(h1)-int64(h0))/(1<<20))

	_, a2 := settleMetricsHeap()
	t1 := time.Now()
	parsed, err := parseLiveTicketsCtx(ctx, liveTickets)
	if err != nil {
		t.Fatal(err)
	}
	parseDur := time.Since(t1)
	_, a3 := settleMetricsHeap()
	t.Logf("parseLiveTicketsCtx: tickets=%d wall=%s alloc=%.2fMiB", len(parsed), parseDur, float64(a3-a2)/(1<<20))

	hDig0, aDig0 := settleMetricsHeap()
	tDig := time.Now()
	ticketSum, err := digestTicketFiles(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	digDur := time.Since(tDig)
	hDig1, aDig1 := settleMetricsHeap()
	t.Logf("digestTicketFiles: files=%d raw_bytes=%.2fMiB wall=%s alloc=%.2fMiB retained=%.2fMiB",
		ticketSum.count, float64(ticketSum.totalBytes)/(1<<20), digDur, float64(aDig1-aDig0)/(1<<20), float64(int64(hDig1)-int64(hDig0))/(1<<20))

	truncatedAt := 0
	if truncated {
		truncatedAt = scanCap
	}
	_, aDig2 := settleMetricsHeap()
	tDig = time.Now()
	commitDig, err := digestCommits(ctx, commits, truncatedAt)
	if err != nil {
		t.Fatal(err)
	}
	digDur = time.Since(tDig)
	_, aDig3 := settleMetricsHeap()
	t.Logf("digestCommits: commits=%d wall=%s alloc=%.2fMiB", len(commits), digDur, float64(aDig3-aDig2)/(1<<20))

	hRec0, aRec0 := settleMetricsHeap()
	tRec := time.Now()
	records, err := buildRecords(ctx, commits, parsed)
	if err != nil {
		t.Fatal(err)
	}
	recDur := time.Since(tRec)
	hRec1, aRec1 := settleMetricsHeap()
	var commitRecCount, ticketRecCount int
	var commitTextBytes, ticketTextBytes, commitPathBytes, ticketPathBytes int64
	seenPaths := map[stringSlice]bool{}
	uniqPathStrs := map[string]struct{}{}
	for _, r := range records {
		if r.Kind == "commit" {
			commitRecCount++
			commitTextBytes += int64(len(r.Text) + len(r.Subject))
		} else {
			ticketRecCount++
			ticketTextBytes += int64(len(r.Text) + len(r.Subject))
		}
		if len(r.Paths) > 0 {
			id := sliceID(r.Paths)
			if !seenPaths[id] {
				seenPaths[id] = true
				for _, p := range r.Paths {
					uniqPathStrs[p] = struct{}{}
					if r.Kind == "commit" {
						commitPathBytes += int64(len(p)) + 16
					} else {
						ticketPathBytes += int64(len(p)) + 16
					}
				}
			}
		}
	}
	var uniqPathBytes int64
	for p := range uniqPathStrs {
		uniqPathBytes += int64(len(p))
	}
	t.Logf("buildRecords: records=%d (commit=%d ticket=%d) wall=%s alloc=%.2fMiB retained=%.2fMiB text(commit=%.2fMiB ticket=%.2fMiB) paths(commit=%.2fMiB ticket=%.2fMiB uniq=%d/%.2fMiB)",
		len(records), commitRecCount, ticketRecCount, recDur, float64(aRec1-aRec0)/(1<<20), float64(int64(hRec1)-int64(hRec0))/(1<<20),
		float64(commitTextBytes)/(1<<20), float64(ticketTextBytes)/(1<<20),
		float64(commitPathBytes)/(1<<20), float64(ticketPathBytes)/(1<<20),
		len(uniqPathStrs), float64(uniqPathBytes)/(1<<20))

	hBm0, aBm0 := settleMetricsHeap()
	tBm := time.Now()
	stats, err := newBM25(ctx, records)
	if err != nil {
		t.Fatal(err)
	}
	bmDur := time.Since(tBm)
	hBm1, aBm1 := settleMetricsHeap()
	t.Logf("newBM25: terms=%d wall=%s alloc=%.2fMiB retained=%.2fMiB bm25Size=%.2fMiB",
		len(stats.idf), bmDur, float64(aBm1-aBm0)/(1<<20), float64(int64(hBm1)-int64(hBm0))/(1<<20), float64(bm25Size(stats))/(1<<20))
	runtime.KeepAlive(stats)
	runtime.KeepAlive(records)
	runtime.KeepAlive(parsed)
	stats = bm25{}
	records = nil
	parsed = nil

	// Retained buildCorpus entry alone (inputs dropped after build).
	hBase, aBase := settleMetricsHeap()
	key := corpusCacheKey{root: root, scanCap: scanCap}
	tBuild := time.Now()
	entry, err := buildCorpus(ctx, corpusInputs{
		key: key, commits: commits, truncatedAt: truncatedAt, commitDigest: commitDig,
		ticketRoot: root, ticketDigest: ticketSum.digest, ticketCount: ticketSum.count, ticketTotalBytes: ticketSum.totalBytes,
	}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	buildDur := time.Since(tBuild)
	if entry.unstoreable {
		t.Fatal("tickets changed during the measurement")
	}
	// Drop local inputs so only entry retains anything.
	commits = nil
	liveTickets = nil
	hAfter, aAfter := settleMetricsHeap()
	// Wait: commits & liveTickets were alive at hBase, so subtract against post-drop idle!
	entrySize := entry.size
	runtime.KeepAlive(entry)
	entry = nil
	hCleared, _ := settleMetricsHeap()
	retainedEntry := int64(hAfter) - int64(hCleared)
	t.Logf("buildCorpus(retain=true,bm25=true): wall=%s alloc=%.2fMiB retained_entry_live=%.2fMiB (%dB) corpusEntrySize=%.2fMiB (%dB) ratio=%.2f (hBase=%.2f hAfter=%.2f hCleared=%.2f)",
		buildDur, float64(aAfter-aBase)/(1<<20), float64(retainedEntry)/(1<<20), retainedEntry,
		float64(entrySize)/(1<<20), entrySize, float64(entrySize)/max(1.0, float64(retainedEntry)),
		float64(hBase)/(1<<20), float64(hAfter)/(1<<20), float64(hCleared)/(1<<20))
}

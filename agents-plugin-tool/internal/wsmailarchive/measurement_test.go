//go:build timing

package wsmailarchive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// TestMailArchiveColdHistory is a reproducible, OS-neutral measurement
// harness (Category C elapsed-time lane, //go:build timing): it seeds a
// representative cold archive through the real Store paths, measures empty
// vs large startup, cold-connection vs hot list/search, a >25 MiB
// unknown-size/unknown-hash blob streamed in and back out, proves list/search
// never read chunk rows by renaming mail_blob_chunks on an isolated copy,
// and proves trim + incremental_vacuum shrinks the main file.
//
// Labels are deliberate and conservative:
//
//   - "cold" = a new Store/SQLite connection after Close. The OS page cache
//     is warm and is NOT flushed (no portable API), so durations measure
//     admission plus work, never cold-disk latency.
//   - io_bytes_kind comes from wsostelemetry.SelfCapabilities: "storage"
//     (macOS ri_diskio_bytesread/written: bytes moved to/from storage media)
//     vs "transfer" (Windows IO_COUNTERS / Linux /proc/self/io: every OS
//     read/write transfer attributed to the process, page-cache hits,
//     sockets and pipes included). The two kinds are not comparable.
//   - OS op counts are reported only when the collector exposes them
//     (Windows and Linux do; macOS reports none, logged as unavailable,
//     never as zero). OtherOps exists only on Windows and includes opens,
//     closes, metadata and control operations.
//   - rss is a sampled gauge (resident set / working set), not an OS peak
//     counter. sampled_peak_rss_B on stream_memory lines is the max over
//     the current per-stream window (reset before each >25 MiB stream);
//     run_sampled_peak_rss_B is the cumulative max over every sample in
//     the run (action boundaries, stream samples and steady samples) and
//     is never reset. heap is Go HeapAlloc at the same sample points.
//     Steady samples follow an explicit GC: steady_rss_after_gc_B is the
//     RSS read immediately after that GC, reported as a GC-time
//     working-set gauge (the runtime may retain freed pages, so it is
//     neither live heap nor an OS peak counter). Unavailable or failed
//     RSS reads are logged as "unavailable", never as zero.
//
// Run: go test -tags timing -count=1 -v ./internal/wsmailarchive -run '^TestMailArchiveColdHistory$'
func TestMailArchiveColdHistory(t *testing.T) {
	ctx := context.Background()
	sampler := newMeasSampler(t)
	defer sampler.close()

	sampler.logSemantics(t)

	const (
		pluginID       = "meas-plugin"
		workspaceExtID = "meas-workspace"
	)
	smallBlobOwner := Owner{PluginID: pluginID, WorkspaceExtID: workspaceExtID, ExtMsgID: measExtMsgID(0)}
	var smallBlobSHA string

	// ---- Empty archive: fresh open and reopen -------------------------------
	emptyDir := t.TempDir()
	var empty *Store
	sampler.action(t, "open_empty_fresh", func() {
		var err error
		empty, err = Open(emptyDir, "")
		if err != nil {
			t.Fatalf("Open empty: %v", err)
		}
	})
	measLogDir(t, "empty_after_open", emptyDir)
	if err := empty.Close(); err != nil {
		t.Fatalf("Close empty: %v", err)
	}
	sampler.action(t, "reopen_empty", func() {
		var err error
		empty, err = Open(emptyDir, "")
		if err != nil {
			t.Fatalf("reopen empty: %v", err)
		}
	})
	if err := empty.Close(); err != nil {
		t.Fatalf("Close reopened empty: %v", err)
	}
	emptyInfo, err := os.Stat(filepath.Join(emptyDir, DefaultDBName))
	if err != nil {
		t.Fatal(err)
	}

	// ---- Seed the large cold archive via real store paths -------------------
	largeDir := t.TempDir()
	var store *Store
	sampler.action(t, "open_large_fresh_seed_handle", func() {
		var err error
		store, err = Open(largeDir, "")
		if err != nil {
			t.Fatalf("Open large: %v", err)
		}
	})

	seedStart := sampler.read(t)
	seedHeap0 := measHeapAlloc()
	seedWall0 := time.Now()
	for i := 0; i < measMessageCount; i++ {
		owner := Owner{PluginID: pluginID, WorkspaceExtID: workspaceExtID, ExtMsgID: measExtMsgID(i)}
		msg := measMessage(owner, i)
		if i%100 == 0 {
			size := measSmallBlobSize(i)
			blob, err := store.PutBlob(ctx, owner,
				&measPatternReader{remaining: size, seed: measSeedFor(i)},
				"application/octet-stream", nil, "")
			if err != nil {
				t.Fatalf("seed PutBlob i=%d: %v", i, err)
			}
			if blob.SizeBytes != size {
				t.Fatalf("seed blob i=%d size=%d want %d", i, blob.SizeBytes, size)
			}
			msg.Attachments = []AttachmentRef{{
				Filename:  fmt.Sprintf("attachment-%04d.bin", i),
				MIME:      "application/octet-stream",
				SizeBytes: blob.SizeBytes,
				SHA256:    blob.SHA256,
			}}
			msg.SizeBytes = blob.SizeBytes
			if i == 0 {
				smallBlobSHA = blob.SHA256
			}
		}
		if i%250 == 0 {
			// External large-file link: metadata retained verbatim, never fetched.
			msg.Attachments = append(msg.Attachments, AttachmentRef{
				Filename:     fmt.Sprintf("drive-link-%04d.txt", i),
				MIME:         "text/plain",
				ExternalLink: true,
				URL:          fmt.Sprintf("https://drive.example.invalid/%04d", i),
			})
		}
		if err := store.PutMessage(ctx, msg); err != nil {
			t.Fatalf("seed PutMessage i=%d: %v", i, err)
		}
	}
	seedDur := time.Since(seedWall0)
	seedAfter := sampler.read(t)
	seedSteadyHeap, seedSteadyRSS, seedSteadyRSSOK := sampler.steadySample(t)
	t.Logf("meas action=seed_%d_messages dur_ms=%.3f %s heap_delta_B=%d steady_heap_after_gc_B=%d steady_rss_after_gc_B=%s gauge=gc_time_working_set",
		measMessageCount, float64(seedDur.Nanoseconds())/1e6,
		sampler.formatIO(seedStart, seedAfter), int64(measHeapAlloc())-int64(seedHeap0), seedSteadyHeap, sampler.formatRSSValue(seedSteadyRSS, seedSteadyRSSOK))

	stats, err := store.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats after seed: %v", err)
	}
	if stats.TotalMessages != measMessageCount {
		t.Fatalf("seeded messages=%d want %d", stats.TotalMessages, measMessageCount)
	}
	t.Logf("meas seeded stats messages=%d blobs=%d blob_bytes=%d logical_db_bytes=%d",
		stats.TotalMessages, stats.BlobCount, stats.TotalBlobBytes, stats.DBSizeBytes)

	// ---- >25 MiB blob streamed in with unknown size and hash ----------------
	const bigSize = int64(25<<20) + int64(3<<20) + 4099 // 28 MiB + 4099, > 25 MiB
	bigOwner := Owner{PluginID: pluginID, WorkspaceExtID: workspaceExtID, ExtMsgID: "meas-big-001"}
	wantBigSHA, err := measPatternSHA(bigSize, measBigSeed)
	if err != nil {
		t.Fatalf("expected big sha: %v", err)
	}
	prePutHeap, prePutRSS, prePutRSSOK := sampler.steadySample(t)
	sampler.resetStreamPeaks()
	putReader := &measSamplingReader{r: &measPatternReader{remaining: bigSize, seed: measBigSeed}, sampler: sampler, every: 16}
	var bigBlob Blob
	sampler.action(t, "put_blob_gt25MiB_unknown_size_hash_stream_in", func() {
		var err error
		bigBlob, err = store.PutBlob(ctx, bigOwner, putReader, "application/octet-stream", nil, "")
		if err != nil {
			t.Fatalf("PutBlob big: %v", err)
		}
	})
	if bigBlob.SizeBytes != bigSize || bigBlob.SHA256 != wantBigSHA {
		t.Fatalf("big blob = %+v want size=%d sha=%s", bigBlob, bigSize, wantBigSHA)
	}
	if bigBlob.SizeBytes <= 25<<20 {
		t.Fatalf("big blob size %d must exceed 25 MiB", bigBlob.SizeBytes)
	}
	sampler.checkStreamHeapBound(t, "put_big", prePutHeap, prePutRSS, prePutRSSOK)
	sampler.logSteady(t, "after_put_big_stream")
	bigMsg := measMessage(bigOwner, 0)
	bigMsg.ExtMsgID = bigOwner.ExtMsgID
	bigMsg.FolderExtID = "inbox"
	bigMsg.FolderRole = "inbox"
	bigMsg.Subject = "Quarterly zebra archive bundle measuranda"
	bigMsg.Attachments = []AttachmentRef{{
		Filename: "quarterly-bundle.bin", MIME: "application/octet-stream",
		SizeBytes: bigBlob.SizeBytes, SHA256: bigBlob.SHA256,
	}}
	bigMsg.SizeBytes = bigBlob.SizeBytes
	if err := store.PutMessage(ctx, bigMsg); err != nil {
		t.Fatalf("PutMessage big: %v", err)
	}

	// ---- >25 MiB blob streamed back out and verified on the fly -------------
	preOpenHeap, preOpenRSS, preOpenRSSOK := sampler.steadySample(t)
	sampler.resetStreamPeaks()
	var readBack int64
	var readBackSHA string
	sampler.action(t, "open_blob_gt25MiB_stream_out_verify", func() {
		_, rc, err := store.OpenBlob(ctx, bigOwner, bigBlob.SHA256)
		if err != nil {
			t.Fatalf("OpenBlob big: %v", err)
		}
		defer rc.Close()
		h := sha256.New()
		sampled := &measSamplingReader{r: rc, sampler: sampler, every: 64}
		n, err := io.Copy(h, sampled)
		if err != nil {
			t.Fatalf("stream big blob out: %v", err)
		}
		readBack, readBackSHA = n, hex.EncodeToString(h.Sum(nil))
	})
	if readBack != bigSize || readBackSHA != wantBigSHA {
		t.Fatalf("read-back bytes=%d sha=%s want bytes=%d sha=%s", readBack, readBackSHA, bigSize, wantBigSHA)
	}
	sampler.checkStreamHeapBound(t, "open_big", preOpenHeap, preOpenRSS, preOpenRSSOK)
	sampler.logSteady(t, "after_open_big_stream")
	t.Logf("meas big_blob size_bytes=%d sha_match=true streamed_both_ways_unknown_expectations=true", bigBlob.SizeBytes)

	// Stats on the seed handle (before Close), so no extra unlabeled reopen
	// warms the measured reopen below.
	stats, err = store.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats after seed+big: %v", err)
	}
	if err := store.Checkpoint(ctx); err != nil {
		t.Fatalf("Checkpoint after seed: %v", err)
	}
	largePath := store.Path()
	if err := store.Close(); err != nil {
		t.Fatalf("Close seed store: %v", err)
	}
	beforeTrimSize := measLogDir(t, "large_after_seed_close", largeDir)
	t.Logf("meas large stats messages=%d blobs=%d blob_bytes=%d logical_db_bytes=%d empty_db_bytes=%d",
		stats.TotalMessages, stats.BlobCount, stats.TotalBlobBytes, stats.DBSizeBytes, emptyInfo.Size())

	// ---- Large reopen: cold-connection first list/search, then hot ----------
	sampler.action(t, "reopen_large_cold_connection", func() {
		var err error
		store, err = Open(largeDir, "")
		if err != nil {
			t.Fatalf("reopen large: %v", err)
		}
	})

	listOnce := func() []Message {
		msgs, err := store.ListMessages(ctx, pluginID, workspaceExtID, "inbox", 100)
		if err != nil {
			t.Fatalf("ListMessages: %v", err)
		}
		return msgs
	}
	searchOnce := func() int {
		page, err := store.Search(ctx, SearchQuery{
			Folders: []Folder{{PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtID: "inbox"}},
			Query:   "zebra measuranda",
			Limit:   50,
		})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		return len(page.Hits)
	}
	var coldList []Message
	sampler.action(t, "list_inbox100_cold_connection", func() { coldList = listOnce() })
	if len(coldList) != 100 {
		t.Fatalf("cold list len=%d want 100", len(coldList))
	}
	coldHits := 0
	sampler.action(t, "search_zebra_measuranda_cold_connection", func() { coldHits = searchOnce() })
	if coldHits == 0 {
		t.Fatal("cold search returned no hits")
	}
	for rep := 0; rep < 3; rep++ {
		sampler.action(t, fmt.Sprintf("list_inbox100_hot_rep%d", rep), func() {
			if got := listOnce(); len(got) != len(coldList) {
				t.Fatalf("hot list len=%d want %d", len(got), len(coldList))
			}
		})
		sampler.action(t, fmt.Sprintf("search_zebra_measuranda_hot_rep%d", rep), func() {
			if got := searchOnce(); got != coldHits {
				t.Fatalf("hot search hits=%d want %d", got, coldHits)
			}
		})
	}
	sampler.logSteady(t, "after_hot_list_search")
	t.Logf("meas list_search_counts inbox_list=%d search_hits=%d", len(coldList), coldHits)

	// ---- Proof: list/search never read chunk rows ----------------------------
	// Isolated copy of the closed main file only. The chunk table is renamed
	// away on that copy's open store; any chunk read by list/search would
	// fail with "no such table". The main fixture is untouched.
	if err := store.Close(); err != nil {
		t.Fatalf("Close before isolated copy: %v", err)
	}
	isoDir := t.TempDir()
	measCopyFile(t, largePath, filepath.Join(isoDir, DefaultDBName))
	var iso *Store
	sampler.action(t, "open_isolated_copy", func() {
		var err error
		iso, err = Open(isoDir, "")
		if err != nil {
			t.Fatalf("Open isolated copy: %v", err)
		}
	})
	if _, err := iso.db.ExecContext(ctx, `ALTER TABLE mail_blob_chunks RENAME TO mail_blob_chunks_meas_hidden`); err != nil {
		t.Fatalf("rename chunk table away: %v", err)
	}
	sampler.action(t, "list_search_chunk_table_hidden", func() {
		msgs, err := iso.ListMessages(ctx, pluginID, workspaceExtID, "inbox", 100)
		if err != nil {
			t.Fatalf("ListMessages with chunk table hidden: %v", err)
		}
		if len(msgs) != len(coldList) {
			t.Fatalf("list with chunk table hidden len=%d want %d", len(msgs), len(coldList))
		}
		page, err := iso.Search(ctx, SearchQuery{
			Folders: []Folder{{PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtID: "inbox"}},
			Query:   "zebra measuranda", Limit: 50,
		})
		if err != nil {
			t.Fatalf("Search with chunk table hidden: %v", err)
		}
		if len(page.Hits) != coldHits {
			t.Fatalf("search with chunk table hidden hits=%d want %d", len(page.Hits), coldHits)
		}
	})
	t.Logf("meas proof_no_chunk_reads chunk_table=mail_blob_chunks_meas_hidden list_search=ok")
	if _, err := iso.db.ExecContext(ctx, `ALTER TABLE mail_blob_chunks_meas_hidden RENAME TO mail_blob_chunks`); err != nil {
		t.Fatalf("restore chunk table: %v", err)
	}
	// The restore is real: chunked reads work again on the isolated copy.
	_, smallBody, err := func() (Blob, []byte, error) {
		meta, rc, err := iso.OpenBlob(ctx, smallBlobOwner, smallBlobSHA)
		if err != nil {
			return Blob{}, nil, err
		}
		defer rc.Close()
		body, err := io.ReadAll(rc)
		return meta, body, err
	}()
	if err != nil {
		t.Fatalf("OpenBlob small after chunk-table restore: %v", err)
	}
	if int64(len(smallBody)) != measSmallBlobSize(0) {
		t.Fatalf("small blob restored len=%d want %d", len(smallBody), measSmallBlobSize(0))
	}
	if err := iso.Close(); err != nil {
		t.Fatalf("Close isolated copy: %v", err)
	}

	// ---- Trim + incremental_vacuum shrinks the main file ---------------------
	sampler.action(t, "reopen_large_for_trim", func() {
		var err error
		store, err = Open(largeDir, "")
		if err != nil {
			t.Fatalf("reopen for trim: %v", err)
		}
	})
	if err := store.Checkpoint(ctx); err != nil {
		t.Fatalf("Checkpoint before trim: %v", err)
	}
	beforeTrim := measMainFileSize(t, largePath)
	trimReq := MailArchiveTrimRequest{
		PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtIDs: []string{"inbox"},
	}
	dry := trimReq
	dry.DryRun = true
	var dryRes MailArchiveTrimResult
	sampler.action(t, "trim_inbox_dry_run", func() {
		var err error
		dryRes, err = store.Trim(ctx, dry)
		if err != nil {
			t.Fatalf("Trim dry-run: %v", err)
		}
	})
	wantDeleted := int64(measInboxCount) + 1 // seeded inbox rows + the big-blob message
	if dryRes.MatchedMessages != wantDeleted {
		t.Fatalf("dry-run matched=%d want %d", dryRes.MatchedMessages, wantDeleted)
	}
	var trimRes MailArchiveTrimResult
	sampler.action(t, "trim_inbox_real_incremental_vacuum", func() {
		var err error
		trimRes, err = store.Trim(ctx, trimReq)
		if err != nil {
			t.Fatalf("Trim: %v", err)
		}
	})
	if trimRes.DeletedMessages != wantDeleted {
		t.Fatalf("trim deleted=%d want %d", trimRes.DeletedMessages, wantDeleted)
	}
	if trimRes.FreedBytes < bigSize {
		t.Fatalf("trim freed_bytes=%d want >= big blob %d", trimRes.FreedBytes, bigSize)
	}
	if trimRes.VacuumPages <= 0 {
		t.Fatalf("trim vacuum_pages=%d want >0", trimRes.VacuumPages)
	}
	afterTrim := measMainFileSize(t, largePath)
	if afterTrim >= beforeTrim {
		t.Fatalf("main file after trim=%d want < before=%d", afterTrim, beforeTrim)
	}
	afterStats, err := store.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats after trim: %v", err)
	}
	sampler.sample()
	trimSteadyHeap, trimSteadyRSS, trimSteadyRSSOK := sampler.steadySample(t)
	t.Logf("meas trim deleted=%d freed_blobs=%d freed_bytes=%d vacuum_pages=%d logical_db_bytes=%d main_file_before=%d main_file_after=%d shrink_bytes=%d messages_after=%d run_sampled_peak_rss_B=%s steady_heap_after_gc_B=%d steady_rss_after_gc_B=%s gauge=gc_time_working_set before_trim_checkpointed_B=%d",
		trimRes.DeletedMessages, trimRes.FreedBlobs, trimRes.FreedBytes, trimRes.VacuumPages,
		trimRes.DBSizeBytes, beforeTrim, afterTrim, beforeTrim-afterTrim,
		afterStats.TotalMessages, sampler.formatRunPeakRSS(), trimSteadyHeap, sampler.formatRSSValue(trimSteadyRSS, trimSteadyRSSOK), beforeTrimSize)
	if err := store.Close(); err != nil {
		t.Fatalf("Close after trim: %v", err)
	}
	measLogDir(t, "large_after_trim_close", largeDir)
}

// ---- fixture constants and builders -----------------------------------------

const (
	measMessageCount = 2100 // >=2000 realistic cold messages
	measInboxCount   = 1500
	measArchiveCount = 400
	// sent = 200 (the remainder)
	measBigSeed = uint64(0xC0FFEE)
	// measStreamHeapBoundB caps sampled HeapAlloc growth during either
	// direction of the >25 MiB stream (baseline = steady heap after GC just
	// before the stream). Materializing the whole 28 MiB blob plus copy
	// overhead would exceed this; the chunked path holds one 128 KiB chunk.
	measStreamHeapBoundB = 16 << 20
)

func measExtMsgID(i int) string { return fmt.Sprintf("meas-msg-%04d", i) }

func measSeedFor(i int) uint64 { return uint64(i+1) * 7919 }

func measSmallBlobSize(i int) int64 {
	return int64(2+(i/100)%5)*ChunkSize + int64(1024*(i%13))
}

func measFolderFor(i int) string {
	switch {
	case i < measInboxCount:
		return "inbox"
	case i < measInboxCount+measArchiveCount:
		return "archive"
	default:
		return "sent"
	}
}

var measSenders = []struct{ name, email string }{
	{"Alice Meyer", "alice.meyer@example.invalid"},
	{"Bruno Silva", "bruno.silva@example.invalid"},
	{"Chen Wei", "chen.wei@example.invalid"},
	{"Dana Novak", "dana.novak@example.invalid"},
	{"Emre Yilmaz", "emre.yilmaz@example.invalid"},
}

func measMessage(owner Owner, i int) Message {
	folder := measFolderFor(i)
	sender := measSenders[i%len(measSenders)]
	subject := fmt.Sprintf("Quarterly zebra report %04d", i)
	if i%10 == 0 {
		subject += " measuranda"
	}
	body := measBody(i)
	sentAt := time.Date(2023, 1, 1, 9, 0, 0, 0, time.UTC).
		Add(time.Duration(i) * time.Hour).
		Format("2006-01-02T15:04:05.000000000Z")
	return Message{
		PluginID:          owner.PluginID,
		WorkspaceExtID:    owner.WorkspaceExtID,
		ExtMsgID:          owner.ExtMsgID,
		FolderExtID:       folder,
		FolderRole:        folder,
		ThreadRootID:      fmt.Sprintf("meas-thread-%04d", i/25),
		SortKey:           1800000000000 - int64(i)*1000,
		SortKeyText:       fmt.Sprintf("%020d:%020d", 1800000000000-int64(i)*1000, i),
		SentAt:            sentAt,
		SenderExtID:       fmt.Sprintf("user-%d", i%len(measSenders)),
		SenderName:        sender.name,
		SenderEmail:       sender.email,
		Subject:           subject,
		RecipientsText:    fmt.Sprintf("team-%02d@example.invalid, reader@example.invalid", i%37),
		PlainFallback:     body,
		TextMD:            body,
		BodyHTMLSanitized: "<p>" + body + "</p>",
		IsUnread:          i%3 == 0,
		IsStarred:         i%17 == 0,
	}
}

func measBody(i int) string {
	sentences := []string{
		"The zebra archive keeps cold history searchable without loading every body at startup.",
		"Quarterly figures for the western region are attached for review by the finance team.",
		"Please confirm the vendor contract renewal date before the next steering meeting.",
		"This message was retained locally after the server copy aged out of the mailbox quota.",
	}
	var b strings.Builder
	for k := 0; k < 4; k++ {
		fmt.Fprintf(&b, "[%04d/%d] %s ", i, k, sentences[(i+k)%len(sentences)])
	}
	b.WriteString("Reference measuranda ledger entry for reconciliation.")
	return b.String()
}

// measPatternReader generates a deterministic byte stream from a length and
// seed alone, so multi-MiB fixtures are produced and verified without ever
// materializing them in the harness itself.
type measPatternReader struct {
	remaining int64
	pos       uint64
	seed      uint64
}

func (r *measPatternReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for j := int64(0); j < n; j++ {
		p[j] = byte(((r.pos+uint64(j)+r.seed)*31 + 7 + r.seed) % 251)
	}
	r.pos += uint64(n)
	r.remaining -= n
	return int(n), nil
}

func measPatternSHA(size int64, seed uint64) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, &measPatternReader{remaining: size, seed: seed}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- sampling ----------------------------------------------------------------

type measSampler struct {
	col            wsostelemetry.SelfCollector
	caps           wsostelemetry.SelfCapabilities
	peakRSS        uint64 // per-stream window; reset by resetStreamPeaks
	peakRSSSeen    bool
	peakHeap       uint64
	samples        int
	runPeakRSS     uint64 // cumulative over the whole run; never reset
	runPeakRSSSeen bool
}

func newMeasSampler(t *testing.T) *measSampler {
	t.Helper()
	col := wsostelemetry.NewSelfCollector()
	s := &measSampler{col: col, caps: col.Capabilities()}
	s.sample()
	return s
}

func (s *measSampler) close() { _ = s.col.Close() }

func (s *measSampler) read(t *testing.T) wsostelemetry.SelfReading {
	t.Helper()
	r, err := s.col.Read()
	if err != nil {
		t.Logf("meas collector_read=error err=%v caps=%+v", err, s.caps)
		return wsostelemetry.SelfReading{}
	}
	return r
}

// sample records one RSS+heap observation for peak tracking.
func (s *measSampler) sample() {
	r, err := s.col.Read()
	if err != nil {
		return
	}
	s.samples++
	if s.caps.RSS {
		s.peakRSSSeen = true
		if r.RSSBytes > s.peakRSS {
			s.peakRSS = r.RSSBytes
		}
	}
	s.noteRunPeakRSS(r)
	if h := measHeapAlloc(); h > s.peakHeap {
		s.peakHeap = h
	}
}

// noteRunPeakRSS folds one reading into the cumulative run peak. It is the
// only peak update steady and action-start samples perform, so the run
// peak covers every sample without polluting the per-stream window.
func (s *measSampler) noteRunPeakRSS(r wsostelemetry.SelfReading) {
	if !s.caps.RSS {
		return
	}
	s.runPeakRSSSeen = true
	if r.RSSBytes > s.runPeakRSS {
		s.runPeakRSS = r.RSSBytes
	}
}

func (s *measSampler) formatRSSValue(v uint64, ok bool) string {
	if !ok {
		return "unavailable"
	}
	return fmt.Sprintf("%d", v)
}

func (s *measSampler) formatRunPeakRSS() string {
	return s.formatRSSValue(s.runPeakRSS, s.caps.RSS && s.runPeakRSSSeen)
}

// resetStreamPeaks clears only the per-stream window (peakRSS/peakHeap/
// samples) checked by checkStreamHeapBound. The cumulative run peak is
// deliberately untouched, so the final trim line reports the full-run max.
func (s *measSampler) resetStreamPeaks() {
	s.peakRSS, s.peakRSSSeen, s.peakHeap, s.samples = 0, false, 0, 0
}

func (s *measSampler) checkStreamHeapBound(t *testing.T, label string, baselineHeap, baselineRSS uint64, baselineRSSOK bool) {
	t.Helper()
	peak := s.peakHeap
	var delta int64
	if peak >= baselineHeap {
		delta = int64(peak - baselineHeap)
	} else {
		delta = -int64(baselineHeap - peak)
	}
	t.Logf("meas stream_memory label=%s baseline_heap_B=%d baseline_rss_B=%s gauge=gc_time_working_set sampled_peak_heap_B=%d peak_delta_B=%d samples=%d sampled_peak_rss_B=%s bound_B=%d",
		label, baselineHeap, s.formatRSSValue(baselineRSS, baselineRSSOK), peak, delta, s.samples, s.formatRSSValue(s.peakRSS, s.caps.RSS && s.peakRSSSeen), measStreamHeapBoundB)
	if delta > measStreamHeapBoundB {
		t.Fatalf("%s: sampled peak heap grew %d B over baseline, bound %d B (blob must stream in ChunkSize pieces)",
			label, delta, measStreamHeapBoundB)
	}
}

// action measures one named step and logs a single labeled line. Deltas are
// per-action OS-counter differences; unavailable counters are labeled as
// such, never printed as zero.
func (s *measSampler) action(t *testing.T, name string, fn func()) {
	t.Helper()
	before := s.read(t)
	s.noteRunPeakRSS(before)
	heapBefore := measHeapAlloc()
	start := time.Now()
	fn()
	dur := time.Since(start)
	after := s.read(t)
	heapAfter := measHeapAlloc()
	s.observe(after, heapAfter)
	t.Logf("meas action=%s dur_ms=%.3f %s heap_delta_B=%d rss_delta_B=%s",
		name, float64(dur.Nanoseconds())/1e6, s.formatIO(before, after),
		int64(heapAfter)-int64(heapBefore), s.formatDelta(s.caps.RSS, before.RSSBytes, after.RSSBytes))
}

func (s *measSampler) observe(r wsostelemetry.SelfReading, heap uint64) {
	s.samples++
	if s.caps.RSS {
		s.peakRSSSeen = true
		if r.RSSBytes > s.peakRSS {
			s.peakRSS = r.RSSBytes
		}
	}
	s.noteRunPeakRSS(r)
	if heap > s.peakHeap {
		s.peakHeap = heap
	}
}

func (s *measSampler) formatDelta(ok bool, before, after uint64) string {
	if !ok {
		return "unavailable"
	}
	return fmt.Sprintf("%d", int64(after)-int64(before))
}

func (s *measSampler) formatIO(before, after wsostelemetry.SelfReading) string {
	var parts []string
	if s.caps.OSIOBytes {
		other := "other_B=unavailable"
		if s.caps.OSIOOther {
			other = fmt.Sprintf("other_B=%d", int64(after.OtherBytes)-int64(before.OtherBytes))
		}
		parts = append(parts, fmt.Sprintf("io_bytes_kind=%s read_B=%d write_B=%d %s",
			s.caps.IOBytesKind, int64(after.ReadBytes)-int64(before.ReadBytes),
			int64(after.WriteBytes)-int64(before.WriteBytes), other))
	} else {
		parts = append(parts, "io_bytes=unavailable")
	}
	if s.caps.OSIOOps {
		parts = append(parts, fmt.Sprintf("read_ops=%d write_ops=%d other_ops=%s",
			int64(after.ReadOps)-int64(before.ReadOps),
			int64(after.WriteOps)-int64(before.WriteOps),
			s.formatDelta(s.caps.OSIOOther, before.OtherOps, after.OtherOps)))
	} else {
		parts = append(parts, "io_ops=unavailable_on_this_os")
	}
	return strings.Join(parts, " ")
}

func (s *measSampler) logSemantics(t *testing.T) {
	t.Helper()
	kind := s.caps.IOBytesKind
	meaning := "unavailable on this OS"
	switch kind {
	case wsostelemetry.IOBytesStorage:
		meaning = "storage bytes: bytes moved to/from storage media (macOS ri_diskio); page-cache hits may not count"
	case wsostelemetry.IOBytesTransfer:
		meaning = "transfer bytes: every OS-attributed read/write transfer incl. page-cache hits, sockets and pipes (Windows IO_COUNTERS; Linux /proc/self/io)"
	}
	t.Logf("meas semantics io_bytes_kind=%q meaning=%q caps_os_io_ops=%v caps_os_io_other=%v caps_rss=%v other_ops_windows_only=true",
		kind, meaning, s.caps.OSIOOps, s.caps.OSIOOther, s.caps.RSS)
	t.Logf("meas semantics cold=new_store_connection_after_close_os_page_cache_warm_not_flushed; rss=sampled_gauge_sampled_peak_rss_per_stream_window_run_sampled_peak_rss_cumulative_max_never_reset_not_os_peak_counter; steady_rss_after_gc=gc_time_working_set_gauge_read_immediately_after_explicit_gc; heap=Go_HeapAlloc_sampled_at_action_boundaries_and_during_gt25MiB_streams")
	t.Logf("meas environment goos=%s goarch=%s gomaxprocs=%d", runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
}

// measSamplingReader samples RSS+heap every N reads while a stream runs.
// Reads happen synchronously on the caller's goroutine (inside PutBlob and
// inside io.Copy over OpenBlob), so no sampler goroutine or timer is needed.
type measSamplingReader struct {
	r       io.Reader
	sampler *measSampler
	every   int
	n       int
}

func (r *measSamplingReader) Read(p []byte) (int, error) {
	r.n++
	if r.every > 0 && r.n%r.every == 0 {
		r.sampler.sample()
	}
	return r.r.Read(p)
}

func measHeapAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// steadySample forces one GC, then reads HeapAlloc and RSS back to back so
// both steady values describe the same GC-time working set, not
// uncollected garbage from the step that just finished. The RSS reading
// folds into the cumulative run peak only (never the per-stream window).
// rssOK is false when RSS is unsupported on this OS or the read fails;
// callers log that as "unavailable", never as zero.
func (s *measSampler) steadySample(t *testing.T) (heap, rss uint64, rssOK bool) {
	t.Helper()
	runtime.GC()
	heap = measHeapAlloc()
	if !s.caps.RSS {
		return heap, 0, false
	}
	r, err := s.col.Read()
	if err != nil {
		t.Logf("meas steady_rss_read=error err=%v caps=%+v", err, s.caps)
		return heap, 0, false
	}
	s.noteRunPeakRSS(r)
	return heap, r.RSSBytes, true
}

// logSteady logs one absolute steady heap+RSS pair after a GC, labeled as
// a GC-time working-set gauge.
func (s *measSampler) logSteady(t *testing.T, label string) {
	t.Helper()
	heap, rss, rssOK := s.steadySample(t)
	t.Logf("meas steady label=%s steady_heap_after_gc_B=%d steady_rss_after_gc_B=%s gauge=gc_time_working_set",
		label, heap, s.formatRSSValue(rss, rssOK))
}

// ---- filesystem helpers -------------------------------------------------------

func measLogDir(t *testing.T, label, dir string) int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	var total int64
	var parts []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatalf("stat %s/%s: %v", dir, e.Name(), err)
		}
		total += info.Size()
		parts = append(parts, fmt.Sprintf("%s=%d", e.Name(), info.Size()))
	}
	t.Logf("meas dir label=%s file_count=%d total_bytes=%d files=%s", label, len(entries), total, strings.Join(parts, ","))
	return total
}

func measMainFileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat main file: %v", err)
	}
	return info.Size()
}

func measCopyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("copy open src: %v", err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("copy create dst: %v", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy bytes: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("copy close: %v", err)
	}
}

package wsauditstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertRingMetadataEquivalent(t *testing.T, full, meta *ring) {
	t.Helper()
	if full == nil || meta == nil {
		t.Fatalf("nil ring: full=%v meta=%v", full != nil, meta != nil)
	}
	if full.session != meta.session {
		t.Fatalf("session mismatch: full=%q meta=%q", full.session, meta.session)
	}
	if full.bytes != meta.bytes {
		t.Fatalf("bytes mismatch: full=%d meta=%d", full.bytes, meta.bytes)
	}
	if full.windowSeq != meta.windowSeq || full.windowLost != meta.windowLost {
		t.Fatalf("window mismatch: full=(%d,%v) meta=(%d,%v)", full.windowSeq, full.windowLost, meta.windowSeq, meta.windowLost)
	}
	if !full.lastSeen.Equal(meta.lastSeen) {
		t.Fatalf("lastSeen mismatch: full=%v meta=%v", full.lastSeen, meta.lastSeen)
	}
	if len(full.segs) != len(meta.segs) {
		t.Fatalf("segs len mismatch: full=%d meta=%d", len(full.segs), len(meta.segs))
	}
	for i := range full.segs {
		fsSeg, msSeg := full.segs[i], meta.segs[i]
		if fsSeg.seq != msSeg.seq || fsSeg.size != msSeg.size || fsSeg.events != msSeg.events || fsSeg.content != msSeg.content {
			t.Fatalf("seg[%d] mismatch: full=%+v meta=%+v", i, fsSeg, msSeg)
		}
	}
	// Metadata-only path must not rebuild full event/ID arrays.
	if len(meta.events) != 0 || len(meta.ids) != 0 {
		t.Fatalf("recoverTailMetadata populated in-memory index: events=%d ids=%d", len(meta.events), len(meta.ids))
	}
	full.led.mu.Lock()
	meta.led.mu.Lock()
	sameLed := full.led.maxSeq == meta.led.maxSeq &&
		full.led.loss == meta.led.loss &&
		reflect.DeepEqual(full.led.bounds, meta.led.bounds) &&
		reflect.DeepEqual(full.led.lost, meta.led.lost) &&
		reflect.DeepEqual(full.led.floor, meta.led.floor)
	fullLedDesc := fmt.Sprintf("maxSeq=%d loss=%d bounds=%v lost=%v floor=%v",
		full.led.maxSeq, full.led.loss, full.led.bounds, full.led.lost, full.led.floor)
	metaLedDesc := fmt.Sprintf("maxSeq=%d loss=%d bounds=%v lost=%v floor=%v",
		meta.led.maxSeq, meta.led.loss, meta.led.bounds, meta.led.lost, meta.led.floor)
	meta.led.mu.Unlock()
	full.led.mu.Unlock()
	if !sameLed {
		t.Fatalf("ledger mismatch:\nfull: %s\nmeta: %s", fullLedDesc, metaLedDesc)
	}
	fh, ferr := full.headerLine()
	mh, merr := meta.headerLine()
	if ferr != nil || merr != nil {
		t.Fatalf("headerLine errors: full=%v meta=%v", ferr, merr)
	}
	if !bytes.Equal(fh, mh) {
		t.Fatalf("seal header bytes differ:\nfull: %s\nmeta: %s", fh, mh)
	}
}

func seedRichMetadataTailDir(t testing.TB, dir, session string) (time.Time, *historyEvidence) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	baseAt := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	win := uint64(1)
	seedHistory := &historyEvidence{
		Revision:   2,
		Generation: "gen-equivalence-test",
		Frozen:     []historyRange{{First: 1, Last: 1}},
		Window:     &win,
	}
	seedState := &headerState{
		MaxSeq: 10,
		Loss:   3,
		Boundaries: map[string]uint64{
			"holder:1": 7,
			"holder:2": 4,
		},
		Lost: []wsaudit.SourceID{
			{Source: "holder:1", Seq: 8},
			{Source: "holder:1", Seq: 9},
		},
		LostFloor: map[string]uint64{
			"holder:3": 12,
		},
		Baselines: &compactionBaselines{
			Sources:  map[string]compactionPosition{"holder:1": {Boundary: 5, Counter: 1}},
			Complete: true,
		},
		WindowLost: true,
		History:    cloneHistory(seedHistory),
		LastSeen:   baseAt.Format(time.RFC3339Nano),
	}

	// Segment 1: older header-only segment.
	seg1Header, err := encodeRecoveryHeader(line{T: lineHeader, V: RingSchemaVersion, Session: session, State: seedState})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, segmentName(1)), seg1Header, 0o600); err != nil {
		t.Fatal(err)
	}

	// Segment 2: complete header + large event clearing a lost ID + compaction manual cut
	// + loss lines (n>0 and n==0) + fin lines advancing boundaries + trailing ln.At timestamp.
	var seg2 bytes.Buffer
	seg2.Write(seg1Header)

	ev1 := wsaudit.Envelope{
		Session: session,
		Seq:     11,
		ID:      "ev-11",
		Kind:    wsaudit.KindToolResult,
		At:      baseAt.Add(time.Second),
		In:      strings.Repeat("a", 8192),
		Out:     strings.Repeat("b", 16384),
		Meta:    map[string]any{"large": strings.Repeat("m", 4096)},
	}
	idClearLost := wsaudit.SourceID{Source: "holder:1", Seq: 8}
	lnEv1, err := encodeLine(line{T: lineEvent, Event: &ev1, ID: &idClearLost})
	if err != nil {
		t.Fatal(err)
	}
	seg2.Write(lnEv1)

	evCut := wsaudit.Envelope{
		Session: session,
		Seq:     12,
		ID:      "ev-cut",
		Kind:    wsaudit.KindCompaction,
		At:      baseAt.Add(2 * time.Second),
		Meta:    map[string]any{"inferred_by": "command_end"},
	}
	idCut := wsaudit.SourceID{Source: "holder:2", Key: "inferred.compaction.14.2"}
	lnCut, err := encodeLine(line{T: lineEvent, Event: &evCut, ID: &idCut})
	if err != nil {
		t.Fatal(err)
	}
	seg2.Write(lnCut)

	// Loss with explicit cumulative n > prior loss, then loss with n == 0 (fresh +1).
	lossID1 := wsaudit.SourceID{Source: "holder:2", Seq: 10}
	lnLoss1, err := encodeLine(line{T: lineLoss, ID: &lossID1, Reason: wsaudit.LossAppendFailed, N: 6, At: baseAt.Add(3 * time.Second).Format(time.RFC3339Nano)})
	if err != nil {
		t.Fatal(err)
	}
	seg2.Write(lnLoss1)

	lossID2 := wsaudit.SourceID{Source: "holder:2", Seq: 11}
	lnLoss2, err := encodeLine(line{T: lineLoss, ID: &lossID2, Reason: "dropped"})
	if err != nil {
		t.Fatal(err)
	}
	seg2.Write(lnLoss2)

	// Finalize boundaries (advancing holder:1, holder:2, and redundant smaller seq ignored).
	for _, fin := range []line{
		{T: lineFin, Source: "holder:1", Seq: 25, At: baseAt.Add(4 * time.Second).Format(time.RFC3339Nano)},
		{T: lineFin, Source: "holder:1", Seq: 10},
		{T: lineFin, Source: "holder:2", Seq: 19, At: baseAt.Add(5 * time.Second).Format(time.RFC3339Nano)},
	} {
		raw, err := encodeLine(fin)
		if err != nil {
			t.Fatal(err)
		}
		seg2.Write(raw)
	}

	seg2Path := filepath.Join(dir, segmentName(2))
	if err := os.WriteFile(seg2Path, seg2.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return baseAt.Add(5 * time.Second), seedHistory
}

func TestRecoverTailMetadataEquivalence(t *testing.T) {
	dir := filepath.Join(wstestutil.CanonicalTempDir(t), "sess")
	wantLastSeen, hist := seedRichMetadataTailDir(t, dir, "sess")

	full := recoverTail("sess", dir, hist)
	meta := recoverTailMetadata("sess", dir, hist)
	assertRingMetadataEquivalent(t, full, meta)
	if !meta.lastSeen.Equal(wantLastSeen) {
		t.Fatalf("lastSeen=%v want=%v", meta.lastSeen, wantLastSeen)
	}
	if meta.led.bounds["holder:1"] != 25 || meta.led.bounds["holder:2"] != 19 {
		t.Fatalf("unexpected bounds: %v", meta.led.bounds)
	}
	if meta.led.loss != 7 {
		t.Fatalf("unexpected loss=%d want=7", meta.led.loss)
	}
	if meta.windowSeq != 2 || !meta.windowLost {
		t.Fatalf("unexpected window: seq=%d lost=%v", meta.windowSeq, meta.windowLost)
	}

	// Verify statTail=true updates live mtime/size from the open handle even when
	// cached inventory had zero/stale seal metadata.
	segs, _, err := listSegments(dir)
	if err != nil {
		t.Fatal(err)
	}
	liveMod := segs[len(segs)-1].modified
	liveSize := segs[len(segs)-1].size
	cached := make([]segment, len(segs))
	copy(cached, segs)
	cached[len(cached)-1].modified = time.Time{}
	cached[len(cached)-1].size = 1

	metaCached, notExist := recoverTailMetadataFromSegments("sess", dir, cached, true, hist)
	if notExist {
		t.Fatal("unexpected notExist=true for existing segments")
	}
	assertRingMetadataEquivalent(t, full, metaCached)
	gotTail := metaCached.segs[len(metaCached.segs)-1]
	if !gotTail.modified.Equal(liveMod) || gotTail.size != liveSize {
		t.Fatalf("statTail did not refresh tail stat: got=(%v,%d) want=(%v,%d)", gotTail.modified, gotTail.size, liveMod, liveSize)
	}
}

func TestRecoverTailMetadataEdgeCases(t *testing.T) {
	t.Run("torn_final_line", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "torn")
		_, hist := seedRichMetadataTailDir(t, dir, "torn")
		p := filepath.Join(dir, segmentName(2))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(`{"t":"fin","src":"holder:9","seq":99`)
		_ = f.Close()

		assertRingMetadataEquivalent(t, recoverTail("torn", dir, hist), recoverTailMetadata("torn", dir, hist))
	})

	t.Run("invalid_json_at_eof", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "badeof")
		_, hist := seedRichMetadataTailDir(t, dir, "badeof")
		p := filepath.Join(dir, segmentName(2))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("{not-valid-json\n")
		_ = f.Close()

		assertRingMetadataEquivalent(t, recoverTail("badeof", dir, hist), recoverTailMetadata("badeof", dir, hist))
	})

	t.Run("damaged_mid_file_line", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "midbad")
		_, hist := seedRichMetadataTailDir(t, dir, "midbad")
		p := filepath.Join(dir, segmentName(2))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("{corrupt-mid-line\n")
		fin, _ := encodeLine(line{T: lineFin, Source: "holder:mid", Seq: 42})
		_, _ = f.Write(fin)
		_ = f.Close()

		full := recoverTail("midbad", dir, hist)
		meta := recoverTailMetadata("midbad", dir, hist)
		assertRingMetadataEquivalent(t, full, meta)
		if meta.led.bounds["holder:mid"] != 42 {
			t.Fatalf("mid-file skip lost subsequent fin: %v", meta.led.bounds)
		}
	})

	t.Run("line_larger_than_32k_buffer", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "bigline")
		_, hist := seedRichMetadataTailDir(t, dir, "bigline")
		p := filepath.Join(dir, segmentName(2))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		bigEv := wsaudit.Envelope{
			Session: "bigline",
			Seq:     77,
			ID:      "ev-big",
			Kind:    wsaudit.KindToolResult,
			At:      time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC),
			Out:     strings.Repeat("Z", 96*1024),
		}
		bigID := wsaudit.SourceID{Source: "holder:big", Seq: 77}
		rawEv, _ := encodeLine(line{T: lineEvent, Event: &bigEv, ID: &bigID})
		rawFin, _ := encodeLine(line{T: lineFin, Source: "holder:big", Seq: 77})
		_, _ = f.Write(rawEv)
		_, _ = f.Write(rawFin)
		_ = f.Close()

		full := recoverTail("bigline", dir, hist)
		meta := recoverTailMetadata("bigline", dir, hist)
		assertRingMetadataEquivalent(t, full, meta)
		if meta.led.maxSeq != 77 || meta.led.bounds["holder:big"] != 77 {
			t.Fatalf("large line lost metadata: maxSeq=%d bounds=%v", meta.led.maxSeq, meta.led.bounds)
		}
	})

	t.Run("newer_format_refused", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "higher_version", body: fmt.Sprintf(`{"t":%q,"v":%d,"session":"s","state":{}}`+"\n", lineHeader, RingSchemaVersion+1)},
			{name: "unreadable_version", body: fmt.Sprintf(`{"t":%q,"v":"future","session":"s","state":{}}`+"\n", lineHeader)},
			{name: "torn_newer_header", body: fmt.Sprintf(`{"t":%q,"v":%d,"session":"s"`, lineHeader, RingSchemaVersion+1)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := filepath.Join(wstestutil.CanonicalTempDir(t), tc.name)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, segmentName(1)), []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
				if got := recoverTailMetadata("s", dir); got != nil {
					t.Fatalf("newer format was not refused: got=%+v", got)
				}
			})
		}
	})

	t.Run("crash_fallback_torn_newest_header", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "fallback")
		_, hist := seedRichMetadataTailDir(t, dir, "fallback")
		// Segment 3 opens with a damaged header line followed by a valid fin line.
		var seg3 bytes.Buffer
		seg3.WriteString("{torn-header\n")
		fin, _ := encodeLine(line{T: lineFin, Source: "holder:3", Seq: 99})
		seg3.Write(fin)
		if err := os.WriteFile(filepath.Join(dir, segmentName(3)), seg3.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

		full := recoverTail("fallback", dir, hist)
		meta := recoverTailMetadata("fallback", dir, hist)
		assertRingMetadataEquivalent(t, full, meta)
		if meta.led.bounds["holder:1"] != 25 || meta.led.bounds["holder:3"] != 99 {
			t.Fatalf("fallback lost older/newer bounds: %v", meta.led.bounds)
		}
	})

	t.Run("stale_inventory_falls_back_to_listSegments", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "stale")
		_, hist := seedRichMetadataTailDir(t, dir, "stale")
		stale := []segment{
			{seq: 1, size: 100},
			{seq: 2, size: 100},
			{seq: 99, size: 100}, // vanished file
		}
		r, notExist := recoverTailMetadataFromSegments("stale", dir, stale, true, hist)
		if r != nil || !notExist {
			t.Fatalf("expected (nil, true) on stale inventory, got (%v, %v)", r != nil, notExist)
		}
	})
}

func TestDormantUncoveredSinglePassNoDoubleRecovery(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multi=%v", multi), func(t *testing.T) {
			clock := &fakeClock{now: time.Now().Add(time.Hour)}
			root := tempRoot(t)
			opts := dormantOptions(clock)
			s, _ := openTest(t, root, opts)
			dormantPressure(t, s)

			first := sourced("sess", 1, wsaudit.KindToolResult)
			first.Out = strings.Repeat("x", 180*1024)
			first.id.Seq = 50 // uncovered by Finalize(2)
			mustAppend(t, s, first)
			flush(t, s)
			if multi {
				windowWriter(t, s, func() error { s.sessions["sess"].ring.forceRotate = true; return nil })
				ev2 := sourced("sess", 2, wsaudit.KindToolResult)
				ev2.Out = strings.Repeat("y", 64*1024)
				mustAppend(t, s, ev2)
			}
			dormantFinalize(t, s, "sess", 2)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			// Reopen cold so sess is unloaded.
			s, _ = openTest(t, root, opts)
			dormantPressure(t, s)
			clock.Advance(dormancyGrace)

			wantRawSegs := 1
			if multi {
				wantRawSegs = 2
			}

			windowWriter(t, s, func() error {
				s.runnersKnown = true
				s.retentionStarted = true
				info := s.sessions["sess"]
				if info == nil || info.ring != nil || !info.scanned {
					return fmt.Errorf("fixture expected cold scanned sess, got %+v", info)
				}
				var recoveries, scans, dirReads, fileReads, tailOpens, headProbes int
				s.opts.retentionRecover = func() { recoveries++ }
				s.opts.dormantSealScan = func() { scans++ }
				origDir, origFile, origTail, origHead := readDir, readFile, openTailReader, readHead
				defer func() {
					readDir, readFile, openTailReader, readHead = origDir, origFile, origTail, origHead
				}()
				readDir = func(p string) ([]fs.DirEntry, error) {
					dirReads++
					return origDir(p)
				}
				readFile = func(p string) ([]byte, error) {
					fileReads++
					return origFile(p)
				}
				openTailReader = func(p string) (*os.File, error) {
					tailOpens++
					return origTail(p)
				}
				readHead = func(p string, n int) ([]byte, error) {
					headProbes++
					return origHead(p, n)
				}

				beforeIO := wsstate.FileIOCounters()
				state, err := s.retentionState(info)
				deltaIO := diffIOCounters(beforeIO, wsstate.FileIOCounters())
				t.Logf("cold dormant uncovered single-pass: multi=%v recoveries=%d scans=%d readDir=%d readFile=%d tailOpens=%d readHead=%d io=%v",
					multi, recoveries, scans, dirReads, fileReads, tailOpens, headProbes, deltaIO)
				if err != nil {
					return err
				}
				if state.dormant || !state.alive || !state.rawData {
					return fmt.Errorf("unexpected deferred state: %+v", state)
				}
				if recoveries != 1 {
					return fmt.Errorf("retentionRecover=%d, want 1 (double recovery)", recoveries)
				}
				if scans != 1 {
					return fmt.Errorf("dormantSealScan=%d, want 1", scans)
				}
				if dirReads != 0 {
					return fmt.Errorf("readDir=%d, want 0", dirReads)
				}
				if fileReads != 0 {
					return fmt.Errorf("readFile=%d, want 0", fileReads)
				}
				if tailOpens != 1 {
					return fmt.Errorf("openTailReader=%d, want 1", tailOpens)
				}
				if headProbes != wantRawSegs {
					return fmt.Errorf("readHead=%d, want %d (1 per RAW seg from freezeRingReadable, 0 redundant)", headProbes, wantRawSegs)
				}
				if info.retentionHeaders != nil {
					return fmt.Errorf("retentionHeaders leaked after retentionState: %+v", info.retentionHeaders)
				}
				// Second call hits RAM cache with 0 disk touches.
				if _, err := s.retentionState(info); err != nil {
					return err
				}
				if recoveries != 1 || scans != 1 || tailOpens != 1 || headProbes != wantRawSegs {
					return fmt.Errorf("cached deferral re-probed disk: rec=%d scans=%d tail=%d head=%d", recoveries, scans, tailOpens, headProbes)
				}
				return nil
			})
			retentionAccounting(t, s)
		})
	}
}

func TestColdDormantFileIOAndAllocBeforeAfter(t *testing.T) {
	const sessions = 24
	root := wstestutil.CanonicalTempDir(t)
	dirs := make([]string, sessions)
	segsByDir := make([][]segment, sessions)
	for i := 0; i < sessions; i++ {
		name := fmt.Sprintf("dormant-%02d", i)
		dir := filepath.Join(root, name)
		dirs[i] = dir
		seedRichMetadataTailDir(t, dir, name)
		segs, _, err := listSegments(dir)
		if err != nil {
			t.Fatal(err)
		}
		segsByDir[i] = segs
	}

	// BEFORE baseline: simulating the old double recoverTail() path (listSegments + ReadFile + full Envelope decode).
	beforeIOStart := wsstate.FileIOCounters()
	beforeAllocs := testing.AllocsPerRun(5, func() {
		for i, dir := range dirs {
			name := fmt.Sprintf("dormant-%02d", i)
			r1 := recoverTail(name, dir)
			if r1 == nil {
				t.Fatal("recoverTail returned nil")
			}
			r2 := recoverTail(name, dir)
			if r2 == nil {
				t.Fatal("second recoverTail returned nil")
			}
		}
	})
	beforeIODelta := diffIOCounters(beforeIOStart, wsstate.FileIOCounters())

	// AFTER path: single-pass recoverTailMetadataFromSegments with cached inventory (statTail=true).
	afterIOStart := wsstate.FileIOCounters()
	afterAllocs := testing.AllocsPerRun(5, func() {
		for i, dir := range dirs {
			name := fmt.Sprintf("dormant-%02d", i)
			segs := make([]segment, len(segsByDir[i]))
			copy(segs, segsByDir[i])
			r, notExist := recoverTailMetadataFromSegments(name, dir, segs, true)
			if r == nil || notExist {
				t.Fatalf("recoverTailMetadataFromSegments failed: r=%v notExist=%v", r != nil, notExist)
			}
		}
	})
	afterIODelta := diffIOCounters(afterIOStart, wsstate.FileIOCounters())

	t.Logf("BEFORE (2x recoverTail x %d sessions): allocs/run=%.0f read_dir=%d read_file=%d total_io=%d",
		sessions, beforeAllocs, beforeIODelta["file_io_read_dir"], beforeIODelta["file_io_read_file"], beforeIODelta["file_io_total"])
	t.Logf("AFTER  (1x recoverTailMetadata x %d sessions): allocs/run=%.0f read_dir=%d read_file=%d open=%d stat=%d read=%d total_io=%d",
		sessions, afterAllocs, afterIODelta["file_io_read_dir"], afterIODelta["file_io_read_file"],
		afterIODelta["file_io_open_file"], afterIODelta["file_io_stat"], afterIODelta["file_io_read"], afterIODelta["file_io_total"])

	if afterIODelta["file_io_read_dir"] != 0 {
		t.Fatalf("AFTER read_dir=%d, want 0", afterIODelta["file_io_read_dir"])
	}
	if afterIODelta["file_io_read_file"] != 0 {
		t.Fatalf("AFTER read_file=%d, want 0", afterIODelta["file_io_read_file"])
	}
	if beforeIODelta["file_io_read_dir"] == 0 || beforeIODelta["file_io_read_file"] == 0 {
		t.Fatalf("BEFORE fixture did not measure readDir/readFile: %v", beforeIODelta)
	}
	if afterAllocs >= beforeAllocs {
		t.Fatalf("expected fewer allocations after optimization: after=%.0f before=%.0f", afterAllocs, beforeAllocs)
	}
}

func BenchmarkRecoverTailFullVsMetadata(b *testing.B) {
	dir := filepath.Join(wstestutil.CanonicalTempDir(b), "bench-sess")
	_, hist := seedRichMetadataTailDir(b, dir, "bench-sess")
	// Add 20 large tool-result events so Envelope payloads dominate like production tails.
	p := filepath.Join(dir, segmentName(2))
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		b.Fatal(err)
	}
	payload := strings.Repeat("payload-bytes-", 1024)
	for i := 0; i < 20; i++ {
		ev := wsaudit.Envelope{
			Session: "bench-sess",
			Seq:     uint64(100 + i),
			ID:      fmt.Sprintf("bench-%d", i),
			Kind:    wsaudit.KindToolResult,
			At:      time.Date(2026, 12, 14, 12, 0, i, 0, time.UTC),
			In:      payload,
			Out:     payload,
			Meta:    map[string]any{"k1": payload[:512], "k2": i},
		}
		id := wsaudit.SourceID{Source: "holder:1", Seq: uint64(100 + i)}
		raw, err := encodeLine(line{T: lineEvent, Event: &ev, ID: &id})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := f.Write(raw); err != nil {
			b.Fatal(err)
		}
	}
	_ = f.Close()

	segs, _, err := listSegments(dir)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("before_full_recoverTail", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if r := recoverTail("bench-sess", dir, hist); r == nil {
				b.Fatal("nil ring")
			}
		}
	})
	b.Run("after_recoverTailMetadata_cached_inventory", func(b *testing.B) {
		b.ReportAllocs()
		work := make([]segment, len(segs))
		for i := 0; i < b.N; i++ {
			copy(work, segs)
			r, notExist := recoverTailMetadataFromSegments("bench-sess", dir, work, true, hist)
			if r == nil || notExist {
				b.Fatal("nil ring")
			}
		}
	})
}

// Keep json import explicitly exercised for line serialization diagnostics.
var _ = json.Valid

package wsauditstore

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type stallProbeCounts struct {
	head, dir, file, tail atomic.Int64
}

// Install and restore on the joined writer so hook replacement cannot race
// batch-end retention. Atomics also cover ReadPage's caller-side reads.
func countStallProbes(t *testing.T, s *Store) (*stallProbeCounts, func()) {
	t.Helper()
	counts := &stallProbeCounts{}
	originalHead, originalDir, originalFile, originalTail := readHead, readDir, readFile, openTailReader
	windowWriter(t, s, func() error {
		readHead = func(path string, n int) ([]byte, error) {
			counts.head.Add(1)
			return originalHead(path, n)
		}
		readDir = func(path string) ([]fs.DirEntry, error) {
			counts.dir.Add(1)
			return originalDir(path)
		}
		readFile = func(path string) ([]byte, error) {
			counts.file.Add(1)
			return originalFile(path)
		}
		openTailReader = func(path string) (*os.File, error) {
			counts.tail.Add(1)
			return originalTail(path)
		}
		return nil
	})
	restored := false
	restore := func() {
		if restored {
			return
		}
		windowWriter(t, s, func() error {
			readHead, readDir, readFile, openTailReader = originalHead, originalDir, originalFile, originalTail
			return nil
		})
		restored = true
	}
	t.Cleanup(restore)
	return counts, restore
}

func TestRetentionStallFastRelatchWithoutCandidates(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	mustAppend(t, s, sourced("delete", 1, wsaudit.KindToolResult))
	flush(t, s)
	retentionRun(t, s)
	var before retentionStall
	var fast uint64
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.segments.freezableCandidates() != 0 {
			return fmt.Errorf("fixture needs a zero-candidate stall")
		}
		before, fast = *s.retentionStall, s.retentionFastLatches
		return nil
	})
	start := retentionPassCount(t, s)
	probes, restore := countStallProbes(t, s)
	clock.Advance(10 * time.Second)
	beforeIO := wsstate.FileIOCounters()
	if err := s.DeleteSession(context.Background(), "delete"); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	windowWriter(t, s, func() error {
		stall := s.retentionStall
		if stall == nil || !stall.ageDue.Equal(before.ageDue) || !stall.recheck.Equal(before.recheck) || s.retentionFastLatches != fast+1 {
			return fmt.Errorf("delete failed to fast re-latch with original deadlines")
		}
		if s.segments.rawSize() <= s.limits.EffectiveRawBytes() || s.segments.freezableCandidates() != 0 {
			return fmt.Errorf("delete fixture lost protected soft excess")
		}
		return nil
	})
	diff := diffIOCounters(beforeIO, wsstate.FileIOCounters())
	// This fixture never borrows a reader: only the append handle closes, plus
	// the RAW/archive directory deletions.
	if diff["file_io_total"] != 3 || diff["file_io_close"] != 1 || diff["file_io_remove_all"] != 2 {
		t.Fatalf("delete I/O=%v, want one close + two remove_all operations", diff)
	}
	if probes.head.Load() != 0 || probes.dir.Load() != 0 || probes.file.Load() != 0 || probes.tail.Load() != 0 {
		t.Fatalf("fast re-latch probed disk: head=%d dir=%d file=%d tail=%d", probes.head.Load(), probes.dir.Load(), probes.file.Load(), probes.tail.Load())
	}
	restore()
	clock.Advance(48 * time.Hour)
	flush(t, s) // no deadline was armed; deletion preserves that state
	assertRetentionPassDelta(t, s, start, 0)
	retentionAccounting(t, s)
}

func TestRetentionStallNewLiveSessionsFastRelatch(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	for _, session := range []string{"parked-a", "parked-b"} {
		for seq := uint64(1); seq <= 8; seq++ {
			retentionPayload(t, s, session, seq, false)
		}
	}
	flush(t, s)
	retentionRun(t, s)
	var before retentionStall
	var fast uint64
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.segments.freezableCandidates() != 0 {
			return fmt.Errorf("fixture needs a zero-candidate stall")
		}
		before, fast = *s.retentionStall, s.retentionFastLatches
		return nil
	})
	start := retentionPassCount(t, s)
	probes, restore := countStallProbes(t, s)
	for n := 0; n < 4; n++ {
		clock.Advance(time.Second)
		mustAppend(t, s, sourced(fmt.Sprintf("new-%d", n), 1, wsaudit.KindToolResult))
		flush(t, s)
		windowWriter(t, s, func() error {
			stall := s.retentionStall
			if stall == nil || !stall.ageDue.Equal(before.ageDue) || !stall.recheck.Equal(before.recheck) || s.retentionFastLatches <= fast {
				return fmt.Errorf("new session failed to fast re-latch with original deadlines")
			}
			fast = s.retentionFastLatches
			entries, _ := s.segments.snapshot(fmt.Sprintf("new-%d", n))
			if len(entries) != 1 || entries[0].sealed || s.segments.freezableCandidates() != 0 {
				return fmt.Errorf("new session must have only an unsealed tail")
			}
			return nil
		})
	}
	assertRetentionPassDelta(t, s, start, 0)
	if probes.head.Load() != 0 {
		t.Fatalf("new unsealed sessions caused %d header probes", probes.head.Load())
	}
	// Their first rotation may conservatively cost a pass: no cached alive
	// metadata yet exists, so their floor is still MaxUint64.
	restore()
	retentionAccounting(t, s)
}

func TestRetentionStallFastRelatchCarriesArchiveAgeDue(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	windowWriter(t, s, func() error {
		s.limits.Retention = 30 * time.Second
		s.opts.IsAlive = func(session string) bool { return session != "closed" }
		return nil
	})
	retentionPayload(t, s, "closed", 1, false)
	retentionPayload(t, s, "closed", 2, true)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	mustAppend(t, s, sourced("delete", 1, wsaudit.KindToolResult))
	flush(t, s)
	retentionRun(t, s)
	retentionRun(t, s)
	var before retentionStall
	var fast uint64
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.retentionStall.ageDue.IsZero() || !s.retentionStall.ageDue.Equal(s.retentionStall.recheck) {
			return fmt.Errorf("fixture needs archive ageDue as wake deadline")
		}
		before, fast = *s.retentionStall, s.retentionFastLatches
		return nil
	})
	start := retentionPassCount(t, s)
	clock.Advance(10 * time.Second)
	if err := s.DeleteSession(context.Background(), "delete"); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.ageDue.Equal(before.ageDue) || !s.retentionStall.recheck.Equal(before.recheck) || s.retentionFastLatches != fast+1 {
			return fmt.Errorf("fast re-latch lost the archive deadline")
		}
		return nil
	})
	if raw, archive := retentionHasSeq(s, "closed", 1); raw || !archive {
		t.Fatalf("pre-deadline archive: RAW=%v archive=%v", raw, archive)
	}
	clock.Advance(before.ageDue.Sub(clock.Now()))
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if raw, archive := retentionHasSeq(s, "closed", 1); raw || archive {
		t.Fatalf("carried ageDue did not evict archive: RAW=%v archive=%v", raw, archive)
	}
	retentionAccounting(t, s)
}

func TestRawCapDeleteSamplesEpisodeBeforeNextAppendSmall(t *testing.T) {
	testRawCapDeleteSamplesEpisodeBeforeNextAppend(t, fastStress)
}

func testRawCapDeleteSamplesEpisodeBeforeNextAppend(t *testing.T, sc stressScale) {
	s, _, log := stalledRetentionFixtureScaled(t, sc)
	if n := strings.Count(log.String(), "RAW cap:"); n != 1 {
		t.Fatalf("initial reports=%d, want 1", n)
	}
	// Both jobs run inside one writer callback, so no batch-end retention can
	// sample RAW <= target between deletion and the append crossing the cap.
	windowWriter(t, s, func() error {
		start := s.retentionPasses.Load()
		reply := make(chan jobResult, 1)
		s.handle(job{kind: jobDelete, session: "parked", reply: reply})
		if err := (<-reply).err; err != nil {
			return err
		}
		if s.rawCapReported || s.segments.rawSize() > s.limits.EffectiveRawBytes() {
			return fmt.Errorf("delete job did not end the RAW cap episode")
		}
		it := sourced("replacement", 1, wsaudit.KindToolResult)
		it.Out = strings.Repeat("x", int(sc.n(250*1024)))
		for seq := uint64(1); seq <= 14; seq++ {
			it.Seq = seq
			it.ID = fmt.Sprintf("replacement-%d", seq)
			if err := s.appendEvent(it.Envelope, nil, wsaudit.SourceID{}, false); err != nil {
				return err
			}
		}
		if s.segments.rawSize() <= s.limits.EffectiveRawBytes() || s.retentionPasses.Load() != start {
			return fmt.Errorf("fixture must cross RAW target before the next pass")
		}
		return nil
	})
	flush(t, s)
	if n := strings.Count(log.String(), "RAW cap:"); n != 2 {
		t.Fatalf("delete/reappend reports=%d, want 2: %s", n, log.String())
	}
	retentionAccounting(t, s)
}

func TestRetentionStallProtectedRotationsPreserveLatchSmall(t *testing.T) {
	testRetentionStallProtectedRotationsPreserveLatch(t, fastStress)
}

func testRetentionStallProtectedRotationsPreserveLatch(t *testing.T, sc stressScale) {
	s, _, log := retentionFixtureScaled(t, sc)
	sessions := []string{"live-a", "live-b", "live-c"}
	for _, session := range sessions {
		for seq := uint64(1); seq <= 8; seq++ {
			retentionPayloadSized(t, s, sc.n(250*1024), session, seq, false)
		}
	}
	flush(t, s)
	retentionRun(t, s)
	var latch *retentionStall
	var revision, candidates, fastLatches uint64
	beforeSegments := make(map[string]int)
	rawCount := func(session string) int {
		entries, _ := s.segments.snapshot(session)
		n := 0
		for _, seg := range entries {
			if seg.raw {
				n++
			}
		}
		return n
	}
	windowWriter(t, s, func() error {
		latch = s.retentionStall
		if latch == nil || s.overTotal() || s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
			return fmt.Errorf("fixture needs latched soft RAW excess")
		}
		revision, candidates = s.segments.revision, s.segments.candidateRevision
		fastLatches = s.retentionFastLatches
		for _, session := range sessions {
			beforeSegments[session] = rawCount(session)
		}
		return nil
	})
	start := retentionPassCount(t, s)
	reports := strings.Count(log.String(), "RAW cap:")
	probes, restore := countStallProbes(t, s)
	beforeIO := wsstate.FileIOCounters()
	// Six actual size rotations: each live session grows from ~2 to ~6 MiB,
	// below its 8 MiB cap. Every append gets its own joined writer boundary.
	for seq := uint64(9); seq <= 24; seq++ {
		for _, session := range sessions {
			retentionPayloadSized(t, s, sc.n(250*1024), session, seq, false)
			flush(t, s)
		}
	}
	var rotations int
	windowWriter(t, s, func() error {
		if s.retentionStall != latch || s.segments.candidateRevision != candidates {
			return fmt.Errorf("protected rotations replaced the stall or changed candidates")
		}
		if s.segments.revision <= revision {
			return fmt.Errorf("rotation did not advance the page inventory fence")
		}
		for _, session := range sessions {
			grew := rawCount(session) - beforeSegments[session]
			if grew < 2 {
				return fmt.Errorf("%s RAW segments grew by %d, want at least two rotations", session, grew)
			}
			rotations += grew
		}
		return nil
	})
	diff := diffIOCounters(beforeIO, wsstate.FileIOCounters())
	assertRetentionPassDelta(t, s, start, 0)
	if probes.head.Load() != 0 || probes.dir.Load() != 0 || probes.file.Load() != 0 || probes.tail.Load() != 0 {
		t.Fatalf("protected rotations probed disk: head=%d dir=%d file=%d tail=%d", probes.head.Load(), probes.dir.Load(), probes.file.Load(), probes.tail.Load())
	}
	// Each rotation adds one open, one close, one seal timestamp and one
	// header write. No retention probes or other file operations are allowed.
	for key, want := range map[string]int64{
		"file_io_write":     48 + int64(rotations),
		"file_io_open_file": int64(rotations),
		"file_io_close":     int64(rotations),
		"file_io_chtimes":   int64(rotations),
		"file_io_read":      0,
		"file_io_read_dir":  0,
		"file_io_read_file": 0,
		"file_io_total":     48 + 4*int64(rotations),
	} {
		if diff[key] != want {
			t.Fatalf("rotation %s=%d want=%d; I/O=%v", key, diff[key], want, diff)
		}
	}
	if n := strings.Count(log.String(), "RAW cap:"); reports != 1 || n != reports {
		t.Fatalf("rotation RAW reports=%d -> %d, want one episode", reports, n)
	}
	restore()
	retentionPayloadSized(t, s, sc.n(250*1024), sessions[0], 25, true)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if raw, archive := retentionHasSeq(s, sessions[0], 1); raw || !archive {
		t.Fatalf("compaction did not freeze old segment: RAW=%v archive=%v", raw, archive)
	}
	windowWriter(t, s, func() error {
		if s.retentionFastLatches != fastLatches {
			return fmt.Errorf("candidate-producing compaction used fast re-latch")
		}
		if s.retentionStall == latch {
			return fmt.Errorf("compaction left the old stall latched")
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionStallClosedArchiveAgeDeadline(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(session string) bool { return session != "closed" }
		return nil
	})
	retentionPayload(t, s, "closed", 1, false)
	retentionPayload(t, s, "closed", 2, true)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	flush(t, s)
	retentionRun(t, s) // freeze closed data, retaining its empty RAW recovery tail
	retentionRun(t, s) // no progress: latch the remaining protected pressure
	if raw, archive := retentionHasSeq(s, "closed", 1); raw || !archive {
		t.Fatalf("missing closed archive: RAW=%v archive=%v", raw, archive)
	}
	var due time.Time
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.retentionStall.ageDue.IsZero() {
			return fmt.Errorf("stall lost the closed archive's age deadline")
		}
		due = s.retentionStall.ageDue
		return nil
	})
	start := retentionPassCount(t, s)
	// Equality at the age cutoff retains the archive without a pass.
	clock.Advance(due.Sub(clock.Now()) - time.Nanosecond)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	if raw, archive := retentionHasSeq(s, "closed", 1); raw || !archive {
		t.Fatalf("deadline evicted archive at age equality: RAW=%v archive=%v", raw, archive)
	}
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.ageDue.Equal(due) || !clock.Now().Before(s.retentionStall.recheck) {
			return fmt.Errorf("latch lost its age deadline")
		}
		return nil
	})
	start = retentionPassCount(t, s)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	clock.Advance(time.Nanosecond)
	flush(t, s) // ageDue, without any sweep
	assertRetentionPassDelta(t, s, start, 1)
	if raw, archive := retentionHasSeq(s, "closed", 1); raw || archive {
		t.Fatalf("deadline retained closed archive: RAW=%v archive=%v", raw, archive)
	}
	retentionAccounting(t, s)
}

func TestRetentionStallNoDeadlineWithoutTrigger(t *testing.T) {
	s, clock, log := stalledRetentionFixture(t)
	start := retentionPassCount(t, s)
	var latch *retentionStall
	windowWriter(t, s, func() error { latch = s.retentionStall; return nil })
	clock.Advance(48 * time.Hour)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.retentionStall != latch || !s.retentionStall.recheck.IsZero() {
			return fmt.Errorf("time alone replaced an indefinite latch")
		}
		return nil
	})
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	if n := strings.Count(log.String(), "RAW cap:"); n != 1 {
		t.Fatalf("time repeated RAW report: %d lines", n)
	}
	retentionAccounting(t, s)
}

func TestRetentionStallCallbackOnlyCloseNeedsPush(t *testing.T) {
	s, clock, _ := stalledRetentionFixture(t)
	var closed atomic.Bool
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(string) bool { return !closed.Load() }
		return nil
	})
	start := retentionPassCount(t, s)
	closed.Store(true) // no Touch, sweep, compaction or inventory notification
	retentionPayload(t, s, "parked", 15, false)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	if raw, archive := retentionHasSeq(s, "parked", 1); !raw || archive {
		t.Fatalf("callback-only close froze without push: RAW=%v archive=%v", raw, archive)
	}
	clock.Advance(6 * time.Hour)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	s.Touch("parked", time.Time{})
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	// The lifecycle push forces callback re-evaluation.
	if raw, archive := retentionHasSeq(s, "parked", 1); raw || !archive {
		t.Fatalf("push did not discover close: RAW=%v archive=%v", raw, archive)
	}
	retentionAccounting(t, s)
}

func TestReadPageStalledVisibilityAndReadBarrier(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	start := retentionPassCount(t, s)
	probes, restore := countStallProbes(t, s)
	for seq := uint64(15); seq <= 19; seq++ {
		it := sourced("parked", seq, wsaudit.KindToolResult)
		mustAppend(t, s, it) // deliberately no Flush before the read
		for n := 0; n < 3; n++ {
			page, err := s.ReadPage(context.Background(), "parked", EventReadQuery{EventID: it.ID, MaxRecords: 1})
			if err != nil || len(page.Events) != 1 || page.Events[0].ID != it.ID || page.Events[0].Out != it.Out {
				t.Fatalf("pending append %s not visible: events=%v err=%v", it.ID, page.Events, err)
			}
		}
	}
	assertRetentionPassDelta(t, s, start, 0)
	// Body reads belong to ReadPage. Header/directory probes would be
	// retention work; the resident page path needs neither.
	if probes.head.Load() != 0 || probes.dir.Load() != 0 {
		t.Fatalf("stalled ReadPage retention probes: head=%d dir=%d", probes.head.Load(), probes.dir.Load())
	}
	restore()
	windowWriter(t, s, func() error {
		// Invalidate inside the writer fixture: windowWriter's own barrier
		// would otherwise run the due pass before this observation.
		s.retentionStall = nil
		s.retentionPending = true
		start = s.retentionPasses.Load()
		reply := make(chan jobResult, 1)
		s.handle(job{kind: jobFlushRead, reply: reply})
		select {
		case result := <-reply:
			if result.err != nil {
				return result.err
			}
		default:
			return fmt.Errorf("read flush did not reply")
		}
		if s.retentionPasses.Load() != start || !s.retentionPending {
			return fmt.Errorf("read reply serviced retention: passes=%d -> %d pending=%v", start, s.retentionPasses.Load(), s.retentionPending)
		}
		return nil
	})
	flush(t, s) // join batch-end retention after the read reply
	assertRetentionPassDelta(t, s, start, 1)
}

func TestReadPagePendingRetentionCoalesces(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	var start uint64
	windowWriter(t, s, func() error {
		s.retentionStall = nil
		s.retentionPending = true
		start = s.retentionPasses.Load()
		return nil
	})
	for n := 0; n < 5; n++ {
		page, err := s.ReadPage(context.Background(), "parked", EventReadQuery{EventID: "ev-14", MaxRecords: 1})
		if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ev-14" {
			t.Fatalf("read %d: events=%v err=%v", n, page.Events, err)
		}
	}
	if delta := retentionPassCount(t, s) - start; delta > 1 {
		t.Fatalf("five reads ran %d passes, want at most one coalesced pass", delta)
	}
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
}

func TestRawCapLogWordingAndEpisodes(t *testing.T) {
	s, clock, log := stalledRetentionFixture(t)
	raw, target := s.segments.rawSize(), s.limits.EffectiveRawBytes()
	checkReport := func(want int) {
		t.Helper()
		var lines []string
		for _, line := range strings.Split(log.String(), "\n") {
			if at := strings.Index(line, "RAW cap:"); at >= 0 {
				lines = append(lines, line[at:])
			}
		}
		if len(lines) != want {
			t.Fatalf("RAW reports=%d want=%d: %s", len(lines), want, log.String())
		}
		for _, line := range lines {
			var excess, total, reportedTarget int64
			n, err := fmt.Sscanf(line, "RAW cap: %d excess bytes (%d total vs %d target); protected or unavailable segments are kept", &excess, &total, &reportedTarget)
			if err != nil || n != 3 || excess != total-reportedTarget || total != raw || reportedTarget != target {
				t.Fatalf("bad RAW report %q: excess=%d total=%d target=%d, observed RAW=%d target=%d err=%v", line, excess, total, reportedTarget, raw, target, err)
			}
		}
	}
	checkReport(1)
	for _, trigger := range []string{"limits", "rearm", "sweep", "elapsed"} {
		start := retentionPassCount(t, s)
		switch trigger {
		case "limits":
			windowWriter(t, s, func() error { s.limits.Retention += time.Hour; return nil })
		case "rearm":
			windowWriter(t, s, func() error { s.rearmRetention(); return nil })
		case "sweep":
			if err := s.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
		case "elapsed":
			clock.Advance(48 * time.Hour)
		}
		flush(t, s)
		want := uint64(1)
		if trigger == "elapsed" {
			want = 0
		}
		assertRetentionPassDelta(t, s, start, want)
		if s.segments.rawSize() <= target {
			t.Fatalf("%s ended the excess episode", trigger)
		}
		checkReport(1)
	}
	windowWriter(t, s, func() error {
		s.limits.RawBytes = raw + 1
		s.scheduleRetention() // RAW <= target ends the continuous episode
		if s.rawCapReported || s.segments.rawSize() > s.limits.EffectiveRawBytes() {
			return fmt.Errorf("RAW <= target did not end the log episode")
		}
		return nil
	})
	flush(t, s)
	checkReport(1)
	windowWriter(t, s, func() error {
		s.limits.RawBytes = target
		s.scheduleRetention()
		return nil
	})
	flush(t, s)
	checkReport(2)
	flush(t, s)
	checkReport(2)
	retentionAccounting(t, s)
}

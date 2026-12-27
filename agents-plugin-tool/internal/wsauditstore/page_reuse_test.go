package wsauditstore

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestReadPageContextReusesOversizedSegmentWithinCallBudget(t *testing.T) {
	testPageContextReuseBudget(t, 64<<10, true)
}
func TestReadPageContextOverCallBudgetReinspectsBoundedly(t *testing.T) {
	testPageContextReuseBudget(t, 2<<10, false)
}
func testPageContextReuseBudget(t *testing.T, cap int, fits bool) {
	t.Helper()
	peak := -1
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
		o.pageSegmentBytes, o.pageSegmentAdmission = cap, 1024
		o.pageReuseObserved = func(bytes int) { peak = bytes }
	})
	for i := uint64(1); i <= 20; i++ {
		kind := wsaudit.KindToolResult
		if i == 1 {
			kind = wsaudit.KindToolCall
		}
		ev := sourced("sess", i, kind)
		ev.CallID = "archive-call"
		mustAppend(t, s, ev)
	}
	mustAppend(t, s, sourced("sess", 21, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	var archive retainedSegment
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 1 {
			archiveFreeze(t, s, seg.id)
		}
	}
	entries, _ = s.segments.snapshot("sess")
	for _, seg := range entries {
		if !seg.raw {
			archive = seg
		}
	}
	if archive.archiveName == "" {
		t.Fatal("missing archive fixture")
	}
	// Calibrate the inspect reader site without publishing segment metadata.
	before := wsstate.FileIOCounters()
	if err := s.inspectArchive(context.Background(), archive, nil, func(readMetadata, recordRef) (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	baseline := wsstate.FileIOCounters()
	var inspectSite string
	for key, value := range baseline {
		if strings.Contains(key, "file_io_site:wsauditstore/counted_readers.go:") && value > before[key] {
			if inspectSite != "" {
				t.Fatalf("ambiguous inspect sites: %s and %s", inspectSite, key)
			}
			inspectSite = key
		}
	}
	if inspectSite == "" {
		t.Fatal("inspect reader was not counted")
	}
	one := baseline[inspectSite] - before[inspectSite]
	before = wsstate.FileIOCounters()
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, WithContext: true, CallID: "archive-call", MaxRecords: 30})
	after := wsstate.FileIOCounters()
	if err != nil || len(p.Events) != 20 || len(p.Context) != 20 {
		t.Fatalf("page=%+v err=%v", p, err)
	}
	streams := int64(2)
	if fits {
		streams = 1
	}
	if got := after[inspectSite] - before[inspectSite]; got != streams*one {
		t.Fatalf("inspect reads=%d want %d streams x %d reads", got, streams, one)
	}
	if peak < 0 || peak > cap || (fits && peak <= 1024) || (!fits && peak != 0) {
		t.Fatalf("peak charge=%d cap=%d fits=%v", peak, cap, fits)
	}
	if c := s.cachedSegment(segmentPageKey(s.sessions["sess"], archive)); c != nil {
		t.Fatalf("oversize segment admitted: %d", c.bytes)
	}
}

func TestPageSegmentReuseAggregateCap(t *testing.T) {
	reuse := &pageSegmentReuse{limit: 100}
	for i := 0; i < 10; i++ {
		reuse.add(pageSegmentKey{name: fmt.Sprint(i)}, &pageSegment{bytes: 30})
		if reuse.bytes > reuse.limit {
			t.Fatalf("charge=%d limit=%d", reuse.bytes, reuse.limit)
		}
	}
	if reuse.bytes != 90 || len(reuse.segments) != 3 {
		t.Fatalf("reuse=%+v", reuse)
	}
}

package wsauditstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestHistoryFreezeDoesNotClearEarlierRealCut(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		_, err := info.ring.dropOldest()
		s.account(info)
		return err
	})
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.id.seq == 2 {
			archiveFreeze(t, s, seg.id)
		}
	}
	historyAssertView(t, s, true)
	historyUnload(t, s)
	historyAssertView(t, s, true)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, nil)
	historyAssertView(t, reopened, true)
	if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if h := reopened.historyState("sess"); !h.Known || !h.Cut || h.ArchiveSegments != 1 {
		t.Fatalf("history=%+v", h)
	}
}

func TestHistoryArchiveDeletionIntentSurvivesCrash(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprint(deleted), func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			archiveFreeze(t, s, first.id)
			seg := archiveEntry(t, s, first.id)
			windowWriter(t, s, func() error {
				loss, err := s.checkpointHistoryDrop(s.sessions["sess"], seg)
				if err != nil {
					return err
				}
				if !loss {
					return fmt.Errorf("current generation was not recognized")
				}
				if deleted {
					return os.Remove(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName))
				}
				return nil
			})
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
			historyAssertView(t, reopened, deleted)
			if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
				t.Fatal(err)
			}
			if got := reopened.historyState("sess"); got.Cut != deleted {
				t.Fatalf("history=%+v deleted=%v", got, deleted)
			}
		})
	}
}

func TestHistoryOldArchiveEvictionDoesNotTaintNewGeneration(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	old := archiveEntry(t, s, first.id)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "sess")); err != nil {
		t.Fatal(err)
	}
	fresh, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	mustAppend(t, fresh, sourced("sess", 1, wsaudit.KindToolResult))
	mustAppend(t, fresh, sourced("sess", 2, wsaudit.KindCompaction))
	flush(t, fresh)
	windowWriter(t, fresh, func() error { return fresh.evictRetainedSegment(fresh.sessions["sess"], old) })
	historyAssertView(t, fresh, false)
	if h := fresh.historyState("sess"); !h.Known || h.Cut || h.ArchivedPrefix || h.ArchiveSegments != 0 {
		t.Fatalf("new generation=%+v", h)
	}
	if got := fresh.Recover("sess", "holder:1"); got.MaxSeq != 2 || got.Boundary != 0 {
		t.Fatalf("recovery=%+v", got)
	}
	historyUnload(t, fresh)
	historyAssertView(t, fresh, false)
}

func TestHistoryLegacyFreezeAnchorsProvenance(t *testing.T) {
	root := tempRoot(t)
	dir := filepath.Join(root, "sess")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 2; seq++ {
		ev := sourced("sess", seq, wsaudit.KindToolResult)
		raw, err := encodeLine(line{T: lineHeader, V: 1, Session: "sess", State: &headerState{MaxSeq: seq - 1}})
		if err != nil {
			t.Fatal(err)
		}
		event, err := encodeLine(line{T: lineEvent, Event: &ev.Envelope, ID: &ev.id})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, segmentName(seq)), append(raw, event...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := openTest(t, root, func(o *Options) { o.IsAlive = func(string) bool { return false }; o.IdleCheckInterval = -1 })
	entries, _ := s.segments.snapshot("sess")
	var first retainedSegment
	for _, seg := range entries {
		if seg.id.seq == 1 {
			first = seg
		}
	}
	archiveFreeze(t, s, first.id)
	if _, err := s.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	h := s.historyState("sess")
	if h.Cut || h.Generation == "" || h.ArchiveSegments != 1 {
		t.Fatalf("legacy history=%+v", h)
	}
	// Freeze the second legacy RAW too. Its original header has no token;
	// coverage must survive an old writer discarding optional index fields.
	entries, _ = s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 2 {
			archiveFreeze(t, s, seg.id)
		}
	}
	historyUnload(t, s)
	historyAssertView(t, s, false)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if indexPattern.MatchString(file.Name()) {
			if err := os.WriteFile(filepath.Join(root, file.Name()), []byte("{\"snap\":[{\"dir\":\"sess\",\"session\":\"sess\",\"seen\":\"\"}]}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	reopened, _ := openTest(t, root, nil)
	historyAssertView(t, reopened, false)
	if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if state := reopened.historyState("sess"); state.Cut || state.ArchiveSegments != 2 {
		t.Fatalf("legacy generations=%+v", state)
	}
}

func TestHistoryIndexSnapshotIncludesUnseenRing(t *testing.T) {
	root := tempRoot(t)
	dir := filepath.Join(root, "sess")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := newRing("sess", dir)
	for seq := uint64(1); seq <= 2; seq++ {
		raw, err := fixture.headerLine()
		if err != nil {
			t.Fatal(err)
		}
		ev := sourced("sess", seq, wsaudit.KindToolResult)
		event, err := encodeLine(line{T: lineEvent, Event: &ev.Envelope, ID: &ev.id})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, segmentName(seq)), append(raw, event...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := openTest(t, root, func(o *Options) { o.IsAlive = func(string) bool { return false }; o.IdleCheckInterval = -1 })
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 1 {
			archiveFreeze(t, s, seg.id)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, indexName(1)))
	if err != nil {
		t.Fatal(err)
	}
	var ln indexLine
	if err := json.Unmarshal(bytes.TrimSpace(raw), &ln); err != nil {
		t.Fatal(err)
	}
	if len(ln.Snap) != 1 || ln.Snap[0].History == nil || len(ln.Snap[0].History.Frozen) != 1 {
		t.Fatalf("history absent from lifecycle-free snapshot: %s", raw)
	}
}

func TestHistoryRawDuplicateTrimDoesNotClaimLoss(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	archiveRestoreRaw(t, s, first, raw)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Startup deferral keeps the interrupted dual copy intact. SessionBytes
	// can still trim RAW while the registry gate defers archive reconciliation.
	reopened, _ := openTest(t, root, func(o *Options) { o.DeferFirstSweep = true; o.IdleCheckInterval = -1 })
	windowWriter(t, reopened, func() error {
		info, err := reopened.info("sess", false)
		if err != nil {
			return err
		}
		if len(info.ring.segs) != 2 {
			return fmt.Errorf("duplicate was reconciled before registry startup")
		}
		if _, err := info.ring.dropOldest(); err != nil {
			return err
		}
		reopened.account(info)
		if info.ring.cut {
			return fmt.Errorf("RAW duplicate was reported lost")
		}
		return nil
	})
	historyAssertView(t, reopened, false)
	historyUnload(t, reopened)
	historyAssertView(t, reopened, false)
}

func TestHistoryAccessorRejectsUnvalidatedIndexWindow(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.DeferFirstSweep = true; o.IdleCheckInterval = -1 })
	if h := reopened.historyState("sess"); h.Known || h.WindowKnown || h.ArchiveSegments != 1 {
		t.Fatalf("unvalidated index history=%+v", h)
	}
	if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if h := reopened.historyState("sess"); !h.Known || !h.WindowKnown || h.WindowSeq != 2 {
		t.Fatalf("validated history=%+v", h)
	}
	windowWriter(t, reopened, func() error { return reopened.forgetRing(reopened.sessions["sess"]) })
	if h := reopened.historyState("sess"); h.Known || h.WindowKnown || h.ArchiveSegments != 1 {
		t.Fatalf("archive-only history=%+v", h)
	}
}

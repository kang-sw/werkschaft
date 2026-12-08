package wsauditstore

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func historyUnload(t *testing.T, s *Store) {
	t.Helper()
	windowWriter(t, s, func() error {
		if !s.unloadRing(s.sessions["sess"], false, s.opts.Now(), nil) {
			return fmt.Errorf("did not unload")
		}
		return nil
	})
}

func historyAssertView(t *testing.T, s *Store, cut bool) {
	t.Helper()
	v, err := s.View(context.Background(), "sess")
	if err != nil || v.Cut != cut {
		t.Fatalf("view cut=%v want=%v err=%v", v.Cut, cut, err)
	}
}

func TestHistoryFreezeUnloadReopenPreservesLoss(t *testing.T) {
	for _, trim := range []bool{false, true} {
		t.Run(fmt.Sprint(trim), func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			archiveFreeze(t, s, first.id)
			id := wsaudit.SourceID{Source: "holder:1", Seq: 9}
			if err := s.RecordLoss(context.Background(), "sess", id, "unavailable"); err != nil {
				t.Fatal(err)
			}
			mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
			flush(t, s)
			if trim {
				windowWriter(t, s, func() error {
					info := s.sessions["sess"]
					_, err := info.ring.dropOldest() // RAW 2, after archived prefix 1
					s.account(info)
					return err
				})
			}
			historyAssertView(t, s, trim)
			historyUnload(t, s)
			historyAssertView(t, s, trim)
			state := s.historyState("sess")
			if !state.Known || !state.ArchivedPrefix || state.ArchiveSegments != 1 || state.Cut != trim || !state.WindowKnown || state.WindowSeq != 3 {
				t.Fatalf("unloaded history=%+v", state)
			}
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
			before := wsstate.FileIOCounters()
			historyAssertView(t, reopened, trim) // cold replay before load
			after := wsstate.FileIOCounters()
			if after["file_io_open_file"] != before["file_io_open_file"] {
				t.Fatal("known RAW coverage opened an archive")
			}
			windowWriter(t, reopened, func() error {
				info, err := reopened.info("sess", false)
				if err != nil {
					return err
				}
				r := info.ring
				if r.cut != trim || !r.archived || r.windowSeq != 3 {
					return fmt.Errorf("recovered cut=%v archive=%v window=%d", r.cut, r.archived, r.windowSeq)
				}
				r.led.mu.Lock()
				defer r.led.mu.Unlock()
				if r.led.loss != 1 {
					return fmt.Errorf("loss=%d want exactly 1", r.led.loss)
				}
				return nil
			})
			if got := reopened.Recover("sess", "holder:1"); got.MaxSeq != 3 || got.Boundary != 1 {
				t.Fatalf("recovery=%+v", got)
			}
		})
	}
}

func TestHistoryRecoverTailUsesListedGapsAndKnownWindow(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	windowWriter(t, s, func() error {
		r := s.sessions["sess"].ring
		r.forceRotate = true
		_, err := r.write(nil, s.limits.SegmentBytes(), s.limits.SessionBytes, nil)
		s.account(s.sessions["sess"])
		return err
	})
	historyUnload(t, s)
	// The newest header is torn; recoverTail must seed from RAW 3, without
	// replaying the compaction in RAW 2 or consulting archive source ledgers.
	path := filepath.Join(s.opts.Root, "sess", segmentName(4))
	if err := os.WriteFile(path, []byte(`{"t":"h"`), 0o600); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		r := s.recoverHistoryTail(info, filepath.Join(s.opts.Root, "sess"))
		if r == nil {
			return fmt.Errorf("no partial recovery")
		}
		defer r.retire()
		if r.cut || !r.archived || r.windowSeq != 2 || len(r.events) != 0 || len(r.segs) != 3 {
			return fmt.Errorf("partial cut=%v archive=%v window=%d events=%d segs=%d", r.cut, r.archived, r.windowSeq, len(r.events), len(r.segs))
		}
		return nil
	})
}

func TestHistoryCrashBeforeRawUnlinkAndIndexFailure(t *testing.T) {
	for _, fault := range []string{"unlink", "index"} {
		t.Run(fault, func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			windowWriter(t, s, func() error {
				oldRemove, oldWrite := removeFile, writeFile
				defer func() { removeFile, writeFile = oldRemove, oldWrite }()
				removeFile = func(path string) error {
					if fault == "unlink" && path == filepath.Join(s.opts.Root, "sess", segmentName(1)) {
						return fs.ErrPermission
					}
					return oldRemove(path)
				}
				writeFile = func(f *os.File, p []byte) (int, error) {
					if fault == "index" && strings.HasPrefix(filepath.Base(f.Name()), "index-") {
						return 0, fs.ErrPermission
					}
					return oldWrite(f, p)
				}
				if err := s.freezeSegment(first.id); err == nil {
					return fmt.Errorf("fault not observed")
				}
				if _, err := os.Stat(filepath.Join(s.opts.Root, "sess", segmentName(1))); err != nil {
					return fmt.Errorf("RAW lost before recovery metadata: %w", err)
				}
				return nil
			})
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
			if archiveEntry(t, reopened, first.id).raw {
				t.Fatal("interrupted unlink not reconciled")
			}
			historyAssertView(t, reopened, false)
			if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
				t.Fatal(err)
			}
			if h := reopened.historyState("sess"); !h.Known || h.Cut || h.ArchiveSegments != 1 {
				t.Fatalf("history=%+v", h)
			}
		})
	}
}

func TestHistoryDowngradeIndexRewriteAndGenerationReset(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	oldGeneration := s.historyState("sess").Generation
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Simulate an old fixed-struct index snapshot dropping optional fields.
	oldIndex := indexLine{Snap: []indexEntry{{Dir: "sess", Session: "sess", Seen: formatTime(first.sealTime())}}}
	raw, err := json.Marshal(oldIndex)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, indexName(1)), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	historyAssertUnknownThenInspect(t, reopened, oldGeneration) // explicit reads restore coverage, never archive ledger
	if _, err := reopened.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if h := reopened.historyState("sess"); h.Cut || h.Generation != oldGeneration {
		t.Fatalf("rewritten index=%+v", h)
	}
	mustAppend(t, reopened, sourced("sess", 3, wsaudit.KindCompaction))
	flush(t, reopened)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	// Old trim drops RAW 2 while the sibling archive survives: RAW 2 really
	// was lost, and the surviving header must keep that distinction.
	if err := os.Remove(filepath.Join(root, "sess", segmentName(2))); err != nil {
		t.Fatal(err)
	}
	trimmed, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	historyAssertView(t, trimmed, true)
	if err := trimmed.Close(); err != nil {
		t.Fatal(err)
	}
	// Old sweep removes the RAW directory, then its old writer starts seq 1.
	dir := filepath.Join(root, "sess")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ev := sourced("sess", 1, wsaudit.KindToolResult)
	evline, err := encodeLine(line{T: lineEvent, Event: &ev.Envelope, ID: &ev.id})
	if err != nil {
		t.Fatal(err)
	}
	raw = append([]byte("{\"t\":\"h\",\"v\":1,\"session\":\"sess\",\"state\":{}}\n"), evline...)
	if err := os.WriteFile(filepath.Join(dir, segmentName(1)), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	historyAssertView(t, fresh, false)
	if _, err := fresh.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if got := fresh.Recover("sess", "holder:1"); got.MaxSeq != 1 || got.Boundary != 0 {
		t.Fatalf("old archive ledger leaked: %+v", got)
	}
	mustAppend(t, fresh, sourced("sess", 2, wsaudit.KindCompaction))
	flush(t, fresh)
	h := fresh.historyState("sess")
	if h.Generation == oldGeneration || h.Cut || h.ArchiveSegments != 1 {
		t.Fatalf("new generation=%+v old=%s", h, oldGeneration)
	}
}

func TestHistoryAccessorConcurrentFreezeAndUnload(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	entered, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	var once sync.Once
	finish := func() { once.Do(func() { close(done) }); wg.Wait() }
	t.Cleanup(finish)
	bad := make(chan sessionHistory, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(entered)
		for {
			select {
			case <-done:
				return
			default:
				h := s.historyState("sess")
				if h.Known && (h.Cut || !h.WindowKnown || h.WindowSeq != 2 || h.Generation == "" || h.ArchiveSegments > 1) {
					bad <- h
					return
				}
			}
		}
	}()
	<-entered
	archiveFreeze(t, s, first.id)
	historyUnload(t, s)
	finish()
	select {
	case h := <-bad:
		t.Fatalf("inconsistent concurrent history=%+v", h)
	default:
	}
	before := wsstate.FileIOCounters()
	h := s.historyState("sess")
	after := wsstate.FileIOCounters()
	if after["file_io_total"] != before["file_io_total"] {
		t.Fatal("RAM accessor touched files")
	}
	if !h.Known || h.Cut || !h.ArchivedPrefix || h.ArchiveSegments != 1 || h.Generation == "" || !h.WindowKnown || h.WindowSeq != 2 {
		t.Fatalf("history=%+v", h)
	}
}

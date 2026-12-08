package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func archiveSeed(t *testing.T, mutate func(*Options)) (*Store, retainedSegment, []byte) {
	t.Helper()
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
		if mutate != nil {
			mutate(o)
		}
	})
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	if err := s.Finalize(context.Background(), "sess", "holder:1", 1); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	var first retainedSegment
	for _, seg := range entries {
		if seg.id.seq == 1 {
			first = seg
		}
	}
	if !first.sealed || !first.raw || first.id.seal == 0 {
		t.Fatalf("no sealed first segment: %+v", entries)
	}
	raw, err := os.ReadFile(filepath.Join(s.opts.Root, "sess", segmentName(1)))
	if err != nil {
		t.Fatal(err)
	}
	return s, first, raw
}

func archiveBody(t *testing.T, s *Store, seg retainedSegment) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func archiveEntry(t *testing.T, s *Store, id segmentIdentity) retainedSegment {
	t.Helper()
	entries, _ := s.segments.snapshot(id.dir)
	for _, seg := range entries {
		if seg.id == id {
			return seg
		}
	}
	t.Fatalf("segment %v missing from %v", id, entries)
	return retainedSegment{}
}

func archiveFreeze(t *testing.T, s *Store, id segmentIdentity) {
	t.Helper()
	windowWriter(t, s, func() error { return s.freezeSegment(id) })
}

func TestArchiveFreezeExactBytesAccountingAndRecovery(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	before := wsstate.FileIOCounters()
	archiveFreeze(t, s, first.id)
	after := wsstate.FileIOCounters()
	if n := after["file_io_rename"] - before["file_io_rename"]; n != 1 {
		t.Fatalf("renames=%d want 1", n)
	}
	if n := after["file_io_remove"] - before["file_io_remove"]; n != 1 {
		t.Fatalf("unlinks=%d want 1", n)
	}
	if n := after["file_io_mkdir"] - before["file_io_mkdir"]; n != 1 {
		t.Fatalf("mkdir=%d want 1", n)
	}
	seg := archiveEntry(t, s, first.id)
	if seg.raw || seg.archiveSize <= 0 || !bytes.Equal(archiveBody(t, s, seg), raw) {
		t.Fatalf("freeze changed bytes or representation: %+v", seg)
	}
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		r := info.ring
		if !r.archived || r.cut || len(r.events) != 1 || len(r.segs) != 1 {
			return fmt.Errorf("ring: archived=%v cut=%v events=%d segs=%d", r.archived, r.cut, len(r.events), len(r.segs))
		}
		if s.total != info.bytes+seg.archiveSize {
			return fmt.Errorf("total %d != RAW %d + gzip %d", s.total, info.bytes, seg.archiveSize)
		}
		return nil
	})
	if s.Retained("sess", sourced("sess", 1, wsaudit.KindToolResult).id) {
		t.Fatal("archived source still retained in RAW")
	}
	if rec := s.Recover("sess", "holder:1"); rec.MaxSeq != 2 || rec.Boundary != 1 {
		t.Fatalf("recovery=%+v", rec)
	}
	if _, err := os.Stat(filepath.Join(s.opts.Root, "sess", segmentName(1))); !os.IsNotExist(err) {
		t.Fatalf("RAW survived freeze: %v", err)
	}
}

func TestArchiveFreezeFaultsKeepAuthoritativeCopy(t *testing.T) {
	for _, fault := range []string{"write", "short-copy", "rename", "unlink", "cleanup"} {
		t.Run(fault, func(t *testing.T) {
			s, first, original := archiveSeed(t, nil)
			windowWriter(t, s, func() error {
				before := s.total
				oldCopy, oldRename, oldRemove := archiveCopy, archiveRename, removeFile
				defer func() { archiveCopy, archiveRename, removeFile = oldCopy, oldRename, oldRemove }()
				if fault == "write" || fault == "cleanup" {
					archiveCopy = func(dst io.Writer, src io.Reader) (int64, error) {
						n, _ := io.CopyN(dst, src, 8)
						return n, fs.ErrPermission
					}
				}
				if fault == "short-copy" {
					archiveCopy = func(io.Writer, io.Reader) (int64, error) { return 0, nil }
				}
				if fault == "rename" {
					archiveRename = func(string, string) error { return fs.ErrPermission }
				}
				if fault == "unlink" || fault == "cleanup" {
					removeFile = func(path string) error {
						if (fault == "unlink" && path == filepath.Join(s.opts.Root, "sess", segmentName(1))) ||
							(fault == "cleanup" && strings.HasPrefix(filepath.Base(path), archiveTempPrefix)) {
							return fs.ErrPermission
						}
						return oldRemove(path)
					}
				}
				if err := s.freezeSegment(first.id); err == nil {
					return errors.New("fault was not surfaced")
				}
				raw, err := os.ReadFile(filepath.Join(s.opts.Root, "sess", segmentName(1)))
				if err != nil || !bytes.Equal(raw, original) {
					return fmt.Errorf("only good RAW damaged: %v", err)
				}
				seg := archiveEntry(t, s, first.id)
				if fault == "unlink" {
					if seg.archiveName == "" || !seg.raw || s.total != before+seg.archiveSize {
						return fmt.Errorf("dual copy unaccounted: total=%d before=%d seg=%+v", s.total, before, seg)
					}
					s.sessions["sess"].evictFailed = false
					archiveCopy, archiveRename, removeFile = oldCopy, oldRename, oldRemove
					if err := s.freezeSegment(first.id); err != nil {
						return err
					}
					entries, err := os.ReadDir(filepath.Join(s.opts.ArchiveRoot, "sess"))
					if err != nil || len(entries) != 1 {
						return fmt.Errorf("retry refroze segment: %v %v", entries, err)
					}
				} else if fault == "cleanup" {
					if len(s.archiveTemps) != 1 || s.total <= before {
						return errors.New("failed temp cleanup is unaccounted")
					}
					archiveCopy, removeFile = oldCopy, oldRemove
					s.reconcileArchives()
					if len(s.archiveTemps) != 0 || s.total != before {
						return errors.New("temp cleanup did not reconcile")
					}
				} else if seg.archiveName != "" || s.total != before {
					return fmt.Errorf("failed freeze published/accounted an archive: %+v total=%d before=%d", seg, s.total, before)
				}
				return nil
			})
		})
	}
}

func TestArchiveFreezeHeldReaderSurvivesUnlink(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	original := readRecord
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		if filepath.Base(f.Name()) == segmentName(1) {
			close(entered)
			<-release
		}
		return original(f, p, off)
	}
	defer func() { free(); <-finished; readRecord = original }()
	var view View
	var readErr error
	go func() { defer close(finished); view, readErr = s.View(context.Background(), "sess") }()
	wstestutil.WaitSignal(t, "reader borrowed RAW handle", entered)
	archiveFreeze(t, s, first.id)
	free()
	wstestutil.WaitSignal(t, "borrowed read completed", finished)
	if readErr != nil || len(view.Events) != 2 || view.Cut {
		t.Fatalf("borrowed view=%+v err=%v", view, readErr)
	}
	view, err := s.View(context.Background(), "sess")
	if err != nil || len(view.Events) != 1 || view.Cut {
		t.Fatalf("new RAW view=%+v err=%v", view, err)
	}
}

func TestArchiveProtectionAndDeferredFreeze(t *testing.T) {
	var alive bool = true
	s, first, _ := archiveSeed(t, func(o *Options) { o.IsAlive = func(string) bool { return alive } })
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		known := info.windowStart.Load()
		info.windowStart.Store(nil)
		before := wsstate.FileIOCounters()
		if !s.alive(info) || !protectedSegment(first, info, s.alive(info)) {
			return errors.New("unknown window was not protected")
		}
		if err := s.freezeSegment(first.id); err == nil {
			return errors.New("unknown alive window frozen")
		}
		after := wsstate.FileIOCounters()
		if after["file_io_total"] != before["file_io_total"] {
			return errors.New("protection or IsAlive touched files")
		}
		info.windowStart.Store(known)
		s.retentionStarted = false
		if err := s.freezeSegment(first.id); err == nil {
			return errors.New("freeze before registry startup")
		}
		s.retentionStarted = true
		if protectedSegment(first, info, s.alive(info)) {
			return errors.New("old window is protected")
		}
		alive = false
		if protectedSegment(first, info, s.alive(info)) {
			return errors.New("closed session protected")
		}
		return nil
	})
	archiveFreeze(t, s, first.id)
}

func TestArchiveFreezeRefusesUnreadableAndNewerRings(t *testing.T) {
	for _, header := range []string{`{"t":"h","v":2,"session":"sess","state":{}}`,
		`{"t":"h","v":1,"session":"sess","state":"broken"}`, `not a header`} {
		t.Run(header, func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			windowWriter(t, s, func() error {
				if err := os.WriteFile(filepath.Join(s.opts.Root, "sess", segmentName(1)), []byte(header+"\n"), 0o600); err != nil {
					return err
				}
				if err := s.freezeSegment(first.id); err == nil {
					return errors.New("unsupported RAW was frozen")
				}
				return nil
			})
		})
	}
}

func TestArchiveRootAndStableOldestOrdering(t *testing.T) {
	root := tempRoot(t)
	for _, path := range []string{root, filepath.Join(root, "archive"), filepath.Dir(root)} {
		if _, err := Open(Options{Root: root, ArchiveRoot: path}); err == nil {
			t.Fatalf("unsafe root accepted: %s", path)
		}
	}
	i := newSegmentInventory()
	seal := time.Now().UnixNano()
	for _, id := range []segmentIdentity{{"b", 3, seal}, {"a", 2, seal}, {"a", 1, seal}, {"z", 1, seal - 1}} {
		i.addArchive(retainedSegment{id: id, archiveName: archiveName(id, strings.Repeat("a", 32)), archiveSize: 1})
	}
	entries, rev := i.snapshot("")
	if rev != 4 || entries[0].id.dir != "z" || entries[1].id.seq != 1 || entries[2].id.seq != 2 || entries[3].id.dir != "b" {
		t.Fatalf("order=%v rev=%d", entries, rev)
	}
}

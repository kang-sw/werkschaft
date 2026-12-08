package wsauditstore

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestArchiveAliveCallbackNormalizesIdentityAndHoldsNoStoreLock(t *testing.T) {
	session := "session/with spaces"
	var s *Store
	var calls int
	s, _ = openTest(t, tempRoot(t), func(o *Options) {
		o.IsAlive = func(id string) bool {
			calls++
			if id != wsaudit.NormalizeID(session) {
				t.Errorf("callback ID=%q", id)
			}
			if !s.mu.TryLock() {
				t.Error("IsAlive holds Store.mu")
				return true
			}
			info := s.sessions[sessionDirName(id)]
			s.mu.Unlock()
			if info == nil || !info.mu.TryLock() {
				t.Error("IsAlive holds info.mu")
				return true
			}
			info.mu.Unlock()
			return true
		}
	})
	mustAppend(t, s, sourced(session, 1, wsaudit.KindToolResult))
	mustAppend(t, s, sourced(session, 2, wsaudit.KindCompaction))
	flush(t, s)
	dir := sessionDirName(wsaudit.NormalizeID(session))
	if filepath.Base(dir) == session {
		t.Fatal("fixture did not exercise hashed session directory")
	}
	var first retainedSegment
	for _, seg := range func() []retainedSegment { v, _ := s.segments.snapshot(dir); return v }() {
		if seg.id.seq == 1 {
			first = seg
		}
	}
	archiveFreeze(t, s, first.id)
	if calls == 0 {
		t.Fatal("IsAlive was not consulted")
	}
}

func TestArchiveInventoryDropsStatelessColdRawAfterRemoval(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	windowWriter(t, s, func() error {
		info, err := s.info("empty", true)
		if err != nil {
			return err
		}
		r := info.ring
		if _, err := r.write(nil, s.limits.SegmentBytes(), s.limits.SessionBytes, nil); err != nil {
			return err
		}
		s.account(info)
		if !s.unloadRing(info, false, s.opts.Now(), nil) {
			return fmt.Errorf("ring not unloaded")
		}
		if err := s.removeRing(info, false); err != nil {
			return err
		}
		entries, _ := s.segments.snapshot("empty")
		if len(entries) != 0 || info.bytes != 0 {
			return fmt.Errorf("removed RAW still inventoried: %v bytes=%d", entries, info.bytes)
		}
		return nil
	})
}

func TestArchiveExplicitDeleteFencesObsoleteScanResults(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	old := archiveEntry(t, s, first.id)
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		before := wsstate.FileIOCounters()
		s.applyScanResult(scanResult{scanTarget: scanTarget{dir: "sess"}, archiveScan: true, archives: []retainedSegment{old}})
		after := wsstate.FileIOCounters()
		entries, _ := s.segments.snapshot("sess")
		if len(entries) != 0 || s.sessions["sess"] != nil || s.total != 0 {
			return fmt.Errorf("stale scan resurrected deletion: %v total=%d", entries, s.total)
		}
		if before["file_io_total"] != after["file_io_total"] {
			return fmt.Errorf("obsolete scan touched disk")
		}
		return nil
	})
}

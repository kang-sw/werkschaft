package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRetentionPolicyUnprotectedBeforeOlderProtected(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	flush(t, s)
	clock.Advance(time.Hour)
	retentionPayload(t, s, "past", 1, false)
	retentionPayload(t, s, "past", 2, true)
	flush(t, s)
	windowWriter(t, s, func() error {
		s.retentionStarted = true
		entries, _ := s.segments.snapshot("past")
		for _, seg := range entries {
			if seg.id.seq == 1 {
				if err := s.freezeSegment(seg.id); err != nil {
					return err
				}
			}
		}
		s.limits.TotalBytes = s.total - 1
		s.retentionPass()
		return nil
	})
	if raw, zip := retentionHasSeq(s, "past", 1); raw || zip {
		t.Fatal("unprotected newer archive was not evicted")
	}
	v, err := s.View(context.Background(), "parked")
	if err != nil || v.Cut || len(v.Events) != 14 {
		t.Fatalf("older protected window was trimmed: events=%d cut=%v err=%v", len(v.Events), v.Cut, err)
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyParkedClosedAndExplicitDeleted(t *testing.T) {
	s, _, _ := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	retentionPayload(t, s, "closed", 1, false)
	retentionPayload(t, s, "closed", 2, false)
	flush(t, s)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(session string) bool { return session == "parked" }
		return nil
	})
	retentionRun(t, s)
	if raw, zip := retentionHasSeq(s, "closed", 1); raw || !zip {
		t.Fatalf("closed final data segment: RAW=%v archive=%v", raw, zip)
	}
	if v := view(t, s, "parked"); v.Cut || len(v.Events) != 14 {
		t.Fatalf("parked window: events=%d cut=%v", len(v.Events), v.Cut)
	}
	windowWriter(t, s, func() error {
		info := s.sessions["closed"]
		if info.ring.file != nil || len(info.ring.segs) != 1 || info.ring.segs[0].content {
			return errors.New("closed session did not keep only its closed recovery snapshot")
		}
		// Reopening liveness never thaws or refreezes the existing archive.
		s.opts.IsAlive = func(string) bool { return true }
		before := wsstate.FileIOCounters()
		s.retentionPass()
		after := wsstate.FileIOCounters()
		if after["file_io_rename"] != before["file_io_rename"] || after["file_io_write"] != before["file_io_write"] {
			return errors.New("alive transition rewrote archived data")
		}
		return nil
	})
	if err := s.DeleteSession(context.Background(), "closed"); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{s.opts.Root, s.opts.ArchiveRoot} {
		if _, err := os.Stat(filepath.Join(root, "closed")); !os.IsNotExist(err) {
			t.Fatalf("explicit deletion left %s: %v", root, err)
		}
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyColdUnreadableTailBackoff(t *testing.T) {
	s, _, log := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "cold", seq, false)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["cold"]
		s.unloadRing(info, false, s.opts.Now(), nil)
		entries, _ := s.segments.snapshot("cold")
		var newest uint64
		for _, seg := range entries {
			newest = max(newest, seg.id.seq)
		}
		path := filepath.Join(s.opts.Root, "cold", segmentName(newest))
		originalFile, originalTail := readFile, openTailReader
		defer func() { readFile, openTailReader = originalFile, originalTail }()
		reads := 0
		readFile = func(name string) ([]byte, error) {
			if name == path {
				reads++
				return nil, errors.New("tail read failed")
			}
			return originalFile(name)
		}
		openTailReader = func(name string) (*os.File, error) {
			if name == path {
				reads++
				return nil, errors.New("tail read failed")
			}
			return originalTail(name)
		}
		s.retentionStarted = true
		s.limits.TotalBytes = 1
		before := s.total
		s.retentionPass()
		s.retentionPass()
		if reads != 1 || s.total != before || !info.evictFailed || info.ring != nil {
			return fmt.Errorf("unreadable cold tail: reads=%d total=%d before=%d failed=%v loaded=%v", reads, s.total, before, info.evictFailed, info.ring != nil)
		}
		readFile, openTailReader = originalFile, originalTail
		info.evictFailed = false // sweep retry boundary
		s.retentionPass()
		if s.total >= before {
			return errors.New("readable tail did not allow the retry to trim old segments")
		}
		return nil
	})
	if !strings.Contains(log.String(), "cannot read the recovery tail") {
		t.Fatal("tail failure not reported")
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyArchiveOnlyKeepsNewestRecovery(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, first, _ := archiveSeed(t, func(o *Options) { o.Now = clock.Now })
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
	flush(t, s)
	archiveFreeze(t, s, first.id)
	windowWriter(t, s, func() error {
		entries, _ := s.segments.snapshot("sess")
		for _, seg := range entries {
			if seg.id.seq == 2 {
				if err := s.freezeSegment(seg.id); err != nil {
					return err
				}
			}
		}
		// Models an old writer removing the RAW root while sibling archives
		// survive; the replacement pass must not discard the last recovery.
		if err := s.removeRing(s.sessions["sess"], true); err != nil {
			return err
		}
		s.opts.IsAlive = func(string) bool { return false }
		s.limits.Retention = 24 * time.Hour
		s.limits.TotalBytes = 1
		clock.Advance(48 * time.Hour)
		s.retentionPass()
		return nil
	})
	if raw, zip := retentionHasSeq(s, "sess", 1); raw || zip {
		t.Fatal("expired older archive remains")
	}
	if raw, zip := retentionHasSeq(s, "sess", 2); raw || !zip {
		t.Fatal("newest archive-only recovery was removed")
	}
	retentionAccounting(t, s)
}

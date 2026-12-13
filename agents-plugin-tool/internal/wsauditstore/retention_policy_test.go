package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The replacement policy is exercised with the registry gate held until the
// fixture is complete. This avoids invoking the legacy whole-session policy.
func retentionFixture(t *testing.T) (*Store, *fakeClock, *syncBuffer) {
	t.Helper()
	return retentionFixtureScaled(t, fullStress)
}

// retentionFixtureScaled is retentionFixture with its byte caps scaled by sc.
func retentionFixtureScaled(t *testing.T, sc stressScale) (*Store, *fakeClock, *syncBuffer) {
	t.Helper()
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, log := sc.open(t, tempRoot(t), func(o *Options) {
		o.Limits = sc.lim(Limits{SessionBytes: 8 * mib, TotalBytes: 64 * mib, RawBytes: mib, BodyBytes: 256 * kib, Retention: 24 * time.Hour})
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
	})
	return s, clock, log
}

func retentionPayload(t *testing.T, s *Store, session string, seq uint64, cut bool) {
	t.Helper()
	retentionPayloadSized(t, s, 250*1024, session, seq, cut)
}

// retentionPayloadSized appends one size-byte tool result or compaction cut.
func retentionPayloadSized(t *testing.T, s *Store, size int64, session string, seq uint64, cut bool) {
	t.Helper()
	kind := wsaudit.KindToolResult
	if cut {
		kind = wsaudit.KindCompaction
	}
	it := sourced(session, seq, kind)
	it.Out = strings.Repeat("x", int(size))
	mustAppend(t, s, it)
}

func retentionRun(t *testing.T, s *Store) {
	t.Helper()
	windowWriter(t, s, func() error {
		s.retentionStarted = true
		s.retentionPass()
		return nil
	})
}

func retentionHasSeq(s *Store, session string, seq uint64) (raw, archive bool) {
	entries, _ := s.segments.snapshot(session)
	for _, seg := range entries {
		if seg.id.seq == seq {
			raw = raw || seg.raw
			archive = archive || seg.archiveName != ""
		}
	}
	return
}

func retentionAccounting(t *testing.T, s *Store) {
	t.Helper()
	entries, _ := s.segments.snapshot("")
	var raw, physical int64
	for _, seg := range entries {
		if seg.raw {
			raw += seg.rawSize
		}
		physical += seg.archiveSize
	}
	physical += raw
	if raw != s.segments.rawSize() || physical != storeTotal(s) {
		t.Fatalf("inventory RAW=%d physical=%d; accounted RAW=%d physical=%d", raw, physical, s.segments.rawSize(), storeTotal(s))
	}
	if disk := diskBytes(t, s.opts.Root) + diskBytes(t, s.opts.ArchiveRoot); physical != disk {
		t.Fatalf("physical=%d disk=%d", physical, disk)
	}
}

func TestRetentionPolicyGlobalOldestFreezeAndEviction(t *testing.T) {
	for _, tier := range []string{"RAW", "total"} {
		t.Run(tier, func(t *testing.T) {
			s, clock, _ := retentionFixture(t)
			// z sorts after a, but its seal precedes a's; session lastSeen is
			// deliberately reversed by later activity on z.
			retentionPayload(t, s, "z", 1, false)
			retentionPayload(t, s, "z", 2, true)
			flush(t, s)
			clock.Advance(time.Minute)
			retentionPayload(t, s, "a", 1, false)
			retentionPayload(t, s, "a", 2, true)
			flush(t, s)
			clock.Advance(time.Minute)
			retentionPayload(t, s, "z", 3, false)
			if tier == "RAW" {
				for seq := uint64(4); seq <= 7; seq++ {
					retentionPayload(t, s, "z", seq, false)
				}
			}
			flush(t, s)
			windowWriter(t, s, func() error {
				if tier == "total" {
					s.retentionStarted = true
					entries, _ := s.segments.snapshot("")
					for _, seg := range entries {
						if seg.id.seq == 1 {
							if err := s.freezeSegment(seg.id); err != nil {
								return err
							}
						}
					}
					s.limits.RawBytes = s.limits.TotalBytes
					s.limits.TotalBytes = s.total - 1
				}
				return nil
			})
			retentionRun(t, s)
			raw, archive := retentionHasSeq(s, "z", 1)
			if raw || archive != (tier == "RAW") {
				t.Fatalf("oldest z/1: RAW=%v archive=%v tier=%s", raw, archive, tier)
			}
			if raw, archive := retentionHasSeq(s, "a", 1); raw != (tier == "RAW") || archive != (tier == "total") {
				t.Fatalf("newer a/1 was selected first: RAW=%v archive=%v", raw, archive)
			}
			retentionAccounting(t, s)
		})
	}
}

func TestRetentionPolicyAgeBeforeTotalAndArchiveDeltas(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	retentionPayload(t, s, "sess", 1, false)
	retentionPayload(t, s, "sess", 2, true)
	flush(t, s)
	clock.Advance(time.Minute)
	retentionPayload(t, s, "sess", 3, true)
	retentionPayload(t, s, "sess", 4, true)
	flush(t, s)
	windowWriter(t, s, func() error {
		s.retentionStarted = true
		entries, _ := s.segments.snapshot("sess")
		for _, seg := range entries {
			if seg.id.seq == 1 {
				return s.freezeSegment(seg.id)
			}
		}
		return errors.New("no first segment")
	})
	clock.Advance(25 * time.Hour)
	retentionPayload(t, s, "sess", 5, true)
	flush(t, s)
	windowWriter(t, s, func() error {
		// Deleting the first small gzip alone would satisfy total pressure.
		// Age must still remove both expired RAW segments after it.
		s.limits.RawBytes = 64 * mib
		s.limits.TotalBytes = s.total - 1
		return nil
	})
	retentionRun(t, s)
	for _, seq := range []uint64{1, 2, 3} {
		if raw, zip := retentionHasSeq(s, "sess", seq); raw || zip {
			t.Fatalf("expired segment %d remains: RAW=%v archive=%v", seq, raw, zip)
		}
	}
	if raw, _ := retentionHasSeq(s, "sess", 5); !raw {
		t.Fatal("protected latest cut was removed")
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyProtectedRAWSoftExcessAndCoalescing(t *testing.T) {
	s, _, log := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.retentionStarted = true
		before := wsstate.FileIOCounters()
		for n := 0; n < 100; n++ {
			s.scheduleRetention()
		}
		s.runRetention()
		s.runRetention()
		if passes := s.retentionPasses.Load(); passes != 1 {
			return fmt.Errorf("100 requests ran %d passes", passes)
		}
		if wsstate.FileIOCounters()["file_io_total"] != before["file_io_total"] {
			return errors.New("protected RAW soft excess touched files")
		}
		return nil
	})
	if n := strings.Count(log.String(), "RAW cap:"); n != 1 {
		t.Fatalf("soft excess reports=%d: %s", n, log.String())
	}
	if len(events(t, s, "parked")) != 14 || s.segments.rawSize() <= mib {
		t.Fatal("the pre-first-cut protected window was trimmed or frozen")
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyProtectedFallbackKeepsNewest(t *testing.T) {
	s, _, log := retentionFixture(t)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "sess", seq, false)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.limits.RawBytes = 64 * mib
		s.limits.TotalBytes = 1 // force an unavoidable newest-segment overage
		return nil
	})
	retentionRun(t, s)
	v, err := s.View(context.Background(), "sess")
	if err != nil || !v.Cut || len(v.Events) == 0 || v.Events[len(v.Events)-1].Seq != 14 {
		t.Fatalf("newest recovery segment was lost: events=%d cut=%v err=%v", len(v.Events), v.Cut, err)
	}
	if n := strings.Count(log.String(), "store total cap:"); n != 1 {
		t.Fatalf("overage reports=%d: %s", n, log.String())
	}
	retentionAccounting(t, s)
}

func TestRetentionPolicyArchiveUnlinkBackoffAndRetry(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	seg := archiveEntry(t, s, first.id)
	windowWriter(t, s, func() error {
		s.limits.RawBytes = 64 * mib
		s.limits.TotalBytes = s.total - 1
		before := s.total
		original := removeFile
		defer func() { removeFile = original }()
		attempts := 0
		removeFile = func(path string) error {
			if filepath.Base(path) == seg.archiveName {
				attempts++
				return fs.ErrPermission
			}
			return original(path)
		}
		s.retentionPass()
		s.retentionPass()
		if attempts != 1 || s.total != before || !s.sessions["sess"].evictFailed {
			return fmt.Errorf("failed archive unlink: attempts=%d total=%d want=%d", attempts, s.total, before)
		}
		removeFile = original
		s.sessions["sess"].evictFailed = false // sweep's retry boundary
		s.retentionPass()
		if s.total != before-seg.archiveSize {
			return errors.New("successful archive retry did not account the deletion delta")
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionPolicyDefersAllWorkUntilRegistryRefresh(t *testing.T) {
	s, _, _ := retentionFixture(t)
	for seq := uint64(1); seq <= 10; seq++ {
		retentionPayload(t, s, "sess", seq, true)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(string) bool { return false }
		before := wsstate.FileIOCounters()
		s.scheduleRetention()
		s.runRetention()
		if s.retentionPasses.Load() != 0 || wsstate.FileIOCounters()["file_io_total"] != before["file_io_total"] {
			return errors.New("deferred startup performed retention")
		}
		return nil
	})
	retentionRun(t, s)
	entries, _ := s.segments.snapshot("sess")
	var archived bool
	for _, seg := range entries {
		archived = archived || seg.archiveName != ""
	}
	if !archived {
		t.Fatal("registry-ready pass did not freeze closed history")
	}
	retentionAccounting(t, s)
}

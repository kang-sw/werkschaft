package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRetentionClosedTailSnapshotBeforeFreeze(t *testing.T) {
	for _, cold := range []bool{false, true} {
		t.Run(fmt.Sprint("cold=", cold), func(t *testing.T) {
			clock := &fakeClock{now: time.Now().Add(-24 * time.Hour)}
			s, _ := openTest(t, tempRoot(t), func(o *Options) {
				o.Now = clock.Now
				o.IdleCheckInterval = -1
				o.IsAlive = func(string) bool { return false }
			})
			mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
			if err := s.Finalize(context.Background(), "closed", "holder:1", 1); err != nil {
				t.Fatal(err)
			}
			flush(t, s)
			var sealed retainedSegment
			windowWriter(t, s, func() error {
				info := s.sessions["closed"]
				if cold {
					s.unloadRing(info, false, clock.Now(), nil)
				}
				entries, _ := s.segments.snapshot("closed")
				age := info.lastSeen
				if cold {
					st, err := os.Stat(filepath.Join(s.opts.Root, "closed", segmentName(1)))
					if err != nil {
						return err
					}
					age = st.ModTime()
				}
				// Lifecycle heartbeats can move lastSeen without changing the
				// data file's retention age, loaded or cold.
				s.touchNormalized("closed", age.Add(time.Hour))
				clock.Advance(12 * time.Hour)
				if err := s.sealClosedTail(info); err != nil {
					return err
				}
				entries, _ = s.segments.snapshot("closed")
				sort.Slice(entries, func(i, j int) bool { return entries[i].id.seq < entries[j].id.seq })
				if len(entries) != 2 || !entries[0].sealed || entries[1].sealed {
					return fmt.Errorf("no final recovery snapshot: %+v", entries)
				}
				sealed = entries[0]
				if !sealed.sealTime().Equal(age.Truncate(100 * time.Nanosecond)) {
					return fmt.Errorf("sealing refreshed age: %s -> %s", age, sealed.sealTime())
				}
				if cold && info.ring != nil {
					return errors.New("cold tail was left loaded")
				}
				if !cold && info.ring.file != nil {
					return errors.New("closed session retains an append handle")
				}
				return s.freezeSegment(sealed.id)
			})
			if archiveEntry(t, s, sealed.id).raw {
				t.Fatal("closed tail did not freeze")
			}
			loaded(t, s, "closed")
			if rec := s.Recover("closed", "holder:1"); rec.Boundary != 1 || rec.MaxSeq != 1 {
				t.Fatalf("snapshot lost final recovery state: %+v", rec)
			}
			windowWriter(t, s, func() error {
				before := wsstate.FileIOCounters()
				if err := s.sealClosedTail(s.sessions["closed"]); err != nil {
					return err
				}
				after := wsstate.FileIOCounters()
				if after["file_io_create"] != before["file_io_create"] || after["file_io_write"] != before["file_io_write"] {
					return errors.New("header-only tail was snapshotted again")
				}
				return nil
			})
		})
	}
}

func TestRetentionParkedTailAndDeferredStartup(t *testing.T) {
	for _, state := range []string{"parked", "startup"} {
		t.Run(state, func(t *testing.T) {
			s, _ := openTest(t, tempRoot(t), func(o *Options) {
				o.IsAlive = func(string) bool { return state == "parked" }
				o.DeferFirstSweep = state == "startup"
			})
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
			flush(t, s)
			windowWriter(t, s, func() error {
				before := wsstate.FileIOCounters()
				if err := s.sealClosedTail(s.sessions["sess"]); err != nil {
					return err
				}
				if wsstate.FileIOCounters()["file_io_total"] != before["file_io_total"] {
					return errors.New("protected/deferred tail touched disk")
				}
				return nil
			})
		})
	}
}

func TestRetentionClosedSnapshotFailureKeepsDataAndPending(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IsAlive = func(string) bool { return false }
	})
	mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["closed"]
		r := info.ring
		r.finalize("holder:1", 1)
		r.pendingFin["holder:1"] = 1
		s.dirty[info] = struct{}{}
		original := createSegment
		createSegment = func(string) (*os.File, error) { return nil, fs.ErrPermission }
		defer func() { createSegment = original }()
		if err := s.sealClosedTail(info); err == nil {
			return errors.New("snapshot failure was hidden")
		}
		if len(r.segs) != 1 || r.pendingFin["holder:1"] != 1 {
			return errors.New("failed snapshot discarded data or pending boundary")
		}
		if _, err := os.Stat(filepath.Join(r.dir, segmentName(1))); err != nil {
			return err
		}
		return nil
	})
}

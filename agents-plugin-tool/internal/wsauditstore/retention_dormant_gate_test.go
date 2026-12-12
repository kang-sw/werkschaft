package wsauditstore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestDormantSealGateCachesEveryRawIdentity(t *testing.T) {
	for _, cold := range []bool{false, true} {
		for _, multi := range []bool{false, true} {
			for _, kind := range []string{"uncovered", "keyed", "covered"} {
				t.Run(fmt.Sprintf("cold=%v/multi=%v/%s", cold, multi, kind), func(t *testing.T) {
					clock := &fakeClock{now: time.Now().Add(time.Hour)}
					root := tempRoot(t)
					opts := dormantOptions(clock)
					s, _ := openTest(t, root, opts)
					dormantPressure(t, s)
					first := sourced("sess", 1, wsaudit.KindToolResult)
					first.Out = strings.Repeat("x", 180*1024)
					if kind == "uncovered" {
						first.id.Seq = 50
					}
					if kind == "keyed" {
						first.id = wsaudit.SourceID{Source: "holder:1", Key: "synthesized"}
					}
					mustAppend(t, s, first)
					flush(t, s)
					if multi {
						windowWriter(t, s, func() error { s.sessions["sess"].ring.forceRotate = true; return nil })
						mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
					}
					dormantFinalize(t, s, "sess", 2)
					if cold {
						if err := s.Close(); err != nil {
							t.Fatal(err)
						}
						s, _ = openTest(t, root, opts)
						dormantPressure(t, s)
					}
					clock.Advance(dormancyGrace)
					var scans, recoveries atomic.Int64
					windowWriter(t, s, func() error {
						s.opts.dormantSealScan = func() { scans.Add(1) }
						s.opts.retentionRecover = func() { recoveries.Add(1) }
						return nil
					})
					s.MarkRunnersKnown()
					retentionRun(t, s)
					if kind == "covered" {
						if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
							t.Fatalf("covered data did not freeze raw=%v zip=%v", raw, zip)
						}
						return
					}
					beforeScan, beforeRecover := scans.Load(), recoveries.Load()
					if beforeScan != 1 {
						t.Fatalf("initial scans=%d", beforeScan)
					}
					for i := 0; i < 3; i++ {
						retentionRun(t, s)
					}
					if scans.Load() != beforeScan || recoveries.Load() != beforeRecover {
						t.Fatalf("deferral repeated work: scan=%d/%d recovery=%d/%d", scans.Load(), beforeScan, recoveries.Load(), beforeRecover)
					}
					if raw, zip := retentionHasSeq(s, "sess", 1); !raw || zip {
						t.Fatal("uncovered RAW frozen")
					}
					windowWriter(t, s, func() error {
						if s.sessions["sess"].evictFailed {
							return fmt.Errorf("coverage deferral treated as failure")
						}
						return nil
					})
					names := segSeqs(t, filepath.Join(root, "sess"))
					wantFiles := 1
					if multi {
						wantFiles = 2
					}
					if len(names) != wantFiles {
						t.Fatalf("deferral wrote a stub: %v", names)
					}
					rawBefore, err := os.ReadFile(filepath.Join(root, "sess", segmentName(1)))
					if err != nil || len(rawBefore) == 0 {
						t.Fatal("missing RAW contents", err)
					}
					// A lifecycle Touch is an explicit request to reconsider a deferred
					// candidate, without manufacturing a new activity timestamp.
					s.Touch("sess", time.Time{})
					flush(t, s)
					if scans.Load() != beforeScan+1 {
						t.Fatal("lifecycle Touch did not retry gate")
					}
					if kind == "uncovered" {
						dormantFinalize(t, s, "sess", 50)
						clock.Advance(dormancyGrace)
						retentionRun(t, s)
						if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
							t.Fatalf("covering Finalize did not rearm: raw=%v zip=%v", raw, zip)
						}
						loaded(t, s, "sess")
						if rec := s.Recover("sess", "holder:1"); rec.Boundary != 50 {
							t.Fatalf("covering boundary lost: %+v", rec)
						}
					}
				})
			}
		}
	}
}

func TestDormantFreezeKeepsAliveAgeAndTotalProtection(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, _ := openTest(t, tempRoot(t), dormantOptions(clock))
	dormantPressure(t, s)
	retentionPayload(t, s, "sess", 1, true) // compaction window begins here
	dormantFinalize(t, s, "sess", 1)
	clock.Advance(181 * 24 * time.Hour)
	s.MarkRunnersKnown()
	retentionRun(t, s)
	if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
		t.Fatalf("age-eligible protected window lost instead of frozen: %v/%v", raw, zip)
	}
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		entries, _ := s.segments.snapshot("sess")
		for _, seg := range entries {
			if seg.id.seq == 1 {
				if !protectedSegment(seg, info, s.alive(info)) {
					return fmt.Errorf("dormant archive left last-resort bucket")
				}
				if protectedSegment(seg, info, s.freezeAlive(info)) {
					return fmt.Errorf("dormant data retained freeze protection")
				}
			}
		}
		if s.retentionStall != nil && !s.retentionStall.ageDue.IsZero() {
			return fmt.Errorf("dormancy contributed alive-protected ageDue")
		}
		return nil
	})
	retentionAccounting(t, s)
}

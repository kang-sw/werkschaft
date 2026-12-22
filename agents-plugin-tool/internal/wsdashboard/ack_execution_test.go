package wsdashboard

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAnswerCheckWaitsForBoardExecutionRelease(t *testing.T) {
	for _, closesAnswer := range []bool{false, true} {
		t.Run(fmt.Sprintf("answer_recorded_%t", closesAnswer), func(t *testing.T) {
			f := newAckFixture(t)
			var active atomic.Bool
			var checks atomic.Int64
			active.Store(true)
			f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
				o.noGitBadge = true
				o.ackDelay = time.Millisecond
				o.BoardExecutionActive = func(id string) bool {
					if id != ackID {
						t.Errorf("execution lookup = %q, want %q", id, ackID)
					}
					checks.Add(1)
					return active.Load()
				}
			})
			wstestutil.Wait(t, "board session indexed", func() (bool, string) {
				_, ok := f.d.Index().PeekSession(ackID)
				return ok, "session absent"
			})
			f.src.setOpen(ackID, 7)
			through, start := f.batch(ackID, 7, "")
			for range 3 {
				before := checks.Load()
				f.d.PokeAnswerCheck(ackID)
				wstestutil.Wait(t, "scheduled check reached execution gate", func() (bool, string) {
					return checks.Load() > before, "check not run"
				})
				// A direct completed check is a causal barrier for the negative assertion.
				f.d.checkAnswers(ackID)
				f.wantNone(ackID)
				f.wantThrough(ackID, through)
			}
			if closesAnswer {
				f.src.setOpen(ackID)
			}
			active.Store(false)
			f.d.PokeAnswerCheck(ackID)
			wstestutil.Wait(t, "release re-poke consumes retained batch", func() (bool, string) {
				return f.record(ackID).Through == start, "batch still pending"
			})
			f.d.checkAnswers(ackID)
			if closesAnswer {
				f.wantNone(ackID)
			} else {
				f.wantNudge(ackID, "(07)")
				f.drain(ackID)
				f.d.checkAnswers(ackID)
				f.wantNone(ackID)
			}
		})
	}
}

func TestAnswerCheckExecutionStartsBeforeCommit(t *testing.T) {
	f := newAckFixture(t)
	var checks atomic.Int64
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.ackDelay = time.Hour
		o.BoardExecutionActive = func(string) bool { return checks.Add(1) > 1 }
	})
	wstestutil.Wait(t, "board session indexed", func() (bool, string) {
		_, ok := f.d.Index().PeekSession(ackID)
		return ok, "session absent"
	})
	f.src.setOpen(ackID, 7)
	through, _ := f.batch(ackID, 7, "")
	f.d.checkAnswers(ackID)
	if checks.Load() != 2 || f.src.boardReadCount(ackID) != 1 {
		t.Fatalf("checks=%d board reads=%d, want early and commit gates around one read", checks.Load(), f.src.boardReadCount(ackID))
	}
	f.wantNone(ackID)
	f.wantThrough(ackID, through)
}

func TestPokeAnswerCheckWithoutSessionsAndAfterClose(t *testing.T) {
	d := &Daemon{}
	d.PokeAnswerCheck("absent")
	d.acks = &ackChecker{delay: ackCheckDelay, run: func(string) { t.Error("closed checker ran") }}
	d.acks.close()
	d.PokeAnswerCheck("closed")
}

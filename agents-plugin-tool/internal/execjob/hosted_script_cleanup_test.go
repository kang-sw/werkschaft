package execjob

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func scriptCleanupFixture(t *testing.T) (*hostedFixture, *hostedJob) {
	t.Helper()
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	admitRetentionJob(t, fx.h, "lead", "script-job", 1, 1, true)
	j := fx.h.jobs["script-job"]
	j.row.HolderID = "script-holder"
	fx.h.byHolder[j.row.HolderID] = j
	j.scriptPath = fx.h.scriptPath(j.row.ID)
	if err := os.MkdirAll(filepath.Dir(j.scriptPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.scriptPath, []byte("# script"), 0600); err != nil {
		t.Fatal(err)
	}
	return fx, j
}

func TestHostedScriptCleanupOutsideLock(t *testing.T) {
	for _, path := range []string{"end", "stop", "stopHolder", "retire", "gone", "prune", "admit", "sweep"} {
		t.Run(path, func(t *testing.T) {
			fx, j := scriptCleanupFixture(t)
			var calls atomic.Int32
			fx.h.scriptRemove = func(path string) error {
				calls.Add(1)
				if !fx.h.mu.TryLock() {
					t.Error("script remove holds Hosted.mu")
				} else {
					fx.h.mu.Unlock()
				}
				return os.Remove(path)
			}
			switch path {
			case "end":
				fx.h.mu.Lock()
				cleanup := fx.h.endLocked(j)
				fx.h.mu.Unlock()
				fx.h.finishScriptCleanup(cleanup)
			case "stop":
				if err := fx.h.stop(j, stopByAgent); err != nil {
					t.Fatal(err)
				}
			case "stopHolder":
				fx.h.stopJobHolder(j, j.row.HolderID)
			case "retire":
				if err := fx.h.retireHolder(j, j.row.HolderID); err != nil {
					t.Fatal(err)
				}
			case "gone":
				session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: j.row.ID})
				fx.h.HolderGone(wsholder.Descriptor{ID: j.row.HolderID, Session: session}, wsholder.Exit{})
			case "prune":
				fx.h.pruneBeforeAdmit()
			case "admit":
				admitRetentionJob(t, fx.h, "lead", "next", 2, 2, false)
			case "sweep":
				fx.h.sweepScripts()
			}
			if calls.Load() != 1 {
				t.Fatalf("unlink calls=%d", calls.Load())
			}
			if j.scriptPath != "" || j.scriptCleaning {
				t.Fatal("cleanup ownership survived success")
			}
		})
	}
}

func TestHostedScriptCleanupSingleOwnerAndHandback(t *testing.T) {
	fx, j := scriptCleanupFixture(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	fx.h.scriptRemove = func(path string) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return errors.New("unlink refused")
		}
		return os.Remove(path)
	}
	// The exit owns cleanup before a competing stop/retirement enters.
	fx.h.mu.Lock()
	cleanup := fx.h.endLocked(j)
	fx.h.mu.Unlock()
	go func() { defer close(done); fx.h.finishScriptCleanup(cleanup) }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "cleanup joined", done)
	})
	wstestutil.WaitSignal(t, "unlink entered", entered)
	if err := fx.h.stop(j, stopByAgent); err != nil {
		t.Fatal(err)
	}
	if err := fx.h.retireHolder(j, j.row.HolderID); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	fx.h.opts.MaxHistoryJobs = 0
	dropped, _, _ := fx.h.pruneHistoryLocked()
	retained := fx.h.jobs[j.row.ID] == j && j.scriptCleaning
	fx.h.mu.Unlock()
	if len(dropped) != 0 || !retained || calls.Load() != 1 {
		t.Fatal("claimed cleanup was duplicated or evicted")
	}
	close(release)
	wstestutil.WaitSignal(t, "failed cleanup returned", done)
	fx.h.mu.Lock()
	handedBack := j.scriptPath != "" && !j.scriptCleaning
	fx.h.mu.Unlock()
	if !handedBack {
		t.Fatal("failed cleanup lost ownership")
	}
	if err := fx.h.retireHolder(j, j.row.HolderID); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || j.scriptPath != "" || j.scriptCleaning {
		t.Fatalf("retry calls=%d path=%q", calls.Load(), j.scriptPath)
	}
	fx.h.pruneBeforeAdmit()
	fx.h.mu.Lock()
	_, retained = fx.h.jobs[j.row.ID]
	fx.h.mu.Unlock()
	if retained {
		t.Fatal("successful cleanup left job pinned")
	}
}

func TestHostedOutputAppendOutsideLock(t *testing.T) {
	for _, offset := range []bool{false, true} {
		t.Run(map[bool]string{false: "append", true: "appendAt"}[offset], func(t *testing.T) {
			fx, j := scriptCleanupFixture(t)
			fx.h.mu.Lock()
			j.row.State = HostedRunning
			fx.h.mu.Unlock()
			calls := 0
			fx.h.rings.appendHook = func() {
				calls++
				if !fx.h.mu.TryLock() {
					t.Error("ring append holds Hosted.mu")
				} else {
					fx.h.mu.Unlock()
				}
			}
			ev := wsholder.Event{Event: "output", Stream: "stdout", Data: []byte("tail"), Seq: 1}
			if offset {
				zero := int64(0)
				ev.Offset, ev.CombinedOffset = &zero, &zero
			}
			fx.h.HolderEvent(j.row.HolderID, ev)
			fx.h.mu.Lock()
			j.row.State = HostedExited
			row, _ := fx.h.snapLocked(j)
			fx.h.mu.Unlock()
			// Metadata snapshots carry totals only; previews are read outside h.mu.
			tails := fx.h.previewTails(j)
			if calls != 1 || string(tails[StreamCombined]) != "tail" || row.Written[StreamCombined] != 4 {
				t.Fatalf("calls=%d row=%+v tails=%q", calls, row, tails)
			}
		})
	}
}

func TestHostedWrittenSnapshotMatchesTotals(t *testing.T) {
	fx, j := scriptCleanupFixture(t)
	// Exercise both streams past a small RAM budget, so chunks are evicted
	// while totals and terminal previews must stay consistent.
	fx.h.rings.mu.Lock()
	fx.h.rings.opts.RAMBytes = 32 << 10
	fx.h.rings.mu.Unlock()
	for i := 0; i < 6000; i++ {
		fx.h.rings.Append(j.out, StreamStdout, []byte("가나다 abc\n"))
		fx.h.rings.Append(j.out, StreamStderr, []byte("error é\n"))
	}
	for _, terminal := range []bool{false, true} {
		if terminal {
			fx.h.rings.Seal(j.out)
		}
		written := j.out.writtenSnapshot()
		for s := Stream(0); s < streamCount; s++ {
			if written[s] != j.out.Written(s) {
				t.Fatalf("stream %d total mismatch", s)
			}
		}
		if terminal {
			tails := fx.h.previewTails(j)
			for s := Stream(0); s < streamCount; s++ {
				if string(tails[s]) != string(j.out.Tail(s, HostedPreviewBytes).Data) {
					t.Fatalf("stream %d preview mismatch", s)
				}
			}
		}
	}
}

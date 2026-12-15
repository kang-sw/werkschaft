package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Pause planner work directly; TestSessionGCWideColdSteps covers the real
// runner traversing a 257-descendant family in bounded chunks.
type concurrentChildPlanner struct {
	*fakeAgentForgetChecker
	prepare func()
	finish  func()
}

func (p concurrentChildPlanner) PrepareChildGC(ctx context.Context, id string) ChildGCCommit {
	if p.prepare != nil {
		p.prepare()
	}
	commit := p.fakeAgentForgetChecker.PrepareChildGC(ctx, id)
	if commit == nil {
		return nil
	}
	return func(detach func() bool) func() {
		finish := commit(detach)
		if finish == nil {
			return nil
		}
		return func() { finish(); p.finish() }
	}
}

func TestSessionGCChildConcurrentSlowPhases(t *testing.T) {
	for _, phase := range []string{"planner", "reaper"} {
		t.Run(phase, func(t *testing.T) {
			f, host, reg := closedGCChild(t)
			ctx, cancel := context.WithCancel(context.Background())
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			operations := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }

			pause := func() {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			finished := false
			planner := concurrentChildPlanner{fakeAgentForgetChecker: host, finish: func() {
				if !f.d.archive.mu.TryLock() {
					t.Error("finish holds archive lock")
				} else {
					f.d.archive.mu.Unlock()
				}
				finished = true
			}}
			if phase == "planner" {
				planner.prepare = pause
			}
			f.d.agents = planner
			f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
			f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
			attachment := filepath.Join(SessionDir(f.d.dir, reg.ReplyID), "inbox", "attachments", "attachment.bin")
			shadowOK(t, os.MkdirAll(filepath.Dir(attachment), 0700))
			shadowOK(t, os.WriteFile(attachment, []byte("detached attachment"), 0600))
			ring := wslive.RingDir(SessionDir(f.d.dir, reg.ReplyID))
			unpin := wslive.PinRing(ring)
			t.Cleanup(func() { shadowOK(t, unpin()) })
			rename := f.d.archive.rename
			f.d.archive.rename = func(src, dst string) error {
				if wslive.RingPinned(ring) {
					t.Error("rename preceded ring drop")
				}
				return rename(src, dst)
			}
			f.d.index.listenRegistrations()
			t.Cleanup(f.d.index.unlistenRegistrations)
			if phase == "reaper" {
				f.d.childGC.remove = func(path string) error {
					if filepath.Base(path) == "attachment.bin" {
						pause()
					}
					return os.Remove(path)
				}
			}
			for _, id := range []string{"gcresolve01", "gcpromote01"} {
				shadowOK(t, os.MkdirAll(SessionDir(f.d.dir, id), 0700))
				row := f.row
				row.ReplyID = id
				row.ExpiryClass = ""
				shadowOK(t, f.d.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{row}, nil))
			}
			var n int
			var gcErr error
			t.Cleanup(func() {
				unblock()
				cancel()
				wstestutil.WaitSignal(t, "GC joined", done)
				wstestutil.WaitSignal(t, "operations joined", operations)
			})
			go func() { defer close(done); n, gcErr = f.d.pruneClosedChildren(ctx, f.now) }()
			go func() {
				defer close(operations)
				select {
				case <-entered:
				case <-ctx.Done():
					return
				}
				path, loc, ok := f.d.archive.Resolve("gcresolve01")
				if !ok || loc != wsmeta.ArchiveHot || path != SessionDir(f.d.dir, "gcresolve01") {
					t.Error("real Resolve failed")
				}
				moved, err := f.d.archive.Promote(ctx, "gcpromote01")
				if err != nil || moved {
					t.Errorf("hot Promote moved=%v error=%v", moved, err)
				}
				if _, ok := f.d.archive.admissions.Load("gcpromote01"); !ok {
					t.Error("Promote did not admit session")
				}
				unlock := f.d.archive.lane([]string{reg.ReplyID})
				unlock()
			}()
			wstestutil.WaitSignal(t, "slow phase entered", entered)
			wstestutil.WaitSignal(t, "Resolve, Promote, and same child lane during pause", operations)
			if phase == "reaper" {
				if !finished {
					t.Fatal("reaper preceded finish")
				}
				snap, err := f.d.meta.Load(ctx)
				shadowOK(t, err)
				if _, ok := snap.Records[reg.ReplyID]; ok {
					t.Fatal("reaper preceded metadata deletion")
				}
				f.d.index.mu.Lock()
				notified := f.d.index.registrationGen != 0 && f.d.index.sessions[reg.ReplyID] == nil
				f.d.index.mu.Unlock()
				if !notified {
					t.Fatal("reaper preceded notification")
				}
				regs, err := readRegistrations(f.d.dir, nil)
				shadowOK(t, err)
				for _, r := range regs {
					if r.ReplyID == reg.ReplyID {
						t.Fatal("detached registration discoverable")
					}
				}
			}
			if phase == "reaper" {
				shadowOK(t, WriteRegistration(f.d.dir, reg))
				shadowOK(t, os.WriteFile(filepath.Join(SessionDir(f.d.dir, reg.ReplyID), "replacement.bin"), []byte("replacement"), 0600))
			}
			unblock()
			wstestutil.WaitSignal(t, "GC completed", done)
			shadowOK(t, gcErr)
			if n != 1 || !finished {
				t.Fatalf("removed=%d finish=%v", n, finished)
			}
			entries, err := os.ReadDir(filepath.Join(f.d.dir, ".session-reap"))
			shadowOK(t, err)
			if len(entries) != 0 {
				t.Fatalf("staging retained %d entries", len(entries))
			}
			if phase == "reaper" {
				f.d.childGC.retryAt = f.now.Add(time.Hour)
				f.d.archive.reconciled.Store(false)
				_, err := f.d.pruneClosedChildren(ctx, f.now)
				shadowOK(t, err)
				data, err := os.ReadFile(filepath.Join(SessionDir(f.d.dir, reg.ReplyID), "replacement.bin"))
				shadowOK(t, err)
				if string(data) != "replacement" {
					t.Fatal("current or later reap touched replacement")
				}
			}

		})
	}
}

func TestSessionGCChildPartialReapReplacementRecovery(t *testing.T) {
	f, _, reg := closedGCChild(t)
	ctx := context.Background()
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
	f.d.childGC.probe = func(string) func() bool { return func() bool { return true } }
	original := SessionDir(f.d.dir, reg.ReplyID)
	for _, name := range []string{"a.bin", "b.bin"} {
		shadowOK(t, os.WriteFile(filepath.Join(original, name), []byte(name), 0600))
	}
	removed, failed := false, false
	f.d.childGC.remove = func(path string) error {
		switch filepath.Base(path) {
		case "a.bin":
			removed = true
		case "b.bin":
			failed = true
			return errors.New("simulated interrupted reap")
		}
		return os.Remove(path)
	}
	n, err := f.d.pruneClosedChildren(ctx, f.now)
	shadowOK(t, err)
	if n != 1 || !removed || !failed {
		t.Fatalf("removed=%d partial=%v failure=%v", n, removed, failed)
	}
	regs, err := readRegistrations(f.d.dir, nil)
	shadowOK(t, err)
	if len(regs) != 0 {
		t.Fatalf("detached registrations=%v", regs)
	}
	shadowOK(t, WriteRegistration(f.d.dir, reg))
	sentinel := filepath.Join(original, "replacement.bin")
	shadowOK(t, os.WriteFile(sentinel, []byte("replacement"), 0600))
	// Recreate startup conditions without retaining a traversal cursor.
	f.d.childGC.remove = nil
	f.d.childGC.retryAt = f.now.Add(time.Hour)
	f.d.archive.reconciled.Store(false)
	for pass := 0; pass < 2; pass++ {
		n, err = f.d.pruneClosedChildren(ctx, f.now)
		shadowOK(t, err)
		if n != 0 {
			t.Fatalf("recovery discovered children: %d", n)
		}
		data, err := os.ReadFile(sentinel)
		shadowOK(t, err)
		if string(data) != "replacement" {
			t.Fatal("replacement changed")
		}
	}
	entries, err := os.ReadDir(filepath.Join(f.d.dir, ".session-reap"))
	shadowOK(t, err)
	if len(entries) != 0 {
		t.Fatalf("recovery retained %d wrappers", len(entries))
	}
}

// Invalidate the prepared commit guard after the first freshness check.
// The proof remains fresh, so the actual commit must veto without losing state.
func TestSessionGCChildStaleCommitKeepsState(t *testing.T) {
	f, host, reg := closedGCChild(t)
	ctx := context.Background()
	f.d.childGC.absent = func(context.Context, []string) map[string]bool { return map[string]bool{} }
	checks := 0
	f.d.childGC.probe = func(string) func() bool {
		return func() bool {
			checks++
			if checks == 2 {
				host.forgetOK.Store(false)
			}
			return true
		}
	}
	renamed := false
	f.d.archive.rename = func(string, string) error { renamed = true; return nil }
	n, err := f.d.pruneClosedChildren(ctx, f.now)
	shadowOK(t, err)
	if n != 0 || checks != 2 || renamed {
		t.Fatalf("removed=%d checks=%d renamed=%v", n, checks, renamed)
	}
	if _, err := os.Stat(SessionDir(f.d.dir, reg.ReplyID)); err != nil {
		t.Fatal(err)
	}
	if _, ok := host.AgentRecord(reg.ReplyID); !ok {
		t.Fatal("veto lost runner record")
	}
	snap, err := f.d.meta.Load(ctx)
	shadowOK(t, err)
	if _, ok := snap.Records[reg.ReplyID]; !ok {
		t.Fatal("veto lost metadata")
	}
	rows, err := f.d.meta.CatalogGet(ctx, []string{reg.ReplyID})
	shadowOK(t, err)
	row, ok := rows[reg.ReplyID]
	if !ok || row.ExpiryClass != "closed_subagent" || row.ExpiryBasisAt < f.old.UnixMilli() {
		t.Fatal("veto lost closure proof")
	}
	entries, err := os.ReadDir(filepath.Join(f.d.dir, ".session-reap"))
	shadowOK(t, err)
	if len(entries) != 0 {
		t.Fatal("veto retained staging wrapper")
	}
}

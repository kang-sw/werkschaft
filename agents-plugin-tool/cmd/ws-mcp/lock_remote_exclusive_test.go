package main

import (
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockRemoteWorkerExclusivePriority(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		for _, priority := range []string{wslock.PriorityNormal, wslock.PriorityUser} {
			t.Run(mode+"/"+priority, func(t *testing.T) {
				t.Setenv("WS_CACHE_HOME", t.TempDir())
				f := newControllerFixture(t)
				rt := lockRuntime{Dir: f.work, Executable: f.self, Env: f.opts.Env}
				flags := []string{"--profile", f.opts.Remote.Profile, "--project", f.opts.Remote.Project,
					"--ssh-program", f.self, "--lane", f.opts.Lane, "--exclusive", "--priority", priority}
				if mode == wslockremote.ModeHold {
					flags = append(flags, "--hold")
				}
				dir, err := wslock.LaneDir(f.root, f.opts.Lane)
				if err != nil {
					t.Fatal(err)
				}
				a := startOwnerAttempt(t, rt, "team", flags...)
				a.waitRecord(t, dir, "held")

				// Read the worker's actual claim while the payload waits on stdin.
				// Queued control frames can echo start options before acquisition.
				l, err := wslock.New(dir, wslock.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				snap, err := l.Snapshot(ctx)
				if err != nil || len(snap.Attempts) != 1 {
					t.Fatalf("remote snapshot=%+v err=%v", snap, err)
				}
				got := snap.Attempts[0]
				if got.ID != a.domain || got.Phase != "held" || got.Priority != priority ||
					!got.Exclusive || got.Capacity != 2 || !slices.Equal(got.Slots, []int{0, 1}) {
					t.Fatalf("want %s exclusive claim on both remote slots, got %+v", priority, got)
				}
				a.release(t)
				remoteEmpty(t, f.root, f.opts.Lane, a.domain)
			})
		}
	}
}

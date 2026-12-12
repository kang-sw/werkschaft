package main

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteWorkerEntryFreeSpaceWarningAllModes(t *testing.T) {
	modes := []string{wslockremote.ModeRun, wslockremote.ModeHold}
	// Probe process supervision is implemented only on these worker platforms.
	if runtime.GOOS == "linux" || runtime.GOOS == "windows" {
		modes = append(modes, wslockremote.ModeProbe)
	}
	for _, mode := range modes {
		for _, warn := range []int64{0, math.MaxInt64} {
			name := mode + "/disabled"
			if warn > 0 {
				name = mode + "/warning"
			}
			t.Run(name, func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent-profile"), false)
				s := remoteStart(t, filepath.Join(root, "new-root"), "key", "lane", "hold", 0)
				s.Mode, s.WarnFreeBytes, s.StdinOpen = mode, warn, false
				if mode == wslockremote.ModeProbe {
					// Probe runs in an existing cwd; run and hold provision a fresh root.
					if err := os.MkdirAll(s.RemoteRoot, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				p.send(t, s)
				boundary := "syncing"
				if mode == wslockremote.ModeHold {
					boundary = "held"
				} else if mode == wslockremote.ModeProbe {
					boundary = "running"
				}
				// Read every control through a known admission/run boundary: absence
				// of a notice is established by protocol order, without a timer window.
				timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
				defer timer.Stop()
				notices := 0
			observing:
				for {
					select {
					case m, ok := <-p.c.Controls():
						if !ok {
							t.Fatal("worker closed before continuing")
						}
						if m.Type == wslockremote.ControlError || m.Type == wslockremote.ControlExit {
							t.Fatalf("worker did not proceed: %+v", m)
						}
						if m.Type == wslockremote.ControlNotice {
							notices++
							if !strings.Contains(m.Text, "below warn_free_bytes") || !strings.Contains(m.Text, "job continues") {
								t.Fatal(m)
							}
						}
						if m.Type == wslockremote.ControlState && m.State == boundary {
							break observing
						}
					case <-timer.C:
						t.Fatal("worker did not reach " + boundary)
					}
				}
				want := 0
				if warn > 0 {
					want = 1
				}
				if notices != want {
					t.Fatal(notices, want)
				}
				if mode == wslockremote.ModeHold {
					p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				} else {
					p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				}
				p.control(t, wslockremote.ControlExit)
				p.wait(t, 0)
			})
		}
	}
}

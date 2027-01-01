package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// directGuardWorker uses the real worker over net.Pipe. Its supervisor children
// are local test helpers; AvailableBytes never consults the host filesystem.
func diskGuardWorkerStart(t *testing.T) wslockremote.Control {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	// Suppress the unrelated detached prune launcher for this fixture.
	controllerPut(t, filepath.Join(root, ".ws-prune-last"), "")
	s := remoteStart(t, root, "key", "lane", "echo", 0)
	s.StdinOpen = false
	return s
}

func diskGuardWorkerJoined(t *testing.T, p *remoteWorkerProcess, refused bool) {
	t.Helper()
	wstestutil.WaitSignal(t, "disk guard worker joined", p.done)
	if refused {
		if p.err == nil || !strings.Contains(p.err.Error(), "worker exit 1:") {
			t.Fatalf("expected refusal exit: %v", p.err)
		}
	} else if p.err != nil {
		t.Fatal(p.err)
	}
}

func TestDiskGuardWorkerBoundaries(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		stages := []string{"entry", "post-queue", "post-sync"}
		if mode == wslockremote.ModeHold {
			stages = stages[:2]
		}
		for stageIndex, stage := range stages {
			for _, targetKind := range []string{"root", "backing"} {
				for _, failure := range []string{"low", "permission", "disappeared"} {
					if failure == "disappeared" && targetKind == "root" && stage == "entry" {
						continue // Root-only entry ancestor resolution has its own test.
					}
					t.Run(mode+"/"+stage+"/"+targetKind+"/"+failure, func(t *testing.T) {
						s := diskGuardWorkerStart(t)
						s.Mode = mode
						marker := filepath.Join(s.RemoteRoot, "payload-ran")
						s.Env["REMOTE_FIXTURE_FILE"] = marker
						mount := filepath.Join(filepath.Dir(s.RemoteRoot), "backing")
						s.DiskGuard = diskGuardPolicy(100, mount)
						target, floor := s.RemoteRoot, int64(100)
						if targetKind == "backing" {
							target, floor = mount, 200
						}
						var queryErr error
						switch failure {
						case "permission":
							queryErr = os.ErrPermission
						case "disappeared":
							queryErr = os.ErrNotExist
						}
						calls := 0
						p := directGuardWorker(t, remoteGuardDeps{AvailableBytes: func(path string) (int64, error) {
							if path == target {
								calls++
								if calls >= stageIndex+1 {
									return 17, queryErr
								}
							}
							return 1000, nil
						}})
						p.send(t, s)
						ctx, cancel := wstestutil.WaitContext(t)
						defer cancel()
						var states []string
					observe:
						for {
							select {
							case m, ok := <-p.c.Controls():
								if !ok {
									t.Fatal("worker closed without structured refusal")
								}
								if m.Type == wslockremote.ControlError {
									assertDiskGuardRefusal(t, m, target, stage, floor, queryErr)
									break observe
								}
								if m.Type == wslockremote.ControlState {
									switch m.State {
									case "syncing":
										states = append(states, m.State)
										if stage != "post-sync" {
											t.Fatalf("sync began before %s refusal", stage)
										}
										p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
									case "running", "held", "fetching":
										t.Fatalf("passed refused admission gate: %+v", m)
									}
								}
								if m.Type == wslockremote.ControlExit {
									t.Fatalf("exit without refusal: %+v", m)
								}
							case <-ctx.Done():
								t.Fatal("worker did not refuse: " + ctx.Err().Error())
							}
						}
						diskGuardWorkerJoined(t, p, true)
						if _, err := os.Stat(marker); !os.IsNotExist(err) {
							t.Fatalf("refused payload executed: %v", err)
						}
						wantStates := []string(nil)
						if stage == "post-sync" {
							wantStates = []string{"syncing"}
						}
						if !reflect.DeepEqual(states, wantStates) || calls != stageIndex+1 {
							t.Fatalf("states=%v target queries=%d; want %v, %d", states, calls, wantStates, stageIndex+1)
						}
					})
				}
			}
		}
	}
}

func TestDiskGuardWorkerEntryMissingRoot(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	s := diskGuardWorkerStart(t)
	s.RemoteRoot = filepath.Join(base, "not-created", "nested")
	s.DiskGuard = diskGuardPolicy(100, "")
	// Stop at process-guard preflight after disk admission; no layout or anchor.
	s.GuardProcesses = []string{"blocked"}
	var queried []string
	p := directGuardWorker(t, remoteGuardDeps{
		Lister: fixedGuardLister("blocked"),
		AvailableBytes: func(path string) (int64, error) {
			queried = append(queried, path)
			if path != base {
				return 0, &os.PathError{Op: "statfs", Path: path, Err: os.ErrNotExist}
			}
			return 100, nil
		},
	})
	p.send(t, s)
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Code != float64(wslock.GuardBlockedExitCode) {
		t.Fatal(exit)
	}
	diskGuardWorkerJoined(t, p, false)
	if !reflect.DeepEqual(queried, []string{s.RemoteRoot, filepath.Dir(s.RemoteRoot), base}) {
		t.Fatal(queried)
	}
	if _, err := os.Stat(s.RemoteRoot); !os.IsNotExist(err) {
		t.Fatalf("entry query provisioned root: %v", err)
	}
}

func TestDiskGuardWorkerHoldPermitted(t *testing.T) {
	for _, policyKind := range []string{"absent", "root_only", "mount_only", "both"} {
		t.Run(policyKind, func(t *testing.T) {
			s := diskGuardWorkerStart(t)
			s.Mode = wslockremote.ModeHold
			mount := filepath.Join(filepath.Dir(s.RemoteRoot), "backing")
			switch policyKind {
			case "root_only":
				s.DiskGuard = diskGuardPolicy(100, "")
			case "mount_only":
				s.DiskGuard = diskGuardPolicy(0, mount)
			case "both":
				s.DiskGuard = diskGuardPolicy(100, mount)
			}
			calls := map[string]int{}
			p := directGuardWorker(t, remoteGuardDeps{AvailableBytes: func(path string) (int64, error) {
				calls[path]++
				if path == mount {
					return 200, nil
				}
				return 100, nil
			}})
			p.send(t, s)
			p.state(t, "held")
			p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			if exit := p.control(t, wslockremote.ControlExit); exit.Code != float64(0) {
				t.Fatal(exit)
			}
			diskGuardWorkerJoined(t, p, false)
			want := map[string]int{}
			if s.DiskGuard != nil {
				if s.DiskGuard.MinFreeBytes != nil {
					want[s.RemoteRoot] = 2
				}
				if len(s.DiskGuard.BackingMounts) > 0 {
					want[mount] = 2
				}
			}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("hold queries=%v want=%v (no post-sync check)", calls, want)
			}
		})
	}
}

func TestDiskGuardWorkerAdvisoryAndProbe(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		t.Run(mode, func(t *testing.T) {
			s := diskGuardWorkerStart(t)
			s.Mode, s.WarnFreeBytes = mode, 100
			s.GuardProcesses = []string{"blocked"}
			if mode == wslockremote.ModeProbe {
				s.DiskGuard = diskGuardPolicy(100, filepath.Join(s.RemoteRoot, "missing-mount"))
			}
			calls := 0
			p := directGuardWorker(t, remoteGuardDeps{
				Lister: fixedGuardLister("blocked"),
				AvailableBytes: func(path string) (int64, error) {
					calls++
					if path != s.RemoteRoot {
						return 0, fmt.Errorf("unexpected hard-floor query %s", path)
					}
					return 17, nil
				},
			})
			p.send(t, s)
			notice := p.control(t, wslockremote.ControlNotice)
			if !strings.Contains(notice.Text, "below warn_free_bytes") || !strings.Contains(notice.Text, "job continues") {
				t.Fatal(notice)
			}
			// This later preflight barrier proves disk admission continued without
			// launching a probe payload or claiming unsupported Darwin supervision.
			exit := p.control(t, wslockremote.ControlExit)
			if exit.Code != float64(wslock.GuardBlockedExitCode) || exit.GuardReason != wslock.GuardReasonBlocked {
				t.Fatal(exit)
			}
			diskGuardWorkerJoined(t, p, false)
			if calls != 1 {
				t.Fatalf("advisory queries=%d want 1", calls)
			}
		})
	}
}

func TestDiskGuardWorkerValidatesBeforeQuery(t *testing.T) {
	p := directGuardWorker(t, remoteGuardDeps{AvailableBytes: func(string) (int64, error) {
		t.Error("invalid start reached filesystem query")
		return 0, nil
	}})
	s := diskGuardWorkerStart(t)
	s.WorktreeKey, s.WarnFreeBytes = "../escape", 100
	s.DiskGuard = diskGuardPolicy(100, "")
	p.send(t, s)
	if refusal := p.control(t, wslockremote.ControlError); refusal.Code != "protocol" {
		t.Fatal(refusal)
	}
	diskGuardWorkerJoined(t, p, true)
}

func TestDiskGuardWorkerAdvisoryContinues(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			s := diskGuardWorkerStart(t)
			s.Mode, s.WarnFreeBytes = mode, 100
			s.Argv[2] = "hold-env" // Native fixture exits successfully without a synced tree.
			calls := 0
			p := directGuardWorker(t, remoteGuardDeps{AvailableBytes: func(string) (int64, error) {
				calls++
				return 17, nil
			}})
			p.send(t, s)
			notice := p.control(t, wslockremote.ControlNotice)
			if !strings.Contains(notice.Text, "below warn_free_bytes") || !strings.Contains(notice.Text, "job continues") {
				t.Fatal(notice)
			}
			if mode == wslockremote.ModeHold {
				p.state(t, "held")
			} else {
				p.state(t, "syncing")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				p.state(t, "running")
				p.state(t, "fetching")
			}
			p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			if exit := p.control(t, wslockremote.ControlExit); exit.Code != float64(0) || exit.Outcome != wslock.OutcomePass {
				t.Fatal(exit)
			}
			diskGuardWorkerJoined(t, p, false)
			if calls != 1 {
				t.Fatalf("advisory unexpectedly became a repeated hard gate: queries=%d", calls)
			}
		})
	}
}

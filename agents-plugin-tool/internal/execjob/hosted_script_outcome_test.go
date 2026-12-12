package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

type scriptOutcomeHolders struct {
	HostedHolders
	spawn func(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error)
}

func (f scriptOutcomeHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	return f.spawn(id, spec)
}

func TestHostedScriptSpawnOutcomes(t *testing.T) {
	for _, outcome := range []string{"uncertain", "preadmission", "launch_failed"} {
		t.Run(outcome, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			t.Cleanup(func() { fx.h.Close() })
			readEntered, readAllowed, readDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			releaseRead := sync.OnceFunc(func() { close(readAllowed) })
			var path string
			var content []byte
			var readErr error
			script := strings.Repeat("#", 46<<10)
			fx.h.opts.Holders = scriptOutcomeHolders{HostedHolders: fx.holders, spawn: func(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
				fx.h.mu.Lock()
				j := fx.h.byHolder[id]
				path = fx.h.scriptPath(j.row.ID)
				_, err := spillRemoteCommand([]string{"ws-mcp", "lock", "--profile", "builder", "--shell", "--", script}, true, path)
				if err == nil {
					j.scriptPath = path
				}
				fx.h.mu.Unlock()
				if err != nil {
					return wsholder.ChildStatus{}, err
				}
				switch outcome {
				case "preadmission":
					return wsholder.ChildStatus{}, &core.Error{Code: "invalid", Message: "refused before admission", PreAdmission: true}
				case "launch_failed":
					code := -1
					return wsholder.ChildStatus{State: "exited", ExitCode: &code, Reason: "launch_failed", Detail: "fixture starter refusal"}, nil
				default:
					if _, err := fx.holders.Spawn(id, spec); err != nil {
						return wsholder.ChildStatus{}, err
					}
					// Admission survives its request transport. Hold the controller at the
					// file-read boundary until the failed Spawn and Stop have both returned.
					go func() {
						close(readEntered)
						<-readAllowed
						content, readErr = os.ReadFile(path)
						close(readDone)
					}()
					return wsholder.ChildStatus{}, &core.Error{Code: "outcome_unknown", Message: "request connection lost", Uncertain: true}
				}
			}}
			if outcome == "uncertain" {
				fx.holders.stopErr = errors.New("holder transport detached")
				t.Cleanup(func() { releaseRead(); waitExecSignal(t, "admitted controller file read joined", readDone) })
			}
			v, err := fx.launch(context.Background(), nil, HostedLaunch{})
			if path == "" {
				t.Fatalf("Spawn did not create spill: %v", err)
			}
			if outcome != "uncertain" {
				if !v.Terminal() {
					t.Fatalf("definite failure not terminal: %+v %v", v, err)
				}
				if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("definite failure retained spill: %v", statErr)
				}
				return
			}
			waitExecSignal(t, "admitted controller waiting to read spill", readEntered)
			if err == nil || v.Terminal() {
				t.Fatalf("ambiguous launch must remain live: %+v %v", v, err)
			}
			fx.h.mu.Lock()
			tracked := fx.h.jobs[v.ID].scriptPath
			fx.h.mu.Unlock()
			if tracked != path {
				t.Fatalf("lost cleanup ownership: %q", tracked)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("spill removed before confirmed retirement: %v", err)
			}
			releaseRead()
			waitExecSignal(t, "admitted controller read spill after uncertain Spawn", readDone)
			if readErr != nil || string(content) != script {
				t.Fatalf("delayed controller read: %v bytes=%d", readErr, len(content))
			}
			fx.holders.mu.Lock()
			fx.holders.stopErr = nil
			fx.holders.mu.Unlock()
			stopped, err := fx.h.Stop("lead", v.ID)
			if err != nil || !stopped.Terminal() {
				t.Fatalf("confirmed retirement: %+v %v", stopped, err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("retired spill remains: %v", err)
			}
			fx.h.mu.Lock()
			tracked = fx.h.jobs[v.ID].scriptPath
			fx.h.mu.Unlock()
			if tracked != "" {
				t.Fatalf("removed spill still tracked: %q", tracked)
			}
		})
	}
}

func TestHostedScriptRemovalFailureRetainsOwnership(t *testing.T) {
	for _, durable := range []bool{false, true} {
		for _, retry := range []string{"retirement", "stop", "prune"} {
			t.Run(fmt.Sprintf("durable=%v/%s", durable, retry), func(t *testing.T) {
				fx := newHostedFixture(t, time.Hour)
				stopEntered, stopRelease := make(chan struct{}), make(chan struct{})
				releaseStop := sync.OnceFunc(func() { close(stopRelease) })
				t.Cleanup(func() { releaseStop(); fx.h.Close() })
				v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
				if err != nil {
					t.Fatal(err)
				}
				path := fx.h.scriptPath(v.ID)
				// A nonempty directory models a transient Windows unlink failure on
				// every OS, including root-run tests. The blocker stays through OnExit.
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				blocker := filepath.Join(path, "locked")
				if err := os.WriteFile(blocker, []byte("block"), 0600); err != nil {
					t.Fatal(err)
				}
				fx.h.mu.Lock()
				job := fx.h.jobs[v.ID]
				job.scriptPath = path
				job.row.Notify = false
				fx.h.mu.Unlock()
				var once sync.Once
				fx.holders.mu.Lock()
				fx.holders.beforeStop = func(id string) {
					if id == v.HolderID {
						once.Do(func() { close(stopEntered); <-stopRelease })
					}
				}
				session := append(json.RawMessage(nil), fx.holders.launched[v.HolderID].Session...)
				fx.holders.mu.Unlock()
				fx.holders.exit(v.HolderID, 0)
				waitExecSignal(t, "retiring holder entered Stop", stopEntered)
				code := 0
				desc := wsholder.Descriptor{ID: v.HolderID, Session: session}
				exit := wsholder.Exit{ExitCode: &code, Reason: "child_exited"}
				// Mirror the production OnExit wiring, which clears byHolder while the
				// asynchronous Stop is still in flight, for both legacy and Core exits.
				if durable {
					if err := fx.h.HolderGoneDurable(desc, exit); err != nil {
						t.Fatal(err)
					}
				} else {
					fx.h.HolderGone(desc, exit)
				}
				fx.h.mu.Lock()
				mapped := fx.h.byHolder[v.HolderID] != nil
				tracked := job.scriptPath
				fx.h.opts.MaxHistoryJobs = 0
				fx.h.mu.Unlock()
				if mapped || tracked != path {
					t.Fatalf("OnExit mapping=%v cleanup=%q", mapped, tracked)
				}
				fx.h.pruneBeforeAdmit()
				fx.h.mu.Lock()
				retained := fx.h.jobs[v.ID] == job
				fx.h.mu.Unlock()
				if !retained {
					t.Fatal("row pruned while it still owns failed unlink")
				}
				if retry == "retirement" {
					if err := os.Remove(blocker); err != nil {
						t.Fatal(err)
					}
				}
				releaseStop()
				// The event has scheduled all background work; no new callbacks can be
				// admitted by this fixture. Join the full stop callback, not just Stop's
				// entry, before exercising a later terminal Stop or pruning retry.
				joined := make(chan struct{})
				go func() { fx.h.background.Wait(); close(joined) }()
				waitExecSignal(t, "retiring holder callback joined", joined)
				if retry != "retirement" {
					fx.h.mu.Lock()
					tracked = job.scriptPath
					fx.h.mu.Unlock()
					if tracked != path {
						t.Fatal("failed retirement unlink lost ownership")
					}
					if err := os.Remove(blocker); err != nil {
						t.Fatal(err)
					}
					if retry == "stop" {
						if _, err := fx.h.Stop("lead", v.ID); err != nil {
							t.Fatal(err)
						}
					} else {
						fx.h.pruneBeforeAdmit()
					}
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s retry left script: %v", retry, err)
				}
				fx.h.mu.Lock()
				tracked = job.scriptPath
				fx.h.mu.Unlock()
				if tracked != "" {
					t.Fatalf("successful cleanup retained path: %q", tracked)
				}
				fx.h.pruneBeforeAdmit()
				if _, err := fx.h.Get("lead", v.ID); !errors.Is(err, ErrExecEvicted) {
					t.Fatalf("cleaned row not eligible for pruning: %v", err)
				}
				fx.store.mu.Lock()
				deleted := slices.Contains(fx.store.deleted, v.ID)
				fx.store.mu.Unlock()
				if !deleted {
					t.Fatal("eligible row not durably deleted")
				}
			})
		}
	}
}

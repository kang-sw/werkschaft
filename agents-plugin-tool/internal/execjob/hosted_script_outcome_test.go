package execjob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { fx.h.Close() })
	// A nonempty directory makes Remove fail on every OS without permissions
	// assumptions (tests may run as root); remove its blocker before the retry.
	path := filepath.Join(t.TempDir(), "blocked.sh")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(path, "open")
	if err := os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	j := &hostedJob{row: HostedJobRow{ID: "script-owner", Owner: "lead", State: HostedExited}, scriptPath: path, out: fx.h.rings.NewJob(), done: make(chan struct{})}
	fx.h.jobs[j.row.ID] = j
	fx.h.endLocked(j)
	tracked := j.scriptPath
	fx.h.opts.MaxHistoryJobs = 0
	dropped, _, _ := fx.h.pruneHistoryLocked()
	fx.h.mu.Unlock()
	if tracked != path || len(dropped) != 0 {
		t.Fatalf("failed removal lost cleanup ownership: path=%q dropped=%d", tracked, len(dropped))
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	fx.h.removeScriptLocked(j)
	tracked = j.scriptPath
	fx.h.mu.Unlock()
	if tracked != "" {
		t.Fatalf("successful retry retained path: %q", tracked)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry left spill: %v", err)
	}
	// Missing already-removed files also release cleanup ownership.
	fx.h.mu.Lock()
	j.scriptPath = path
	fx.h.removeScriptLocked(j)
	tracked = j.scriptPath
	fx.h.mu.Unlock()
	if tracked != "" {
		t.Fatal("ErrNotExist retained cleanup ownership")
	}
}

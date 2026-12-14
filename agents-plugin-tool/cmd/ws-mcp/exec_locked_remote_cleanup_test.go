package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real controller wakes cross the authenticated HTTP route; NewHosted then
// reloads SQLite with a fresh projector, as in a daemon replacement.
func TestHostedRemoteCleanupSurvivesRestartAndFullQuit(t *testing.T) {
	for _, mode := range []string{"completed", "rejected_before_ssh", "unacknowledged"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			remote := newControllerFixture(t)
			binary := buildDashboardTestBin(t, "")
			state := t.TempDir()
			link := &hostedExecLink{}
			identity, err := core.HashExecutable(binary, nil)
			if err != nil {
				t.Fatal(err)
			}
			var trackedPIDs []int
			t.Cleanup(func() {
				// StopAllFenced refuses to drain generations when unresolved remote
				// cleanup remains; shut down and join our own holder generation
				// explicitly after hub/daemon close so it never leaks past TempDir.
				cleanupHolderGeneration(t, state, identity, trackedPIDs)
			})
			hub := newDashboardHoldersWithCore(state, io.Discard, link, core.EnsureOptions{CacheDir: state, Executable: identity})
			t.Cleanup(hub.Close)
			dir, err := wsdashboard.Dir("")
			if err != nil {
				t.Fatal(err)
			}
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: version, Log: io.Discard, Holders: hub,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			d.SetLockService(link)

			var hosted *execjob.Hosted
			var projection *wslockview.Projector
			open := func() {
				t.Helper()
				projection, err = wslockview.New(filepath.Join(state, "locks"))
				if err != nil {
					t.Fatal(err)
				}
				store, e := execjob.OpenHostedStore(filepath.Join(state, hostedExecStoreName))
				if e != nil {
					t.Fatal(e)
				}
				hosted, err = execjob.NewHosted(execjob.HostedOptions{
					Holders: hub, Store: store, Sessions: allowSessions{}, ExitDir: filepath.Join(state, hostedExecExitsName),
					LockBinary: binary, LockSSHProgram: remote.self, Locks: projection,
				})
				if err != nil {
					t.Fatal(err)
				}
				link.locks.Store(projection)
				link.hosted.Store(hosted)
				hosted.Start()
			}
			open()
			t.Cleanup(func() {
				_, release := hub.StopAllFenced()
				release()
				_ = hosted.Close()
			})
			req := execjob.HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: remote.work, Cwd: remote.work,
				Argv:    []string{remote.self, "-test.run=^TestHostedLockLifecyclePayload$"},
				Environ: append(remote.opts.Env, "HOSTED_LOCK_PAYLOAD=stdin"), StdinOpen: true, Async: true,
				Lock: &execjob.LockSpec{Lane: "heavy", Profile: "build", Project: "My.Project"},
			}
			wantProof := execjob.RemoteCleanupAcked
			switch mode {
			case "rejected_before_ssh":
				req.Lock.Project = "..."
				wantProof = execjob.RemoteCleanupNeverStarted
			case "unacknowledged":
				// The peer reads ControlStart then fails without ControlExit.
				// No claim about cleanup can be inferred from its exit status.
				req.Environ = append(req.Environ, "LOCK_CONTROLLER_PROTOCOL=protocol")
				wantProof = ""
			}
			v, err := hosted.Launch(context.Background(), nil, req)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "completed" {
				f := &lockLifecycleFixture{h: hosted}
				f.entered(t, v.ID)
				if _, err = hosted.Write("lead", v.ID, []byte("release\n"), true); err != nil {
					t.Fatal(err)
				}
			}
			wstestutil.Wait(t, "terminal remote row with cleanup proof", func() (bool, string) {
				row, e := hosted.Get("lead", v.ID)
				// A terminal RAM snapshot can precede its SQLite commit. Wait for
				// committed eligibility before checking the successful quit path.
				survivors := hosted.LockSurvivors()
				empty, proofErr := projection.DomainEmptyProfile("build", "heavy", v.LockDomain)
				return e == nil && row.Terminal() && row.RemoteCleanupState == wantProof &&
						(wantProof == "" || (len(survivors) == 0 && empty && proofErr == nil)),
					fmt.Sprintf("view=%+v err=%v survivors=%+v empty=%v proofErr=%v", row, e, survivors, empty, proofErr)
			})
			if mode == "rejected_before_ssh" {
				if _, err = os.Stat(remote.counter); !os.IsNotExist(err) {
					t.Fatalf("SSH ran on rejection: %v", err)
				}
			}
			checkProof := func() {
				t.Helper()
				empty, e := projection.DomainEmptyProfile("build", "heavy", v.LockDomain)
				proven := wantProof != ""
				if empty != proven || (e == nil) != proven {
					t.Fatalf("empty=%v err=%v mode=%s", empty, e, mode)
				}
				if survivors := hosted.LockSurvivors(); (len(survivors) == 0) != proven {
					t.Fatalf("survivors=%+v", survivors)
				}
			}
			fullQuit := func(want int) {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/shutdown/all", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
				w := httptest.NewRecorder()
				d.Handler().ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("Full Quit=%d want=%d body=%s", w.Code, want, w.Body)
				}
			}
			checkProof()
			if mode == "unacknowledged" {
				fullQuit(http.StatusConflict)
			}
			if err = hosted.Close(); err != nil {
				t.Fatal(err)
			}
			open()
			checkProof()
			trackedPIDs = append(trackedPIDs, readHolderGenerationPID(state, identity)...)
			wantStatus := http.StatusAccepted
			if mode == "unacknowledged" {
				wantStatus = http.StatusConflict
			}
			fullQuit(wantStatus)
		})
	}
}

func readHolderGenerationPID(state string, identity core.ExecutableIdentity) []int {
	raw, err := os.ReadFile(filepath.Join(state, "holders-go", identity.Generation()+".json"))
	if err != nil {
		return nil
	}
	var rec core.Record
	if json.Unmarshal(raw, &rec) != nil || rec.PID <= 0 {
		return nil
	}
	return []int{rec.PID}
}

func cleanupHolderGeneration(t *testing.T, state string, identity core.ExecutableIdentity, knownPIDs []int) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	identities := map[int]string{}
	pidSet := make(map[int]bool, len(knownPIDs))
	for _, pid := range knownPIDs {
		if pid > 0 {
			pidSet[pid] = true
		}
	}
	entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: state})
	if err != nil {
		t.Errorf("discover holder generations: %v", err)
	}
	for _, entry := range entries {
		if entry.Record.Generation() != identity.Generation() {
			continue
		}
		if entry.Record.PID > 0 {
			pidSet[entry.Record.PID] = true
		}
		if entry.Authenticated {
			// Capture a kernel identity while the endpoint proves this is our holder.
			if stamp, err := dashboardProcessIdentity(entry.Record.PID); err == nil && stamp != "" {
				for pid, identity := range fixtureProcessTargets(t, entry.Record.PID, stamp) {
					identities[pid] = identity
				}
			}
			c, attachErr := core.Attach(ctx, entry.Record)
			if attachErr != nil {
				t.Logf("attach holder %s before fallback: %v", entry.Record.ID, attachErr)
				continue
			}
			res, shutErr := c.Shutdown(ctx, core.ShutdownOptions{})
			c.Close()
			if shutErr != nil || !res.ShuttingDown {
				t.Logf("shutdown holder %s before fallback: result=%+v err=%v", entry.Record.ID, res, shutErr)
			}
		} else if !entry.Dead {
			t.Errorf("unauthenticated live holder %+v: %v", entry.Record, entry.Err)
		}
	}
	for pid, stamp := range identities {
		cleanupHolderProcess(t, pid, stamp)
	}
	ownerLock := filepath.Join(state, "holders-go", identity.Generation()+".owner.lock")
	if _, statErr := os.Stat(ownerLock); statErr == nil {
		lock := flock.New(ownerLock)
		wstestutil.Wait(t, "holder owner lock release", func() (bool, string) {
			ok, lockErr := lock.TryLock()
			if lockErr != nil {
				return false, lockErr.Error()
			}
			return ok, ownerLock
		})
		if closeErr := lock.Close(); closeErr != nil {
			t.Errorf("close holder owner lock: %v", closeErr)
		}
	}
	pids := make([]int, 0, len(pidSet))
	for pid := range pidSet {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		wstestutil.Wait(t, "holder process exited", func() (bool, string) {
			return !wsstate.ProcessAlive(pid), fmt.Sprintf("pid=%d", pid)
		})
	}
}

// Bound graceful exit, then revalidate the captured kernel identity before each
// fallback signal. Every descendant is validated and signaled individually.
func cleanupHolderProcess(t *testing.T, pid int, identity string) {
	t.Helper()
	gone := func() bool {
		if !wsstate.ProcessAlive(pid) {
			return true
		}
		current, err := dashboardProcessIdentity(pid)
		return err == nil && current != identity
	}
	start := time.Now()
	var sentTerm, sentKill, refused bool
	var termAt time.Time
	wstestutil.Wait(t, fmt.Sprintf("holder %d cleanup exit", pid), func() (bool, string) {
		if gone() {
			return true, ""
		}
		checkSignal := func(sig os.Signal) bool {
			current, err := dashboardProcessIdentity(pid)
			if err != nil || current == "" || identity == "" || current != identity {
				if !gone() {
					t.Errorf("refusing holder %d fallback: kernel identity unavailable", pid)
				}
				refused = true
				return false
			}
			if err := signalFixtureProcess(pid, identity, sig); err != nil {
				t.Logf("holder %d signal: %v", pid, err)
			}
			return true
		}
		if !sentTerm && time.Since(start) >= 5*time.Second {
			sentTerm = true
			termAt = time.Now()
			if !checkSignal(os.Interrupt) {
				return true, ""
			}
		}
		if sentTerm && !sentKill && time.Since(termAt) >= 5*time.Second {
			sentKill = true
			if !checkSignal(os.Kill) {
				return true, ""
			}
		}
		switch {
		case refused:
			return true, ""
		case sentKill:
			return false, fmt.Sprintf("holder %d still alive after graceful/TERM/KILL", pid)
		case sentTerm:
			return false, fmt.Sprintf("holder %d still alive after graceful/TERM", pid)
		default:
			return false, fmt.Sprintf("holder %d still alive after graceful exit", pid)
		}
	})
}

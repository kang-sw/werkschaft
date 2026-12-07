package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslockview"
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
			wstestutil.WaitFor(t, 30*time.Second, "terminal remote row with cleanup proof", func() (bool, string) {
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
			wantStatus := http.StatusAccepted
			if mode == "unacknowledged" {
				wantStatus = http.StatusConflict
			}
			fullQuit(wantStatus)
		})
	}
}

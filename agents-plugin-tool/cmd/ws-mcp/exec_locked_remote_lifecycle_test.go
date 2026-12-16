package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedRemoteLockedWakeLifecycle(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	remote := newControllerFixture(t)
	binary := buildDashboardTestBin(t, "")
	state := t.TempDir()
	link := &hostedExecLink{}
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), ScratchCapture: true, Version: version, Log: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Close() })
	daemon.SetLockService(link)
	identity, err := core.HashExecutable(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := newDashboardHoldersWithCore(state, io.Discard, link, core.EnsureOptions{CacheDir: state, Executable: identity})
	projection, err := wslockview.New(filepath.Join(state, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := execjob.OpenHostedStore(filepath.Join(state, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{
		Holders: hub, Store: store, Sessions: allowSessions{},
		ExitDir: filepath.Join(state, hostedExecExitsName), LockBinary: binary,
		LockSSHProgram: remote.self, Locks: projection,
		LockProfileFile: filepath.Join(state, "absent-local-profile"),
	})
	if err != nil {
		t.Fatal(err)
	}
	link.hosted.Store(hosted)
	link.locks.Store(projection)
	daemon.LockServiceChanged()
	hosted.Start()
	t.Cleanup(func() {
		result, release := hub.StopAllFenced()
		release()
		if len(result.Remaining) != 0 {
			t.Errorf("survivors: %+v", result)
		}
		hub.Close()
		_ = hosted.Close()
	})
	f := &lockLifecycleFixture{h: hosted, hub: hub, projection: projection}
	v, err := hosted.Launch(context.Background(), nil, execjob.HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: remote.work, Cwd: remote.work,
		Argv:      []string{remote.self, "-test.run=^TestHostedLockLifecyclePayload$"},
		Environ:   append(remote.opts.Env, "HOSTED_LOCK_PAYLOAD=stdin"),
		StdinOpen: true, Async: true,
		Lock: &execjob.LockSpec{Lane: "heavy", Profile: "build", Project: "My.Project"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A remote attempt has no local admission record. Only an authenticated wake
	// from the real controller can advance this projection to running.
	f.entered(t, v.ID)
	running := f.state(t, v.ID, "running", 0)
	if running.LockProfile != "build" || running.LockNotice == "" {
		t.Fatalf("remote metadata: %+v", running)
	}
	snapshot, err := projection.State()
	if err != nil || len(snapshot.Lanes) != 0 || len(snapshot.Remote) != 1 || len(snapshot.Remote[0].Attempts) != 1 {
		t.Fatalf("projection=%+v err=%v", snapshot, err)
	}
	attempt := snapshot.Remote[0].Attempts[0]
	if attempt.ExecID != v.ID || attempt.State != "running" || attempt.Domain != v.LockDomain {
		t.Fatalf("attempt=%+v", attempt)
	}
	if _, err = hosted.Write("lead", v.ID, []byte("release\n"), true); err != nil {
		t.Fatal(err)
	}
	// Race-instrumented payload, worker and fake SSH each drain on exit, followed
	// by the real controller's bounded pipe drains. Wait for the hosted exit fact.
	wstestutil.Wait(t, "remote hosted completion", func() (bool, string) {
		done, e := hosted.Get("lead", v.ID)
		_, tail, _ := hosted.Tail("lead", v.ID, 8192)
		return e == nil && done.LockState == "done" && done.ExitCode != nil && *done.ExitCode == 0, fmt.Sprintf("%+v %v tail=%s", done, e, tail.Data)
	})
	snapshot, err = projection.State()
	if err != nil || len(snapshot.Remote) != 1 || len(snapshot.Remote[0].Attempts) != 0 || snapshot.Remote[0].Connected || len(snapshot.Remote[0].DeclaredLanes) == 0 {
		t.Fatalf("completed projection=%+v err=%v", snapshot, err)
	}
	remote.connections(t, 1)
	if _, err = os.Stat(filepath.Join(state, "absent-local-profile")); !os.IsNotExist(err) {
		t.Fatalf("unexpected local lane profile: %v", err)
	}
}

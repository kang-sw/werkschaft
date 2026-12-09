package main

import (
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"testing"
)

func TestLockRemoteEphemeralFetchFailure(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.SyncMode = "ephemeral"
	s.StdinOpen = false
	p.send(t, s)
	work := p.state(t, "syncing").WorkDir
	syncTestPut(t, work, "tree/input", "x")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "fetching")
	remoteOutput(t, p)
	dest := filepath.Join(wstestutil.CanonicalTempDir(t), "blocked")
	if err := os.WriteFile(dest, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, dest, []string{"tree/result"})
	if err == nil {
		t.Fatal("blocked fetch succeeded")
	}
	if _, err := os.Stat(work); err != nil {
		t.Fatal("removed before finish", err)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
	if _, err := os.Stat(filepath.Dir(work)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

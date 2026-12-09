package main

import (
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"testing"
)

func TestLockRemoteEphemeralConcurrentLayout(t *testing.T) {
	s := wslockremote.Control{RemoteRoot: wstestutil.CanonicalTempDir(t), Project: "p", WorktreeKey: "key", Lane: "lane", SyncMode: "ephemeral"}
	common, a, err := remoteLayout(s)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := remoteLayout(s)
	if err != nil {
		t.Fatal(err)
	}
	if a == b || filepath.Dir(a) != filepath.Dir(b) {
		t.Fatal(a, b)
	}
	outside := wstestutil.CanonicalTempDir(t)
	marker := filepath.Join(outside, "keep")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(a, "link")); err != nil {
		t.Log("symlink unavailable:", err)
	}
	if err := removeRemoteEphemeral(s, a); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{b, common, marker} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(p, err)
		}
	}
	if err := removeRemoteEphemeral(s, b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(b)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := removeRemoteEphemeral(s, outside); err == nil {
		t.Fatal("accepted outside path")
	}
}
func TestLockRemoteEphemeralCancelBeforeRun(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.SyncMode = "ephemeral"
	p.send(t, s)
	work := p.state(t, "syncing").WorkDir
	p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
	if _, err := os.Stat(filepath.Dir(work)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

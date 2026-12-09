//go:build darwin || linux

package main

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteWorkerLocalSignalFencesDomain(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks := filepath.Join(root, "locks")
	p := startRemoteWorker(t, locks, filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "tree", 0)
	remoteHold(t, p, s)
	identity := remoteIdentity(t, locks, s.Lane, s.Domain)
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Signal != "canceled" || exit.Code != float64(-1) {
		t.Fatal(exit)
	}
	p.wait(t, 0)
	remoteDomainEmpty(t, identity)
	remoteEmpty(t, locks, s.Lane, s.Domain)
}

func TestRemoteWorkerPayloadSignalCode(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.Argv = nil
	s.Shell = "kill -TERM $$"
	s.StdinOpen = false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	fetching := p.state(t, "fetching")
	if fetching.Code != float64(143) {
		t.Fatal(fetching)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Code != float64(143) {
		t.Fatal(exit)
	}
	p.wait(t, 0)
}

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteWorkerTypedFailures(t *testing.T) {
	for _, kind := range []string{"layout", "lock", "payload", "unexpected-control"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			locks, cache := filepath.Join(root, "locks"), filepath.Join(root, "cache")
			if kind == "layout" || kind == "lock" {
				target := cache
				if kind == "lock" {
					target = locks
				}
				if err := os.WriteFile(target, []byte("file"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := startRemoteWorker(t, locks, filepath.Join(root, "absent"), false)
			s := remoteStart(t, cache, "key", "lane", "echo", 0)
			s.StdinOpen = false
			if kind == "payload" {
				s.Argv = []string{filepath.Join(root, "missing-executable")}
			}
			p.send(t, s)
			if kind == "payload" || kind == "unexpected-control" {
				p.state(t, "syncing")
				control := wslockremote.ControlRun
				if kind == "unexpected-control" {
					control = wslockremote.ControlFinish
				}
				p.send(t, wslockremote.Control{Type: control})
			}
			errorCode := kind
			if kind == "unexpected-control" {
				errorCode = "protocol"
			}
			m := p.control(t, wslockremote.ControlError)
			if m.Code != errorCode || m.Text == "" {
				t.Fatalf("error=%+v want=%s", m, errorCode)
			}
			p.wait(t, 1)
			if kind == "payload" || kind == "unexpected-control" {
				remoteEmpty(t, locks, s.Lane, s.Domain)
			}
		})
	}
}

func TestRemoteWorkerCancelOpenTransfer(t *testing.T) {
	for _, kind := range []string{"tar_push", "tar_pull"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			locks, cache := filepath.Join(root, "locks"), filepath.Join(root, "cache")
			p := startRemoteWorker(t, locks, filepath.Join(root, "absent"), false)
			s := remoteStart(t, cache, "key", "lane", "echo", 0)
			s.StdinOpen = false
			p.send(t, s)
			p.state(t, "syncing")
			path := "tree"
			if kind == "tar_pull" {
				work := filepath.Join(cache, "Projects", "project", "key__lane")
				syncTestPut(t, work, "tree/input", "x")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				p.state(t, "fetching")
				// No controller reads this channel, so the stream cannot complete in
				// its initial credit window; cancellation must join its writer.
				if err := os.WriteFile(filepath.Join(work, "tree/result"), make([]byte, 1<<20), 0600); err != nil {
					t.Fatal(err)
				}
				path = "tree/result"
			}
			id := p.c.NextChannel()
			p.send(t, wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: kind, Path: path})
			p.control(t, wslockremote.ControlOpened)
			p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			m := p.control(t, wslockremote.ControlExit)
			if m.Signal != "canceled" {
				t.Fatal(m)
			}
			p.wait(t, 0)
			remoteEmpty(t, locks, s.Lane, s.Domain)
		})
	}
}

func TestRemoteWorkerTwoLanesOwnSeparateWorkspaces(t *testing.T) {
	root := t.TempDir()
	locks, cache := filepath.Join(root, "locks"), filepath.Join(root, "cache")
	a := startRemoteWorker(t, locks, filepath.Join(root, "absent"), false)
	b := startRemoteWorker(t, locks, filepath.Join(root, "absent"), false)
	for i, p := range []*remoteWorkerProcess{a, b} {
		lane := []string{"a", "b"}[i]
		s := remoteStart(t, cache, "same-key", lane, "hold", 0)
		p.send(t, s)
		p.state(t, "syncing")
	}
	// Both lanes own the critical section before either transfer starts.
	for i, p := range []*remoteWorkerProcess{a, b} {
		local := t.TempDir()
		lane := []string{"a", "b"}[i]
		syncTestPut(t, local, "tree/"+lane, lane)
		if err := wslockremote.PushSync(p.ctx, remoteProcessOpener{t, p}, wslockremote.SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar"}); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range []*remoteWorkerProcess{a, b} {
		lane, other := []string{"a", "b"}[i], []string{"b", "a"}[i]
		work := filepath.Join(cache, "Projects", "project", "same-key__"+lane, "tree")
		if body, err := os.ReadFile(filepath.Join(work, lane)); err != nil || string(body) != lane {
			t.Fatal(string(body), err)
		}
		if _, err := os.Stat(filepath.Join(work, other)); !os.IsNotExist(err) {
			t.Fatal("workspace crossed lanes", err)
		}
		p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
		p.control(t, wslockremote.ControlExit)
		p.wait(t, 0)
	}
}

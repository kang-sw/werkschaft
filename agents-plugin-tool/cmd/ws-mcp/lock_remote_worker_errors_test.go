package main

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteWorkerTypedFailures(t *testing.T) {
	for _, kind := range []string{"layout", "lock", "payload", "unexpected-control"} {
		t.Run(kind, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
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
			// These fixtures do not exercise pruning; prevent an unjoined prune child.
			if kind != "layout" {
				if err := os.MkdirAll(cache, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cache, ".ws-prune-last"), nil, 0600); err != nil {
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
			root := wstestutil.CanonicalTempDir(t)
			locks, cache := filepath.Join(root, "locks"), filepath.Join(root, "cache")
			// These fixtures do not exercise pruning; prevent an unjoined prune child.
			if kind != "layout" {
				if err := os.MkdirAll(cache, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cache, ".ws-prune-last"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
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
				// The unread stream stalls in its initial credit window. A payload
				// stop must leave this fetch usable until finish seals the window.
				if err := os.WriteFile(filepath.Join(work, "tree/result"), make([]byte, 1<<20), 0600); err != nil {
					t.Fatal(err)
				}
				path = "tree/result"
			}
			id := p.c.NextChannel()
			p.send(t, wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: kind, Path: path})
			p.control(t, wslockremote.ControlOpened)
			p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			want := wslock.OutcomeCancelled
			if kind == "tar_pull" {
				ch := p.c.Channel(id)
				if err := ch.CloseWrite(); err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, ch); err != nil {
					t.Fatal(err)
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				want = wslock.OutcomePass
			}
			m := p.control(t, wslockremote.ControlExit)
			if m.Outcome != want {
				t.Fatal(m)
			}
			p.wait(t, 0)
			remoteEmpty(t, locks, s.Lane, s.Domain)
		})
	}
}

func TestRemoteWorkerTwoLanesOwnSeparateWorkspaces(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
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
		local := wstestutil.CanonicalTempDir(t)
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

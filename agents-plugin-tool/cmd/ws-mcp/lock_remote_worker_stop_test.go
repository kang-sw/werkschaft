package main

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remoteSnapshotRequest(t *testing.T, root, profile, lane string) map[string]wslock.Snapshot {
	t.Helper()
	p := startRemoteWorker(t, root, profile, false)
	p.send(t, wslockremote.Control{Type: wslockremote.ControlSnapshot, Lane: lane})
	m := p.control(t, wslockremote.ControlState)
	var lanes map[string]wslock.Snapshot
	if err := json.Unmarshal(m.Lanes, &lanes); err != nil {
		t.Fatal(err)
	}
	p.wait(t, 0)
	return lanes
}
func remoteIdentity(t *testing.T, root, lane, domain string) wslock.Identity {
	t.Helper()
	snapshots := remoteSnapshotRequest(t, root, filepath.Join(root, "absent"), lane)
	for _, a := range snapshots[lane].Attempts {
		if a.ID == domain {
			return a.Identity
		}
	}
	t.Fatal("missing identity", domain)
	return wslock.Identity{}
}
func remoteDomainEmpty(t *testing.T, identity wslock.Identity) {
	t.Helper()
	d, err := wslock.OpenDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	empty, err := d.Empty()
	if err != nil || !empty {
		t.Fatalf("domain empty=%v err=%v", empty, err)
	}
}

func TestRemoteWorkerCancelAndLoss(t *testing.T)        { remoteWorkerCancelAndLoss(t, false) }
func TestLockRemoteEphemeralCancelAndLoss(t *testing.T) { remoteWorkerCancelAndLoss(t, true) }
func remoteWorkerCancelAndLoss(t *testing.T, ephemeral bool) {
	for _, phase := range []string{"queued", "syncing", "running", "fetching", "disconnect", "keepalive"} {
		t.Run(phase, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks, profile, cache := filepath.Join(root, "locks"), filepath.Join(root, "absent"), filepath.Join(root, "cache")
			var holder *remoteWorkerProcess
			if phase == "queued" {
				holder = startRemoteWorker(t, locks, profile, false)
				remoteHold(t, holder, remoteStart(t, cache, "holder", "lane", "hold", 0))
			}
			p := startRemoteWorker(t, locks, profile, phase == "keepalive")
			s := remoteStart(t, cache, "target", "lane", "tree", 0)
			if ephemeral {
				s.SyncMode = "ephemeral"
			}
			never := filepath.Join(root, "payload-ran")
			s.Env["REMOTE_FIXTURE_FILE"] = never
			var identity wslock.Identity
			switch phase {
			case "queued":
				p.send(t, s)
				queued := p.state(t, "queued")
				if queued.Position != 1 {
					t.Fatal(queued)
				}
				var lanes map[string]wslock.Snapshot
				if err := json.Unmarshal(queued.Lanes, &lanes); err != nil {
					t.Fatal(err)
				}
				if len(lanes["lane"].Attempts) != 2 {
					t.Fatal("missing holder/waiter", lanes)
				}
				// A separate read-only worker sees holders and waiters, all-lane form.
				all := remoteSnapshotRequest(t, locks, profile, "")
				if len(all["lane"].Attempts) != 2 {
					t.Fatal(all)
				}
				identity = remoteIdentity(t, locks, "lane", s.Domain)
			case "syncing":
				p.send(t, s)
				p.state(t, "syncing")
				identity = remoteIdentity(t, locks, "lane", s.Domain)
			case "fetching":
				s.Argv[2] = "echo"
				s.StdinOpen = false
				p.send(t, s)
				state := p.state(t, "syncing")
				syncTestPut(t, state.WorkDir, "tree/input", "x")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				p.state(t, "fetching")
				identity = remoteIdentity(t, locks, "lane", s.Domain)
			default:
				remoteHold(t, p, s)
				identity = remoteIdentity(t, locks, "lane", s.Domain)
			}
			switch phase {
			case "disconnect":
				if err := p.stdin.Close(); err != nil {
					t.Fatal(err)
				}
			case "keepalive":
				p.stdin.drop.Store(true) // Drop all controller traffic, including automatic pings.
			default:
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				if phase == "running" || phase == "fetching" {
					if phase == "running" {
						p.state(t, "fetching")
					}
					remoteDomainEmpty(t, identity)
					p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				}
				exit := p.control(t, wslockremote.ControlExit)
				want := wslock.OutcomeCancelled
				if phase == "running" {
					want = wslock.OutcomeStopped
				}
				if phase == "fetching" {
					want = wslock.OutcomePass
				}
				if exit.Outcome != want {
					t.Fatal(exit)
				}
			}
			p.wait(t, 0)
			if ephemeral {
				if _, err := os.Stat(filepath.Join(cache, "Projects", "project", ".ws-ephemeral")); !os.IsNotExist(err) {
					t.Fatal("ephemeral remains", err)
				}
			}
			remoteEmpty(t, locks, "lane", s.Domain)
			remoteDomainEmpty(t, identity)
			if phase == "queued" || phase == "syncing" {
				if _, err := os.Stat(never); !os.IsNotExist(err) {
					t.Fatal("gated payload ran", err)
				}
			}
			// Prove the next worker can acquire while still keeping its payload gated.
			next := startRemoteWorker(t, locks, profile, false)
			nextStart := remoteStart(t, cache, "next", "lane", "hold", 0)
			if holder != nil {
				holder.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				holder.state(t, "fetching")
				holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				holder.control(t, wslockremote.ControlExit)
				holder.wait(t, 0)
			}
			next.send(t, nextStart)
			next.state(t, "syncing")
			next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			next.control(t, wslockremote.ControlExit)
			next.wait(t, 0)
		})
	}
}

func TestRemoteWorkerFenceLiveAttempt(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "absent")
	holder := startRemoteWorker(t, locks, profile, false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "tree", 0)
	remoteHold(t, holder, s)
	identity := remoteIdentity(t, locks, "lane", s.Domain)
	fencer := startRemoteWorker(t, locks, profile, false)
	fencer.send(t, wslockremote.Control{Type: wslockremote.ControlFence, Lane: "lane", Attempt: s.Domain})
	fencer.control(t, wslockremote.ControlFenced)
	fencer.wait(t, 0)
	remoteDomainEmpty(t, identity)
	// The original controller still owns its lease and must complete its normal
	// post-payload fetch handshake before releasing it.
	holder.state(t, "fetching")
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	holder.control(t, wslockremote.ControlExit)
	holder.wait(t, 0)
	remoteEmpty(t, locks, "lane", s.Domain)
}

func remoteRejectedOpen(t *testing.T, p *remoteWorkerProcess, kind string) {
	t.Helper()
	id := p.c.NextChannel()
	p.send(t, wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: kind, Path: "tree"})
	done := make(chan error, 1)
	go func() { var b [1]byte; _, err := p.c.Channel(id).Read(b[:]); done <- err }()
	if err := spikeResult(t, "open reset", done); err == nil || err == io.EOF {
		t.Fatal("open not reset", err)
	}
}

type remoteRunWhileOpen struct{ remoteProcessOpener }

func (o remoteRunWhileOpen) Open(ctx context.Context, kind string, argv []string, path string) (*wslockremote.Channel, error) {
	ch, err := o.remoteProcessOpener.Open(ctx, kind, argv, path)
	if err == nil {
		o.p.send(o.t, wslockremote.Control{Type: wslockremote.ControlRun})
	}
	return ch, err
}

func TestRemoteWorkerTransferWindows(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	remoteRejectedOpen(t, p, "tar_push") // Before start.
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.StdinOpen = true
	p.send(t, s)
	p.state(t, "syncing")
	remoteRejectedOpen(t, p, "tar_pull")
	local := wstestutil.CanonicalTempDir(t)
	syncTestPut(t, local, "tree/input", "must finish before payload starts")
	op := remoteRunWhileOpen{remoteProcessOpener{t, p}}
	if err := wslockremote.PushSync(p.ctx, op, wslockremote.SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar"}); err != nil {
		t.Fatal(err)
	}
	p.state(t, "running")
	remoteRejectedOpen(t, p, "tar_push")
	remoteRejectedOpen(t, p, "tar_pull")
	if err := p.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	p.state(t, "fetching")
	remoteRejectedOpen(t, p, "tar_push")
	if err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, wstestutil.CanonicalTempDir(t), []string{"tree/result"}); err != nil {
		t.Fatal(err)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}

func TestRemoteWorkerSnapshotAbsentDoesNotCreateLane(t *testing.T) {
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "absent")
	snapshots := remoteSnapshotRequest(t, root, filepath.Join(root, "absent-profile"), "lane")
	if len(snapshots["lane"].Attempts) != 0 {
		t.Fatal(snapshots)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("snapshot created root", err)
	}
}

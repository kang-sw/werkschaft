package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func postFetchConnections(t *testing.T) (context.Context, context.CancelFunc, *wslockremote.Conn, *wslockremote.Conn) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	worker, client := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{}), wslockremote.NewConn(b, b, nonce, wslockremote.ConnOptions{})
	t.Cleanup(func() { cancel(); _ = worker.Close(); _ = client.Close() })
	for _, c := range []*wslockremote.Conn{worker, client} {
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, cancel, worker, client
}

func TestPostFetchTypedMissingServeOpenReturnsNil(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	ctx, _, worker, client := postFetchConnections(t)
	req := wslockremote.Control{Type: wslockremote.ControlOpen, Kind: "tar_pull", Path: "missing", Channel: wslockremote.FirstDynamicChannel}
	done := make(chan error, 1)
	go func() { done <- (wslockremote.Workspace{Root: root}).ServeOpen(ctx, worker.Channel(req.Channel), req) }()
	opened := holdControl(t, client, wslockremote.ControlOpened)
	if opened.Error != "missing" || opened.Channel != req.Channel {
		t.Fatalf("not a typed missing response: %+v", opened)
	}
	if err := spikeResult(t, "missing ServeOpen joined", done); err != nil {
		t.Fatalf("typed missing ServeOpen returned %v", err)
	}
	// TestPostFetchControllerSyncRunFetch/typed_missing_forged_finish proves
	// this nil result cannot grant cleanup, even with a forged successful ack.
}

func TestPostFetchTransferJoinBeforeEligibility(t *testing.T) {
	ctx, cancel, worker, client := postFetchConnections(t)
	r := newRemoteRun(ctx, worker, wslockremote.Control{Fetch: []string{"artifact"}}, "", cancel, "")
	t.Cleanup(r.close)
	// Model a transfer already admitted by route. Its causal release is under
	// fixture control, so Finish can be observed while the transfer is live.
	r.active.Add(1)
	var release sync.Once
	unblock := func() { release.Do(r.active.Done) }
	t.Cleanup(unblock)
	done := make(chan error, 1)
	joinedWindow := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		cancel()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "fetch window goroutine joined", joinedWindow)
	})
	go func() {
		defer close(joinedWindow)
		done <- r.window(ctx, "fetching", 0, wslock.OutcomePass, r.finish)
	}()
	if state := holdControl(t, client, wslockremote.ControlState); state.State != "fetching" {
		t.Fatal(state)
	}
	if err := client.SendControl(wslockremote.Control{Type: wslockremote.ControlFinish, FetchSucceeded: true}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "router sealed the fetching window", func() (bool, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.phase == "fetching-draining", r.phase
	})
	r.mu.Lock()
	joined, acknowledged := r.postFetch.joined, r.postFetch.acknowledged
	r.mu.Unlock()
	if joined || !acknowledged {
		t.Fatalf("before transfer release: joined=%v ack=%v", joined, acknowledged)
	}
	if err := r.postFetchPreserveReason(nil, nil); err == nil || !strings.Contains(err.Error(), "not finished and joined") {
		t.Fatalf("early eligibility=%v", err)
	}
	unblock()
	if err := spikeResult(t, "fetch window joined", done); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	joined = r.postFetch.joined
	r.mu.Unlock()
	if !joined {
		t.Fatal("finished window did not join transfer")
	}
}

func TestPostFetchWorkerNoRetrievalAndCancellation(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(map[bool]string{false: "forged_finish_without_tar_pull", true: "cancel_after_successful_fetch"}[canceled], func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
			s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
			s.DiskGuard = &wslockremote.DiskGuard{PostFetchCleanup: true}
			s.Fetch, s.StdinOpen = []string{"tree/result"}, false
			p.send(t, s)
			work := p.state(t, "syncing").WorkDir
			controllerPut(t, filepath.Join(work, "tree", "input"), "synced")
			p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
			fetching := p.state(t, "fetching")
			if fetching.Outcome != wslock.OutcomePass {
				t.Fatal(fetching)
			}
			if canceled {
				if err := wslockremote.FetchPaths(p.ctx, remoteProcessOpener{t, p}, wstestutil.CanonicalTempDir(t), s.Fetch); err != nil {
					t.Fatal(err)
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			}
			p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish, FetchSucceeded: true})
			exit := p.control(t, wslockremote.ControlExit)
			if exit.Code != float64(0) || exit.Outcome != wslock.OutcomePass {
				t.Fatal(exit)
			}
			p.wait(t, 0)
			pruneExists(t, work, true)
			want := "tar_pull"
			if canceled {
				want = "cancelled"
			}
			if diagnostic := p.stderr.String(); !strings.Contains(diagnostic, "post-fetch cleanup preserved workspace") || !strings.Contains(diagnostic, want) {
				t.Fatalf("diagnostic=%s", diagnostic)
			}
		})
	}
}

func TestPostFetchLiveHoldAndQueuedSiblingAcrossFallback(t *testing.T) {
	for _, scenario := range []string{"active_hold", "active_sibling", "queued_sibling", "fallback_sibling"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPostFetchFixture(t)
			profile := filepath.Join(f.s.RemoteRoot, "lanes.json")
			controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":1},"lane":{"max_concurrent":1}}}`)
			if scenario == "fallback_sibling" {
				controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":1}}}`)
			}
			holder := startRemoteWorker(t, f.locks, profile, false)
			h := f.s
			h.Domain = uuid.NewString()
			if scenario != "active_sibling" {
				h.Mode, h.Argv = wslockremote.ModeHold, nil
			}
			h.Features = []string{wslockremote.FeatureLaneFallback}
			if scenario == "queued_sibling" || scenario == "fallback_sibling" {
				h.WorktreeKey = "other"
			}
			holder.send(t, h)
			var held wslockremote.Control
			if scenario == "active_sibling" {
				state := holder.state(t, "syncing")
				controllerPut(t, filepath.Join(state.WorkDir, "tree", "input"), "sibling input")
				holder.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				held = holder.state(t, "running")
			} else {
				held = holder.state(t, "held")
			}
			if scenario == "fallback_sibling" && (held.Lane != "default" || !held.LaneFallback) {
				t.Fatal(held)
			}
			var waiter *remoteWorkerProcess
			if scenario == "queued_sibling" || scenario == "fallback_sibling" {
				waiter = startRemoteWorker(t, f.locks, profile, false)
				w := f.s
				w.Domain, w.Features = uuid.NewString(), h.Features
				waiter.send(t, w)
				// Lane resolution can emit an initial state before publication.
				queued := waiter.state(t, "queued")
				for queued.Position == 0 {
					queued = waiter.state(t, "queued")
				}
				if scenario == "fallback_sibling" && (queued.Lane != "default" || !queued.LaneFallback) {
					t.Fatal(queued)
				}
			}
			live, err := remotePostFetchLive(context.Background(), f.locks)
			id := remoteWorkspaceID(f.s.Project, f.s.WorktreeKey+"__"+f.s.Lane)
			if err != nil || !live[id] {
				t.Fatalf("live=%v err=%v missing=%s", live, err, id)
			}
			err = cleanupRemotePostFetch(context.Background(), f.s, f.locks, f.claim, f.w, remotePostFetchDeps{})
			if err == nil || !strings.Contains(err.Error(), "sibling") {
				t.Fatalf("cleanup=%v", err)
			}
			pruneExists(t, f.work, true)
			if waiter != nil {
				waiter.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				waiter.control(t, wslockremote.ControlExit)
				waiter.wait(t, 0)
			}
			if scenario == "active_sibling" {
				if err := holder.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
					t.Fatal(err)
				}
				holder.state(t, "fetching")
			}
			holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			holder.control(t, wslockremote.ControlExit)
			holder.wait(t, 0)
		})
	}
}

func TestPostFetchEphemeralLifecycleParity(t *testing.T) {
	for _, scenario := range []string{"explicit", "promoted"} {
		for _, enabled := range []bool{false, true} {
			t.Run(scenario+map[bool]string{false: "/omitted", true: "/opt_in"}[enabled], func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
				s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
				s.Fetch, s.StdinOpen = []string{"tree/result"}, false
				if enabled {
					s.DiskGuard = &wslockremote.DiskGuard{PostFetchCleanup: true}
				}
				shared := filepath.Join(s.RemoteRoot, "Projects", s.Project, "key__lane")
				controllerPut(t, filepath.Join(shared, "keep"), "incremental owner")
				if scenario == "explicit" {
					s.SyncMode = wslockremote.SyncModeEphemeral
				} else {
					if _, err := remoteWorkspaceSidecar(s); err != nil {
						t.Fatal(err)
					}
					claim, _ := remoteClaimPaths(s)
					claimTestLock(t, claim)
				}
				p.send(t, s)
				state, notices := claimTestSyncing(t, p)
				if !strings.Contains(state.WorkDir, ".ws-ephemeral") {
					t.Fatal(state)
				}
				if scenario == "promoted" && !strings.Contains(strings.Join(notices, "\n"), remotePromotedConcurrent) {
					t.Fatal(notices)
				}
				controllerPut(t, filepath.Join(state.WorkDir, "tree", "input"), "synced")
				p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
				p.state(t, "fetching")
				// Bare Finish with no retrieval retains the existing ephemeral
				// contract, independently of incremental post-fetch permission.
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
				if exit := p.control(t, wslockremote.ControlExit); exit.Outcome != wslock.OutcomePass {
					t.Fatal(exit)
				}
				p.wait(t, 0)
				pruneExists(t, state.WorkDir, false)
				body, err := os.ReadFile(filepath.Join(shared, "keep"))
				if err != nil || string(body) != "incremental owner" {
					t.Fatalf("shared=%q %v", body, err)
				}
				if strings.Contains(p.stderr.String(), "post-fetch cleanup preserved") {
					t.Fatal(p.stderr.String())
				}
			})
		}
	}
}

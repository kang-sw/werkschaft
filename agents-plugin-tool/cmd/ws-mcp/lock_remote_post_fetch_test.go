package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPostFetchSuccessfulRetrievalEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		paths  []string
		status wslock.FetchStatus
		want   bool
	}{
		{"ok", []string{"a", "b"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"b", "a"}}, true},
		{"normalized", []string{"a/./b"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a/b"}}, true},
		{"duplicate", []string{"a", "a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a", "a"}}, true},
		{"duplicate_missing", []string{"a", "a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a", "b"}}, false},
		{"absent", nil, wslock.FetchStatus{State: wslock.FetchOK}, false},
		{"partial", []string{"a"}, wslock.FetchStatus{State: wslock.FetchPartial, Fetched: []string{"a"}}, false},
		{"failed", []string{"a"}, wslock.FetchStatus{State: wslock.FetchFailed, Fetched: []string{"a"}}, false},
		{"skipped", []string{"a"}, wslock.FetchStatus{State: wslock.FetchSkipped, Fetched: []string{"a"}}, false},
		{"error", []string{"a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a"}, Error: "failed close"}, false},
		{"missing", []string{"a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a"}, Missing: []string{"b"}}, false},
		{"unsafe", []string{"../a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"../a"}}, false},
		{"extra", []string{"a"}, wslock.FetchStatus{State: wslock.FetchOK, Fetched: []string{"a", "b"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := remoteFetchSucceeded(tc.paths, tc.status); got != tc.want {
				t.Fatalf("success=%v want=%v", got, tc.want)
			}
		})
	}
}

type postFetchFixture struct {
	s                 wslockremote.Control
	work, locks, gate string
	claim             *remoteWorkspaceClaim
	w                 remotePostFetchWorkspace
}

func newPostFetchFixture(t *testing.T) *postFetchFixture {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	f := &postFetchFixture{s: remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0), locks: filepath.Join(root, "locks")}
	f.s.DiskGuard = &wslockremote.DiskGuard{PostFetchCleanup: true}
	_, work, err := remoteLayout(f.s)
	if err != nil {
		t.Fatal(err)
	}
	f.work = work
	gate, err := remoteWorkspaceAdmission(f.s)
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.Close(); err != nil {
		t.Fatal(err)
	}
	f.gate = filepath.Join(f.s.RemoteRoot, ".ws-prune-admission.lock")
	var notice string
	f.claim, notice = acquireRemoteWorkspaceClaim(f.s, false)
	if f.claim == nil || notice != "" {
		t.Fatalf("claim=%v notice=%s", f.claim, notice)
	}
	t.Cleanup(f.claim.release)
	f.w, err = captureRemotePostFetchWorkspace(f.s, f.work, f.claim)
	if err != nil {
		t.Fatal(err)
	}
	controllerPut(t, filepath.Join(f.work, "artifact"), "retrieved generation")
	return f
}

func postFetchLockState(t *testing.T, path string, busy bool) {
	t.Helper()
	f, err := remoteClaimLock(path, false)
	if f != nil {
		_ = f.Close()
	}
	if busy && !errors.Is(err, errRemoteClaimBusy) || !busy && err != nil {
		t.Fatalf("lock %s busy=%v: %v", path, busy, err)
	}
}

func TestPostFetchCleanupAdmissionAndQuarantine(t *testing.T) {
	f := newPostFetchFixture(t)
	claim, payload := remoteClaimPaths(f.s)
	f.claim.releaseProbe() // Like a finished payload, cleanup must retake this.
	checks, removes := 0, 0
	err := cleanupRemotePostFetch(context.Background(), f.s, f.locks, f.claim, f.w, remotePostFetchDeps{
		Snapshot: func() (map[string]bool, error) {
			for _, p := range []string{f.gate, claim, payload} {
				postFetchLockState(t, p, true)
			}
			return map[string]bool{"unrelated/work__lane": true}, nil
		},
		Check: func() error { checks++; pruneExists(t, f.work, true); return nil },
		Remove: func(path string) error {
			removes++
			if filepath.Dir(path) != filepath.Join(filepath.Dir(f.work), ".ws-prune-trash") {
				t.Fatalf("remove escaped quarantine: %s", path)
			}
			pruneExists(t, f.work, false)
			postFetchLockState(t, f.gate, false)
			postFetchLockState(t, claim, true)
			postFetchLockState(t, payload, true)
			// A publisher may reuse the old name after admission is released.
			controllerPut(t, filepath.Join(f.work, "replacement"), "keep new workspace")
			return os.RemoveAll(path)
		},
	})
	if err != nil || checks != 1 || removes != 1 {
		t.Fatalf("cleanup=%v checks=%d removes=%d", err, checks, removes)
	}
	pruneExists(t, filepath.Join(f.work, "replacement"), true)
	pruneExists(t, filepath.Join(f.work, "artifact"), false)
	for _, p := range []string{claim, payload, f.gate, filepath.Join(f.s.RemoteRoot, "Common", f.s.Project)} {
		pruneExists(t, p, true)
	}
	for p, id := range map[string]remotePruneFileID{claim: f.w.claim, payload: f.w.payload} {
		got, err := remotePostFetchRegularIdentity(p)
		if err != nil || got != id {
			t.Fatalf("control lock replaced: %s %v", p, err)
		}
	}
}

func TestPostFetchCleanupPreservesUnsafeOrBusyWorkspace(t *testing.T) {
	for _, scenario := range []string{"omitted", "false", "hold", "ephemeral", "no_claim", "payload_busy", "admission_busy", "snapshot_error", "live", "case_fold", "cancel_at_check", "check_error", "workspace_swap", "ancestor_swap", "claim_swap", "payload_swap", "gate_swap", "workspace_link", "trash_link"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPostFetchFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			claimPath, payloadPath := remoteClaimPaths(f.s)
			deps := remotePostFetchDeps{Snapshot: func() (map[string]bool, error) { return nil, nil }, Remove: func(string) error { t.Fatal("unsafe remove"); return nil }}
			want := ""
			swap := func(path string, directory bool) {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if directory {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					controllerPut(t, path, "replacement")
				}
			}
			switch scenario {
			case "omitted":
				f.s.DiskGuard = nil
				want = "eligible"
			case "false":
				f.s.DiskGuard.PostFetchCleanup = false
				want = "eligible"
			case "hold":
				f.s.Mode = wslockremote.ModeHold
				want = "eligible"
			case "ephemeral":
				f.s.SyncMode = wslockremote.SyncModeEphemeral
				want = "eligible"
			case "no_claim":
				f.claim.release()
				want = "claim"
			case "payload_busy":
				f.claim.releaseProbe()
				claimTestLock(t, payloadPath)
				want = "busy"
			case "admission_busy":
				claimTestLock(t, f.gate)
				want = "admission"
			case "snapshot_error":
				deps.Snapshot = func() (map[string]bool, error) { return nil, errors.New("snapshot unavailable") }
				want = "snapshot unavailable"
			case "live", "case_fold":
				id := remoteWorkspaceID(f.s.Project, f.s.WorktreeKey+"__"+f.s.Lane)
				if scenario == "case_fold" {
					id = strings.ToUpper(id)
				}
				deps.Snapshot = func() (map[string]bool, error) { return map[string]bool{id: true}, nil }
				want = "sibling"
			case "cancel_at_check":
				deps.Check = func() error { cancel(); return nil }
				want = "canceled"
			case "check_error":
				deps.Check = func() error { return errors.New("late worker evidence") }
				want = "late worker evidence"
			case "workspace_swap":
				deps.Snapshot = func() (map[string]bool, error) { swap(f.work, true); return nil, nil }
				want = "identity"
			case "ancestor_swap":
				// A mismatched captured ancestor identity must fail cleanup without
				// renaming live claimed lock-file ancestors (blocked on Windows).
				parent := filepath.Dir(f.work)
				prev, ok := f.w.ancestry[parent]
				if !ok {
					t.Fatalf("missing captured ancestor identity for %q", parent)
				}
				other := filepath.Join(filepath.Dir(f.s.RemoteRoot), "other-ancestor")
				if err := os.Mkdir(other, 0700); err != nil {
					t.Fatal(err)
				}
				_, id, err := remotePruneLstatIdentity(other)
				if err != nil {
					t.Fatal(err)
				}
				if id == prev {
					t.Fatalf("other ancestor %q reused identity of %q", other, parent)
				}
				f.w.ancestry[parent] = id
				want = "ancestor identity"
			case "claim_swap", "payload_swap", "gate_swap":
				path := map[string]string{"claim_swap": claimPath, "payload_swap": payloadPath, "gate_swap": f.gate}[scenario]
				deps.Snapshot = func() (map[string]bool, error) { swap(path, false); return nil, nil }
				want = "lock identity"
			case "workspace_link", "trash_link":
				outside := wstestutil.CanonicalTempDir(t)
				controllerPut(t, filepath.Join(outside, "keep"), "outside")
				path := filepath.Join(filepath.Dir(f.work), ".ws-prune-trash")
				if scenario == "workspace_link" {
					path = f.work
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
				}
				mustSymlink(t, outside, path)
				t.Cleanup(func() { _ = os.Remove(path) })
				want = "unsafe"
			}
			err := cleanupRemotePostFetch(ctx, f.s, f.locks, f.claim, f.w, deps)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("cleanup=%v want %q", err, want)
			}
			pruneExists(t, f.work, true)
		})
	}
}

func TestPostFetchCleanupRemovalFailureReportsQuarantine(t *testing.T) {
	f := newPostFetchFixture(t)
	want := errors.New("remove denied")
	var quarantined string
	err := cleanupRemotePostFetch(context.Background(), f.s, f.locks, f.claim, f.w, remotePostFetchDeps{
		Snapshot: func() (map[string]bool, error) { return nil, nil },
		Remove:   func(path string) error { quarantined = path; return want },
	})
	if !errors.Is(err, want) || !strings.Contains(err.Error(), strconv.Quote(quarantined)) || !strings.Contains(err.Error(), "quarantined") {
		t.Fatalf("cleanup=%v", err)
	}
	pruneExists(t, f.work, false)
	pruneExists(t, filepath.Join(quarantined, "artifact"), true)
}

func TestPostFetchLiveRefusesUnsafeSnapshot(t *testing.T) {
	for _, scenario := range []string{"root_link", "lane_link", "unknown_record"} {
		t.Run(scenario, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks := filepath.Join(root, "locks")
			if err := os.Mkdir(locks, 0700); err != nil {
				t.Fatal(err)
			}
			if scenario == "unknown_record" {
				dir := filepath.Join(locks, "lane")
				l, err := wslock.New(dir, wslock.Options{})
				if err != nil {
					t.Fatal(err)
				}
				snap, err := l.Snapshot(context.Background())
				closeErr := l.Close()
				if err != nil || closeErr != nil {
					t.Fatalf("snapshot=%v close=%v", err, closeErr)
				}
				name := "v1_" + snap.Boot + "_00000000000000000001_" + "00000000-0000-4000-8000-000000000001" + "_00000000000000000001_waiting"
				controllerPut(t, filepath.Join(dir, name), `{"version":1}`)
			} else {
				outside := wstestutil.CanonicalTempDir(t)
				if scenario == "root_link" {
					alias := filepath.Join(root, "alias")
					mustSymlink(t, locks, alias)
					locks = alias
				} else {
					mustSymlink(t, outside, filepath.Join(locks, "lane"))
				}
			}
			live, err := remotePostFetchLive(context.Background(), locks)
			if err == nil || len(live) != 0 {
				t.Fatalf("unsafe snapshot=%v err=%v", live, err)
			}
		})
	}
}

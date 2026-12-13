package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestPruneWatermarkLRUAndLive(t *testing.T) {
	for _, unsatisfied := range []bool{false, true} {
		t.Run(map[bool]string{false: "stops_at_threshold", true: "protects_live"}[unsatisfied], func(t *testing.T) {
			o := pruneFixture(t)
			o.MinFreeBytes = 15
			if unsatisfied {
				o.MinFreeBytes = 100
			}
			old := pruneDir(t, o, "Projects/p/old__lane", 5*time.Hour, 10)
			newer := pruneDir(t, o, "Projects/p/new__lane", 3*time.Hour, 10)
			live := pruneDir(t, o, "Projects/p/live__lane", 200*time.Hour, 100)
			o.Snapshot = func() (map[string]bool, error) { return map[string]bool{"p/live__lane": true}, nil }
			calls := 0
			o.FreeBytes = func(root string) (int64, error) {
				if root != o.Root {
					t.Fatal(root)
				}
				calls++
				if calls == 1 {
					return 5, nil
				}
				return 15, nil
			}
			err := remotePrune(o)
			if (err != nil) != unsatisfied || unsatisfied && !strings.Contains(err.Error(), "below prune_min_free_bytes") {
				t.Fatal(err)
			}
			if calls != 2 {
				t.Fatalf("free-space calls=%d, want snapshot and verification only", calls)
			}
			pruneExists(t, old, false)
			pruneExists(t, newer, !unsatisfied)
			pruneExists(t, live, true)
		})
	}
}

func TestPruneWatermarkGoCacheFirst(t *testing.T) {
	o := pruneFixture(t)
	o.MinFreeBytes, o.GocacheMaxBytes = 10, 1
	file := goCacheFile(t, o, "00/a", 10*time.Hour, 10)
	keep := pruneDir(t, o, "Projects/p/key__lane", time.Hour, 10)
	calls := 0
	o.FreeBytes = func(string) (int64, error) {
		calls++
		pruneExists(t, file, false)
		return 10, nil
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	pruneExists(t, keep, true)
}

func TestPruneWatermarkJoinedErrorsKeepWorkspacePass(t *testing.T) {
	o := pruneFixture(t)
	o.MinFreeBytes = 10
	// A regular file is an unsafe Go cache root on every platform.
	if err := os.WriteFile(remoteGoCacheDir(o.Root), nil, 0600); err != nil {
		t.Fatal(err)
	}
	gone := pruneDir(t, o, "Projects/p/expired__lane", 200*time.Hour, 10)
	keep := pruneDir(t, o, "Projects/p/keep__lane", time.Hour, 10)
	want := errors.New("fixture free-space failure")
	calls := 0
	o.FreeBytes = func(string) (int64, error) { calls++; return 0, want }
	err := remotePrune(o)
	if !errors.Is(err, want) || !strings.HasPrefix(err.Error(), "unsafe go cache directory:") || !strings.Contains(err.Error(), "\nprune watermark skipped: free-space query failed:") {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	pruneExists(t, gone, false)
	pruneExists(t, keep, true)
}

func TestPruneWatermarkReclaimableDebris(t *testing.T) {
	for _, stageFirst := range []bool{false, true} {
		for _, deficit := range []int64{0, 1} {
			name := "workspace_first"
			if stageFirst {
				name = "staging_first"
			}
			if deficit > 0 {
				name += "_one_byte_short"
			}
			t.Run(name, func(t *testing.T) {
				o := pruneFixture(t)
				// 7 trash + 11 persistent staging + 13 ephemeral + 17 ephemeral
				// staging = 48 reclaimable bytes, plus 2 available. Matching ids
				// must not charge the ephemeral's staging to the persistent workspace.
				o.MinFreeBytes, o.MaxBytes = 50+deficit, 19
				keep := pruneDir(t, o, "Projects/p/key__lane", time.Hour, 19)
				stage := pruneDir(t, o, "Projects/p/key__lane/.ws-staging/persistent", 30*time.Hour, 11)
				ephemeral := pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__123", 25*time.Hour, 13)
				age := 24*time.Hour + time.Minute
				if stageFirst {
					age = 30 * time.Hour
				}
				pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__123/.ws-staging/e", age, 17)
				at := o.Now().Add(-25 * time.Hour)
				if err := os.Chtimes(ephemeral, at, at); err != nil {
					t.Fatal(err)
				}
				trash := pruneDir(t, o, "Projects/p/.ws-prune-trash/leftover", time.Hour, 7)
				calls := 0
				o.FreeBytes = func(string) (int64, error) {
					calls++
					if calls == 1 {
						return 2, nil
					}
					return 100, nil
				}
				if err := remotePrune(o); err != nil {
					t.Fatal(err)
				}
				pruneExists(t, keep, deficit == 0)
				for _, path := range []string{stage, ephemeral, trash} {
					pruneExists(t, path, false)
				}
			})
		}
	}
}

func TestPruneWatermarkPostDeletionNotice(t *testing.T) {
	for _, mode := range []string{"nothing_to_remove", "deficit_after_delete", "query_error_after_delete"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.MinFreeBytes = 100
			var gone string
			if mode != "nothing_to_remove" {
				gone = pruneDir(t, o, "Projects/p/old__lane", time.Hour, 10)
			}
			calls, removed := 0, false
			o.Remove = func(path string) error { removed = true; return os.RemoveAll(path) }
			o.FreeBytes = func(string) (int64, error) {
				calls++
				if calls > 1 {
					if !removed {
						t.Fatal("verification preceded deletion")
					}
					gate := flock.New(filepath.Join(o.Root, ".ws-prune-admission.lock"))
					ok, err := gate.TryRLock()
					_ = gate.Close()
					if !ok || err != nil {
						t.Fatal("verification held admission", err)
					}
					if mode == "query_error_after_delete" {
						return 0, os.ErrPermission
					}
				}
				return 1, nil
			}
			raw, err := json.Marshal(remotePrunePayload{Root: o.Root, LockRoot: o.LockRoot, MinFreeBytes: o.MinFreeBytes})
			if err != nil {
				t.Fatal(err)
			}
			if code := lockRemotePruneWith([]string{string(raw)}, func(got remotePruneOptions) error {
				if got.MinFreeBytes != o.MinFreeBytes {
					t.Fatal(got.MinFreeBytes)
				}
				return remotePrune(o)
			}); code != 0 {
				t.Fatal(code)
			}
			want := "below prune_min_free_bytes"
			if mode == "query_error_after_delete" {
				want = "post-pruning free-space query failed"
			}
			notice, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
			if err != nil || !strings.Contains(string(notice), want) {
				t.Fatal(string(notice), err)
			}
			wantCalls := 2
			if mode == "nothing_to_remove" {
				wantCalls = 1
			} else {
				pruneExists(t, gone, false)
			}
			if calls != wantCalls {
				t.Fatal(calls, wantCalls)
			}
		})
	}
}

func TestPruneWatermarkSaturatedAvailable(t *testing.T) {
	o := pruneFixture(t)
	o.MinFreeBytes = math.MaxInt64
	pruneDir(t, o, "Projects/p/.ws-prune-trash/leftover", time.Hour, 1)
	keep := pruneDir(t, o, "Projects/p/keep__lane", time.Hour, 1)
	o.FreeBytes = func(string) (int64, error) { return math.MaxInt64, nil }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, keep, true)
}

func TestPruneWatermarkPayloadCompatibility(t *testing.T) {
	for _, limit := range []int64{0, 123} {
		o := pruneFixture(t)
		var diagnostic bytes.Buffer
		called := false
		startRemotePruneWith(wslockremote.Control{RemoteRoot: o.Root, PruneMinFreeBytes: limit}, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
			lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
				called = true
				if got.MinFreeBytes != limit {
					t.Fatal(got.MinFreeBytes)
				}
				return nil
			})
			return nil
		})
		if !called || diagnostic.Len() != 0 {
			t.Fatal(called, diagnostic.String())
		}
	}
	o := pruneFixture(t)
	raw, err := json.Marshal(struct{ Root, LockRoot string }{o.Root, o.LockRoot})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	lockRemotePruneWith([]string{string(raw)}, func(got remotePruneOptions) error {
		called = true
		if got.MinFreeBytes != 0 {
			t.Fatal(got.MinFreeBytes)
		}
		return nil
	})
	if !called {
		t.Fatal("legacy payload not decoded")
	}
}

func TestPruneWatermarkStartStorageForwarding(t *testing.T) {
	f := newControllerFixture(t)
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold, wslockremote.ModeProbe} {
		t.Run(mode, func(t *testing.T) {
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, PruneMinFreeBytes: 123, WarnFreeBytes: 456, PruneCacheSubpaths: []string{"target", ".cache"}, PruneCacheMaxBytes: 789}})
			opts := f.opts
			opts.Remote.Hold = mode == wslockremote.ModeHold
			opts.Remote.Probe = mode == wslockremote.ModeProbe
			_, s, err := prepareLockRemote(&opts)
			if err != nil || s.PruneMinFreeBytes != 123 || s.WarnFreeBytes != 456 || s.PruneCacheMaxBytes != 789 || !reflect.DeepEqual(s.PruneCacheSubpaths, []string{"target", ".cache"}) {
				t.Fatalf("%+v: %v", s, err)
			}
		})
	}
}

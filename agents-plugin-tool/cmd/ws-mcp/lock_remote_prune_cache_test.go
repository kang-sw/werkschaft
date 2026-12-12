package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pruneCacheWorkspace(t *testing.T, o remotePruneOptions, rel string, age time.Duration, n int) string {
	t.Helper()
	for _, sub := range o.CacheSubpaths {
		pruneDir(t, o, rel+"/"+sub, age, n)
	}
	// Child creation changes the workspace mtime; set its fallback last-use last.
	return pruneDir(t, o, rel, age, 1)
}

func TestPruneCacheAggregateOrder(t *testing.T) {
	for _, cap := range []int64{30, 29} {
		t.Run(remoteHumanBytes(cap), func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"zcache", "acache"}, cap
			a := pruneCacheWorkspace(t, o, "Projects/p/a__lane", 4*time.Hour, 10)
			b := pruneCacheWorkspace(t, o, "Projects/p/b__lane", 4*time.Hour, 10)
			newest := pruneCacheWorkspace(t, o, "Projects/q/new__lane", time.Hour, 10)
			live := pruneCacheWorkspace(t, o, "Projects/p/live__lane", 200*time.Hour, 100)
			ephemeral := pruneCacheWorkspace(t, o, "Projects/p/.ws-ephemeral/e__lane__123", time.Hour, 100)
			staging := pruneCacheWorkspace(t, o, "Projects/p/a__lane/.ws-staging/nonce", time.Hour, 100)
			// Staging creation must not alter the intended last-use ordering.
			at := o.Now().Add(-4 * time.Hour)
			if err := os.Chtimes(a, at, at); err != nil {
				t.Fatal(err)
			}
			// This separate shared cache belongs exclusively to the Go cache pass.
			o.GocacheMaxBytes = -1
			shared := goCacheFile(t, o, "00/a", 10*time.Hour, 100)
			o.Snapshot = func() (map[string]bool, error) { return map[string]bool{"p/live__lane": true}, nil }
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			// Equal workspace timestamps order by configured index, then path.
			// A 30-byte cap trims the first three 10-byte entries; a 29-byte cap
			// trims the fourth entry too, pinning the <= stop condition.
			for _, path := range []string{
				filepath.Join(a, "zcache"), filepath.Join(b, "zcache"), filepath.Join(a, "acache"),
			} {
				pruneExists(t, path, false)
			}
			pruneExists(t, filepath.Join(b, "acache"), cap == 30)
			for _, path := range []string{a, b, newest, live, ephemeral, staging} {
				pruneExists(t, path, true)
			}
			for _, path := range []string{newest, live, ephemeral, staging} {
				for _, sub := range o.CacheSubpaths {
					pruneExists(t, filepath.Join(path, sub, "data"), true)
				}
			}
			pruneExists(t, shared, true)
		})
	}
}

func TestPruneCacheVanishedEntryDoesNotOvertrim(t *testing.T) {
	o := pruneFixture(t)
	o.CacheSubpaths, o.CacheMaxBytes = []string{"zcache", "acache"}, 30
	a := pruneCacheWorkspace(t, o, "Projects/p/a__lane", 4*time.Hour, 10)
	b := pruneCacheWorkspace(t, o, "Projects/p/b__lane", 4*time.Hour, 10)
	o.GocacheMaxBytes = -1
	o.Snapshot = func() (map[string]bool, error) { return nil, nil }
	o.BeforeAdmission = func() {
		vanished := filepath.Join(a, "zcache")
		if err := os.RemoveAll(vanished); err != nil {
			t.Fatal(err)
		}
		at := o.Now().Add(-4 * time.Hour)
		if err := os.Chtimes(a, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	// The vanished 10-byte entry is excluded from the in-admission total, so
	// the remaining 30 bytes meet the cap and b/zcache is retained.
	pruneExists(t, filepath.Join(a, "zcache"), false)
	pruneExists(t, filepath.Join(b, "zcache"), true)
	pruneExists(t, filepath.Join(a, "acache"), true)
	pruneExists(t, filepath.Join(b, "acache"), true)
}

func TestPruneCacheDisabled(t *testing.T) {
	for _, mode := range []string{"zero_cap", "empty_subpaths"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"cache"}, 1
			workspace := pruneCacheWorkspace(t, o, "Projects/p/key__lane", time.Hour, 10)
			if mode == "zero_cap" {
				o.CacheMaxBytes = 0
			} else {
				o.CacheSubpaths = nil
			}
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			pruneExists(t, filepath.Join(workspace, "cache", "data"), true)
		})
	}
}

func TestPruneCacheSkipsLinksAndFiles(t *testing.T) {
	for _, mode := range []string{"root_link", "intermediate_link", "regular_file", "missing", "internal_link"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"build/cache"}, 1
			workspace := pruneDir(t, o, "Projects/p/key__lane", time.Hour, 1)
			outside := wstestutil.CanonicalTempDir(t)
			target := filepath.Join(outside, "cache")
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(target, "keep")
			if err := os.WriteFile(data, []byte("outside"), 0600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "root_link":
				pruneDir(t, o, "Projects/p/key__lane/build", time.Hour, 0)
				mustSymlink(t, target, filepath.Join(workspace, "build", "cache"))
			case "intermediate_link":
				mustSymlink(t, outside, filepath.Join(workspace, "build"))
			case "regular_file":
				pruneDir(t, o, "Projects/p/key__lane/build", time.Hour, 0)
				if err := os.WriteFile(filepath.Join(workspace, "build", "cache"), []byte("file"), 0600); err != nil {
					t.Fatal(err)
				}
			case "internal_link":
				cache := pruneDir(t, o, "Projects/p/key__lane/build/cache", time.Hour, 10)
				mustSymlink(t, target, filepath.Join(cache, "link"))
			}
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			pruneExists(t, data, true)
			pruneExists(t, workspace, true)
			if mode != "missing" {
				pruneExists(t, filepath.Join(workspace, "build", "cache"), mode != "internal_link")
			}
		})
	}
}

func TestPruneCacheAccounting(t *testing.T) {
	for _, mode := range []string{"workspace_budget", "watermark", "ttl_first"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"cache"}, 1
			workspace := pruneCacheWorkspace(t, o, "Projects/p/key__lane", time.Hour, 10)
			switch mode {
			case "workspace_budget":
				o.MaxBytes = 1
			case "watermark":
				o.MinFreeBytes = 15
			case "ttl_first":
				// The expired cache must not force eviction of a young cache under cap.
				o.CacheMaxBytes = 10
				pruneCacheWorkspace(t, o, "Projects/p/expired__lane", 200*time.Hour, 100)
			}
			calls := 0
			o.FreeBytes = func(string) (int64, error) {
				calls++
				if calls == 1 {
					return 5, nil
				}
				return 15, nil
			}
			o.Remove = func(path string) error {
				gate := flock.New(filepath.Join(o.Root, ".ws-prune-admission.lock"))
				ok, err := gate.TryRLock()
				_ = gate.Close()
				if err != nil || !ok {
					t.Fatal("recursive removal held admission", err)
				}
				return os.RemoveAll(path)
			}
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			pruneExists(t, workspace, true)
			pruneExists(t, filepath.Join(workspace, "data"), true)
			pruneExists(t, filepath.Join(workspace, "cache"), mode == "ttl_first")
			if mode == "watermark" && calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

func TestPruneCachePreservesTTL(t *testing.T) {
	for _, marker := range []bool{false, true} {
		t.Run(map[bool]string{false: "fallback", true: "marker"}[marker], func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"cache"}, 1
			workspace := pruneCacheWorkspace(t, o, "Projects/p/key__lane", 10*time.Hour, 10)
			markerPath := filepath.Join(o.Root, "Projects", "p", ".ws-prune", "key__lane")
			if marker {
				if err := remoteWorkspaceTouch(wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}, o.Now().Add(-20*time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(workspace)
			if err != nil {
				t.Fatal(err)
			}
			var markerBefore os.FileInfo
			if marker {
				markerBefore, err = os.Stat(markerPath)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(workspace)
			if err != nil || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("workspace TTL changed", after, err)
			}
			if marker {
				markerAfter, err := os.Stat(markerPath)
				if err != nil || !os.SameFile(markerBefore, markerAfter) || !markerBefore.ModTime().Equal(markerAfter.ModTime()) || markerAfter.Size() != 0 {
					t.Fatal("marker changed", err)
				}
			} else {
				pruneExists(t, markerPath, false)
			}
		})
	}
}

func TestPruneCacheRestore(t *testing.T) {
	for _, mode := range []string{"cache_only", "workspace_also", "original_exists", "snapshot_error"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"cache"}, 1
			workspace := pruneCacheWorkspace(t, o, "Projects/p/key__lane", time.Hour, 10)
			if mode == "workspace_also" {
				o.MaxBytes = 1
				pruneDir(t, o, "Projects/p/key__lane", time.Hour, 5)
			}
			cache := filepath.Join(workspace, "cache")
			o.AfterRename = func() {
				pruneExists(t, cache, false)
				if mode == "workspace_also" {
					pruneExists(t, workspace, false)
				}
				if mode == "original_exists" {
					pruneDir(t, o, "Projects/p/key__lane/cache", 0, 3)
				}
			}
			calls := 0
			o.Snapshot = func() (map[string]bool, error) {
				calls++
				if calls == 1 {
					return nil, nil
				}
				if mode == "snapshot_error" {
					return nil, os.ErrPermission
				}
				return map[string]bool{"p/key__lane": true}, nil
			}
			err := remotePrune(o)
			if mode == "original_exists" {
				if err == nil || !strings.Contains(err.Error(), "retained") || !strings.Contains(err.Error(), "for next sweep") {
					t.Fatal(err)
				}
				entries, e := os.ReadDir(filepath.Join(o.Root, "Projects", "p", ".ws-prune-trash"))
				if e != nil || len(entries) != 1 {
					t.Fatal(entries, e)
				}
				data, e := os.ReadFile(filepath.Join(cache, "data"))
				if e != nil || len(data) != 3 {
					t.Fatal(data, e)
				}
			} else {
				if (err != nil) != (mode == "snapshot_error") {
					t.Fatal(err)
				}
				data, e := os.ReadFile(filepath.Join(cache, "data"))
				if e != nil || len(data) != 10 {
					t.Fatal(data, e)
				}
			}
			pruneExists(t, workspace, true)
			if calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

func TestPruneCacheIdentityRecheck(t *testing.T) {
	for _, mode := range []string{"replacement", "missing", "intermediate_link"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.CacheSubpaths, o.CacheMaxBytes = []string{"build/cache"}, 1
			workspace := pruneCacheWorkspace(t, o, "Projects/p/key__lane", time.Hour, 10)
			cache := filepath.Join(workspace, "build", "cache")
			outside := wstestutil.CanonicalTempDir(t)
			o.BeforeAdmission = func() {
				source := cache
				if mode == "intermediate_link" {
					source = filepath.Dir(cache)
				}
				if err := os.Rename(source, filepath.Join(outside, "saved")); err != nil {
					t.Fatal(err)
				}
				if mode == "replacement" {
					pruneDir(t, o, "Projects/p/key__lane/build/cache", time.Hour, 20)
				}
				if mode == "intermediate_link" {
					mustSymlink(t, outside, filepath.Join(workspace, "build"))
					at := o.Now().Add(-time.Hour)
					if err := os.Chtimes(workspace, at, at); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := remotePrune(o)
			if (err != nil) != (mode == "intermediate_link") {
				t.Fatal(err)
			}
			pruneExists(t, filepath.Join(outside, "saved"), true)
			if mode == "replacement" {
				pruneExists(t, filepath.Join(cache, "data"), true)
			}
			pruneExists(t, workspace, true)
		})
	}
}

func TestPruneCachePayloadCompatibility(t *testing.T) {
	for _, set := range []bool{false, true} {
		o := pruneFixture(t)
		s := wslockremote.Control{RemoteRoot: o.Root}
		if set {
			s.PruneCacheSubpaths = []string{"target", ".cache"}
			s.PruneCacheMaxBytes = 123
		}
		var diagnostic bytes.Buffer
		called := false
		startRemotePruneWith(s, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
			if strings.Contains(cmd.Args[2], "CacheSubpaths") != set || strings.Contains(cmd.Args[2], "CacheMaxBytes") != set {
				t.Fatal(cmd.Args[2])
			}
			lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
				called = true
				if !reflect.DeepEqual(got.CacheSubpaths, s.PruneCacheSubpaths) || got.CacheMaxBytes != s.PruneCacheMaxBytes {
					t.Fatal(got)
				}
				return nil
			})
			return nil
		})
		if !called || diagnostic.Len() != 0 {
			t.Fatal(called, diagnostic.String())
		}
	}
	// Old payloads decode with the feature disabled.
	o := pruneFixture(t)
	raw, err := json.Marshal(struct{ Root, LockRoot string }{o.Root, o.LockRoot})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	lockRemotePruneWith([]string{string(raw)}, func(got remotePruneOptions) error {
		called = true
		if len(got.CacheSubpaths) != 0 || got.CacheMaxBytes != 0 {
			t.Fatal(got)
		}
		return nil
	})
	if !called {
		t.Fatal("legacy payload not decoded")
	}
}

func TestPruneCacheRejectsInvalidPayload(t *testing.T) {
	for _, sub := range []string{"/absolute", "..", "build/../cache", ".", ".ws-staging", "a\\b", "a:b", "a\nb"} {
		t.Run(sub, func(t *testing.T) {
			o := pruneFixture(t)
			raw, err := json.Marshal(remotePrunePayload{Root: o.Root, LockRoot: o.LockRoot, CacheSubpaths: []string{sub}, CacheMaxBytes: 1})
			if err != nil {
				t.Fatal(err)
			}
			called := false
			lockRemotePruneWith([]string{string(raw)}, func(got remotePruneOptions) error {
				called = true
				err := remotePrune(got)
				if err == nil || !strings.Contains(err.Error(), "invalid prune limits") {
					t.Fatal(err)
				}
				return err
			})
			if !called {
				t.Fatal("payload not decoded")
			}
			pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
		})
	}
}

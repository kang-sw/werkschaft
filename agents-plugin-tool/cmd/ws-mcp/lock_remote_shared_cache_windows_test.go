//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestSharedCacheWindowsReparseConfinement(t *testing.T) {
	for _, kind := range []string{"root", "ancestor", "descendant"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			outside := sharedCacheEnroll(t, o, "outside")
			victim := sharedCacheData(t, o, outside, "keep", 8, 0)
			root := outside
			if kind == "descendant" {
				root = sharedCacheEnroll(t, o, "cache")
			}
			link := "alias"
			if kind == "descendant" {
				link = "cache/link"
			}
			if err := setupRemoteLinks(o.Root, map[string]string{link: outside}); err != nil {
				t.Fatal(err)
			}
			if kind == "root" {
				root = filepath.Join(o.Root, "alias")
			}
			if kind == "ancestor" {
				root = filepath.Join(o.Root, "alias", "child")
			}
			if kind == "descendant" {
				o.SharedCacheBudgets = []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}
				if err := remotePruneSharedCaches(o); err == nil {
					t.Fatal("junction in cache permitted eviction")
				}
			} else {
				lease, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root, true, false)
				if err == nil {
					_ = lease.Release()
					t.Fatal("junction root/ancestor admitted")
				}
			}
			pruneExists(t, victim, true)
		})
	}
}

func TestSharedCacheWindowsHeldIdentityAndBreakaway(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	s := wslockremote.Control{RemoteRoot: o.Root, DiskGuard: &wslockremote.DiskGuard{SharedCacheBudgets: []wslockremote.SharedCacheBudget{{Path: root, MaxBytes: 1}}}}
	set, err := acquireRemoteSharedCaches(s, o.LockRoot, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer set.Release()
	if err := set.CheckBreakaway(true); err == nil {
		t.Fatal("breakaway accepted with managed leases")
	}
	if err := set.CheckBreakaway(false); err != nil {
		t.Fatal(err)
	}
	if err := (&remoteSharedCacheSet{}).CheckBreakaway(true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, filepath.Join(root, remoteSharedCacheMarker)} {
		if err := os.Rename(p, p+".saved"); err == nil {
			t.Fatalf("held identity replaced: %s", p)
		}
	}
	if err := set.Recheck(); err != nil {
		t.Fatal(err)
	}
}

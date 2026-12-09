package main

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func exerciseRemoteLinks(t *testing.T) {
	t.Helper()
	work, first, second := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(first, "keep"), "first")
	controllerPut(t, filepath.Join(second, "keep"), "second")
	links := map[string]string{"cache": first, "nested/assets": second}
	for i := 0; i < 2; i++ {
		if err := setupRemoteLinks(work, links); err != nil {
			t.Fatal(err)
		}
	}
	for rel, target := range links {
		path := filepath.Join(work, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		existing, linked, err := readRemoteLink(path, info)
		if err != nil || !linked || !sameRemoteLinkTarget(existing, target) {
			t.Fatalf("link %s: %q %v %v", rel, existing, linked, err)
		}
		raw, err := os.ReadFile(filepath.Join(path, "keep"))
		if err != nil || string(raw) == "" {
			t.Fatalf("read through link: %q %v", raw, err)
		}
	}
	links["cache"] = second
	if err := setupRemoteLinks(work, links); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{filepath.Join(first, "keep"): "first", filepath.Join(work, "cache", "keep"): "second"} {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != want {
			t.Fatalf("%s: %q %v", path, raw, err)
		}
	}
	for _, kind := range []string{"file", "directory"} {
		path := filepath.Join(work, kind)
		if kind == "file" {
			controllerPut(t, path, "untouched")
		} else if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
		if err := setupRemoteLinks(work, map[string]string{kind: first}); err == nil || !strings.Contains(err.Error(), "existing path is not a link") {
			t.Fatalf("collision: %v", err)
		}
		pruneExists(t, path, true)
	}
	for _, target := range []string{filepath.Join(first, "absent"), filepath.Join(first, "keep")} {
		if err := setupRemoteLinks(work, map[string]string{"bad": target}); err == nil {
			t.Fatalf("accepted invalid target %s", target)
		}
	}
	if err := createRemoteLink(filepath.Join(work, "parent"), first); err != nil {
		t.Fatal(err)
	}
	if err := setupRemoteLinks(work, map[string]string{"parent/escape": second}); err == nil {
		t.Fatal("accepted linked ancestor")
	}
	pruneExists(t, filepath.Join(first, "escape"), false)
}

func TestRemoteLinksSetup(t *testing.T) { exerciseRemoteLinks(t) }

func exerciseRemoteLinksPrune(t *testing.T) {
	t.Helper()
	o := pruneFixture(t)
	work := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 3)
	target := wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(target, "keep"), strings.Repeat("x", 1000))
	if err := setupRemoteLinks(work, map[string]string{"nested/cache": target}); err != nil {
		t.Fatal(err)
	}
	size, err := remotePruneSize(work)
	if err != nil || size != 3 {
		t.Fatalf("size=%d err=%v", size, err)
	}
	if err := remoteWorkspaceTouch(wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}, o.Now().Add(-200*time.Hour)); err != nil {
		t.Fatal(err)
	}
	o.Snapshot = func() (map[string]bool, error) { return map[string]bool{}, nil }
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, work, false)
	raw, err := os.ReadFile(filepath.Join(target, "keep"))
	if err != nil || len(raw) != 1000 {
		t.Fatalf("external target changed: %d %v", len(raw), err)
	}
}
func TestRemoteLinksPruneDoesNotTraverseTarget(t *testing.T) { exerciseRemoteLinksPrune(t) }

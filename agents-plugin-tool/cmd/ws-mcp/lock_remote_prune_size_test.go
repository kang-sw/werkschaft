package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func pruneUnreadable(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix read permission enforcement")
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0700) })
}

func TestPruneSizePartialAndVanished(t *testing.T) {
	o := pruneFixture(t)
	path := pruneDir(t, o, "tree", 0, 7)
	pruneUnreadable(t, filepath.Join(path, "blocked"))
	n, err := remotePruneSize(path)
	if n != 7 || err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("size=%d err=%v", n, err)
	}
	n, err = remotePruneSize(filepath.Join(o.Root, "vanished"))
	if n != 0 || err != nil {
		t.Fatalf("vanished size=%d err=%v", n, err)
	}
}

func TestPruneSizingNoticeContinuesSweep(t *testing.T) {
	for _, kind := range []string{"trash", "workspace", "cache", "component"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			idle := pruneDir(t, o, "Projects/p/idle__lane", 200*time.Hour, 7)
			victim := pruneDir(t, o, "Projects/p/victim__lane", time.Hour, 9)
			blocked := filepath.Join(victim, "blocked")
			o.MinFreeBytes = 100
			o.FreeBytes = func(string) (int64, error) { return 0, nil }
			switch kind {
			case "trash":
				blocked = filepath.Join(o.Root, "Projects/p/.ws-prune-trash/old/blocked")
			case "cache", "component":
				o.MinFreeBytes = 0
				o.CacheMaxBytes = 1
				o.CacheSubpaths = []string{"target"}
				cache := pruneDir(t, o, "Projects/p/victim__lane/target", 0, 12)
				blocked = filepath.Join(cache, "blocked")
				if kind == "component" {
					blocked = filepath.Join(victim, "blocked")
					o.CacheSubpaths = []string{"blocked/child", "target"}
				}
			}
			pruneUnreadable(t, blocked)
			// Restore moved unreadable directories before removal, so cleanup and the
			// deletion assertion do not depend on RemoveAll's permission behavior.
			o.Remove = func(path string) error {
				_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
					if d != nil && d.IsDir() {
						_ = os.Chmod(p, 0700)
					}
					return nil
				})
				return os.RemoveAll(path)
			}
			raw, err := json.Marshal(remotePrunePayload{Root: o.Root, LockRoot: o.LockRoot})
			if err != nil {
				t.Fatal(err)
			}
			lockRemotePruneWith([]string{string(raw)}, func(remotePruneOptions) error {
				err := remotePrune(o)
				if err == nil || !strings.Contains(err.Error(), "prune sizing notice") || !strings.Contains(err.Error(), "blocked") {
					t.Fatalf("notice: %v", err)
				}
				return err
			})
			pruneExists(t, idle, false)
			if kind == "cache" || kind == "component" {
				pruneExists(t, victim, true)
				pruneExists(t, filepath.Join(victim, "target"), false)
			} else {
				pruneExists(t, victim, false)
			}
			notice, err := os.ReadFile(filepath.Join(o.Root, ".ws-prune-notice"))
			if err != nil || !strings.Contains(string(notice), "prune sizing notice") {
				t.Fatalf("notice=%s err=%v", notice, err)
			}
		})
	}
}

func TestPruneCacheOnlySkipsWorkspaceSizing(t *testing.T) {
	o := pruneFixture(t)
	pruneDir(t, o, "Projects/p/idle__lane", time.Hour, 100)
	pruneDir(t, o, "Projects/p/idle__lane/target", 0, 12)
	o.CacheMaxBytes = 1
	o.CacheSubpaths = []string{"target"}
	var notices remotePruneNotices
	candidates, _, _, err := remotePruneCandidates(o, &notices)
	if err != nil || notices.err() != nil || len(candidates) != 1 {
		t.Fatalf("candidates=%v err=%v notices=%v", candidates, err, notices.err())
	}
	if candidates[0].bytes != 0 || candidates[0].cache[0].bytes != 12 {
		t.Fatal(candidates)
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, filepath.Join(o.Root, "Projects/p/idle__lane/target"), false)
}

func TestPruneSizingNoticesBounded(t *testing.T) {
	var n remotePruneNotices
	for i := 0; i < 20; i++ {
		n.add(fmt.Errorf("detail %d", i))
	}
	if got := n.err().Error(); strings.Count(got, "detail") != 8 || !strings.Contains(got, "and 12 more") {
		t.Fatal(got)
	}
}

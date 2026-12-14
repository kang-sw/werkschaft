package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPruneFileIdentityRenameRecreate(t *testing.T) {
	for _, kind := range []string{"dir", "file"} {
		t.Run(kind, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			p := filepath.Join(base, "entry")
			moved := filepath.Join(base, "moved")
			create := func(content byte) {
				if kind == "dir" {
					if err := os.Mkdir(p, 0700); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := os.WriteFile(p, []byte{content}, 0600); err != nil {
					t.Fatal(err)
				}
			}
			create('a')
			info, id, err := remotePruneLstatIdentity(p)
			if err != nil {
				t.Fatal(err)
			}
			if id == (remotePruneFileID{}) {
				t.Fatalf("captured zero identity for %s", p)
			}
			if (kind == "dir") != info.IsDir() {
				t.Fatalf("IsDir=%v want %v", info.IsDir(), kind == "dir")
			}
			freshLstat, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !remotePruneSameIdentity(p, freshLstat, id) {
				t.Fatalf("same path did not match captured identity %+v", id)
			}
			if err := os.Rename(p, moved); err != nil {
				t.Fatal(err)
			}
			create('b')
			recreatedInfo, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			if remotePruneSameIdentity(p, recreatedInfo, id) {
				t.Fatalf("recreated path unexpectedly matched original identity %+v", id)
			}
			movedInfo, err := os.Lstat(moved)
			if err != nil {
				t.Fatal(err)
			}
			if !remotePruneSameIdentity(moved, movedInfo, id) {
				t.Fatalf("moved original did not retain identity %+v", id)
			}
			_, recreatedID, err := remotePruneLstatIdentity(p)
			if err != nil {
				t.Fatal(err)
			}
			if recreatedID == (remotePruneFileID{}) || recreatedID == id {
				t.Fatalf("recreated identity %+v invalid or equal to original %+v", recreatedID, id)
			}
		})
	}
}

func TestPruneFileIdentityMissing(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	realPath := filepath.Join(base, "real")
	if err := os.WriteFile(realPath, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	_, id, err := remotePruneLstatIdentity(realPath)
	if err != nil || id == (remotePruneFileID{}) {
		t.Fatalf("capture failed: id=%+v err=%v", id, err)
	}
	missing := filepath.Join(base, "missing")
	if _, _, err := remotePruneLstatIdentity(missing); !os.IsNotExist(err) {
		t.Fatalf("missing leaf err=%v want os.IsNotExist", err)
	}
	missingUnderParent := filepath.Join(base, "no-such-parent", "leaf")
	if _, _, err := remotePruneLstatIdentity(missingUnderParent); !os.IsNotExist(err) {
		t.Fatalf("missing parent err=%v want os.IsNotExist", err)
	}
	if remotePruneSameIdentity(missing, nil, id) {
		t.Fatalf("missing path matched real identity %+v", id)
	}
}

func TestPruneFileIdentitySymlinkNoFollow(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	mustSymlink(t, target, link)
	_, targetID, err := remotePruneLstatIdentity(target)
	if err != nil || targetID == (remotePruneFileID{}) {
		t.Fatalf("target capture failed: id=%+v err=%v", targetID, err)
	}
	linkInfo, linkID, err := remotePruneLstatIdentity(link)
	if err != nil {
		t.Fatal(err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected ModeSymlink, got %v", linkInfo.Mode())
	}
	if linkID == (remotePruneFileID{}) || linkID == targetID {
		t.Fatalf("link identity %+v must be non-zero and differ from target %+v", linkID, targetID)
	}
}

func TestPruneWorkspaceIdentityRecheck(t *testing.T) {
	for _, mode := range []string{"control", "marker", "mtime"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			workspace := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 10)
			origInfo, err := os.Lstat(workspace)
			if err != nil {
				t.Fatal(err)
			}
			origMod := origInfo.ModTime()
			if mode == "control" || mode == "marker" {
				s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}
				if err := remoteWorkspaceTouch(s, o.Now().Add(-200*time.Hour)); err != nil {
					t.Fatal(err)
				}
				afterTouch, err := os.Lstat(workspace)
				if err != nil {
					t.Fatal(err)
				}
				if !afterTouch.ModTime().Equal(origMod) {
					if err := os.Chtimes(workspace, origMod, origMod); err != nil {
						t.Fatal(err)
					}
				}
			}
			outside := wstestutil.CanonicalTempDir(t)
			saved := filepath.Join(outside, "saved")
			if mode != "control" {
				o.BeforeAdmission = func() {
					if err := os.Rename(workspace, saved); err != nil {
						t.Fatal(err)
					}
					repl := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 20)
					if mode == "mtime" {
						if err := os.Chtimes(repl, origMod, origMod); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			err = remotePrune(o)
			if mode == "control" {
				if err != nil {
					t.Fatal(err)
				}
				pruneExists(t, workspace, false)
				return
			}
			// On unfixed Windows, lazy os.SameFile reopened the replacement for both
			// arguments and quarantined it.
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(workspace, "data"))
			if err != nil || len(data) != 20 {
				t.Fatalf("replacement data len=%d err=%v want 20", len(data), err)
			}
			savedData, err := os.ReadFile(filepath.Join(saved, "data"))
			if err != nil || len(savedData) != 10 {
				t.Fatalf("moved original data len=%d err=%v want 10", len(savedData), err)
			}
			trashEntries, err := os.ReadDir(filepath.Join(o.Root, "Projects", "p", ".ws-prune-trash"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err == nil && len(trashEntries) != 0 {
				t.Fatalf("unexpected trash entries: %d", len(trashEntries))
			}
		})
	}
}

func TestGoCacheIdentityRecheck(t *testing.T) {
	for _, mode := range []string{"parent", "root"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.GocacheMaxBytes = 1
			a := goCacheFile(t, o, "00/a", 20*time.Hour, 10)
			b := goCacheFile(t, o, "00/b", 10*time.Hour, 10)
			outside := wstestutil.CanonicalTempDir(t)
			saved := filepath.Join(outside, "saved")
			o.RemoveFile = func(p string) error {
				if p != a {
					return os.Remove(p)
				}
				if err := os.Remove(p); err != nil {
					return err
				}
				src := filepath.Dir(a)
				if mode == "root" {
					src = remoteGoCacheDir(o.Root)
				}
				if err := os.Rename(src, saved); err != nil {
					return err
				}
				goCacheFile(t, o, "00/b", 10*time.Hour, 30)
				return nil
			}
			// os.SameFile cached the first comparison's id here, so this guards the
			// new identity path rather than reproducing the Windows bug.
			err := remotePrune(o)
			if err == nil || !strings.Contains(err.Error(), "unsafe go cache directory") {
				t.Fatalf("err=%v want unsafe go cache directory", err)
			}
			data, err := os.ReadFile(b)
			if err != nil || len(data) != 30 {
				t.Fatalf("replacement b len=%d err=%v want 30", len(data), err)
			}
			movedB := filepath.Join(saved, "b")
			if mode == "root" {
				movedB = filepath.Join(saved, "00", "b")
			}
			pruneExists(t, movedB, true)
		})
	}
}

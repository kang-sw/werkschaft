package main

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestPruneSizeNeverFollowsSymlink(t *testing.T) {
	o := pruneFixture(t)
	path := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 10)
	outside := wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(outside, "large"), make([]byte, 1000), 0600); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, outside, filepath.Join(path, "external"))
	size, err := remotePruneSize(path)
	if err != nil || size != 10 {
		t.Fatal(size, err)
	}
}
func TestPruneChangedLastUseAfterScanSurvivesBudget(t *testing.T) {
	o := pruneFixture(t)
	o.MaxBytes = 1
	path := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 10)
	s := wslockremote.Control{RemoteRoot: o.Root, Project: "p", WorktreeKey: "key", Lane: "lane"}
	o.BeforeAdmission = func() {
		gate, err := remoteWorkspaceAdmission(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := remoteWorkspaceTouch(s, o.Now()); err != nil {
			t.Fatal(err)
		}
		if err := gate.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, path, true)
}
func TestPruneRefusesSymlinkedAncestry(t *testing.T) {
	for _, where := range []string{"Projects", "project", "sidecar", "staging"} {
		t.Run(where, func(t *testing.T) {
			o := pruneFixture(t)
			outside := wstestutil.CanonicalTempDir(t)
			marker := filepath.Join(outside, "keep")
			if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			project := filepath.Join(o.Root, "Projects", "p")
			var link string
			switch where {
			case "Projects":
				link = filepath.Join(o.Root, "Projects")
			case "project":
				if err := os.MkdirAll(filepath.Dir(project), 0700); err != nil {
					t.Fatal(err)
				}
				link = project
			case "sidecar":
				pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 1)
				link = filepath.Join(project, ".ws-prune")
			case "staging":
				pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 1)
				link = filepath.Join(project, "key__lane", ".ws-staging")
			}
			mustSymlink(t, outside, link)
			_ = remotePrune(o) // May skip a non-directory entry or fail closed.
			pruneExists(t, marker, true)
		})
	}
}

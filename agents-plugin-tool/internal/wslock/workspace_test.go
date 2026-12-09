package wslock

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceRecordLoadOldAndNew(t *testing.T) {
	for _, withWorkspace := range []bool{false, true} {
		t.Run(map[bool]string{false: "old", true: "workspace"}[withWorkspace], func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			d := newFake(l)
			e := entry{boot: l.boot, id: d.identity.Domain, ticket: 1, generation: 1, phase: "waiting"}
			w := &Workspace{Project: "project", WorktreeKey: "tree", Lane: "lane"}
			r := record{Version: 1, Identity: d.identity}
			if withWorkspace {
				r.Workspace = w
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			fields["future"] = json.RawMessage("true")
			raw, err = json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			// This is the version-1 peer reader's old known-field projection. Unknown
			// workspace/future fields do not alter its identity or version acceptance.
			var old struct {
				Version  int
				Identity Identity
			}
			if err := json.Unmarshal(raw, &old); err != nil || old.Version != 1 || old.Identity != d.identity {
				t.Fatal(old, err)
			}
			if err := os.WriteFile(filepath.Join(l.dir, e.filename()), raw, 0600); err != nil {
				t.Fatal(err)
			}
			l.peers[e.id] = &peer{identity: d.identity, domain: d}
			snap, err := l.Snapshot(testContext(t))
			if err != nil || len(snap.Attempts) != 1 {
				t.Fatal(snap, err)
			}
			got := snap.Attempts[0].Workspace
			if withWorkspace && (got == nil || *got != *w) || !withWorkspace && got != nil {
				t.Fatal(got)
			}
		})
	}
}
func TestWorkspacePublicationSnapshotCopiesAndCaches(t *testing.T) {
	w := &Workspace{Project: "p", WorktreeKey: "key", Lane: "lane"}
	l := testLock(t, t.TempDir(), Options{Workspace: w})
	w.Project = "mutated"
	d := newFake(l)
	a, err := l.Acquire(testContext(t), d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.empty = true; _ = a.Release() })
	// Existing fake domain remains the source for the real record load path.
	l.peers[d.identity.Domain] = &peer{identity: d.identity, domain: d}
	snap, err := l.Snapshot(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Attempts[0].Workspace; got == nil || got.Project != "p" {
		t.Fatal(got)
	}
	snap.Attempts[0].Workspace.Project = "changed-snapshot"
	before := l.CountFileIO()
	snap, err = l.Snapshot(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	after := l.CountFileIO()
	if snap.Attempts[0].Workspace.Project != "p" || after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatal(snap, before, after)
	}
	f, err := openReadFile(filepath.Join(l.dir, a.entry.name))
	if err != nil {
		t.Fatal(err)
	}
	raw, readErr := io.ReadAll(f)
	closeErr := f.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read publication: %v; close: %v", readErr, closeErr)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil || r.Workspace == nil || r.Workspace.Project != "p" {
		t.Fatal(r, err)
	}
}

package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestPooledPanelSourceSnapshotsAndReleaseReservation(t *testing.T) {
	s, root, base, key := worktreeListServer(t)
	acq := acquireForTest(t, s, 1, key, base, "impl/test/panel")
	ctx := context.Background()
	for _, ext := range []string{"md", "svg", "html"} {
		path := filepath.Join(acq.Path, "panel."+ext)
		if err := os.WriteFile(path, []byte("<div>saved</div>"), 0600); err != nil {
			t.Fatal(err)
		}
		state := &wswhiteboard.State{}
		env := wswhiteboard.Env{Now: time.Now(), SourceRoot: root, ResolvePanelSource: s.panelSourceResolver(key, root)}
		out, problems := wswhiteboard.Apply(state, fmt.Sprintf(`<wb:topic name="t"><wb:panel recap="saved" src="%s"/></wb:topic>`, filepath.ToSlash(path)), env)
		if len(problems) > 0 || out.Accepted != 1 {
			t.Fatalf("%v %+v", problems, out)
		}
		if state.Topics[0].Entries[0].Text != "<div>saved</div>" {
			t.Fatalf("snapshot: %+v", state)
		}
	}
	path := filepath.Join(acq.Path, "panel.md")
	resolve := s.panelSourceResolver(key, root)
	_, _, release, err := resolve(path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := wsgit.WorktreeReleaseLock(ctx, s.gitRunner(), acq.Path)
	if err != nil {
		release()
		t.Fatal(err)
	}
	locked, err := lock.TryLock()
	if err != nil || locked {
		release()
		if locked {
			_ = lock.Unlock()
		}
		t.Fatalf("release must be excluded: %v %v", locked, err)
	}
	release()
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := resolve(path); err == nil {
		t.Fatal("snapshot admitted during release")
	}
	if err := removeWorktreeLease(ctx, s.gitRunner(), acq.Path); err != nil {
		t.Fatal(err)
	}
	_ = lock.Unlock()
	if _, _, _, err := resolve(path); err == nil {
		t.Fatal("stale lease admitted")
	}
	if _, _, _, err := s.panelSourceResolver(key, root)(path); err == nil {
		t.Fatal("unleased source admitted")
	}
}

func TestPooledPanelSourcePeerAndForeignDenied(t *testing.T) {
	s, root, base, key := worktreeListServer(t)
	acq := acquireForTest(t, s, 1, key, base, "impl/test/panel-peer")
	path := filepath.Join(acq.Path, "panel.md")
	if _, _, _, err := s.panelSourceResolver("peer-key", root)(path); err == nil {
		t.Fatal("peer admitted")
	}
	foreign, _ := worktreeFixture(t)
	if _, _, _, err := s.panelSourceResolver(key, root)(filepath.Join(foreign, "panel.md")); err == nil {
		t.Fatal("foreign admitted")
	}
}

func TestPooledPanelSourceDescendantBundleSurvivesRelease(t *testing.T) {
	s, root, base, key := worktreeListServer(t)
	parent := acquireForTest(t, s, 1, key, base, "impl/test/panel-parent")
	child := acquireForTest(t, s, 2, parent.WorkerKey, base, "impl/test/panel-child")
	dir := filepath.Join(child.Path, "mockup")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.html")
	if err := os.WriteFile(path, []byte("<!DOCTYPE html><html><body>snapshot</body></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.css"), []byte("body{color:red}"), 0600); err != nil {
		t.Fatal(err)
	}
	state := &wswhiteboard.State{}
	env := wswhiteboard.Env{Now: time.Now(), SourceRoot: root, ResolvePanelSource: s.panelSourceResolver(key, root)}
	out, problems := wswhiteboard.Apply(state, fmt.Sprintf(`<wb:topic name="t"><wb:panel recap="bundle" src="%s"/></wb:topic>`, filepath.ToSlash(path)), env)
	if len(problems) > 0 || len(out.MockupBundles) != 1 {
		t.Fatalf("bundle: %v %+v", problems, out)
	}
	before := state.Topics[0].Entries[0]
	result := callToolOnce(t, s, 3, "worktree.release", map[string]any{"session_key": key, "key": child.WorkerKey})
	if toolIsError(t, result) {
		t.Fatal(result)
	}
	if state.Topics[0].Entries[0].Text != before.Text || before.Mockup == nil || out.MockupBundles[0].FileCount != 2 {
		t.Fatal("snapshot lost after release")
	}
	// The same retained resolver must not authorize its old generation.
	if _, _, _, err := env.ResolvePanelSource(path); err == nil {
		t.Fatal("released generation admitted")
	}
}

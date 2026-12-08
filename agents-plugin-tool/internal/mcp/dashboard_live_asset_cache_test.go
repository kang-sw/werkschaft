package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardLiveAssetsMemoAndEdit(t *testing.T) {
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	rootDir := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		dst := filepath.Join(rootDir, dir)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "..", dir))); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(root)
	_, src, reg, _ := hydrationFixture(t)
	for i := 0; i < 2; i++ {
		readPageOK(t, src, reg)
	}
	before := boardRenders(src)
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	for i := 0; i < 3; i++ {
		readPageOK(t, src, reg)
	}
	if boardRenders(src) != before || reads.Load() != 0 {
		t.Fatalf("warm live board: renders %d -> %d; reads=%d", before, boardRenders(src), reads.Load())
	}
	q := topicReadRequest{Mode: "full", Names: []string{"A"}}
	var renders atomic.Int32
	src.SetTopicHistoryObserver(func(stage string) {
		if stage == "topic-history-render" {
			renders.Add(1)
		}
	})
	for i := 0; i < 3; i++ {
		if frags, ok := src.readTopicRequest(reg, "en", q); !ok || len(frags) != 1 {
			t.Fatal("topic read failed")
		}
	}
	if renders.Load() != 1 || reads.Load() != 0 {
		t.Fatalf("warm live topic: renders=%d reads=%d", renders.Load(), reads.Load())
	}
	snap := wsdevassets.Current()
	path := filepath.Join(rootDir, "internal", "wswhiteboard", "assets", "page.tmpl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(raw), `data-topic="{{.Name}}"`, `data-topic="{{.Name}}" data-live-memo-revision="true"`, 1)
	if updated == string(raw) {
		t.Fatal("missing topic template")
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "live topic template revision published", snap.Changed())
	readPageOK(t, src, reg)
	if boardRenders(src) <= before {
		t.Fatal("board memo survived changed compiled templates")
	}
	frags, ok := src.readTopicRequest(reg, "en", q)
	if !ok || len(frags) != 1 || !strings.Contains(string(frags[0].HTML), "live-memo-revision") {
		t.Fatal("topic memo returned stale HTML after live edit")
	}
	if renders.Load() != 2 {
		t.Fatalf("topic renders after edit=%d", renders.Load())
	}
}

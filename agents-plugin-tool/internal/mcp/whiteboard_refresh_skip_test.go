package mcp

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWhiteboardRefreshSkipsCacheBoard(t *testing.T) {
	f := newWhiteboardFixture(t)
	exclude := filepath.Join(f.root, ".git", "info", "exclude")
	original, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="t"><wb:log>cached</wb:log></wb:topic>`)
	before := whiteboardTreeForTest(t, f.pageDir())
	_ = f.servedPage(t)
	f.call(t, "todo.add", map[string]any{"key": "fresh", "title": "refresh"})
	_ = f.servedPage(t)
	assertWhiteboardTreeForTest(t, f.pageDir(), before)
	if after, err := os.ReadFile(exclude); err != nil || !bytes.Equal(original, after) {
		t.Fatalf("refresh changed git exclude: %v", err)
	}
}

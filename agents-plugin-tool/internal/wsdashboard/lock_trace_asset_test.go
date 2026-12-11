package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestLockTraceGeneratedDevModule(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const body = "export function buildLockTraceDump() { return { name: 'lock-monitor-trace.md', text: '', rows: 0, excluded: 0, truncated: 0 }; }"
	if err := os.WriteFile(filepath.Join(gen, lockTraceModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, lockTraceModule); err != nil || string(got) != body {
		t.Fatalf("lock trace dev module = %q, %v", got, err)
	}
}

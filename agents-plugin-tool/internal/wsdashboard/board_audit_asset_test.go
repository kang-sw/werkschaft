package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestBoardAuditGeneratedDevModule(t *testing.T) {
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
	const body = "export function mount() {}"
	if err := os.WriteFile(filepath.Join(gen, boardAuditModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, boardAuditModule); err != nil || string(got) != body {
		t.Fatalf("board audit dev module = %q, %v", got, err)
	}
}

package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestCommandShortcutGeneratedAssetsUseDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	SetDevAssets(root)
	t.Cleanup(func() { SetDevAssets(nil) })
	for _, name := range []string{"command-shortcut-classic.mjs", "mini-frame-bridge-classic.mjs", "command-modal-classic.mjs"} {
		if _, err := generatedAssetFrom(root, name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unbuilt module: %v", err)
		}
		read := readWithWordNav(func(string) ([]byte, error) { t.Fatal("generated module reached static reader"); return nil, nil })
		if got, err := read(name); err != nil || len(got) != 0 {
			t.Fatalf("unbuilt fallback: %q %v", got, err)
		}
		body := []byte("window.built = true;")
		if err := os.WriteFile(filepath.Join(gen, name), body, 0644); err != nil {
			t.Fatal(err)
		}
		got, err := read(name)
		if err != nil || string(got) != string(body) {
			t.Fatalf("built module: %q %v", got, err)
		}
	}
}

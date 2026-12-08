package wsdashboard

import (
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
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	for _, name := range []string{"command-shortcut-classic.mjs", "mini-frame-bridge-classic.mjs", "command-modal-classic.mjs"} {
		// A live tree missing a module this binary carries is a build error;
		// only a module the binary lacks too stays optional.
		_, missingErr := generatedAssetFrom(root, name)
		assertMissingGeneratedModule(t, name, missingErr)
		read := func(name string) ([]byte, error) {
			return readWithWordNav(func(string) ([]byte, error) { t.Fatal("generated module reached static reader"); return nil, nil })(name)
		}
		got, readErr := read(name)
		assertMissingOptionalModuleRead(t, name, got, readErr)
		body := []byte("window.built = true;")
		if err := writeLiveAsset(t, filepath.Join(gen, name), body, 0644); err != nil {
			t.Fatal(err)
		}
		got, err := read(name)
		if err != nil || string(got) != string(body) {
			t.Fatalf("built module: %q %v", got, err)
		}
	}
}

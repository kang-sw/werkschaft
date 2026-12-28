package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func dockingModuleRoot(t *testing.T) (*wsdevassets.Root, string) {
	t.Helper()
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	return root, gen
}

func TestGlobalDockingOptionalModule(t *testing.T) {
	root, gen := dockingModuleRoot(t)
	_, missingErr := generatedAssetFrom(root, globalDockingModule)
	assertMissingGeneratedModule(t, globalDockingModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, err := read(globalDockingModule)
	assertMissingOptionalModuleRead(t, globalDockingModule, got, err)
	const body = "window.createGlobalDocking = function () {};\n"
	if err := writeLiveAsset(t, filepath.Join(gen, globalDockingModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(globalDockingModule); err != nil || string(got) != body {
		t.Fatalf("live global docking = %q, %v", got, err)
	}
	if len(seen) != 0 {
		t.Fatalf("generated module reached wrapped reader: %v", seen)
	}
}

func TestGlobalDockingBundlePlacement(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, globalDockingModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("createGlobalDocking")) {
		t.Fatal("classic module must publish the docking factory")
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for label, bundle := range map[string]string{
		"CardsScript":     string(a.data.CardsScript),
		"FrameScriptFile": a.files[a.data.FrameScriptFile].body,
	} {
		moduleAt := strings.Index(bundle, string(raw))
		if moduleAt < 0 {
			t.Fatalf("%s lacks the docking module", label)
		}
		for _, file := range append([]string{"gallery.js"}, cardsScriptFiles...) {
			part, err := embeddedDashboardAsset(file)
			if err != nil {
				t.Fatal(err)
			}
			at := strings.Index(bundle, string(part))
			if at < moduleAt+len(raw) {
				t.Fatalf("%s: %s must follow the docking module (module=%d fragment=%d)", label, file, moduleAt, at)
			}
		}
	}
}

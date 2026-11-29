package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// seedGeneratedModule is the module frontend/src/format-bytes.ts compiles to.
const seedGeneratedModule = "format-bytes.mjs"

// A clean checkout embeds only PLACEHOLDER, so the build-dependent half of this
// smoke test skips there. CI and release set WS_REQUIRE_FRONTEND_BUILD=1 after
// running the frontend build, which turns a missing module into a failure.
func TestGeneratedAssetEmbedSmoke(t *testing.T) {
	if _, err := generatedFS.ReadFile("assets/generated/PLACEHOLDER"); err != nil {
		t.Fatalf("tracked PLACEHOLDER must keep assets/generated embeddable: %v", err)
	}
	if _, err := generatedAssetFrom(nil, "PLACEHOLDER"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("PLACEHOLDER must not be served as a module: %v", err)
	}
	got, err := generatedAssetFrom(nil, seedGeneratedModule)
	if errors.Is(err, fs.ErrNotExist) {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatalf("%s is not embedded; run `node agents-plugin-tool/frontend/build.mjs --install` before go build", seedGeneratedModule)
		}
		t.Skipf("%s not embedded: frontend build has not run (set WS_REQUIRE_FRONTEND_BUILD=1 to require it)", seedGeneratedModule)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got, []byte("export {")) || !bytes.Contains(got, []byte("formatBytes")) {
		t.Fatalf("%s is not the compiled ES module:\n%s", seedGeneratedModule, got)
	}
}

func TestGeneratedAssetDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	genDir := filepath.Join(src, "internal", "wsdashboard", "assets", "generated")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generatedAssetFrom(root, "dev-probe.mjs"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing dev module: got %v, want fs.ErrNotExist", err)
	}
	// Dev assets never fall back to the embedded copy, which may hold the seed.
	if _, err := generatedAssetFrom(root, seedGeneratedModule); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dev root without %s: got %v, want fs.ErrNotExist", seedGeneratedModule, err)
	}
	// A rebuild between requests is visible: dev assets read the disk each time.
	for _, body := range []string{"export const v = 1;\n", "export const v = 2;\n"} {
		if err := os.WriteFile(filepath.Join(genDir, "dev-probe.mjs"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, "dev-probe.mjs")
		if err != nil || string(got) != body {
			t.Fatalf("dev module = %q, %v; want %q", got, err, body)
		}
	}
	for _, name := range []string{"", "../dashboard.js", "sub/x.mjs", `sub\x.mjs`, "x.mjs:s", "x.js", "PLACEHOLDER", "x.mjs "} {
		if _, err := generatedAssetFrom(root, name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("name %q: got %v, want fs.ErrInvalid", name, err)
		}
	}
}

//go:build browser

package wsdashboard

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestShaderPackBrowserFixtures(t *testing.T) {
	for _, name := range []string{"gallery", "midwater", "moraine"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join("testdata", "shader-pack", "browser", name)
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			var files []sceneryPackFile
			for _, entry := range entries {
				data, err := os.ReadFile(filepath.Join(root, entry.Name()))
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, sceneryPackFile{Name: entry.Name(), Data: data})
			}
			if _, issues := validateSceneryPackFiles(files); len(issues) != 0 {
				t.Fatalf("invalid browser fixture: %+v", issues)
			}
		})
	}
}

// The browser edits disposable copies, never the embedded or committed packs.
func TestShaderPackBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	if _, err := generatedAssetFrom(nil, companionStageModule); err != nil {
		t.Fatalf("build the TypeScript frontend before running this browser test: %v", err)
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{
		Level: "avatar", Director: "rules", Pack: "stage-fixture", StageScene: "off",
		AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stageSyntheticVrmPack(t, paths.packs, "stage-fixture", "ShaderPack fixture", true)
	if err := os.WriteFile(filepath.Join(paths.packs, "stage-fixture", "model.vrm"), buildSyntheticRig(true, true), 0o644); err != nil {
		t.Fatal(err)
	}
	f := startCompanionRailFixture(t, backend, false, true)
	bindGalleryShellServices(t, f.d)
	dev := t.TempDir()
	copyPack := func(source fs.FS, from, name string) string {
		t.Helper()
		dst := filepath.Join(dev, name)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		entries, err := fs.ReadDir(source, from)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			data, err := fs.ReadFile(source, from+"/"+entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, entry.Name()), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dst
	}
	official := copyPack(os.DirFS("."), "assets/scenery-packs/official/midwater", "official")
	gallery := copyPack(os.DirFS("."), "testdata/shader-pack/browser/gallery", "gallery")
	midwater := copyPack(os.DirFS("."), "testdata/shader-pack/browser/midwater", "midwater")
	moraine := copyPack(os.DirFS("."), "testdata/shader-pack/browser/moraine", "moraine")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/shader-pack.browser.cjs", f.base, official, gallery, midwater, moraine).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium ShaderPack behavior: %v", err)
	}
}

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

// Match generated_assets_test.go: an unbuilt checkout is supported, while CI
// explicitly requires the generated model before compiling its embedded assets.
func TestExecHUDModelAssetSmoke(t *testing.T) {
	previous := wsdevassets.Current()
	t.Cleanup(func() { wsdevassets.Swap(previous.Root) })
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, execHudModelModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("exec HUD model not embedded; frontend build has not run")
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	for _, symbol := range []string{"WsExecHudModel =", "createModel", "RelativeAgeSchedule"} {
		if !bytes.Contains(raw, []byte(symbol)) {
			t.Fatalf("%s is missing compiled symbol %s", execHudModelModule, symbol)
		}
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	script := string(assets.data.OverviewScript)
	modelAt := strings.Index(script, string(raw))
	if modelAt < 0 {
		t.Fatal("overview bundle must include the complete classic model")
	}
	badgesAt := strings.Index(script, "WsHudExecBadges =")
	cardAt := strings.Index(script, "WsHudCard =")
	if badgesAt < 0 || badgesAt >= modelAt || cardAt < modelAt+len(raw) {
		t.Fatalf("overview bundle order invalid: badges=%d model=%d card=%d", badgesAt, modelAt, cardAt)
	}
	main := string(assets.data.InlineScript)
	if !strings.Contains(main, "window.WsExecHudModel") || strings.Contains(main, "WsExecHudModel =") {
		t.Fatal("dashboard consumers must use the model from the earlier overview bundle")
	}
	for _, consumer := range []string{"function xoGet(", "function xhPeekJobs(", "function bgExecFetchList("} {
		if !strings.Contains(main, consumer) {
			t.Fatalf("dashboard bundle is missing consumer %s", consumer)
		}
	}
}

// Missing bundles are optional only when the embedded checkout is also unbuilt.
// A broken dev root must report an error instead of falling back to an embed.
func TestExecHUDModelAssetDevRoot(t *testing.T) {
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
	_, missing := generatedAssetFrom(root, execHudModelModule)
	_, embeddedErr := generatedAssetFrom(nil, execHudModelModule)
	if missing == nil || !strings.Contains(missing.Error(), execHudModelModule) ||
		errors.Is(missing, fs.ErrNotExist) != errors.Is(embeddedErr, fs.ErrNotExist) {
		t.Fatalf("missing model optionality: live=%v, embedded=%v", missing, embeddedErr)
	}
	// Exercise both build states without relying on which modules Go embedded.
	for _, built := range []bool{false, true} {
		_, err := readGeneratedAsset(root, execHudModelModule, func(string) ([]byte, error) {
			if built {
				return []byte("window.WsExecHudModel = {};"), nil
			}
			return nil, fs.ErrNotExist
		})
		if err == nil || errors.Is(err, fs.ErrNotExist) == built {
			t.Fatalf("built=%t missing model error = %v", built, err)
		}
	}
	previous := wsdevassets.Current()
	t.Cleanup(func() { wsdevassets.Swap(previous.Root) })
	read := readWithWordNavFor(wsdevassets.Swap(root), func(name string) ([]byte, error) {
		t.Fatalf("generated model must not use the classic asset reader: %s", name)
		return nil, nil
	})
	got, readErr := read(execHudModelModule)
	if len(got) != 0 || (readErr == nil) != errors.Is(embeddedErr, fs.ErrNotExist) {
		t.Fatalf("missing dev model reader: embedded=%v, read=%v, bytes=%d", embeddedErr, readErr, len(got))
	}
	for _, body := range []string{"window.WsExecHudModel = {}; // first", "window.WsExecHudModel = {}; // rebuilt"} {
		if err := writeLiveAsset(t, filepath.Join(gen, execHudModelModule), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := generatedAssetFrom(root, execHudModelModule); err != nil || string(got) != body {
			t.Fatalf("dev model = %q, %v; want %q", got, err, body)
		}
		// Generated modules are cached per snapshot; a rebuild publishes a fresh one.
		read = readWithWordNavFor(wsdevassets.Swap(root), nil)
		if got, err := read(execHudModelModule); err != nil || string(got) != body {
			t.Fatalf("classic reader model = %q, %v; want %q", got, err, body)
		}
	}
}

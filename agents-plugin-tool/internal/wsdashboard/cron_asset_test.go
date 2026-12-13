package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestReadWithWordNavServesCronCapsuleModel verifies that the optional
// classic cron capsule model reads from the generated assets: an unbuilt
// checkout serves it empty without reaching static asset reads, and a dev
// root serves the compiled script.
func TestReadWithWordNavServesCronCapsuleModel(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, cronCapsuleModelModule)
	assertMissingGeneratedModule(t, cronCapsuleModelModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(cronCapsuleModelModule)
	assertMissingOptionalModuleRead(t, cronCapsuleModelModule, got, readErr)

	const body = "window.WsCronCapsuleModel = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, cronCapsuleModelModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(cronCapsuleModelModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", cronCapsuleModelModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", cronCapsuleModelModule, seen)
	}
}

// TestCronCapsuleModelShipsAheadOfAdapter verifies that the mention bundle,
// which loads before the main dashboard script, defines the model, and that
// the main script (holding dashboard-cron.js) consumes it without defining it.
func TestCronCapsuleModelShipsAheadOfAdapter(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, cronCapsuleModelModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + cronCapsuleModelModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !strings.Contains(string(raw), "WsCronCapsuleModel =") {
		t.Fatalf("%s missing classic global export WsCronCapsuleModel", cronCapsuleModelModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.MentionScript), "WsCronCapsuleModel =") {
		t.Fatal("MentionScript must define WsCronCapsuleModel for the cron capsule adapter")
	}
	main := string(assets.data.InlineScript)
	if !strings.Contains(main, "window.WsCronCapsuleModel") || strings.Contains(main, "WsCronCapsuleModel =") {
		t.Fatal("the dashboard script must consume, not define, WsCronCapsuleModel")
	}
}

// TestCronAdapterTicksOnlyThroughALease: the capsule's 1 Hz ETA refresh is an
// activity-lease interval, never a raw page timer that keeps firing in a
// hidden or shell-paused frame.
func TestCronAdapterTicksOnlyThroughALease(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("assets", "dashboard-cron.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, call := range []string{"window.setInterval(", " setInterval(", "(setInterval(", "requestAnimationFrame("} {
		if strings.Contains(src, call) {
			t.Fatalf("dashboard-cron.js schedules through %q instead of its activity lease", strings.TrimSpace(call))
		}
	}
	if !strings.Contains(src, "wsActivityLease") || !strings.Contains(src, "meta.lease.setInterval(") {
		t.Fatal("dashboard-cron.js must run its ETA tick as a wsActivityLease interval")
	}
}

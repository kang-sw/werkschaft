package wsdashboard

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestSessionControlsAssetDevRoot(t *testing.T) {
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
	read := func(revision uint64) ([]byte, error) {
		snap := &wsdevassets.Snapshot{Root: root, Revision: revision}
		return readWithWordNavFor(snap, func(name string) ([]byte, error) {
			t.Fatalf("generated module reached static reader: %s", name)
			return nil, nil
		})(sessionControlsModule)
	}

	// A missing live module cannot fall back to an embedded copy. Only a
	// checkout missing both builds can omit the optional fragment.
	raw, err := read(0)
	assertMissingOptionalModuleRead(t, sessionControlsModule, raw, err)

	const script = "window.WsSessionControls = {};\n"
	if err := os.WriteFile(filepath.Join(gen, sessionControlsModule), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, sessionControlsModule); err != nil || string(raw) != script {
		t.Fatalf("generatedAssetFrom = %q, %v", raw, err)
	}
	if raw, err := read(1); err != nil || string(raw) != script {
		t.Fatalf("live module = %q, %v", raw, err)
	}
}

func TestSessionControlsAssetBundle(t *testing.T) {
	bridge := slices.Index(dashboardScriptFiles, sessionControlsModule)
	if bridge < 0 || bridge+1 != slices.Index(dashboardScriptFiles, "dashboard-whiteboard-only.js") {
		t.Fatal("session controls must load immediately before the whiteboard adapter")
	}
	raw, err := embeddedDashboardAsset(sessionControlsModule)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := readDashboardSource(embeddedDashboardAsset, "dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	if generatedModuleOptional(sessionControlsModule) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		if len(raw) != 0 {
			t.Fatal("expected empty session controls fragment without a frontend build")
		}
		return
	}
	if !bytes.Contains(raw, []byte("window.WsSessionControls =")) || !bytes.Contains(bundle, raw) {
		t.Fatal("dashboard script missing the session controls classic build")
	}
}

func TestPreRouterSessionControlsTemplateContract(t *testing.T) {
	tmpl, err := embeddedDashboardAsset("dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{{if or .WhiteboardCapable .PreRouterCapable}}`,
		`{{if .PreRouterCapable}} data-pre-router="{{if .UserMessagePreRouter}}1{{else}}0{{end}}"{{if gt .UserMessagePreRouterRev 0}} data-pre-router-rev="{{.UserMessagePreRouterRev}}"{{end}}{{end}}`,
	} {
		if !bytes.Contains(tmpl, []byte(want)) {
			t.Fatalf("dashboard.tmpl missing pre-router contract %q", want)
		}
	}
	if bytes.Count(tmpl, []byte("data-pre-router=")) < 2 {
		t.Fatal("dashboard.tmpl must emit data-pre-router on both the trigger and convlive frame")
	}
}

package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// snapshotSource supplies complete live inputs, including every generated module
// carried by this test binary. No frontend build is assumed in a clean checkout.
func snapshotSource(t *testing.T, marker string) *wsdevassets.Root {
	t.Helper()
	dir := t.TempDir()
	for _, item := range []struct{ dst, src string }{
		{filepath.Join(dir, devAssetDir), "assets"},
		{filepath.Join(dir, "internal/wswhiteboard/assets"), "../wswhiteboard/assets"},
	} {
		if err := os.MkdirAll(filepath.Dir(item.dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(item.dst, os.DirFS(item.src)); err != nil {
			t.Fatal(err)
		}
	}
	appendSource := func(rel, text string) {
		path := filepath.Join(dir, rel)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, []byte(text)...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	appendSource(devAssetDir+"/dashboard.tmpl", "\n{{define \"snapshot-marker\"}}dashboard-"+marker+"{{end}}")
	appendSource("internal/wswhiteboard/assets/page.css", "\n/*whiteboard-"+marker+"*/")
	root, err := wsdevassets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDashboardMixedGenerationAssets(t *testing.T) {
	a, b := snapshotSource(t, "A"), snapshotSource(t, "B")
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	captured := wsdevassets.Swap(a)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var assets *dashboardAssets
	var buildErr error
	dashboardBuildHook = func(snap *wsdevassets.Snapshot) {
		if snap != captured {
			return
		}
		close(entered)
		<-release
	}
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		<-done
		dashboardBuildHook = nil
	})
	go func() {
		defer close(done)
		assets, buildErr = loadDashboardAssetsFor(wsdevassets.Current())
	}()
	wstestutil.WaitSignal(t, "dashboard captured tree A before reads", entered)
	wsdevassets.Swap(b)
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "captured dashboard build completed", done)
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	var marker bytes.Buffer
	if err := assets.tmpl.ExecuteTemplate(&marker, "snapshot-marker", nil); err != nil {
		t.Fatal(err)
	}
	if marker.String() != "dashboard-A" {
		t.Fatalf("dashboard mixed generations: %q", marker.String())
	}
	css := string(assets.data.WhiteboardCSS)
	if !strings.Contains(css, "whiteboard-A") || strings.Contains(css, "whiteboard-B") {
		t.Fatal("inlined whiteboard assets did not use captured tree A")
	}
}

func TestDashboardInactiveAssetsNoLiveReads(t *testing.T) {
	wsdevassets.Revert()
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	b, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("inactive loader did not reuse its embedded pointer")
	}
	if reads.Load() != 0 {
		t.Fatalf("inactive live reads=%d", reads.Load())
	}
}

func TestInsightsReportRuntimePinnedEmbedded(t *testing.T) {
	root := snapshotSource(t, "report")
	path := filepath.Join(root.Dir(), devAssetDir, generatedAssetDir, insightsReportRuntimeModule)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("live-report-marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	expected, _ := generatedAssetFor(wsdevassets.Embedded(), insightsReportRuntimeModule)
	if got := insightsReportRuntime(); !bytes.Equal(got, expected) {
		t.Fatal("report runtime followed live source")
	}
	if reads.Load() != 0 {
		t.Fatalf("report runtime made %d live reads", reads.Load())
	}
}

func TestGeneratedAssetMissingLiveModuleRequired(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(dir, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A stubbed embedded provider covers both built and unbuilt test binaries.
	embedded := func(name string) ([]byte, error) {
		if name == "carried.mjs" {
			return []byte("embedded"), nil
		}
		return nil, fs.ErrNotExist
	}
	_, err = readGeneratedAsset(root, "carried.mjs", embedded)
	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "carried.mjs") {
		t.Fatalf("required live module failure=%v", err)
	}
	if _, _, err = liveFrontendModule("carried", nil, err); err == nil {
		t.Fatal("hash helper swallowed live module failure")
	}
	if _, err = readGeneratedAsset(root, "optional.mjs", embedded); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("module absent from both should remain optional: %v", err)
	}
}

func TestGeneratedAssetMissingLiveModuleFailsDashboardBuild(t *testing.T) {
	root := snapshotSource(t, "missing")
	// Discover actual embedded modules rather than assuming the frontend was built.
	modules, err := fs.Glob(generatedFS, "assets/generated/*.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range modules {
		name := filepath.Base(path)
		// This module is unconditionally requested by dashboard assembly.
		if name != macWordNavModule {
			continue
		}
		if err := os.Remove(filepath.Join(root.Dir(), devAssetDir, generatedAssetDir, name)); err != nil {
			t.Fatal(err)
		}
		wsdevassets.Swap(root)
		t.Cleanup(func() { wsdevassets.Revert() })
		_, err := loadDashboardAssets()
		if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), name) {
			t.Fatalf("missing carried module did not fail dashboard build: %v", err)
		}
		return
	}
	// With no embedded build, primitive coverage above establishes required-module
	// behavior; the real page must preserve optional checkout behavior.
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	if _, err := loadDashboardAssets(); err != nil {
		t.Fatal(err)
	}
}

// generatedModuleOptional describes this binary, including Go-only builds.
func generatedModuleOptional(name string) bool {
	_, err := generatedAssetFrom(nil, name)
	return errors.Is(err, fs.ErrNotExist)
}

func assertMissingGeneratedModule(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), name) || errors.Is(err, fs.ErrNotExist) != generatedModuleOptional(name) {
		t.Fatalf("missing live %s error=%v, optional=%t", name, err, generatedModuleOptional(name))
	}
}

func assertMissingOptionalModuleRead(t *testing.T, name string, got []byte, err error) {
	t.Helper()
	if got != nil || (err == nil) != generatedModuleOptional(name) || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing optional read %s = %q, %v; embedded optional=%t", name, got, err, generatedModuleOptional(name))
	}
}

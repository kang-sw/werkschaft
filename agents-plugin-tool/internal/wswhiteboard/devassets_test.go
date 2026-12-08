package wswhiteboard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// devTree copies the embedded asset directories into a temp source root and
// turns dev assets on over it for the test. The returned function resolves a
// path under the whiteboard asset directory.
func devTree(t *testing.T) func(name string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wb := filepath.Join(root, "internal", "wswhiteboard", "assets")
	for _, dir := range []string{filepath.Dir(wb), filepath.Join(root, "internal", "wsdashboard")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.CopyFS(wb, os.DirFS("assets")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "internal", "wsdashboard", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := wsdevassets.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(src)
	t.Cleanup(func() { wsdevassets.Revert() })
	return func(name string) string { return filepath.Join(wb, name) }
}

func writeLiveAsset(t *testing.T, path string, raw []byte, mode os.FileMode) error {
	t.Helper()
	snap := wsdevassets.Current()
	if snap.Root != nil {
		dir, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		path = filepath.Join(dir, filepath.Base(path))
	}
	if err := os.WriteFile(path, raw, mode); err != nil {
		return err
	}
	if snap.Root != nil && strings.HasPrefix(canonicalAssetPath(path), snap.Root.Dir()+string(filepath.Separator)) {
		wstestutil.WaitSignal(t, "whiteboard asset edit published", snap.Changed())
	}
	return nil
}

func canonicalAssetPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	missing := []string{}
	for current := abs; ; {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved
		}
		parent := filepath.Dir(current)
		if parent == current {
			return abs
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func editAsset(t *testing.T, path, old, repl string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		t.Fatalf("%s lacks %q", path, old)
	}
	if err := writeLiveAsset(t, path, []byte(strings.Replace(string(raw), old, repl, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func devView() View {
	return BuildView(sampleState(), ViewInput{Layout: LayoutFull})
}

func TestDevAssetsOffServesEmbeddedRegions(t *testing.T) {
	embedded, err := RenderRegions(devView())
	if err != nil {
		t.Fatal(err)
	}
	devTree(t)
	// An untouched copy renders byte for byte what the embedded assets do.
	dev, err := RenderRegions(devView())
	if err != nil {
		t.Fatal(err)
	}
	if string(dev.Board) != string(embedded.Board) || string(dev.Panels) != string(embedded.Panels) {
		t.Error("dev assets over an unchanged tree render differently from the embedded copy")
	}
	wsdevassets.Revert()
	if again, _ := RenderRegions(devView()); string(again.Board) != string(embedded.Board) || string(again.Panels) != string(embedded.Panels) {
		t.Error("turning dev assets off does not restore the embedded page")
	}
}

func TestDevAssetsShowEditsOnTheNextRender(t *testing.T) {
	path := devTree(t)

	editAsset(t, path("page.css"), "{", "{/*devcss1*/")
	assets, err := PageAssets()
	if err != nil || !strings.Contains(string(assets.CSS), "devcss1") {
		t.Fatalf("a css edit is not served: %v", err)
	}

	editAsset(t, path("page-sticky.css"), "{", "{/*devcssfragment*/")
	assets, err = PageAssets()
	if err != nil || !strings.Contains(string(assets.CSS), "devcssfragment") {
		t.Fatalf("a css fragment edit is not served: %v", err)
	}

	editAsset(t, path("page-board.tmpl"), `{{define "board-shell"}}`, `{{define "board-shell"}}<i>devboard</i>`)
	regions, err := RenderRegions(devView())
	if err != nil || !strings.Contains(string(regions.Board), "<i>devboard</i>") {
		t.Fatalf("a template edit is not served: %v", err)
	}
	for _, lang := range []string{"ko", "en"} {
		v := devView()
		v.Lang = lang
		if r, err := RenderRegions(v); err != nil || !strings.Contains(string(r.Board), "devboard") {
			t.Errorf("lang %q misses the template edit: %v", lang, err)
		}
	}
}

func TestDevAssetsReportABrokenTemplateAndRecover(t *testing.T) {
	path := devTree(t)
	good, err := os.ReadFile(path("page.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLiveAsset(t, path("page.tmpl"), []byte(`{{define "board"}}{{if}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderRegions(devView()); err == nil {
		t.Error("a broken template rendered regions")
	}
	if err := writeLiveAsset(t, path("page.tmpl"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderRegions(devView()); err != nil {
		t.Errorf("the fixed template still fails: %v", err)
	}
}

func TestDevAssetsRequireStyleFragments(t *testing.T) {
	path := devTree(t)
	for _, name := range pageStyleFiles {
		raw, err := os.ReadFile(path(name))
		if err != nil {
			t.Fatal(err)
		}
		snap := wsdevassets.Current()
		if err := os.Remove(path(name)); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "style fragment removal published", snap.Changed())
		_, assetErr := PageAssets()
		_, pageErr := RenderRegions(devView())
		if err := writeLiveAsset(t, path(name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if assetErr == nil || pageErr == nil {
			t.Errorf("missing fragment %s served assets or a page: %v, %v", name, assetErr, pageErr)
		}
	}
}

func TestDevAssetsRefuseASymlinkOutTheRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	path := devTree(t)
	outside := filepath.Join(t.TempDir(), "evil.css")
	if err := writeLiveAsset(t, outside, []byte("evil{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path("page.css")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path("page.css")); err != nil {
		t.Fatal(err)
	}
	if assets, err := PageAssets(); err == nil {
		t.Errorf("a symlinked asset outside the root was served: %q", assets.CSS)
	}
}

func TestDevAssetsKeepMermaidEmbedded(t *testing.T) {
	name, data := MermaidAsset()
	devTree(t)
	if n, d := MermaidAsset(); n != name || len(d) != len(data) {
		t.Error("dev assets changed the mermaid asset")
	}
}

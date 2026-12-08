package wsdashboard

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// devSource copies both embedded asset directories into a temp source root
// and turns dev assets on over it for the test. The returned function
// resolves a dashboard asset path. Dev assets are process-level: these tests
// never run in parallel.
func devSource(t *testing.T) (dashboard func(name string) string, whiteboard func(name string) string) {
	t.Helper()
	if testing.Short() {
		t.Skip("copies and rebuilds the dashboard and whiteboard asset trees")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dash := filepath.Join(root, "internal", "wsdashboard", "assets")
	wb := filepath.Join(root, "internal", "wswhiteboard", "assets")
	for _, c := range []struct{ dst, src string }{{dash, "assets"}, {wb, filepath.Join("..", "wswhiteboard", "assets")}} {
		if err := os.MkdirAll(filepath.Dir(c.dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(c.dst, os.DirFS(c.src)); err != nil {
			t.Fatal(err)
		}
	}
	src, err := wsdevassets.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(src)
	t.Cleanup(func() { wsdevassets.Revert() })
	return func(name string) string { return filepath.Join(dash, name) }, func(name string) string { return filepath.Join(wb, name) }
}

// writeLiveAsset waits for publication, rather than assuming scheduler speed
// between a save and its asynchronous source notification.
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
		wstestutil.WaitSignal(t, "live source edit published", snap.Changed())
	}
	return nil
}

func removeLiveAsset(t *testing.T, path string) error {
	t.Helper()
	snap := wsdevassets.Current()
	if snap.Root != nil {
		dir, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		path = filepath.Join(dir, filepath.Base(path))
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	if snap.Root != nil && strings.HasPrefix(canonicalAssetPath(path), snap.Root.Dir()+string(filepath.Separator)) {
		wstestutil.WaitSignal(t, "live source removal published", snap.Changed())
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

func editFile(t *testing.T, path, old, repl string) {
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

func TestDevAssetsOffServesTheEmbeddedPages(t *testing.T) {
	if testing.Short() {
		t.Skip("compares embedded assets with a rebuilt dev asset tree")
	}
	f := startPageFixture(t)
	_, session := get(t, f.base+"/s/livesession")
	if strings.Contains(session, "devmark") {
		t.Fatal("embedded page carries the dev marker")
	}
	dash, _ := devSource(t)
	editFile(t, dash("dashboard.css"), "{", "{/*devmark*/")
	if _, body := get(t, f.base+"/s/livesession"); !strings.Contains(body, "devmark") {
		t.Fatal("dev assets on did not serve the edit")
	}
	wsdevassets.Revert()
	if _, body := get(t, f.base+"/s/livesession"); strings.Contains(body, "devmark") {
		t.Error("turning dev assets off still serves the working tree")
	}
}

func TestDevAssetsReportABrokenTemplateAndRecover(t *testing.T) {
	dash, _ := devSource(t)
	f := startPageFixture(t)
	// Race measurements put recovery at 645–673 ms: both the regions and
	// the page rebuild dev assets (278–291 ms per build). This is rendering,
	// not a health probe. Bound the real loopback requests by the test's
	// deadline, not the health client's unrelated 500 ms performance budget.
	client := testClient()
	client.Timeout = 0
	t.Cleanup(client.CloseIdleConnections)
	ctx := context.Background()
	if deadline, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	requestFrame := func(method, host string) (*http.Response, string) {
		req, err := http.NewRequestWithContext(ctx, method, f.base+"/s/livesession?frame=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			req.Host = host
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(body)
	}
	path := dash("dashboard.tmpl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLiveAsset(t, path, []byte(`{{define "r-head"}}{{if}}{{end}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Even with broken dev assets, the real server must reject an untrusted
	// Host and route a disallowed method before attempting to render.
	if resp, body := requestFrame(http.MethodGet, "untrusted.example"); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "forbidden host") {
		t.Errorf("an untrusted host served %d: %s, want 403 with forbidden host", resp.StatusCode, body)
	}
	if resp, _ := requestFrame(http.MethodPost, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a framed POST served %d, want 405", resp.StatusCode)
	}
	if resp, body := requestFrame(http.MethodGet, ""); resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "render failed") {
		t.Errorf("a broken template served %d: %s, want 500 with render failed", resp.StatusCode, body)
	}
	if err := writeLiveAsset(t, path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	resp, body := requestFrame(http.MethodGet, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `data-region="board"`) {
		t.Errorf("the fixed template did not recover: %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != sessionPageCSP(true) {
		t.Errorf("recovered frame CSP = %q, want %q", got, sessionPageCSP(true))
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("recovered frame X-Frame-Options = %q, want SAMEORIGIN", got)
	}
}

func TestDevAssetsRequireSourceFragments(t *testing.T) {
	f := startPageFixture(t)
	for _, source := range []struct {
		name  string
		board bool
	}{{"dashboard-board.js", false}, {"dashboard-board.css", false}, {"page-sticky.css", true}} {
		dash, wb := devSource(t)
		path := dash(source.name)
		if source.board {
			path = wb(source.name)
		}
		snap := wsdevassets.Current()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "source fragment removal published", snap.Changed())
		code, _ := get(t, f.base+"/s/livesession")
		if code != http.StatusInternalServerError {
			t.Errorf("missing initial fragment %s served status %d, want 500", path, code)
		}
	}
}

func TestDevAssetsRefuseASymlinkOutTheRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	dash, _ := devSource(t)
	f := startPageFixture(t)
	outside := filepath.Join(t.TempDir(), "evil.css")
	if err := writeLiveAsset(t, outside, []byte("evil{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dash("dashboard.css")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dash("dashboard.css")); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, f.base+"/s/livesession")
	if code == http.StatusOK || strings.Contains(body, "evil{}") {
		t.Errorf("a symlinked asset outside the root was served: %d", code)
	}
}

func TestEnableDevAssets(t *testing.T) {
	t.Cleanup(func() { wsdevassets.Revert() })
	if root, err := EnableDevAssets(""); root != nil || err != nil {
		t.Errorf("empty source = %v, %v; want off", root, err)
	}
	if wsdevassets.Current().Root != nil {
		t.Error("an empty source turned dev assets on")
	}
	if _, err := EnableDevAssets(filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), DevSourceEnv) {
		t.Errorf("a missing source root = %v, want an error naming %s", err, DevSourceEnv)
	}
	if wsdevassets.Current().Root != nil {
		t.Error("a failed enable left dev assets on")
	}
	root, err := EnableDevAssets("../..")
	if err != nil || root == nil || wsdevassets.Current().Root == nil {
		t.Fatalf("the real source root = %v, %v", root, err)
	}
	var log strings.Builder
	LogDevAssets(&log, root)
	if !strings.Contains(log.String(), root.Dir()) {
		t.Errorf("log line lacks the root: %q", log.String())
	}
}

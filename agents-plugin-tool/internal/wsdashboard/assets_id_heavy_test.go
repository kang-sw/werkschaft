//go:build heavy

package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestAssetIDFollowsAssetContent pins the identity's input: the same assets
// give the same identity on every build, and a changed script, stylesheet,
// or template gives another.
func TestAssetIDFollowsAssetContent(t *testing.T) {
	if testing.Short() {
		t.Skip("rebuilds the embedded dashboard and hashes each asset probe")
	}
	build := func(read func(string) ([]byte, error)) *dashboardAssets {
		t.Helper()
		a, err := buildDashboardAssets(wsdevassets.Embedded(), read)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	base := build(embeddedDashboardAsset).data.ID
	if again := build(embeddedDashboardAsset).data.ID; base == "" || again != base {
		t.Fatalf("the same assets gave identities %q and %q", base, again)
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a.data.ID != base {
		t.Errorf("the embedded assets' identity %q differs from a rebuild's %q", a.data.ID, base)
	}
	for _, name := range []string{"dashboard-ticks.js", "dashboard-motion.css", "tracker-items.css", "usage-charts.js", "memo-markdown.js", "memo.js", "dashboard.tmpl"} {
		if build(editedEmbeddedAssets(map[string]string{name: "\n/*edit*/"})).data.ID == base {
			t.Errorf("an edit to %s keeps the identity", name)
		}
	}

	names := append([]string{}, dashboardScriptFiles...)
	names = append(names, dashboardStyleFiles...)
	names = append(names, trackerStyleFiles...)
	names = append(names, usageScriptFiles...)
	names = append(names, "dashboard.tmpl", "rail.js", "shell.js", "memo-markdown.js", "memo.js", "memo.css", "usage.css")
	// Generated modules bypass the injected reader. Exercise them in the live tree.
	embedded := names[:0]
	edits := make(map[string]string)
	for _, name := range names {
		if !generatedModuleName.MatchString(name) {
			edits[name] = assetIDProbe(len(embedded))
			embedded = append(embedded, name)
		}
	}
	read := editedEmbeddedAssets(edits)
	checkAssetIDProbes(t, build(read), read, embedded)
	t.Logf("checked %d embedded assets", len(embedded))
}

func editedEmbeddedAssets(edits map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		raw, err := embeddedDashboardAsset(name)
		if err != nil {
			return nil, err
		}
		if edit, ok := edits[name]; ok {
			raw = append(bytes.Clone(raw), edit...)
		}
		return raw, nil
	}
}

func TestDevAssetsIDFollowsEverySourceFragment(t *testing.T) {
	dash, wb := devSource(t)
	base, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, files := range [][]string{dashboardScriptFiles, dashboardStyleFiles, trackerStyleFiles} {
		for _, name := range files {
			paths = append(paths, devFragmentPath(dash, wb, name))
		}
	}
	whiteboard, err := filepath.Glob(wb("page*.css"))
	if err != nil || len(whiteboard) == 0 {
		t.Fatalf("whiteboard stylesheet sources: %v, %v", whiteboard, err)
	}
	paths = append(paths, whiteboard...)

	// Exercise real publication, invalidation and restore for each live category.
	for _, path := range []string{
		dash("dashboard-ticks.js"), dash("dashboard-motion.css"), dash("tracker-items.css"),
		devFragmentPath(dash, wb, "lock-pool-classic.mjs"), whiteboard[0],
	} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := writeLiveAsset(t, path, raw, 0o644); err != nil {
					t.Fatal(err)
				}
			}()
			if err := writeLiveAsset(t, path, append(append([]byte{}, raw...), "\n/*fragment edit*/"...), 0o644); err != nil {
				t.Fatal(err)
			}
			a, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			if err := wsdevassets.Current().BuildError(); err != nil {
				t.Fatal(err)
			}
			if a.data.ID == base.data.ID {
				t.Errorf("an edit to %s keeps the identity", path)
			}
		})
	}

	// The fixture owns this temporary tree, so leave the batch in place until cleanup.
	before := wsdevassets.Current()
	for i, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, assetIDProbe(i)...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "marked live assets published", before.Changed())
	snap := wsdevassets.Current()
	marked, err := loadDashboardAssetsFor(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.BuildError(); err != nil {
		t.Fatal(err)
	}
	checkAssetIDProbes(t, marked, func(name string) ([]byte, error) {
		return snap.Root.ReadFile(devAssetDir + "/" + name)
	}, paths)
	t.Logf("checked %d live source fragments", len(paths))
}

func assetIDProbe(i int) string {
	return fmt.Sprintf("\n/* ws-asset-id-probe-%03d */\n", i)
}

func checkAssetIDProbes(t *testing.T, a *dashboardAssets, read func(string) ([]byte, error), names []string) {
	t.Helper()
	source := dashboardTemplateSource(func(name string) string {
		raw, err := read(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(raw)
	})
	payload := dashboardAssetIDPayload(a.data, source)
	if got := hashDashboardAssetIDPayload(payload); got != a.data.ID {
		t.Fatalf("marked payload hashes to %q, built ID is %q", got, a.data.ID)
	}

	// JSON escapes the surrounding newlines. Change every copy of the comment
	// for one input at a time, reusing a single payload-sized scratch buffer.
	scratch := make([]byte, len(payload))
	for i, name := range names {
		token := []byte(strings.TrimSpace(assetIDProbe(i)))
		copy(scratch, payload)
		offset := bytes.Index(scratch, token)
		if offset < 0 {
			t.Errorf("%s: missing %q in asset ID payload", name, token)
			continue
		}
		for rest := scratch; offset >= 0; offset = bytes.Index(rest, token) {
			rest[offset+len("/* ")] = 'W'
			rest = rest[offset+len(token):]
		}
		if hashDashboardAssetIDPayload(scratch) == a.data.ID {
			t.Errorf("changing the probe for %s keeps the identity", name)
		}
	}
}

// devFragmentPath maps a logical dashboard fragment name to the dev-tree file
// a live build reads: wb/* fragments come from the whiteboard assets, and
// compiled modules from the generated module directory (pages.go).
func devFragmentPath(dash, wb func(string) string, name string) string {
	if rest, ok := strings.CutPrefix(name, "wb/"); ok {
		return wb(rest)
	}
	if generatedModuleName.MatchString(name) {
		return dash(generatedAssetDir + "/" + name)
	}
	return dash(name)
}

// A whiteboard fragment is shared by the inline page and the external frame
// stylesheet. Its content must reach both the reload identity and the URL.
func TestWhiteboardFragmentChangesFrameAsset(t *testing.T) {
	_, wb := devSource(t)
	f := startPageFixture(t)
	base, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(wb("page*.css"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("whiteboard stylesheet sources: %v, %v", paths, err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := writeLiveAsset(t, path, raw, 0o644); err != nil {
					t.Error(err)
				}
			})
			const marker = "\n/* whiteboard cache identity regression */\n"
			if err := writeLiveAsset(t, path, append(append([]byte(nil), raw...), marker...), 0o644); err != nil {
				t.Fatal(err)
			}
			changed, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			name := changed.data.FrameWhiteboardFile
			if changed.data.ID == base.data.ID || name == base.data.FrameWhiteboardFile {
				t.Fatalf("whiteboard edit did not change asset ID and frame URL: %q, %q", changed.data.ID, name)
			}
			css := string(changed.data.WhiteboardCSS)
			sum := sha256.Sum256([]byte(css))
			if want := "dashboard-" + hex.EncodeToString(sum[:12]) + ".css"; name != want || !strings.Contains(css, marker) {
				t.Fatalf("frame stylesheet name/content = %q; want %q and marker", name, want)
			}
			request := func(target string) *http.Request {
				r := authRequest(http.MethodGet, target, "")
				r.Host = fmt.Sprintf("127.0.0.1:%d", f.d.Endpoint().Port)
				r.AddCookie(authCookie(t, f.d))
				return r
			}
			page := authServe(f.d, request("/s/livesession?frame=1"))
			if page.Code != http.StatusOK || dataAssets(t, page.Body.String()) != changed.data.ID || !strings.Contains(page.Body.String(), `<link rel="stylesheet" href="/s/`+name+`">`) {
				t.Fatalf("frame did not reference updated identity and stylesheet: status %d", page.Code)
			}
			asset := authServe(f.d, request("/s/"+name))
			if asset.Code != http.StatusOK || asset.Body.String() != css || asset.Header().Get("Content-Type") != "text/css; charset=utf-8" || asset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || asset.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("frame stylesheet response: status %d, headers %v", asset.Code, asset.Header())
			}
		})
	}
}

// TestDevAssetsIDFollowsTheServedFiles pins dev assets: the identity follows
// the files on disk, so a page and the stream it opens agree while nothing
// changed (no reload) and disagree once a file did (one reload).
func TestDevAssetsIDFollowsTheServedFiles(t *testing.T) {
	dash, _ := devSource(t)
	f := startPageFixture(t)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	before := dataAssets(t, page)
	if before == "" {
		t.Fatal("the dev page carries no data-assets")
	}
	if got := firstAssets(t, f.base+"/s/livesession/events"); got != before {
		t.Fatalf("unchanged dev files: the stream names %q, the page %q", got, before)
	}
	editFile(t, dash("dashboard.js"), "(function", "/*devid*/(function")
	stream := firstAssets(t, f.base+"/s/livesession/events")
	if stream == before {
		t.Fatal("a script edit keeps the dev identity")
	}
	_, page = get(t, f.base+"/s/livesession?frame=1")
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	_, script := get(t, f.base+"/s/"+a.data.ScriptFile)
	if !strings.Contains(page, a.data.ScriptFile) || !strings.Contains(script, "/*devid*/") || dataAssets(t, page) != stream {
		t.Errorf("the reloaded dev page carries %q, the stream %q", dataAssets(t, page), stream)
	}
}

//go:build browser

package wsdashboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestRouterStackBrowser loads the served session page and swaps to another
// hosted Lead of the same frame kind. The driver controls only transport and
// settlement order. Set WS_ROUTER_CAPTURE_DIR to compare the Korean fixtures.
func TestRouterStackBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the dashboard listener and Chromium")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	sandboxHome(t, t.TempDir())
	for _, key := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	if _, err := generatedAssetFrom(nil, routerStackModule); err != nil {
		t.Fatalf("run node frontend/build.mjs before the browser test: %v", err)
	}

	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Config = settingsTestBackend(t)
	})
	addLivePeer(t, f.pageFixture)
	reg, err := ReadRegistration(f.dir, "livepeer")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "second hosted Lead", func() (bool, string) {
		peer, ok := f.d.Index().Session("livepeer")
		return ok && peer.Hosted, "livepeer registration not yet hosted"
	})

	t.Setenv("WS_ROUTER_RICH_FIXTURE", writeRouterRichFixture(t, f.dir))

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/router-stack.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("router stack browser: %v", err)
	}
}

// writeRouterRichFixture renders a tall interactive router answer through
// the production renderer and hands the plain and rendered forms to node.
func writeRouterRichFixture(t *testing.T, root string) string {
	t.Helper()
	details := strings.Repeat("<p>세부 단락: 긴 상세 내용이 프레임 높이를 키웁니다.</p>", 48)
	answer := "리치 답변 도입부입니다.\n\n" +
		`<ws:view key="rich" state="tab=overview">` +
		`<v:tabs state="tab"><v:tab value="overview" label="Overview" /><v:tab value="details" label="Details" /></v:tabs>` +
		`<v:when expr="tab == overview"><p>짧은 개요</p></v:when>` +
		`<v:when expr="tab == details">` + details + `</v:when>` +
		"</ws:view>\n\n마무리 문단입니다."
	html := RenderRouterAnswer(root, "livesession", "rich-1", answer)
	if !strings.Contains(html, "doc-frame") || !strings.Contains(html, "data-srcdoc=") {
		t.Fatalf("router answer did not render a doc-frame: %s", html)
	}
	raw, err := json.Marshal(map[string]string{"answer": answer, "html": html})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "router-rich.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

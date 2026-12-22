//go:build browser

package wsdashboard

import (
	"os/exec"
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

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/router-stack.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("router stack browser: %v", err)
	}
}

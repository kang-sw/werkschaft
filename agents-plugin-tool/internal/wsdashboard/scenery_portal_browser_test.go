//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestSceneryPortalBrowser verifies persistent shell GPU ownership, bridge input,
// first paint, clipping, overlay yield and the unframed local lifecycle in Chromium.
func TestSceneryPortalBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium scenery portal acceptance")
	}
	f, _ := startGalleryFixture(t)
	addLivePeer(t, f)
	// Same frame kind permits a genuine A -> B -> A fragment swap.
	peer, _ := f.d.Index().Session("livepeer")
	peer.Harness = "pi"
	if err := WriteRegistration(f.dir, peer.Registration); err != nil {
		t.Fatal(err)
	}
	// Keep livepeer live across the full SwiftShader run, matching startGalleryFixture's livesession TTL.
	writeSnapshot(t, f.dir, "livepeer", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	f.d.Index().Refresh()
	// Render the supported unframed session variant directly. The normal
	// ?frame=1 route intentionally redirects a top-level window to its shell.
	r := httptest.NewRequest(http.MethodGet, f.base+"/s/livesession?frame=1", nil)
	page, pr, status := f.d.framedPage(r, "livesession")
	if status != 0 {
		t.Fatalf("standalone fixture: status %d", status)
	}
	page.Frame = false
	page.regions = pr.regions
	html, err := renderSessionPageData(page)
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := url.Parse(f.base)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	standalone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/s/livesession" {
			writeHTML(w, html)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(standalone.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/scenery-portal.browser.cjs", f.base, standalone.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium scenery portal: %v", err)
	}
}

//go:build browser

package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestTasksPanelBrowser uses the registered adapter, assembled shell, local
// gallery store and two restricted viewers. Only telemetry is intercepted.
func TestTasksPanelBrowser(t *testing.T) {
	for _, scenario := range []string{"render", "visibility"} {
		t.Run(scenario, func(t *testing.T) { runTasksPanelBrowser(t, scenario) })
	}
}

func runTasksPanelBrowser(t *testing.T, scenario string) {
	wstestutil.RequirePlaywright(t)
	for _, name := range []string{globalDockingModule, tasksPanelModule} {
		if raw, err := generatedAssetFrom(nil, name); err != nil || len(raw) == 0 {
			t.Fatalf("build frontend first (%s, %d bytes, %v)", name, len(raw), err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, lanMode, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	const history = "histsession"
	register(t, f.dir, history, f.project, time.Now().Add(-time.Hour))
	f.src.setPage(history, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "archived board")})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, history)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "saved prompt"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "archive indexed", func() (bool, string) {
		_, found := f.d.Index().Session(history)
		return found, history
	})

	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := r.Clone(r.Context())
		req.RemoteAddr = "198.51.100.10:54321"
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
		f.d.Handler().ServeHTTP(w, req)
	}))
	t.Cleanup(remote.Close)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/tasks-panel.browser.cjs", f.base, remote.URL, scenario).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Tasks panel: %v", err)
	}
}

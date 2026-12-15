//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestComposerAttachBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	pages := map[string]string{}
	for _, capable := range []bool{false, true} {
		snap := liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})
		snap.Usage = &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(10000), Window: 200000}}
		v := buildSessionView(pageInputs{Session: liveSession("attach", "/proj", testNow), Snapshot: snap, Now: testNow, WhiteboardCapable: capable})
		v.Hosted = capable
		html, err := renderSessionPage(v, mustRegions(t, v), false, "")
		if err != nil {
			t.Fatal(err)
		}
		key := "/plain"
		if capable {
			key = "/board"
		}
		pages[key] = html
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		html := pages[r.URL.Path]
		if r.URL.Query().Get("compact") == "1" {
			html = strings.Replace(html, "<html", `<html data-compact="1"`, 1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()
	f := startPageFixture(t)
	snap := liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})
	snap.Usage = &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(10000), Window: 200000}}
	writeSnapshot(t, f.dir, "livesession", snap)
	f.d.snapshots.Invalidate(f.dir, "livesession")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/composer-attach.browser.cjs", server.URL, f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}

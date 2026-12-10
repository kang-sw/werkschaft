//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestGalleryViewStateHelpers(t *testing.T) {
	runNodeTestSuite(t, "testdata/gallery-view-state.test.cjs")
}

func TestGalleryViewStateBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t)
	addLivePeer(t, f)
	bindTestAlertHistory(t, f.d)
	register(t, f.dir, "histsession", f.project, time.Now().Add(-time.Hour))
	f.src.setPage("histsession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "archived history board")})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "histsession")), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "saved history prompt"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "histsession in the index", func() bool { _, ok := f.d.Index().Session("histsession"); return ok })
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/gallery-view-state.browser.cjs", f.base, f.project).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium gallery reading state: %v", err)
	}
}

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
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
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/gallery-view-state.browser.cjs", f.base, f.project).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium gallery reading state: %v", err)
	}
}

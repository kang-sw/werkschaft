//go:build browser

package wsdashboard

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCardScrollHelpers(t *testing.T) { runNodeTestSuite(t, "testdata/card-scroll.test.cjs") }

func TestFileCardScrollBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: Chromium subprocess")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t)
	addLivePeer(t, f)
	bindTestAlertHistory(t, f.d)
	files := map[string]string{
		"accept-a.txt": strings.Repeat(strings.Repeat("accept A ", 100)+"\n", 300),
		"accept-b.txt": strings.Repeat(strings.Repeat("accept B ", 100)+"\n", 300),
		"scroll.txt":   strings.Repeat(strings.Repeat("wide ", 100)+"\n", 300),
		"other.txt":    strings.Repeat("different file\n", 300),
		"scroll.md":    "# Reading\n" + strings.Repeat("Paragraph\n\n", 300) + "<pre>" + strings.Repeat("wide ", 800) + "</pre>",
		"scroll.diff":  "diff --git a/test b/test\n--- a/test\n+++ b/test\n@@ -1,200 +1,200 @@\n" + strings.Repeat("-"+strings.Repeat("old ", 100)+"\n+"+strings.Repeat("new ", 100)+"\n", 200),
		"scroll.html":  `<!doctype html><html><head><style>body{margin:0;width:2400px}.inner{width:160px;height:100px;overflow:auto;display:inline-block}.wide{width:800px;height:900px}</style></head><body>` + strings.Repeat(`<div class="inner"><div class="wide">nested</div></div>`, 10) + `<img src="slow.svg"><a href="sub.html">sub</a></body></html>`,
		"sub.html":     `<!doctype html><html><body style="height:4000px;width:2000px">subpage</body></html>`,
		"slow.svg":     `<svg xmlns="http://www.w3.org/2000/svg" width="2400" height="6000"></svg>`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(f.project, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img, err := os.Create(filepath.Join(f.project, "scroll.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(img, image.NewRGBA(image.Rect(0, 0, 2400, 4000))); err != nil {
		img.Close()
		t.Fatal(err)
	}
	if err := img.Close(); err != nil {
		t.Fatal(err)
	}
	// A mock route fixture uses the exact injected script; capability injection itself is
	// covered by the fs/cap, fs/ocap and fs/mock route tests in the same gate.
	bridge := filepath.Join(t.TempDir(), "bridge.html")
	if err := os.WriteFile(bridge, []byte(previewZoomBridgeScript), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/file-card-scroll.browser.cjs", f.base, f.project, bridge).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium file card reading state: %v", err)
	}
}

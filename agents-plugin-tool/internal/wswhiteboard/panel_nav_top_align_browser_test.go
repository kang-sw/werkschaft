//go:build browser

package wswhiteboard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

func TestPanelNavTopAlignBrowser(t *testing.T) {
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
	data, err := whiteboardTestAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	kit := regexp.MustCompile(`(?s)\n  function viewKit\(win\) \{.*?\n  \}\n`).FindString(string(data))
	nav := regexp.MustCompile(`(?s)  function navigate\(node, options\) \{.*?\n  \}\n`).FindString(string(data))
	if kit == "" || nav == "" {
		t.Fatal("missing navigation source")
	}
	payload, _ := json.Marshal(kit + "\nvar kit=viewKit(window);function resolveTarget(n){return typeof n==='string'?document.querySelector(n):n;}\n" + nav + "\nwindow.navigate=navigate;")
	input := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(input, payload, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/panel-nav-top-align.browser.cjs", input)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("Chromium: %v", err)
	}
}

//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestHoverInvalidationBrowser loads the real whiteboard page-items.css and
// dashboard rail-leads.css into a small fixture. It pins that hover/focus on
// held rows and rail rows invalidates only their explicit child classes (never
// a wildcard subtree) and preserves the existing dim/reveal behavior.
func TestHoverInvalidationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: browser subprocess")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	pageItems, err := filepath.Abs(filepath.Join("..", "wswhiteboard", "assets", "page-items.css"))
	if err != nil {
		t.Fatal(err)
	}
	pageItemsStatus, err := filepath.Abs(filepath.Join("..", "wswhiteboard", "assets", "page-items-status.css"))
	if err != nil {
		t.Fatal(err)
	}
	railLeads, err := filepath.Abs(filepath.Join("assets", "dashboard-rail-leads.css"))
	if err != nil {
		t.Fatal(err)
	}
	railLeadsCompact, err := filepath.Abs(filepath.Join("assets", "dashboard-rail-leads-compact.css"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/hover-invalidation.browser.cjs", pageItems, pageItemsStatus, railLeads, railLeadsCompact)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("hover invalidation browser check: %v", err)
	}
}

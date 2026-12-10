//go:build browser

package wsdashboard

import (
	"os/exec"
	"strings"
	"testing"
)

// TestGalleryModel runs the paged docking gallery's pure model tests
// (assets/gallery.js): storage migration and reconcile, the split tree, the
// layout mode mapping, and the bounce-snap and hover timing, each scripted
// under node's test runner.
func TestGalleryModel(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/gallery-*.test.cjs locally")
	}
	out, err := exec.Command(node, "--test",
		"testdata/gallery-state.test.cjs",
		"testdata/gallery-cursor.test.cjs",
		"testdata/gallery-convo.test.cjs",
		"testdata/gallery-tree.test.cjs",
		"testdata/gallery-wheel.test.cjs",
		"testdata/gallery-nav.test.cjs",
		"testdata/gallery-frame-wheel.test.cjs",
		"testdata/gallery-launch.test.cjs",
		"testdata/gallery-convo-glue.test.cjs",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("gallery model tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "# fail 0") && !strings.Contains(string(out), "ℹ fail 0") {
		t.Fatalf("gallery model tests reported failures:\n%s", out)
	}
}

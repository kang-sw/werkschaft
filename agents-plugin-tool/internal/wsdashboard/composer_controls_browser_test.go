//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestComposerControlsAndMeterBrowser verifies the shared selector trigger, context meter states, SSE popover survival, Codex 5h
// top-bar pace, and captures side-by-side screenshots against composer-meter-v2.html.
func TestComposerControlsAndMeterBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_COMPOSER_METER_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	} else if !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPOSER_METER_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261120", "composer-footer-context-meter", "composer-meter-v2.html"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/composer-controls-and-meter.browser.cjs", mockup, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("composer controls and meter browser test failed: %v", err)
	}
}

// TestHarnessPopoverBrowser exercises the shared card in real document and iframe viewports.
func TestHarnessPopoverBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	shots := os.Getenv("WS_HARNESS_POPOVER_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	out, err := exec.CommandContext(ctx, "node", "testdata/harness-popover.browser.cjs", shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("shared harness popover: %v", err)
	}
}

func TestModelCatalogRefreshBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/model-catalog-refresh.browser.cjs", os.Getenv("WS_HARNESS_POPOVER_SHOTS")).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("composer model catalog refresh: %v", err)
	}
}

// TestTrackerHarnessPopoverBrowser covers the actual Tracker toolbar and select adapter.
func TestTrackerHarnessPopoverBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	shots := os.Getenv("WS_HARNESS_POPOVER_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	out, err := exec.CommandContext(ctx, "node", "testdata/tracker-harness.browser.cjs", shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Tracker harness popover: %v", err)
	}
}

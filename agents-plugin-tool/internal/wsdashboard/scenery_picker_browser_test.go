//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSceneryPickerBrowser covers the gallery scenery pickers with live weather
// off, and a stored or received ground id the gallery no longer has.
func TestSceneryPickerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	f, _ := startGalleryFixture(t)
	if f.d.weatherEnabled.Load() {
		t.Fatal("the fixture must leave live weather off")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	// Stop node before the test binary's own deadline, so its output is still logged.
	if end, ok := t.Deadline(); ok {
		ctx, cancel = context.WithDeadline(ctx, end.Add(-10*time.Second))
		defer cancel()
	}
	out, err := exec.CommandContext(ctx, "node", "testdata/scenery-picker.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium scenery picker: %v", err)
	}
}

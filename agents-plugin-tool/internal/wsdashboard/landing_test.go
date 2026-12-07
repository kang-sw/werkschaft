package wsdashboard

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The index's main panel is the landing: both lockup variants inline (the
// light-ink one for dark, the dark-ink one for light), with no legacy guide
// markup or screenshots; the stylesheet shows one lockup per theme.
func TestIndexShowsTheLandingLogo(t *testing.T) {
	f := startPageFixture(t)
	code, page := get(t, f.base+"/?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /?frame=1 = %d", code)
	}
	main := page[strings.Index(page, `<main id="grid"`):]
	main = main[:strings.Index(main, "</main>")]
	for _, want := range []string{
		`<div class="dlanding">`, `<div class="dlogo" role="img" aria-label="Werkschaft">`,
		`<span class="dlogo-d"><svg`, `<span class="dlogo-l"><svg`,
	} {
		if !strings.Contains(main, want) {
			t.Errorf("the index's main panel lacks %q", want)
		}
	}
	for _, gone := range []string{`class="dguide"`, `id="guide"`, `data:image/`, `<li class="dstep"`} {
		if strings.Contains(main, gone) {
			t.Errorf("the index's main panel still contains deprecated %q", gone)
		}
	}
	// The variants differ in the wordmark's ink: light on dark, dark on light.
	dark := main[strings.Index(main, `<span class="dlogo-d">`):strings.Index(main, `<span class="dlogo-l">`)]
	light := main[strings.Index(main, `<span class="dlogo-l">`):]
	if !strings.Contains(dark, `<g transform="translate(400 142)" fill="none" stroke="#F2EBDD"`) {
		t.Error("the dark-theme lockup's wordmark is not light ink")
	}
	if !strings.Contains(light, `<g transform="translate(400 142)" fill="none" stroke="#1E2235"`) {
		t.Error("the light-theme lockup's wordmark is not dark ink")
	}

	// An old guide screenshot path is not served.
	if code, _ := get(t, f.base+"/s/guide-en-dark-open-000000000000.webp"); code == http.StatusOK {
		t.Error("a guide screenshot path is still served")
	}

	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	css := string(a.data.CSS)
	for _, want := range []string{
		`.dlogo-d { display: none; }`,
		`:root:not([data-theme="light"]) .dlogo-d { display: block; } :root:not([data-theme="light"]) .dlogo-l { display: none; }`,
		`:root[data-theme="dark"] .dlogo-d { display: block; }`,
		`:root[data-theme="dark"] .dlogo-l { display: none; }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet lacks the theme rule %q", want)
		}
	}
}

// Chromium acceptance over disposable fixture sessions: the landing's
// lockup over the Home setup card fits the viewport in the main panel beside
// the standing session rail at 1440, 700, and 2560px; reselect keeps an open
// session view open; Home returns to / and the landing, while another row
// opens as before. With WS_LANDING_SHOTS set (an absolute directory) it also
// saves full-page screenshots.
func TestLandingBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	shots := os.Getenv("WS_LANDING_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_LANDING_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			for _, candidate := range []string{
				filepath.Join(h, "Library", "Caches", "ms-playwright"),
				filepath.Join(h, ".cache", "ms-playwright"),
			} {
				if info, err := os.Stat(candidate); err == nil && info.IsDir() {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", candidate)
					break
				}
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/landing.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium landing acceptance: %v", err)
	}
}

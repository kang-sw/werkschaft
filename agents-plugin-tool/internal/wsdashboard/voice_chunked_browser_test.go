//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestVoiceChunkedBrowser drives the real session page in Chromium: the
// voice-input badge in #cchips (normal and compact, dark and light), in held,
// delivered and optimistic outbox bubbles, and silence-chunked dictation
// through a fake microphone (partial failure bar, saturation auto-commit).
// Settings → Voice runs in TestVoiceSettingsBrowser, which needs the real
// config backend.
func TestVoiceChunkedBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	if _, err := generatedAsset(voiceChunkerModule); err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatalf("%s missing: %v", voiceChunkerModule, err)
		}
		t.Skipf("%s not built (node agents-plugin-tool/frontend/build.mjs): %v", voiceChunkerModule, err)
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := startPageFixture(t)
	delivered := wsinbox.Entry{VoiceInput: true, Parts: []string{"delivered dictation"}}.Text()
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: delivered},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	f.send(t, `{"text":"held dictation","voiceInput":true}`)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/voice-chunked.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium voice chunked: %v", err)
	}
}

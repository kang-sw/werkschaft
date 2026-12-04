package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompactDeliveryBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for compact delivery acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	f := startPageFixture(t)
	f.withCommands(t, wslive.SlashCommand{Name: "compact", Source: "builtin"})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{
		{Kind: wslive.RingReply, Text: "<ws:view><v:card title='Isolated'>Document isolation sample</v:card></ws:view>"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()

	// A test-only adapter boundary: consume the real inbox and publish a transcript.
	// Browser requests trigger it only after the held phase has been observed.
	adapter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		records, err := wsinbox.Drain(f.inbox("livesession"))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if len(records) != 1 {
			http.Error(w, fmt.Sprintf("drained %d, want 1", len(records)), 500)
			return
		}
		entries := []wslive.RingEntry{{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: records[0].Entry.Text()}}
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), entries); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		f.d.Index().Nudge("livesession", f.project)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer adapter.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/compact-delivery.browser.cjs", f.base, adapter.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("compact delivery browser: %v", err)
	}
}

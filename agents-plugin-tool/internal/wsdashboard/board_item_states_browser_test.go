//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBoardItemStatesSSEBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
	f := startPageFixture(t)
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "same board"), BoardItemStates: map[string]BoardItemState{
		"7": {State: "open", Class: "policy", Title: "Question"},
		"8": {State: "settled", Class: "check", Title: "Closed topic", Answer: "ok"},
	}})
	f.d.broker.wake("livesession")
	// A separate control request changes only the RAM-backed source and wakes it.
	control := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "same board"), BoardItemStates: map[string]BoardItemState{
			"7": {State: "settled", Class: "policy", Title: "Question", Answer: "a"},
			"8": {State: "settled", Class: "check", Title: "Closed topic", Answer: "ok"},
		}})
		f.d.broker.wake("livesession")
		w.WriteHeader(http.StatusNoContent)
	})
	controlServer := httptest.NewServer(control)
	defer controlServer.Close()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 90*time.Second))
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/chat-wb-settled-sse.browser.cjs", f.base, controlServer.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("settled items Chromium: %v", err)
	}
}

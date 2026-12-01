package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestTopicAgentBadgeSSEBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
	var source *relationPageFake
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &relationPageFake{pageFake: o.Sessions.(*pageFake), status: "running"}
		o.Sessions = source
	})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source.setStatus(r.URL.Query().Get("value"))
		f.d.broker.wake(liveDep("related"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/agent-badges-sse.browser.cjs", f.base, control.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("agent badge SSE Chromium: %v", err)
	}
}

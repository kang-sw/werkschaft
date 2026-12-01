package wswhiteboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestTopicAgentBadgesBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	badge := AgentBadge{ReplyID: "child123", Role: "review", Label: "Reviewer", Status: "running", Model: "model-1", Tier: "large", Alive: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/s/child123" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<main id="session">Related agent session</main>`)
			return
		}
		if r.URL.Path == "/status" {
			badge.Status = r.URL.Query().Get("value")
			badge.Holding = badge.Status == "done"
			badge.Alive = badge.Status != "closed"
			return
		}
		view := View{Layout: LayoutFull, ReplyID: "owner", Topics: []TopicView{{Name: "work", Label: "Work", Anchor: "topic-work", Agents: []AgentBadge{badge}}}}
		regions, err := RenderRegions(view)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><style>%s</style></head><body>%s<main>%s</main><script>%s</script><script>%s</script><script>(function(){%s})();</script></body></html>`, assets.CSS, assets.Sprite, regions.Board, wsi18n.Script("en"), assets.AnswersScript, assets.FormScript)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/agent-badges.browser.cjs", srv.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("agent badges Chromium: %v", err)
	}
}

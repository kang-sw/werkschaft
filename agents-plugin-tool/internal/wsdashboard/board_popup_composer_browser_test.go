package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardPopupComposerBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	st := &wswhiteboard.State{Seq: 1, Counter: 4, Topics: []wswhiteboard.TopicDoc{{Name: "review", Body: "Selectable board text", Changed: 1}}, Items: []wswhiteboard.Item{
		{ID: 1, Topic: "review", Title: "Choose policy", Class: wswhiteboard.ClassPolicy, Options: []string{"First", "Second"}, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 2, Topic: "review", Title: "Acknowledge this", Class: wswhiteboard.ClassAnnounced, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 3, Topic: "review", Title: "Check this selectable board text", Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 4, Topic: "review", Title: "Assumed check", Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusAssumed, Answer: "ok", Changed: 1},
	}}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 1, Board: regions})
	f.d.Index().Refresh()
	assets, err := wswhiteboard.PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	standalone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="en"><head><style>%s</style></head><body>%s%s%s<script>%s</script><script>(function(){%s})();</script></body></html>`, assets.CSS, assets.Sprite, regions.Board, regions.Panels, assets.AnswersScript, assets.FormScript)
	}))
	defer standalone.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/board-popup-composer.browser.cjs", f.base, standalone.URL)
	cmd.Env = os.Environ() // Includes optional WS_BPC_SCREENSHOT_DIR.
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium board popup: %v", err)
	}
	held := f.held(t)
	if len(held) == 0 {
		t.Fatal("browser sent no message")
	}
	found := false
	for _, r := range held {
		if r.Entry.VoiceInput && strings.Contains(r.Entry.Text(), "<ws:voice-input") && strings.Contains(r.Entry.Text(), "<wb:answers>") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing persisted board voice provenance: %+v", held)
	}
}

//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardPopupComposerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	st := &wswhiteboard.State{Seq: 1, Counter: 4, Topics: []wswhiteboard.TopicDoc{{Name: "review", Body: "Selectable board text", Changed: 1}}, Items: []wswhiteboard.Item{
		{ID: 1, Topic: "review", Title: "Choose policy", Class: wswhiteboard.ClassPolicy, Options: []string{"First", "Second"}, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 2, Topic: "review", Title: "Acknowledge this", Class: wswhiteboard.ClassAnnounced, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 3, Topic: "review", Title: "Check this selectable board text", Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusOpen, Changed: 1},
		{ID: 4, Topic: "review", Title: "Assumed check", Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusAssumed, Answer: "ok", Changed: 1},
	}}
	// Message admission validates the same incarnation that the page renders.
	folder := wswhiteboard.FolderStore{Dir: filepath.Join(t.TempDir(), "board")}
	if err := folder.Update(nil, func(s *wswhiteboard.State) error { *s = *st; return nil }); err != nil {
		t.Fatal(err)
	}
	loaded, err := folder.Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Sessions = incarnationSource{SessionSource: o.Sessions, folder: folder} })
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: loaded.Seq, BoardIncarnation: loaded.LoadedAt, Board: regions})
	f.d.Index().Refresh()
	assets, err := wswhiteboard.PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	// Assemble the standalone page solely from shared whiteboard assets.
	standalone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="en"><head><style>%s</style></head><body class="full">%s%s%s<script>%s</script><script>(function(){%s})();</script></body></html>`, assets.CSS, assets.Sprite, regions.Board, regions.Panels, assets.AnswersScript, assets.FormScript)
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
	if len(held) != 2 {
		t.Fatalf("browser held entries = %d, want 2", len(held))
	}
	foundManual := false
	foundVoice := false
	for _, r := range held {
		text := r.Entry.Text()
		if strings.Contains(text, "manual replacement note") {
			foundManual = true
			if r.Entry.VoiceInput || strings.Contains(text, "<ws:voice-input") {
				t.Fatalf("manual replacement after clearing dictated text leaked voice provenance: %+v %s", r.Entry, text)
			}
			rendered, err := renderSessionRegions(buildSessionView(pageInputs{
				Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}),
				Ring: []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: text})}, Now: testNow,
			}), newEntryCache())
			if err != nil {
				t.Fatal(err)
			}
			if html := string(rendered[regionEntries].HTML); strings.Contains(html, `class="vox-badge"`) {
				t.Fatalf("manual replacement bubble unexpectedly rendered voice badge: %s", html)
			}
		}
		if r.Entry.VoiceInput && strings.Contains(text, "<ws:voice-input") && strings.Contains(text, "<wb:answers>") && strings.Contains(text, "dictated board note again") {
			foundVoice = true
			rendered, err := renderSessionRegions(buildSessionView(pageInputs{
				Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, wslive.Lead{}),
				Ring: []wslive.RingRecord{ringRecord(2, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: text})}, Now: testNow,
			}), newEntryCache())
			if err != nil {
				t.Fatal(err)
			}
			html := string(rendered[regionEntries].HTML)
			if !strings.Contains(html, `class="vox-badge"`) || strings.Contains(html, "ws:voice-input") {
				t.Fatalf("delivered voice bubble: %s", html)
			}
		}
	}
	if !foundManual {
		t.Fatalf("missing persisted manual replacement entry: %+v", held)
	}
	if !foundVoice {
		t.Fatalf("missing persisted board voice provenance: %+v", held)
	}
}

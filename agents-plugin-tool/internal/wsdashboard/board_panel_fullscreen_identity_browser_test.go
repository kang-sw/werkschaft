//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardPanelFullscreenIdentityBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium fullscreen identity acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	wsdevassets.Revert()
	if data, err := generatedAsset("ws-overlay-broker-classic.mjs"); err != nil || len(data) == 0 {
		t.Fatal("build frontend modules before running broker identity acceptance")
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
	})
	const diagram = `<ws:view>
<v:article title="Pinned diagram article">
<v:beat num="01" title="Diagram">
<v:mermaid height="340" title="Pinned flow">
flowchart LR
  A[OriginalPinnedDiagram] --> B[End]
</v:mermaid>
</v:beat>
</v:article>
</ws:view>`
	st := &wswhiteboard.State{Seq: 4, Topics: []wswhiteboard.TopicDoc{
		{Name: "identity-panel", Changed: 4, Entries: []wswhiteboard.Entry{
			{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Historical diagram", Text: diagram},
			{ID: "e2", Seq: 2, Kind: wswhiteboard.EntryPanel, PanelID: "p2", Recap: "Pinned diagram", Text: diagram},
			{ID: "e3", Seq: 3, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Current diagram", Text: diagram},
			{ID: "e4", Seq: 4, Kind: wswhiteboard.EntryAgent, Text: "Live log"},
		}},
		{Name: "unrelated", Changed: 4, Entries: []wswhiteboard.Entry{
			{ID: "e5", Seq: 4, Kind: wswhiteboard.EntryAgent, Text: "Unrelated log"},
		}},
	}}
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	initial := string(regions.Board)
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 4, Board: regions})
	f.d.Index().Refresh()
	var mu sync.Mutex
	seq := 4
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(initial)
			return
		}
		var board string
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&board) != nil {
			http.Error(w, "expected board string", http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		seq++
		next := regions
		next.Board = template.HTML(board)
		f.src.setPage("livesession", PageContent{HasBoard: true, Seq: seq, Board: next})
		f.d.Index().Refresh()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 5*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-panel-fullscreen-identity.browser.cjs", f.base, updates.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium fullscreen identity acceptance: %v", err)
	}
}

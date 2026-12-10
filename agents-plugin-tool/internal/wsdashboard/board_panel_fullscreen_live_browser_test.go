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
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardPanelFullscreenLiveBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium panel fullscreen regression")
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
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
	})
	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{
		Name: "fullscreen-repro", Body: "Topic body summary.", Changed: 1,
		Entries: []wswhiteboard.Entry{{
			ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Scrollable panel",
			Text: "Version 1.\n\n" + strings.Repeat("Panel scroll continuity paragraph.\n\n", 30),
		}},
	}}}
	var pages []PageContent
	render := func() {
		t.Helper()
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
		regions, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			t.Fatal(err)
		}
		if st.Seq >= 4 && st.Seq <= 6 && !strings.Contains(string(regions.Board), fmt.Sprintf("data-key=\"entry:e%d\" id=\"p1\"", st.Seq)) {
			t.Fatalf("fixture version %d has no latest live panel", st.Seq)
		}
		pages = append(pages, PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	}
	render()
	actions := []string{"log", "sibling", "panel", "panel", "panel", "sibling-held", "panel", "panel", "remove"}
	for _, action := range actions {
		st.Seq++
		st.Topics[0].Changed = st.Seq
		// Phase 1 requires a live counterpart. Keep this fixture's entries
		// in one admitted batch; missing lazy-gap counterparts belong to Phase 2.
		entry := wswhiteboard.Entry{ID: fmt.Sprintf("e%d", st.Seq), Seq: 1}
		switch action {
		case "log":
			entry.Kind, entry.Text = wswhiteboard.EntryAgent, "New live log"
		case "sibling":
			entry.Kind, entry.PanelID, entry.Recap, entry.Text = wswhiteboard.EntryPanel, "p2", "Sibling update", "Sibling document"
		case "sibling-held":
			entry.Kind, entry.PanelID, entry.Recap, entry.Text = wswhiteboard.EntryPanel, "p2", "Held sibling", "Changed exposed sibling document"
		case "panel":
			entry.Kind, entry.PanelID, entry.Recap = wswhiteboard.EntryPanel, "p1", "Updated panel"
			entry.Text = fmt.Sprintf("Version %d.\n\n", st.Seq) + strings.Repeat("Updated scroll paragraph.\n\n", 30)
		case "remove":
			var retained []wswhiteboard.Entry
			for _, e := range st.Topics[0].Entries {
				if e.PanelID != "p1" {
					retained = append(retained, e)
				}
			}
			st.Topics[0].Entries = retained
		}
		if action != "remove" {
			st.Topics[0].Entries = append(st.Topics[0].Entries, entry)
		}
		render()
	}
	f.src.setPage("livesession", pages[0])
	f.d.Index().Refresh()
	var mu sync.Mutex
	next := 0
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodPost || next >= len(actions) || r.URL.Query().Get("action") != actions[next] {
			http.Error(w, "unexpected fixture transition", http.StatusBadRequest)
			return
		}
		next++
		f.src.setPage("livesession", pages[next])
		f.d.Index().Refresh()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-panel-fullscreen-live.browser.cjs", f.base, updates.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium live panel fullscreen acceptance: %v", err)
	}
}

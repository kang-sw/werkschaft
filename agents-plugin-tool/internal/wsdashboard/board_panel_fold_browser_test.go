//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// TestBoardPanelFoldPersistenceBrowser drives panel fold storage on the
// dashboard-hosted board: latest panels of an open topic render open, a
// superseded version and a closed topic's panel render folded, and none of
// those defaults is written; legacy (v1) records are dropped and ignored; an
// explicit fold persists across a live morph and a reload, and an explicit
// unfold clears it; an explicit unfold of a superseded version survives the
// morph.
func TestBoardPanelFoldPersistenceBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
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

	st := &wswhiteboard.State{}
	day := time.Now().Add(-time.Hour)
	var pages []PageContent
	apply := func(i int, commands string) {
		t.Helper()
		if _, problems := wswhiteboard.Apply(st, commands, wswhiteboard.Env{Now: day.Add(time.Duration(i) * time.Minute)}); len(problems) != 0 {
			t.Fatalf("Apply(%s): %v", commands, problems)
		}
	}
	render := func() {
		t.Helper()
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
		regions, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	}
	apply(0, `<wb:topic name="done" label="Closed topic"><wb:panel name="c" recap="Closed panel">`+"### Closed\n\n- closed-panel-marker\n"+`</wb:panel><wb:close result="done"/></wb:topic>`)
	apply(1, `<wb:topic name="fold" label="Fold topic"><wb:panel name="a" recap="A v1">`+"### A\n\n- a-v1-marker\n"+`</wb:panel></wb:topic>`)
	apply(2, `<wb:topic name="fold"><wb:panel name="a" recap="A v2">`+"### A\n\n- a-v2-marker\n"+`</wb:panel></wb:topic>`)
	apply(3, `<wb:topic name="fold"><wb:panel name="b" recap="B">`+"### B\n\n- b-marker\n"+`</wb:panel></wb:topic>`)
	render()
	apply(4, `<wb:topic name="fold"><wb:log>MORPH-LOG-MARKER</wb:log></wb:topic>`)
	render()

	ids := map[string]string{}
	for _, topic := range st.Topics {
		for _, e := range topic.Entries {
			if e.Kind != wswhiteboard.EntryPanel {
				continue
			}
			switch {
			case strings.Contains(e.Text, "a-v1-marker"):
				ids["a"], ids["aOld"] = e.PanelID, e.ID
			case strings.Contains(e.Text, "b-marker"):
				ids["b"], ids["bEntry"] = e.PanelID, e.ID
			case strings.Contains(e.Text, "closed-panel-marker"):
				ids["c"] = e.PanelID
			}
		}
	}
	if ids["a"] == "" || ids["b"] == "" || ids["c"] == "" || ids["aOld"] == "" {
		t.Fatalf("fixture panel ids: %v", ids)
	}
	idJSON, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}

	f.src.setPage("livesession", pages[0])
	f.d.Index().Refresh()
	var mu sync.Mutex
	next := 0
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodPost || next+1 >= len(pages) {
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
	out, err := exec.CommandContext(ctx, node, "testdata/board-panel-fold.browser.cjs", f.base, updates.URL, string(idJSON)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium panel fold persistence: %v", err)
	}
}

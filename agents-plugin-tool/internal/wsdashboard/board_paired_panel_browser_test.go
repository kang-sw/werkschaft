//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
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

// TestBoardPairedPanelBrowser drives a paired reply card (a div.entry-panel
// with its head button, tools, reply band and body) in the dashboard-hosted
// board beside an unpaired <details> panel: the head fold persists across a
// live re-render and a reload, the reply band stays shown while folded, the
// body frame mounts lazily on expand, the zoom group shows only while open,
// and the d-max sheet survives an unchanged and a changed live update and
// returns through d-min. The unpaired panel keeps its details behavior.
func TestBoardPairedPanelBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium paired panel acceptance")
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

	// The paired analysis panel carries an HTML mockup so its body holds a
	// lazily mounted frame and the zoom group; its source is a blank page.
	const sha = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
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
		for ti := range st.Topics {
			for ei := range st.Topics[ti].Entries {
				if e := &st.Topics[ti].Entries[ei]; e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "analysis-marker") {
					e.Mockup = &wswhiteboard.MockupMeta{Root: "index.html", SHA256: sha}
				}
			}
		}
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession",
			MockupSrc: func(string, string) string { return "about:blank" }})
		regions, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(regions.Board), `class="wb-pair-reply"`) || !strings.Contains(string(regions.Board), `class="mockup-wrap"`) {
			t.Fatalf("fixture page %d renders no paired mockup card", len(pages))
		}
		pages = append(pages, PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	}
	apply(0, `<wb:topic name="pair" label="Paired panels"><wb:log>start</wb:log>`+
		`<wb:panel name="plain" recap="Plain panel">`+"### Plain\n\n- plain-body-marker\n"+`</wb:panel></wb:topic>`)
	apply(1, `<wb:topic name="pair"><wb:panel name="analysis" recap="Analysis v1">analysis-marker v1</wb:panel>`+
		`<wb:reply panel="analysis" about="Why pair them?">PAIRED-REPLY-ONE answers the panel.</wb:reply></wb:topic>`)
	render()
	apply(2, `<wb:topic name="pair"><wb:log>LIVE-LOG-MARKER</wb:log></wb:topic>`)
	render()
	apply(3, `<wb:topic name="pair"><wb:panel name="analysis" recap="Analysis v2">analysis-marker v2</wb:panel>`+
		`<wb:reply panel="analysis" about="What changed?">PAIRED-REPLY-TWO answers the new version.</wb:reply></wb:topic>`)
	render()
	ids := map[string]string{}
	for _, e := range st.Topics[0].Entries {
		switch {
		case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "plain-body-marker"):
			ids["plain"] = e.PanelID
		case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "analysis-marker"):
			ids["paired"] = e.PanelID
		}
	}
	if ids["plain"] == "" || ids["paired"] == "" || ids["plain"] == ids["paired"] {
		t.Fatalf("fixture panel ids: %v", ids)
	}
	idJSON, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}

	f.src.setPage("livesession", pages[0])
	f.d.Index().Refresh()
	actions := []string{"log", "version"}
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
	out, err := exec.CommandContext(ctx, node, "testdata/board-paired-panel.browser.cjs", f.base, updates.URL, string(idJSON)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium paired panel acceptance: %v", err)
	}
}

// TestBoardCrossTopicChipBrowser exercises board-rendered re:#pN chips on the
// dashboard-hosted board (stream-panels.js chipJump -> window.wbBoardJump with
// {quiet:true}): same-topic, cross-topic open, and cross-topic closed (including
// revealing a state-filtered closed topic) all scroll and flash the pinned
// panel version without unfolding it.
func TestBoardCrossTopicChipBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium board chip acceptance")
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

	st := &wswhiteboard.State{}
	day := time.Now().Add(-time.Hour)
	apply := func(i int, commands string) {
		t.Helper()
		if _, problems := wswhiteboard.Apply(st, commands, wswhiteboard.Env{Now: day.Add(time.Duration(i) * time.Minute)}); len(problems) != 0 {
			t.Fatalf("Apply(%s): %v", commands, problems)
		}
	}
	apply(0, `<wb:topic name="closedref" label="Closed ref"><wb:panel name="archive" recap="Closed panel">`+"### Closed\n\n- closed-panel-marker\n"+`</wb:panel><wb:close result="done"/></wb:topic>`)
	apply(1, `<wb:topic name="other" label="Other topic"><wb:panel name="target" recap="Other panel">`+"### Other\n\n- other-panel-marker\n"+`</wb:panel></wb:topic>`)
	var otherPID, closedPID string
	for _, topic := range st.Topics {
		for _, e := range topic.Entries {
			switch {
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "other-panel-marker"):
				otherPID = e.PanelID
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "closed-panel-marker"):
				closedPID = e.PanelID
			}
		}
	}
	if otherPID == "" || closedPID == "" {
		t.Fatalf("missing destination panel ids: other=%q closed=%q", otherPID, closedPID)
	}
	apply(2, `<wb:topic name="pair" label="Source topic"><wb:panel name="local" recap="Local panel">`+"### Local\n\n- local-panel-marker\n"+`</wb:panel></wb:topic>`)
	apply(3, `<wb:topic name="pair"><wb:log>separator log</wb:log></wb:topic>`)
	apply(4, `<wb:topic name="pair">`+
		`<wb:reply panel="local">SAME-TOPIC-BOARD-CHIP</wb:reply>`+
		`<wb:reply panel="`+otherPID+`">CROSS-OPEN-BOARD-CHIP</wb:reply>`+
		`<wb:reply panel="`+closedPID+`">CROSS-CLOSED-BOARD-CHIP</wb:reply></wb:topic>`)

	ids := map[string]string{}
	for _, topic := range st.Topics {
		for _, e := range topic.Entries {
			switch {
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "local-panel-marker"):
				ids["localEntry"] = e.ID
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "other-panel-marker"):
				ids["otherEntry"] = e.ID
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "closed-panel-marker"):
				ids["closedEntry"] = e.ID
			case e.IsReply() && strings.Contains(e.Text, "SAME-TOPIC-BOARD-CHIP"):
				ids["sameChip"] = e.ID
			case e.IsReply() && strings.Contains(e.Text, "CROSS-OPEN-BOARD-CHIP"):
				ids["crossOpenChip"] = e.ID
			case e.IsReply() && strings.Contains(e.Text, "CROSS-CLOSED-BOARD-CHIP"):
				ids["crossClosedChip"] = e.ID
			}
		}
	}
	for _, key := range []string{"localEntry", "otherEntry", "closedEntry", "sameChip", "crossOpenChip", "crossClosedChip"} {
		if ids[key] == "" {
			t.Fatalf("fixture missing %s: %v", key, ids)
		}
	}
	idJSON, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions})
	f.d.Index().Refresh()

	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-cross-topic-chip.browser.cjs", f.base, string(idJSON)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium board cross-topic chip acceptance: %v", err)
	}
}

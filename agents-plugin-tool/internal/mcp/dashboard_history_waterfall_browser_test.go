//go:build browser

package mcp

import (
	"context"
	"encoding/json"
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

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func init() {
	// WS_PLAYWRIGHT_MODULE and WS_ALLOW_PLAYWRIGHT_SKIP control browser test
	// execution rather than session state.
	inheritedWSEnvExemptions = append(inheritedWSEnvExemptions, "WS_PLAYWRIGHT_MODULE", "WS_ALLOW_PLAYWRIGHT_SKIP")
}

// waterfallCounts keeps the source's topic-history stages apart from the
// board DB's stages and decoded rows: shared stage names fire at both sites.
type waterfallCounts struct {
	mu     sync.Mutex
	source map[string]int
	board  map[string]int
	rows   map[string]int
}

func (c *waterfallCounts) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.source, c.board, c.rows = map[string]int{}, map[string]int{}, map[string]int{}
}

func (c *waterfallCounts) add(m *map[string]int, key string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	(*m)[key] += n
}

// Each owner header starts a unit. A 50-unit page plus the live batch
// fits the 800-raw restore scan, which cuts the next older run at a seam.
// history-waterfall.browser.cjs mirrors both constants.
const fillRun, fillEntries = 15, 1410

// waterfallBoard is the measured session: open topics with long histories
// (5,110 entries), 35 closed topics past the closed cap (2,100 entries) and
// earlier panel versions. "fill" holds folded system runs, so its served
// tail is short and the bottom window reaches its lazy gap; "panels" ends
// with three versions of p1: v1 behind its gap, v2 in the served tail.
// Needles mark rows only a whole topic holds.
func waterfallBoard() *wswhiteboard.State {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	st := &wswhiteboard.State{Seq: 9000, LoadedAt: "2026-12-07T00:00:00.000Z", PanelCounter: 2, CloseResults: map[string]string{}}
	at := 0
	entry := func(doc *wswhiteboard.TopicDoc, kind, text string, seq int) *wswhiteboard.Entry {
		st.EntrySeq++
		at++
		doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprint("e", st.EntrySeq), Kind: kind, Text: text, Seq: seq,
			At: start.Add(time.Duration(at) * time.Minute).Format(time.RFC3339)})
		return &doc.Entries[len(doc.Entries)-1]
	}
	topic := func(name string) *wswhiteboard.TopicDoc {
		st.Topics = append(st.Topics, wswhiteboard.TopicDoc{Name: name, Body: "Body of " + name, Changed: 1})
		return &st.Topics[len(st.Topics)-1]
	}
	for i := 0; i < 35; i++ {
		name := fmt.Sprintf("closed-%02d", i)
		doc := topic(name)
		for j := 0; j < 60; j++ {
			e := entry(doc, wswhiteboard.EntryAgent, fmt.Sprintf("%s line %d", name, j), 10+i)
			if i == 0 && j == 3 {
				e.Kind, e.PanelID, e.PanelName, e.Recap, e.Text = wswhiteboard.EntryPanel, "p2", "archive", "Archived panel", "closed-panel-needle payload"
			}
		}
		st.ClosedTopics = append(st.ClosedTopics, name)
		st.CloseResults[name] = "Closed for the waterfall"
	}
	for _, name := range []string{"long-a", "long-b"} {
		doc := topic(name)
		for j := 0; j < 1200; j++ {
			entry(doc, wswhiteboard.EntryAgent, fmt.Sprintf("%s agent line %d", name, j), 100+j)
		}
	}
	doc := topic("panels")
	for j := 0; j < 1300; j++ {
		// v2 and v3 share the latest batch, which the served tail anchors.
		e := entry(doc, wswhiteboard.EntryAgent, fmt.Sprintf("panels agent line %d", j), 2000+min(j, 1298))
		// Keep enough distinct units behind the panel versions for ▲
		// after automatic admission, even with folded logs.
		if j%5 == 0 {
			e.Role = wswhiteboard.EntryRoleReply
		}
		// The explicit page holds eager v1, the served tail lazy v2.
		if version := map[int]int{1120: 1, 1298: 2, 1299: 3}[j]; version > 0 {
			e.Kind, e.Role, e.PanelID, e.PanelName, e.Recap = wswhiteboard.EntryPanel, "", "p1", "plan", fmt.Sprintf("Plan version %d", version)
			e.Text = fmt.Sprintf("plan-version-%d-needle payload", version)
		}
	}
	doc = topic("fill")
	for j := 0; j < fillEntries; j++ {
		k, block := j%fillRun, j/fillRun
		e := entry(doc, wswhiteboard.EntrySystem, fmt.Sprintf("fill system note %d", j), 4000+block)
		switch k {
		case 0:
			e.Inputs = []byte(fmt.Sprintf(`[{"inbox_id":"in-%d","sent_at":%d,"excerpt":"Owner note %d","chip_ids":[]}]`, block, start.UnixMilli()+int64(at)*60000-30000, block))
		case 7:
			e.Kind, e.Text = wswhiteboard.EntryAgent, fmt.Sprintf("fill agent reply %d", j)
		}
		// Leave a visible reply to protect when the live update moves
		// this batch behind the gap. Closed summaries stay unexpanded.
		if j == fillEntries-1 {
			e.Kind, e.Role, e.Text = wswhiteboard.EntryAgent, wswhiteboard.EntryRoleReply, "Visible tail reply"
		}
		if j == 7 {
			e.Kind, e.Text = wswhiteboard.EntryAgent, "deep-history-needle in the oldest fill page"
		}
	}
	for i := range st.Topics {
		if !strings.HasPrefix(st.Topics[i].Name, "closed-") {
			st.Topics[i].Changed = 8000 + i
		}
	}
	return st
}

func waterfallSmallBoard() *wswhiteboard.State {
	st := &wswhiteboard.State{Seq: 5, LoadedAt: "2026-12-07T00:00:00.000Z", Topics: []wswhiteboard.TopicDoc{{Name: "other", Body: "Other session", Changed: 1}}}
	for j := 0; j < 20; j++ {
		st.EntrySeq++
		st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprint("e", st.EntrySeq), Kind: wswhiteboard.EntryAgent,
			Text: fmt.Sprint("other line ", j), Seq: 1 + j/5, At: time.Date(2026, 12, 1, 0, j, 0, 0, time.UTC).Format(time.RFC3339)})
	}
	return st
}

// TestDashboardHistoryWaterfallBrowser is the Phase 3 session-switch
// waterfall acceptance and the bounded-hydration E2E: the real MCP
// DashboardSessionSource serves a 7,210-entry board to Chromium through the
// production daemon, and a test-only side server exposes L8's counters.
func TestDashboardHistoryWaterfallBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := newWhiteboardFixture(t)
	other, _ := parseLoginResponse(t, callLogin(t, f.s, 920000, f.root, nil))
	registry := f.s.sessions.boards
	counts := &waterfallCounts{}
	counts.reset()
	registry.options.Observe = func(stage string) { counts.add(&counts.board, stage, 1) }
	registry.options.ObserveRows = func(stage string, n int) { counts.add(&counts.rows, stage, n) }
	for key, st := range map[string]*wswhiteboard.State{f.key: waterfallBoard(), other: waterfallSmallBoard()} {
		dir := registry.boardDirForKey(key)
		if registry.holdsDir(dir) {
			t.Fatalf("board %s is already held before seeding", dir)
		}
		db, err := wswhiteboard.CreateBoardDB(dir, st, wswhiteboard.BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	src := dashboardPageSource(t, nil, registry)
	src.stateDir = func() (string, error) { return dir, nil }
	src.SetTopicHistoryObserver(func(stage string) { counts.add(&counts.source, stage, 1) })
	bigID, smallID := f.replyID(), wsmailbox.ReplyID(other)
	for _, id := range []string{bigID, smallID} {
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: id, Project: f.root, HeartbeatAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
		snapshot := fmt.Sprintf(`{"schemaVersion":1,"replyId":%q,"adapter":"pi","updatedAt":%d,"heartbeatMs":30000,"lead":{"phase":"idle"}}`, id, time.Now().UnixMilli())
		if err := os.WriteFile(filepath.Join(wsdashboard.SessionDir(dir, id), "snapshot.json"), []byte(snapshot), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	daemon := startWhiteboardDaemonForTest(t, dir, src)
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	// TEST-ONLY side server: the production daemon gains no debug route.
	var writeCounts map[string]map[string]int
	side := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__l8_counts":
			counts.mu.Lock()
			body, _ := json.Marshal(map[string]any{"source": counts.source, "board": counts.board, "rows": counts.rows, "write": writeCounts})
			counts.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		case "/__l8_reset":
			counts.reset()
			w.WriteHeader(http.StatusNoContent)
		case "/__update":
			// One committed board write in the measured session, then a
			// settled index: its board region reaches the open page by SSE.
			f.id++
			resp := callToolOnce(t, f.s, f.id, "whiteboard.update", map[string]any{"session_key": f.key,
				"commands": `<wb:topic name="fill"><wb:log>restore-trigger-line</wb:log></wb:topic>`})
			if isToolError(resp) {
				http.Error(w, resp, http.StatusInternalServerError)
				return
			}
			if !daemon.Index().Nudge(bigID, f.root) {
				http.Error(w, "update nudge refused", http.StatusInternalServerError)
				return
			}
			daemon.Index().Settle()
			// The write and the index's re-read of the session after it (a
			// full record read) are the write path, not hydration: their
			// counts are kept apart, and the restore phase counts from here.
			counts.mu.Lock()
			writeCounts = map[string]map[string]int{"source": counts.source, "board": counts.board, "rows": counts.rows}
			counts.mu.Unlock()
			counts.reset()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer side.Close()
	cookie := dashboardCookieForTest(t, daemon)
	cookieJSON, _ := json.Marshal(map[string]any{"name": cookie.Name, "value": cookie.Value, "url": base})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, filepath.Join("testdata", "history-waterfall.browser.cjs"), base, side.URL, bigID, smallID)
	cmd.Env = append(os.Environ(), "WS_WHITEBOARD_TEST_COOKIE="+string(cookieJSON))
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("Chromium history waterfall: %v", err)
	}
}

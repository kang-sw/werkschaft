//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// ReadTopicRange serves bounded pages from a real board DB, as the ws-mcp
// source does, without its memo.
func (p *pageFake) ReadTopicRange(reg Registration, lang, name string, q TopicRangeQuery) (TopicRange, bool) {
	p.mu.Lock()
	db := p.ranges[reg.ReplyID]
	p.mu.Unlock()
	if db == nil {
		return TopicRange{}, false
	}
	var rows *wswhiteboard.TopicRangeRows
	var held []int
	var err error
	var marker *TopicRangeFold
	switch {
	case q.FoldFirst > 0:
		rows, _, held, err = db.TopicFoldRange(name, q.FoldFirst, q.FoldLast)
		marker = &TopicRangeFold{First: fmt.Sprint("e", q.FoldFirst), Last: fmt.Sprint("e", q.FoldLast)}
	case q.Stubs:
		rows, _, held, err = db.TopicRangeStubs(name, q.Cursor, q.Limit, q.Before)
	default:
		rows, _, held, err = db.TopicRange(name, q.Cursor, q.Limit, q.Before)
	}
	if err != nil || rows == nil {
		return TopicRange{}, false
	}
	html, err := wswhiteboard.RenderRangeRows(rows, wswhiteboard.ViewInput{ReplyID: reg.ReplyID, Held: held}, lang)
	if err != nil {
		return TopicRange{}, false
	}
	meta := rows.Metadata()
	return TopicRange{Topic: name, RowsHTML: html, Fold: marker, FirstSeq: rows.FirstSeq, LastSeq: rows.LastSeq, Remaining: rows.Remaining, Incarnation: meta.LoadedAt, Revision: meta.Seq}, true
}

func (p *pageFake) ReadTopicEntry(reg Registration, lang, name, entry string) (TopicEntry, bool) {
	p.mu.Lock()
	db := p.ranges[reg.ReplyID]
	p.mu.Unlock()
	if db == nil {
		return TopicEntry{}, false
	}
	rows, _, _, err := db.TopicEntryBody(name, entry)
	if err != nil || rows == nil {
		return TopicEntry{}, false
	}
	body, err := wswhiteboard.RenderEntryBody(rows, wswhiteboard.ViewInput{ReplyID: reg.ReplyID}, lang)
	if err != nil {
		return TopicEntry{}, false
	}
	meta := rows.Metadata()
	return TopicEntry{Topic: name, Entry: entry, BodyHTML: body, Incarnation: meta.LoadedAt, Revision: meta.Seq}, true
}

// rangeTopicBoard is one topic of 186 entries: a leading lazy gap e1..e140
// (three 50-entry pages from before=141), the anchor e141, a middle lazy gap
// e142..e180 and tall anchors e181..e186 (one batch with e141), so the initial
// bottom window never reaches a lazy gap. Blocks of 25 put an owner-input
// system row ahead of a long system run, so page seams cut runs.
func rangeTopicBoard(edited bool) *wswhiteboard.State {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tall := strings.Repeat("A tall tail row keeps the bottom window full without reading lazy history. ", 40)
	doc := wswhiteboard.TopicDoc{Name: "range", Body: "Range topic body", Changed: 1, ChangedAt: start.Format(time.RFC3339)}
	if edited {
		doc.Body = "Edited range body marker"
	}
	for n := 1; n <= 186; n++ {
		at := start.Add(time.Duration(n) * time.Minute)
		e := wswhiteboard.Entry{ID: fmt.Sprintf("e%d", n), Kind: wswhiteboard.EntrySystem, Text: fmt.Sprintf("System note %d", n), At: at.Format(time.RFC3339)}
		switch {
		case n <= 140:
			block := (n - 1) / 25
			e.Seq = 100 + block
			switch (n - 1) % 25 {
			case 0:
				e.Inputs = []byte(fmt.Sprintf(`[{"inbox_id":"in-%d","sent_at":%d,"excerpt":"Owner note %d","chip_ids":[]}]`, block, at.Add(-30*time.Second).UnixMilli(), block))
			case 21:
				e.Kind, e.Text = wswhiteboard.EntryAgent, fmt.Sprintf("Agent reply %d", n)
			}
		case n == 141 || n > 180:
			e.Seq, e.Kind, e.Text = 900, wswhiteboard.EntryAgent, fmt.Sprintf("Anchor %d. %s", n, tall)
		default:
			e.Seq = 800
			if n == 160 {
				e.Kind, e.Text = wswhiteboard.EntryAgent, "Middle agent reply"
			}
		}
		doc.Entries = append(doc.Entries, e)
	}
	st := &wswhiteboard.State{Seq: 1, EntrySeq: 186, LoadedAt: "2026-12-06T00:00:00.000Z", Topics: []wswhiteboard.TopicDoc{doc}}
	if edited {
		st.Seq++
	}
	return st
}

func rangeTopicPage(t *testing.T, st *wswhiteboard.State, incarnation string) PageContent {
	t.Helper()
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "boardsession", LazyHistory: true})
	regions, topics, err := wswhiteboard.RenderRegionsWithTopics(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Match the production board shell, including the live-load boundary.
	topics.Shell += template.HTML(`<template data-history-images="fixture" data-board-incarnation="` + template.HTMLEscapeString(incarnation) + `"></template>`)
	return PageContent{HasBoard: true, Seq: st.Seq, BoardIncarnation: incarnation, Board: regions, BoardUnits: NewBoardUnits(topics)}
}

func rangeRegressionBoard(finding string, reloaded bool) *wswhiteboard.State {
	st := rangeTopicBoard(reloaded)
	if reloaded {
		st.LoadedAt = "2026-12-07T01:00:00.000Z"
	}
	doc := &st.Topics[0]
	if finding == "F1" {
		// A single click must cross more hidden rows than two old raw pages.
		entries := append([]wswhiteboard.Entry(nil), doc.Entries[:140]...)
		for n := 141; n <= 360; n++ {
			entries = append(entries, wswhiteboard.Entry{ID: fmt.Sprint("e", n), Seq: 700, Kind: wswhiteboard.EntrySystem,
				Text: "Stale topic nudge sent", BoardNotice: []byte(`{"stale_revision":"old"}`)})
		}
		for n, e := range doc.Entries[140:] {
			e.ID = fmt.Sprint("e", n+361)
			entries = append(entries, e)
		}
		doc.Entries, st.EntrySeq = entries, 406
	}
	if finding == "FOLD" {
		// The latest batch (all display-tail anchors) is fifty long logs;
		// all but the latest three fold over the three lazy pages above.
		start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		long := strings.Repeat("A folded log line long enough to wrap at the board width. ", 6)
		entries := append([]wswhiteboard.Entry(nil), doc.Entries[:140]...)
		for n := 141; n <= 190; n++ {
			entries = append(entries, wswhiteboard.Entry{ID: fmt.Sprint("e", n), Seq: 900, Kind: wswhiteboard.EntryAgent,
				Text: fmt.Sprintf("Log %d. %s", n, long), At: start.Add(time.Duration(n) * time.Minute).Format(time.RFC3339)})
		}
		doc.Entries, st.EntrySeq = entries, 190
	}
	if finding == "F3" {
		st.PanelCounter = 1
		for _, i := range []int{184, 185} {
			e := &doc.Entries[i]
			e.Kind, e.PanelID, e.PanelName = wswhiteboard.EntryPanel, "p1", "incarnation panel"
			e.Text = fmt.Sprintf("Panel body version %d", i)
		}
	}
	return st
}

// TestTopicRangeFoldBrowser keeps the server's latest reply eager so the
// preceding page contains a full 200-member run, two small runs (including
// e307..e311 under Compat Row 164), and enough replies to put the 80-row
// rolling limit under pressure on the next click.
func TestTopicRangeFoldBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	f := startPageFixture(t)
	st := &wswhiteboard.State{Seq: 312, EntrySeq: 312, LoadedAt: "2026-12-06T00:00:00.000Z"}
	doc := wswhiteboard.TopicDoc{Name: "range", Changed: 1}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= st.EntrySeq; i++ {
		e := wswhiteboard.Entry{ID: fmt.Sprint("e", i), Kind: wswhiteboard.EntryAgent, Seq: i,
			Text: fmt.Sprint("Range member ", i), At: start.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)}
		switch {
		case i <= 100 || i == 301 || i == 306 || i == 312:
			e.Role = wswhiteboard.EntryRoleReply
		case i%2 == 0:
			e.Kind = wswhiteboard.EntrySystem
		}
		doc.Entries = append(doc.Entries, e)
	}
	st.Topics = []wswhiteboard.TopicDoc{doc}
	db, err := wswhiteboard.CreateBoardDB(t.TempDir(), st, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f.src.mu.Lock()
	f.src.boards["boardsession"] = st
	f.src.ranges = map[string]*wswhiteboard.BoardDB{"boardsession": db}
	f.src.mu.Unlock()
	f.src.setPage("boardsession", rangeTopicPage(t, st, st.LoadedAt))
	f.d.index.Nudge("boardsession", f.project)
	f.d.index.Settle()
	for _, scenario := range []string{"retry", "jump", "restore", "budget"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			out, err := exec.CommandContext(ctx, "node", "testdata/topic-range-fold.browser.cjs", f.base, scenario).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium fold %s: %v", scenario, err)
			}
		})
	}
}

// TestTopicRangeGapBrowser drives explicit lazy-gap loads in Chromium against
// the served range route, in light and dark themes.
func TestTopicRangeGapBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	st := rangeTopicBoard(false)
	db, err := wswhiteboard.CreateBoardDB(t.TempDir(), st, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	probe, _, _, err := db.TopicRange("range", 0, 1, false)
	if err != nil || probe.Metadata().LoadedAt == "" {
		t.Fatalf("board DB incarnation: %v", err)
	}
	incarnation := probe.Metadata().LoadedAt
	first, next := rangeTopicPage(t, st, incarnation), rangeTopicPage(t, rangeTopicBoard(true), incarnation)
	f.src.mu.Lock()
	f.src.boards["boardsession"] = st
	f.src.ranges = map[string]*wswhiteboard.BoardDB{"boardsession": db}
	f.src.mu.Unlock()
	set := func(page PageContent) {
		f.src.setPage("boardsession", page)
		f.d.index.Nudge("boardsession", f.project)
		f.d.index.Settle()
	}
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { set(next); w.WriteHeader(http.StatusNoContent) }))
	defer updates.Close()
	// A board-only session scrolls the document; a live one scrolls the
	// free board column its center anchor owns.
	for _, layout := range []string{"board", "live"} {
		if layout == "live" {
			writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
				Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}}})
		}
		for _, theme := range []string{"light", "dark"} {
			t.Run(layout+"/"+theme, func(t *testing.T) {
				set(first)
				ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
				defer cancel()
				out, err := exec.CommandContext(ctx, node, "testdata/topic-range.browser.cjs", f.base, updates.URL, theme, layout).CombinedOutput()
				t.Log(string(out))
				if err != nil {
					t.Fatalf("Chromium topic range %s %s: %v", layout, theme, err)
				}
			})
		}
	}
	for _, finding := range []string{"F1", "F2", "F3", "F5", "F9", "FOLD"} {
		t.Run("regression-"+finding, func(t *testing.T) {
			f := startPageFixture(t)
			install := func(st *wswhiteboard.State) {
				db, err := wswhiteboard.CreateBoardDB(t.TempDir(), st, wswhiteboard.BoardDBOptions{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				f.src.mu.Lock()
				f.src.boards["boardsession"] = st
				f.src.ranges = map[string]*wswhiteboard.BoardDB{"boardsession": db}
				f.src.mu.Unlock()
				f.src.setPage("boardsession", rangeTopicPage(t, st, st.LoadedAt))
				f.d.index.Nudge("boardsession", f.project)
				f.d.index.Settle()
			}
			install(rangeRegressionBoard(finding, false))
			// Prepare the replacement off the HTTP handler: failures and cleanup
			// belong to the test goroutine, not a server goroutine.
			reloaded := rangeRegressionBoard(finding, true)
			reloadDB, err := wswhiteboard.CreateBoardDB(t.TempDir(), reloaded, wswhiteboard.BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { reloadDB.Close() })
			reloadPage := rangeTopicPage(t, reloaded, reloaded.LoadedAt)
			updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				f.src.mu.Lock()
				f.src.boards["boardsession"] = reloaded
				f.src.ranges["boardsession"] = reloadDB
				f.src.mu.Unlock()
				f.src.setPage("boardsession", reloadPage)
				f.d.index.Nudge("boardsession", f.project)
				f.d.index.Settle()
				w.WriteHeader(http.StatusNoContent)
			}))
			defer updates.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, "testdata/topic-range-regressions.browser.cjs", f.base, updates.URL, finding).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium %s: %v", finding, err)
			}
		})
	}
}

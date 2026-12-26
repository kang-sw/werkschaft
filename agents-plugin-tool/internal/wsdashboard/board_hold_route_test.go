package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type holdBoardSource struct {
	mu     sync.Mutex
	boards map[string]*wswhiteboard.BoardDB
}

func (s *holdBoardSource) ReadSession(reg Registration) (SessionData, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return SessionData{Fingerprint: "noboard"}, true, nil
	}
	st, rev, held := b.SnapshotWithHolds()
	fp := fmt.Sprintf("rev=%d;seq=%d;held=%v", rev, st.Seq, held)
	return SessionData{
		HasBoard:           true,
		CountPolicy:        st.OpenAskCountExcluding(held),
		OpenAskIDs:         st.OpenAskIDs(),
		OpenUnheldAskIDs:   st.OpenAskIDsExcluding(held),
		NonLiveFingerprint: fp,
		Fingerprint:        fp,
	}, true, nil
}

func (s *holdBoardSource) ReadPage(reg Registration) (PageContent, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return PageContent{}, true, nil
	}
	st, _, held := b.SnapshotWithHolds()
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
		Layout:  wswhiteboard.LayoutFull,
		ReplyID: reg.ReplyID,
		Held:    held,
	})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		return PageContent{}, false, err
	}
	return PageContent{
		HasBoard:         true,
		Seq:              st.Seq,
		BoardIncarnation: st.LoadedAt,
		Board:            regions,
	}, true, nil
}

func (s *holdBoardSource) SetBoardHold(reg Registration, itemID int, held bool) ([]int, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return nil, false, nil
	}
	ids, err := b.SetHold(itemID, held)
	return ids, true, err
}

func newTestBoardDB(t *testing.T, cmds string) *wswhiteboard.BoardDB {
	t.Helper()
	st := &wswhiteboard.State{}
	_, probs := wswhiteboard.Apply(st, cmds, wswhiteboard.Env{Now: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)})
	if len(probs) != 0 {
		t.Fatalf("Apply: %v", probs)
	}
	b, err := wswhiteboard.CreateBoardDB(filepath.Join(t.TempDir(), "board"), st, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatalf("CreateBoardDB: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func startHoldDaemonFixture(t *testing.T, boards map[string]*wswhiteboard.BoardDB, opts ...func(*DaemonOptions)) (*Daemon, string, string) {
	t.Helper()
	dir := t.TempDir()
	project := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	src := &holdBoardSource{boards: boards}
	now := time.Now()
	for rid := range boards {
		register(t, dir, rid, project, now)
	}
	// Also register one session without a board.
	register(t, dir, "noboardsess", project, now)
	d := startIndexedDaemon(t, dir, src, time.Hour, append([]func(*DaemonOptions){func(o *DaemonOptions) { o.noGitBadge = true }}, opts...)...)
	base := endpointURL(d.Endpoint(), "")
	for rid := range boards {
		waitFor(t, "index to load "+rid, func() bool {
			s, ok := d.Index().Session(rid)
			return d.Index().Loaded() && ok && s.HasBoard
		})
	}
	waitFor(t, "index to load noboardsess", func() bool {
		_, ok := d.Index().Session("noboardsess")
		return d.Index().Loaded() && ok
	})
	return d, base, project
}

func TestBoardHoldRouteContractAndRailDot(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows and daemon coordination")
	}

	b1 := newTestBoardDB(t, `
<wb:topic name="design">
  <wb:add class="policy"><wb:title>Pick cache</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
  <wb:add class="check"><wb:title>Verify backup</wb:title></wb:add>
  <wb:add class="technical"><wb:title>Ack policy</wb:title></wb:add>
  <wb:add class="policy"><wb:title>Already answered</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
<wb:answer id="4" value="a">4=a</wb:answer>
`)
	b2 := newTestBoardDB(t, `
<wb:topic name="ops">
  <wb:add class="policy"><wb:title>Second session ask</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
`)
	d, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{
		"sessone": b1,
		"sesstwo": b2,
	})

	holdURL := func(rid string) string { return base + "/s/" + rid + "/board/hold" }

	// Method gate: GET -> 405.
	if code, _ := get(t, holdURL("sessone")); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET hold = %d, want 405", code)
	}
	// Same-origin gate: foreign Origin -> 403.
	if code, _, _ := postJSON(t, holdURL("sessone"), "http://evil.example", `{"id":"1","held":true}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin hold = %d, want 403", code)
	}
	// Unknown session -> 404.
	if code, _, _ := postJSON(t, holdURL("nosuchsession"), base, `{"id":"1","held":true}`); code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", code)
	}
	// Session without a board -> 404.
	if code, _, _ := postJSON(t, holdURL("noboardsess"), base, `{"id":"1","held":true}`); code != http.StatusNotFound {
		t.Fatalf("no-board session = %d, want 404", code)
	}
	// Oversized body -> 413.
	if code, _, _ := postJSON(t, holdURL("sessone"), base, `{"id":"`+strings.Repeat("1", boardHoldBodyLimit)+`","held":true}`); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized hold body = %d, want 413", code)
	}
	// Malformed bodies -> 400.
	for _, bad := range []string{
		`{`,
		`{}`,
		`{"id":"1"}`,
		`{"held":true}`,
		`{"id":"","held":true}`,
		`{"id":"abc","held":true}`,
		`{"id":"0","held":true}`,
		`{"id":"-1","held":true}`,
		`{"id":0,"held":true}`,
		`{"id":1.5,"held":true}`,
		`{"id":"1","held":"yes"}`,
	} {
		if code, _, raw := postJSON(t, holdURL("sessone"), base, bad); code != http.StatusBadRequest {
			t.Errorf("bad body %s = %d %q, want 400", bad, code, raw)
		}
	}
	// Unknown item ID -> 404.
	if code, _, _ := postJSON(t, holdURL("sessone"), base, `{"id":"999","held":true}`); code != http.StatusNotFound {
		t.Fatalf("unknown item = %d, want 404", code)
	}
	// Non-open item -> 409.
	if code, _, _ := postJSON(t, holdURL("sessone"), base, `{"id":"4","held":true}`); code != http.StatusConflict {
		t.Fatalf("non-open item = %d, want 409", code)
	}

	decodeHeld := func(raw string) []string {
		t.Helper()
		var resp boardHoldResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("decode %q: %v", raw, err)
		}
		return resp.Held
	}

	// Clearing an unheld open item is a success no-op returning [].
	code, hdr, raw := postJSON(t, holdURL("sessone"), base, `{"id":"1","held":false}`)
	if code != http.StatusOK || hdr.Get("Cache-Control") != "no-store" || strings.TrimSpace(raw) != `{"held":[]}` {
		t.Fatalf("clear unheld = %d %q %q, want 200 no-store {\"held\":[]}", code, hdr.Get("Cache-Control"), raw)
	}

	// Initial rail: sessone has 2 open asks (policy 1 + check 2), sesstwo has 1 -> total 3.
	railRowRe := func(rid string) *regexp.Regexp {
		return regexp.MustCompile(`(?s)<div class="rs[^"]*" data-rid="` + rid + `"[^>]*>.*?<template class="shp-source"`)
	}
	_, shellHTML := get(t, base+"/s/sesstwo")
	row1 := railRowRe("sessone").FindString(shellHTML)
	if !strings.Contains(row1, `data-asks="1 2"`) || strings.Contains(row1, `data-unheld-asks`) || !strings.Contains(row1, `class="qbn"`) {
		t.Fatalf("initial sessone rail row lacks data-asks or qbn:\n%s", row1)
	}
	if head, _, _ := strings.Cut(shellHTML, `<div class="rlist"`); strings.Contains(head, `class="chip policy"`) {
		t.Fatalf("initial shell retains the removed rail header policy chip")
	}

	// Hold policy (1, also testing zero-padded DOM data-id "01"), check (2), and ack (3); repeat set on 1 is idempotent.
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`{"id":"01","held":true}`, []string{"1"}},
		{`{"id":"1","held":true}`, []string{"1"}},
		{`{"id":"3","held":true}`, []string{"1", "3"}},
		{`{"id":"2","held":true}`, []string{"1", "2", "3"}},
	} {
		code, _, raw := postJSON(t, holdURL("sessone"), base, tc.body)
		if code != http.StatusOK {
			t.Fatalf("POST %s = %d %q, want 200", tc.body, code, raw)
		}
		got := decodeHeld(raw)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("POST %s held = %v, want %v", tc.body, got, tc.want)
		}
	}

	// Wait for index Reread to reflect CountPolicy == 0 while OpenAskIDs remains "1 2".
	waitFor(t, "sessone CountPolicy to drop to 0", func() bool {
		s, ok := d.Index().Session("sessone")
		return ok && s.CountPolicy == 0 && s.OpenAskIDs == "1 2" && s.OpenUnheldAskIDs == ""
	})

	// Shell rendered from sesstwo: sessone's .qbn is hidden while data-asks="1 2" stays!
	_, shellHTML = get(t, base+"/s/sesstwo")
	row1 = railRowRe("sessone").FindString(shellHTML)
	if !strings.Contains(row1, `data-asks="1 2" data-unheld-asks=""`) {
		t.Fatalf("held sessone rail row changed data-asks or kept unheld asks:\n%s", row1)
	}
	if strings.Contains(row1, `class="qbn"`) {
		t.Fatalf("held sessone rail row still shows .qbn when all asks are held:\n%s", row1)
	}

	// Session frame for sessone renders .wb-held and aria-pressed="true" on items 1, 2, 3.
	_, frameHTML := get(t, base+"/s/sessone?frame=1")
	for _, want := range []string{
		`class="card policy wb-held" id="item-1"`,
		`class="ckrow wb-held" id="item-2"`,
		`class="arow wb-held" id="item-3"`,
		`aria-pressed="true"`,
	} {
		if !strings.Contains(frameHTML, want) {
			t.Errorf("held session frame lacks %q", want)
		}
	}

	// Unhold item 2: CountPolicy returns to 1, OpenAskIDs stays "1 2", .qbn reappears.
	code, _, raw = postJSON(t, holdURL("sessone"), base, `{"id":"2","held":false}`)
	if code != http.StatusOK || strings.TrimSpace(raw) != `{"held":["1","3"]}` {
		t.Fatalf("unhold 2 = %d %q, want 200 [1,3]", code, raw)
	}
	waitFor(t, "sessone CountPolicy to return to 1", func() bool {
		s, ok := d.Index().Session("sessone")
		return ok && s.CountPolicy == 1 && s.OpenAskIDs == "1 2" && s.OpenUnheldAskIDs == "2"
	})
	_, shellHTML = get(t, base+"/s/sesstwo")
	row1 = railRowRe("sessone").FindString(shellHTML)
	if !strings.Contains(row1, `data-asks="1 2" data-unheld-asks="2"`) || !strings.Contains(row1, `class="qbn"`) {
		t.Fatalf("unheld sessone rail row lacks data-asks or qbn:\n%s", row1)
	}
}

// TestBoardHoldLiveMultiTabSSEPropagation verifies live multi-tab propagation:
// holding an ask via HTTP updates both the active session's board SSE stream
// (.wb-held) and a second tab's rail SSE stream (inactive session's .qbn
// hides and rail header total decrements) while preserving data-asks.
func TestBoardHoldLiveMultiTabSSEPropagation(t *testing.T) {
	b1 := newTestBoardDB(t, `
<wb:topic name="design">
  <wb:add class="policy"><wb:title>Pick cache</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
`)
	b2 := newTestBoardDB(t, `
<wb:topic name="ops">
  <wb:add class="policy"><wb:title>Second session ask</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
`)
	_, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{
		"sessone": b1,
		"sesstwo": b2,
	})

	boardStream := openSSE(t, base+"/s/sessone/events?frame=1")
	railStream := openSSE(t, base+"/rail/events")

	// Drain initial frames on both streams.
	waitRegion := func(ch <-chan sseEvent, wantName string, pred func(string) bool, desc string) string {
		t.Helper()
		deadline := time.After(8 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("stream closed waiting for %s", desc)
				}
				if ev.name != "region" {
					continue
				}
				var r regionEvent
				if json.Unmarshal([]byte(ev.data), &r) != nil || r.Name != wantName {
					continue
				}
				html := string(r.HTML)
				if pred(html) {
					return html
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", desc)
			}
		}
	}

	waitRegion(boardStream, regionBoard, func(h string) bool {
		return strings.Contains(h, `id="item-1"`) && !strings.Contains(h, `wb-held`)
	}, "initial unheld board frame")
	waitRegion(railStream, regionRail, func(h string) bool {
		return strings.Contains(h, `data-rid="sessone"`) && strings.Contains(h, `class="qbn"`)
	}, "initial rail frame with qbn")

	// Hold item 1 of sessone from a second tab via POST /s/sessone/board/hold.
	if code, _, raw := postJSON(t, base+"/s/sessone/board/hold", base, `{"id":"1","held":true}`); code != http.StatusOK {
		t.Fatalf("POST hold = %d %q", code, raw)
	}

	// Tab 1's active board SSE stream receives the held markup.
	waitRegion(boardStream, regionBoard, func(h string) bool {
		return strings.Contains(h, `class="card policy wb-held" id="item-1"`)
	}, "board SSE update with wb-held")

	// Tab 2's rail SSE stream hides sessone's .qbn while keeping data-asks="1".
	railRowRe := regexp.MustCompile(`(?s)<div class="rs[^"]*" data-rid="sessone"[^>]*>.*?<template class="shp-source"`)
	waitRegion(railStream, regionRail, func(h string) bool {
		row := railRowRe.FindString(h)
		return row != "" && strings.Contains(row, `data-asks="1"`) && !strings.Contains(row, `class="qbn"`)
	}, "rail SSE update hiding sessone .qbn")
}

func (s *holdBoardSource) SetBoardHolds(reg Registration, ids []int, held bool) ([]int, []int, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return nil, nil, false, nil
	}
	changed, all, err := b.SetHolds(ids, held)
	return changed, all, true, err
}

func TestBoardHoldsRouteBatch(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="alpha"><wb:add class="check"><wb:title>Check</wb:title></wb:add><wb:add class="technical"><wb:title>Ack</wb:title></wb:add></wb:topic>`)
	_, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{"bulkhold": b})
	url := base + "/s/bulkhold/board/holds"
	if code, _ := get(t, url); code != 405 {
		t.Fatalf("method: %d", code)
	}
	if code, _, _ := postJSON(t, base+"/s/missing/board/holds", base, `{"ids":[1],"held":true}`); code != 404 {
		t.Fatalf("session: %d", code)
	}
	if code, _, _ := postJSON(t, base+"/s/noboardsess/board/holds", base, `{"ids":[1],"held":true}`); code != 404 {
		t.Fatalf("board: %d", code)
	}
	for _, body := range []string{`{}`, `{"ids":[],"held":true}`, `{"ids":[1]}`, `{"ids":[0],"held":true}`, `{"ids":[null],"held":true}`, `{"ids":[1.5],"held":true}`, `{"ids":[true],"held":true}`, `{"ids":[{}],"held":true}`, `{"ids":["x"],"held":true}`, `{"ids":[1],"held":true} trailing`, `{"ids":[` + strings.Repeat("1,", 1000) + `1],"held":true}`} {
		if code, _, raw := postJSON(t, url, base, body); code != 400 {
			t.Fatalf("%s: %d %s", body, code, raw)
		}
	}
	if code, _, _ := postJSON(t, url, base, strings.Repeat(" ", 64<<10)+`{}`); code != 413 {
		t.Fatalf("limit: %d", code)
	}
	if code, _, _ := postJSON(t, url, "https://other.invalid", `{"ids":[1],"held":true}`); code != 403 {
		t.Fatalf("origin: %d", code)
	}
	for i, want := range []string{`{"held":["1","2"],"changed":["1","2"]}`, `{"held":["1","2"],"changed":[]}`} {
		code, header, raw := postJSON(t, url, base, `{"ids":["2",1,1,999],"held":true}`)
		if code != 200 || strings.TrimSpace(string(raw)) != want || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("batch %d: %d %v %s", i, code, header, raw)
		}
	}
}

func TestBoardHoldsLiveMultiTabSSEPropagation(t *testing.T) {
	b1 := newTestBoardDB(t, `
<wb:topic name="design">
  <wb:add class="policy"><wb:title>Pick cache</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
`)
	b2 := newTestBoardDB(t, `
<wb:topic name="ops">
  <wb:add class="policy"><wb:title>Second session ask</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
</wb:topic>
`)
	_, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{
		"sessone": b1,
		"sesstwo": b2,
	})

	boardStream := openSSE(t, base+"/s/sessone/events?frame=1")
	railStream := openSSE(t, base+"/rail/events")

	// Drain initial frames on both streams.
	waitRegion := func(ch <-chan sseEvent, wantName string, pred func(string) bool, desc string) string {
		t.Helper()
		deadline := time.After(8 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("stream closed waiting for %s", desc)
				}
				if ev.name != "region" {
					continue
				}
				var r regionEvent
				if json.Unmarshal([]byte(ev.data), &r) != nil || r.Name != wantName {
					continue
				}
				html := string(r.HTML)
				if pred(html) {
					return html
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", desc)
			}
		}
	}

	waitRegion(boardStream, regionBoard, func(h string) bool {
		return strings.Contains(h, `id="item-1"`) && !strings.Contains(h, `wb-held`)
	}, "initial unheld board frame")
	waitRegion(railStream, regionRail, func(h string) bool {
		return strings.Contains(h, `data-rid="sessone"`) && strings.Contains(h, `class="qbn"`)
	}, "initial rail frame with qbn")

	// Hold item 1 of sessone from a second tab via POST /s/sessone/board/holds.
	if code, _, raw := postJSON(t, base+"/s/sessone/board/holds", base, `{"ids":["1"],"held":true}`); code != http.StatusOK {
		t.Fatalf("POST hold = %d %q", code, raw)
	}

	// Tab 1's active board SSE stream receives the held markup.
	waitRegion(boardStream, regionBoard, func(h string) bool {
		return strings.Contains(h, `class="card policy wb-held" id="item-1"`)
	}, "board SSE update with wb-held")

	// Tab 2's rail SSE stream hides sessone's .qbn while keeping data-asks="1".
	railRowRe := regexp.MustCompile(`(?s)<div class="rs[^"]*" data-rid="sessone"[^>]*>.*?<template class="shp-source"`)
	waitRegion(railStream, regionRail, func(h string) bool {
		row := railRowRe.FindString(h)
		return row != "" && strings.Contains(row, `data-asks="1"`) && !strings.Contains(row, `class="qbn"`)
	}, "rail SSE update hiding sessone .qbn")
}

func (s *holdBoardSource) SetOpenBoardHolds(reg Registration, topics []string, bound *wswhiteboard.OpenHoldBound) ([]int, []int, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return nil, nil, false, nil
	}
	changed, all, err := b.SetOpenHolds(topics, bound)
	return changed, all, true, err
}

func TestBoardHoldsRouteAllOpen(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="alpha"><wb:add class="policy"><wb:title>Pick</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="check"><wb:title>Check</wb:title></wb:add></wb:topic><wb:topic name="beta"><wb:add class="technical"><wb:title>Ack</wb:title></wb:add><wb:add class="check"><wb:title>Done</wb:title></wb:add></wb:topic><wb:topic name="gamma"><wb:add class="policy"><wb:title>Later</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add></wb:topic><wb:answer id="4" value="a">done</wb:answer>`)
	_, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{"allopen": b})
	url := base + "/s/allopen/board/holds"
	for _, body := range []string{
		`{"all_open":true}`,
		`{"all_open":true,"held":false}`,
		`{"all_open":true,"held":true,"ids":[1]}`,
		`{"all_open":"yes","held":true}`,
		`{"all_open":true,"held":true,"topics":"alpha"}`,
		`{"held":true,"topics":["alpha"]}`,
		`{"ids":[1],"held":true,"topics":["alpha"]}`,
		`{"all_open":false,"held":true,"topics":["alpha"]}`,
	} {
		if code, _, raw := postJSON(t, url, base, body); code != 400 {
			t.Fatalf("%s: %d %s", body, code, raw)
		}
	}
	if code, _, _ := postJSON(t, base+"/s/noboardsess/board/holds", base, `{"all_open":true,"held":true}`); code != 404 {
		t.Fatalf("no board: %d", code)
	}
	// Explicit ids hold item 3 first: all_open keeps it held but out of changed.
	if code, _, raw := postJSON(t, url, base, `{"ids":[3],"held":true}`); code != 200 || strings.TrimSpace(string(raw)) != `{"held":["3"],"changed":["3"]}` {
		t.Fatalf("explicit: %d %s", code, raw)
	}
	for _, step := range []struct{ body, want string }{
		{`{"all_open":true,"held":true,"topics":["nosuch"]}`, `{"held":["3"],"changed":[]}`},
		{`{"all_open":true,"held":true,"ids":[],"topics":["alpha","beta","nosuch"]}`, `{"held":["1","2","3"],"changed":["1","2"]}`},
		{`{"all_open":true,"held":true,"topics":[]}`, `{"held":["1","2","3","5"],"changed":["5"]}`},
		{`{"all_open":true,"held":true}`, `{"held":["1","2","3","5"],"changed":[]}`},
	} {
		code, header, raw := postJSON(t, url, base, step.body)
		if code != 200 || strings.TrimSpace(string(raw)) != step.want || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v %s, want %s", step.body, code, header, raw, step.want)
		}
	}
	if got := b.HeldIDs(); fmt.Sprint(got) != "[1 2 3 5]" {
		t.Fatalf("persisted holds = %v", got)
	}
}

// TestBoardHoldsRouteAllOpenBound pins the confirmed-scope bound: a stale
// expect_count/max_id answers 409 with the scope's current unheld count and
// writes nothing; the bound fields need all_open.
func TestBoardHoldsRouteAllOpenBound(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="alpha"><wb:add class="policy"><wb:title>Pick</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="check"><wb:title>Check</wb:title></wb:add></wb:topic><wb:topic name="beta"><wb:add class="technical"><wb:title>Ack</wb:title></wb:add></wb:topic>`)
	_, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{"bound": b})
	url := base + "/s/bound/board/holds"
	for _, body := range []string{
		`{"ids":[1],"held":true,"expect_count":1}`,
		`{"ids":[1],"held":true,"max_id":1}`,
		`{"held":true,"expect_count":1}`,
		`{"all_open":true,"held":true,"max_id":3}`,
		`{"all_open":true,"held":true,"expect_count":-1}`,
		`{"all_open":true,"held":true,"expect_count":1,"max_id":0}`,
		`{"all_open":true,"held":true,"expect_count":"2"}`,
	} {
		if code, _, raw := postJSON(t, url, base, body); code != 400 {
			t.Fatalf("%s: %d %s", body, code, raw)
		}
	}
	for _, step := range []struct {
		body string
		code int
		want string
	}{
		{`{"all_open":true,"held":true,"topics":["alpha"],"expect_count":1,"max_id":1}`, 409, `{"count":2,"max_id":2}`},
		{`{"all_open":true,"held":true,"expect_count":3,"max_id":2}`, 409, `{"count":3,"max_id":3}`},
		{`{"all_open":true,"held":true,"topics":["alpha"],"expect_count":2,"max_id":2}`, 200, `{"held":["1","2"],"changed":["1","2"]}`},
		{`{"all_open":true,"held":true,"expect_count":2}`, 409, `{"count":1,"max_id":3}`},
		{`{"all_open":true,"held":true,"expect_count":1}`, 200, `{"held":["1","2","3"],"changed":["3"]}`},
		{`{"all_open":true,"held":true,"expect_count":0}`, 200, `{"held":["1","2","3"],"changed":[]}`},
	} {
		before := fmt.Sprint(b.HeldIDs())
		code, header, raw := postJSON(t, url, base, step.body)
		if code != step.code || strings.TrimSpace(string(raw)) != step.want || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v %s, want %d %s", step.body, code, header, raw, step.code, step.want)
		}
		if code == 409 && fmt.Sprint(b.HeldIDs()) != before {
			t.Fatalf("%s: 409 wrote holds %s -> %v", step.body, before, b.HeldIDs())
		}
	}
}

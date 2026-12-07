package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestDashboardReadPageServesTheBoard pins the served board: the full
// layout, the same fragments the static page renders when no file target is
// involved, and the served link rule otherwise (a file target is an action
// link to the file view inside the root and a copy-only action link outside
// it, an absolute image outside it the image route marked data-out, ticket
// rows are path text, never a file: URL or a relative href), with
// no session key anywhere in what reaches the browser.
func TestDashboardReadPageServesTheBoard(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}

	if _, ok, err := src.ReadPage(wsdashboard.Registration{ReplyID: "nosuchsession", Project: f.root}); ok || err != nil {
		t.Fatal("ReadPage read an unknown reply-id")
	}

	// No board yet: the session still reads, with no board.
	page := readPageOK(t, src, reg)
	if page.HasBoard || pageBoardHTML(page) != "" || page.Board.Panels != "" {
		t.Fatalf("a session without a board = %+v", page)
	}

	// A board without file targets: the regions are what the static full
	// page shows, but for the topic bar's bulk-answer count chips and the
	// served-only lazy-history image stamp.
	f.call(t, "todo.add", map[string]any{"key": "step", "title": "a step"})
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>a question</wb:title><wb:why>plain reason</wb:why></wb:add></wb:topic>`)
	page = readPageOK(t, src, reg)
	if !page.HasBoard || page.Seq == 0 || pageBoardHTML(page) == "" || page.Board.Panels == "" {
		t.Fatalf("board page = %+v", page)
	}
	servedBoard := string(pageBoardHTML(page))
	imageStamp := `<template data-history-images="` + boardWatchStamp(nil) + `"`
	if page.BoardIncarnation != "" {
		imageStamp += ` data-board-incarnation="` + stdhtml.EscapeString(page.BoardIncarnation) + `"`
	}
	imageStamp += `></template>`
	if !strings.HasSuffix(servedBoard, imageStamp) {
		t.Fatal("served board lacks the empty history image stamp")
	}
	if panelHTML(string(page.Board.Panels), "tickets") != "" {
		t.Fatal("served page must omit retired #p-tickets panel")
	}
	if panelHTML(string(page.Board.Panels), "mailbox") != "" {
		t.Fatal("served page must omit retired #p-mailbox panel")
	}
	if panelHTML(string(page.Board.Panels), "todo") == "" {
		t.Fatal("served page lacks #p-todo panel")
	}

	// File targets are action links under the served rule; retired #p-tickets stays absent.
	writeTicket(t, f.root, "ready", "261101-feat-ready-one", "Ready one")
	writeTicket(t, f.root, "todo", "261102-feat-todo-one", "Todo one")
	inside := filepath.ToSlash(filepath.Join(f.root, "docs", "inside.md"))
	outside := filepath.ToSlash(filepath.Join(t.TempDir(), "out.png"))
	f.update(t, fmt.Sprintf(`<wb:topic name="t"><wb:add class="policy"><wb:title>files</wb:title><wb:option>a</wb:option><wb:option>b</wb:option><wb:why>see [the plan](./ai-docs/plan.md) and [inside](%s) and ![shot](shots/a.png) and ![away](%s)</wb:why></wb:add></wb:topic>`, inside, outside))
	page = readPageOK(t, src, reg)
	html := string(pageBoardHTML(page)) + string(page.Board.Panels)
	for _, want := range []string{
		`<a href="/s/` + reg.ReplyID + `/file?path=ai-docs%2Fplan.md" data-wl="file" data-rel="ai-docs/plan.md" data-abs="` + filepath.Join(f.root, "ai-docs", "plan.md") + `" title="ai-docs/plan.md">the plan</a>`,
		`<a href="/s/` + reg.ReplyID + `/file?path=docs%2Finside.md" data-wl="file" data-rel="docs/inside.md" data-abs="` + filepath.Join(f.root, "docs", "inside.md") + `" title="docs/inside.md">inside</a>`,
		// An image inside the root is the image route; one outside it,
		// written absolute, is the image route too, marked data-out with its
		// absolute path (the route serves it to a loopback viewer only, and
		// the page puts the path back where it fails to load).
		`<img src="/s/` + reg.ReplyID + `/image?path=shots%2Fa.png" alt="shot"/>`,
		`<img src="/s/` + reg.ReplyID + `/image?path=` + url.QueryEscape(outside) + `" data-out="" data-abs="` + filepath.FromSlash(outside) + `" alt="away"/>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("served page missing %q", want)
		}
	}
	if panelHTML(string(page.Board.Panels), "tickets") != "" || panelHTML(string(page.Board.Panels), "mailbox") != "" {
		t.Error("served page rendered retired #p-tickets or #p-mailbox")
	}
	if strings.Contains(html, "file:") {
		t.Error("served page carries a file: URL")
	}
	imageRoute := "/s/" + reg.ReplyID + "/image?path="
	fileView := "/s/" + reg.ReplyID + "/file?path="
	for _, m := range hrefPattern.FindAllStringSubmatch(html, -1) {
		if !strings.HasPrefix(m[1], "#") && !strings.HasPrefix(m[1], "http://") && !strings.HasPrefix(m[1], "https://") && !strings.HasPrefix(m[1], imageRoute) && !strings.HasPrefix(m[1], fileView) {
			t.Errorf("served page carries a relative reference %q", m[0])
		}
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), f.key) {
		t.Fatal("the page content carries the session key")
	}

	// The stored board is untouched by a page read.
	before, _ := f.s.sessions.readState(f.key, partAll)
	readPageOK(t, src, reg)
	after, _ := f.s.sessions.readState(f.key, partAll)
	b1, _ := json.Marshal(before.Whiteboard)
	b2, _ := json.Marshal(after.Whiteboard)
	if string(b1) != string(b2) {
		t.Fatalf("ReadPage changed the stored board:\n%s\n%s", b1, b2)
	}
}

// TestDashboardServedPageRendersTopicBodyInAFrame pins the served board's
// migrated topic body: one sandboxed panel-frame placeholder per body (opaque origin, no
// allow-same-origin, since the daemon's routes accept messages and steer
// sessions), its text and inline HTML in the frame's document, every file
// image left as path text marked for the host's relay (never its bytes
// inlined, since the frame sends no cookie): a local one on the image route
// and an absolute one outside the root alike, with the frame listing those
// image route URLs, and no Now slot. The pages written to disk carry no relay.
func TestDashboardServedPageRendersTopicBodyInAFrame(t *testing.T) {
	f := newWhiteboardFixture(t)
	now := time.Now()
	src := dashboardPageSource(t, &now, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	mustWrite(t, f.root, "shots/a.png", "not-really-a-png")
	outDir := t.TempDir()
	mustWrite(t, outDir, "away.png", "outside-bytes")
	outside := filepath.ToSlash(filepath.Join(outDir, "away.png"))
	f.update(t, "<wb:topic name=\"Rollout\"><wb:add class=\"technical\"><wb:title>an item</wb:title></wb:add></wb:topic>\n"+
		"<wb:topic name=\"Rollout\"><wb:body>\n## 배경\n본문 body-marker <details><summary>more</summary>raw</details>\n\n![shot](shots/a.png) ![away]("+outside+")\n</wb:body></wb:topic>\n"+
		"<wb:topic name=\"Body only\"><wb:body>\nsecond-marker\n</wb:body></wb:topic>")
	html := string(pageBoardHTML(readPageOK(t, src, reg)))

	if strings.Contains(html, `id="wb-now"`) || strings.Contains(html, `class="now`) {
		t.Errorf("the served board carries a Now slot:\n%.600s", html)
	}
	frames := regexp.MustCompile(`<div class="doc-frame" title="([^"]*)" data-doc="([^"]*)" data-doc-key="([^"]*)" data-topic="([^"]*)" data-entry="(e[1-9][0-9]*)"(?: data-relay="[^"]*")? data-sandbox="([^"]*)" data-srcdoc="([^"]*)"></div>`).FindAllStringSubmatch(html, -1)
	if len(frames) != 2 || strings.Count(html, `<div class="doc-frame"`) != 2 {
		t.Fatalf("panel-frame placeholders = %d, want one per migrated topic body:\n%.600s", len(frames), html)
	}
	docs, entries := map[string]string{}, map[string]string{}
	for _, m := range frames {
		if m[1] != m[4]+"/"+m[5] || m[2] != "entry:"+m[5] || m[3] != m[2] {
			t.Errorf("panel frame identity/provenance differs: %v", m[1:6])
		}
		if m[6] != "allow-scripts allow-popups allow-popups-to-escape-sandbox" || strings.Contains(m[6], "allow-same-origin") {
			t.Errorf("frame sandbox = %q", m[6])
		}
		docs[m[4]], entries[m[4]] = stdhtml.UnescapeString(m[7]), m[5]
	}
	rollout := docs["Rollout"]
	for _, want := range []string{"본문 body-marker", "<details><summary>more</summary>raw</details>"} {
		if !strings.Contains(rollout, want) {
			t.Errorf("the Rollout frame document lacks %q:\n%.800s", want, rollout)
		}
	}
	if strings.Contains(rollout, `src="/s/`) {
		t.Errorf("a frame image must be inlined or relayed, never loaded through the cookie-gated route")
	}
	// A local image carries its version, an outside one none.
	info, err := os.Stat(filepath.Join(f.root, "shots", "a.png"))
	if err != nil {
		t.Fatal(err)
	}
	local := "/s/" + reg.ReplyID + "/image?path=" + url.QueryEscape("shots/a.png") + "&v=" + strconv.FormatInt(info.ModTime().UnixNano(), 36) + "." + strconv.FormatInt(info.Size(), 36)
	relay := "/s/" + reg.ReplyID + "/image?path=" + url.QueryEscape(outside)
	for _, want := range []string{`<span class="img-text" data-relay="` + stdhtml.EscapeString(local) + `">shot `, `<span class="img-text" data-relay="` + relay + `">away `} {
		if !strings.Contains(rollout, want) {
			t.Errorf("the Rollout frame document lacks the relay marker %q:\n%.1200s", want, rollout)
		}
	}
	if strings.Contains(rollout, base64.StdEncoding.EncodeToString([]byte("outside-bytes"))) || strings.Contains(rollout, "data:image/") {
		t.Errorf("a file image must never be inlined into the frame")
	}
	if want := `data-topic="Rollout" data-entry="` + entries["Rollout"] + `" data-relay="` + stdhtml.EscapeString(local+" "+relay) + `" data-sandbox=`; !strings.Contains(html, want) {
		t.Errorf("the Rollout frame lacks its relay list %q", want)
	}
	if strings.Contains(html, `data-topic="Body only" data-entry="`+entries["Body only"]+`" data-relay`) {
		t.Errorf("a body without an outside image must list no relay")
	}
	if !strings.Contains(docs["Body only"], "second-marker") {
		t.Errorf("a topic with a body and no items must render its frame: %v", docs)
	}
	if strings.Contains(html, "<details><summary>more") {
		t.Errorf("a body's raw HTML must reach the served page only inside its frame's document")
	}
}

func TestDashboardBoardShellIncarnation(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	for _, incarnation := range []string{`reload&"<board>`, ""} {
		for _, projected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q/projected=%v", incarnation, projected), func(t *testing.T) {
				state := &wswhiteboard.State{LoadedAt: incarnation}
				record := sessionRecord{Whiteboard: state}
				record.Root = f.root
				if projected {
					record.boardDisplay = wswhiteboard.ProjectState(*state, wswhiteboard.DisplayTail)
					// Projection metadata is authoritative for the rendered view.
					record.Whiteboard = &wswhiteboard.State{LoadedAt: "wrong-full-state"}
				}
				board, ok := src.renderBoardNow(f.key, record, f.replyID(), "en")
				if !ok {
					t.Fatal("board render failed")
				}
				want := `<template data-history-images="` + boardWatchStamp(nil) + `"`
				if incarnation != "" {
					want += ` data-board-incarnation="reload&amp;&#34;&lt;board&gt;"`
				}
				want += `></template>`
				if !strings.HasSuffix(string(board.units.HTML("")), want) {
					t.Fatalf("board shell missing escaped marker %s", want)
				}
			})
		}
	}
}

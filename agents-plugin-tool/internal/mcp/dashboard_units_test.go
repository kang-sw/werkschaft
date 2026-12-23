package mcp

import (
	"fmt"
	"html/template"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// pageBoardHTML is an explicit output demand for tests of served markup.
// Production ReadPageLangTiming leaves the aggregate empty.
func pageBoardHTML(page wsdashboard.PageContent) template.HTML {
	if page.BoardUnits != nil {
		return page.BoardUnits.HTML("")
	}
	return page.Board.Board
}

func TestDashboardOutsideLinkTraversalMatchesAggregateOrder(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	away := filepath.ToSlash(t.TempDir())
	var commands strings.Builder
	fmt.Fprintf(&commands, `<wb:topic name="live"><wb:body>[doc](%s/doc.md) ![image](%s/image.png)</wb:body><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>a</wb:option><wb:option>b</wb:option><wb:why>[why](%s/why.md) [dup](%s/doc.md)</wb:why></wb:add></wb:topic>`, away, away, away, away)
	for i := 0; i < wswhiteboard.ClosedCap+4; i++ {
		fmt.Fprintf(&commands, `<wb:topic name="closed-%d"><wb:body>[body](%s/closed-%d.md)</wb:body><wb:log>[log](%s/log-%d.md)</wb:log><wb:close result="done"/></wb:topic>`, i, away, i, away, i)
	}
	f.update(t, commands.String())
	// A real waiter: the shown "live" topic waits on the oldest closed
	// topic, which the default window defers, so the synthesized closed
	// pass must carry the same non-empty Waiters/Anchors as the rebuild.
	f.update(t, `<wb:topic name="live"><wb:state value="waiting" on="topic:closed-0"/></wb:topic>`)
	got, ok := src.ReadOutsideLinks(reg)
	if !ok {
		t.Fatal("missing session")
	}
	_, _, record, ok, err := src.lookupRecordMode(reg, boardReadFull, true, false)
	if err != nil || !ok {
		t.Fatal(err)
	}
	in := servedViewInput(record, reg.ReplyID)
	in.DocImageSrc, in.LazyHistory = nil, false
	var want []string
	in.FileActions, in.OutsideImage = wsdashboard.RecordOutsideLinks(in.FileActions, in.OutsideImage, func(abs string) { want = append(want, abs) })
	if _, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(record.Whiteboard, in)); err != nil {
		t.Fatal(err)
	}
	// Waiting-fixture parity: the deferred closed topic carries the
	// waiter's Anchor, and the synthesized closed view matches the
	// rebuilt closed window on Anchor/Waiters/Dependencies and counters.
	plainIn := in
	plainIn.FileActions, plainIn.OutsideImage = nil, nil
	defaultView := wswhiteboard.BuildView(record.Whiteboard, plainIn)
	plainIn.Closed = &wswhiteboard.ClosedWindow{From: wswhiteboard.ClosedCap, N: len(record.Whiteboard.ClosedTopics)}
	rebuiltView := wswhiteboard.BuildView(record.Whiteboard, plainIn)
	synth := closedOutsideLinkView(defaultView)
	if synth.ClosedNext != rebuiltView.ClosedNext || synth.ClosedMore != rebuiltView.ClosedMore {
		t.Fatalf("closed counters differ: synth next=%d more=%d, rebuilt next=%d more=%d",
			synth.ClosedNext, synth.ClosedMore, rebuiltView.ClosedNext, rebuiltView.ClosedMore)
	}
	rebuiltByName := map[string]wswhiteboard.TopicView{}
	for _, topic := range rebuiltView.Topics {
		rebuiltByName[topic.Name] = topic
	}
	waiterSeen := false
	for _, topic := range synth.Topics {
		rebuilt, ok := rebuiltByName[topic.Name]
		if !ok {
			t.Fatalf("synthesized topic %q missing from the rebuilt closed window", topic.Name)
		}
		if topic.Anchor != rebuilt.Anchor || !reflect.DeepEqual(topic.Waiters, rebuilt.Waiters) || !reflect.DeepEqual(topic.Dependencies, rebuilt.Dependencies) {
			t.Fatalf("synthesized topic %q anchor/waiters differ from rebuilt:\ngot  anchor=%q waiters=%+v deps=%+v\nwant anchor=%q waiters=%+v deps=%+v",
				topic.Name, topic.Anchor, topic.Waiters, topic.Dependencies, rebuilt.Anchor, rebuilt.Waiters, rebuilt.Dependencies)
		}
		for _, waiter := range topic.Waiters {
			if waiter.Anchor != "" {
				waiterSeen = true
			}
		}
	}
	if !waiterSeen {
		t.Fatal("waiting fixture produced no non-empty Waiters anchor on a deferred closed topic")
	}
	liveDeps := false
	for _, topic := range defaultView.Topics {
		if topic.Name == "live" {
			for _, dep := range topic.Dependencies {
				if dep.Topic == "closed-0" {
					liveDeps = true
				}
			}
		}
	}
	if !liveDeps {
		t.Fatal("live topicDependencies do not name the deferred closed-0")
	}
	in.Closed = &wswhiteboard.ClosedWindow{From: wswhiteboard.ClosedCap, N: len(record.Whiteboard.ClosedTopics)}
	if _, err := wswhiteboard.RenderClosedTopics(wswhiteboard.BuildView(record.Whiteboard, in)); err != nil {
		t.Fatal(err)
	}
	if len(want) < wswhiteboard.ClosedCap+4 || !reflect.DeepEqual(got, want) {
		t.Fatalf("outside-link order/duplicates differ:\ngot %v\nwant %v", got, want)
	}
}

// TestDashboardReadOutsideLinksListsTheBoardsTargetsOutsideTheRoot pins the
// list the dashboard's outside-link route checks a click against: the
// absolute path of every file target outside the session root that the
// board links, from a topic body, an item, an image, and a closed topic
// past the board's cap, each as the page's own link carries it (data-abs);
// a target inside the root, a URL, and a path the board only carries inside
// a code span (no link on the page) are not on it; a session without a board lists nothing, and an
// unknown session is not read.
func TestDashboardReadOutsideLinksListsTheBoardsTargetsOutsideTheRoot(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	if _, ok := src.ReadOutsideLinks(wsdashboard.Registration{ReplyID: "nosuchsession", Project: f.root}); ok {
		t.Fatal("ReadOutsideLinks read an unknown reply-id")
	}
	if links, ok := src.ReadOutsideLinks(reg); !ok || len(links) != 0 {
		t.Fatalf("a session without a board = %v %v, want an empty list", links, ok)
	}

	away := t.TempDir()
	abs := func(name string) string { return filepath.Join(away, name) }
	slash := func(name string) string { return filepath.ToSlash(abs(name)) }
	var cmds strings.Builder
	fmt.Fprintf(&cmds, `<wb:topic name="t"><wb:body>a [report](%s) and [inside](./docs/in.md) and [site](https://example.com/x.html), not `+"`cat %s`"+`</wb:body>`, slash("report.html"), slash("mentioned.txt"))
	fmt.Fprintf(&cmds, `<wb:add class="policy"><wb:title>q</wb:title><wb:option>a</wb:option><wb:option>b</wb:option><wb:why>see [notes](%s), ![shot](%s), and [up](../sibling/up.md)</wb:why></wb:add></wb:topic>`, slash("notes.md"), slash("shot.png"))
	// 31 closed topics: the oldest closed one falls past the board's cap.
	for i := 1; i <= wswhiteboard.ClosedCap+1; i++ {
		fmt.Fprintf(&cmds, `<wb:topic name="c%d"><wb:body>old [log](%s)</wb:body></wb:topic><wb:topic name="c%d"><wb:close result="Done."/></wb:topic>`, i, slash(fmt.Sprintf("log%d.txt", i)), i)
	}
	f.update(t, cmds.String())

	links, ok := src.ReadOutsideLinks(reg)
	if !ok {
		t.Fatal("ReadOutsideLinks found no session")
	}
	got := map[string]bool{}
	for _, l := range links {
		got[l] = true
	}
	want := []string{abs("report.html"), abs("notes.md"), abs("shot.png"), filepath.Join(filepath.Dir(f.root), "sibling", "up.md"), abs("log1.txt"), abs(fmt.Sprintf("log%d.txt", wswhiteboard.ClosedCap+1))}
	for _, w := range want {
		if !got[w] {
			t.Errorf("the list lacks %s: %v", w, links)
		}
	}
	for l := range got {
		if strings.HasPrefix(l, f.root+string(filepath.Separator)) || strings.Contains(l, "mentioned") || strings.Contains(l, "example.com") {
			t.Errorf("the list holds %s", l)
		}
	}
	// The list is the page's own: each path is one a served link carries.
	page := readPageOK(t, src, reg)
	if board := string(pageBoardHTML(page)); !strings.Contains(board, `data-abs="`+abs("notes.md")+`"`) {
		t.Errorf("the served board does not carry the listed path as a link's data-abs:\n%.600s", board)
	}
}

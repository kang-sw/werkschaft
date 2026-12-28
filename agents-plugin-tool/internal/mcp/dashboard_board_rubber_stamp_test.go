package mcp

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/html"
)

// Observe the real committed control even when a page lacks a composer.
func stampsShown(t *testing.T, markup string) []string {
	t.Helper()
	root, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	var visit func(*html.Node, string)
	visit = func(n *html.Node, topic string) {
		for _, attr := range n.Attr {
			if n.Data == "section" && attr.Key == "data-topic" {
				topic = attr.Val
			}
			if n.Data == "button" && attr.Key == "data-stamp-committed" && attr.Val == "on" {
				out = append(out, topic)
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child, topic)
		}
	}
	visit(root, "")
	slices.Sort(out)
	return out
}

// stampPages reads one board through every served path.
type stampPages struct {
	*stagedStoreFixture
	src  *DashboardSessionSource
	reg  wsdashboard.Registration
	json *wswhiteboard.BoardProjection
}

func newStampPages(t *testing.T) *stampPages {
	t.Helper()
	f := newStagedStoreFixture(t, newWhiteboardFixture(t), "alpha", "beta")
	p := &stampPages{stagedStoreFixture: f, src: dashboardPageSource(t, nil, f.boards), reg: wsdashboard.Registration{ReplyID: f.reply, Project: f.root}}
	for range 3 {
		p.check(t, "warm")
	}
	p.src.boards.topicRenders = map[string]int{}
	p.src.history.renders = map[string]int{}
	return p
}

// check wants the stamps shown by the page, the board JSON, the topic history
// and an uncached render, and returns the topics the board JSON would patch on
// a page that shows the previous check.
func (p *stampPages) check(t *testing.T, step string, want ...string) (patched []string) {
	t.Helper()
	page := readPageOK(t, p.src, p.reg)
	if got := stampsShown(t, string(pageBoardHTML(page))); !slices.Equal(got, want) {
		t.Fatalf("%s: page shows %q, want %q", step, got, want)
	}
	jsonPage, ok, err := p.src.ReadPageBoardJSON(p.reg, "", nil)
	if err != nil || !ok {
		t.Fatalf("%s: board JSON ok=%v err=%v", step, ok, err)
	}
	if got := stampsShown(t, jsonPage.BoardProjection.AssembleBoardHTML()); !slices.Equal(got, want) {
		t.Fatalf("%s: board JSON shows %q, want %q", step, got, want)
	}
	history := historyHTML(t, p.src, p.reg, "alpha", "beta")
	if got := stampsShown(t, history["alpha"]+history["beta"]); !slices.Equal(got, want) {
		t.Fatalf("%s: history shows %q, want %q", step, got, want)
	}
	_, _, record, ok, err := p.src.lookupRecord(p.reg)
	if err != nil || !ok {
		t.Fatalf("%s: record ok=%v err=%v", step, ok, err)
	}
	if full, ok := p.src.renderBoardNow(p.key, record, p.reply, ""); !ok || full.regions != page.Board {
		t.Fatalf("%s: the page differs from an uncached render", step)
	}
	if delta, changed := jsonPage.BoardProjection.DeltaFrom(p.json); changed {
		patched = slices.Sorted(maps.Keys(delta.TopicUpserts))
	}
	p.json = jsonPage.BoardProjection
	return patched
}

// renders returns and resets the topic renders of the page and the history.
func (p *stampPages) renders() (page, history map[string]int) {
	page, history = p.src.boards.topicRenders, p.src.history.renders
	p.src.boards.topicRenders, p.src.history.renders = map[string]int{}, map[string]int{}
	return page, history
}

// A stamp moves no board revision, yet reaches a page that is already cached,
// and only its own topic renders again.
func TestDashboardBoardRubberStampPatchesCachedBoard(t *testing.T) {
	p := newStampPages(t)
	revision := p.boards.Revision(p.root, p.key)
	one := map[string]int{"alpha": 1}

	for _, step := range []struct {
		name  string
		on    bool
		shown []string
	}{{"on", true, []string{"alpha"}}, {"off", false, nil}} {
		p.deliver(t, p.prepared(t, "ship it", p.stamp("alpha", step.on)))
		if patched := p.check(t, step.name, step.shown...); !slices.Equal(patched, []string{"alpha"}) {
			t.Fatalf("%s: patched %q, want alpha alone", step.name, patched)
		}
		if page, history := p.renders(); !maps.Equal(page, one) || !maps.Equal(history, one) {
			t.Fatalf("%s: page rendered %v, history %v, want alpha once each", step.name, page, history)
		}
		if patched := p.check(t, step.name+" again", step.shown...); patched != nil {
			t.Fatalf("%s: an unchanged board patched %q", step.name, patched)
		}
		if page, history := p.renders(); len(page)+len(history) != 0 {
			t.Fatalf("%s: an unchanged board rendered %v and %v", step.name, page, history)
		}
	}
	if got := p.boards.Revision(p.root, p.key); got != revision {
		t.Fatalf("revision moved %d -> %d", revision, got)
	}
	if n := p.nudges.Load(); n != 0 {
		t.Fatalf("stamps nudged the agent %d times", n)
	}
}

// The page shows what is stored. What is only withheld from the lead changes
// nothing on it.
func TestDashboardBoardRubberStampShowsCommittedState(t *testing.T) {
	p := newStampPages(t)
	id := p.prepared(t, "ship it", p.stamp("alpha", true))
	if patched := p.check(t, "undelivered"); patched != nil {
		t.Fatalf("an undelivered stamp patched %q", patched)
	}
	p.deliver(t, id)
	p.check(t, "on", "alpha")
	p.renders()

	p.withBoard(t, func(board *wswhiteboard.BoardDB) { board.MaskRubberStamps(true) })
	p.want(t, "masked", nil, "alpha")
	if patched := p.check(t, "masked", "alpha"); patched != nil {
		t.Fatalf("the mask patched %q", patched)
	}
	p.withBoard(t, func(board *wswhiteboard.BoardDB) { board.MaskRubberStamps(false) })

	p.fail.Store(true)
	p.deliver(t, p.prepared(t, "stop", p.stamp("alpha", false))) // the journal keeps it for the replay
	p.want(t, "off pending", nil, "alpha")
	if patched := p.check(t, "off pending", "alpha"); patched != nil {
		t.Fatalf("the pending OFF patched %q", patched)
	}
	if page, history := p.renders(); len(page)+len(history) != 0 {
		t.Fatalf("withholding rendered %v and %v", page, history)
	}

	p.fail.Store(false)
	if err := p.src.ReplayStagedActions(p.reg); err != nil {
		t.Fatal(err)
	}
	p.check(t, "off stored")
}

// Closing a topic ends its stamp, also on the page.
func TestDashboardBoardRubberStampEndsWithClose(t *testing.T) {
	p := newStampPages(t)
	p.deliver(t, p.prepared(t, "ship it", p.stamp("alpha", true), p.stamp("beta", true)))
	p.check(t, "on", "alpha", "beta")
	p.update(t, `<wb:topic name="alpha"><wb:close/></wb:topic>`)
	p.check(t, "closed", "beta")
	if html, ok := p.src.ReadClosedTopics(p.reg, "", 0, 1); !ok || len(stampsShown(t, string(html))) != 0 {
		t.Fatalf("closed topics read=%v show %q", ok, stampsShown(t, string(html)))
	}
}

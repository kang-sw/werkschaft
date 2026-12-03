package wswhiteboard

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The topic header: the recap, updated time, topic note, and closed-topic cap.

// Closed topics show their latest recap in the head on both board layouts.
func TestClosedTopicRendersLatestRecap(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:log>Earlier line</wb:log><wb:panel recap="Latest recap">Panel content</wb:panel><wb:close/></wb:topic>`)
	for _, layout := range layouts() {
		out := render(t, BuildView(st, ViewInput{Layout: layout, ReplyID: "r"}))
		wantAll(t, out, `<span class="tname" title="t">t</span>`, `Latest recap`, `class="tsub"`)
		wantNone(t, out, `class="tresult"`)
	}
}

// TestTopicBarShowsItsLatestChange pins the updated time: the newest change
// among a topic's items and body. The page writes it for the script to show
// as relative time (data-at, Unix ms) over a local HH:MM, and a topic without
// change times shows none.
func TestTopicBarShowsItsLatestChange(t *testing.T) {
	st := &State{}
	applyAt(t, st, addXML(ClassTechnical, "t", "x"), testNow)
	later := testNow.Add(95 * time.Minute)
	applyAt(t, st, topicXML("t", "body"), later)
	st.Items = append(st.Items, Item{ID: 9, Class: ClassTechnical, Topic: "old", Title: "from an old store", Status: StatusOpen})

	tz := time.FixedZone("test", 9*3600)
	full := render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: tz}))
	wantAll(t, full, fmt.Sprintf(`<time class="tago" datetime="2026-11-04T10:35:00Z" title="last change" data-at="%d">19:35</time>`, later.UnixMilli()))
	wantNone(t, full, `class="tdoc"`) // Body is now an immutable panel, not a duplicate Doc.
	wantNone(t, full, `class="body-age"`, `변경 시각 모름`)
	for name, out := range map[string]string{"full": full} {
		start := strings.Index(out, `<span class="tname" title="old">old</span>`)
		if start < 0 {
			t.Fatalf("%s: topic old missing", name)
		}
		bar := out[start:]
		bar = bar[:strings.Index(bar, "</div>")]
		if strings.Contains(bar, "tago") {
			t.Errorf("%s: a topic without change times shows one: %s", name, bar)
		}
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, string(assets.FormScript), `querySelectorAll("time.tago[data-at]")`)
}

// TestTopicBarCarriesANotePen pins the topic note's markup: every topic bar
// on both layouts carries a pen, the topic holds a hidden note box keyed by
// its name, the reply bar renders (hidden) even on a board with nothing to
// answer, and the form script hands it to the answer block (answers.js,
// inlined on both layouts) as a topic note.
func TestTopicBarCarriesANotePen(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name='say "hi"'><wb:body>body</wb:body></wb:topic>`+addXML(ClassTechnical, "asks", "x"))
	for name, layout := range layouts() {
		out := render(t, BuildView(st, ViewInput{Layout: layout, ReplyID: "r"}))
		pen := `<button class="btn mini tnote-toggle" title="note on this topic"><svg class="i" aria-hidden="true"><use href="#i-pen"/></svg></button>`
		wantAll(t, out, pen,
			`<textarea class="note tnote" data-topic="say &#34;hi&#34;" rows="1" placeholder="✎" title="note on this topic" hidden></textarea>`,
			`<textarea class="note tnote" data-topic="asks"`)
		if strings.Count(out, pen) != 2 {
			t.Errorf("%s: %d topic pens, want 2", name, strings.Count(out, pen))
		}
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, string(assets.FormScript)+string(assets.AnswersScript),
		`topic: n.getAttribute("data-topic"), note: n.value`, `window.wbAnswers = (function () {`)
	quiet := &State{}
	mustApply(t, quiet, topicXML("only", "body"))
	out := render(t, BuildView(quiet, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	wantAll(t, out, `<div class="reply solo" data-idle hidden>`, `id="reply-text"`, `id="reply-copy"`)
}

// closedBoard holds n closed topics c1..cn, closed in that order, each with
// one settled item, plus an open topic, a quiet open topic, and a closed
// topic still waiting on the user (its item, withdrawn by the close, patched
// back to open).
func closedBoard(t *testing.T, n int) *State {
	t.Helper()
	st := &State{}
	var cmds strings.Builder
	cmds.WriteString(addXML(ClassTechnical, "open", "waits") + addXML(ClassTechnical, "quiet", "settles"))
	for i := 1; i <= n; i++ {
		cmds.WriteString(addXML(ClassTechnical, fmt.Sprintf("c%d", i), "done"))
	}
	mustApply(t, st, cmds.String())
	var ids []string
	for id := 2; id <= n+2; id++ {
		ids = append(ids, fmt.Sprint(id))
	}
	mustApply(t, st, `<wb:answer ids="`+strings.Join(ids, " ")+`" value="ok">ok</wb:answer>`)
	cmds.Reset()
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&cmds, `<wb:topic name="c%d"><wb:close result="Ending %d."/></wb:topic>`, i, i)
	}
	cmds.WriteString(addXML(ClassTechnical, "closed waiting", "still asks") + `<wb:topic name="closed waiting"><wb:close result="Closed early."/></wb:topic>`)
	fmt.Fprintf(&cmds, `<wb:patch id="%d" status="open"/>`, n+3)
	mustApply(t, st, cmds.String())
	return st
}

func viewTopicNames(v View) []string {
	var names []string
	for _, t := range v.Topics {
		names = append(names, t.Name)
	}
	return names
}

// TestClosedTopicsAreCapped pins the cap: closed topics with nothing waiting
// go last, the most recently closed first, and only ClosedCap of them build;
// open, quiet, and waiting topics never count against it; a ClosedWindow
// builds the rest alone.
func TestClosedTopicsAreCapped(t *testing.T) {
	st := closedBoard(t, 35)
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})
	names := viewTopicNames(view)
	if len(names) != 3+ClosedCap {
		t.Fatalf("%d topics built, want %d: %v", len(names), 3+ClosedCap, names)
	}
	for _, keep := range []string{"open", "closed waiting", "quiet"} {
		found := false
		for _, n := range names[:3] {
			found = found || n == keep
		}
		if !found {
			t.Errorf("%q is not ahead of the capped closed topics: %v", keep, names)
		}
	}
	if names[3] != "c35" || names[len(names)-1] != "c6" {
		t.Errorf("capped closed topics run %s..%s, want c35..c6", names[3], names[len(names)-1])
	}
	if view.ClosedMore != 5 || view.ClosedNext != ClosedCap {
		t.Errorf("ClosedMore %d, ClosedNext %d; want 5, %d", view.ClosedMore, view.ClosedNext, ClosedCap)
	}

	rest := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Closed: &ClosedWindow{From: ClosedCap, N: ClosedCap}})
	if got := strings.Join(viewTopicNames(rest), ","); got != "c5,c4,c3,c2,c1" || rest.ClosedMore != 0 || rest.ClosedNext != 35 {
		t.Errorf("the rest = %s (more %d, next %d)", got, rest.ClosedMore, rest.ClosedNext)
	}
	page := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Closed: &ClosedWindow{From: 30, N: 2}})
	if got := strings.Join(viewTopicNames(page), ","); got != "c5,c4" || page.ClosedMore != 3 || page.ClosedNext != 32 {
		t.Errorf("a two-topic page = %s (more %d, next %d)", got, page.ClosedMore, page.ClosedNext)
	}

	// Under the cap, nothing is left out.
	small := BuildView(closedBoard(t, 3), ViewInput{Layout: LayoutFull, ReplyID: "r"})
	if len(small.Topics) != 6 || small.ClosedMore != 0 {
		t.Errorf("an uncapped board built %d topics, more %d", len(small.Topics), small.ClosedMore)
	}
}

// TestClosedTopicCapRenders pins the show-more control and deferred topics.
func TestClosedTopicCapRenders(t *testing.T) {
	st := closedBoard(t, 35)
	for name, layout := range layouts() {
		out := render(t, BuildView(st, ViewInput{Layout: layout, ReplyID: "r"}))
		wantAll(t, out, `<button class="btn closed-more" data-closed-next="30" data-closed-more="5">show more closed topics (5)</button>`, `<span class="tname" title="c6">c6</span>`)
		active := strings.SplitN(out, `<template data-history-topic`, 2)[0]
		wantNone(t, active, `<span class="tname" title="c5">c5</span>`)
		if layout == LayoutFull {
			wantAll(t, out, `<template data-history-topic="c5">`)
		}
		if c := strings.Count(active, `<section class="topic`); c != 3+ClosedCap {
			t.Errorf("%s: %d topics rendered, want %d", name, c, 3+ClosedCap)
		}
	}

	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board := string(regions.Board)
	wantAll(t, board, `<button class="btn closed-more" data-closed-next="30" data-closed-more="5">show more closed topics (5)</button>`)
	wantNone(t, strings.SplitN(board, `<template data-history-topic`, 2)[0], `<div class="closed-more">`, `>c5</span>`)
	wantAll(t, board, `<template data-history-topic="c5">`)

	html, err := RenderClosedTopics(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Closed: &ClosedWindow{From: 30, N: 30}}))
	if err != nil {
		t.Fatal(err)
	}
	rest := string(html)
	if !strings.HasPrefix(rest, `<div class="closed-page"><section class="topic`) || strings.Count(rest, `<section class="topic`) != 5 {
		t.Errorf("show-more answer:\n%.400s", rest)
	}
	wantAll(t, rest, `<span class="tname" title="c5">c5</span>`, `Ending 5.`, `class="btn mini tnote-toggle"`)
	wantNone(t, rest, `data-closed-next`, `id="reply-text"`)

	html, err = RenderClosedTopics(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Closed: &ClosedWindow{From: 30, N: 2}}))
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, string(html), `<button class="btn closed-more" data-closed-next="32" data-closed-more="3">show more closed topics (3)</button></div>`)
}

// TestStemmedTopicPageNamesItsKey pins how a stemmed topic renders: the
// section's and the topic note's data-topic carry the key (the stem), which
// the page's "[<topic>]^text" note lines are built from, and the visible
// name is the label; a stemless topic's key is its label.
func TestStemmedTopicPageNamesItsKey(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="ship-gate" label="출시 게이트"><wb:add class="technical"><wb:title>x</wb:title></wb:add></wb:topic>`+addXML(ClassTechnical, "Plain title", "y"))
	for _, layout := range layouts() {
		out := render(t, BuildView(st, ViewInput{Layout: layout, ReplyID: "r"}))
		wantAll(t, out,
			`<section class="topic" id="`+topicAnchor("ship-gate")+`" data-topic="ship-gate" data-open-asks="true" data-state="discussing"`,
			`</span><span class="tlead"><span class="tname" title="출시 게이트">출시 게이트</span>`,
			`<textarea class="note tnote" data-topic="ship-gate"`,
			`<section class="topic" id="`+topicAnchor("Plain title")+`" data-topic="Plain title" data-open-asks="true" data-state="discussing"`,
			`</span><span class="tlead"><span class="tname" title="Plain title">Plain title</span>`)
	}
	// The note line takes the topic from data-topic, not the visible name.
	formJS, err := embeddedAsset("form.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(formJS), `topic: n.getAttribute("data-topic")`) {
		t.Fatalf("form.js no longer builds topic-note lines from data-topic")
	}
}

// TestTopicCountButtonsNavigateOnTheDashboard pins where a topic bar's
// count chips answer everything they count on the daemon board.
func TestTopicCountButtonsNavigateOnTheDashboard(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>p</wb:title><wb:option>x</wb:option><wb:option>y</wb:option><wb:recommend>b</wb:recommend></wb:add></wb:topic>`+addXML(ClassTechnical, "t", "a"))
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	assertStatusButton(t, string(regions.Board), "open", "to answer", "?", 1, false)
	assertStatusButton(t, string(regions.Board), "ans", "answered", "✓", 0, true)
	assertStatusButton(t, string(regions.Board), "held", "held", "..", 0, true)
	assertStatusButton(t, string(regions.Board), "ack", "to acknowledge", "!", 1, false)
}

// TestTopicHeaderSplitOpenAnsweredHeldChips verifies that .tophead .tbar splits
// policy+check asks into distinct open, answered, and held chips (while leaving
// acknowledgement navigation separate), hides zero-count chips on initial render,
// and localizes chip labels.
func TestTopicHeaderSplitOpenAnsweredHeldChips(t *testing.T) {
	st := &State{}
	// Topic "mix": 1 unheld policy (#1), 1 held check (#2), 1 held ack (#3).
	mustApply(t, st,
		`<wb:topic name="mix"><wb:add class="policy"><wb:title>p1</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add><wb:add class="check"><wb:title>c1</wb:title></wb:add><wb:add class="technical"><wb:title>ack1</wb:title></wb:add></wb:topic>`+
			// Topic "allheld": 1 held policy (#4) -> open chip hidden, held chip visible with 1.
			`<wb:topic name="allheld"><wb:add class="policy"><wb:title>p2</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add></wb:topic>`+
			// Topic "ackonly": one held acknowledgement, with no policy/check buttons.
			addXML(ClassTechnical, "ackonly", "ack2"))
	view := BuildView(st, ViewInput{
		Layout:  LayoutFull,
		ReplyID: "r",
		Held:    []int{2, 3, 4, 5},
	})
	view.Lang = "ko"
	byName := map[string]TopicView{}
	for _, tv := range view.Topics {
		byName[tv.Name] = tv
	}
	if tv := byName["mix"]; tv.AskCount() != 2 || tv.UnheldAskCount() != 1 || tv.HeldAskCount() != 1 || tv.Quiet {
		t.Fatalf("mix counts = ask:%d unheld:%d held:%d quiet:%v", tv.AskCount(), tv.UnheldAskCount(), tv.HeldAskCount(), tv.Quiet)
	}
	if tv := byName["allheld"]; tv.AskCount() != 1 || tv.UnheldAskCount() != 0 || tv.HeldAskCount() != 1 || tv.Quiet {
		t.Fatalf("allheld counts = ask:%d unheld:%d held:%d quiet:%v (held topic must not be quiet)", tv.AskCount(), tv.UnheldAskCount(), tv.HeldAskCount(), tv.Quiet)
	}

	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	board := string(regions.Board)
	topicHTML := func(name string) string {
		return regexp.MustCompile(`(?s)<section class="topic[^"]*" id="` + topicAnchor(name) + `" data-topic="` + name + `"[^>]*>.*?</section>`).FindString(board)
	}

	mix := topicHTML("mix")
	assertStatusButton(t, mix, "open", "답변 필요", "?", 1, false)
	assertStatusButton(t, mix, "ans", "응답함", "✓", 0, true)
	assertStatusButton(t, mix, "held", "보류", "..", 1, false)
	allheld := topicHTML("allheld")
	assertStatusButton(t, allheld, "open", "답변 필요", "?", 0, true)
	assertStatusButton(t, allheld, "held", "보류", "..", 1, false)
	ackonly := topicHTML("ackonly")
	wantAll(t, ackonly, `data-tbar-ask="ack"`)
	wantNone(t, ackonly, `data-tbar-ask="open"`, `data-tbar-ask="ans"`, `data-tbar-ask="held"`)
}

func assertStatusButton(t *testing.T, out, kind, label, glyph string, count int, hidden bool) {
	t.Helper()
	button := regexp.MustCompile(`(?s)<button[^>]*data-tbar-ask="` + kind + `"[^>]*>.*?</button>`).FindString(out)
	if button == "" {
		t.Fatalf("missing %s status button", kind)
	}
	accessible := fmt.Sprintf("%s · %d", label, count)
	wantAll(t, button, `type="button"`, `data-status-label="`+label+`"`, `title="`+accessible+`"`, `aria-label="`+accessible+`"`, fmt.Sprintf(`data-status-count="%d"`, count))
	wantNone(t, button, `data-bulk`, `class="n"`, `chip-lbl`)
	if strings.Contains(button, " hidden") != hidden {
		t.Errorf("%s hidden mismatch: %s", kind, button)
	}
	body := button[strings.Index(button, ">")+1 : strings.LastIndex(button, "</button>")]
	body = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(body, "")
	if strings.TrimSpace(body) != glyph {
		t.Errorf("%s glyph = %q, want %q", kind, body, glyph)
	}
}

// Navigation and answer immutability are exercised by the shared Node fixture.
func TestTopicStatusButtonsNavigateWithoutAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip("Node fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "--test-name-pattern=topic status", "testdata/status-badges.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("topic status navigation: %v\n%s", err, out)
	}
}

package wswhiteboard

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"slices"
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"
)

// askViewKV and askViewDeep are the two authoring shapes an ask card's wb:why
// carries most often: a compact fact grid and a folded detail.
const (
	askViewKV   = `<ws:view><v:kv><v:row k="Store">BoardDB</v:row></v:kv></ws:view>`
	askViewDeep = "<ws:view>\n<v:kv><v:row k=\"Cost\">low</v:row></v:kv>\n<v:deep summary=\"More detail\">\n\nFolded body\n</v:deep>\n</ws:view>"
)

var askViewClasses = []string{ClassPolicy, ClassTechnical, ClassAnnounced, ClassCheck}

// askViewAdd adds one ask whose wb:why is why, with options where the class
// takes them.
func askViewAdd(class, topic, title, why string) string {
	options := ""
	if class == ClassPolicy {
		options = `<wb:option>One</wb:option><wb:option>Two</wb:option><wb:recommend>a</wb:recommend>`
	}
	return fmt.Sprintf(`<wb:topic name=%q><wb:add class=%q><wb:title>%s</wb:title>%s<wb:why>%s</wb:why></wb:add></wb:topic>`, topic, class, title, options, why)
}

func askViewBoard(t *testing.T, st *State) string {
	t.Helper()
	return markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, Location: time.UTC})))
}

func askViewClass(n *xhtml.Node, class string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" && slices.Contains(strings.Fields(a.Val), class) {
			return true
		}
	}
	return false
}

func askViewAttr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func askViewFind(n *xhtml.Node, match func(*xhtml.Node) bool) []*xhtml.Node {
	var out []*xhtml.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == xhtml.ElementNode && match(c) {
			out = append(out, c)
		}
		out = append(out, askViewFind(c, match)...)
	}
	return out
}

func askViewByClass(n *xhtml.Node, class string) []*xhtml.Node {
	return askViewFind(n, func(n *xhtml.Node) bool { return askViewClass(n, class) })
}

func askViewText(n *xhtml.Node) string {
	if n.Type == xhtml.TextNode {
		return n.Data
	}
	var sb strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		sb.WriteString(askViewText(c))
	}
	return sb.String()
}

// askViewItem parses board and returns the open ask's #item-<id> element.
func askViewItem(t *testing.T, board string, id int) *xhtml.Node {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader(board))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("item-%d", id)
	found := askViewFind(doc, func(n *xhtml.Node) bool { return askViewAttr(n, "id") == want })
	if len(found) != 1 {
		t.Fatalf("#%s appears %d times", want, len(found))
	}
	return found[0]
}

func askViewKeys(frames []map[string]string) []string {
	keys := make([]string, 0, len(frames))
	for _, f := range frames {
		keys = append(keys, f["data-doc-key"])
	}
	return keys
}

// askViewUnique fails when two frames on the page share a data-doc-key: the
// host pairs frames, view state and heights by that key.
func askViewUnique(t *testing.T, frames []map[string]string) {
	t.Helper()
	seen := map[string]bool{}
	for _, key := range askViewKeys(frames) {
		if key == "" || seen[key] {
			t.Errorf("data-doc-key %q is empty or repeated in %v", key, askViewKeys(frames))
		}
		seen[key] = true
	}
}

func TestAskCardViewRendersSandboxedFrame(t *testing.T) {
	for _, class := range askViewClasses {
		t.Run(class, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, askViewAdd(class, "t", "Ask", askViewDeep))
			out := askViewBoard(t, st)
			frames := replyViewFrames(t, out)
			if !slices.Contains(askViewKeys(frames), "item:1:why:card:0") {
				t.Fatalf("open card has no frame: %v", askViewKeys(frames))
			}
			askViewUnique(t, frames)
			for _, frame := range frames {
				if frame["data-sandbox"] != frameSandbox || frame["data-doc"] != frame["data-doc-key"] {
					t.Errorf("frame attributes: %v", frame)
				}
				source := capturedView(t, frame["data-srcdoc"])
				wantAll(t, source, `<v:kv><v:row k="Cost">low</v:row></v:kv>`, `<v:deep summary="More detail">`, "Folded body")
			}
			// Nothing of the view may leak into host text, raw or autolinked.
			doc, err := xhtml.Parse(strings.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			wantNone(t, askViewText(doc), "ws:view", "v:deep", "v:kv", "Folded body")
			wantNone(t, out, `href="ws:view`, "<ws:view", "<v:deep", "<iframe")
		})
	}
}

func TestAskCardViewPolicyKeepsProseAndFrameInContext(t *testing.T) {
	st := &State{}
	mustApply(t, st, askViewAdd(ClassPolicy, "t", "Ask", "Before the view\n\n"+askViewDeep+"\n\nAfter the view"))
	card := askViewItem(t, askViewBoard(t, st), 1)
	ctx := askViewByClass(card, "ctx")
	if len(ctx) != 1 || len(askViewByClass(ctx[0], "doc-frame")) != 1 {
		t.Fatalf("policy card context: %d contexts", len(ctx))
	}
	wantAll(t, askViewText(ctx[0]), "Before the view", "After the view")
	if n := len(askViewByClass(card, "item-views")); n != 0 {
		t.Fatalf("policy card split its views out: %d", n)
	}
}

func TestAskCardViewSplitsOutsideLabel(t *testing.T) {
	cases := []struct {
		name, why, extra string
		prose            []string
		links, frames    int
	}{
		{name: "prose and view", why: "Lead prose\n\n" + askViewDeep + "\n\nTail prose", prose: []string{"Lead prose", "Tail prose"}, frames: 1},
		{name: "view only", why: askViewKV, frames: 1},
		{name: "view only with link", why: askViewKV, extra: `<wb:link>See the note</wb:link>`, links: 1, frames: 1},
		{name: "two views", why: askViewKV + "\n\nBetween\n\n" + askViewDeep, prose: []string{"Between"}, frames: 2},
		{name: "prose only", why: "Only prose", prose: []string{"Only prose"}},
	}
	for _, class := range []string{ClassTechnical, ClassAnnounced, ClassCheck} {
		for _, tc := range cases {
			t.Run(class+"/"+tc.name, func(t *testing.T) {
				st := &State{}
				mustApply(t, st, strings.Replace(askViewAdd(class, "t", "Ask", tc.why), `</wb:add>`, tc.extra+`</wb:add>`, 1))
				row := askViewItem(t, askViewBoard(t, st), 1)

				labels := askViewFind(row, func(n *xhtml.Node) bool { return n.Data == "label" })
				if len(labels) != 1 || labels[0].Parent != row {
					t.Fatalf("row labels: %d", len(labels))
				}
				body := askViewByClass(labels[0], "item-body")
				if len(body) != 1 {
					t.Fatalf("label item bodies: %d", len(body))
				}
				var prose []string
				for _, why := range askViewByClass(body[0], "why") {
					prose = append(prose, askViewText(why))
				}
				if !slices.Equal(prose, tc.prose) {
					t.Errorf("label prose = %q, want %q", prose, tc.prose)
				}
				if n := len(askViewByClass(body[0], "links")); n != tc.links {
					t.Errorf("links blocks = %d, want %d", n, tc.links)
				}
				if n := len(askViewByClass(labels[0], "doc-frame")); n != 0 {
					t.Errorf("%d frames inside <label>", n)
				}

				views := askViewByClass(row, "item-views")
				if tc.frames == 0 {
					if len(views) != 0 {
						t.Fatal("a row without a view renders an empty item-views")
					}
					return
				}
				if len(views) != 1 || views[0].Parent != row || !askViewClass(views[0], "md") {
					t.Fatalf("item-views is not one sibling of the label: %d", len(views))
				}
				frames := askViewByClass(views[0], "doc-frame")
				if len(frames) != tc.frames {
					t.Fatalf("frames = %d, want %d", len(frames), tc.frames)
				}
				for i, frame := range frames {
					if got, want := askViewAttr(frame, "data-doc-key"), fmt.Sprintf("item:1:why:card:%d", i); got != want {
						t.Errorf("frame %d key = %q, want %q", i, got, want)
					}
				}
				if text := strings.TrimSpace(askViewText(views[0])); text != "" {
					t.Errorf("item-views repeats prose: %q", text)
				}
			})
		}
	}
}

func TestAskCardViewLiteralSourceStaysProse(t *testing.T) {
	for name, why := range map[string]string{
		"fenced":      "Example\n\n```xml\n" + askViewKV + "\n```",
		"indented":    "Example\n\n    " + askViewKV,
		"inline code": "Example `" + askViewKV + "`",
	} {
		for _, class := range askViewClasses {
			t.Run(name+"/"+class, func(t *testing.T) {
				// The state is built directly: a command batch may dedent a block.
				it := Item{ID: 1, Class: class, Topic: "t", Title: "Ask", Status: StatusOpen, Rationale: why, Changed: 1}
				if class == ClassPolicy {
					it.Options = []string{"One", "Two"}
				}
				out := askViewBoard(t, &State{Counter: 1, Seq: 1, Items: []Item{it}})
				if frames := replyViewFrames(t, out); len(frames) != 0 {
					t.Fatalf("literal source mounted: %v", askViewKeys(frames))
				}
				row := askViewItem(t, out, 1)
				if n := len(askViewByClass(row, "item-views")); n != 0 {
					t.Fatalf("literal source split out: %d", n)
				}
				// Inline prose may read the bare tag as an autolink and drop its
				// brackets, so match the source that every class keeps.
				wantAll(t, askViewText(row), "Example", "ws:view", `<v:row k="Store">BoardDB</v:row>`)
			})
		}
	}
}

func TestAskCardViewDisablesActions(t *testing.T) {
	why := demoAction + "\n\n<ws:view>\n" + demoAction + "\n</ws:view>"
	for _, class := range askViewClasses {
		t.Run(class, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, askViewAdd(class, "t", "Ask", why))
			out := askViewBoard(t, st)
			frames := replyViewFrames(t, out)
			if len(frames) == 0 {
				t.Fatal("missing view frame")
			}
			for _, frame := range frames {
				srcdoc := frame["data-srcdoc"]
				wantNone(t, srcdoc, "data-wsv-act-token", "data-ws-act=")
				wantNone(t, capturedView(t, srcdoc), "<button", "wsact")
				wantAll(t, html.UnescapeString(srcdoc), "Focus", "inspect")
			}
			wantNone(t, out, "data-wsv-act-token", "data-ws-act=")
			if n := len(askViewByClass(askViewItem(t, out, 1), "wsact")); n != 0 {
				t.Fatalf("%d live actions outside the view", n)
			}
		})
	}
}

// Every other item field keeps its own path: the view pipeline is for wb:why.
func TestAskCardViewLeavesOtherFieldsUnchanged(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	p := pageDataBase(View{}, a)
	d := itemData{Page: p, ItemView: ItemView{ID: 1, Class: ClassPolicy, Status: StatusOpen, Rationale: askViewKV, RecText: askViewKV}}
	option := OptionView{Letter: "a", Text: askViewKV}
	for name, got := range map[string][2]template.HTML{
		"option":    {d.OptionHTML(option), p.itemField(askViewKV, "1/option/a")},
		"recommend": {d.RecHTML(), p.itemField(askViewKV, "1/recommend")},
		"recap":     {p.RecapHTML(TopicView{Name: "t", Recap: askViewKV}), p.itemField(askViewKV, "topic/t/recap")},
	} {
		if got[0] != got[1] || strings.Contains(string(got[0]), "doc-frame") {
			t.Errorf("%s = %s, want itemField output %s", name, got[0], got[1])
		}
	}
	block := p.IsBlock(askViewKV)
	chip := d.PickedChip(option)
	wantNone(t, string(chip), "doc-frame", "<ws:view")

	// Rendering a rationale must not carry view state into a later field.
	if frames := replyViewFrames(t, string(d.RationaleHTML())); len(frames) != 1 {
		t.Fatalf("rationale frames: %v", askViewKeys(frames))
	}
	if p.IsBlock(askViewKV) != block || d.PickedChip(option) != chip {
		t.Error("IsBlock or PickedChip changed after a rationale view")
	}
	if strings.Contains(string(d.OptionHTML(option)), "doc-frame") || p.IsBlock("plain text") {
		t.Error("view state leaked out of the rationale")
	}
}

func TestAskCardViewReplyStillRefusesActiveTags(t *testing.T) {
	st := &State{}
	mustApply(t, st, askViewAdd(ClassPolicy, "t", "Ask", askViewKV))
	wantProblems(t, refused(t, st, `<wb:topic name="t"><wb:reply>`+askViewKV+`</wb:reply></wb:topic>`), "active wb:/ws: tags are not allowed")
	for body, want := range map[string]bool{
		askViewKV:                       false,
		"<wb:panel>x</wb:panel>":        false,
		"`" + askViewKV + "`":           true,
		"```\n" + askViewKV + "\n```":   true,
		"plain **reply** with `<wb:x>`": true,
	} {
		if got := compactReply(body); got != want {
			t.Errorf("compactReply(%q) = %t, want %t", body, got, want)
		}
	}
}

// askViewReasked is one commented-then-re-asked item and one answered three times,
// so each wb:why shows on several surfaces at once.
func askViewReasked(t *testing.T) *State {
	t.Helper()
	st := &State{}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	step := func(xml string) {
		t.Helper()
		now = now.Add(time.Minute)
		applyAt(t, st, xml, now)
	}
	step(askViewAdd(ClassPolicy, "t", "Commented ask", askViewKV))
	step(askViewAdd(ClassPolicy, "t", "Repeated ask", askViewDeep))
	step(`<wb:answer id="1" value="">needs another look</wb:answer>`)
	step(`<wb:patch id="1" status="open"/>`)
	step(`<wb:answer id="2" value="a">first pick</wb:answer>`)
	step(`<wb:answer id="2" value="b">second pick</wb:answer>`)
	step(`<wb:answer id="2" value="a">third pick</wb:answer>`)
	return st
}

func TestAskCardViewKeysAreUniqueAcrossSurfaces(t *testing.T) {
	st := askViewReasked(t)
	view := BuildView(st, ViewInput{Layout: LayoutFull, Location: time.UTC})
	frames := replyViewFrames(t, markup(render(t, view)))
	keys := askViewKeys(frames)
	askViewUnique(t, frames)
	count := func(prefix string) int {
		n := 0
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) {
				n++
			}
		}
		return n
	}
	for prefix, min := range map[string]int{
		"item:1:why:card:":    1,
		"item:1:why:ask:":     1,
		"item:1:why:history:": 1,
		"item:2:why:ask:":     1,
		"item:2:why:answer:":  2,
	} {
		if got := count(prefix); got < min {
			t.Errorf("%s frames = %d, want at least %d in %v", prefix, got, min, keys)
		}
	}
	// One <ws:view> is ordinal 0 on every surface; a second ordinal would mean
	// a surface rendered its rationale twice into one accumulator.
	for _, key := range keys {
		if !strings.HasSuffix(key, ":0") {
			t.Errorf("one view rendered as %q", key)
		}
	}
}

func TestAskCardViewSettledRow(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range askViewClasses {
		t.Run(class, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, askViewAdd(class, "t", "Ask", askViewDeep))
			value := "ok"
			if class == ClassPolicy {
				value = "a"
			}
			mustApply(t, st, `<wb:answer id="1" value="`+value+`">fine</wb:answer>`)
			view := BuildView(st, ViewInput{Layout: LayoutFull, Location: time.UTC})
			askViewUnique(t, replyViewFrames(t, markup(render(t, view))))

			var settled bytes.Buffer
			if err := a.templateFor(view.Lang).ExecuteTemplate(&settled, "settled", pageDataBase(view, a).TopicOf(view.Topics[0])); err != nil {
				t.Fatal(err)
			}
			want := []string{"item:1:why:srow:0"}
			if class == ClassCheck {
				want = []string{} // settled checks list apart, without their wb:why
			}
			if keys := askViewKeys(replyViewFrames(t, settled.String())); !slices.Equal(keys, want) {
				t.Fatalf("settled row frames: %v", keys)
			}
		})
	}
}

// historyitem decides whether it unfolds from the rendered rationale, so the
// decision and the body must share one render.
func TestAskCardViewHistoryRendersOnce(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	view := BuildView(askViewReasked(t), ViewInput{Layout: LayoutFull, Location: time.UTC})
	p := pageDataBase(view, a)
	d := itemData{Page: p, ItemView: ItemView{ID: 9, Class: ClassTechnical, Title: "Ask", Status: StatusOpen, Rationale: askViewKV}, RationaleSurface: "history:e9"}
	if d.HistoryHasExtra() || !d.HistoryExpandable() {
		t.Fatalf("fixture must unfold for its rationale only: extra=%t expandable=%t", d.HistoryHasExtra(), d.HistoryExpandable())
	}
	var row bytes.Buffer
	if err := a.templateFor(view.Lang).ExecuteTemplate(&row, "historyitem", d); err != nil {
		t.Fatal(err)
	}
	wantAll(t, row.String(), `<details class="sx"`)
	if keys := askViewKeys(replyViewFrames(t, row.String())); !slices.Equal(keys, []string{"item:9:why:history:e9:0"}) {
		t.Fatalf("history row frames: %v", keys)
	}
	if len(p.replyViews) != 0 || p.replyViewKey != "" {
		t.Fatalf("page keeps view state after the row: %d views, key %q", len(p.replyViews), p.replyViewKey)
	}

	d.Rationale = " \n "
	if d.HistoryRationaleHTML() != "" || d.HistoryExpandable() {
		t.Error("a blank rationale unfolds")
	}
}

func TestAskCardViewBoardJSONParity(t *testing.T) {
	all := &State{}
	for _, class := range askViewClasses {
		mustApply(t, all, askViewAdd(class, "all", "Open "+class, "Prose for "+class+"\n\n"+askViewKV+"\n\n"+askViewDeep))
	}
	for name, st := range map[string]*State{"open": all, "reasked": askViewReasked(t)} {
		for _, lazy := range []bool{false, true} {
			for _, lang := range []string{"en", "ko"} {
				t.Run(fmt.Sprintf("%s/lazy=%t/%s", name, lazy, lang), func(t *testing.T) {
					v := BuildView(st, ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: lazy, Held: []int{2, 4}})
					v.Lang = lang
					board := assertBoardParity(t, v, BoardJSONReuse{}).AssembleBoardHTML()
					if legacy := originalBoard(t, v); legacy != board {
						boardByteDiff(t, board, legacy)
					}
					frames := replyViewFrames(t, board)
					askViewUnique(t, frames)
					if name != "open" {
						return
					}
					keys := askViewKeys(frames)
					for id := 1; id <= len(askViewClasses); id++ {
						for ordinal := range 2 {
							if key := fmt.Sprintf("item:%d:why:card:%d", id, ordinal); !slices.Contains(keys, key) {
								t.Errorf("projection lost %s: %v", key, keys)
							}
						}
					}
				})
			}
		}
	}
}

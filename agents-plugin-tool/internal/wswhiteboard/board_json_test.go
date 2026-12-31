package wswhiteboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"

	xhtml "golang.org/x/net/html"
)

// The pre-split templates are an independent byte oracle. Keeping the originals
// here catches coordinated SSR/projection drift in their shared subtemplates.
//
//go:embed testdata/board-json-legacy/*.tmpl
var boardLegacyTemplates embed.FS

func originalBoard(t *testing.T, v View) string {
	t.Helper()
	a, err := buildAssets(wsdevassets.Embedded(), func(name string) ([]byte, error) {
		switch name {
		case "page.tmpl", "page-history.tmpl", "page-fold.tmpl", "page-pair.tmpl":
			return boardLegacyTemplates.ReadFile("testdata/board-json-legacy/" + name)
		}
		return embeddedAsset(name)
	}, generatedScripts{view: loadGeneratedViewScript, chart: loadGeneratedChartScript})
	if err != nil {
		t.Fatal(err)
	}
	tmpl := a.templateFor(v.Lang)
	p := newPageData(v, a)
	p.tmpl = tmpl
	var out strings.Builder
	if err = tmpl.ExecuteTemplate(&out, "board", p); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func assertBoardParity(t *testing.T, v View, reuse BoardJSONReuse) *BoardProjection {
	t.Helper()
	regions, units, err := RenderUnits(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, b, err := ProjectBoard(v, reuse)
	if err != nil {
		t.Fatal(err)
	}
	if got != regions {
		t.Fatalf("regions differ: got %+v want %+v", got, regions)
	}
	want := string(units.Serialize())
	actual := b.AssembleBoardHTML()
	if actual != want {
		boardByteDiff(t, actual, want)
	}
	for _, u := range units.Topics {
		html, ok := b.AssembleTopicHTML(u.ID)
		if !ok || html != string(u.HTML) {
			boardByteDiff(t, html, string(u.HTML))
		}
		if b.Topics[u.ID].Th != u.Hash || b.Topics[u.ID].After != string(u.After()) {
			t.Fatalf("topic hash/after differs: %s", u.ID)
		}
	}
	refs := map[string]bool{b.Shell.Ref: true}
	for _, topic := range b.Topics {
		topicFragmentRefs(topic, refs)
		assertNodeMatches(t, b, topic)
	}
	if len(refs) != len(b.Fragments()) {
		t.Fatalf("dictionary retains unreferenced fragments: refs %d dict %d", len(refs), len(b.Fragments()))
	}
	for ref := range refs {
		if _, ok := b.Fragment(ref); !ok {
			t.Fatalf("missing fragment %s", ref)
		}
	}
	return b
}

func boardByteDiff(t *testing.T, got, want string) {
	t.Helper()
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	lo := max(0, i-80)
	t.Fatalf("byte parity at %d (length %d/%d):\ngot  %q\nwant %q", i, len(got), len(want), got[lo:min(len(got), i+180)], want[lo:min(len(want), i+180)])
}

func TestBoardJSONParityAndLegacyBytes(t *testing.T) {
	pairs := replyPairingHistoryFixture()
	states := map[string]*State{"sample": sampleState(), "stream": streamFixture(), "lazy": lazyFixture(t), "pairs": &pairs, "empty": {}}
	rich := &State{}
	mustApply(t, rich, `<wb:topic name="rich"><wb:add class="policy"><wb:title>Choice</wb:title><wb:option>a</wb:option><wb:option>b</wb:option><wb:why>Reason</wb:why></wb:add><wb:add class="check"><wb:title>Check</wb:title></wb:add><wb:add class="technical"><wb:title>Technical</wb:title></wb:add><wb:add class="announced"><wb:title>Announced</wb:title></wb:add><wb:panel name="design" title="first">first body</wb:panel><wb:panel name="design" title="second">second body &lt;ws:wref q="1"/&gt;</wb:panel><wb:reply>answer</wb:reply><wb:log>Latest &lt;ws:wref q="1"/&gt;</wb:log></wb:topic>`)
	states["rich"] = rich
	for name, st := range states {
		for _, lazy := range []bool{false, true} {
			for _, lang := range []string{"en", "ko"} {
				t.Run(fmt.Sprintf("%s/lazy=%t/%s", name, lazy, lang), func(t *testing.T) {
					v := BuildView(st, ViewInput{ReplyID: "fixture", Location: time.UTC, Panels: samplePanels(), LazyHistory: lazy, Held: []int{1, 77}})
					v.Lang = lang
					b := assertBoardParity(t, v, BoardJSONReuse{})
					if legacy := originalBoard(t, v); legacy != b.AssembleBoardHTML() {
						boardByteDiff(t, b.AssembleBoardHTML(), legacy)
					}
				})
			}
		}
	}
	// Exercise the read-only, unconverted doc/recap surface, including frame
	// relay allowlists and math/Mermaid flags, which ordinary Apply migrates.
	for _, closed := range []bool{false, true} {
		v := BuildView(rich, ViewInput{ReplyID: "fixture", LazyHistory: true, ImageSrc: func(string) string { return "/img/private" }, FileText: func(s string) string { return s }})
		v.Topics[0].Doc = "![image](private.png)\n\n```mermaid\ngraph LR; A-->B\n```\n\n$x^2$"
		v.Topics[0].Head = nil
		v.Topics[0].Recap = "Legacy recap"
		v.Topics[0].Closed = closed
		b := assertBoardParity(t, v, BoardJSONReuse{})
		if originalBoard(t, v) != b.AssembleBoardHTML() {
			t.Fatal("unconverted doc bytes changed")
		}
		found := false
		for _, f := range b.Fragments() {
			if f.Kind == FragmentFramedDoc {
				found = true
				if f.Frame == nil || f.Frame.Key != "topic:rich" || f.Frame.Sandbox != frameSandbox {
					t.Fatalf("frame metadata: %+v", f.Frame)
				}
				themed := ThemeFragment(f, "light")
				if themed.Hash != f.Hash || themed.HTML == f.HTML {
					t.Fatal("theme changed hash or failed to pin frame")
				}
			}
		}
		if !found {
			t.Fatal("missing doc body")
		}
	}
	// Mockups keep their existing redirect URL and fallback behavior.
	mock := &State{Topics: []TopicDoc{{Name: "mock", Entries: []Entry{{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: "fallback", Recap: "mock", Mockup: &MockupMeta{SHA256: strings.Repeat("a", 64)}}}}}}
	for _, available := range []bool{true, false} {
		v := BuildView(mock, ViewInput{ReplyID: "fixture", LazyHistory: true, MockupSrc: func(string, string) string {
			if available {
				return "/mockup/stable"
			}
			return ""
		}})
		b := assertBoardParity(t, v, BoardJSONReuse{})
		if originalBoard(t, v) != b.AssembleBoardHTML() {
			t.Fatal("mockup bytes changed")
		}
	}
}

var nodeSelector = regexp.MustCompile(`^([a-z-]+)?(?:\.([a-z-]+))?(?:\[([a-z-]+)="([^"]*)"\])?(?::nth-child\(([0-9]+)\))?$`)

func elementAttr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func matchBoardNode(t *testing.T, n *xhtml.Node, selector string, index int) bool {
	t.Helper()
	if strings.HasPrefix(selector, "#") {
		return elementAttr(n, "id") == selector[1:]
	}
	m := nodeSelector.FindStringSubmatch(selector)
	if m == nil {
		t.Fatalf("unsupported selector %s", selector)
	}
	if m[1] != "" && n.Data != m[1] {
		return false
	}
	if m[2] != "" && !strings.Contains(" "+elementAttr(n, "class")+" ", " "+m[2]+" ") {
		return false
	}
	if m[3] != "" && elementAttr(n, m[3]) != m[4] {
		return false
	}
	if m[5] != "" && strconv.Itoa(index) != m[5] {
		return false
	}
	return true
}

func assertNodeMatches(t *testing.T, b *BoardProjection, topic TopicProjection) {
	t.Helper()
	html, _ := b.AssembleTopicHTML(topic.Name)
	doc, err := xhtml.Parse(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	var body *xhtml.Node
	var find func(*xhtml.Node)
	find = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Data == "body" {
			body = n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	var walk func(string, *xhtml.Node)
	walk = func(key string, parent *xhtml.Node) {
		node := topic.Nodes[key]
		var roots []*xhtml.Node
		index := 0
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != xhtml.ElementNode {
				continue
			}
			index++
			if matchBoardNode(t, c, node.Match, index) {
				roots = append(roots, c)
			}
		}
		if len(roots) != 1 {
			t.Fatalf("%s node %s selector %q matched %d children", topic.Name, key, node.Match, len(roots))
		}
		f, _ := b.Fragment(node.Ref)
		if len(node.Slots) > 0 {
			fragment, err := xhtml.Parse(strings.NewReader(f.HTML))
			if err != nil {
				t.Fatal(err)
			}
			var slots func(*xhtml.Node)
			slots = func(n *xhtml.Node) {
				if n.Type == xhtml.ElementNode && n.Data == "wb-frag" {
					if n.Parent.FirstChild != n || n.Parent.LastChild != n {
						t.Fatalf("slot in %s is not its host's sole child", key)
					}
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					slots(c)
				}
			}
			slots(fragment)
		}
		if shellNodeKey(node.Kind) {
			if strings.Count(f.HTML, BoardJSONChildren) != 1 {
				t.Fatalf("shell %s marker", key)
			}
			_, suffix, _ := strings.Cut(f.HTML, BoardJSONChildren)
			if !regexp.MustCompile(`^(</[a-z-]+>)*$`).MatchString(suffix) {
				t.Fatalf("shell suffix %s: %s", key, suffix)
			}
			for _, child := range node.Children {
				walk(child, roots[0])
			}
		} else if strings.Contains(f.HTML, BoardJSONChildren) {
			t.Fatalf("leaf %s has children", key)
		}
	}
	walk(topic.Root, body)
}

func shellNodeKey(kind string) bool {
	switch kind {
	case NodeTopic, NodeStream, NodeRow, NodeFold, NodeAsks, NodeGroup:
		return true
	}
	return false
}

func TestBoardJSONWarmMutationAndDelta(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="active"><wb:add class="policy"><wb:title>Question</wb:title><wb:option>one</wb:option><wb:option>two</wb:option></wb:add><wb:add class="technical"><wb:title>Reference target</wb:title></wb:add><wb:panel name="design" title="Design">Panel references <ws:wref topic="active"/></wb:panel><wb:log>Log references <ws:wref topic="active"/></wb:log></wb:topic>`)
	cache := map[string]NodeRender{}
	counts := map[string]int{}
	inside := false
	relations := false
	reuse := BoardJSONReuse{Node: func(key string, render func() (NodeRender, error)) (NodeRender, error) {
		if inside {
			t.Fatal("nested NodeReuse")
		}
		if n, ok := cache[key]; ok {
			return n, nil
		}
		inside = true
		n, err := render()
		inside = false
		if err == nil {
			cache[key] = n
		}
		return n, err
	}}
	build := func() *BoardProjection {
		t.Helper()
		clear(counts)
		// Keep every row in the active batch across the mutations: otherwise
		// lazy selection legitimately moves yesterday's panel into an inert gap.
		for i := range st.Topics {
			for j := range st.Topics[i].Entries {
				st.Topics[i].Entries[j].Seq = st.Seq
			}
		}
		v := BuildView(st, ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: true, Observe: func(s string) { counts[s]++ }})
		v.Topics[0].Doc = "Unchanged document"
		if relations {
			// A future run start keeps elapsed presentation deterministic while
			// exercising the authoritative owner and ETA projection.
			v.Topics[0].State = &TopicState{Value: StateImplementing, Run: &TopicRun{ID: "run", Owner: "worker", ETAMinutes: 5, InitialETAMinutes: 5, StartedAt: "2099-01-01T00:00:00Z", DeadlineAt: "2099-01-01T00:05:00Z"}}
			v.Topics[0].Agents = []AgentBadge{{ReplyID: "agent-1", Label: "Worker", Status: "running"}}
			v.Topics[0].Tickets = []TicketBadge{{Stem: "261210-feat-related", Name: "Related", Status: TicketReady}}
			v.Topics[0].RelatedTopics = []TopicRelation{{Topic: "other", Label: "Other topic", Role: "dependency"}}
			v.Topics[0].Dependencies = []DependencyView{{Token: "topic:other", Label: "Other topic", Topic: "other"}}
		}
		// Compare outside the observer so only the projection work is counted.
		legacy := v
		legacy.observe = nil
		r, want, err := RenderUnits(legacy, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, b, err := ProjectBoard(v, reuse)
		if err != nil {
			t.Fatal(err)
		}
		if r != got || string(want.Serialize()) != b.AssembleBoardHTML() {
			boardByteDiff(t, b.AssembleBoardHTML(), string(want.Serialize()))
		}
		if counts["render/topic-html"] != 0 {
			t.Fatal("projection rendered topic HTML")
		}
		return b
	}
	base := build()
	if counts["render/panel-body"] == 0 || counts["render/doc-body"] != 1 {
		t.Fatalf("cold counts %+v", counts)
	}
	same := build()
	if _, changed := same.DeltaFrom(base); changed {
		t.Fatal("unchanged delta")
	}
	if counts["render/node"] != 0 {
		t.Fatalf("warm render %+v", counts)
	}
	mustApply(t, st, `<wb:topic name="active"><wb:log>One appended log</wb:log></wb:topic>`)
	appended := build()
	// The appended log joins the run row after the panel ((8405)), so that
	// run's summary node re-renders along with the two log entries. The topic
	// shell adds one render for its changed data-latest-message-entry attribute.
	if counts["render/panel-body"] != 0 || counts["render/doc-body"] != 0 || counts["render/node"] > 8 {
		t.Fatalf("append render %+v", counts)
	}
	d, changed := appended.DeltaFrom(base)
	if !changed || len(d.TopicUpserts) != 1 || d.TopicOrder != nil {
		t.Fatalf("append delta %+v", d)
	}
	for hash := range d.ContentDict {
		if _, ok := base.Fragment(hash); ok {
			t.Fatal("delta resent retained fragment")
		}
	}
	if len(d.ContentDict) == 0 || len(d.ContentEvict) == 0 {
		t.Fatal("append delta omitted changed or dropped fragments")
	}
	mustApply(t, st, `<wb:topic name="active"><wb:state value="researching" owner="worker" eta_minutes="5"/></wb:topic>`)
	relations = true
	meta := build()
	if counts["render/panel-body"] != 0 || counts["render/doc-body"] != 0 || counts["render/node"] > 7 {
		t.Fatalf("metadata render %+v", counts)
	}
	if topic := meta.Topics["active"]; topic.Owner != "worker" || topic.Eta == nil || topic.Eta.Minutes != 5 || topic.State != StateImplementing {
		t.Fatal("owner/state/ETA semantic missing", topic.Owner, topic.State, topic.Eta)
	}
	topic := meta.Topics["active"]
	if topic.Relations.Agents[0].Key != "agent-1" || topic.Relations.Tickets[0].Status != TicketReady || topic.Relations.Topics[0].Key != "other" || topic.WaitingOn != "topic:other" {
		t.Fatal("relation semantics missing", topic.Relations, topic.WaitingOn)
	}
	st.Items[0].Status = StatusAnswered
	st.Items[0].Answer = "a"
	st.Items[0].Settled = 1
	_ = build()
	if counts["render/panel-body"] != 0 || counts["render/doc-body"] != 0 || counts["render/node"] > 8 {
		t.Fatalf("item render %+v", counts)
	}
	// Target display text changes invalidate only referencing leaves/bodies.
	st.Labels = map[string]string{"active": "Reference target changed"}
	_ = build()
	if counts["render/panel-body"] != 1 || counts["render/doc-body"] != 0 {
		t.Fatalf("reference invalidation %+v", counts)
	}
}

func TestBoardJSONSemanticIdentitiesAndInputs(t *testing.T) {
	st := sampleState()
	// One retained owner message can label several iteration rows. Even
	// identical InboxID/SentAt pairs must produce distinct topology keys.
	inputs := json.RawMessage(`[{"inbox_id":"same","sent_at":1000,"excerpt":"Owner words","chip_ids":[]},{"inbox_id":"same","sent_at":1000,"excerpt":"Again","chip_ids":[]}]`)
	st.Topics = append(st.Topics, TopicDoc{Name: "inputs", Entries: []Entry{
		{ID: "e901", Kind: EntryPanel, PanelID: "p901", Text: "First panel", Recap: "First", Seq: 1, Inputs: inputs},
		{ID: "e902", Kind: EntryPanel, PanelID: "p902", Text: "Second panel", Recap: "Second", Seq: 2, Inputs: inputs},
	}})
	st.Items = append(st.Items,
		Item{ID: 501, Topic: "inputs", Class: ClassCheck, Title: "Locked check", Status: StatusAssumed, Answer: "ok", Settled: 30},
		Item{ID: 502, Topic: "inputs", Class: ClassCheck, Title: "Open check", Status: StatusOpen})
	v := BuildView(st, ViewInput{ReplyID: "fixture", LazyHistory: true, Location: time.UTC})
	for i := range v.Topics {
		if v.Topics[i].Name == "inputs" {
			// This fixture tests all four headers as live topology. Gap selection
			// itself is covered by the lazy-history parity fixtures above.
			v.Topics[i].Timeline = []timelinePart{{Rows: runTimelineRows(v.Topics[i])}}
		}
	}
	b := assertBoardParity(t, v, BoardJSONReuse{})
	for _, topic := range b.Topics {
		seen := map[string]bool{}
		for _, id := range topic.EntriesOrder {
			if seen[id] || topic.Entries[id].Node == "" {
				t.Fatal("duplicate or missing entry fact", topic.Name, id)
			}
			seen[id] = true
		}
		clear(seen)
		for _, item := range topic.SettledItems {
			if seen[item.ID] {
				t.Fatal("duplicate settled identity", item.ID)
			}
			seen[item.ID] = true
		}
	}
	topic := b.Topics["inputs"]
	inputCount := 0
	for _, node := range topic.Nodes {
		if node.Kind == NodeInput {
			inputCount++
		}
	}
	if inputCount != 4 || topic.Items["item-501"].Status != StatusAssumed || topic.Items["item-502"].Status != StatusOpen || topic.Counts.Answered != 1 || topic.Entries["p902"].Parent != "e902" {
		t.Fatalf("input/locked/panel facts: inputs=%d topic=%+v", inputCount, topic)
	}
}

func TestBoardJSONNonLazyGapSlotDependencies(t *testing.T) {
	st := streamFixture()
	st.Topics[0].Entries[2].Mockup = &MockupMeta{SHA256: strings.Repeat("a", 64)}
	src := "/mockup/first"
	v := BuildView(st, ViewInput{ReplyID: "fixture", MockupSrc: func(string, string) string { return src }})
	cache := map[string]NodeRender{}
	reuse := BoardJSONReuse{Node: func(key string, render func() (NodeRender, error)) (NodeRender, error) {
		if n, ok := cache[key]; ok {
			return n, nil
		}
		n, err := render()
		if err == nil {
			cache[key] = n
		}
		return n, err
	}}
	before := assertBoardParity(t, v, reuse)
	found := false
	for _, n := range before.Topics["t"].Nodes {
		if n.Kind == NodeGap && len(n.Slots) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("fixture needs an inert gap containing body slots")
	}
	src = "/mockup/changed"
	after := assertBoardParity(t, v, reuse)
	if before.Rev == after.Rev || !strings.Contains(after.AssembleBoardHTML(), src) {
		t.Fatal("gap reused an obsolete body reference")
	}
}

func TestBoardJSONTopicMembershipAndReuse(t *testing.T) {
	st := sampleState()
	v := BuildView(st, ViewInput{ReplyID: "fixture", LazyHistory: true})
	topics := map[string]struct {
		revision string
		unit     TopicProjectionUnit
	}{}
	calls := 0
	reuse := BoardJSONReuse{Topic: func(name, rev string, build func() (TopicProjectionUnit, error)) (TopicProjectionUnit, error) {
		if c, ok := topics[name]; ok && c.revision == rev {
			return c.unit, nil
		}
		calls++
		u, err := build()
		topics[name] = struct {
			revision string
			unit     TopicProjectionUnit
		}{rev, u}
		return u, err
	}}
	b := assertBoardParity(t, v, reuse)
	before := calls
	again := assertBoardParity(t, v, reuse)
	if calls != before || again.Rev != b.Rev {
		t.Fatal("topic reuse missed")
	}
	v.Topics = append([]TopicView(nil), v.Topics...)
	v.Topics[0], v.Topics[1] = v.Topics[1], v.Topics[0]
	reordered := assertBoardParity(t, v, reuse)
	d, _ := reordered.DeltaFrom(b)
	if d.TopicOrder == nil || len(d.TopicUpserts) != 0 {
		t.Fatal("reorder delta")
	}
	removed := v.Topics[len(v.Topics)-1]
	v.Topics = v.Topics[:len(v.Topics)-1]
	smaller := assertBoardParity(t, v, reuse)
	d, _ = smaller.DeltaFrom(reordered)
	if d.TopicOrder == nil || !reflect.DeepEqual(d.TopicRemoves, []string{removed.Name}) {
		t.Fatal("remove delta")
	}
	v.Topics = append(v.Topics, removed)
	larger := assertBoardParity(t, v, reuse)
	d, _ = larger.DeltaFrom(smaller)
	if d.TopicOrder == nil || len(d.TopicUpserts) != 1 {
		t.Fatal("add delta")
	}
}

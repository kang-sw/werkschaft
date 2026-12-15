package wswhiteboard

import (
	"encoding/json"
	"html/template"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func wsViewDiffFromOutput(t *testing.T, out string) wsViewDiffPayload {
	t.Helper()
	z := xhtml.NewTokenizer(strings.NewReader(out))
	for z.Next() != xhtml.ErrorToken {
		tok := z.Token()
		if tok.Type != xhtml.StartTagToken || tok.Data != "script" {
			continue
		}
		for _, a := range tok.Attr {
			if a.Key == "data-wsv-diff" {
				var data wsViewDiffPayload
				if err := json.Unmarshal([]byte(a.Val), &data); err != nil {
					t.Fatal(err)
				}
				return data
			}
		}
	}
	t.Fatalf("no view diff: %s", out)
	return wsViewDiffPayload{}
}

func wsvCounts(d *wsViewDiff) [3]int {
	if d == nil {
		return [3]int{}
	}
	return [3]int{d.Added, d.Modified, d.Removed}
}

// Exercise the public render/count boundary as well as the structural function:
// reference resolution must never alter item kinds, locators or summary counts.
func assertWSViewDiff(t *testing.T, old, cur string, counts [3]int, want ...string) *wsViewDiff {
	t.Helper()
	d := diffWSView(old, cur, nil, "test")
	if d == nil || wsvCounts(d) != counts {
		t.Fatalf("diff = %+v, counts want %v", d, counts)
	}
	var locs []string
	for _, item := range d.Items {
		locs = append(locs, item.Kind+":"+item.Locator)
	}
	if want != nil && !reflect.DeepEqual(locs, want) {
		t.Fatalf("items = %v, want %v", locs, want)
	}
	pd := diffPanel(old, cur)
	if pd == nil || [3]int{pd.Added, pd.Modified, pd.Removed} != counts {
		t.Fatalf("panel counts = %+v, want %v", pd, counts)
	}
	p := &pageData{}
	out := string(p.renderPanel(EntryView{Entry: Entry{ID: "test", Text: cur}, Diff: pd}))
	payload := wsViewDiffFromOutput(t, out)
	if !reflect.DeepEqual(payload.Items, d.Items) {
		t.Fatalf("render/count disagreement:\n%+v\n%+v", payload.Items, d.Items)
	}
	var data panelDiffData
	m := panelDiffPayload.FindStringSubmatch(out)
	if len(m) != 2 {
		t.Fatal("missing shared gutter state metadata")
	}
	if err := json.Unmarshal([]byte(m[1]), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Changes) != 0 || strings.Contains(out, "<!--wbpdg:") {
		t.Fatalf("duplicate whole-view mark: %s", out)
	}
	resolved, _, _ := preprocessView(cur, &pageData{})
	if got := capturedView(t, out); got != resolved {
		t.Fatalf("capture changed: %q, want %q", got, resolved)
	}
	return d
}

func TestWSViewDiffEditorial(t *testing.T) {
	old := `<ws:view><v:article title="Article"><v:beat id="a" num="1" title="First"><p>old paragraph</p><v:card>old card</v:card><v:mermaid>flowchart LR
A-->B</v:mermaid></v:beat><v:beat id="b" title="Second"><p>unchanged sibling</p></v:beat></v:article></ws:view>`
	for _, tc := range []struct{ name, from, to, loc string }{
		{"paragraph", "old paragraph", "new paragraph", "v:article[0]/v:beat[0]/p[0]"},
		{"card", "old card", "new card", "v:article[0]/v:beat[0]/v:card[0]"},
		{"header", `title="First"`, `title="Changed"`, "v:article[0]/v:beat[0]/@head"},
		{"article header", `title="Article"`, `title="Changed"`, "v:article[0]/@head"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := assertWSViewDiff(t, old, strings.Replace(old, tc.from, tc.to, 1), [3]int{0, 1, 0}, "mod:"+tc.loc)
			if d.Items[0].WordDiff != (tc.name == "paragraph") {
				t.Fatalf("unexpected word diff: %+v", d.Items[0])
			}
		})
	}
	cur := strings.Replace(old, `title="First"`, `title="Changed"`, 1)
	cur = strings.Replace(cur, "old paragraph", "new paragraph", 1)
	assertWSViewDiff(t, old, cur, [3]int{0, 2, 0}, "mod:v:article[0]/v:beat[0]/@head", "mod:v:article[0]/v:beat[0]/p[0]")
	for _, tag := range []string{"v:beat", "v:step"} {
		for _, tc := range []struct{ oldHead, newHead, kind string }{
			{"", ` title="New"`, MarkNew}, {` title="Old"`, "", MarkDel},
		} {
			before := "<ws:view><" + tag + tc.oldHead + "><p>same</p></" + tag + "></ws:view>"
			after := "<ws:view><" + tag + tc.newHead + "><p>same</p></" + tag + "></ws:view>"
			d := diffWSView(before, after, nil, "test")
			if len(d.Items) != 1 || d.Items[0].Kind != tc.kind || d.Items[0].WordDiff {
				t.Fatalf("header add/remove: %+v", d)
			}
			if tc.kind == MarkDel && d.Items[0].Locator != tag+"[0]/p[0]" {
				t.Fatalf("removed header anchor: %+v", d)
			}
		}
	}
}

func TestWSViewDiffAddedRemovedUnits(t *testing.T) {
	for _, tag := range []string{"v:card", "v:step", "v:callout", "v:deep", "v:kv", "v:metric", "v:figure", "v:beat", "v:split"} {
		t.Run(tag, func(t *testing.T) {
			unit := "<" + tag + ` title="New" id="new"><p>first child</p><v:card>second child</v:card></` + tag + ">"
			base := `<ws:view><p>stable anchor</p></ws:view>`
			added := strings.Replace(base, "</ws:view>", unit+"</ws:view>", 1)
			assertWSViewDiff(t, base, added, [3]int{1, 0, 0}, "new:"+tag+"[0]")
			d := assertWSViewDiff(t, added, base, [3]int{0, 0, 1}, "del:p[0]")
			item := d.Items[0]
			if !item.After || !strings.HasPrefix(item.Old, "<pre>&lt;"+tag) || strings.Contains(item.Old, "<"+tag) {
				t.Fatalf("deleted structural snapshot: %+v", item)
			}
		})
	}
	old := `<ws:view><v:card>A</v:card><v:callout>B</v:callout><p>keep</p></ws:view>`
	cur := `<ws:view><p>keep</p></ws:view>`
	d := assertWSViewDiff(t, old, cur, [3]int{0, 0, 2}, "del:p[0]")
	if strings.Count(d.Items[0].Old, "<pre>") != 2 || d.Items[0].After {
		t.Fatalf("consecutive removal: %+v", d)
	}
	old = `<ws:view><v:split><v:card>only</v:card></v:split></ws:view>`
	cur = `<ws:view><v:split></v:split></ws:view>`
	d = assertWSViewDiff(t, old, cur, [3]int{0, 0, 1}, "del:")
	if d.Items[0].Container != "v:split[0]" || !d.Items[0].After {
		t.Fatalf("empty-container deletion: %+v", d)
	}
}

func TestWSViewDiffStableIdentity(t *testing.T) {
	for _, attr := range []string{"id", "num", "title"} {
		t.Run(attr, func(t *testing.T) {
			unit := func(id, body string) string {
				return "<v:beat " + attr + "=" + strconv.Quote(id) + "><p>" + body + "</p></v:beat>"
			}
			old := "<ws:view>" + unit("a", "old") + unit("b", "keep") + "</ws:view>"
			cur := "<ws:view>" + unit("inserted", "entirely new") + unit("a", "changed") + unit("b", "keep") + "</ws:view>"
			assertWSViewDiff(t, old, cur, [3]int{1, 1, 0}, "new:v:beat[0]", "mod:v:beat[1]/p[0]")
		})
	}
	// IDs disambiguate unrelated removed and added sections, even at equal lengths.
	old := `<ws:view><v:beat id="old"><p>same</p></v:beat></ws:view>`
	cur := `<ws:view><v:beat id="new"><p>same</p></v:beat></ws:view>`
	assertWSViewDiff(t, old, cur, [3]int{1, 0, 1}, "del:v:beat[0]", "new:v:beat[0]")
}

func TestWSViewDiffArticleWords(t *testing.T) {
	old := "<ws:view><v:article>\nOld **paragraph** text.\n\n- parent old\n  - nested unchanged\n\n<v:beat><v:lead>inside old</v:lead></v:beat>\n<v:lead>outside old</v:lead>\n</v:article></ws:view>"
	cur := strings.ReplaceAll(old, "old", "new")
	cur = strings.Replace(cur, "Old", "New", 1)
	d := assertWSViewDiff(t, old, cur, [3]int{0, 4, 0},
		"mod:v:article[0]/p[0]", "mod:v:article[0]/ul[0]/li[0]", "mod:v:article[0]/v:beat[0]/v:lead[0]", "mod:v:article[0]/v:lead[0]")
	for _, item := range d.Items {
		if !item.WordDiff || len(item.Words) == 0 {
			t.Fatalf("missing leaf words: %+v", item)
		}
		if strings.Contains(item.Old, "nested") {
			t.Fatalf("nested list in parent preview: %+v", item)
		}
		for _, edit := range item.Words {
			if strings.Contains(edit.Text, "nested") {
				t.Fatalf("nested list in parent words: %+v", item)
			}
		}
	}
	// A nested edit gets its own real parsed locator, while the parent's key stays equal.
	old = `<ws:view><ul><li>parent<ul><li>nested old</li></ul></li></ul><v:lead>root old</v:lead></ws:view>`
	cur = strings.ReplaceAll(old, "old", "new")
	assertWSViewDiff(t, old, cur, [3]int{0, 2, 0}, "mod:ul[0]/li[0]/ul[0]/li[0]", "mod:v:lead[0]")
	for _, tag := range []string{"p", "h1", "h2", "h3", "h4", "h5", "h6", "li", "pre", "blockquote", "table"} {
		before := "<ws:view><" + tag + ">old prose</" + tag + "></ws:view>"
		if tag == "table" {
			before = `<ws:view><table><tr><td>old prose</td></tr></table></ws:view>`
		}
		after := strings.Replace(before, "old", "new", 1)
		d := diffWSView(before, after, nil, "test")
		if d == nil || len(d.Items) != 1 || !d.Items[0].WordDiff || len(d.Items[0].Words) == 0 {
			t.Fatalf("%s word contract: %+v", tag, d)
		}
	}
}

func TestWSViewDiffMermaidOpaque(t *testing.T) {
	old := `<ws:view><v:card>keep</v:card><v:mermaid direction="LR">
flowchart LR
A-->B
<v:node for="A"><p>old node</p></v:node>
<v:scene label="old scene"/>
<v:beat title="old beat"><p>old text</p></v:beat>
</v:mermaid></ws:view>`
	cur := strings.ReplaceAll(old, "old", "new")
	d := assertWSViewDiff(t, old, cur, [3]int{0, 1, 0}, "mod:v:mermaid[0]")
	if d.Items[0].WordDiff || len(d.Items[0].Words) != 0 || strings.Contains(d.Items[0].Old, "data-wsv-mmd-idx") {
		t.Fatalf("opaque mermaid: %+v", d)
	}
	wantAll(t, d.Items[0].Old, "&lt;v:node", "&lt;v:scene", "&lt;v:beat", "old node", "A--&gt;B")
	removed := strings.Replace(old, old[strings.Index(old, "<v:mermaid"):strings.Index(old, "</v:mermaid>")+len("</v:mermaid>")], "", 1)
	d = assertWSViewDiff(t, old, removed, [3]int{0, 0, 1}, "del:v:card[0]")
	wantAll(t, d.Items[0].Old, "<pre>&lt;v:mermaid", "old node", "old scene")
}

func TestWSViewDiffResidues(t *testing.T) {
	for _, tc := range []struct{ name, before, after, head string }{
		{"split", `<v:split cols="1:1">`, `<v:split cols="2:1">`, "v:split[0]"},
		{"grid", `<v:grid cols="2">`, `<v:grid cols="3">`, "v:grid[0]"},
		{"when", `<v:when expr="x">`, `<v:when expr="y">`, "v:when[0]"},
		{"steps", `<v:steps align="start">`, `<v:steps align="end">`, "v:steps[0]"},
		{"stack", `<v:stack align="start">`, `<v:stack align="end">`, "v:stack[0]"},
		{"row", `<v:row align="start">`, `<v:row align="end">`, "v:row[0]"},
		{"compare", `<v:compare cols="1:1">`, `<v:compare cols="2:1">`, "v:compare[0]"},
		{"article", `<v:article title="Old">`, `<v:article title="New">`, "v:article[0]/@head"},
		{"article residue", `<v:article align="start">`, `<v:article align="end">`, "v:article[0]"},
		{"drawer title", `<v:drawer title="Old">`, `<v:drawer title="New">`, "v:drawer[0]/@head"},
		{"drawer when", `<v:drawer when="x">`, `<v:drawer when="y">`, "v:drawer[0]/@head"},
		{"tab label", `<v:tabs state="tab"><v:tab value="a" label="Old">`, `<v:tabs state="tab"><v:tab value="a" label="New">`, "v:tabs[0]/@head"},
		{"tabs state", `<v:tabs state="x"><v:tab value="a">`, `<v:tabs state="y"><v:tab value="a">`, "v:tabs[0]/@head"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			close := "</" + strings.Split(strings.TrimPrefix(tc.before, "<"), " ")[0] + ">"
			childLoc := strings.TrimSuffix(tc.head, "/@head") + "/v:card[0]"
			if strings.Contains(tc.before, "v:tab ") {
				close = "</v:tab></v:tabs>"
				childLoc = "v:tabs[0]/v:tab[0]/v:card[0]"
			}
			old := "<ws:view>" + tc.before + "<v:card>old card</v:card>" + close + "</ws:view>"
			pure := strings.Replace(old, tc.before, tc.after, 1)
			assertWSViewDiff(t, old, pure, [3]int{0, 1, 0}, "mod:"+tc.head)
			mixed := strings.Replace(pure, "old card", "new card", 1)
			assertWSViewDiff(t, old, mixed, [3]int{0, 2, 0}, "mod:"+tc.head, "mod:"+childLoc)
		})
	}
	old := `<ws:view state="x"><x-unknown align="start">old text<v:box><v:card>old card</v:card></v:box></x-unknown></ws:view>`
	cur := strings.ReplaceAll(old, "old", "new")
	cur = strings.Replace(cur, `state="x"`, `state="y"`, 1)
	assertWSViewDiff(t, old, cur, [3]int{0, 2, 0}, "mod:", "mod:x-unknown[0]/v:box[0]/v:card[0]")
}

func TestWSViewDiffTabs(t *testing.T) {
	old := `<ws:view><v:tabs><v:tab value="a" label="A"><v:card>old card</v:card></v:tab><v:tab value="b" label="B"><p>keep</p></v:tab></v:tabs></ws:view>`
	cur := strings.Replace(old, `<v:tab value="b"`, `<v:tab value="inserted" label="Added"><v:kv k="x" v="y"/></v:tab><v:tab value="b"`, 1)
	assertWSViewDiff(t, old, cur, [3]int{1, 1, 0}, "mod:v:tabs[0]/@head", "new:v:tabs[0]/v:tab[1]/v:kv[0]")
	assertWSViewDiff(t, cur, old, [3]int{0, 1, 1}, "mod:v:tabs[0]/@head", "del:v:tabs[0]/v:tab[1]")
	cur = strings.Replace(old, "old card", "new card", 1)
	assertWSViewDiff(t, old, cur, [3]int{0, 1, 0}, "mod:v:tabs[0]/v:tab[0]/v:card[0]")
}

func TestWSViewDiffPreprocessingLocators(t *testing.T) {
	raw := `<ws:view><x-unknown><v:card title="a > b /"/><script>bad</script><v:card>next</v:card><v:term label="T > /" data-wsv-term-idx="999"><p>definition</p></v:term><v:lead>old</v:lead></x-unknown><v:mermaid>flowchart LR
A-->B<v:beat>diagram only</v:beat></v:mermaid></ws:view>`
	tree := parseWSView(raw, &pageData{})
	for _, loc := range []string{"x-unknown[0]/v:card[0]", "x-unknown[0]/script[0]", "x-unknown[0]/v:card[1]", "x-unknown[0]/v:term[0]", "x-unknown[0]/v:lead[0]", "v:mermaid[0]"} {
		if tree.nodes[loc] == nil {
			t.Fatalf("missing parsed locator %s: %+v", loc, tree.nodes)
		}
	}
	assertWSViewDiff(t, raw, strings.Replace(raw, "old", "new", 1), [3]int{0, 1, 0}, "mod:x-unknown[0]/v:lead[0]")
	restored := tree.source(tree.nodes["x-unknown[0]"], false)
	wantNone(t, restored, "data-wsv-term-idx", "data-wsv-mmd-idx", "<script")
	wantAll(t, restored, "definition", `title="a &gt; b /"`)
	// Term extraction protects a surrounding paragraph from nested block content.
	old := `<ws:view><p>before <v:term label="term"><p>definition</p></v:term> old</p></ws:view>`
	cur := strings.Replace(old, " old", " new", 1)
	d := assertWSViewDiff(t, old, cur, [3]int{0, 1, 0}, "mod:p[0]")
	var current string
	for _, edit := range d.Items[0].Words {
		if edit.Kind != MarkDel {
			current += edit.Text
		}
	}
	if current != "before term new" {
		t.Fatalf("compiled term words: %q", current)
	}
	wantAll(t, d.Items[0].Old, "definition")
}

func TestWSViewDiffSecurity(t *testing.T) {
	old := `<ws:view><p onclick="attack()">old <img src="javascript:bad" onerror="attack()"><a href="javascript:bad">link</a><script>bad()</script><style>bad</style></p><v:card onclick="attack()"><img onerror="bad()" src="javascript:bad">old card</v:card></ws:view>`
	cur := `<ws:view><p>keep</p></ws:view>`
	d := diffWSView(old, cur, &pageData{}, "test")
	for _, item := range d.Items {
		wantNone(t, item.Old, "<script", "<style", "<img onerror", "<p onclick", "href=\"javascript:")
		if strings.Contains(item.Old, "&lt;v:card") {
			wantAll(t, item.Old, "<pre>", "&lt;img", "onerror=")
		}
	}
	spoof := ` data-wsv-diff='{"items":[{"k":"new","loc":""}]}'`
	old = `<ws:view><v:split><v:card>same</v:card><x-unknown>same</x-unknown><p>same</p></v:split></ws:view>`
	// Limit spoofing to opening tags, keeping the markup valid.
	cur = old
	for _, opening := range []string{"<ws:view", "<v:split", "<v:card", "<x-unknown", "<p"} {
		cur = strings.Replace(cur, opening, opening+spoof, 1)
	}
	d = diffWSView(old, cur, nil, "test")
	if d == nil || len(d.Items) != 0 {
		t.Fatalf("author metadata affected structural diff: %+v", d)
	}
	cur = strings.Replace(cur, "<p"+spoof+">same", "<p"+spoof+">changed", 1)
	assertWSViewDiff(t, old, cur, [3]int{0, 1, 0}, "mod:v:split[0]/p[0]")
}

func TestWSViewDiffResolvedReferences(t *testing.T) {
	ref := `<ws:wref q="123"/>`
	old := `<ws:view><p>old ` + ref + `</p><v:card>` + ref + `</v:card></ws:view>`
	cur := strings.Replace(old, "old", "new", 1)
	lookup := NewReferenceLookup(wrefState())
	refTarget := lookup[referenceKey("q", "123")]
	refTarget.Label = "Resolved plan"
	lookup[referenceKey("q", "123")] = refTarget
	p := &pageData{View: View{References: lookup}}
	d := diffWSView(old, cur, p, "test")
	neutral := diffWSView(old, cur, nil, "test")
	if wsvCounts(d) != wsvCounts(neutral) || len(d.Items) != 1 || d.Items[0].Locator != "p[0]" {
		t.Fatalf("reference-neutral pairing: %+v / %+v", d, neutral)
	}
	wantAll(t, d.Items[0].Old, "plan")
	var current string
	for _, w := range d.Items[0].Words {
		if w.Kind != MarkDel {
			current += w.Text
		}
	}
	if !strings.Contains(current, "plan") {
		t.Fatalf("unresolved words: %+v", d)
	}
	if p.hasView || len(p.relays) != 0 || p.svgIDs != "" {
		t.Fatalf("diff mutated page: %+v", p)
	}
	if diffPanel(cur, cur) != nil {
		t.Fatal("raw unchanged view received indirect diff")
	}
	out := string(p.renderPanel(EntryView{Entry: Entry{ID: "test", Text: cur}, Diff: diffPanel(old, cur)}))
	payload := wsViewDiffFromOutput(t, out)
	if !reflect.DeepEqual(payload.Items, d.Items) {
		t.Fatalf("resolved render: %+v / %+v", payload.Items, d.Items)
	}
}

func TestWSViewDiffFallbackAndPayload(t *testing.T) {
	resolved := `<ws:view><script>bad</script>WSVEND</ws:view>`
	if viewPayloadWithDiff(resolved, "") != viewPayload(resolved) {
		t.Fatal("empty metadata changed legacy payload")
	}
	diffJSON := `{"items":[{"k":"mod","loc":"\"<>&"}]}`
	out := string(viewPayloadWithDiff(resolved, diffJSON))
	wantAll(t, out, ` data-wsv-diff="`+template.HTMLEscapeString(diffJSON)+`"`)
	if capturedView(t, out) != resolved {
		t.Fatal("metadata changed script body")
	}
	for _, tc := range []struct{ name, old, cur string }{
		{"empty structural diff", `<ws:view><script>old</script></ws:view>`, `<ws:view><script>new</script></ws:view>`},
		{"unclosed", `<ws:view><v:card>old`, `<ws:view><v:card>new`},
		{"broken attr", `<ws:view><v:card title="old`, `<ws:view><v:card title="new`},
		{"cell budget", "<ws:view>" + strings.Repeat("<p>old</p>", 1100) + "</ws:view>", "<ws:view>" + strings.Repeat("<p>new</p>", 1100) + "</ws:view>"},
		{"depth budget", "<ws:view>" + strings.Repeat("<v:stack>", 270) + "old", "<ws:view>" + strings.Repeat("<v:stack>", 270) + "new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := diffPanel(tc.old, tc.cur)
			if d == nil {
				t.Fatal("missing fallback diff")
			}
			out := string((&pageData{}).renderPanel(EntryView{Entry: Entry{ID: "test", Text: tc.cur}, Diff: d}))
			if !strings.Contains(out, "text/ws-view") || !strings.Contains(out, "wbpdg-data:") {
				t.Fatal("malformed view broke rendering")
			}
			if strings.Contains(tc.name, "budget") || tc.name == "empty structural diff" {
				if d.Modified != 1 || !strings.Contains(out, "<!--wbpdg:0-->") || strings.Contains(out, " data-wsv-diff=") {
					t.Fatalf("whole-view fallback lost: %+v / %s", d, out)
				}
			}
		})
	}
}

func TestWSViewDiffRemovedProseSnapshots(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{`<p onclick="bad()">old <strong>paragraph</strong><script>bad</script><img src="javascript:bad" onerror="bad()"></p>`, "<p>old <strong>paragraph</strong>"},
		{`<v:lead><p>old <em>lead</em></p></v:lead>`, "<p>old <em>lead</em></p>"},
		{`<div><a href="javascript:bad">old</a><style>bad</style></div>`, "<div><a>old</a></div>"},
	} {
		old := "<ws:view>" + tc.source + "<hr></ws:view>"
		cur := "<ws:view><hr></ws:view>"
		d := assertWSViewDiff(t, old, cur, [3]int{0, 0, 1}, "del:hr[0]")
		wantAll(t, d.Items[0].Old, tc.want)
		wantNone(t, d.Items[0].Old, "<pre>", "onclick", "onerror", `src="javascript:`, `href="javascript:`, "<script", "<style")
	}
}

func TestWSViewDiffNestedOpaqueRestoration(t *testing.T) {
	old := `<ws:view><v:card><v:term label="explanation"><v:mermaid>flowchart LR
A-->B<v:node for="A">old source</v:node></v:mermaid></v:term></v:card></ws:view>`
	cur := `<ws:view></ws:view>`
	d := assertWSViewDiff(t, old, cur, [3]int{0, 0, 1}, "del:")
	wantAll(t, d.Items[0].Old, "&lt;v:term", "&lt;v:mermaid", "old source")
	wantNone(t, d.Items[0].Old, "data-wsv-mmd-idx", "data-wsv-term-idx")
	if !d.Items[0].After || d.Items[0].Container != "" {
		t.Fatalf("root end anchor: %+v", d.Items[0])
	}
}

func TestWSViewDiffGroupedRemovedTabUnits(t *testing.T) {
	old := `<ws:view><v:tabs><v:tab value="a" label="A"><v:card>one</v:card><v:deep>two</v:deep></v:tab><v:tab value="b" label="B"><p>keep</p></v:tab></v:tabs></ws:view>`
	cur := `<ws:view><v:tabs><v:tab value="b" label="B"><p>keep</p></v:tab></v:tabs></ws:view>`
	d := assertWSViewDiff(t, old, cur, [3]int{0, 1, 2}, "mod:v:tabs[0]/@head", "del:v:tabs[0]/v:tab[0]")
	if strings.Count(d.Items[1].Old, "<pre>") != 2 {
		t.Fatalf("removed tab units not grouped: %+v", d)
	}
}

func TestWSViewDiffListContainerChanges(t *testing.T) {
	// Pure and mixed ul -> ol change must retain a list container mark alongside child/sibling edits.
	old := `<ws:view><ul><li>same item</li></ul><p>old paragraph</p></ws:view>`
	pure := `<ws:view><ol><li>same item</li></ol><p>old paragraph</p></ws:view>`
	d := assertWSViewDiff(t, old, pure, [3]int{0, 1, 0}, "mod:ol[0]")
	if d.Items[0].WordDiff || !strings.Contains(d.Items[0].Old, "<ul><li>same item</li></ul>") {
		t.Fatalf("pure ul->ol snapshot: %+v", d.Items[0])
	}
	mixed := `<ws:view><ol><li>same item</li></ol><p>new paragraph</p></ws:view>`
	d = assertWSViewDiff(t, old, mixed, [3]int{0, 2, 0}, "mod:ol[0]", "mod:p[0]")
	if d.Items[0].WordDiff || !d.Items[1].WordDiff {
		t.Fatalf("mixed ul->ol word flags: %+v", d.Items)
	}

	// List attribute change (pure and mixed).
	oldAttr := `<ws:view><ol start="1"><li>same item</li></ol><p>old paragraph</p></ws:view>`
	pureAttr := `<ws:view><ol start="5"><li>same item</li></ol><p>old paragraph</p></ws:view>`
	assertWSViewDiff(t, oldAttr, pureAttr, [3]int{0, 1, 0}, "mod:ol[0]")
	mixedAttr := `<ws:view><ol start="5"><li>same item</li></ol><p>new paragraph</p></ws:view>`
	assertWSViewDiff(t, oldAttr, mixedAttr, [3]int{0, 2, 0}, "mod:ol[0]", "mod:p[0]")

	// Nested list kind and attribute changes alongside a sibling edit must not double-mark the parent li.
	oldNested := `<ws:view><ul><li>parent<ul><li>nested</li></ul></li></ul><p>old paragraph</p></ws:view>`
	curNested := `<ws:view><ul><li>parent<ol><li>nested</li></ol></li></ul><p>new paragraph</p></ws:view>`
	d = assertWSViewDiff(t, oldNested, curNested, [3]int{0, 2, 0}, "mod:ul[0]/li[0]/ol[0]", "mod:p[0]")
	wantAll(t, d.Items[0].Old, "<ul><li>nested</li></ul>")

	oldNestedAttr := `<ws:view><ul><li>parent<ol start="1"><li>nested</li></ol></li></ul><p>old paragraph</p></ws:view>`
	curNestedAttr := `<ws:view><ul><li>parent<ol start="3"><li>nested</li></ol></li></ul><p>new paragraph</p></ws:view>`
	assertWSViewDiff(t, oldNestedAttr, curNestedAttr, [3]int{0, 2, 0}, "mod:ul[0]/li[0]/ol[0]", "mod:p[0]")

	// Adding and removing a nested list leaves an unchanged parent li unmarked.
	flat := `<ws:view><ul><li>parent</li></ul></ws:view>`
	withNested := `<ws:view><ul><li>parent<ul><li>sub</li></ul></li></ul></ws:view>`
	assertWSViewDiff(t, flat, withNested, [3]int{1, 0, 0}, "new:ul[0]/li[0]/ul[0]")
	d = assertWSViewDiff(t, withNested, flat, [3]int{0, 0, 1}, "del:")
	if d.Items[0].Container != "ul[0]/li[0]" || !d.Items[0].After || !strings.Contains(d.Items[0].Old, "<ul><li>sub</li></ul>") {
		t.Fatalf("removed nested list anchor/snapshot: %+v", d.Items[0])
	}

	// Adding an li with a nested list marks both the trimmed li and its nested list; removing it preserves the nested subtree.
	baseList := `<ws:view><ul><li>keep</li></ul></ws:view>`
	addedItem := `<ws:view><ul><li>keep</li><li>added<ul><li>sub</li></ul></li></ul></ws:view>`
	assertWSViewDiff(t, baseList, addedItem, [3]int{2, 0, 0}, "new:ul[0]/li[1]", "new:ul[0]/li[1]/ul[0]")
	d = assertWSViewDiff(t, addedItem, baseList, [3]int{0, 0, 1}, "del:ul[0]/li[0]")
	if !d.Items[0].After || !strings.Contains(d.Items[0].Old, "<ul><li>sub</li></ul>") {
		t.Fatalf("removed li with nested list snapshot: %+v", d.Items[0])
	}

	// Author-supplied data-wsv-diff on list containers or items must not fabricate residue diffs.
	spoof := ` data-wsv-diff='{"items":[{"k":"new","loc":""}]}'`
	cleanList := `<ws:view><ul><li>same<ol><li>sub</li></ol></li></ul></ws:view>`
	spoofList := strings.Replace(cleanList, "<ul", "<ul"+spoof, 1)
	spoofList = strings.Replace(spoofList, "<ol", "<ol"+spoof, 1)
	spoofList = strings.Replace(spoofList, "<li", "<li"+spoof, 1)
	if got := diffWSView(cleanList, spoofList, nil, "test"); got == nil || len(got.Items) != 0 {
		t.Fatalf("author metadata on list fabricated diff: %+v", got)
	}
}

func TestWSViewDiffChartOpaque(t *testing.T) {
	old := `<ws:view><v:card>keep</v:card><v:chart title="Latency" height="360" data-wsv-chart-idx="99">{"title":"a < b & c > d <p>old</p>","data":{"values":[{"x":1}]}}</v:chart></ws:view>`
	cur := strings.Replace(old, `<p>old</p>`, `<p>new</p>`, 1)
	d := assertWSViewDiff(t, old, cur, [3]int{0, 1, 0}, "mod:v:chart[0]")
	if d.Items[0].WordDiff || len(d.Items[0].Words) != 0 {
		t.Fatalf("chart diff should be atomic, got %+v", d.Items[0])
	}
	wantNone(t, d.Items[0].Old, "data-wsv-chart-idx")
	wantAll(t, d.Items[0].Old, "<pre>&lt;v:chart", template.HTMLEscapeString(`"a < b & c > d <p>old</p>"`), `&lt;/v:chart&gt;`)

	// Removal snapshot must also preserve raw chart JSON without data-wsv-chart-idx.
	removed := `<ws:view><v:card>keep</v:card></ws:view>`
	d = assertWSViewDiff(t, old, removed, [3]int{0, 0, 1}, "del:v:card[0]")
	wantNone(t, d.Items[0].Old, "data-wsv-chart-idx")
	wantAll(t, d.Items[0].Old, "<pre>&lt;v:chart", template.HTMLEscapeString(`"a < b & c > d <p>old</p>"`))

	// Whitespace/JSON formatting change inside <v:chart> must still be detected as a modification,
	// and author-supplied data-wsv-chart-idx alone must not fabricate a diff.
	spoofOnly := strings.Replace(old, ` data-wsv-chart-idx="99"`, "", 1)
	if got := diffWSView(old, spoofOnly, nil, "test"); got == nil || len(got.Items) != 0 {
		t.Fatalf("spoofed data-wsv-chart-idx fabricated diff: %+v", got)
	}
	reformatted := strings.Replace(spoofOnly, `"x":1`, `"x": 1`, 1)
	assertWSViewDiff(t, spoofOnly, reformatted, [3]int{0, 1, 0}, "mod:v:chart[0]")

	// Self-closing chart before a full chart must not swallow the intervening markup.
	mixed := `<ws:view><v:chart title="Empty" data-wsv-chart-idx="7"/><p>old</p><v:chart title="Real">{"mark":"bar"}</v:chart></ws:view>`
	mixedCur := strings.Replace(mixed, "<p>old</p>", "<p>new</p>", 1)
	assertWSViewDiff(t, mixed, mixedCur, [3]int{0, 1, 0}, "mod:p[0]")
}

func TestWSViewDiffProtectUnclosedLinear(t *testing.T) {
	const count = 400
	var raw strings.Builder
	var want strings.Builder
	raw.WriteString("<ws:view>")
	want.WriteString("<ws:view>")
	// Closed instances before unclosed ones must still extract normally.
	raw.WriteString(`<v:chart title="C0">{"mark":"bar"}</v:chart>`)
	want.WriteString(`<v:chart title="C0" data-wsv-chart-idx="0"></v:chart>`)
	// First unclosed chart precedes a closed mermaid to verify per-kind flags stay independent.
	raw.WriteString(`<v:chart data-wsv-chart-idx="7">`)
	want.WriteString(`<v:chart>`)
	raw.WriteString(`<v:mermaid title="M0">A-->B</v:mermaid>`)
	want.WriteString(`<v:mermaid title="M0" data-wsv-mmd-idx="0"></v:mermaid>`)
	for i := 0; i < count; i++ {
		raw.WriteString(`<v:chart data-wsv-chart-idx="9"><v:mermaid data-wsv-mmd-idx="8">`)
		want.WriteString(`<v:chart><v:mermaid>`)
		if i%50 == 0 {
			raw.WriteString(`<v:chart data-wsv-chart-idx="3"/><v:mermaid data-wsv-mmd-idx="4"/>`)
			want.WriteString(`<v:chart></v:chart><v:mermaid></v:mermaid>`)
		}
	}
	raw.WriteString("<p>tail</p></ws:view>")
	want.WriteString("<p>tail</p></ws:view>")

	searches := 0
	tree := &wsvTree{
		findClose: func(re *regexp.Regexp, s string) []int {
			searches++
			return re.FindStringIndex(s)
		},
	}
	got := tree.protect(raw.String())
	if got != want.String() {
		t.Fatalf("protect output mismatch:\nlen=%d want=%d", len(got), len(want.String()))
	}
	// Expect exactly 4 close searches: closed chart, first unclosed chart, closed mermaid, first unclosed mermaid.
	if searches != 4 {
		t.Fatalf("close searches = %d, want 4", searches)
	}
	if len(tree.charts) != 1 || len(tree.mmd) != 1 {
		t.Fatalf("extracted counts charts=%d mmd=%d, want 1/1", len(tree.charts), len(tree.mmd))
	}

	// Large unclosed-only input also completes cleanly through diffWSView without timing assumptions.
	largeOld := "<ws:view>" + strings.Repeat(`<v:chart><v:mermaid>`, 500) + "<p>old</p></ws:view>"
	largeCur := strings.Replace(largeOld, "<p>old</p>", "<p>new</p>", 1)
	if d := diffPanel(largeOld, largeCur); d == nil {
		t.Fatal("expected non-nil diff for large unclosed input")
	}
}

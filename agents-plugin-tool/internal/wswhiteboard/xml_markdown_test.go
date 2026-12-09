package wswhiteboard

import (
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"strings"
	"testing"
)

func TestXMLMarkdownDedent(t *testing.T) {
	for _, body := range []string{
		"\n    prose\n\n    more\n",
		"\r\n\tprose\r\n\tmore\r\n",
		"\n    ```go\n      inner\n    ```\n",
		"\n    - item\n    - next\n",
		"\n    > quote\n",
	} {
		want, _, _ := dedentMarkdownRun(body)
		got, _ := dedentXMLMarkdown(body, nil)
		if strings.TrimSpace(strings.ReplaceAll(got, "\r\n", "\n")) != strings.TrimSpace(want) {
			t.Fatalf("dedent %q = %q, want %q", body, got, want)
		}
	}
	for _, literal := range []string{"&lt;ws:view&gt;", "<wb:raw><ws:view></wb:raw>", "<![CDATA[<ws:view>]]>"} {
		st := &State{}
		mustApply(t, st, replyXML("", "\n    雪\n    "+literal+"\n"))
		got := lastReply(t, st).Text
		if !strings.Contains(got, "\n&lt;ws:view>") || strings.Contains(got, "    ") {
			t.Fatalf("literal remapping: %q", got)
		}
	}
	for _, body := range []string{"    prose", "first\n\n    later"} {
		html := string((&pageData{}).renderDoc(body, nil))
		doc := docParser.Parse(text.NewReader([]byte(body)))
		if doc.FirstChild() == nil || doc.FirstChild().Kind() != ast.KindParagraph || strings.Contains(html, "<pre") || strings.Contains(html, "<code") {
			t.Fatalf("indented prose: %s", html)
		}
	}
	st := &State{}
	mustApply(t, st, panelCommandXML("t", `recap="doc"`, "\n    ## Heading\n\n    - item\n"))
	if got := entries(t, st, "t")[0].Text; strings.Contains(got, "    ") {
		t.Fatalf("panel not dedented: %q", got)
	}
}

func TestXMLMarkdownLiteralOffsetBytes(t *testing.T) {
	body := "\r\n\t雪 <one>\r\n\t<two>\r\n"
	openings := []int{strings.Index(body, "<one>"), strings.Index(body, "<two>")}
	got, mapped := dedentXMLMarkdown(body, openings)
	for i, tag := range []string{"<one>", "<two>"} {
		if mapped[i] != strings.Index(got, tag) {
			t.Fatalf("offset %d: %v in %q", i, mapped, got)
		}
	}
}

func TestXMLBlockFormSingleParagraph(t *testing.T) {
	st := &State{}
	mustApply(t, st, panelXML("t", "inline > quote", "  payload &amp; <b>raw</b>  "))
	if got := entries(t, st, "t")[0].Text; got != "  payload & <b>raw</b>  " {
		t.Fatalf("inline panel changed: %q", got)
	}
	for _, source := range []string{
		"\n    Single paragraph\n  ",
		"\r\n\tSingle paragraph\r\n  ",
		"\n    <wb:raw>    Single paragraph</wb:raw>\n  ",
		"\n    <![CDATA[    Single paragraph]]>\n  ",
	} {
		st := &State{}
		mustApply(t, st, replyXML(` about="Why > now?"`, source))
		if got := lastReply(t, st).Text; got != "Single paragraph" {
			t.Fatalf("block reply: %q", got)
		}
	}
}

func TestXMLBlockMarkdownIntegration(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy">
 <wb:title>Inline title</wb:title>
 <wb:option>
    Option prose
 </wb:option>
 <wb:why>
    Why prose
 </wb:why>
 <wb:recommend>
    a: Recommend prose
 </wb:recommend>
 <wb:link>docs/readme.md</wb:link>
 </wb:add></wb:topic>`)
	item := st.Items[0]
	if item.Title != "Inline title" || item.Options[0] != "Option prose" || item.Rationale != "Why prose" || item.Recommendation != "a: Recommend prose" || item.Links[0] != "docs/readme.md" {
		t.Fatalf("item fields: %+v", item)
	}
	for _, field := range []string{item.Options[0], item.Rationale, item.Recommendation} {
		if got := string((&pageData{}).itemField(field, "test")); strings.Contains(got, "<pre") || !strings.Contains(got, "prose") {
			t.Fatalf("field HTML: %s", got)
		}
	}
	for _, body := range []string{
		"\n    ## Heading\n\n    - item\n\n    > quote\n",
		"\n    ```go\n      inner\n    ```\n",
		"\n    <div>HTML block</div>\n",
		"\n    <wb:raw>    <ws:view><v:article title=\"Example\">text</v:article></ws:view></wb:raw>\n",
	} {
		st := &State{}
		mustApply(t, st, panelXML("t", "block", body))
		entry := entries(t, st, "t")[0]
		html := string((&pageData{}).renderPanel(EntryView{Entry: entry}))
		switch {
		case strings.Contains(body, "```"):
			if !strings.Contains(entry.Text, "\n  inner\n") || !strings.Contains(html, "<pre") {
				t.Fatalf("fence indentation: %q / %s", entry.Text, html)
			}
		case strings.Contains(body, "<ws:view>"):
			if !strings.Contains(entry.Text, "<ws:view>") || strings.Contains(entry.Text, "    <ws:view>") || !strings.Contains(html, "ws-view") {
				t.Fatalf("raw view: %q / %s", entry.Text, html)
			}
		case strings.Contains(body, "<div>"):
			if !strings.Contains(html, "<div>HTML block</div>") {
				t.Fatalf("HTML block: %s", html)
			}
		default:
			for _, tag := range []string{"<h2", "<ul>", "<blockquote>"} {
				if !strings.Contains(html, tag) {
					t.Fatalf("missing %s: %s", tag, html)
				}
			}
		}
	}
}

func TestIndentedReferencesRemainActive(t *testing.T) {
	p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	for _, raw := range []bool{false, true} {
		out := string(RenderText("    <ws:wref q=\"123\"/>", TextTargets{References: p.References, HTML: raw}))
		if !strings.Contains(out, "data-wb-nav") {
			t.Fatalf("indented reference: %s", out)
		}
	}
	if got := PrepareActionText("    " + demoAction).Plain(); strings.Contains(got, "<ws:act") {
		t.Fatalf("indented action stayed inert: %s", got)
	}
}

func TestXMLItemFieldLayout(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"inline", "  a: full rationale &amp; text  ", "  a: full rationale & text  "},
		{"block paragraph", "\n    a: paragraph\n  ", "a: paragraph"},
		{"block lines", "\n    a: first\n      second\n  ", "a: first\n  second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, "<wb:topic name=\"t\"><wb:add class=\"policy\"><wb:title>Title</wb:title><wb:option>"+tc.body+"</wb:option><wb:why>"+tc.body+"</wb:why><wb:recommend>"+tc.body+"</wb:recommend></wb:add></wb:topic>")
			item := st.Items[0]
			if item.Options[0] != tc.want || item.Rationale != tc.want || item.Recommendation != tc.want {
				t.Fatalf("item fields: %+v; want %q", item, tc.want)
			}
		})
	}
}

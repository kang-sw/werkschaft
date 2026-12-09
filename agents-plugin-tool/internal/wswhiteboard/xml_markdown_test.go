package wswhiteboard

import (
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
		if !strings.Contains(html, "<p>") || strings.Contains(html, "<pre") {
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

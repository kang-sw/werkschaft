package wswhiteboard

import (
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

// panelScript is the shape that broke in production: blank lines, &&, <
// comparisons, and a '<mark>' string inside a script.
const panelScript = `(function () {
  var rows = document.querySelectorAll('.x');

  if (rows.length > 0 && rows.length < 9) {
    var tag = '<mark>';

    for (var i = 0; i < rows.length; i++) {
      rows[i].innerHTML = tag + i + '</mark>';
    }
  }


  window.done = true;
})();`

// TestPanelScriptReachesFrameVerbatim: a <script> or <style> in a panel body
// reaches the frame byte for byte whatever precedes it and however many
// blank lines it holds, while the markdown around it still renders. The
// <div> line opens a CommonMark HTML block that goldmark ends at a blank
// line, which used to hand the rest of the script to markdown.
func TestPanelScriptReachesFrameVerbatim(t *testing.T) {
	const style = "<style>\n.x { color: red; }\n\n.y > .x { margin: 0 }\n</style>"
	const css = ".x { color: red; }\n\n.y > .x { margin: 0 }"
	cases := map[string]string{
		"style, div, script": style + "\n<div class=\"x\">\n  <b>hi</b>\n</div>\n<script>" + panelScript + "</script>",
		"div then script":    "<div class=\"x\">one</div>\n<script>" + panelScript + "</script>",
		"script on own line": "<div class=\"x\">one</div>\n<script>\n" + panelScript + "\n</script>\n",
		"script after text":  "intro\n<script>" + panelScript + "</script>",
		"span line":          "<span class=\"x\">one</span>\n<script>" + panelScript + "</script>",
		"uppercase tags":     "<DIV class=\"x\">one</DIV>\n<SCRIPT>" + panelScript + "</SCRIPT>",
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			payload += "\n\nafter **markdown**\n\n<script>var second = 1 &&\n\n2;</script>"
			st := &State{}
			mustApply(t, st, panelXML("mock", "mockup", payload))
			regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
			if err != nil {
				t.Fatal(err)
			}
			doc := frameDocs(t, string(regions.Board))["entry:e1"]
			if !strings.Contains(doc, panelScript) {
				t.Errorf("panel script is not verbatim in the frame:\n%s", doc)
			}
			wantAll(t, doc, "var second = 1 &&\n\n2;</script>", "after <strong>markdown</strong>")
			if strings.Contains(name, "style") {
				wantAll(t, doc, css)
			}
			wantNone(t, doc[strings.Index(doc, "(function"):strings.Index(doc, "window.done")], "<p>", "<br")
		})
	}
}

// TestTopicBodyScriptReachesFrameVerbatim: wb:body shares the panel's
// pipeline, so it gets the same guarantee, and a <pre> with blank lines too.
func TestTopicBodyScriptReachesFrameVerbatim(t *testing.T) {
	body := "<div class=\"x\">one</div>\n<pre>\nline 1\n\nline 3 && <b>\n</pre>\n<div class=\"y\">two</div>\n<textarea>\na\n\nb\n</textarea>\n<script>" + panelScript + "</script>"
	st := &State{Seq: 1, Topics: []TopicDoc{{Name: "doc", Body: body, Changed: 1}}}
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	doc := frameDocs(t, string(regions.Board))["doc"]
	wantAll(t, doc, panelScript, "<pre>\nline 1\n\nline 3 && <b>\n</pre>", "<textarea>\na\n\nb\n</textarea>")
}

var rawTextHTMLTags = map[string]bool{
	"iframe":    true,
	"noembed":   true,
	"noframes":  true,
	"plaintext": true,
	"script":    true,
	"style":     true,
	"textarea":  true,
	"title":     true,
	"xmp":       true,
}

func assertNoRawTextHTMLTags(t *testing.T, rendered string) {
	t.Helper()
	lower := strings.ToLower(rendered)
	for tag := range rawTextHTMLTags {
		if strings.Contains(lower, "<"+tag) {
			t.Errorf("rendered HTML contains raw-text tag <%s: %s", tag, rendered)
		}
	}

	doc, err := xhtml.Parse(strings.NewReader("<!doctype html><html><body>" + rendered + "</body></html>"))
	if err != nil {
		t.Fatalf("html.Parse failed: %v\nhtml: %s", err, rendered)
	}
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && rawTextHTMLTags[strings.ToLower(n.Data)] {
			t.Errorf("rendered HTML parsed a raw-text element <%s>: %s", n.Data, rendered)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
}

// TestFencedRawTextTagsStayCode: raw-text tags shown in a fenced code block
// stay escaped code, including when Chroma splits their punctuation and names
// into syntax spans.
func TestFencedRawTextTagsStayCode(t *testing.T) {
	const raw = "<script>\n" +
		"var a = 1;\n\n" +
		"var b = 2;\n" +
		"</script>\n" +
		"<style>\n" +
		"body { color: red; }\n" +
		"</style>\n" +
		"<textarea>\n" +
		"literal <b>text</b>\n" +
		"</textarea>\n" +
		"<title>literal title</title>\n"
	for _, tc := range []struct {
		name      string
		lang      string
		wantSpans bool
	}{
		{name: "html highlighted", lang: "html", wantSpans: true},
		{name: "plaintext fallback", lang: "plaintext"},
		{name: "unhighlighted", lang: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := &pageData{}
			fence := strings.Repeat(string(rune(96)), 3)
			out := string(page.renderDoc("<div>x</div>\n\n"+fence+tc.lang+"\n"+raw+fence+"\n", nil))
			assertNoRawTextHTMLTags(t, out)
			_, gotText, spans := parseFirstCodeElement(t, out)
			if gotText != raw {
				t.Fatalf("code textContent = %q, want exact source %q\nhtml: %s", gotText, raw, out)
			}
			if tc.wantSpans && len(spans) == 0 {
				t.Fatalf("highlighted fence emitted no syntax spans: %s", out)
			}
			if !tc.wantSpans && len(spans) != 0 {
				t.Fatalf("plain fence emitted syntax spans %v: %s", spans, out)
			}
		})
	}
}

func TestRawTextOpenAfter(t *testing.T) {
	for _, c := range []struct{ line, open, want string }{
		{"<div>", "", ""},
		{"<script>", "", "script"},
		{"<script>a()</script>", "", ""},
		{"<script>a()</script><style>", "", "style"},
		{"<SCRIPT type=x>", "", "script"},
		{"</script> <pre>", "script", "pre"},
		{"var a = '<scripty>'", "", ""},
		{"x < y && z", "script", "script"},
		{"<textarea", "", "textarea"},
	} {
		if got := rawTextOpenAfter([]byte(c.line), c.open); got != c.want {
			t.Errorf("rawTextOpenAfter(%q, %q) = %q, want %q", c.line, c.open, got, c.want)
		}
	}
}

// TestPanelMaximizeOnlyOnPanelsWithBodies pins the served-board controls.
func TestPanelMaximizeOnlyOnPanelsWithBodies(t *testing.T) {
	st := &State{}
	mustApply(t, st, panelXML("a", "with body", "body text")+panelXML("a", "recap only", ""))
	regions, err := RenderRegions(BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	board := string(regions.Board)
	if n := strings.Count(board, `class="ibtn d-max"`); n != 1 {
		t.Errorf("framed board carries %d maximize buttons, want 1 (the panel with a body):\n%s", n, board)
	}
	wantAll(t, board, `class="ibtn d-min"`, `href="#l-maximize-2"`, `href="#l-minimize-2"`)
}

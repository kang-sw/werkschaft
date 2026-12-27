package wswhiteboard

import (
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"
)

// TestPanelRecapInlineFlattensInteractiveControls verifies decision (9756)=a
// and unified entrypanel structure for both standalone and paired panels:
// inline emphasis and code spans stay formatted while links, references, and
// inline actions flatten to plain text with zero interactive descendants
// inside <button class="entry-panel-head">, plain non-interactive .pmark,
// and an accessible <button type="button" class="pchev"> inside
// .entry-panel-tools.
func TestPanelRecapInlineFlattensInteractiveControls(t *testing.T) {
	recap := "**Bold** *ital* `code` `pkg/foo.go` [site](https://example.com) https://example.org <ws:wref q=\"1\"/> <ws:act name=\"run\">Run</ws:act>"
	cases := []struct {
		name   string
		paired bool
	}{
		{name: "standalone", paired: false},
		{name: "paired", paired: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{
				Topics: []TopicDoc{{
					Name: "recap",
				}},
				Items: []Item{{
					ID:     1,
					Topic:  "recap",
					Class:  "policy",
					Status: "open",
					Title:  "Decision One",
				}},
			}
			t0 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
			panel := pairingPanel("e2", "p1", "analysis", 1)
			panel.Recap = recap
			panel.At = t0.Format(time.RFC3339)
			if tc.paired {
				reply := pairingReply("e1", "p1", "e2", 1)
				reply.At = t0.Format(time.RFC3339)
				st.Topics[0].Entries = []Entry{reply, panel}
			} else {
				st.Topics[0].Entries = []Entry{panel}
			}

			view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "recap-test", Location: time.UTC})
			view.Lang = "en"
			regions, err := RenderRegions(view)
			if err != nil {
				t.Fatalf("RenderRegions: %v", err)
			}
			out := string(regions.Board)
			if strings.Contains(out, "<details") || strings.Contains(out, "<summary") {
				t.Fatalf("native disclosure rendered: %s", out)
			}

			heads := pairNodes(t, out, "class", "entry-panel-head")
			if len(heads) != 1 {
				t.Fatalf("expected 1 entry-panel-head, got %d", len(heads))
			}
			head := heads[0]
			if head.Data != "button" {
				t.Fatalf("entry-panel-head tag = %q, want button", head.Data)
			}
			if head.Parent == nil || head.Parent.Data != "div" || head.Parent.FirstChild != head {
				t.Fatalf("entry-panel-head must be first child of div.entry-panel")
			}

			hasAttr := func(n *xhtml.Node, key, substr string) bool {
				for _, a := range n.Attr {
					if a.Key == key && (substr == "" || strings.Contains(" "+a.Val+" ", " "+substr+" ")) {
						return true
					}
				}
				return false
			}
			getAttr := func(n *xhtml.Node, key string) (string, bool) {
				for _, a := range n.Attr {
					if a.Key == key {
						return a.Val, true
					}
				}
				return "", false
			}

			// Verify zero interactive descendants inside <button class="entry-panel-head">
			// and confirm formatting tags are preserved.
			var sawStrong, sawEm, sawCode, sawPathCode, sawPmark bool
			var walk func(*xhtml.Node)
			walk = func(n *xhtml.Node) {
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == xhtml.ElementNode {
						switch c.Data {
						case "a", "button", "input", "select", "textarea":
							t.Fatalf("interactive descendant <%s> inside entry-panel-head", c.Data)
						case "strong":
							sawStrong = true
						case "em":
							sawEm = true
						case "code":
							if c.FirstChild != nil && c.FirstChild.Type == xhtml.TextNode {
								if c.FirstChild.Data == "code" {
									sawCode = true
								}
								if c.FirstChild.Data == "pkg/foo.go" {
									sawPathCode = true
								}
							}
						}
						if hasAttr(c, "class", "pmark") {
							sawPmark = true
							for _, forbidden := range []string{"role", "tabindex", "aria-expanded"} {
								if _, ok := getAttr(c, forbidden); ok {
									t.Fatalf(".pmark must not carry %s attribute", forbidden)
								}
							}
						}
						if hasAttr(c, "class", "pchev") {
							t.Fatalf(".pchev must live in .entry-panel-tools, not inside .entry-panel-head")
						}
						for _, a := range c.Attr {
							if a.Key == "tabindex" || (a.Key == "role" && a.Val == "button") {
								t.Fatalf("interactive attribute %s=%q inside entry-panel-head", a.Key, a.Val)
							}
						}
					}
					walk(c)
				}
			}
			walk(head)
			if !sawStrong || !sawEm || !sawCode || !sawPathCode || !sawPmark {
				t.Fatalf("recap formatting/pmark missing: strong=%v em=%v code=%v pathCode=%v pmark=%v\nhtml=%s", sawStrong, sawEm, sawCode, sawPathCode, sawPmark, out)
			}

			// Verify flattened link/reference/action text stayed readable inside .entry-recap.
			recapNodes := pairNodes(t, out, "class", "entry-recap")
			if len(recapNodes) != 1 {
				t.Fatalf("expected 1 .entry-recap, got %d", len(recapNodes))
			}
			var textBuf strings.Builder
			var collectText func(*xhtml.Node)
			collectText = func(n *xhtml.Node) {
				if n.Type == xhtml.TextNode {
					textBuf.WriteString(n.Data)
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collectText(c)
				}
			}
			collectText(recapNodes[0])
			gotText := textBuf.String()
			for _, want := range []string{"Bold", "ital", "code", "pkg/foo.go", "site", "https://example.org", "Run"} {
				if !strings.Contains(gotText, want) {
					t.Fatalf("flattened recap text missing %q: %q", want, gotText)
				}
			}
			if strings.Contains(gotText, "[site]") || strings.Contains(gotText, "<ws:") {
				t.Fatalf("recap text leaked raw markdown/tag markup: %q", gotText)
			}

			// Verify .entry-panel-tools sibling ends with <button type="button" class="pchev">
			// and [data-panel-note-slot] immediately follows .entry-panel-tools.
			tools := head.NextSibling
			if tools == nil || !hasAttr(tools, "class", "entry-panel-tools") {
				t.Fatalf("missing .entry-panel-tools sibling right after .entry-panel-head")
			}
			lastTool := tools.LastChild
			if lastTool == nil || lastTool.Data != "button" || !hasAttr(lastTool, "class", "pchev") {
				t.Fatalf("last child of .entry-panel-tools must be <button class=\"pchev\">, got %v", lastTool)
			}
			if typ, _ := getAttr(lastTool, "type"); typ != "button" {
				t.Fatalf(".pchev button type = %q, want button", typ)
			}
			if exp, ok := getAttr(lastTool, "aria-expanded"); !ok || exp != "true" {
				t.Fatalf(".pchev aria-expanded = %q (%v), want true", exp, ok)
			}
			slot := tools.NextSibling
			if slot == nil || !hasAttr(slot, "data-panel-note-slot", "") {
				t.Fatalf("missing [data-panel-note-slot] sibling right after .entry-panel-tools")
			}
		})
	}
}

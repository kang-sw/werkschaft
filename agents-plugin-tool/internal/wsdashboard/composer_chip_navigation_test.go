package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"golang.org/x/net/html"
)

func TestHistoryAnswerWholeChipTitlePreservesFullOriginalNote(t *testing.T) {
	note := strings.Repeat("long note 한글 ", 60) + "\n\"<&' tail"
	text := wsinbox.AnswerBlock([]wsinbox.Chip{{ID: "7", Answer: "ok", Note: note}}, []wsinbox.TopicNote{{Topic: "plan", Note: note}})
	lines, _, ok := wsinbox.ParseAnswerBlock(text)
	if !ok || len(lines) != 2 || lines[0].Note != note || lines[1].Note != note {
		t.Fatal("answer parser did not retain full original notes")
	}
	out := renderNamed(t, "achips", ConvEntry{Answers: lines})
	if strings.Contains(out, `title="`+note+`"`) || strings.Contains(out, "<script") {
		t.Fatal("note was not escaped in HTML attribute context")
	}
	root, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		class, title := "", ""
		for _, a := range n.Attr {
			if a.Key == "class" {
				class = a.Val
			}
			if a.Key == "title" {
				title = a.Val
			}
		}
		if class == "achip" || class == "achip tchip" {
			count++
			if title != note {
				t.Errorf("whole chip title lost note: %q", title)
			}
		}
		if class == "anote" && title != "" {
			t.Error("hover title still belongs only to clipped inner note")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(root)
	if count != 2 {
		t.Fatalf("answer chips = %d, want 2", count)
	}
}

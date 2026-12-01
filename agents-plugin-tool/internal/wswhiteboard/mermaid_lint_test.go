package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestMermaidWarnings(t *testing.T) {
	fence := strings.Repeat("\x60", 3)
	for _, tc := range []struct{ source, want string }{
		{"<ws:view><v:mermaid></v:mermaid></ws:view>", "empty"},
		{fence + "mermaid\ngraph TD; A-->B\n" + fence, ""},
		{fence + "mermaid\nmadeup\nA\n" + fence, "header"},
		{"<ws:view><v:mermaid>sequenceDiagram\nA->>B: hello; bye\n</v:mermaid></ws:view>", "semicolon"},
		{fence + "mermaid\nsequenceDiagram\nparticipant A as &lt;agent&gt;\n" + fence, "entities"},
		{fence + "mermaid\nflowchart LR\nA[broken --> B\n" + fence, "unbalanced"},
		{"<ws:view><v:mermaid>flowchart LR\nA[ok] --> B\n<v:beat>prose [</v:beat></v:mermaid></ws:view>", ""},
		{fence + "html\n<v:mermaid>oops</v:mermaid>\n" + fence, ""},
	} {
		warnings := strings.Join(MermaidWarnings(tc.source), "\n")
		if (tc.want == "" && warnings != "") || (tc.want != "" && !strings.Contains(warnings, tc.want)) {
			t.Errorf("%q: %q", tc.source, warnings)
		}
	}
}
func TestMermaidWarningsNeverRejectApply(t *testing.T) {
	st := &State{}
	source := "<ws:view><v:mermaid>sequenceDiagram\nA->>B: bad; text\n</v:mermaid></ws:view>"
	out, problems := Apply(st, panelXML("diagram", "test", "<wb:raw>"+source+"</wb:raw>"), Env{Now: time.Now()})
	if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) != 1 {
		t.Fatalf("out=%+v problems=%v", out, problems)
	}
	if !strings.Contains(st.Topics[0].Entries[0].Text, "bad; text") {
		t.Fatal("advisory changed authored source")
	}
	out, problems = Apply(st, "<wb:topic name=\"diagram\" label=\"same\"/>", Env{Now: time.Now()})
	if len(problems) > 0 || len(out.Warnings) > 0 {
		t.Fatalf("unchanged history relinted: %+v %v", out, problems)
	}
}
func TestMermaidFeedbackBoundedDeduplicatedAndTransient(t *testing.T) {
	var s mermaidFeedbackStore
	now := time.Now()
	s.record("a", "p1", "e1", "syntax error\nlong details", now)
	s.record("a", "p1", "e1", "duplicate", now)
	s.record("b", "p1", "e1", "other session", now)
	got := s.take("a", now)
	if len(got) != 1 || strings.Contains(got[0], "long details") {
		t.Fatal(got)
	}
	s.record("a", "p1", "e1", "repeat after reporting", now)
	if len(s.take("a", now)) != 0 || len(s.take("b", now)) != 1 {
		t.Fatal("dedup or isolation")
	}
	for i := 0; i < mermaidFeedbackCap+10; i++ {
		s.record("a", "p1", fmt.Sprint("e", i+2), strings.Repeat("한", 100), now)
	}
	if len(s.entries) != mermaidFeedbackCap || len(s.entries[0].message) > 240 {
		t.Fatal("bounds")
	}
	if len(s.take("a", now.Add(mermaidFeedbackTTL))) != 0 || len(s.entries) != 0 {
		t.Fatal("expired feedback retained")
	}
}

package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"os"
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
func TestMermaidWarningsFixtures(t *testing.T) {
	data, err := os.ReadFile("testdata/mermaid-lint-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Source string
		Expect string
		Line   int
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for i, fixture := range fixtures {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			fence := strings.Repeat("\x60", 3)
			for _, source := range []string{
				fence + "mermaid\n" + fixture.Source + "\n" + fence,
				"<ws:view><v:mermaid>" + fixture.Source + "</v:mermaid></ws:view>",
			} {
				if fixture.Expect != "clean" && fixture.Expect != "warn" {
					t.Fatalf("invalid fixture expectation: %q", fixture.Expect)
				}
				warnings := MermaidWarnings(source)
				if fixture.Expect == "clean" {
					if len(warnings) != 0 {
						t.Errorf("%q: %v", fixture.Source, warnings)
					}
				} else if len(warnings) != 1 || !strings.Contains(warnings[0], fmt.Sprintf(" line %d ", fixture.Line)) {
					t.Errorf("%q: want one warning on line %d, got %v", fixture.Source, fixture.Line, warnings)
				}
			}
		})
	}
}

func TestMermaidWarningsDoubleCircle(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"flowchart TD\nA(((done)))", ""},
		{"flowchart TD\nA(((\"f(x)\")))", ""},
		{"flowchart TD\nA(((a (b))))", "line 2"},
		// The vendored parser throws an internal error instead of a parse
		// rejection for this combination, so the masking case stays here and
		// out of the parser-oracle fixtures.
		{"flowchart TD\nA(((done)))\nB -> C", "line 3"},
	} {
		warnings := MermaidWarnings("<ws:view><v:mermaid>" + tc.source + "</v:mermaid></ws:view>")
		if tc.want == "" {
			if len(warnings) != 0 {
				t.Errorf("%q: %v", tc.source, warnings)
			}
		} else if len(warnings) != 1 || !strings.Contains(warnings[0], tc.want) {
			t.Errorf("%q: want %q, got %v", tc.source, tc.want, warnings)
		}
	}
}

func TestMermaidWarningsAnnotationsAndPrecedence(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"flowchart TD\nA[ok]\n<v:node id=\"A\">f(x)</v:node><v:edge>text [</v:edge><v:scene/>", ""},
		{"flowchart TD\n<v:beat>prose\nmore [\n</v:beat>\nA[f(x)]", "line 5"},
		{"flowchart TD\nA[broken; B[f(x)]", "unbalanced"},
		{"flowchart TD\nA[f(x)]; B[broken", "unbalanced"},
		{"flowchart TD\nsubgraph S\nA[f(x)]", "line 3"},
		{"sequenceDiagram\n\n%% comment\nA->>B: &lt;x&gt;; bye", "line 4 contains HTML entities"},
		{"sequenceDiagram\n\nA->>B: hi; bye", "line 3 contains a semicolon"},
	} {
		warnings := MermaidWarnings("<ws:view><v:mermaid>" + tc.source + "</v:mermaid></ws:view>")
		if tc.want == "" {
			if len(warnings) != 0 {
				t.Errorf("%q: %v", tc.source, warnings)
			}
		} else if len(warnings) != 1 || !strings.Contains(warnings[0], tc.want) {
			t.Errorf("%q: want %q, got %v", tc.source, tc.want, warnings)
		}
	}
}

func TestMermaidWarningsCaps(t *testing.T) {
	source := strings.Repeat("<ws:view><v:mermaid>flowchart TD\nA[f(x)]</v:mermaid></ws:view>\n", 10)
	if warnings := MermaidWarnings(source); len(warnings) != 8 {
		t.Fatalf("source cap: %v", warnings)
	}
	before := &State{}
	after := &State{Topics: []TopicDoc{{Name: "one", Body: source}, {Name: "two", Body: source}, {Name: "three", Body: source}}}
	if warnings := changedViewWarnings(before, after); len(warnings) != 16 {
		t.Fatalf("Apply cap: %v", warnings)
	}
}

func TestMermaidWarningsNewRuleNeverRejectApply(t *testing.T) {
	st := &State{}
	source := "<ws:view><v:mermaid>flowchart TD\nA[f(x)]</v:mermaid></ws:view>"
	out, problems := Apply(st, panelXML("diagram", "test", "<wb:raw>"+source+"</wb:raw>")+recapGroupXML("diagram", "r"), Env{Now: time.Now()})
	if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) != 1 {
		t.Fatalf("out=%+v problems=%v", out, problems)
	}
	if !strings.Contains(st.Topics[0].Entries[0].Text, "A[f(x)]") {
		t.Fatal("advisory changed source")
	}
	out, problems = Apply(st, "<wb:topic name=\"diagram\" label=\"same\"/>", Env{Now: time.Now()})
	if len(problems) > 0 || len(out.Warnings) != 0 {
		t.Fatalf("history relinted: %+v %v", out, problems)
	}
}

func TestMermaidWarningsNeverRejectApply(t *testing.T) {
	st := &State{}
	source := "<ws:view><v:mermaid>sequenceDiagram\nA->>B: bad; text\n</v:mermaid></ws:view>"
	out, problems := Apply(st, panelXML("diagram", "test", "<wb:raw>"+source+"</wb:raw>")+recapGroupXML("diagram", "r"), Env{Now: time.Now()})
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

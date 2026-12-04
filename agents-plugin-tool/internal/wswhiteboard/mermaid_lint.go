package wswhiteboard

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var mermaidMention = regexp.MustCompile(`(?i)mermaid`)
var mermaidViewPattern = regexp.MustCompile(`(?is)<v:mermaid\b[^>]*>(.*?)</v:mermaid\s*>`)
var mermaidAnnotations = regexp.MustCompile(`(?is)<v:(node|edge|scene|beat)\b[^>]*(?:/>|>.*?</v:(?:node|edge|scene|beat)\s*>)`)

// MermaidWarnings is an advisory, in-memory preflight, not a Mermaid parser.
// Browser compilation remains authoritative. No files or subprocesses are used.
func MermaidWarnings(source string) []string {
	if !mermaidMention.MatchString(source) {
		return nil
	}
	var diagrams []string
	src := []byte(source)
	_ = ast.Walk(docParser.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if f, ok := n.(*ast.FencedCodeBlock); ok {
			if strings.EqualFold(string(f.Language(src)), "mermaid") {
				var b strings.Builder
				for i := 0; i < f.Lines().Len(); i++ {
					line := f.Lines().At(i)
					b.Write(line.Value(src))
				}
				diagrams = append(diagrams, b.String())
			}
			// Do not lint ws-view examples inside code fences.
			for i := 0; i < f.Lines().Len(); i++ {
				line := f.Lines().At(i)
				for j := line.Start; j < line.Stop; j++ {
					src[j] = ' '
				}
			}
		}
		return ast.WalkContinue, nil
	})
	for _, m := range mermaidViewPattern.FindAllStringSubmatch(string(src), -1) {
		diagrams = append(diagrams, mermaidAnnotations.ReplaceAllString(m[1], ""))
	}
	var warnings []string
	for i, d := range diagrams {
		if issue := lintMermaid(d); issue != "" {
			warnings = append(warnings, fmt.Sprintf("Mermaid diagram %d: %s; check the source and update the panel.", i+1, issue))
			if len(warnings) == 8 {
				break
			}
		}
	}
	return warnings
}

func lintMermaid(source string) string {
	lines := strings.Split(strings.TrimSpace(source), "\n")
	var meaningful []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "%%") {
			meaningful = append(meaningful, line)
		}
	}
	if len(meaningful) == 0 {
		return "empty body"
	}
	header := strings.Fields(meaningful[0])[0]
	recognized := false
	for _, kind := range strings.Fields("flowchart graph sequenceDiagram classDiagram stateDiagram stateDiagram-v2 erDiagram journey gantt pie quadrantChart requirementDiagram gitGraph C4Context C4Container C4Component C4Dynamic C4Deployment mindmap timeline zenuml sankey-beta xyChart xychart-beta block-beta packet-beta architecture-beta kanban radar-beta treemap-beta") {
		if header == kind {
			recognized = true
			break
		}
	}
	if !recognized {
		return "unrecognized diagram header " + conciseMermaidError(header)
	}
	if len(meaningful) == 1 {
		if header == "graph" || header == "flowchart" {
			if _, body, ok := strings.Cut(meaningful[0], ";"); ok && strings.TrimSpace(body) != "" {
				if unbalancedMermaidLine(body) {
					return "flowchart has unbalanced quotes or brackets"
				}
				return ""
			}
		}
		return "diagram has no body"
	}
	for i, line := range meaningful[1:] {
		if header == "sequenceDiagram" && (strings.Contains(line, ":") || strings.HasPrefix(line, "participant ") || strings.HasPrefix(line, "actor ")) {
			if regexpEntity.MatchString(line) {
				return fmt.Sprintf("sequence line %d contains HTML entities (use Mermaid source characters)", i+2)
			}
			if strings.Contains(line, ";") {
				return fmt.Sprintf("sequence line %d contains a semicolon (use a newline)", i+2)
			}
		}
		if (header == "flowchart" || header == "graph") && unbalancedMermaidLine(line) {
			return fmt.Sprintf("flowchart line %d has unbalanced quotes or brackets", i+2)
		}
	}
	return ""
}

var regexpEntity = regexp.MustCompile(`&(?:lt|gt|amp|quot|apos|#\d+|#x[0-9a-fA-F]+);`)

func unbalancedMermaidLine(line string) bool {
	if strings.HasPrefix(line, "%%") {
		return false
	}
	var stack []rune
	quoted, escaped := false, false
	for _, c := range line {
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch c {
		case '[', '(', '{':
			stack = append(stack, c)
		case ']', ')', '}':
			if len(stack) == 0 {
				return true
			}
			want := map[rune]rune{']': '[', ')': '(', '}': '{'}[c]
			if stack[len(stack)-1] != want {
				return true
			}
			stack = stack[:len(stack)-1]
		}
	}
	return quoted || len(stack) > 0
}

func changedMermaidWarnings(before, after *State) []string {
	return changedWarnings(before, after, MermaidWarnings)
}

func changedViewWarnings(before, after *State) []string {
	return changedWarnings(before, after, MermaidWarnings, viewSchemaWarnings)
}

// Both advisory passes use the same changed sources and total response budget.
func changedWarnings(before, after *State, linters ...func(string) []string) []string {
	seen := map[string]bool{}
	bodies := map[string]string{}
	for _, t := range before.Topics {
		bodies[t.Name] = t.Body
		for _, e := range t.Entries {
			seen[e.ID] = true
		}
	}
	var warnings []string
	for _, t := range after.Topics {
		add := func(label, source string) {
			for _, lint := range linters {
				for _, w := range lint(source) {
					if len(warnings) < 16 {
						warnings = append(warnings, label+": "+w)
					}
				}
			}
		}
		if t.Body != bodies[t.Name] {
			add("topic "+t.Name, t.Body)
		}
		for _, e := range t.Entries {
			if !seen[e.ID] {
				add(e.PanelID+" ("+e.ID+")", e.Text)
			}
		}
	}
	return warnings
}

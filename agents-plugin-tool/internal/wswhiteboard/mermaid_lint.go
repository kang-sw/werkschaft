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
		diagrams = append(diagrams, mermaidAnnotations.ReplaceAllStringFunc(m[1], func(annotation string) string {
			return strings.Repeat("\n", strings.Count(annotation, "\n"))
		}))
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
	headerAt := -1
	for i, line := range lines {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "%%") {
			headerAt = i
			break
		}
	}
	if headerAt < 0 {
		return "empty body"
	}
	headerLine := strings.TrimSpace(lines[headerAt])
	header := strings.Fields(headerLine)[0]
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
	var blocks mermaidBlocks
	hasBody := false
	for i := headerAt; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if i == headerAt {
			if header != "graph" && header != "flowchart" {
				continue
			}
			_, body, ok := strings.Cut(line, ";")
			if !ok {
				continue
			}
			line = strings.TrimSpace(body)
		}
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		hasBody = true
		if mermaidSkipLine(line) {
			continue
		}
		var issue string
		switch header {
		case "graph", "flowchart":
			issue = blocks.flow(line, i+1)
		case "sequenceDiagram":
			issue = blocks.sequence(line, i+1)
		case "stateDiagram", "stateDiagram-v2", "erDiagram":
			issue = blocks.braces(header, line, i+1)
		}
		if issue != "" {
			return issue
		}
	}
	if !hasBody {
		return "diagram has no body"
	}
	return blocks.unfinished(header)
}

var regexpEntity = regexp.MustCompile(`&(?:lt|gt|amp|quot|apos|#\d+|#x[0-9a-fA-F]+);`)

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
	whys := map[int]string{}
	for _, item := range before.Items {
		whys[item.ID] = item.Rationale
	}
	for _, t := range before.Topics {
		bodies[t.Name] = t.Body
		for _, e := range t.Entries {
			seen[e.ID] = true
		}
	}
	var warnings []string
	add := func(label, source string) {
		for _, lint := range linters {
			for _, w := range lint(source) {
				if len(warnings) < 16 {
					warnings = append(warnings, label+": "+w)
				}
			}
		}
	}
	for _, t := range after.Topics {
		if t.Body != bodies[t.Name] {
			add("topic "+t.Name, t.Body)
		}
		for _, e := range t.Entries {
			if !seen[e.ID] {
				add(e.PanelID+" ("+e.ID+")", e.Text)
			}
		}
	}
	for _, item := range after.Items {
		if item.Rationale != whys[item.ID] {
			add(FormatID(item.ID)+" wb:why", item.Rationale)
		}
	}
	return warnings
}

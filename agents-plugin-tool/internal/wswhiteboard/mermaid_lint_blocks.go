package wswhiteboard

import (
	"fmt"
	"regexp"
	"strings"
)

var mermaidSequenceArrow = regexp.MustCompile(`[-=]+>|--?[x)]`)
var mermaidEndID = regexp.MustCompile(`(^|[ \t;&])end([ \t;&:]|$)`)
var mermaidFlowLink = regexp.MustCompile(`[<ox]?(?:-{2,}[>ox]?|={2,}>|-\.+->|~{3,})`)
var mermaidTextLink = regexp.MustCompile(`^(--|==|-\.)([^-=>.].*?)(--+>|==+>|\.->)`)
var mermaidEntityHeader = regexp.MustCompile(`^(?:[^ \t"{}:|]+|"[^"]+")(?:[ \t]+\[[^\]]*\])?[ \t]+\{$`)

func mermaidFirstWord(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimSuffix(fields[0], ":")
}

func mermaidSkipLine(line string) bool {
	switch mermaidFirstWord(line) {
	case "classDef", "class", "style", "linkStyle", "click", "direction", "accTitle", "accDescr":
		return true
	}
	return line == "" || strings.HasPrefix(line, "%%")
}

type mermaidBlocks struct {
	open []int
	note bool
}

func (b *mermaidBlocks) flow(line string, n int) string {
	statements := mermaidFlowStatements(line)
	scans := make([]mermaidFlowScan, len(statements))
	// The existing balance check wins over new rules on the same source
	// line, but excluded statements must never enter either check.
	for i, statement := range statements {
		if mermaidSkipLine(statement) {
			continue
		}
		scans[i] = scanMermaidFlow(statement)
		if scans[i].unbalanced {
			return fmt.Sprintf("flowchart line %d has unbalanced quotes or brackets", n)
		}
	}
	for i, statement := range statements {
		if mermaidSkipLine(statement) {
			continue
		}
		if scans[i].issue != "" {
			return fmt.Sprintf("flowchart line %d %s", n, scans[i].issue)
		}
		if mermaidFirstWord(statement) == "subgraph" {
			b.open = append(b.open, n)
			title := strings.TrimSpace(strings.TrimPrefix(statement, "subgraph"))
			if !strings.Contains(title, "[") {
				if issue := mermaidLabelIssue(title); issue != "" {
					return fmt.Sprintf("flowchart line %d %s", n, issue)
				}
			}
			continue
		}
		if statement == "end" {
			if len(b.open) == 0 {
				return fmt.Sprintf("flowchart line %d has an end without a subgraph; remove the extra end", n)
			}
			b.open = b.open[:len(b.open)-1]
			continue
		}
		outside := scans[i].outside
		if mermaidEndID.MatchString(mermaidFlowLink.ReplaceAllString(outside, " ")) {
			return fmt.Sprintf("flowchart line %d uses lowercase end as a node ID; rename it to End", n)
		}
		if issue := mermaidFlowEdgeIssue(outside); issue != "" {
			return fmt.Sprintf("flowchart line %d %s", n, issue)
		}
	}
	return ""
}

func (b *mermaidBlocks) sequence(line string, n int) string {
	plain := mermaidMaskQuotes(line)
	if strings.Contains(plain, ":") || strings.HasPrefix(plain, "participant ") || strings.HasPrefix(plain, "actor ") {
		if regexpEntity.MatchString(plain) {
			return fmt.Sprintf("sequence line %d contains HTML entities (use Mermaid source characters)", n)
		}
		if strings.Contains(plain, ";") {
			return fmt.Sprintf("sequence line %d contains a semicolon (use a newline)", n)
		}
	}
	switch mermaidFirstWord(line) {
	case "loop", "alt", "opt", "par", "par_over", "rect", "critical", "break", "box":
		b.open = append(b.open, n)
		return ""
	case "end":
		if len(b.open) == 0 {
			return fmt.Sprintf("sequence line %d has an end without a block; remove the extra end", n)
		}
		b.open = b.open[:len(b.open)-1]
		return ""
	case "else", "and", "option", "Note", "note", "participant", "actor", "activate", "deactivate", "autonumber", "title", "create", "destroy", "link", "links":
		return ""
	}
	message, _, hasColon := strings.Cut(plain, ":")
	if strings.Contains(message, "=>>") {
		return fmt.Sprintf("sequence line %d uses =>> as a message arrow; use ->>", n)
	}
	if mermaidSequenceArrow.MatchString(message) && !hasColon {
		return fmt.Sprintf("sequence line %d has a message without : text; add a colon and message text", n)
	}
	return ""
}

func (b *mermaidBlocks) braces(kind, line string, n int) string {
	plain := strings.TrimSpace(mermaidMaskQuotes(line))
	if b.note {
		if plain == "end note" {
			b.note = false
		}
		return ""
	}
	if strings.HasPrefix(plain, "note ") {
		if !strings.Contains(plain, ":") {
			b.note = true
		}
		return ""
	}
	if plain == "}" {
		if len(b.open) > 0 {
			b.open = b.open[:len(b.open)-1]
		} else if kind == "erDiagram" {
			return fmt.Sprintf("ER line %d has an extra }; remove it or add the entity opener", n)
		}
		return ""
	}
	header, _, _ := strings.Cut(plain, ":")
	header = strings.TrimSpace(header)
	structural := mermaidEntityHeader.MatchString(line)
	if kind != "erDiagram" {
		structural = structural || strings.HasPrefix(header, "state ") && strings.HasSuffix(header, "{") && !strings.Contains(header, "--")
	}
	if structural {
		b.open = append(b.open, n)
	}
	return ""
}

func (b *mermaidBlocks) unfinished(kind string) string {
	if len(b.open) == 0 {
		return ""
	}
	n := b.open[0]
	switch kind {
	case "flowchart", "graph":
		return fmt.Sprintf("flowchart line %d opens a subgraph without end; add the matching end", n)
	case "sequenceDiagram":
		return fmt.Sprintf("sequence line %d opens a block without end; add the matching end", n)
	case "stateDiagram", "stateDiagram-v2":
		return fmt.Sprintf("state line %d opens a block without }; add the matching }", n)
	case "erDiagram":
		return fmt.Sprintf("ER line %d opens an entity without }; add the matching }", n)
	}
	return ""
}

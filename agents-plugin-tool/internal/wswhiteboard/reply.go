package wswhiteboard

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const (
	maxReplyBytes      = 64 * 1024
	maxReplyAboutBytes = 1024
	maxReplyPanelBytes = 128
	// replySoftMaxRunes is the advisory brief-reply ceiling; it never refuses a write.
	replySoftMaxRunes = 450
)

func applyReply(p *problems, work *State, cmd command, topicOf topicResolver, now time.Time) {
	before := len(p.List)
	topic, topicOK := topicOf(cmd)
	panel, hasPanel := cmd.Attr("panel")
	selector := strings.TrimSpace(panel)
	if hasPanel && (selector == "" || len(selector) > maxReplyPanelBytes || !utf8.ValidString(panel) || strings.ContainsAny(panel, "\r\n")) {
		p.Add("%s: panel must be a non-empty single line of valid UTF-8, at most 128 bytes after trimming", cmd.Label())
	}
	about, _ := cmd.Attr("about")
	if len(about) > maxReplyAboutBytes || !utf8.ValidString(about) || strings.ContainsAny(about, "\r\n") {
		p.Add("%s: about must be a single line of valid UTF-8, at most 1024 bytes", cmd.Label())
	}
	body := cmd.Body
	switch {
	case len(body) > maxReplyBytes:
		p.Add("%s: reply body exceeds 65536 bytes; split the answer or use a panel", cmd.Label())
	case !utf8.ValidString(body):
		p.Add("%s: reply body must be valid UTF-8", cmd.Label())
	case strings.TrimSpace(body) == "":
		p.Add("%s: reply body must be non-empty", cmd.Label())
	case strings.ContainsRune(body, '\ufdd0'):
		p.Add("%s: reply body contains reserved U+FDD0; remove that character", cmd.Label())
	default:
		// XML decoding removes the distinction between authored and quoted tags.
		// Keep literal '<' as a Markdown entity outside code so downstream wref /
		// embed scanners can never activate a documented tag after storage.
		openings, ok := wsxmlcmd.LiteralBodyOpenings(cmd)
		if !ok {
			p.Add("%s: reply literal boundaries could not be read; check raw and CDATA delimiters", cmd.Label())
			break
		}
		if commandMarkdownBlockForm(cmd) {
			body, openings = dedentXMLMarkdown(body, openings)
		}
		code := replyCodeBytes(body)
		var safe strings.Builder
		last := 0
		for _, i := range openings {
			if !code[i] {
				safe.WriteString(body[last:i])
				safe.WriteString("&lt;")
				last = i + 1
			}
		}
		safe.WriteString(body[last:])
		body = safe.String()
		if len(body) > maxReplyBytes {
			p.Add("%s: reply body exceeds 65536 bytes after literal escaping; split the answer or use a panel", cmd.Label())
		} else if !compactReply(body) {
			p.Add("%s: use compact block Markdown and ws:wref references; HTML, images and active wb:/ws: tags are not allowed", cmd.Label())
		}
	}
	if len(p.List) != before || !topicOK {
		return
	}
	work.reopenWithEvent(topic, now)
	work.appendEntry(topic, Entry{Kind: EntryAgent, Role: EntryRoleReply, About: strings.TrimSpace(about), Text: body, ForPanel: selector}, now)
}

// Markdown's own boundaries decide which tag examples remain inert. The mask
// is bounded by maxReplyBytes and shared by escaping and active-tag validation.
func replyCodeBytes(body string) []bool {
	code := make([]bool, len(body))
	protect := func(s text.Segment) {
		for i := s.Start; i < s.Stop; i++ {
			code[i] = true
		}
	}
	_ = ast.Walk(docParser.Parse(text.NewReader([]byte(body))), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindCodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					protect(t.Segment)
				}
			}
			return ast.WalkSkipChildren, nil
		case ast.KindFencedCodeBlock, ast.KindCodeBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				protect(n.Lines().At(i))
			}
			if f, ok := n.(*ast.FencedCodeBlock); ok && f.Info != nil {
				protect(f.Info.Segment)
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return code
}

func compactReply(body string) bool {
	// References use the same shielding as panel/log rendering, including
	// safely escaped paired labels and inert tokens inside Markdown code.
	source := PrepareReferenceText(body, nil).Source
	code := replyCodeBytes(source)
	for i := 0; i < len(source); i++ {
		if source[i] != '<' || code[i] {
			continue
		}
		rest := strings.ToLower(source[i:min(len(source), i+5)])
		if strings.HasPrefix(rest, "<wb:") || strings.HasPrefix(rest, "<ws:") {
			return false
		}
	}
	ok := true
	_ = ast.Walk(docParser.Parse(text.NewReader([]byte(source))), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindImage, ast.KindRawHTML, ast.KindHTMLBlock:
			ok = false
		default:
			if n.Type() == ast.TypeBlock {
				switch n.Kind() {
				case ast.KindDocument, ast.KindParagraph, ast.KindTextBlock, ast.KindList, ast.KindListItem, ast.KindBlockquote, ast.KindCodeBlock, ast.KindFencedCodeBlock:
				default:
					ok = false
				}
			}
		}
		if !ok {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return ok
}

// replyStructureWarnings: a brief reply is one short paragraph/textblock.
// Overlong bodies skip parsing; shielding matches compactReply.
func replyStructureWarnings(source string) []string {
	if utf8.RuneCountInString(strings.TrimSpace(source)) > replySoftMaxRunes {
		return []string{fmt.Sprintf("wb:reply over %d runes; use a <wb:panel> with a brief <wb:reply> citing <ws:wref p=\"...\"/>", replySoftMaxRunes)}
	}
	doc := docParser.Parse(text.NewReader([]byte(PrepareReferenceText(source, nil).Source)))
	if doc.ChildCount() == 0 {
		return nil
	}
	if doc.ChildCount() == 1 {
		switch doc.FirstChild().Kind() {
		case ast.KindParagraph, ast.KindTextBlock:
			return nil
		}
	}
	return []string{`wb:reply structured or multi-block; use a <wb:panel> with a brief <wb:reply> citing <ws:wref p="..."/>`}
}

// Entry IDs are board-wide monotonic, and a rename (stem adoption) keeps
// entries under the new Name, so new entries are each topic's tail past
// before.EntrySeq — never name-keyed counts, and history is not scanned.
func changedReplyWarnings(before, after *State) []string {
	if after == nil {
		return nil
	}
	floor := 0
	if before != nil {
		floor = before.EntrySeq
	}
	var warnings []string
	for _, t := range after.Topics {
		start := len(t.Entries)
		for start > 0 && folderNumber(t.Entries[start-1].ID, "e") > floor {
			start--
		}
		for _, e := range t.Entries[start:] {
			if e.Role != EntryRoleReply {
				continue
			}
			ws := replyStructureWarnings(e.Text)
			if len(ws) == 0 {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("topic %s entry %s: wb:reply: accepted as stored (immutable; do not resend to clear this advisory); %s", t.Name, e.ID, ws[0]))
			if len(warnings) == 16 {
				return warnings
			}
		}
	}
	return warnings
}

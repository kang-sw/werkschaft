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
	// replySoftMaxRunes is the advisory brief-reply ceiling: a single
	// paragraph longer than this belongs in a panel. It never refuses a
	// write (see replyStructureWarnings).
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

// replyStructureWarnings is a non-fatal advisory for an accepted reply
// body (stored Markdown, entry Text): a brief reply is one short paragraph.
// It reports at most one warning when the body has multiple top-level
// blocks, a structured block (list, blockquote, or code block), or more
// than replySoftMaxRunes runes after trimming outer whitespace (exactly
// replySoftMaxRunes does not length-warn). References are shielded first,
// using the same rule as compactReply, so a brief reply citing ws:wref
// references is not mistaken for structure. Length counts runes of the
// stored source itself (after TrimSpace), never bytes and never the
// shielded text. The write always stays accepted and stored unchanged.
func replyStructureWarnings(source string) []string {
	var reasons []string
	if utf8.RuneCountInString(strings.TrimSpace(source)) > replySoftMaxRunes {
		reasons = append(reasons, fmt.Sprintf("longer than %d runes", replySoftMaxRunes))
	}
	shielded := PrepareReferenceText(source, nil).Source
	doc := docParser.Parse(text.NewReader([]byte(shielded)))
	blocks := 0
	structured := false
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		blocks++
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindList, ast.KindListItem, ast.KindBlockquote, ast.KindCodeBlock, ast.KindFencedCodeBlock:
			structured = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	if structured {
		reasons = append(reasons, "structured (list, blockquote, or code block)")
	}
	if blocks > 1 {
		reasons = append(reasons, "multiple blocks")
	}
	if len(reasons) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("wb:reply is %s for a brief reply; put longer or structured material in a wb:panel paired with a brief wb:reply citing <ws:wref p=\"...\"/>", strings.Join(reasons, ", "))}
}

// changedReplyWarnings mirrors changedWarnings for replies only: one
// warning per newly added offending reply (Role == EntryRoleReply), capped
// independently at 16 so view warnings cannot starve reply warnings.
//
// Append-only delta instead of a full-board seen set: applyWork hands this
// a clone of before in which topic order and existing entries are preserved
// and new entries only append (appendEntry; dropTopicDoc removes only
// entry-less topics), so a topic's new entries are exactly the suffix past
// its before-count. The map holds one count per topic name, never an entry
// history, and historical entries are not scanned at all. A topic whose
// entries shrank breaks that invariant (a replaced board, never an
// applyWork clone); it contributes no delta rather than re-warning history.
func changedReplyWarnings(before, after *State) []string {
	if after == nil {
		return nil
	}
	counts := map[string]int{}
	if before != nil {
		for _, t := range before.Topics {
			if _, ok := counts[t.Name]; !ok {
				counts[t.Name] = len(t.Entries)
			}
		}
	}
	var warnings []string
	for _, t := range after.Topics {
		start := counts[t.Name]
		delete(counts, t.Name)
		if start > len(t.Entries) {
			continue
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

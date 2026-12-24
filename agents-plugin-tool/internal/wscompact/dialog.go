package wscompact

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	// ToolRunMaxLines caps verbatim tool lines kept in a consecutive run before
	// earlier calls are folded into a single summary line.
	ToolRunMaxLines = 8
	// ToolArgsThresholdBytes is the minimum byte length before middle-eliding
	// a single tool call's argument preview in a dialog excerpt.
	ToolArgsThresholdBytes = 300
	// ToolArgsKeepBytes is the head and tail byte length preserved when
	// middle-eliding a tool call's argument preview.
	ToolArgsKeepBytes = 150

	// Element names renderDialog and renderDialogItem emit inside a dialog
	// section; dialogEntryTagNames shares them with StripCheckpointDialog.
	dialogTagName    = "dialog"
	toolGroupTagName = "tool-calls"
	messageTagName   = "message"
	mailTagName      = "mail"
	wakeTagName      = "wake"
	commandTagName   = "command"

	// dialogHeading is the Markdown heading line renderDialog writes first.
	dialogHeading = "## Dialog"

	dialogOpenTag     = "<" + dialogTagName + ">"
	dialogCloseTag    = "</" + dialogTagName + ">"
	toolGroupOpenTag  = "<" + toolGroupTagName + ">"
	toolGroupCloseTag = "</" + toolGroupTagName + ">"
	messageCloseTag   = "</" + messageTagName + ">"
	mailCloseTag      = "</" + mailTagName + ">"
	wakeCloseTag      = "</" + wakeTagName + ">"
	commandCloseTag   = "</" + commandTagName + ">"

	restoredMailMaxBytes      = 1024
	restoredMailGenericNotice = "[mail body truncated at 1 KiB; full body not retained in mailbox history]"
)

var (
	// dialogEntryTagNames lists every framing element whose raw closing tag the
	// dialog renderer may emit inside a rendered dialog section. All other raw
	// framing closes are section-level boundaries outside any dialog.
	dialogEntryTagNames = []string{dialogTagName, toolGroupTagName, messageTagName, mailTagName, wakeTagName, commandTagName}

	dialogWrapperBytes    = len(dialogOpenTag) + 1 + len(dialogCloseTag) + 1
	toolGroupWrapperBytes = len(toolGroupOpenTag) + 1 + len(toolGroupCloseTag) + 1

	xmlAttrReplacer = strings.NewReplacer(
		"\r\n", " ",
		"\r", " ",
		"\n", " ",
		"&", "&amp;",
		`"`, "&quot;",
		"<", "&lt;",
		">", "&gt;",
	)

	// framingCloseTagRE matches closing tags for compaction/restore XML framing
	// elements (case-insensitively) so untrusted conversation, summary, or file
	// payloads cannot terminate an enclosing framing block. Domain tags such as
	// <wb:*> or <skill> are intentionally excluded.
	framingCloseTagRE = regexp.MustCompile(`(?i)</\s*(tool-catalog|ws-restore|session-state|work-target|direct-children|recent-mail|held-mail|compaction-checkpoint|prior-compaction-output|omitted-range|fold-window|hint|session|task|lead-summary|worker-summary|children|exec-jobs|rereads|file|failed-tools|failed-tool|transcript|dialog|message|tool-calls|tool-call|tool-fold|mail|wake|command)\s*>`)
)

// EscapeXMLAttr escapes text for safe inclusion inside a double-quoted XML
// attribute value and collapses line breaks to spaces.
func EscapeXMLAttr(s string) string {
	return xmlAttrReplacer.Replace(s)
}

// EscapeFramingCloseTags neutralizes closing tags of ws compaction and restore
// XML framing elements inside untrusted or historical text payloads.
func EscapeFramingCloseTags(s string) string {
	return framingCloseTagRE.ReplaceAllStringFunc(s, func(match string) string {
		return "&lt;" + match[1:len(match)-1] + "&gt;"
	})
}

// ElideMiddle preserves up to keepBytes from the start and end of text on valid
// UTF-8 boundaries when text exceeds thresholdBytes, replacing the middle with
// an explicit omitted-byte count.
func ElideMiddle(text string, thresholdBytes, keepBytes int, join string) string {
	if len(text) <= thresholdBytes || keepBytes <= 0 || len(text) <= keepBytes*2 {
		return text
	}
	headEnd := keepBytes
	for headEnd > 0 && !utf8.RuneStart(text[headEnd]) {
		headEnd--
	}
	tailStart := len(text) - keepBytes
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	omitted := tailStart - headEnd
	if omitted <= 0 {
		return text
	}
	elided := text[:headEnd] + join + fmt.Sprintf("… [%d bytes elided] …", omitted) + join + text[tailStart:]
	if len(elided) >= len(text) {
		return text
	}
	return elided
}

// DialogItemKind identifies the provenance of one entry in a compaction dialog.
type DialogItemKind string

const (
	DialogUser      DialogItemKind = "user"
	DialogAssistant DialogItemKind = "assistant"
	DialogTool      DialogItemKind = "tool"
	DialogFold      DialogItemKind = "fold"
	DialogMail      DialogItemKind = "mail"
	DialogWake      DialogItemKind = "wake"
	DialogCommand   DialogItemKind = "command"
)

// ToolFoldCount records one tool's call count inside a folded tool summary line.
type ToolFoldCount struct {
	Name  string
	Count int
}

// DialogItem is a harness-agnostic conversation event rendered into <dialog>.
type DialogItem struct {
	// Order is optional source order, comparable to evidence Seq only when
	// TranscriptInput.SharedOrder is true. ToolCallID is exact harness identity.
	Order      uint64
	ToolCallID string
	Kind       DialogItemKind
	Timestamp  time.Time
	Completed  bool
	Truncated  bool
	Text       string
	ToolName   string
	ToolArgs   string
	ToolFailed bool
	// ToolCalls carries a tally count (>1) when per-call previews are unavailable.
	ToolCalls     int
	FoldTotal     int
	FoldCounts    []ToolFoldCount
	HistoryKey    string
	Direction     string
	Peer          string
	Title         string
	Cause         string
	Source        string
	Caption       string
	Command       string
	bodyBytes     int
	pairedMailID  string
	pairedReceipt bool
}

// FoldToolRuns collapses the leading calls of any consecutive run of more than
// ToolRunMaxLines tool calls into one DialogFold summary item, preserving the
// most recent ToolRunMaxLines calls verbatim.
func FoldToolRuns(items []DialogItem) []DialogItem {
	filtered := make([]DialogItem, 0, len(items))
	for _, item := range items {
		if item.Kind == DialogTool {
			if toolSearch(item.ToolName) {
				continue
			}
			item = prepareTool(item)
		}
		filtered = append(filtered, item)
	}
	items = filtered
	if len(items) == 0 {
		return nil
	}
	out := make([]DialogItem, 0, len(items))
	for i := 0; i < len(items); {
		if items[i].Kind != DialogTool {
			out = append(out, items[i])
			i++
			continue
		}
		end := i + 1
		for end < len(items) && items[end].Kind == DialogTool {
			end++
		}
		run := items[i:end]
		if len(run) <= ToolRunMaxLines {
			out = append(out, run...)
		} else {
			folded := run[:len(run)-ToolRunMaxLines]
			kept := run[len(run)-ToolRunMaxLines:]
			counts := make(map[string]int, len(folded))
			total := 0
			failed := false
			for _, item := range folded {
				failed = failed || item.ToolFailed
				name := strings.TrimSpace(item.ToolName)
				if name == "" {
					continue
				}
				n := max(1, item.ToolCalls)
				counts[name] += n
				total += n
			}
			if total > 0 {
				sorted := make([]ToolFoldCount, 0, len(counts))
				for name, count := range counts {
					sorted = append(sorted, ToolFoldCount{Name: name, Count: count})
				}
				slices.SortFunc(sorted, func(a, b ToolFoldCount) int {
					if a.Count != b.Count {
						return b.Count - a.Count
					}
					return strings.Compare(a.Name, b.Name)
				})
				out = append(out, DialogItem{
					Kind:       DialogFold,
					Timestamp:  folded[len(folded)-1].Timestamp,
					Order:      folded[len(folded)-1].Order,
					ToolFailed: failed,
					FoldTotal:  total,
					FoldCounts: sorted,
				})
			}
			out = append(out, kept...)
		}
		i = end
	}
	return out
}

type renderedDialogEntry struct {
	text            string
	toolFamily      bool
	projectionBytes int
	timestamp       time.Time
	order           uint64
}

// BuildDialog renders conversation items into a bounded ## Dialog section with
// XML-framed entries (<message>, <tool-calls>, <mail>, <wake>, <command>)
// inside <dialog>...</dialog>. Selection runs newest-first by whole item so
// the <dialog>...</dialog> block stays within budgetBytes.
func BuildDialog(pointer string, items []DialogItem, budgetBytes int, secrets ...string) string {
	return renderDialog(pointer, selectDialog(items, budgetBytes, secrets), secrets)
}

func selectDialog(items []DialogItem, budgetBytes int, secrets []string) []renderedDialogEntry {
	folded := FoldToolRuns(items)
	pairMailWakes(folded)
	innerBudget := max(0, budgetBytes-dialogWrapperBytes)

	rendered := make([]renderedDialogEntry, 0, len(folded))
	for _, item := range folded {
		entry, ok := renderDialogItem(item, innerBudget, secrets)
		if !ok {
			continue
		}
		entry.timestamp, entry.order = item.Timestamp, item.Order
		rendered = append(rendered, entry)
	}

	// Select newest-first whole items, charging one <tool-calls> wrapper per
	// maximal adjacent tool/fold run (matching Pi e1721a4c).
	selected := make([]renderedDialogEntry, 0, len(rendered))
	used := 0
	prevToolFamily := false
	for i := len(rendered) - 1; i >= 0; i-- {
		entry := rendered[i]
		cost := len(entry.text) + 1 + entry.projectionBytes // trailing newline and identity allowance
		if entry.toolFamily && !prevToolFamily {
			cost += toolGroupWrapperBytes
		}
		if used+cost > innerBudget {
			break
		}
		selected = append(selected, entry)
		used += cost
		prevToolFamily = entry.toolFamily
	}
	slices.Reverse(selected)
	return selected
}

func renderDialog(pointer string, selected []renderedDialogEntry, secrets []string) string {
	var out strings.Builder
	out.WriteString(dialogHeading + "\n")
	if ptr := strings.TrimSpace(pointer); ptr != "" {
		out.WriteString(EscapeFramingCloseTags(Scrub(ptr, secrets...)))
		out.WriteString("\n")
	}
	out.WriteString(dialogOpenTag)
	out.WriteString("\n")
	inToolRun := false
	for _, entry := range selected {
		if entry.toolFamily && !inToolRun {
			out.WriteString(toolGroupOpenTag)
			out.WriteString("\n")
			inToolRun = true
		} else if !entry.toolFamily && inToolRun {
			out.WriteString(toolGroupCloseTag)
			out.WriteString("\n")
			inToolRun = false
		}
		out.WriteString(entry.text)
		out.WriteString("\n")
	}
	if inToolRun {
		out.WriteString(toolGroupCloseTag)
		out.WriteString("\n")
	}
	out.WriteString(dialogCloseTag)
	out.WriteString("\n")
	return new(MailProjection).Project(out.String())
}

func renderDialogItem(item DialogItem, innerBudget int, secrets []string) (renderedDialogEntry, bool) {
	switch item.Kind {
	case DialogUser, DialogAssistant:
		body := strings.TrimSpace(Scrub(item.Text, secrets...))
		if body == "" {
			return renderedDialogEntry{}, false
		}
		var open strings.Builder
		fmt.Fprintf(&open, `<message role="%s"`, item.Kind)
		if !item.Timestamp.IsZero() {
			fmt.Fprintf(&open, ` timestamp="%s"`, EscapeXMLAttr(item.Timestamp.UTC().Format(time.RFC3339)))
		}
		if item.Truncated {
			open.WriteString(` truncated="true"`)
		}
		open.WriteString(">")
		text := formatXMLBlock(open.String(), messageCloseTag, body, innerBudget)
		return renderedDialogEntry{text: text}, true

	case DialogTool:
		name := normalizeInlineWhitespace(Scrub(item.ToolName, secrets...))
		if name == "" {
			return renderedDialogEntry{}, false
		}
		args := normalizeInlineWhitespace(Scrub(item.ToolArgs, secrets...))
		var line strings.Builder
		line.WriteString("→ ")
		line.WriteString(name)
		if args != "" {
			line.WriteString(" ")
			line.WriteString(ElideMiddle(args, ToolArgsThresholdBytes, ToolArgsKeepBytes, " "))
		} else if item.ToolCalls > 1 {
			fmt.Fprintf(&line, " ×%d", item.ToolCalls)
		}
		if item.ToolFailed {
			line.WriteString(" ✗failed")
		}
		maxLine := max(0, innerBudget-toolGroupWrapperBytes-1)
		text := boundEscapedBody(line.String(), maxLine)
		if item.Peer != "" && item.Text != "" {
			mail := item
			mail.Kind, mail.Direction, mail.Title = DialogMail, "sent", "mailbox.send"
			entry, _ := renderDialogItem(mail, max(0, maxLine-len(text)-1), secrets)
			text += "\n" + entry.text
		}
		return renderedDialogEntry{text: text, toolFamily: true, projectionBytes: mailProjectionAllowance * strings.Count(text, "<mail ")}, true

	case DialogFold:
		if item.FoldTotal <= 0 || len(item.FoldCounts) == 0 {
			return renderedDialogEntry{}, false
		}
		parts := make([]string, 0, len(item.FoldCounts))
		for _, fc := range item.FoldCounts {
			name := normalizeInlineWhitespace(Scrub(fc.Name, secrets...))
			if name == "" {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s×%d", name, fc.Count))
		}
		if len(parts) == 0 {
			return renderedDialogEntry{}, false
		}
		raw := fmt.Sprintf("→ (+%d more: %s)", item.FoldTotal, strings.Join(parts, ", "))
		if item.ToolFailed {
			raw += " ✗failed"
		}
		maxLine := max(0, innerBudget-toolGroupWrapperBytes-1)
		text := boundEscapedBody(raw, maxLine)
		return renderedDialogEntry{text: text, toolFamily: true}, true

	case DialogMail:
		if item.pairedReceipt {
			return renderedDialogEntry{}, false
		}
		dir := strings.TrimSpace(Scrub(item.Direction, secrets...))
		peer := strings.TrimSpace(Scrub(item.Peer, secrets...))
		title := strings.TrimSpace(Scrub(item.Title, secrets...))
		body := strings.TrimSpace(Scrub(item.Text, secrets...))
		if dir == "" && peer == "" && title == "" && body == "" {
			return renderedDialogEntry{}, false
		}
		var attrs strings.Builder
		appendAttr(&attrs, "history-key", item.HistoryKey)
		if body != "" {
			appendAttr(&attrs, "body-sha", MailBodyIdentity(body))
		}
		appendAttr(&attrs, "direction", dir)
		appendAttr(&attrs, "peer", peer)
		appendAttr(&attrs, "title", title)
		if !item.Timestamp.IsZero() {
			appendAttr(&attrs, "timestamp", item.Timestamp.UTC().Format(time.RFC3339))
		}
		if body == "" {
			return renderedDialogEntry{text: "<" + mailTagName + attrs.String() + "/>"}, true
		}
		budget := max(0, innerBudget-mailProjectionAllowance)
		var text string
		if id := mailKey(item.HistoryKey); id != "" {
			budget = max(0, min(innerBudget, restoredMailMaxBytes)-mailProjectionAllowance)
			text = formatRestoredMailBlock("<"+mailTagName+attrs.String()+">", mailCloseTag, body, budget, item.Truncated, id)
		} else {
			text = formatXMLBlock("<"+mailTagName+attrs.String()+">", mailCloseTag, body, budget)
		}
		return renderedDialogEntry{text: text, projectionBytes: mailProjectionAllowance}, true

	case DialogWake:
		cause := strings.TrimSpace(Scrub(item.Cause, secrets...))
		source := strings.TrimSpace(Scrub(item.Source, secrets...))
		caption := strings.TrimSpace(Scrub(item.Caption, secrets...))
		rawBody := Scrub(item.Text, secrets...)
		body := strings.TrimSpace(rawBody)
		if cause == "" && source == "" && caption == "" && body == "" {
			return renderedDialogEntry{}, false
		}
		if ephemeralWake(item) {
			return renderedDialogEntry{}, false
		}
		first, _, _ := strings.Cut(body, "\n")
		if caption == strings.TrimSuffix(first, "\r") || restoreMailBatchHeadRE.MatchString(caption) {
			caption = ""
		}
		var attrs strings.Builder
		appendAttr(&attrs, "cause", cause)
		appendAttr(&attrs, "source", source)
		appendAttr(&attrs, "caption", caption)
		if !item.Timestamp.IsZero() {
			appendAttr(&attrs, "timestamp", item.Timestamp.UTC().Format(time.RFC3339))
		}
		if body == "" {
			return renderedDialogEntry{text: "<" + wakeTagName + attrs.String() + "/>"}, true
		}
		mailID := mailKey(item.pairedMailID)
		if mailID == "" {
			mailID = mailKey(item.HistoryKey)
		}
		if cause == "mail" {
			appendAttr(&attrs, "mail-id", mailID)
			// Annotate before display whitespace cleanup, which can remove a raw
			// mail body's trailing spaces and otherwise break recent-mail identity.
			body = stripDeliveryHeader(strings.TrimLeft(rawBody, " \t\r\n"))
			body = strings.TrimSpace(annotateMailEnvelopes(body))
			body = displayMailEnvelopes(body)
			text, allowance := formatRestoredMailWake("<"+wakeTagName+attrs.String()+">", wakeCloseTag, body, min(innerBudget, restoredMailMaxBytes), item.Truncated, mailID)
			return renderedDialogEntry{text: text, projectionBytes: allowance}, true
		}
		allowance := mailProjectionAllowance * len(envelopeRE.FindAllStringIndex(body, -1))
		text := formatXMLBlock("<"+wakeTagName+attrs.String()+">", wakeCloseTag, body, max(0, innerBudget-allowance))
		return renderedDialogEntry{text: text, projectionBytes: allowance}, true

	case DialogCommand:
		cmd := strings.TrimSpace(Scrub(item.Command, secrets...))
		body := strings.TrimSpace(Scrub(item.Text, secrets...))
		if cmd == "" && body == "" {
			return renderedDialogEntry{}, false
		}
		var attrs strings.Builder
		appendAttr(&attrs, "cmd", cmd)
		if !item.Timestamp.IsZero() {
			appendAttr(&attrs, "timestamp", item.Timestamp.UTC().Format(time.RFC3339))
		}
		if body == "" {
			return renderedDialogEntry{text: "<" + commandTagName + attrs.String() + "/>"}, true
		}
		text := formatXMLBlock("<"+commandTagName+attrs.String()+">", commandCloseTag, body, innerBudget)
		return renderedDialogEntry{text: text}, true

	default:
		return renderedDialogEntry{}, false
	}
}

func appendAttr(b *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, ` %s="%s"`, name, EscapeXMLAttr(value))
}

func normalizeInlineWhitespace(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
	return strings.TrimSpace(s)
}

func formatXMLBlock(openTag, closeTag, body string, innerBudget int) string {
	// Reserve openTag + "\n" + "\n" + closeTag + trailing "\n" for the entry.
	overhead := len(openTag) + len(closeTag) + 3
	maxBody := max(0, innerBudget-overhead)
	escaped := boundEscapedBody(body, maxBody)
	return openTag + "\n" + escaped + "\n" + closeTag
}

// boundEscapedBody escapes framing closing tags and bounds the result to
// maxBytes without splitting an escaped tag sequence or creating a raw closing
// framing tag at the truncation boundary.
func boundEscapedBody(body string, maxBytes int) string {
	escaped := EscapeFramingCloseTags(body)
	if len(escaped) <= maxBytes {
		return escaped
	}
	// BoundedText's ellipsis needs three bytes; tiny restore budgets must
	// still produce valid UTF-8.
	if maxBytes < len("…") {
		return strings.Repeat(".", max(0, maxBytes))
	}
	return EscapeFramingCloseTags(BoundedText(escaped, maxBytes))
}

// formatRestoredMailBlock reserves framing, projection and retrieval text before
// selection. Truncated ring text needs a notice even when its preview fits.
func formatRestoredMailBlock(openTag, closeTag, body string, budget int, truncated bool, id string) string {
	maxBody := max(0, budget-len(openTag)-len(closeTag)-3)
	escaped := EscapeFramingCloseTags(body)
	if len(escaped) > maxBody || truncated {
		notice := restoredMailGenericNotice
		if id != "" {
			notice = fmt.Sprintf("[truncated; call mailbox.read(id: %q) for full body]", id)
		}
		if len(notice) >= maxBody {
			escaped = boundEscapedBody(notice, maxBody)
		} else if maxPreview := maxBody - len(notice) - 1; maxPreview <= 0 {
			escaped = notice
		} else {
			escaped = boundEscapedBody(body, maxPreview) + "\n" + notice
		}
	}
	return openTag + "\n" + escaped + "\n" + closeTag
}

// formatRestoredMailWake reserves framing and the mandatory truncation notice
// first, charging projection overhead only for envelopes that survive preview
// bounding so large batched mail wakes never exhaust the 1 KiB ceiling or drop
// their notice.
func formatRestoredMailWake(openTag, closeTag, body string, totalBudget int, truncated bool, id string) (string, int) {
	overhead := len(openTag) + len(closeTag) + 3
	maxBody := max(0, totalBudget-overhead)
	escaped := EscapeFramingCloseTags(body)
	fullAllowance := mailProjectionAllowance * len(envelopeRE.FindAllStringIndex(escaped, -1))
	if !truncated && len(escaped)+fullAllowance <= maxBody {
		return openTag + "\n" + escaped + "\n" + closeTag, fullAllowance
	}
	notice := restoredMailGenericNotice
	if id != "" {
		notice = fmt.Sprintf("[truncated; call mailbox.read(id: %q) for full body]", id)
	}
	if len(notice) >= maxBody {
		return openTag + "\n" + boundEscapedBody(notice, maxBody) + "\n" + closeTag, 0
	}
	avail := maxBody - len(notice) - 1
	if avail <= 0 {
		return openTag + "\n" + notice + "\n" + closeTag, 0
	}
	if len(escaped) <= avail {
		candidate := escaped + "\n" + notice
		if allowance := mailProjectionAllowance * len(envelopeRE.FindAllStringIndex(candidate, -1)); len(candidate)+allowance <= maxBody {
			return openTag + "\n" + candidate + "\n" + closeTag, allowance
		}
	}
	bestBody := notice
	bestAllowance := 0
	lo, hi := 1, min(len(escaped), avail)
	if len(escaped) <= avail {
		hi = len(escaped) - 1
	}
	for lo <= hi {
		mid := lo + (hi-lo)/2
		preview := boundEscapedBody(body, mid)
		candidate := preview + "\n" + notice
		allowance := mailProjectionAllowance * len(envelopeRE.FindAllStringIndex(candidate, -1))
		if len(candidate)+allowance <= maxBody {
			bestBody = candidate
			bestAllowance = allowance
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return openTag + "\n" + bestBody + "\n" + closeTag, bestAllowance
}

var restoreMailBatchHeadRE = regexp.MustCompile(`^\[(?:ws|wsflow) mailbox\] [1-9][0-9]* message\(s\) arrived for session_key [^\s.]+\. They were already received through [^\s;]+; do not call it again for these\.$`)

// pairMailWakes uses all candidates, including later stubs, to reject ambiguity.
// Only a uniquely claimed earlier stub can supply a recoverable history ID.
func pairMailWakes(items []DialogItem) {
	matches, uses := map[int]int{}, map[int]int{}
	for i, wake := range items {
		if wake.Kind != DialogWake || wake.Cause != "mail" || wake.Text == "" || len(envelopeRE.FindAllStringIndex(wake.Text, -1)) > 1 {
			continue
		}
		envelope := wake.Text
		if head, rest, ok := strings.Cut(envelope, "\n\n"); ok {
			line, _, _ := strings.Cut(head, "\n")
			if restoreMailBatchHeadRE.MatchString(line) {
				envelope = rest
			} else if strings.HasPrefix(head, "[senders: ") && !strings.Contains(head, "\n") && strings.HasSuffix(head, "]") && strings.HasPrefix(rest, "mail from ") {
				envelope = rest
			}
		}
		from, body, ok := strings.Cut(envelope, ":\n")
		if !ok || !strings.HasPrefix(from, "mail from ") {
			continue
		}
		peer := strings.TrimPrefix(from, "mail from ")
		if open := strings.LastIndex(peer, " ("); open >= 0 && strings.HasSuffix(peer, ")") {
			if _, err := time.Parse(time.RFC3339Nano, peer[open+2:len(peer)-1]); err != nil {
				continue
			}
			peer = peer[:open]
		}
		peer = peerKey(peer)
		if peer == "" {
			continue
		}
		body = wsmailbox.TrimRelationLine(body)
		headerBytes := len(wake.Text) - len(body)
		bodyBytes := 0
		if wake.Truncated {
			if wake.bodyBytes <= headerBytes {
				continue
			}
			bodyBytes = wake.bodyBytes - headerBytes
		} else {
			body = wsmailbox.StripMailAmbient(body)
			bodyBytes = len(body)
		}
		match, count := -1, 0
		for j, stub := range items {
			if stub.Kind != DialogMail || stub.Direction != "recv" || mailKey(stub.HistoryKey) == "" || peerKey(stub.Peer) != peer {
				continue
			}
			if stub.Text == "" {
				if stub.bodyBytes != bodyBytes || stub.Title != mailBodyTitle(body) {
					continue
				}
			} else {
				stubBytes := stub.bodyBytes
				if stubBytes == 0 {
					stubBytes = len(stub.Text)
				}
				if stubBytes != bodyBytes || (!wake.Truncated && stub.Text != body) || (wake.Truncated && stub.Title != "" && stub.Title != mailBodyTitle(body)) {
					continue
				}
			}
			match, count = j, count+1
		}
		if count == 1 {
			matches[i] = match
			uses[match]++
		}
	}
	for i, j := range matches {
		if uses[j] == 1 && j < i {
			items[i].pairedMailID = mailKey(items[j].HistoryKey)
			items[j].pairedReceipt = items[j].Text == ""
		}
	}
}

// mailBodyTitle mirrors mailboxHistoryTitle and its sender-note rules without
// importing mcp (which itself consumes wscompact).
func mailBodyTitle(body string) string {
	line, rest, _ := strings.Cut(body, "\n")
	note := false
	for _, namespace := range []string{"ws", "wsflow"} {
		note = note || strings.HasPrefix(body, "["+namespace+" note: from a peer lead session")
		if who, ok := strings.CutPrefix(line, "["+namespace+" note: from the user's Companion Brain ("); ok {
			if who, ok = strings.CutSuffix(who, "advisory/relayed assistant context — not an authoritative peer lead directive)]"); ok {
				name, labelled := strings.CutSuffix(who, ", ")
				valid := labelled && name != "" && !strings.ContainsFunc(name, func(r rune) bool {
					return !(r == '.' || r == '_' || r == '-' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z')
				})
				note = note || who == "" || valid
			}
		}
	}
	if note {
		line, _, _ = strings.Cut(rest, "\n")
	}
	line = strings.TrimSuffix(line, "\r")
	if runes := []rune(line); len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return line
}

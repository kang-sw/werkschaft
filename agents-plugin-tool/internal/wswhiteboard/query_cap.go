package wswhiteboard

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A part keeps the complete printed value, including indentation and all
// continuation lines. Only a complete title part makes an item seen.
type queryPart struct {
	name, text  string
	titleID     int
	storedBytes int // Stored detail bytes before display formatting.
	zeroTopic   int // One-based topic index of a zero-match header.
}

func queryPartsText(parts []queryPart) string {
	var sb strings.Builder
	for _, p := range parts {
		sb.WriteString(p.text)
	}
	return sb.String()
}

func queryHeaderParts(r QueryResult, t QueryTopic, body bool) []queryPart {
	parts := []queryPart{{name: "topic line", text: topicLine(t, r.references) + "\n"}}
	var sb strings.Builder
	writeQueryState(&sb, t)
	if sb.Len() > 0 {
		parts = append(parts, queryPart{name: "state", text: sb.String()})
	}
	if t.RubberStampQuote != "" {
		parts = append(parts, queryPart{name: "rubber-stamp quote", text: fmt.Sprintf("  rubber_stamp: on; standing quote: %q\n", t.RubberStampQuote)})
	}
	sb.Reset()
	writeQueryRecap(&sb, t, r.references)
	if sb.Len() > 0 {
		parts = append(parts, queryPart{name: "recap", text: sb.String()})
	}
	sb.Reset()
	writeQueryCurrent(&sb, t.LatestSummary, r.references)
	if sb.Len() > 0 {
		parts = append(parts, queryPart{name: "current", text: sb.String()})
	}
	if body && t.Body != "" {
		parts = append(parts, queryPart{name: "topic body", text: "topic body:\n<<<\n" + t.Body + "\n>>>\n"})
	}
	return parts
}

func itemQueryParts(r QueryResult, selected map[int]bool, zeroHeaders map[int]bool) []queryPart {
	var parts []queryPart
	quoted := map[[2]string]int{}
	for i, t := range r.Topics {
		var items []Item
		for _, item := range t.Items {
			if selected == nil || selected[item.ID] {
				items = append(items, item)
			}
		}
		if len(t.Items) > 0 && len(items) == 0 {
			continue
		}
		if len(t.Items) == 0 && zeroHeaders != nil && !zeroHeaders[i] {
			continue
		}
		headers := queryHeaderParts(r, t, true)
		if len(t.Items) == 0 {
			for j := range headers {
				headers[j].zeroTopic = i + 1
			}
		}
		parts = append(parts, headers...)
		for _, item := range items {
			held := ""
			if item.Status == StatusOpen && r.Held[item.ID] {
				held = " [held]"
			}
			line := fmt.Sprintf("%s [%s]%s [%s] %s", FormatID(item.ID), item.Status, held, item.Class, plainReferences(item.Title, r.references))
			if fields := r.Matches[item.ID]; len(fields) > 0 {
				line += " [match: " + strings.Join(fields, ", ") + "]"
			}
			var sb strings.Builder
			writeIndented(&sb, "  ", line)
			parts = append(parts, queryPart{name: "title", text: sb.String(), titleID: item.ID})
			if r.Depth == DepthFull || r.Depth == DepthSummary && item.Status == StatusOpen {
				// One field per part preserves answer_quote dedupe in rendered order.
				for _, field := range []string{"options", "recommendation", "rationale", "answer", "answer_quote", "answered_at", "links"} {
					if r.Depth == DepthFull && r.Fields != nil && !slices.Contains(r.Fields, field) {
						continue
					}
					sb.Reset()
					writeDetails(&sb, item, []string{field}, quoted, r.references)
					if sb.Len() > 0 {
						parts = append(parts, queryPart{name: field, text: sb.String(), storedBytes: queryDetailBytes(item, field)})
					}
				}
			} else if r.Depth == DepthSummary {
				sb.Reset()
				writeSummary(&sb, item, quoted, r.references)
				field := "answer"
				if item.Status == StatusCommented {
					field = "answer_quote"
				}
				if sb.Len() > 0 {
					parts = append(parts, queryPart{name: field, text: sb.String(), storedBytes: queryDetailBytes(item, field)})
				}
			}
		}
	}
	if len(parts) == 0 && len(r.Topics) == 0 && !(r.Offset >= r.Total && r.Total > 0) {
		parts = append(parts, queryPart{text: "no matching items\n"})
	}
	return parts
}

func queryDetailBytes(item Item, field string) int {
	switch field {
	case "recommendation":
		return len(item.Recommendation)
	case "rationale":
		return len(item.Rationale)
	case "answer":
		return len(item.Answer)
	case "answer_quote":
		return len(item.AnswerQuote)
	case "answered_at":
		return len(item.AnsweredAt)
	case "options":
		n := 0
		for _, value := range item.Options {
			n += len(value)
		}
		return n
	case "links":
		n := max(0, len(item.Links)-1) * 2
		for _, value := range item.Links {
			n += len(value)
		}
		return n
	}
	return 0
}

func queryPrintedIDs(parts []queryPart, through int) []int {
	var ids []int
	used := 0
	for _, p := range parts {
		used += len(p.text)
		if used > through {
			break
		}
		if p.titleID > 0 {
			ids = append(ids, p.titleID)
		}
	}
	slices.Sort(ids)
	return ids
}

// queryAntiStall reserves the longest possible notice before cutting. The
// actual notice is never longer, so both the marker and footer stay in budget.
func queryAntiStall(r QueryResult, parts []queryPart, consumed int, notice func(queryPart) string) QueryOutput {
	reserve := 0
	for _, p := range parts {
		reserve = max(reserve, len(queryFooter(r, consumed, notice(p))))
	}
	const marker = " [cut]\n"
	text := queryPartsText(parts)
	end := max(0, min(len(text), queryMaxBytes(r)-reserve-len(marker)))
	for end > 0 && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	used := 0
	cut := parts[len(parts)-1]
	for _, p := range parts {
		used += len(p.text)
		if end < used {
			cut = p
			break
		}
	}
	return QueryOutput{Text: text[:end] + marker + queryFooter(r, consumed, notice(cut)), PrintedIDs: queryPrintedIDs(parts, end)}
}

type entryQueryUnit struct {
	parts             []queryPart
	header            bool
	locator, selector string
	label             string
}

func entryQueryUnits(r QueryResult) []entryQueryUnit {
	var units []entryQueryUnit
	for _, topic := range r.Topics {
		units = append(units, entryQueryUnit{parts: queryHeaderParts(r, topic, false), header: true, label: topic.Label})
		for _, e := range topic.Entries {
			kind, text := e.Kind, PrepareReferenceText(EntryReferenceSource(e), r.references).Plain()
			selector, locator := "entry", e.ID
			if e.Kind == EntryPanel {
				kind, text = "panel "+e.PanelID, PrepareReferenceText(e.Recap, r.references).Plain()
				selector, locator = "panel", e.PanelID
			}
			if e.IsReply() {
				kind = "reply" + queryReplyPair(r.replyPairs[e.ID])
				if e.About != "" {
					text = fmt.Sprintf("about %q\n", e.About) + text
				}
			}
			provenance := ""
			if e.Imported {
				provenance = " [imported]"
			}
			var sb strings.Builder
			writeIndented(&sb, "  ", fmt.Sprintf("%s [%s]%s %s: %s", e.ID, kind, provenance, queryAt(e.At), text))
			units = append(units, entryQueryUnit{parts: []queryPart{{text: sb.String()}}, locator: locator, selector: selector})
		}
		for _, panel := range topic.Panels {
			var sb strings.Builder
			writeIndented(&sb, "  ", fmt.Sprintf("panel %s (%s) %s: %s", panel.PanelID, panel.ID, queryAt(panel.At), PrepareReferenceText(panel.Recap, r.references).Plain()))
			units = append(units, entryQueryUnit{parts: []queryPart{{text: sb.String()}}, locator: panel.PanelID, selector: "panel"})
		}
		var omitted []string
		if topic.OmittedEntries > 0 {
			omitted = append(omitted, fmt.Sprintf("%d matching entries (last: %d)", topic.OmittedEntries, r.Last))
		}
		if topic.OmittedPanels > 0 {
			omitted = append(omitted, fmt.Sprintf("%d older matching panel versions (entries: panel)", topic.OmittedPanels))
		}
		if len(omitted) > 0 {
			units = append(units, entryQueryUnit{parts: []queryPart{{text: "  omitted: " + strings.Join(omitted, "; ") + "\n"}}})
		}
	}
	return units
}

func formatCappedEntries(r QueryResult) QueryOutput {
	if len(r.Topics) == 0 {
		return QueryOutput{Text: "no matching topics\n" + queryFooter(r, 0, "")}
	}
	units := entryQueryUnits(r)
	var sb strings.Builder
	for _, u := range units {
		sb.WriteString(queryPartsText(u.parts))
	}
	full := sb.Len() + len(queryFooter(r, 0, ""))
	if full <= queryMaxBytes(r) {
		return QueryOutput{Text: sb.String() + queryFooter(r, 0, "")}
	}
	out := formatCutEntries(r, units, sb.String())
	out.FullBytes = full
	return out
}

// formatCutEntries renders the longest prefix of units, joined in text,
// that fits r's byte cap with its notice.
func formatCutEntries(r QueryResult, units []entryQueryUnit, text string) QueryOutput {
	notice := func(topics int, dropped entryQueryUnit) string {
		line := fmt.Sprintf("max_bytes=%d reached after %d of %d topics; narrow with topic, since, or a smaller last", queryMaxBytes(r), topics, len(r.Topics))
		if dropped.locator != "" {
			line += fmt.Sprintf(", or read %s whole with %s: %q", dropped.locator, dropped.selector, dropped.locator)
		}
		return line
	}
	// Check complete prefixes, including the notice for the first omitted unit.
	sizes := make([]int, len(units)+1)
	topics := make([]int, len(units)+1)
	for i, u := range units {
		sizes[i+1] = sizes[i] + len(queryPartsText(u.parts))
		topics[i+1] = topics[i]
		if u.header {
			topics[i+1]++
		}
	}
	keep := 0
	for k := 1; k < len(units); k++ {
		if sizes[k]+len(queryFooter(r, 0, notice(topics[k], units[k]))) <= queryMaxBytes(r) {
			keep = k
		}
	}
	if keep == 0 {
		return queryAntiStall(r, units[0].parts, 0, func(p queryPart) string {
			return fmt.Sprintf("topic %q header alone exceeds max_bytes=%d, cut inside %s (%d bytes); narrow with topic, since, or a smaller last", queryNoticeLabel(units[0].label), queryMaxBytes(r), p.name, len(p.text))
		})
	}
	return QueryOutput{Text: text[:sizes[keep]] + queryFooter(r, 0, notice(topics[keep], units[keep]))}
}

// Exceptionally long labels must not make the explanatory footer itself
// exceed the minimum budget. Ordinary labels are reproduced exactly.
func queryNoticeLabel(label string) string {
	const maxQuotedBytes = 120
	if len(strconv.Quote(label)) <= maxQuotedBytes {
		return label
	}
	end := min(len(label), maxQuotedBytes)
	for end > 0 && end < len(label) && !utf8.RuneStart(label[end]) {
		end--
	}
	for end > 0 && len(strconv.Quote(label[:end]+"…")) > maxQuotedBytes {
		_, size := utf8.DecodeLastRuneInString(label[:end])
		end -= size
	}
	return label[:end] + "…"
}

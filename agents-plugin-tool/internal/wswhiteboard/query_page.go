package wswhiteboard

import (
	"fmt"
	"slices"
	"strings"
)

// Item pagination and the output byte cap of whiteboard.query.
//
// offset/limit slice the globally ID-ascending list of matching items; the
// slice renders under the usual grouping (topics in first-item order, items in
// ID order). max_bytes bounds every non-direct output, footer lines included;
// direct panel/entry fetches stay verbatim and uncapped.
const (
	DefaultQueryLimit    = 20
	MaxQueryLimit        = 100
	DefaultQueryMaxBytes = 16384
	MinQueryMaxBytes     = 1024
	MaxQueryMaxBytes     = 65536
)

// QueryOptions adjusts how a query payload is admitted.
type QueryOptions struct {
	// MaxBytesCeiling, when positive, replaces MaxQueryMaxBytes: an omitted
	// max_bytes selects the ceiling and an explicit one above it clamps to
	// it (MinQueryMaxBytes still applies). Zero keeps the default caps.
	MaxBytesCeiling int
	// Snoozes holds the topic exceptions in force, by topic key
	// (BoardDB.ActiveSnoozes), for the topics the query lists.
	Snoozes map[string]string
	// RubberStamps holds the standing quotes in force, by topic key
	// (BoardDB.RubberStampQuotes), for the open topics the query lists.
	RubberStamps map[string]string
}

// QueryOutput is a formatted query result. Text never exceeds the result's
// byte cap unless it is a direct panel/entry fetch. PrintedIDs lists, in ID
// order, the items whose whole title line Text carries; an item the cap cut
// before its title line ended is not among them. FullBytes is the size of
// the uncapped rendering when the byte cap cut Text, and 0 when Text is
// complete.
type QueryOutput struct {
	Text       string
	PrintedIDs []int
	FullBytes  int
}

// FormatQueryOutput formats r under its byte cap and reports the items it
// printed.
func FormatQueryOutput(r QueryResult) QueryOutput {
	if r.Direct != nil {
		return QueryOutput{Text: formatEntryQuery(r)}
	}
	if r.Mode != "" {
		return formatCappedEntries(r)
	}
	budget := queryMaxBytes(r)
	page := queryPageIDs(r)
	allParts := itemQueryParts(r, nil, nil)
	allText := queryPartsText(allParts) + queryFooter(r, len(page), "")
	if len(allText) <= budget {
		return QueryOutput{Text: allText, PrintedIDs: queryPrintedIDs(allParts, len(allText))}
	}
	out := formatCappedItems(r, budget, page, allParts)
	out.FullBytes = len(allText)
	return out
}

// formatCappedItems renders an item query whose full text exceeds budget.
func formatCappedItems(r QueryResult, budget int, page []int, allParts []queryPart) QueryOutput {
	render := func(selected map[int]bool, zeros map[int]bool, consumed int, notice string) (QueryOutput, bool) {
		parts := itemQueryParts(r, selected, zeros)
		text := queryPartsText(parts)
		text += queryFooter(r, consumed, notice)
		return QueryOutput{Text: text, PrintedIDs: queryPrintedIDs(parts, len(text))}, len(text) <= budget
	}
	if len(page) == 0 {
		return formatCappedHeaders(r)
	}
	zeros := map[int]bool{}
	zeroCount := 0
	for _, t := range r.Topics {
		if len(t.Items) == 0 {
			zeroCount++
		}
	}
	zeroNotice := func(cut int) string {
		if cut == 0 {
			return ""
		}
		return plural(cut, "topic") + ` without matching items cut, listed by depth: "topics"`
	}
	// Keep every page item before spending spare bytes on zero-match headers.
	headerBytes := make([]int, len(r.Topics))
	fixedBytes := 0
	for _, p := range allParts {
		if p.zeroTopic > 0 {
			headerBytes[p.zeroTopic-1] += len(p.text)
		} else {
			fixedBytes += len(p.text)
		}
	}
	if fixedBytes+len(queryFooter(r, len(page), zeroNotice(zeroCount))) <= budget {
		for i, t := range r.Topics {
			if len(t.Items) > 0 {
				continue
			}
			if fixedBytes+headerBytes[i]+len(queryFooter(r, len(page), zeroNotice(zeroCount-1))) <= budget {
				zeros[i] = true
				fixedBytes += headerBytes[i]
				zeroCount--
			}
		}
		kept := make([]queryPart, 0, len(allParts))
		for _, p := range allParts {
			if p.zeroTopic == 0 || zeros[p.zeroTopic-1] {
				kept = append(kept, p)
			}
		}
		text := queryPartsText(kept) + queryFooter(r, len(page), zeroNotice(zeroCount))
		return QueryOutput{Text: text, PrintedIDs: queryPrintedIDs(kept, len(text))}
	}

	prefix := func(k int) map[int]bool {
		selected := make(map[int]bool, k)
		for _, id := range page[:k] {
			selected[id] = true
		}
		return selected
	}
	notice := func(k int) string {
		return joinQueryNotices(zeroNotice(zeroCount), fmt.Sprintf("max_bytes=%d reached after %d of %d page items; continue with next: offset=%d, or narrow with ids, fields, or a smaller limit", budget, k, len(page), r.Offset+k))
	}
	// The global ID prefix is re-rendered as topic groups each time, including
	// fresh quote dedupe: grouped order need not be global item order.
	lo, hi := 0, len(page)-1
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if _, ok := render(prefix(mid), zeros, mid, notice(mid)); ok {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo > 0 {
		out, _ := render(prefix(lo), zeros, lo, notice(lo))
		return out
	}
	parts := itemQueryParts(r, prefix(1), zeros)
	return queryAntiStall(r, parts, 1, func(p queryPart) string {
		hint := fmt.Sprintf("; re-query ids: [%d]", page[0])
		partBytes := len(p.text)
		if slices.Contains(detailFieldValues, p.name) {
			partBytes = p.storedBytes
			hint += fmt.Sprintf(" with fields: [%q] and a larger max_bytes (up to %d)", p.name, queryMaxBytesLimit(r))
		} else {
			hint += fmt.Sprintf(" with a larger max_bytes (up to %d)", queryMaxBytesLimit(r))
		}
		return joinQueryNotices(zeroNotice(zeroCount), fmt.Sprintf("%s alone exceeds max_bytes=%d, cut inside %s (%d bytes)", FormatID(page[0]), budget, p.name, partBytes)+hint)
	})
}

func formatCappedHeaders(r QueryResult) QueryOutput {
	budget := queryMaxBytes(r)
	notice := func(cut int) string {
		if cut == 0 {
			return ""
		}
		if r.Depth == DepthTopics {
			return plural(cut, "topic") + " cut; narrow with topic"
		}
		return plural(cut, "topic") + ` cut, listed by depth: "topics"`
	}
	var kept []queryPart
	count := 0
	keptBytes := 0
	for _, t := range r.Topics {
		parts := queryHeaderParts(r, t, true)
		partBytes := 0
		for _, p := range parts {
			partBytes += len(p.text)
		}
		if keptBytes+partBytes+len(queryFooter(r, 0, notice(len(r.Topics)-count-1))) <= budget {
			kept = append(kept, parts...)
			keptBytes += partBytes
			count++
		}
	}
	if count > 0 {
		return QueryOutput{Text: queryPartsText(kept) + queryFooter(r, 0, notice(len(r.Topics)-count))}
	}
	return queryAntiStall(r, queryHeaderParts(r, r.Topics[0], true), 0, func(p queryPart) string {
		return joinQueryNotices(notice(len(r.Topics)), fmt.Sprintf("topic %q header alone exceeds max_bytes=%d, cut inside %s (%d bytes)", queryNoticeLabel(r.Topics[0].Label), budget, p.name, len(p.text)))
	})
}

func joinQueryNotices(parts ...string) string {
	var nonempty []string
	for _, p := range parts {
		if p != "" {
			nonempty = append(nonempty, p)
		}
	}
	return strings.Join(nonempty, "; ")
}

func queryFooter(r QueryResult, consumed int, notice string) string {
	var sb strings.Builder
	if r.Mode == "" && r.Limit > 0 && (r.Offset > 0 || consumed < r.Total) {
		if consumed > 0 {
			next := r.Offset + consumed
			fmt.Fprintf(&sb, "showing %d-%d of %d", r.Offset+1, next, r.Total)
			if next < r.Total {
				fmt.Fprintf(&sb, "; next: offset=%d", next)
			}
			sb.WriteByte('\n')
		} else if r.Offset >= r.Total && r.Total > 0 {
			fmt.Fprintf(&sb, "showing none of %d: offset %d is past the last matching item\n", r.Total, r.Offset)
		}
	}
	if line := omittedLine(r); line != "" {
		sb.WriteString(line + "\n")
	}
	if notice != "" {
		sb.WriteString("truncated: " + notice + "\n")
	}
	return sb.String()
}

func queryPageIDs(r QueryResult) []int {
	var ids []int
	for _, t := range r.Topics {
		for _, item := range t.Items {
			ids = append(ids, item.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func applyQueryPage(r *QueryResult) {
	if r.Depth == DepthTopics {
		r.Limit = 0
		return
	}
	ids := queryPageIDs(*r)
	r.Total = len(ids)
	start := min(r.Offset, len(ids))
	// Subtract first so an offset near MaxInt cannot overflow.
	end := start + min(r.Limit, len(ids)-start)
	selected := make(map[int]bool, end-start)
	for _, id := range ids[start:end] {
		selected[id] = true
	}
	var topics []QueryTopic
	for _, t := range r.Topics {
		empty := len(t.Items) == 0
		var items []Item
		for _, item := range t.Items {
			if selected[item.ID] {
				items = append(items, item)
			}
		}
		t.Items = items
		if len(items) > 0 || empty && r.Offset == 0 {
			topics = append(topics, t)
		}
	}
	r.Topics = topics
}

// parseQueryMaxBytes returns the effective byte cap and whether the caller
// gave max_bytes. A positive ceiling (QueryOptions.MaxBytesCeiling) is both
// the omitted default and the clamp for larger explicit values.
func parseQueryMaxBytes(p *problems, obj map[string]any, ceiling int) (int, bool) {
	n := DefaultQueryMaxBytes
	if ceiling > 0 {
		n = ceiling
	}
	raw, present := obj["max_bytes"]
	if !present {
		return n, false
	}
	if value, ok := intValue(p, "payload.max_bytes", raw); ok {
		switch {
		case ceiling > 0 && value < MinQueryMaxBytes:
			p.Add("payload.max_bytes: must be at least %d; got %d", MinQueryMaxBytes, value)
		case ceiling > 0:
			n = min(value, ceiling)
		case value < MinQueryMaxBytes || value > MaxQueryMaxBytes:
			p.Add("payload.max_bytes: must be between %d and %d; got %d", MinQueryMaxBytes, MaxQueryMaxBytes, value)
		default:
			n = value
		}
	}
	return n, true
}

func parseQueryPage(p *problems, obj map[string]any, depth string, ceiling int) (offset, limit, maxBytes int, explicitMaxBytes bool) {
	limit = DefaultQueryLimit
	maxBytes, explicitMaxBytes = parseQueryMaxBytes(p, obj, ceiling)
	for _, field := range []string{"offset", "limit"} {
		if raw, present := obj[field]; present {
			if n, ok := intValue(p, "payload."+field, raw); ok {
				if field == "offset" {
					if n < 0 {
						p.Add("payload.offset: must not be negative; got %d", n)
					} else {
						offset = n
					}
				} else if n < 1 || n > MaxQueryLimit {
					p.Add("payload.limit: must be between 1 and %d; got %d", MaxQueryLimit, n)
				} else {
					limit = n
				}
			}
			if depth == DepthTopics {
				p.Add("payload.%s: cannot be combined with depth: %q (it lists no items)", field, DepthTopics)
			}
		}
	}
	if depth == DepthTopics {
		limit = 0
	}
	return
}

// queryMaxBytes is r's effective byte cap.
func queryMaxBytes(r QueryResult) int {
	if r.MaxBytes <= 0 {
		return DefaultQueryMaxBytes
	}
	return r.MaxBytes
}

// queryMaxBytesLimit is the largest max_bytes r's caller may request.
func queryMaxBytesLimit(r QueryResult) int {
	if r.maxBytesCeiling > 0 {
		return r.maxBytesCeiling
	}
	return MaxQueryMaxBytes
}

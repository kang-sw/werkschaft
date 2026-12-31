package wswhiteboard

import "encoding/json"

// Separate keys keep these bounded shells out of the live cold-open summary
// query. Like $range rows, they are disposable and generation-stamped.
const tailShellPrefix = "$tail:"

func (b *BoardDB) tailShellsLocked(name string, summary *topicDisplaySummary) ([]timelineShell, error) {
	if summary.TailRows != nil {
		return summary.TailRows, nil
	}
	var raw []byte
	b.observe("tail-shells-read")
	if err := b.db.QueryRow("SELECT payload FROM display_summary WHERE topic_dir=?", tailShellPrefix+b.topicDirs[name]).Scan(&raw); err != nil {
		return nil, err
	}
	var shells []timelineShell
	if err := json.Unmarshal(raw, &shells); err != nil {
		return nil, err
	}
	if shells == nil {
		shells = []timelineShell{}
	}
	summary.TailRows = shells
	b.observeRows("tail-shells-read", len(shells))
	return shells, nil
}

// timelineShell is Type 4 derived boundary data. Keep the last renderable
// window and sparse pair partners with their immediate neighbors. Ordinals let
// retargeting split a coarse old gap exactly without reading omitted entries.
// Only partners of rows in the last window can change with a <=200 raw cap.
type timelineShell struct {
	ID, At   string
	Seq      int
	Position int
}

func timelineShells(entries []Entry) []timelineShell {
	replies, embeds := collectReplyPairFacts(TopicDoc{Entries: entries})
	hidden := pairedReplies(streamFacts{Replies: replies, Embeds: embeds})
	var all []timelineShell
	index := map[string]int{}
	rawIndex := map[string]int{}
	for i, e := range entries {
		rawIndex[e.ID] = i
		if renderableEntry(e) && !hidden[e.ID] {
			index[e.ID] = len(all)
			all = append(all, timelineShell{ID: e.ID, At: e.At, Seq: e.Seq, Position: len(all) + 1})
		}
	}
	start := max(0, len(all)-RangeLimitMax-1)
	keep := map[int]bool{}
	for i := start; i < len(all); i++ {
		keep[i] = true
	}
	for panel, reply := range embeds {
		p, pok := index[panel]
		if !pok {
			continue
		}
		if p < start && rawIndex[reply] < max(0, len(entries)-RangeLimitMax-1) {
			continue
		}
		for i := max(0, p-1); i <= min(len(all)-1, p+1); i++ {
			keep[i] = true
		}
	}
	var out []timelineShell
	for i, shell := range all {
		if keep[i] {
			out = append(out, shell)
		}
	}
	return out
}

func retargetTimeline(f timelineFacts, shells []timelineShell, entries []Entry, tail int, stream streamFacts) timelineFacts {
	cutoff := 0
	if len(entries) >= tail {
		cutoff = folderNumber(entries[len(entries)-tail].ID, "e")
	}
	anchors := map[string]bool{}
	if stream.LatestMessageEntry != "" {
		anchors[stream.LatestMessageEntry] = true
	}
	if stream.LatestAgent != nil {
		anchors[stream.LatestAgent.ID] = true
	}
	if len(shells) > 0 {
		last := shells[len(shells)-1]
		anchors[last.ID] = true
		for _, e := range entries {
			if !(last.Seq > 0 && e.Seq == last.Seq || e.ID == last.ID) {
				continue
			}
			panel := stream.Panels[e.PanelID]
			if folderNumber(e.ID, "e") >= cutoff || e.Kind == EntryPanel && panel.Name != "" && panel.Latest.ID == e.ID {
				anchors[e.ID] = true
			}
		}
	}
	extendPairSelection(anchors, stream)
	var spans []timelineSpan
	appendSpan := func(span timelineSpan) {
		if span.Count == 0 {
			return
		}
		span.After, span.Before = 0, 0
		if len(spans) > 0 && spans[len(spans)-1].Gap == span.Gap {
			p := &spans[len(spans)-1]
			p.Count += span.Count
			p.Last = span.Last
			p.ToAt = span.ToAt
			if p.First == 0 {
				p.First = span.First
			}
		} else {
			spans = append(spans, span)
		}
	}
	// Spans can start with eventless settled items, which have no entry
	// ordinal. Account for that undated prefix before splitting stored rows.
	offset := 0
	for _, span := range f.Spans {
		offset -= span.Count
	}
	if len(shells) > 0 {
		offset += shells[len(shells)-1].Position
	}
	shellAt := 0
	for _, span := range f.Spans {
		start, end := offset+1, offset+span.Count
		offset = end
		for shellAt < len(shells) && shells[shellAt].Position < start {
			shellAt++
		}
		firstShell := shellAt
		for shellAt < len(shells) && shells[shellAt].Position <= end {
			shellAt++
		}
		known := shells[firstShell:shellAt]
		if len(known) == 0 {
			appendSpan(span)
			continue
		}
		at := start
		first, from := span.First, span.FromAt
		for _, shell := range known {
			id := folderNumber(shell.ID, "e")
			if shell.Position > at {
				// Unknown intervals retain their old classification. A neighbor
				// shell precedes every changed anchor and supplies exact endpoints
				// when appendSpan coalesces this interval with that neighbor.
				appendSpan(timelineSpan{Gap: span.Gap, Count: shell.Position - at, First: first, Last: first, FromAt: from, ToAt: from})
			}
			appendSpan(timelineSpan{Gap: !anchors[shell.ID], Count: 1, First: id, Last: id, FromAt: shell.At, ToAt: shell.At})
			at, first, from = shell.Position+1, id, shell.At
		}
		if at <= end {
			appendSpan(timelineSpan{Gap: span.Gap, Count: end - at + 1, First: first, Last: span.Last, FromAt: from, ToAt: span.ToAt})
		}
	}
	for i := range spans {
		if spans[i].Gap {
			if i > 0 {
				spans[i].After = spans[i-1].Last
			}
			if i+1 < len(spans) {
				spans[i].Before = spans[i+1].First
			}
		}
	}
	f.Anchors, f.Spans = anchors, spans
	return f
}

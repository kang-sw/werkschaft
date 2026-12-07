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

// timelineShell is bounded Type 4 summary data. The extra predecessor shell
// ensures every span boundary changed by a <=200 raw-row cap has an exact
// count and clock, including arbitrarily long runs of hidden stored records.
type timelineShell struct {
	ID, At string
	Seq    int
}

func timelineShells(entries []Entry) []timelineShell {
	out := make([]timelineShell, 0, RangeLimitMax+1)
	for i := len(entries) - 1; i >= 0 && len(out) < RangeLimitMax+1; i-- {
		e := entries[i]
		if renderableEntry(e) {
			out = append(out, timelineShell{e.ID, e.At, e.Seq})
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func retargetTimeline(f timelineFacts, shells []timelineShell, entries []Entry, tail int, stream streamFacts) timelineFacts {
	cutoff := 0
	if len(entries) >= tail {
		cutoff = folderNumber(entries[len(entries)-tail].ID, "e")
	}
	anchors := map[string]bool{}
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
	for _, span := range f.Spans {
		var known []timelineShell
		for _, s := range shells {
			id := folderNumber(s.ID, "e")
			if id >= span.First && id <= span.Last {
				known = append(known, s)
			}
		}
		if len(known) == 0 {
			appendSpan(span)
			continue
		}
		if missing := span.Count - len(known); missing > 0 {
			// The oldest known shell precedes every changed anchor. The
			// unchanged prefix coalesces with it, which supplies its endpoint.
			prefix := span
			prefix.Count = missing
			prefix.ToAt = ""
			prefix.Last = prefix.First
			appendSpan(prefix)
		}
		for _, s := range known {
			id := folderNumber(s.ID, "e")
			appendSpan(timelineSpan{Gap: !anchors[s.ID], Count: 1, First: id, Last: id, FromAt: s.At, ToAt: s.At})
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

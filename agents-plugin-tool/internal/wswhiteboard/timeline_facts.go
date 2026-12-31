package wswhiteboard

import (
	"slices"
	"time"
)

// liveAnchors uses durable entry order for the cap and update batch identity
// only for membership. Current named panels in an oversized latest batch keep
// their position. The last renderable entry always stays live, even behind a
// hidden raw tail. A paired reply and version share live membership.
func liveAnchors(doc TopicDoc, facts streamFacts, tail int) map[string]bool {
	out := map[string]bool{}
	if facts.LatestMessageEntry != "" {
		out[facts.LatestMessageEntry] = true
	}
	if facts.LatestAgent != nil {
		out[facts.LatestAgent.ID] = true
	}
	var last Entry
	ids := make([]int, 0, len(doc.Entries))
	for _, e := range doc.Entries {
		ids = append(ids, folderNumber(e.ID, "e"))
		if renderableEntry(e) {
			last = e
		}
	}
	if last.ID != "" {
		out[last.ID] = true
	}
	slices.Sort(ids)
	cutoff := 0
	if len(ids) > max(1, tail) {
		cutoff = ids[len(ids)-max(1, tail)]
	}
	for _, e := range doc.Entries {
		batch := last.Seq > 0 && e.Seq == last.Seq || e.ID == last.ID
		if !batch {
			continue
		}
		panel := facts.Panels[e.PanelID]
		if folderNumber(e.ID, "e") >= cutoff || e.Kind == EntryPanel && panel.Name != "" && panel.Latest.ID == e.ID {
			out[e.ID] = true
		}
	}
	extendPairSelection(out, facts)
	return out
}

func timelineSpans(all []EntryView, items map[int]Item, facts timelineFacts) []timelineSpan {
	var out []timelineSpan
	appendRow := func(id, at string) {
		gap := !facts.Anchors[id]
		if len(out) == 0 || out[len(out)-1].Gap != gap {
			out = append(out, timelineSpan{Gap: gap, FromAt: at})
		}
		p := &out[len(out)-1]
		p.Count++
		p.ToAt = at
		seq := folderNumber(id, "e")
		if p.First == 0 {
			p.First = seq
		}
		p.Last = seq
	}
	// Eventless settled items produce the timeline's undated question prefix,
	// even when the stream has an attributed settlement event.
	for _, item := range items {
		if item.Status != StatusOpen && facts.FirstAsk[item.ID] == "" {
			appendRow("", "")
		}
	}
	for _, e := range all {
		if e.Kind != "item" {
			appendRow(e.ID, e.At)
		}
	}
	for i := range out {
		if !out[i].Gap {
			continue
		}
		if i > 0 {
			out[i].After = out[i-1].Last
		}
		if i+1 < len(out) {
			out[i].Before = out[i+1].First
		}
	}
	return out
}

// assembleTimeline keeps gap cardinality and clocks independent of selected
// rows. A projected gap may have no rows at all; its exact shell still exists.
func assembleTimeline(rows []timelineRow, facts timelineFacts, locClock func(string) string, loc *time.Location) []timelinePart {
	if len(facts.Spans) == 0 {
		return nil
	}
	out := make([]timelinePart, len(facts.Spans))
	for i, span := range facts.Spans {
		out[i] = timelinePart{RangeTime: rangeTime(span.FromAt, span.ToAt, loc), Gap: span.Gap, Above: i > 0, Count: span.Count, From: locClock(span.FromAt), To: locClock(span.ToAt), After: span.After, Before: span.Before}
	}
	pos := 0
	for _, r := range rows {
		seq := folderNumber(r.Key, "e")
		gap := !facts.Anchors[r.Key]
		for pos < len(facts.Spans) {
			span := facts.Spans[pos]
			if span.Gap == gap && (seq == 0 || seq >= span.First && seq <= span.Last) {
				break
			}
			pos++
		}
		if pos == len(out) {
			break
		}
		appendTimelineRow(&out[pos], r)
	}
	return out
}

// appendTimelineRow merges consecutive fold rows into one run row: its
// identity stays its first member's (system:<first entry>), so a live append
// only extends the run. An owner-input header starts a new run.
func appendTimelineRow(p *timelinePart, r timelineRow) {
	if len(p.Rows) > 0 && len(r.Inputs) == 0 && len(r.Page.Runs) > 0 && len(r.Page.Runs[0].Systems) > 0 {
		prev := &p.Rows[len(p.Rows)-1]
		if len(prev.Page.Runs) > 0 && len(prev.Page.Runs[0].Systems) > 0 {
			prev.Page.Runs[0].Systems = append(prev.Page.Runs[0].Systems, r.Page.Runs[0].Systems...)
			prev.Members = append(prev.Members, r.Members...)
			prev.Page.Count += r.Count()
			prev.To = r.To
			return
		}
	}
	p.Rows = append(p.Rows, r)
}

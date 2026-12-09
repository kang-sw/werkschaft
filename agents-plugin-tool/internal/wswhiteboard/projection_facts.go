package wswhiteboard

// Only selected per-entry metadata crosses the bounded constructor seam.
// Panel versions for a DB tail can be numbered backwards from Panels.Count;
// the persisted topic summary therefore needs no row per historical entry.
func selectTopicFacts(f topicFacts, entries []Entry) topicFacts {
	var replies map[string]replyPairFact
	var embeds map[string]string
	versions := map[string]panelVersionFact{}
	created := map[string][]int{}
	first := map[int]string{}
	changed := map[int]bool{}
	inputs := map[int][]inputHeader{}
	for _, e := range entries {
		if v, ok := f.Stream.Replies[e.ID]; ok {
			if replies == nil {
				replies = map[string]replyPairFact{}
			}
			replies[e.ID] = v
		}
		if id := f.Stream.Embeds[e.ID]; id != "" {
			if embeds == nil {
				embeds = map[string]string{}
			}
			embeds[e.ID] = id
		}
		if v, ok := f.Stream.Versions[e.ID]; ok {
			versions[e.ID] = v
		}
		if ids := f.Timeline.CreatedAt[e.ID]; len(ids) > 0 {
			created[e.ID] = ids
		}
		first[e.Seq] = f.Timeline.FirstBatch[e.Seq]
		changed[e.Seq] = f.Timeline.Changed[e.Seq]
		if h, ok := f.Inputs[e.Seq]; ok {
			inputs[e.Seq] = h
		}
	}
	f.Stream.Replies, f.Stream.Embeds = replies, embeds
	f.Stream.Versions = versions
	f.Timeline.CreatedAt = created
	f.Timeline.FirstBatch = first
	f.Timeline.Changed = changed
	f.Inputs = inputs
	return f
}

// projectedReferences resolves eN tokens from the bounded render inputs. The
// base lookup already holds all item/topic/panel identities; arbitrary older
// entry targets use the independent generation-bound point lookup.
func (p *BoardDisplayProjection) projectedReferences(board State, in ViewInput) ReferenceLookup {
	scan := projectionReferenceScan{projection: p}
	// Includes selected extra rows and all non-entry text (items, auxiliary
	// panels, close results), so a later explicit reveal also keeps references.
	for _, t := range p.topics {
		scan.scan(t.Metadata.Body)
		scan.scan(t.Metadata.Recap)
		if t.Facts.Head != nil {
			scan.scan(t.Facts.Head.Text)
			scan.scan(t.Facts.Head.Recap)
		}
		for _, e := range t.Entries {
			scan.scan(e.Text)
			scan.scan(e.Recap)
		}
	}
	for _, item := range board.Items {
		scan.scan(item.Title)
		scan.scan(item.Rationale)
		scan.scan(item.Recommendation)
		scan.scan(item.Answer)
		scan.scan(item.AnswerQuote)
		for _, v := range item.Options {
			scan.scan(v)
		}
		for _, v := range item.Links {
			scan.scan(v)
		}
	}
	for _, v := range board.CloseResults {
		scan.scan(v)
	}
	for _, panel := range in.Panels {
		scan.scan(panel.Title)
		for _, rows := range [][]PanelRow{panel.Rows, panel.Folded} {
			for _, row := range rows {
				scan.scan(row.Text)
				scan.scan(row.Sub)
			}
		}
		for _, lane := range panel.Lanes {
			for _, row := range lane.Rows {
				scan.scan(row.Text)
				scan.scan(row.Sub)
			}
		}
	}
	return scan.resolve()
}

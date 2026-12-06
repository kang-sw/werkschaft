package wswhiteboard

import (
	"slices"
	"strings"
)

// Only selected per-entry metadata crosses the bounded constructor seam.
// Panel versions for a DB tail can be numbered backwards from Panels.Count;
// the persisted topic summary therefore needs no row per historical entry.
func selectTopicFacts(f topicFacts, entries []Entry) topicFacts {
	versions := map[string]panelVersionFact{}
	created := map[string][]int{}
	first := map[int]string{}
	changed := map[int]bool{}
	inputs := map[int][]inputHeader{}
	for _, e := range entries {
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
func (p *BoardDisplayProjection) projectedReferences(board State, in ViewInput, sources ...string) ReferenceLookup {
	refs := make(ReferenceLookup, len(p.references))
	for k, v := range p.references {
		refs[k] = v
	}
	ids := map[string]bool{}
	scan := func(source string) {
		for {
			at := strings.Index(source, "<ws:wref")
			if at < 0 {
				return
			}
			source = source[at:]
			token, used := ParseReference(source)
			if used == 0 {
				source = source[len("<ws:wref"):]
				continue
			}
			if token.Valid && token.Kind == "e" {
				ids[token.ID] = true
			}
			source = source[used:]
		}
	}
	for _, source := range sources {
		scan(source)
	}
	// Includes selected extra rows and all non-entry text (items, auxiliary
	// panels, close results), so a later explicit reveal also keeps references.
	for _, t := range p.topics {
		scan(t.Metadata.Body)
		scan(t.Metadata.Recap)
		if t.Facts.Head != nil {
			scan(t.Facts.Head.Text)
			scan(t.Facts.Head.Recap)
		}
		for _, e := range t.Entries {
			scan(e.Text)
			scan(e.Recap)
		}
	}
	for _, item := range board.Items {
		scan(item.Title)
		scan(item.Rationale)
		scan(item.Recommendation)
		scan(item.Answer)
		scan(item.AnswerQuote)
		for _, v := range item.Options {
			scan(v)
		}
		for _, v := range item.Links {
			scan(v)
		}
	}
	for _, v := range board.CloseResults {
		scan(v)
	}
	for _, panel := range in.Panels {
		scan(panel.Title)
		for _, rows := range [][]PanelRow{panel.Rows, panel.Folded} {
			for _, row := range rows {
				scan(row.Text)
				scan(row.Sub)
			}
		}
		for _, lane := range panel.Lanes {
			for _, row := range lane.Rows {
				scan(row.Text)
				scan(row.Sub)
			}
		}
	}
	if len(ids) == 0 || p.lookup == nil {
		return refs
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	for id, target := range p.lookup(keys) {
		status := "open"
		if board.topicClosed(target.Topic) {
			status = "closed"
		}
		refs[referenceKey("e", id)] = Reference{Kind: "e", ID: id, Label: id, Anchor: id, Topic: referenceTopic(target.Topic), Resolved: true, Summary: referenceSummary(target.Entry.Recap + " " + target.Entry.Text), Status: status}
	}
	return refs
}

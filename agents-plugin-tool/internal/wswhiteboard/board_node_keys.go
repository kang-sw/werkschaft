package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
)

func projectionHashBytes(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Function results whose values can change without view data are invalidated by
// the caller's external watch stamp. Presence still matters within a namespace.
func (p *pageData) projectionContext() string {
	return projectionHash(struct {
		Lang, Reply                                           string
		Layout                                                Layout
		Lazy, File, Image, DocImage, Actions, Outside, Mockup bool
		Items, Stored                                         map[int]bool
		Panels, StoredPanels                                  map[string]bool
	}{p.Lang, p.ReplyID, p.Layout, p.LazyHistory, p.FileText != nil, p.ImageSrc != nil, p.DocImageSrc != nil, p.FileActions != nil, p.OutsideImage != nil, p.MockupSrc != nil, p.onPage, p.Stored, p.panelOnPage, p.StoredPanels})
}

func (b *projectionBuilder) dependencyKey(p *pageData, kind string, data any, sources []string) string {
	refs := make([]string, 0, len(sources))
	for _, src := range sources {
		refs = append(refs, referenceDependencyKey(src, p.References))
	}
	return projectionHash(struct {
		Context, Kind string
		Data          any
		References    []string
	}{b.context, kind, data, refs})
}

func itemSources(i ItemView) []string {
	out := []string{i.Title, i.Answer, i.AnswerText, i.AnswerQuote, i.RecText, i.Rationale}
	for _, o := range i.Options {
		out = append(out, o.Text)
	}
	return append(out, i.Links...)
}

func entrySources(e EntryView) []string {
	out := []string{EntryReferenceSource(e.Entry), e.Recap}
	if e.Item != nil {
		out = append(out, itemSources(*e.Item)...)
	}
	if e.Diff != nil {
		out = append(out, e.Diff.old)
	}
	if e.PairedReply != nil {
		out = append(out, entrySources(*e.PairedReply)...)
	}
	return out
}

type inputDependency struct {
	Header       inputHeader
	Clock, Stamp string
	Chips        []inputChip
}

func inputKey(h inputHeader) inputDependency { return inputDependency{h, h.Clock, h.Stamp, h.Chips} }

// Seq affects selection before rendering, never the selected entry's markup.
// Inputs have their own keyed nodes. Excluding these lets stable leaves survive
// a caller refreshing the active batch without changing any visible field.
type entryBase Entry // drops Entry.MarshalJSON's promoted method
type entryDependency struct {
	Base                                       entryBase
	Clock, Stamp                               string
	Ms                                         int64
	Open, Historical, Current                  bool
	Version, Of                                int
	Newest, Prior                              VersionRef
	BoundName, ReplyPanel, ReplyEntry, DiffOld string
	Diff                                       *panelDiff
	Paired                                     *entryDependency
	Item                                       *ItemView
}

func entryKey(e EntryView) entryDependency {
	e.Seq = 0
	e.Inputs = nil
	d := entryDependency{Base: entryBase(e.Entry), Clock: e.Clock, Stamp: e.Stamp, Ms: e.Ms, Open: e.Open, Historical: e.Historical, Current: e.Current, Version: e.Version, Of: e.Of, Newest: e.Newest, Prior: e.Prior, BoundName: e.BoundName, ReplyPanel: e.ReplyPanel, ReplyEntry: e.ReplyEntry, Diff: e.Diff, Item: e.Item}
	if e.Diff != nil {
		d.DiffOld = e.Diff.old
	}
	if e.PairedReply != nil {
		r := entryKey(*e.PairedReply)
		d.Paired = &r
	}
	return d
}

type timelineDependency struct {
	Row     timelineRow
	Entries []entryDependency
	Created []timelineDependency
	Members []timelineDependency
	Inputs  []inputDependency
}

func timelineKey(r timelineRow) timelineDependency {
	d := timelineDependency{Row: r}
	for _, e := range timelineEntries(r.Page) {
		d.Entries = append(d.Entries, entryKey(e))
	}
	for _, c := range r.Created {
		d.Created = append(d.Created, timelineKey(c))
	}
	for _, m := range r.Members {
		d.Members = append(d.Members, timelineKey(m))
	}
	for _, h := range r.Inputs {
		d.Inputs = append(d.Inputs, inputKey(h))
	}
	d.Row.Page = EntryPage{}
	d.Row.Created = nil
	d.Row.Members = nil
	d.Row.Inputs = nil
	return d
}

func timelineSources(r timelineRow) []string {
	var sources []string
	if r.Item != nil {
		sources = append(sources, itemSources(*r.Item)...)
	}
	for _, e := range timelineEntries(r.Page) {
		sources = append(sources, entrySources(e)...)
	}
	for _, c := range r.Created {
		sources = append(sources, timelineSources(c)...)
	}
	for _, m := range r.Members {
		sources = append(sources, timelineSources(m)...)
	}
	return sources
}

func historyKey(e *EntryView) *entryDependency {
	if e != nil {
		d := entryKey(*e)
		return &d
	}
	return nil
}

type relationDependency struct {
	TopicRelation
	Label string
}

func relationKeys(rs []TopicRelation) []relationDependency {
	out := make([]relationDependency, 0, len(rs))
	for _, r := range rs {
		out = append(out, relationDependency{r, r.Label})
	}
	return out
}

func (p *pageData) slotRef(key string) string { return p.bodySlots[key].Hash }

func (p *pageData) entrySlotRefs(e EntryView) []string {
	refs := []string{p.slotRef("panel:" + e.ID), p.slotRef("reply:" + e.ID)}
	if e.PairedReply != nil {
		refs = append(refs, p.slotRef("reply:"+e.PairedReply.ID))
	}
	return refs
}

func (p *pageData) nodeDependencies(name string, data any) (any, []string) {
	switch d := data.(type) {
	case topicData:
		t := d.TopicView
		switch name {
		case "topic":
			return struct {
				Name, Anchor, LatestMessageEntry          string
				OrderSeq                                  int
				OrderMs                                   int64
				Quiet, Closed, Asks, Acks, Tickets, Ready bool
				State                                     *TopicState
				Diagnostic                                *StateDiagnostic
			}{t.Name, t.Anchor, t.LatestMessageEntry, t.OrderSeq, t.OrderMs, t.Quiet, t.Closed, t.AskCount() > 0, len(t.Acks) > 0, t.HasOpenTickets, t.WaitingReady, t.State, t.StateDiagnostic}, nil
		case "stream", "live":
			return name, nil
		case "history":
			return struct {
				Name                           string
				Total, Versions, Panels, Lines int
			}{t.Name, t.StreamTotal(), t.PanelVersions(), len(t.PanelRecaps), t.StreamLines()}, nil
		case "asks":
			return name, nil
		case "treply":
			return struct{ Name, Label string }{t.Name, t.Label}, nil
		case "doc":
			return struct {
				Name, At, Class, Doc, Recap     string
				Fold, RecapFold                 bool
				Summary                         string
				Head                            *Entry
				RecapAt, RecapStamp, RecapClock string
				RecapMs                         int64
			}{t.Name, t.BodyUpdatedAt, d.DocClass(), p.slotRef("doc:" + t.Name), p.slotRef("recap:" + t.Name), t.HasFold(), t.RecapFolded(), t.Summary(), t.Head, t.RecapAt, t.RecapStamp, t.RecapClock, t.RecapMs}, nil
		default:
			// Head/recap consume metadata and counts, never stream children or bodies.
			// Counts are explicit: the lists themselves contain unrelated rich fields.
			t.Doc = ""
			t.DocMarks = nil
			t.Stream = EntryPage{}
			t.Older = nil
			t.Timeline = nil
			t.Asks = nil
			t.PanelRecaps = nil
			t.Policy = nil
			t.Acks = nil
			t.Checks = nil
			t.Expanded = nil
			t.Collapsed = nil
			t.counts = nil
			return struct {
				Topic                TopicView
				Relations            []relationDependency
				Ask, Open, Held, Ack int
				HasAcks              bool
				Headline             string
				Badge                stateBadgeView
			}{t, relationKeys(t.RelatedTopics), d.AskCount(), d.UnheldAskCount(), d.HeldAskCount(), d.UnheldAckCount(), len(d.Acks) > 0, p.slotRef("recap:" + t.Name), p.StateBadge(t.State)}, nil
		}
	case timelineData:
		if name == "row" {
			return struct {
				Key, From, To string
				Count         int
			}{d.Key, d.From, d.To, d.Count()}, nil
		}
		return timelineKey(d.timelineRow), timelineSources(d.timelineRow)
	case rowData:
		// A fold's chrome depends on its summary/range/counters, not child hashes.
		return struct {
			First, Range, Preview string
			RangeTime             rangeTimeView
			Count, Logs, Sys      int
		}{d.Systems[0].ID, d.Range(), d.Preview(), d.RangeTime(), len(d.Systems), d.Logs(), d.Sys()}, nil
	case entryData:
		e := d.EntryView
		old := ""
		if e.Diff != nil {
			old = e.Diff.old
		}
		return struct {
			Entry       entryDependency
			PriorSource string
			Slots       []string
		}{entryKey(e), old, p.entrySlotRefs(e)}, entrySources(e)
	case itemData:
		return struct {
			Item                                                                                                        ItemView
			Static                                                                                                      bool
			History                                                                                                     *entryDependency
			AskClock, AskAt, AskReasked, AskStamp, AskEntry, PreviousID, PreviousQuote, PreviousClock, RationaleSurface string
			AskMs                                                                                                       int64
		}{d.ItemView, d.Static, historyKey(d.History), d.AskClock, d.AskAt, d.AskReasked, d.AskStamp, d.AskEntry, d.PreviousID, d.PreviousQuote, d.PreviousClock, d.RationaleSurface, d.AskMs}, itemSources(d.ItemView)
	case inputHeader:
		return inputKey(d), nil
	case gapData:
		sources := []string{}
		var slots []string
		if !p.LazyHistory {
			for _, r := range d.Rows {
				sources = append(sources, timelineSources(r)...)
				for _, e := range timelineEntries(r.Page) {
					slots = append(slots, p.entrySlotRefs(e)...)
				}
			}
		}
		// Non-lazy gap leaves own their complete inert payload. Its skipped clock
		// fields are included separately, just like visible owner inputs.
		var rows []timelineDependency
		for _, r := range d.Rows {
			if !p.LazyHistory {
				rows = append(rows, timelineKey(r))
			}
		}
		part := d.timelinePart
		part.Rows = nil
		return struct {
			Part  timelinePart
			Rows  []timelineDependency
			Slots []string
		}{part, rows, slots}, sources
	case askGroupData:
		return d.Kind, nil
	}
	panic("unkeyed whiteboard node " + name)
}

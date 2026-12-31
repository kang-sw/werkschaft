package wswhiteboard

// These aliases match the existing anonymous callers without changing their
// signatures or adding a new dependency-key contract.
type revisionFragmentInput = struct {
	Kind, HTML string
	Frame      *FramedDocSpec
}
type revisionBoardInput = struct {
	Shell  BoardShellState
	Order  []string
	Topics map[string]string
}
type revisionContextInput = struct {
	Lang, Reply                                           string
	Layout                                                Layout
	Lazy, File, Image, DocImage, Actions, Outside, Mockup bool
	Items, Stored                                         map[int]bool
	Panels, StoredPanels                                  map[string]bool
}
type revisionDependencyInput = struct {
	Context, Kind string
	Data          any
	References    []string
}
type revisionHeadInput = struct {
	Topic                TopicView
	Relations            []relationDependency
	Ask, Open, Held, Ack int
	HasAcks              bool
	Headline             string
	Badge                stateBadgeView
}
type revisionEntryInput = struct {
	Entry       entryDependency
	PriorSource string
	Slots       []string
}
type revisionItemInput = struct {
	Item                                                                                                        ItemView
	Static                                                                                                      bool
	History                                                                                                     *entryDependency
	AskClock, AskAt, AskReasked, AskStamp, AskEntry, PreviousID, PreviousQuote, PreviousClock, RationaleSurface string
	AskMs                                                                                                       int64
}
type revisionGapInput = struct {
	Part  timelinePart
	Rows  []timelineDependency
	Slots []string
}

// Unsupported interface contents keep the complete encoding/json path, including
// custom marshalers, raw messages and their errors. Only known collection-bearing
// shapes are decomposed; this is not a replacement JSON encoder.
func (h *revisionHasher) projection(v any) {
	switch v := v.(type) {
	case TopicProjection:
		h.topicProjection(&v)
	case TopicView:
		h.topic(&v)
	case revisionFragmentInput:
		h.literal(`{"Kind":`)
		h.value(&v.Kind)
		h.literal(`,"HTML":`)
		h.value(&v.HTML)
		h.literal(`,"Frame":`)
		h.value(v.Frame)
		h.literal("}")
	case revisionBoardInput:
		h.literal(`{"Shell":`)
		h.value(&v.Shell)
		h.literal(`,"Order":`)
		revisionValues(h, v.Order)
		h.literal(`,"Topics":`)
		revisionMap(h, v.Topics)
		h.literal("}")
	case revisionContextInput:
		h.context(&v)
	case revisionDependencyInput:
		h.dependency(&v)
	case revisionHeadInput:
		h.head(&v)
	case revisionEntryInput:
		h.entryInput(&v)
	case revisionItemInput:
		h.itemInput(&v)
	case revisionGapInput:
		h.gap(&v)
	case timelineDependency:
		h.timelineDependency(&v)
	case entryDependency:
		h.entryDependency(&v)
	default:
		h.value(v)
	}
}

func (h *revisionHasher) topicProjection(v *TopicProjection) {
	h.literal(`{`)
	h.fields(&struct {
		Name        string         `json:"name"`
		Label       string         `json:"label"`
		State       string         `json:"state"`
		Owner       string         `json:"owner,omitempty"`
		Eta         *TopicEtaState `json:"eta,omitempty"`
		WaitingOn   string         `json:"waiting_on,omitempty"`
		UpdatedAt   string         `json:"updated_at"`
		Closed      bool           `json:"closed,omitempty"`
		HeadlineRef string         `json:"headline_ref,omitempty"`
		Counts      TopicCounts    `json:"counts"`
	}{v.Name, v.Label, v.State, v.Owner, v.Eta, v.WaitingOn, v.UpdatedAt, v.Closed, v.HeadlineRef, v.Counts}, false)
	h.literal(`,"relations":`)
	h.relations(&v.Relations)
	h.fields(&struct {
		Th    string `json:"th"`
		After string `json:"after"`
		Root  string `json:"root"`
	}{v.Th, v.After, v.Root}, true)
	h.literal(`,"nodes":`)
	revisionMap(h, v.Nodes)
	h.literal(`,"entries_order":`)
	revisionValues(h, v.EntriesOrder)
	h.literal(`,"entries":`)
	revisionMap(h, v.Entries)
	h.literal(`,"items_order":`)
	revisionValues(h, v.ItemsOrder)
	h.literal(`,"items":`)
	revisionMap(h, v.Items)
	h.literal(`,"settled_items":`)
	revisionValues(h, v.SettledItems)
	h.literal(`,"pairings":`)
	revisionMap(h, v.Pairings)
	h.fields(&struct {
		LazyHistory *LazyHistoryMeta `json:"lazy_history,omitempty"`
		Mermaid     bool             `json:"mermaid,omitempty"`
		Math        bool             `json:"math,omitempty"`
	}{v.LazyHistory, v.Mermaid, v.Math}, true)
	h.literal(`}`)
}

func (h *revisionHasher) relations(v *TopicRelations) {
	h.literal(`{`)
	h.literal(`"agents":`)
	revisionValues(h, v.Agents)
	h.literal(`,"tickets":`)
	revisionValues(h, v.Tickets)
	h.literal(`,"topics":`)
	revisionValues(h, v.Topics)
	h.literal(`,"deps":`)
	revisionValues(h, v.Deps)
	h.literal(`}`)
}

func (h *revisionHasher) context(v *revisionContextInput) {
	h.literal(`{`)
	h.fields(&struct {
		Lang     string
		Reply    string
		Layout   Layout
		Lazy     bool
		File     bool
		Image    bool
		DocImage bool
		Actions  bool
		Outside  bool
		Mockup   bool
	}{v.Lang, v.Reply, v.Layout, v.Lazy, v.File, v.Image, v.DocImage, v.Actions, v.Outside, v.Mockup}, false)
	h.literal(`,"Items":`)
	h.intBools(v.Items)
	h.literal(`,"Stored":`)
	h.intBools(v.Stored)
	h.literal(`,"Panels":`)
	revisionMap(h, v.Panels)
	h.literal(`,"StoredPanels":`)
	revisionMap(h, v.StoredPanels)
	h.literal(`}`)
}

func (h *revisionHasher) dependency(v *revisionDependencyInput) {
	h.literal(`{`)
	h.fields(&struct {
		Context string
		Kind    string
	}{v.Context, v.Kind}, false)
	h.literal(`,"Data":`)
	h.projection(v.Data)
	h.literal(`,"References":`)
	revisionValues(h, v.References)
	h.literal(`}`)
}

func (h *revisionHasher) head(v *revisionHeadInput) {
	h.literal(`{`)
	h.literal(`"Topic":`)
	h.topic(&v.Topic)
	h.literal(`,"Relations":`)
	revisionValues(h, v.Relations)
	h.fields(&struct {
		Ask      int
		Open     int
		Held     int
		Ack      int
		HasAcks  bool
		Headline string
		Badge    stateBadgeView
	}{v.Ask, v.Open, v.Held, v.Ack, v.HasAcks, v.Headline, v.Badge}, true)
	h.literal(`}`)
}

func (h *revisionHasher) entryInput(v *revisionEntryInput) {
	h.literal(`{`)
	h.literal(`"Entry":`)
	h.entryDependency(&v.Entry)
	h.fields(&struct {
		PriorSource string
	}{v.PriorSource}, true)
	h.literal(`,"Slots":`)
	revisionValues(h, v.Slots)
	h.literal(`}`)
}

func (h *revisionHasher) itemInput(v *revisionItemInput) {
	h.literal(`{`)
	h.fields(&struct {
		Item   ItemView
		Static bool
	}{v.Item, v.Static}, false)
	h.literal(`,"History":`)
	h.entryDependencyPointer(v.History)
	h.fields(&struct {
		AskClock         string
		AskAt            string
		AskReasked       string
		AskStamp         string
		AskEntry         string
		PreviousID       string
		PreviousQuote    string
		PreviousClock    string
		RationaleSurface string
		AskMs            int64
	}{v.AskClock, v.AskAt, v.AskReasked, v.AskStamp, v.AskEntry, v.PreviousID, v.PreviousQuote, v.PreviousClock, v.RationaleSurface, v.AskMs}, true)
	h.literal(`}`)
}

func (h *revisionHasher) gap(v *revisionGapInput) {
	h.literal(`{`)
	h.literal(`"Part":`)
	h.timelinePart(&v.Part)
	h.literal(`,"Rows":`)
	revisionSequence(h, v.Rows, h.timelineDependency)
	h.literal(`,"Slots":`)
	revisionValues(h, v.Slots)
	h.literal(`}`)
}

func (h *revisionHasher) timelineDependency(v *timelineDependency) {
	if h.depth >= 64 {
		h.value(v)
		return
	}
	h.depth++
	defer func() { h.depth-- }()
	h.literal(`{`)
	h.literal(`"Row":`)
	h.timelineRow(&v.Row)
	h.literal(`,"Entries":`)
	revisionSequence(h, v.Entries, h.entryDependency)
	h.literal(`,"Created":`)
	revisionSequence(h, v.Created, h.timelineDependency)
	h.literal(`,"Members":`)
	revisionSequence(h, v.Members, h.timelineDependency)
	h.literal(`,"Inputs":`)
	revisionValues(h, v.Inputs)
	h.literal(`}`)
}

func (h *revisionHasher) entryDependency(v *entryDependency) {
	if h.depth >= 64 {
		h.value(v)
		return
	}
	h.depth++
	defer func() { h.depth-- }()
	h.literal(`{`)
	h.fields(&struct {
		Base       entryBase
		Clock      string
		Stamp      string
		Ms         int64
		Open       bool
		Historical bool
		Current    bool
		Version    int
		Of         int
		Newest     VersionRef
		Prior      VersionRef
		BoundName  string
		ReplyPanel string
		ReplyEntry string
		DiffOld    string
		Diff       *panelDiff
	}{v.Base, v.Clock, v.Stamp, v.Ms, v.Open, v.Historical, v.Current, v.Version, v.Of, v.Newest, v.Prior, v.BoundName, v.ReplyPanel, v.ReplyEntry, v.DiffOld, v.Diff}, false)
	h.literal(`,"Paired":`)
	h.entryDependencyPointer(v.Paired)
	h.fields(&struct {
		Item *ItemView
	}{v.Item}, true)
	h.literal(`}`)
}

func (h *revisionHasher) entryDependencyPointer(v *entryDependency) {
	if v == nil {
		h.literal("null")
		return
	}
	h.entryDependency(v)
}

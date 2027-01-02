package wswhiteboard

import (
	"slices"
	"strings"
)

// ClosedCap is how many closed topics a page shows, the most recently closed
// first. The served page fetches more through ClosedWindow. A closed topic
// still waiting on the user is never capped, and the store keeps every topic.
const ClosedCap = 30

// Layout selects which page a View renders as.
type Layout int

const (
	// LayoutFull is the current-state dashboard the user keeps open.
	LayoutFull Layout = iota
)

// View is everything a page template reads. BuildView derives it from a
// State; the templates make no decisions about rotation, ordering, or
// freshness of their own.
type View struct {
	// observe is request-local instrumentation, never part of serialized state.
	observe func(stage string)

	// References is a board-wide immutable display lookup, including closed history.
	References ReferenceLookup
	Layout     Layout
	ReplyID    string
	Seq        int
	Topics     []TopicView
	// DeferredTopics are capped closed topics, carried inert for explicit
	// panel/entry navigation without another stream protocol.
	DeferredTopics []TopicView
	// ClosedMore counts the closed topics past the ones Topics holds, in close
	// order; ClosedNext is the index (ClosedWindow.From) of the first of them.
	ClosedMore, ClosedNext int
	// LazyHistory leaves history out of a framed render: capped closed
	// topics become empty marked templates, timeline gaps keep their shell
	// with an empty payload, and earlier panel versions keep their fold with
	// an empty body, each marked data-lazy. The served dashboard fetches the
	// complete topic on demand (stream.js hydrate).
	LazyHistory bool
	// Panels come from the section providers, in registration order.
	Panels []Panel
	// BulkAck shows the reply bar's bulk checkbox: the board holds an open
	// technical or announced item.
	BulkAck bool
	// Answerable reports whether any item takes an answer on this page.
	Answerable bool
	// Stored holds every item ID the store holds, so a {{nn}} reference to
	// an item the page omits still resolves as a known item.
	Stored map[int]bool
	// StoredPanels holds board-wide stable pN targets, including older pages.
	StoredPanels map[string]bool
	// FileText, when set, renders every file target (a relative or absolute
	// path, or a file: URL) as text instead: a link keeps its label followed
	// by the path FileText returns, and an image shows its alt text followed
	// by that path. A page served over http sets it, since a browser blocks
	// file: links there and a relative path would resolve against the
	// server's URL, not the session root.
	FileText func(path string) string
	// ImageSrc, when set on a page with FileText, serves a file image: an
	// image whose destination is a file target (a relative or absolute path,
	// a drive path, or a file: URL) renders as <img src> with the src
	// ImageSrc returns for the path, and the destination's own query and
	// fragment are dropped. An empty result leaves the image to FileText's
	// path text; links and autolinks never use it.
	ImageSrc func(path string) string
	// DocImageSrc, when set, serves a file image in a topic body of
	// RenderRegions' fragments in ImageSrc's place. That body renders in a
	// sandboxed frame whose requests carry no cookie. An empty result falls
	// back to ImageSrc, with a daemon-path URL relayed through the same-origin
	// host instead of loaded by the frame; the served page always returns
	// empty, so it never inlines an image.
	DocImageSrc func(path string) string
	// FileActions, when set on a page with FileText, turns a file target
	// into an action link, the element a served page's link menu takes: a
	// file link or autolink renders as an anchor around its label, and the
	// path text of an image ImageSrc does not serve as an anchor around that
	// path. The anchor is marked data-wl="file" and carries the
	// FileAction's Href (only a scheme-less absolute path such as
	// "/s/<reply-id>/file?..."; anything else is dropped), Rel as data-rel,
	// and Abs as data-abs; it is titled with the FileText path unless the
	// link has a title of its own. A zero FileAction leaves the target to
	// FileText's path text. A page with FileActions also marks every http(s)
	// link it resolves data-wl="url". Raw anchors in a topic body never pass
	// through here and stay unmarked; a finished reply's raw anchors and
	// images do, through the reply sanitizer (sanitize.go).
	FileActions func(path string) FileAction
	// OutsideImage, when set on a page with FileActions, serves an image
	// file ImageSrc and FileActions leave out, one outside the session root
	// that only some viewers may load. A FileAction with an Href (Outside
	// set) makes an image of that path render as <img> on that Href, marked
	// data-out with the absolute path as data-abs, so the page can put the
	// path back when the image fails to load; and a link to it an action
	// link on that Href, marked data-out, whose open items the page shows
	// only where the image loads. A topic body uses it for an image only,
	// and only in its sandboxed frame (RenderRegions), which cannot load the
	// Href itself: the image keeps its path text, marked data-relay with the
	// Href, for the frame to ask its host page for the image (framedDoc). A
	// zero FileAction leaves the target to ImageSrc and FileActions alone.
	OutsideImage func(path string) FileAction
	// MockupSrc returns the stable redirect URL for a stored mockup snapshot
	// panel (never an expiring capability URL), or "" when the snapshot bundle
	// is unavailable and the panel should fall back to its Markdown text.
	MockupSrc func(entryID, sha256 string) string
	// Lang is the language of the text the page itself draws (a wsi18n
	// code; empty renders English). The served dashboard page sets it, after
	// BuildView, per viewer.
	Lang string
}

// FileAction is what a served page's link menu offers for one file target.
type FileAction struct {
	// Href opens the file on the serving daemon (its file view); empty
	// when the daemon would refuse it, as for a path outside the session
	// root, which the menu then offers to copy only.
	Href string
	// Rel is the path relative to the session root, with forward slashes;
	// empty outside the root.
	Rel string
	// Abs is the absolute path.
	Abs string
	// Image marks an image file the page may hand the host's native image
	// app (data-img).
	Image bool
	// Outside marks an image outside the session root whose Href only some
	// viewers may load (data-out; View.OutsideImage).
	Outside bool
}

// TopicView is one topic block.
type TopicView struct {
	counts *streamCounts

	// Name is the topic's key (its stem, else its label), which page-to-lead
	// lines carry (data-topic) so the lead can address the topic with it;
	// Label is the name the page shows.
	Name, Label string
	Anchor      string
	// OrderSeq is the durable creation/reopen entry ID; OrderMs is its UTC
	// time in Unix milliseconds, independent of mutable recency metadata.
	OrderSeq     int
	OrderMs      int64
	Dependencies []DependencyView
	WaitingReady bool
	// WaitingDropped is set whenever any waiting target is a dropped ticket,
	// ready or not; consumers (page.tmpl, waitingSummary) pair it with
	// WaitingReady, so it only changes the rendering of a ready wait.
	WaitingDropped bool
	Waiters        []DependencyView
	// Doc is the topic's body, markdown with inline HTML written as is; empty
	// when it has none. It renders above the items: open unless the topic is
	// closed.
	Doc string
	// DocMarks are the change marks of the body's latest edit, in the block
	// numbering of bodyUnits.
	DocMarks []BlockMark
	// BodyUpdatedAt is the locally validated actual body mutation time,
	// shared by the body metadata and both gutter render paths. Empty means unknown;
	// ChangedAt alone (possibly a legacy backfill) never supplies this value.
	BodyUpdatedAt string
	// DocStale marks the body's change marks as no longer fresh: an item of
	// the topic changed after the body's latest edit (Item.Changed above
	// the body's Changed; a recap change does not count). The marks stay,
	// dimmed, until the next body edit.
	DocStale bool
	// Recap is the topic's stored recap (<wb:topic recap="...">), rendered
	// by the item block-field rule; empty when it has none. It wins over
	// Head as the topic's summary line (Summary). Without a Head it shows at
	// the top of the topic, above the
	// body, while the topic is open (RecapOpen), and folds
	// with the body once the topic is closed (RecapFolded). RecapAt,
	// RecapMs, and RecapClock are its update time as UpdatedAt, UpdatedMs,
	// and UpdatedClock are the topic's; RecapStamp is its local date and
	// time, the time's hover title.
	Recap      string
	RecapAt    string
	RecapMs    int64
	RecapClock string
	RecapStamp string
	// LatestAgent remains log-only for latest-log arrival highlighting.
	LatestAgent *Entry
	// LatestMessageEntry is the canonical durable target for latest-message navigation.
	// Empty means the topic has no renderable entry.
	LatestMessageEntry string
	// Head supplies the newest agent log or panel recap for every summary.
	// Recap remains a read-only fallback for unconverted legacy views.
	Head *Entry
	// Stream/Older retain the complete, internally chunked entry projection
	// (Older nearest first). Timeline selects anchors across these chunks;
	// PanelRecaps lists latest distinct panels for header counts and references.
	Stream      EntryPage
	Older       []EntryPage
	PanelRecaps []EntryView
	// deferredPanelIDs carries deferred-topic panel IDs from f.Stream.Panels
	// when ViewInput.SkipDeferredContent skips streamViewFacts, keeping
	// pageDataBase's panelOnPage set identical for board_node_keys hashing.
	deferredPanelIDs []string
	// Timeline carries live anchors and inert gaps over the complete stream.
	Timeline []timelinePart
	// Asks are the open asks in creation order, stacked at the
	// bottom of the topic after the history (the timeline keeps only their
	// ask-time lines).
	Asks []askGroup
	// Policy and Acks are the topic's items waiting on the user; they never
	// collapse.
	Policy []ItemView
	Acks   []ItemView
	// Checks are the topic's check items, open, answered, or assumed, in the
	// order they were added: the check list under the recap, where an
	// answered or assumed check stays, locked, instead of moving to the
	// settled items. A withdrawn or superseded check is a settled item like
	// any other. In a closed topic the list folds with the settled items.
	Checks []ItemView
	// Expanded holds settled items shown inside the block (an assumed item
	// among them, ordered by its settle order like the rest): the topic's
	// share of the most recent settled items board-wide. Newest first.
	Expanded []ItemView
	// Collapsed holds every other settled item, behind the topic's settled
	// count chip. Newest first.
	Collapsed []ItemView
	// Quiet marks a block with nothing waiting, nothing expanded, and no body
	// or recap showing; it collapses to one title line (and a closed body's
	// fold).
	Quiet bool
	// State and StateDiagnostic project authoritative topic-state history;
	// ordinary legacy absence leaves both nil.
	State           *TopicState
	StateDiagnostic *StateDiagnostic
	// Closed marks a topic the lead closed.
	Closed bool
	// RubberStamp marks an open topic the user put on rubber-stamp, as stored
	// (ViewInput.RubberStamps). A closed topic never carries it.
	RubberStamp bool
	// UpdatedAt is the topic's latest change, the newest change time among
	// its items, body, recap, and stream entries (logs, panels, and the
	// system events of closes, reopens, item and content changes) (RFC 3339,
	// UTC), empty when none has one. Label and tickets are metadata and do
	// not count. UpdatedMs
	// is the same instant in Unix milliseconds for the page script, and
	// UpdatedClock its local HH:MM.
	UpdatedAt    string
	UpdatedStamp string
	UpdatedMs    int64
	UpdatedClock string
	// Tickets are the topic's linked tickets, in the order the lead wrote
	// them, each with the status ViewInput.Tickets resolved at render time.
	// The bar shows them as one ticket icon whose popover lists each stem.
	RelatedTopics []TopicRelation
	Agents        []AgentBadge
	Tickets       []TicketBadge
	// Live retains the legacy ticket-derived work marker: at least one linked
	// actionable ticket still idea, todo, or ready. The board renders no glow
	// for it; this is non-visible view metadata.
	Live bool
	// HasOpenTickets reports whether at least one linked ticket is open
	// (idea, todo, or ready) and belongs to a non-research category.
	HasOpenTickets bool
}

// Linked ticket statuses: a ticket's status directory, or TicketUnknown for
// a stem the resolver does not find.
const (
	TicketIdea    = "idea"
	TicketTodo    = "todo"
	TicketReady   = "ready"
	TicketDone    = "done"
	TicketDropped = "dropped"
	TicketUnknown = "unknown"
)

// liveCategories are the actionable ticket categories (a stem's second
// segment) that set the legacy Live view metadata. Research and epic tickets
// retain resolved metadata without setting Live.
var liveCategories = []string{"feat", "bug", "refactor", "chore"}

// TicketResolver resolves a linked ticket stem to its status: the status
// directory that holds it (TicketIdea, TicketTodo, TicketReady, TicketDone,
// or TicketDropped), false when none does. The host supplies it; this
// package never reads a ticket tree.
type TicketResolver interface {
	TicketStatus(stem string) (status string, ok bool)
}

// TicketLeaseResolver is a TicketResolver extension that reports whether a
// ticket's work has started, for WaitingReadyUnstartedWarning. started is
// true when the host's ticket index holds an active lease on the stem or
// the ticket is already closed on origin. known is false when the host has
// no readable ticket index (a plain folder, an index-absent, unreadable or
// partially read project); the warning then falls back to the board's own
// evidence, an open implementing topic linked to the stem. Hosts call it
// outside every board lock; it must still be bounded, read-only and
// fail-open.
type TicketLeaseResolver interface {
	TicketResolver
	TicketStarted(stem string) (started, known bool)
}

// TicketBadge is one linked ticket as a topic bar shows it.
type TicketBadge struct {
	// Stem is the full stem; Name is the stem without its date prefix, the
	// badge's text.
	Stem, Name string
	// Status is the resolved status, TicketUnknown when the resolver does
	// not find the stem (or the view has no resolver).
	Status string
}

// Open reports whether the badge's ticket is still in idea, todo, or ready;
// the ticket popover groups those statuses as open.
func (b TicketBadge) Open() bool {
	switch b.Status {
	case TicketIdea, TicketTodo, TicketReady:
		return true
	}
	return false
}

// live reports whether the badge's ticket is open work of an actionable
// category.
func (b TicketBadge) live() bool {
	if !b.Open() {
		return false
	}
	parts := strings.SplitN(b.Name, "-", 2)
	return slices.Contains(liveCategories, parts[0])
}

// isOpenNonResearch reports whether the badge's ticket is open (idea, todo,
// or ready) and its category (first segment of Name / second segment of Stem)
// is not "research".
func (b TicketBadge) isOpenNonResearch() bool {
	if !b.Open() {
		return false
	}
	name := b.Name
	if name == "" {
		if _, rest, cut := strings.Cut(b.Stem, "-"); cut {
			name = rest
		}
	}
	cat, _, _ := strings.Cut(name, "-")
	return cat != "research"
}

// ticketBadges resolves stems through resolve (nil resolves none), caching
// each stem's status in seen across the view's topics.
func ticketBadges(stems []string, resolve TicketResolver, seen map[string]string) []TicketBadge {
	var out []TicketBadge
	for _, stem := range stems {
		status, ok := seen[stem]
		if !ok {
			status = TicketUnknown
			if resolve != nil {
				if s, found := resolve.TicketStatus(stem); found && slices.Contains([]string{TicketIdea, TicketTodo, TicketReady, TicketDone, TicketDropped}, s) {
					status = s
				}
			}
			seen[stem] = status
		}
		name := stem
		if _, rest, cut := strings.Cut(stem, "-"); cut {
			name = rest
		}
		out = append(out, TicketBadge{Stem: stem, Name: name, Status: status})
	}
	return out
}

// HeadSummary reports whether the topic's head carries its summary line: a
// topic with a latest agent line or panel recap. The line's text is
// Summary, which prefers the stored topic recap (TopicRecap).
func (t TopicView) HeadSummary() bool {
	return t.Head != nil
}

// TopicRecap reports whether the topic's summary text is its stored topic
// recap (<wb:topic recap="...">) rather than the fallback of the latest log
// line or panel recap (Head). A frontend rendering a topic recap bar reads
// Summary for the text and this for its provenance.
func (t TopicView) TopicRecap() bool { return t.Recap != "" }

// SummaryHead is the entry Summary's text came from: Head while the topic
// has no stored recap, nil when the stored recap wins (its time is RecapAt).
func (t TopicView) SummaryHead() *Entry {
	if t.Recap != "" {
		return nil
	}
	return t.Head
}

// LegacyRecapOpen reports whether an open topic shows an unconverted legacy
// recap, as a card under the head: it has no log or panel summary in the head.
func (t TopicView) LegacyRecapOpen() bool { return t.RecapOpen() && t.Head == nil }

// DocOpen reports whether the topic's body renders open.
func (t TopicView) DocOpen() bool {
	return t.Doc != "" && !t.Closed
}

// RecapOpen reports whether the recap shows at the top of the topic: it has
// one and is open.
func (t TopicView) RecapOpen() bool { return t.Summary() != "" && !t.Closed }

// Summary is the topic's summary line: its stored topic recap when it has
// one, else the latest log or panel recap (Head).
func (t TopicView) Summary() string {
	if t.Recap != "" {
		return t.Recap
	}
	if t.Head != nil {
		return t.Head.Summary()
	}
	return ""
}

// RecapFolded reports whether the recap folds with the body: it has one and
// is closed.
func (t TopicView) RecapFolded() bool { return t.Head == nil && t.Recap != "" && t.Closed }

// HasFold reports whether the topic renders the body's fold: it has a body,
// or a recap folded into it.
func (t TopicView) HasFold() bool { return t.Doc != "" || t.RecapFolded() }

// SettledCount is the topic's settled total, the count chip's number; a
// closed topic's checks fold with its settled items and count among them.
func (t TopicView) SettledCount() int {
	n := len(t.Expanded) + len(t.Collapsed)
	if t.Closed {
		n += len(t.Checks)
	}
	return n
}

// ChecksShown reports whether the topic has open checks while open.
func (t TopicView) ChecksShown() bool {
	return !t.Closed && t.OpenChecks() > 0
}

// OpenChecks counts the topic's checks still waiting on the user.
func (t TopicView) OpenChecks() int {
	n := 0
	for _, c := range t.Checks {
		if c.Status == StatusOpen {
			n++
		}
	}
	return n
}

// AnsweredChecks counts the topic's checks the user answered, or the lead
// assumed an answer for: the check list's progress count.
func (t TopicView) AnsweredChecks() int { return len(t.Checks) - t.OpenChecks() }

// AskCount is the topic bar's amber "answer needed" count: its open policy
// items and open checks.
func (t TopicView) AskCount() int { return len(t.Policy) + t.OpenChecks() }

// UnheldAskCount is the topic's open policy and open check items excluding
// daemon-held items (used for board/rail header pending counts while AskCount
// and waiting keep counting held items).
func (t TopicView) UnheldAskCount() int {
	n := 0
	for _, it := range t.Policy {
		if !it.Held {
			n++
		}
	}
	for _, c := range t.Checks {
		if c.Status == StatusOpen && !c.Held {
			n++
		}
	}
	return n
}

// UnheldAckCount counts acknowledgement items outside the held group.
func (t TopicView) UnheldAckCount() int {
	n := 0
	for _, it := range t.Acks {
		if !it.Held {
			n++
		}
	}
	return n
}

// HeldAskCount is the topic's daemon-held open policy and open check items.
func (t TopicView) HeldAskCount() int { return t.AskCount() - t.UnheldAskCount() }

// waiting reports whether anything in the topic waits on the user.
func (t TopicView) waiting() bool { return t.AskCount() > 0 || len(t.Acks) > 0 }

// ItemView is one item as a page shows it.
type ItemView struct {
	ID    int
	Label string // (nn)
	Class string
	// Status is the store status.
	Status    string
	Held      bool
	Title     string
	Options   []OptionView
	RecLetter string // recommended option letter, empty when none
	RecText   string // the recommendation's reason, may be empty
	Rationale string
	Answer    string
	// AnswerLetter and AnswerText split a policy answer into its option
	// letter and the rest.
	AnswerLetter            string
	AnswerText              string
	AnswerQuote             string
	AnsweredAt              string
	CommentReasked          string
	AnswerClock, ReaskClock *clockView
	// Links are the item's link strings; a page resolves their authored
	// references as it does the other lead-authored text.
	Links []string
}

// OptionView is one lettered policy option.
type OptionView struct {
	Letter      string
	Text        string
	Recommended bool
	// Picked marks the option a settled or assumed answer chose.
	Picked bool
}

// Panel is one collapsible auxiliary section supplied by a section provider.
type Panel struct {
	// ID is stable across renders; the full page keys its open state on it.
	ID    string
	Title string
	// Icon names a sprite symbol the templates ship (for example "todo",
	// "list").
	Icon  string
	Count string
	Rows  []PanelRow
	// Folded rows render after Rows behind a closed "done N" fold.
	Folded []PanelRow
	// Lanes render before Rows as kanban lanes: side by side when the panel
	// is wide enough, stacked otherwise. A lane's rows render as cards.
	Lanes []PanelLane
	// Tree renders after Rows as foldable nodes, one root each (see
	// JSONTree).
	Tree []TreeNode
}

// PanelLane is one kanban lane of a panel: a header and a vertical stack of
// cards.
type PanelLane struct {
	Name string
	// Count is the lane's card count chip; Note is a short muted remark
	// after it (for example that the lane lists only the latest cards).
	Count string
	Note  string
	// Rows render as cards: Label is the small chip, Text the clamped title,
	// Sub the muted second line, and Link or Path as for a plain row.
	Rows []PanelRow
}

// PanelRow is one line of a panel.
type PanelRow struct {
	// State is a short state token the templates style (for example
	// "done", "wip", "pending"); empty for none.
	State string
	Label string
	Text  string
	// Link, when set, makes Text a link; empty for none.
	Link string
	// Path is the row's file as text, shown after Text when the row has no
	// Link: a served page lists a ticket by its repo-relative path instead
	// of linking it. A card shows it as a tooltip rather than as body text.
	Path string
	// Action, set by BuildView on a page with link actions (FileActions and
	// FileText) for a row with a Path, makes Text the served page's file
	// action link, titled with Path; the zero value leaves Path as above.
	Action FileAction
	// Sub is a card's muted second line; plain rows ignore it.
	Sub string
}

// IsAction reports whether the row's Text renders as a file action link.
func (r PanelRow) IsAction() bool { return r.Action.Href != "" || r.Action.Abs != "" }

// withActions returns panels with each row's Path resolved through
// FileActions into the row's Action, the way fileTarget resolves a markdown
// file target (including its daemon-path check on the href). The input is
// left as it was.
func withActions(panels []Panel, fileActions func(string) FileAction) []Panel {
	row := func(r PanelRow) PanelRow {
		if r.Path != "" && r.Link == "" {
			r.Action = fileActions(r.Path)
			if !daemonPath(r.Action.Href) {
				r.Action.Href = ""
			}
		}
		return r
	}
	rows := func(in []PanelRow) []PanelRow {
		if in == nil {
			return nil
		}
		out := make([]PanelRow, len(in))
		for i, r := range in {
			out[i] = row(r)
		}
		return out
	}
	out := make([]Panel, len(panels))
	for i, p := range panels {
		p.Rows, p.Folded = rows(p.Rows), rows(p.Folded)
		if p.Lanes != nil {
			lanes := make([]PanelLane, len(p.Lanes))
			for j, l := range p.Lanes {
				l.Rows = rows(l.Rows)
				lanes[j] = l
			}
			p.Lanes = lanes
		}
		out[i] = p
	}
	return out
}

package wswhiteboard

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HistoryWindow chunks the complete entry projection internally. The public
// timeline selects anchors across all chunks and ships the rest as inert gaps.
const HistoryWindow = 50

// EntryView is an immutable entry with display-only disclosure and clock data.
// Ms is At in Unix milliseconds for the hover's relative time. Current marks
// the topic's latest agent line, the current-state line; it folds like every
// other log ((8405)). Open marks a latest panel version of an open topic: every
// such version defaults open ((8291), no latest-three cap). Every panel version
// renders at its own write position: Version counts from 1 in write order up
// to Of, an earlier (Historical) version links to its panel's Newest version,
// and each version to its Prior one. BoundName is the panel's topic-local
// name, which legacy id-only reposts do not repeat.
type EntryView struct {
	Entry
	Clock, Stamp  string
	Ms            int64
	Open          bool
	Historical    bool
	Current       bool
	Version, Of   int
	Newest, Prior VersionRef
	BoundName     string
	Diff          *panelDiff
	// PairedReply is the immutable reply embedded at this panel version.
	PairedReply *EntryView
	// ReplyPanel/ReplyEntry are display-resolved chip targets, with stored fallback.
	ReplyPanel, ReplyEntry string
	// Item is the current settled item projected at its recorded transition.
	// It is display-only; Entry and durable item/event records stay unchanged.
	Item *ItemView
}

// VersionRef names one panel version for a link: its entry ID, 1-based
// version number and clock.
type VersionRef struct {
	ID, Clock string
	At, Stamp string
	Ms        int64
	Version   int
}

// Label is the version as its links show it: "v2 · 09:55", or "v2" when the
// version has no recorded time.
func (r VersionRef) Label() string {
	if r.Clock == "" {
		return fmt.Sprintf("v%d", r.Version)
	}
	return fmt.Sprintf("v%d · %s", r.Version, r.Clock)
}

// VersionLabel labels this panel version like VersionRef.Label.
func (e EntryView) VersionLabel() string {
	return VersionRef{ID: e.ID, Clock: e.Clock, Version: e.Version}.Label()
}

// HasBody keeps a deletion-only comparison available for an emptied panel
// and ensures mockup snapshot panels always render their body slot.
func (e EntryView) HasBody() bool { return e.Text != "" || e.Diff != nil || e.Mockup != nil }

// panelEventPattern matches the system event every panel post appends. The
// panel row itself shows that post, so the history leaves the event out; the
// store and query keep it.
var panelEventPattern = regexp.MustCompile(`^Panel \[p[1-9][0-9]*\]\(#p[1-9][0-9]*\) (?:added|re-posted): `)

func panelEvent(e Entry) bool {
	return e.Kind == EntrySystem && e.ItemID == 0 && panelEventPattern.MatchString(e.Text)
}

// OwnerAnswer includes actual owner input (a choice or a comment), never
// the lead's assumption. Both reuse attributed system entries.
func (e EntryView) OwnerAnswer() bool {
	prefix := fmt.Sprintf("Item {{%d}} ", e.ItemID)
	return e.Kind == EntrySystem && e.ItemID > 0 && (strings.HasPrefix(e.Text, prefix+"answered [") || strings.HasPrefix(e.Text, prefix+"user commented ["))
}

// EntryRun folds only adjacent eligible entries (Fold Bar B), never a panel
// or reply.
type EntryRun struct {
	Entry   EntryView
	Systems []EntryView
}

// EntryPage is one chronological page. Older pages are inert until loaded.
type EntryPage struct {
	Runs  []EntryRun
	Count int
}

// StreamRow is one row of a log run: a shown line (Entry), or a contiguous
// Fold Bar B range (Systems) of logs and system events. Members, when set,
// are the timeline rows behind Systems (timelineRow.Members), rendered with
// their own ask, answer or entry templates inside the fold.
type StreamRow struct {
	Entry   EntryView
	Systems []EntryView
	Members []timelineRow
}

// Logs counts the fold's actual logs; Sys counts its other events.
func (r StreamRow) Logs() int {
	n := 0
	for _, e := range r.Systems {
		if e.IsLog() {
			n++
		}
	}
	return n
}

func (r StreamRow) Sys() int { return len(r.Systems) - r.Logs() }

// SingleSystem reports a fold holding exactly one non-log (system) event.
func (r StreamRow) SingleSystem() bool { return len(r.Systems) == 1 && !r.Systems[0].IsLog() }

// foldEligible is the 1-line event fold rule ((7595)=a): every log and every
// system event folds by default. (8401) supersedes Fold Bar B's (2956)
// owner-answer and owner-settled (answered/commented) exclusions, and (8405)
// folds the Current latest log and ask-time lines as well, so the old
// latest-three log rule is gone. Replies and panels never fold, nor does an
// agent entry of an unknown future role. Open ask cards still stack at the
// topic bottom; only their history lines fold.
func foldEligible(e EntryView) bool {
	return e.IsLog() || e.Kind == EntrySystem
}

func (r StreamRow) entries() []EntryView {
	if len(r.Systems) > 0 {
		return r.Systems
	}
	return []EntryView{r.Entry}
}

// Owner reports a row holding an owner answer.
func (r StreamRow) Owner() bool {
	for _, e := range r.entries() {
		if e.OwnerAnswer() {
			return true
		}
	}
	return false
}

// Range is the row's first and last clock, or one clock when they match.
func (r StreamRow) Range() string { return clockRange(r.entries()) }

// StreamSegment is a latest panel card, or the log run between two panels,
// every row of it shown.
type StreamSegment struct {
	Panel EntryView
	Rows  []StreamRow
}

// IsPanel reports a panel card segment.
func (s StreamSegment) IsPanel() bool { return s.Panel.ID != "" }

func clockRange(entries []EntryView) string {
	if len(entries) == 0 {
		return ""
	}
	first, last := entries[0].Clock, entries[len(entries)-1].Clock
	if first == last {
		return first
	}
	return first + "–" + last
}

// Segments lays the page out as one chronological stream: each panel version
// a card at its own write position, the log lines between two panels one
// run, every line shown. A Systems run stays one fold, owner answers
// included ((8401)).
func (p EntryPage) Segments() []StreamSegment {
	var out []StreamSegment
	var rows []StreamRow
	flush := func() {
		if len(rows) == 0 {
			return
		}
		out = append(out, StreamSegment{Rows: rows})
		rows = nil
	}
	for _, run := range p.Runs {
		switch {
		case len(run.Systems) > 0:
			if n := len(rows); n > 0 && len(rows[n-1].Systems) > 0 {
				rows[n-1].Systems = append(rows[n-1].Systems, run.Systems...)
			} else {
				rows = append(rows, StreamRow{Systems: slices.Clone(run.Systems)})
			}
		case run.Entry.Item != nil:
			flush()
			out = append(out, StreamSegment{Rows: []StreamRow{{Entry: run.Entry}}})
		case run.Entry.Kind == EntryPanel:
			flush()
			out = append(out, StreamSegment{Panel: run.Entry})
		default:
			rows = append(rows, StreamRow{Entry: run.Entry})
		}
	}
	flush()
	return out
}

// StreamTotal counts the topic's entries across every history page.
type streamCounts struct{ Total, Lines, Versions int }

func (t TopicView) StreamTotal() int {
	if t.counts != nil {
		return t.counts.Total
	}
	n := t.Stream.Count
	for _, page := range t.Older {
		n += page.Count
	}
	return n
}

// StreamLines counts the topic's log entries, agent lines and system events.
func (t TopicView) StreamLines() int {
	if t.counts != nil {
		return t.counts.Lines
	}
	n := 0
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, run := range page.Runs {
			if len(run.Systems) > 0 {
				n += len(run.Systems)
			} else if run.Entry.Kind != EntryPanel {
				n++
			}
		}
	}
	return n
}

// PanelVersions counts the topic's panel versions across every history page.
func (t TopicView) PanelVersions() int {
	if t.counts != nil {
		return t.counts.Versions
	}
	n := 0
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, run := range page.Runs {
			if len(run.Systems) == 0 && run.Entry.Kind == EntryPanel {
				n++
			}
		}
	}
	return n
}

func streamView(doc TopicDoc, closed bool, loc *time.Location, items []ItemView) (latest []EntryView, stream EntryPage, older []EntryPage) {
	if loc == nil {
		loc = time.Local
	}
	facts := collectStreamFacts(doc)
	for _, item := range items {
		for _, e := range doc.Entries {
			if renderableEntry(e) && historyTransition(EntryView{Entry: e}, item) {
				facts.Transitions[item.ID] = e.ID
			}
		}
	}
	return streamViewFacts(doc, closed, loc, items, facts)
}

func streamViewFacts(doc TopicDoc, closed bool, loc *time.Location, items []ItemView, facts streamFacts) (latest []EntryView, stream EntryPage, older []EntryPage) {
	if loc == nil {
		loc = time.Local
	}
	var hidden map[string]bool
	if len(facts.Replies) > 0 || len(facts.Embeds) > 0 {
		hidden = pairedReplies(facts)
	}
	var entries map[string]Entry
	for _, replyID := range facts.Embeds {
		if replyID != "" {
			if entries == nil {
				entries = make(map[string]Entry, len(facts.Embeds))
			}
			entries[replyID] = Entry{}
		}
	}
	var priors map[string]Entry
	if len(facts.Panels) > 0 {
		for _, panel := range facts.Panels {
			if m, ok := facts.Versions[panel.Latest.ID]; ok && m.Prior.ID != "" {
				if priors == nil {
					priors = make(map[string]Entry, len(facts.Panels))
				}
				priors[m.Prior.ID] = Entry{}
			}
		}
	}
	if len(entries) > 0 || len(priors) > 0 {
		for i := range doc.Entries {
			e := &doc.Entries[i]
			if e.ID == "" {
				continue
			}
			if len(entries) > 0 {
				if _, want := entries[e.ID]; want {
					entries[e.ID] = *e
				}
			}
			if len(priors) > 0 && e.Kind == EntryPanel {
				if _, want := priors[e.ID]; want {
					priors[e.ID] = *e
				}
			}
		}
	}
	viewOf := func(e Entry) EntryView {
		v := EntryView{Entry: e}
		// Older writers included the result in the close event. Hide it only
		// in the presentation copy; the stored event remains immutable.
		if e.Kind == EntrySystem && !e.Imported && e.ItemID == 0 {
			switch {
			case strings.HasPrefix(e.Text, "Topic closed: "):
				v.Text = "Topic closed."
				if r, code := parseTopicState(e); code == "" && r.Op == "reset" && r.Run != nil {
					v.Text += "; " + stateTransitionText(r)
				}
			case strings.HasPrefix(e.Text, "Topic close result updated: "):
				v.Text = "Topic closed."
			}
		}
		if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
			v.Clock, v.Stamp, v.Ms = at.In(loc).Format("15:04"), at.In(loc).Format("2006-01-02 15:04"), at.UnixMilli()
		}
		return v
	}
	all := make([]EntryView, 0, len(doc.Entries))
	for _, e := range doc.Entries {
		if !renderableEntry(e) || hidden[e.ID] {
			continue
		}
		v := viewOf(e)
		if e.IsReply() {
			v.ReplyPanel, v.ReplyEntry = e.ForPanel, e.ForEntry
			if target, ok := facts.Replies[e.ID]; ok {
				v.ReplyPanel, v.ReplyEntry = target.Panel, target.Entry
			}
		}
		if e.Kind == EntryPanel {
			if reply, ok := entries[facts.Embeds[e.ID]]; ok && reply.IsReply() {
				embedded := viewOf(reply)
				v.PairedReply = &embedded
			}
			m := facts.Versions[e.ID]
			panel := facts.Panels[e.PanelID]
			v.Historical = panel.Latest.ID != e.ID
			v.Of, v.BoundName = panel.Count, panel.Name
			v.Version = m.Version
			v.Prior = versionRef(m.Prior, m.Version-1, loc)
			v.Newest = versionRef(panel.Latest, panel.Count, loc)
			if old, ok := priors[m.Prior.ID]; !v.Historical && ok && old.ID != "" && e.Mockup == nil && old.Mockup == nil {
				v.Diff = diffPanelMemoized(old, e)
			}
			if !v.Historical {
				if latest == nil {
					latest = make([]EntryView, 0, len(facts.Panels))
				}
				latest = append(latest, v)
			}
		}
		all = append(all, v)
	}
	// Every latest panel version of an open topic defaults open ((8291), the
	// 08:06 KST no-auto-collapse directive; (8406) supersedes f057d07aa2's
	// latest-three rule). An earlier version never auto-opens, and a closed
	// topic opens none.
	current, hasCurrent := facts.LatestAgent, facts.LatestAgent != nil
	for i := range all {
		all[i].Open = !closed && all[i].Kind == EntryPanel && !all[i].Historical
		all[i].Current = hasCurrent && all[i].Kind == EntryAgent && all[i].ID == current.ID
	}
	all = projectHistoryItemsFacts(all, items, facts.Transitions)
	page := func(entries []EntryView) EntryPage {
		out := EntryPage{Count: len(entries)}
		if len(entries) == 0 {
			return out
		}
		runs := 0
		inSys := false
		for i := range entries {
			if entries[i].Kind == EntrySystem && entries[i].Item == nil {
				if !inSys {
					runs++
					inSys = true
				}
			} else {
				runs++
				inSys = false
			}
		}
		out.Runs = make([]EntryRun, 0, runs)
		for i := 0; i < len(entries); {
			if entries[i].Kind == EntrySystem && entries[i].Item == nil {
				j := i + 1
				for j < len(entries) && entries[j].Kind == EntrySystem && entries[j].Item == nil {
					j++
				}
				sys := make([]EntryView, j-i)
				copy(sys, entries[i:j])
				out.Runs = append(out.Runs, EntryRun{Systems: sys})
				i = j
			} else {
				out.Runs = append(out.Runs, EntryRun{Entry: entries[i]})
				i++
			}
		}
		return out
	}
	start := max(0, len(all)-HistoryWindow)
	stream = page(all[start:])
	// Nearest older page first, so loading prepends one page without reversal.
	if start > 0 {
		older = make([]EntryPage, 0, (start+HistoryWindow-1)/HistoryWindow)
	}
	for end := start; end > 0; {
		from := max(0, end-HistoryWindow)
		older = append(older, page(all[from:end]))
		end = from
	}
	return latest, stream, older
}

// CommentQuote decodes the server-written immutable comment event.
func (e EntryView) CommentQuote() string {
	prefix := fmt.Sprintf("Item {{%d}} user commented [", e.ItemID)
	if e.Kind != EntrySystem || e.ItemID <= 0 || !strings.HasPrefix(e.Text, prefix) {
		return ""
	}
	_, quoted, ok := strings.Cut(e.Text, "; owner quote: ")
	if !ok {
		return ""
	}
	quote, err := strconv.Unquote(quoted)
	if err != nil {
		return ""
	}
	return quote
}

// ReferenceSource projects only the producer-owned part of a system event.
func (e EntryView) ReferenceSource() string { return EntryReferenceSource(e.Entry) }

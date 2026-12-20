// Package wswhiteboard is the session whiteboard: the item store a lead
// session keeps in its state record, the validation and application of a
// whiteboard.update command string, the read-only query, the view model both pages
// render from, and the page templates. It does no file I/O of its own; the
// MCP layer owns persistence, the rendered files, and their lifecycle.
package wswhiteboard

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Item classes, the workflow manual's asking classes. A check is a gate, not
// a decision: a request that the user look at, verify, or confirm a finished
// artifact. The page lists a topic's checks under its recap, each answered on its own
// (ok, no, or a note), and counts an open one with the open policy items.
const (
	ClassPolicy    = "policy"
	ClassTechnical = "technical"
	ClassAnnounced = "announced"
	ClassCheck     = "check"
)

// Item statuses. Answered, withdrawn, and superseded items are settled; open
// items still wait on the user. An assumed item carries the lead's reading of
// a vague reply: it takes a settle order and the page shows it among the
// settled items, but it is not IsSettled, so archive eviction never drops it
// and the user's later words still land on its ID. A commented policy item
// likewise rotates without eviction, but records user input without a choice.
const (
	StatusOpen       = "open"
	StatusAnswered   = "answered"
	StatusAssumed    = "assumed"
	StatusCommented  = "commented"
	StatusWithdrawn  = "withdrawn"
	StatusSuperseded = "superseded"
)

const (
	// ExpandedSettled is how many of the most recently settled items render
	// expanded inside their topic blocks, counted board-wide.
	ExpandedSettled = 10
	// ArchiveCap bounds the settled items a session keeps; the oldest settled
	// item is evicted first and is no longer queryable.
	ArchiveCap = 500
)

var (
	classValues       = []string{ClassPolicy, ClassTechnical, ClassAnnounced, ClassCheck}
	statusValues      = []string{StatusOpen, StatusAnswered, StatusAssumed, StatusCommented, StatusWithdrawn, StatusSuperseded}
	patchStatusValues = []string{StatusOpen, StatusWithdrawn, StatusSuperseded}
	// fullDocumentPattern detects a whole HTML document where a topic body
	// takes markdown with inline HTML; fullDocument applies it to the raw
	// HTML only.
	fullDocumentPattern = regexp.MustCompile(`(?i)<!doctype|<html[\s>]`)
	// docParser parses a topic body as renderDoc's pipeline does (default
	// block and inline parsers, raw HTML on, tables, strikethrough, task lists, footnotes, math).
	docParser = goldmark.New(
		goldmark.WithExtensions(extension.Table, DoubleTildeStrikethrough, extension.TaskList, extension.Footnote),
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(documentBlockParsers()...),
			parser.WithInlineParsers(append(parser.DefaultInlineParsers(), util.Prioritized(mathInlineParser{}, 150))...),
			parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
		)),
	).Parser()
)

// fullDocument reports whether a topic body carries a whole HTML document:
// a <!DOCTYPE or <html in its raw HTML (an HTML block or inline raw HTML).
// Text inside a code span or fence that only mentions one is not raw HTML,
// so a body that explains HTML is accepted.
func fullDocument(content string) bool {
	if !fullDocumentPattern.MatchString(content) {
		return false
	}
	src := []byte(content)
	found := false
	_ = ast.Walk(docParser.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var raw bytes.Buffer
		switch n := n.(type) {
		case *ast.HTMLBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				seg := n.Lines().At(i)
				raw.Write(seg.Value(src))
			}
			if n.HasClosure() {
				raw.Write(n.ClosureLine.Value(src))
			}
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				seg := n.Segments.At(i)
				raw.Write(seg.Value(src))
			}
		default:
			return ast.WalkContinue, nil
		}
		if fullDocumentPattern.Match(raw.Bytes()) {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkSkipChildren, nil
	})
	return found
}

// Item is one asked item on the board.
type Item struct {
	ID             int      `json:"id"`
	Class          string   `json:"class"`
	Topic          string   `json:"topic"`
	Title          string   `json:"title"`
	Options        []string `json:"options,omitempty"`
	Recommendation string   `json:"recommendation,omitempty"`
	Rationale      string   `json:"rationale,omitempty"`
	Status         string   `json:"status"`
	Answer         string   `json:"answer,omitempty"`
	AnswerQuote    string   `json:"answer_quote,omitempty"`
	AnsweredAt     string   `json:"answered_at,omitempty"`
	Links          []string `json:"links,omitempty"`
	// Changed is the render sequence of the update that last changed the item.
	Changed int `json:"changed"`
	// ChangedAt is the wall-clock time (RFC 3339) of that update, which the
	// stale-topic nudge ages topics by; see stampChanges for a store written
	// before the field.
	ChangedAt string `json:"changed_at,omitempty"`
	// Settled is the item's settle order (a board-wide counter), zero while
	// the item is open. Rotation and archive eviction order by it, never by
	// time.
	Settled int `json:"settled,omitempty"`
	// ReaskedAt is the wall-clock time (RFC 3339, millisecond precision) of
	// the item's latest re-ask: a patch that changed its title, class, or
	// options and left it open, or set it back to open from settled or
	// assumed. Empty when it was never re-asked. The dashboard drops sent
	// marks older than it (ReaskTimes).
	ReaskedAt string `json:"reasked_at,omitempty"`
	// Asked is the render sequence of the update that last asked the item:
	// its add or its latest re-ask (the patches that stamp ReaskedAt). Zero
	// on an item stored before the field. The view ranks topics that rose in
	// the same update by it (bumpRank).
	Asked int `json:"asked,omitempty"`
}

// reaskLayout is ReaskedAt's format: RFC 3339 with milliseconds, the
// precision of the dashboard inbox's send times it is compared with.
const reaskLayout = "2006-01-02T15:04:05.000Z07:00"

// OpenAskCount is the number of open policy and check items, the amber
// "answer needed" count the full page's header shows (pageData.CountPolicy):
// every such item renders, since a topic that waits on one is never cut by
// the closed-topic cap. A nil state has none.
func (s *State) OpenAskCount() int {
	return s.OpenAskCountExcluding(nil)
}

func makeHeldSet(held []int) map[int]bool {
	if len(held) == 0 {
		return nil
	}
	heldSet := make(map[int]bool, len(held))
	for _, id := range held {
		heldSet[id] = true
	}
	return heldSet
}

// OpenAskCountExcluding is the number of open policy and check items not in
// held. A nil state has none.
func (s *State) OpenAskCountExcluding(held []int) int {
	if s == nil || len(s.Items) == 0 {
		return 0
	}
	heldSet := makeHeldSet(held)
	n := 0
	for _, item := range s.Items {
		if item.Status == StatusOpen && (item.Class == ClassPolicy || item.Class == ClassCheck) && !heldSet[item.ID] {
			n++
		}
	}
	return n
}

// OpenAskIDs is the space-separated set of open policy/check item IDs for
// the dashboard rail. It uses the already-read state, never board files.
// A nil state has none.
func (s *State) OpenAskIDs() string {
	if s == nil {
		return ""
	}
	var ids []int
	for _, item := range s.Items {
		if item.Status == StatusOpen && (item.Class == ClassPolicy || item.Class == ClassCheck) {
			ids = append(ids, item.ID)
		}
	}
	sort.Ints(ids)
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.Itoa(id)
	}
	return strings.Join(out, " ")
}

// OpenAckCountExcluding counts open technical and announced items outside held.
// A nil state has none.
func (s *State) OpenAckCountExcluding(held []int) int {
	if s == nil || len(s.Items) == 0 {
		return 0
	}
	heldSet := makeHeldSet(held)
	n := 0
	for _, item := range s.Items {
		if item.Status == StatusOpen && (item.Class == ClassTechnical || item.Class == ClassAnnounced) && !heldSet[item.ID] {
			n++
		}
	}
	return n
}

// OpenAckIDs is the space-separated set of open technical/announced item IDs for
// the dashboard rail. It uses the already-read state, never board files.
// A nil state has none.
func (s *State) OpenAckIDs() string { return s.OpenAckIDsExcluding(nil) }

// OpenAckIDsExcluding uses already-read state and daemon holds.
func (s *State) OpenAckIDsExcluding(held []int) string {
	if s == nil || len(s.Items) == 0 {
		return ""
	}
	heldSet := makeHeldSet(held)
	var ids []int
	for _, item := range s.Items {
		if item.Status == StatusOpen && (item.Class == ClassTechnical || item.Class == ClassAnnounced) && !heldSet[item.ID] {
			ids = append(ids, item.ID)
		}
	}
	sort.Ints(ids)
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.Itoa(id)
	}
	return strings.Join(out, " ")
}

// ReaskTimes maps each re-asked item's ID to its latest re-ask time in epoch
// milliseconds, floored by the board's load time (LoadedAt) for every item of
// a loaded board; an item never re-asked on a board never loaded, or with an
// unreadable time, is absent. A nil state has none.
func (s *State) ReaskTimes() map[int]int64 {
	if s == nil {
		return nil
	}
	parse := func(text string) (int64, bool) {
		if text == "" {
			return 0, false
		}
		at, err := time.Parse(time.RFC3339Nano, text)
		return at.UnixMilli(), err == nil
	}
	loaded, isLoaded := parse(s.LoadedAt)
	var out map[int]int64
	for _, item := range s.Items {
		at, ok := parse(item.ReaskedAt)
		if isLoaded && (!ok || at < loaded) {
			at, ok = loaded, true
		}
		if !ok {
			continue
		}
		if out == nil {
			out = map[int]int64{}
		}
		out[item.ID] = at
	}
	return out
}

// TopicDoc holds a topic's current content and immutable entry stream.
// Recap fields remain readable for legacy snapshots; wb:recap is retired.
type TopicDoc struct {
	Name    string  `json:"name"`
	Body    string  `json:"body"`
	Entries []Entry `json:"entries,omitempty"`
	// Changed is the render sequence of the update that last changed the
	// body; it counts toward the topic's recency like an item's Changed.
	// Zero while the entry has no body.
	Changed int `json:"changed"`
	// ChangedAt is the wall-clock time of that update, as an item's.
	ChangedAt string `json:"changed_at,omitempty"`
	// Marks are the change marks of the body's latest edit (diffBodies). Only
	// a body edit replaces them: the first body has none, the same body again
	// keeps them, and no other write touches them.
	Marks []BlockMark `json:"marks,omitempty"`
	// BodyTimeProof authenticates ChangedAt as an actual body mutation for
	// relative-age UX. Missing or invalid evidence means unknown, not legacy age.
	BodyTimeProof *BodyTimeProof `json:"body_time_proof,omitempty"`
	// Recap is the topic's recap, rendered by the item block-field rule
	// (itemField); "" when it has none.
	Recap string `json:"recap,omitempty"`
	// RecapChanged is the render sequence of the update that last changed
	// the recap's text, counted toward the topic's recency as Changed is,
	// and RecapAt that update's wall-clock time (RFC 3339), stamped with
	// ChangedAt (stampChanges). A body change moves neither, and a recap
	// change moves neither Changed nor ChangedAt.
	RecapChanged int    `json:"recap_changed,omitempty"`
	RecapAt      string `json:"recap_at,omitempty"`
	// Tickets are the ticket stems a lead linked to the topic (wb:topic
	// tickets=), in the order written; a page resolves each one's status at
	// render time (TicketResolver). They are topic metadata, like a label:
	// setting them moves neither Changed nor the topic's close state.
	Tickets []string `json:"tickets,omitempty"`
}

// Recency is the entry's latest change mark, the body's or the recap's.
func (d TopicDoc) Recency() int { return max(d.Changed, d.RecapChanged) }

// State is the pure in-memory whiteboard of one session. The host owns its
// persistence boundary; a nil State means the session has no board.
type State struct {
	// shared marks backing data retained by FolderCache. Each open owns its
	// small State header; mutators detach the backing data before writing.
	shared bool
	// Counter is the highest ID the store has minted, adopted, or been
	// floored to; a minted ID is Counter+1.
	Counter int `json:"counter"`
	// EntrySeq and PanelCounter are the board-wide durable ID high-water marks.
	EntrySeq     int `json:"entry_seq,omitempty"`
	PanelCounter int `json:"panel_counter,omitempty"`
	// Seq is the render sequence: every render (an update or an implicit
	// todo/agenda refresh) increments it.
	Seq int `json:"seq"`
	// SettleSeq is the last settle order handed out.
	SettleSeq int `json:"settle_seq,omitempty"`
	// AnswerSeq is the render sequence of the last actual user input recorded
	// by wb:answer (a choice or policy comment, not an assumption). Zero
	// before such input and on older boards; LastAnswerSeq derives a fallback.
	AnswerSeq int    `json:"answer_seq,omitempty"`
	Items     []Item `json:"items,omitempty"`
	// ClosedTopics lists the closed topics in close order, the most recently
	// closed last: a close appends, a reopen removes.
	ClosedTopics []string `json:"closed_topics,omitempty"`
	// CloseResults holds each topic's close result, the one sentence its
	// latest wb:close gave on how it ended. A reopen keeps it (the page shows
	// it only while the topic is closed) and the next close replaces it; a
	// topic closed before the field has none.
	CloseResults map[string]string `json:"close_results,omitempty"`
	// Topics holds topics with content, entries, linked tickets, or a legacy
	// recap, in first-set order. A store
	// written while the board had a Now slot keeps its "now" text on disk
	// until the next write; the field is gone, so nothing reads it.
	Topics []TopicDoc `json:"topics,omitempty"`
	// Labels maps each stemmed topic's stem, its key, to its label (see
	// topics.go). A topic absent here is stemless: its key is its label. An
	// entry goes when its topic disappears (pruneLabels); a store written
	// before the field has every topic stemless.
	Labels map[string]string `json:"labels,omitempty"`
	// LastNudgeAt is when an update result last carried the stale-topic
	// nudge (RFC 3339); empty, as on a store written before the field, is
	// never.
	LastNudgeAt string `json:"last_nudge_at,omitempty"`
	// MetadataRevision distinguishes successive quiet metadata changes,
	// including a change followed by a revert. It is not a topic entry.
	MetadataRevision uint64 `json:"metadata_revision,omitempty"`
	// StaleNudgeRevision is a receipt, not authored topic history.
	StaleNudgeRevision string `json:"stale_nudge_revision,omitempty"`
	// LoadedAt is when whiteboard.load installed this board (reaskLayout);
	// empty when it never was. It is the board's incarnation boundary: a
	// dashboard answer sent before it answered the replaced board, whose item
	// IDs the loaded board reuses, so ReaskTimes floors every item by it.
	LoadedAt string `json:"loaded_at,omitempty"`
}

// Env carries the side effects Apply needs, so the store stays testable.
// OpenAsk is the pre-batch identity and title of an open item.
type OpenAsk struct {
	ID    int
	Title string
}

// TopicOpenAsks groups untouched pre-existing asks for an edited topic.
type TopicOpenAsks struct {
	Topic string
	Items []OpenAsk
}

// Outcome reports accepted work and rejected payloads from an update.
type Outcome struct {
	// Accepted counts accepted commands, including semantic no-ops. Failed
	// contains complete retry payloads; Unpartitioned forbids applying a prefix.
	Accepted      int
	Failed        string
	Unpartitioned bool
	// Effects holds typed semantic transitions, in command order. It is
	// meaningful only after the enclosing store commits. Failed commands
	// contribute no effects, even when other commands commit.
	Effects []Effect
	// Summaries are transient net-per-topic result lines, in first-touch order.
	// Like Effects, they describe applied work only after the store commits.
	Summaries []string
	Warnings  []string
	// IDs holds the ID of every accepted wb:add command, in command order.
	IDs []int
	// SeenIDs includes accepted adds, patches (even no-ops), and answers.
	SeenIDs []int
	// PreExistingOpenAsks is sorted by topic and item ID, excluding explicit
	// accepted touches and items no longer open. Info stays independent.
	PreExistingOpenAsks []TopicOpenAsks
	// Withdrawn holds the ID of every item a wb:close withdrew, in command
	// order.
	Withdrawn []int
	// Info holds the withdrawal note and response-only nudges and warnings,
	// "" when the batch carries none. It is for the caller's
	// tool result only; no page shows it.
	Info string
	// MockupBundles carries the binary snapshot zips captured by accepted
	// full-HTML wb:panel src commands in this batch so BoardDB can commit them
	// in the same transaction without putting binary blobs into State.
	MockupBundles []MockupBundle
}

// FormatID renders an item ID as the board shows it: (nn), three digits
// past 99.
func FormatID(id int) string {
	return fmt.Sprintf("(%02d)", id)
}

// TextRefs projects authored references for plain-text consumers.
func (s *State) TextRefs(source string) string {
	if !strings.Contains(source, "<ws:wref") {
		return source
	}
	return PrepareReferenceText(source, newTextReferenceLookup(s)).Plain()
}

// EntryTextRefs also projects the attributed producer portion of system rows.
func (s *State) EntryTextRefs(e Entry) string { return s.TextRefs(EntryReferenceSource(e)) }

// IsSettled reports whether status is a settled status.
func IsSettled(status string) bool {
	return status == StatusAnswered || status == StatusWithdrawn || status == StatusSuperseded
}

func (s *State) index(id int) int {
	for i := range s.Items {
		if s.Items[i].ID == id {
			return i
		}
	}
	return -1
}

// topicKnown reports whether topic has items, content, entries, or a legacy recap.
func (s *State) topicKnown(topic string) bool {
	for _, item := range s.Items {
		if item.Topic == topic {
			return true
		}
	}
	return s.topicDocIndex(topic) >= 0
}

func (s *State) topicHasItems(topic string) bool {
	for _, item := range s.Items {
		if item.Topic == topic {
			return true
		}
	}
	return false
}

func (s *State) topicDocIndex(topic string) int {
	for i := range s.Topics {
		if s.Topics[i].Name == topic {
			return i
		}
	}
	return -1
}

// TopicBody returns topic's body, "" when it has none.
func (s *State) TopicBody(topic string) string {
	if s == nil {
		return ""
	}
	if i := s.topicDocIndex(topic); i >= 0 {
		return s.Topics[i].Body
	}
	return ""
}

// TopicRecap returns topic's recap, "" when it has none.
func (s *State) TopicRecap(topic string) string {
	if s == nil {
		return ""
	}
	if i := s.topicDocIndex(topic); i >= 0 {
		return s.Topics[i].Recap
	}
	return ""
}

// topicDoc returns topic's entry, adding an empty one when it has none.
func (s *State) topicDoc(topic string) *TopicDoc {
	i := s.topicDocIndex(topic)
	if i < 0 {
		s.Topics = append(s.Topics, TopicDoc{Name: topic})
		i = len(s.Topics) - 1
	}
	return &s.Topics[i]
}

// baseDoc returns topic's entry in base, the state a batch began with, and
// whether it had one.
func baseDoc(base *State, topic string) (TopicDoc, bool) {
	if base != nil {
		if i := base.topicDocIndex(topic); i >= 0 {
			return base.Topics[i], true
		}
	}
	return TopicDoc{}, false
}

// setTopicBody sets topic's body and change marks; callers handle reopening
// and events. Change marks are per update
// batch: base is the state as the batch began, and the marks diff against
// the body it held there, so several edits to one topic in a batch keep all
// their marks and a body the batch created marks nothing. Edits that bring
// the body back to the one the batch began with change nothing: the body
// keeps that body's marks, Changed, and ChangedAt. Entries and legacy recap
// fields are never touched.
func (s *State) setTopicBody(topic, body string, mark int, base bodyOrigins) {
	if i := s.topicDocIndex(topic); i >= 0 && s.Topics[i].Body == body {
		return
	}
	d := s.topicDoc(topic)
	if b, ok := base[topic]; ok && b.Body == body {
		d.Body, d.Marks, d.Changed, d.ChangedAt = b.Body, b.Marks, b.Changed, b.ChangedAt
		d.BodyTimeProof = b.BodyTimeProof
		return
	}
	d.Marks = nil
	if prev := base[topic].Body; prev != "" {
		d.Marks = diffBodies(prev, body)
	}
	d.Body = body
	d.Changed = mark
}

// clearTopicBody drops topic's body with its marks and change time; the
// recap stays.
func (s *State) clearTopicBody(topic string) {
	i := s.topicDocIndex(topic)
	if i < 0 {
		return
	}
	d := &s.Topics[i]
	d.Body, d.Marks, d.Changed, d.ChangedAt = "", nil, 0, ""
	d.BodyTimeProof = nil
	s.dropTopicDoc(topic)
}

// dropTopicDoc drops a topic document only when content, legacy recap,
// history, and linked tickets are all empty. A topic left with no item either
// loses its close mark.
func (s *State) dropTopicDoc(topic string) {
	i := s.topicDocIndex(topic)
	if i < 0 || s.Topics[i].Body != "" || s.Topics[i].Recap != "" || len(s.Topics[i].Entries) > 0 || len(s.Topics[i].Tickets) > 0 {
		return
	}
	s.Topics = append(s.Topics[:i], s.Topics[i+1:]...)
	if !s.topicHasItems(topic) {
		s.reopenTopic(topic)
	}
}

func (s *State) topicClosed(topic string) bool {
	for _, closed := range s.ClosedTopics {
		if closed == topic {
			return true
		}
	}
	return false
}

func (s *State) reopenTopic(topic string) {
	kept := s.ClosedTopics[:0]
	for _, closed := range s.ClosedTopics {
		if closed != topic {
			kept = append(kept, closed)
		}
	}
	s.ClosedTopics = kept
}

func (s *State) settle(item *Item) {
	s.SettleSeq++
	item.Settled = s.SettleSeq
}

// settleOrder is the order the page rotates a settled or assumed item by.
// An assumed item stored before assumed items took a settle order has
// Settled 0; it ranks as newer than every settle order (several such items
// by Changed), since sorting it as the oldest would collapse it at once.
func (s *State) settleOrder(item Item) int {
	if item.Settled == 0 && (item.Status == StatusAssumed || item.Status == StatusCommented) {
		return s.SettleSeq + item.Changed
	}
	return item.Settled
}

// LastAnswerSeq is the render sequence of the board's most recent user
// input. A board stored before AnswerSeq existed has none recorded; the
// newest change among its answered/commented items stands in, which can only be later
// than the real answer (a patch bumps Changed), never earlier.
func (s *State) LastAnswerSeq() int {
	if s.AnswerSeq > 0 {
		return s.AnswerSeq
	}
	last := 0
	for _, item := range s.Items {
		if item.Status == StatusAnswered || item.Status == StatusCommented {
			last = max(last, item.Changed)
		}
	}
	return last
}

// BeginRender advances the render sequence for a render that changes no item
// (the implicit todo and agenda refresh).
func (s *State) BeginRender() {
	if s.shared {
		*s = *s.clone()
	}
	s.Seq++
}

// evictArchive drops the oldest settled items beyond ArchiveCap.
func (s *State) evictArchive() {
	settled := 0
	for _, item := range s.Items {
		if IsSettled(item.Status) {
			settled++
		}
	}
	if settled <= ArchiveCap {
		return
	}
	orders := make([]int, 0, settled)
	for _, item := range s.Items {
		if IsSettled(item.Status) {
			orders = append(orders, item.Settled)
		}
	}
	sort.Ints(orders)
	cutoff := orders[settled-ArchiveCap-1] // evict every settle order <= cutoff
	kept := s.Items[:0]
	for _, item := range s.Items {
		if IsSettled(item.Status) && item.Settled <= cutoff {
			continue
		}
		kept = append(kept, item)
	}
	s.Items = kept
}

// Apply commits delimited commands independently; uncertain boundaries refuse the batch.
func Apply(state *State, commands string, env Env) (Outcome, []string) {
	work, out, problems := applyWork(state, commands, env)
	if work != nil {
		// work is a private copy, including when state is a shared cache read.
		// Commit only to this caller's header, never the cache's.
		*state = *work
	}
	return out, problems
}

// applyWork is Apply without the commit: it never writes state and returns the
// candidate board, or nil when nothing is committable (an unpartitioned input,
// or problems with no accepted command). The candidate shares state's existing
// entry backing read-only (capacity-clipped) unless state is a shared cache
// read; every topic it appended to owns its backing.
func applyWork(state *State, commands string, env Env) (*State, Outcome, []string) {
	p := &problems{}
	cmds, complete := wsxmlcmd.ParseOrdered(p, grammar, commands)
	if !complete {
		// Diagnose the identifiable prefix on a private copy, never granting
		// permission to commit it when a later boundary is uncertain.
		validation := &problems{}
		applyCommands(state, cmds, env, validation, nil, nil)
		for _, problem := range validation.List {
			if !slices.Contains(p.List, problem) {
				p.List = append(p.List, problem)
			}
		}
		return nil, Outcome{Unpartitioned: true}, p.List
	}
	p = &problems{}
	var replay panelChartReplay
	work, out, updates := applyCommands(state, cmds, env, p, nil, &replay)
	// Plan on the ordinary ordered transaction first: a same-batch explicit
	// declaration suppresses the default, without making state-before-creation
	// valid. Replay only batches needing defaults, before committing either
	// copy, so close/reset history observes the default at creation time.
	if defaults := updates.defaults(); len(defaults) > 0 {
		p = &problems{}
		work, out, updates = applyCommands(state, cmds, env, p, defaults, &replay)
	}
	if out.Accepted == 0 && len(p.List) > 0 {
		return nil, out, p.List
	}
	out.Summaries = updates.summaries(state, work)
	for _, item := range work.Items {
		if item.Class == ClassPolicy && item.Status == StatusCommented && item.Changed == work.Seq {
			out.Info = joinInfo(out.Info, fmt.Sprintf("Policy %s recorded as commented; answer the note, then use <wb:patch id=%q status=\"open\"/> or add a follow-up ask if still waiting on the owner.", FormatID(item.ID), strconv.Itoa(item.ID)))
		}
	}
	out.Warnings = append(out.Warnings, changedViewWarnings(state, work)...)
	out.Warnings = append(out.Warnings, changedReplyWarnings(state, work)...)
	return work, out, p.List
}

func applyCommands(state *State, cmds []command, env Env, p *problems, defaults map[int]bool, replay *panelChartReplay) (*State, Outcome, *topicUpdates) {
	var work *State
	if state.shared {
		// Preserve FolderCache's detached-copy contract when state aliases cached backing.
		work = state.clone()
	} else {
		work = state.cloneCoW()
	}
	work.migrateLegacyContent()
	statesBefore := state.TopicStates()
	updates := newTopicUpdates(state)
	origins := bodyOrigins{}
	for _, doc := range state.Topics {
		origins[doc.Name] = doc
	}
	work.Seq++
	mark := work.Seq
	var out Outcome
	var pendingBundles []MockupBundle
	preOpen := map[int]OpenAsk{}
	for _, item := range work.Items {
		if item.Status == StatusOpen {
			preOpen[item.ID] = OpenAsk{ID: item.ID, Title: item.Title}
		}
	}
	triggered := map[string]bool{}
	touched := map[int]bool{}
	created := map[string]Item{} // only this Apply knows these entries' batch membership
	previous := effectSnapshot(work)
	embedDir := false
	// closedBy names, per item a close in this batch withdrew, that close.
	closedBy := map[int]string{}
	// keys holds each wb:topic group's resolved topic key, resolved once
	// when the batch reaches the group so all its commands act on one
	// topic; "" when the group's name or label was refused.
	keys := map[*wsxmlcmd.Scope]string{}
	blocked := map[*wsxmlcmd.Scope]bool{}
	failedTopics := map[string]bool{}
	var failed []command
	topicOf := func(cmd command) (string, bool) {
		name, ok := cmd.Scoped()
		if !ok {
			return "", false
		}
		key, seen := keys[cmd.Scope]
		if !seen {
			key = work.resolveTopic(name)
			keys[cmd.Scope] = key
		}
		return key, key != ""
	}

	for index, cmd := range cmds {
		// Helpers replace entry payloads rather than mutating them; copy the
		// mutable containers, not every large body/panel, for command rollback.
		before := effectSnapshot(work)
		beforeUpdates := updates.clone()
		beforeOrigins := cloneOrigins(origins)
		beforeBundles := len(pendingBundles)
		cp := &problems{List: append([]string(nil), cmd.Problems...)}
		if cmd.IsGroup() {
			cp.List = append(cp.List, cmd.Scope.Problems...)
		} else if blocked[cmd.Scope] {
			cp.Add("%s: topic metadata/scope failed; correct the group first", cmd.Label())
		}
		topics := commandTopics(work, cmd, topicOf)
		id, withdrawn := 0, []int(nil)
		key := ""
		if len(cp.List) == 0 && env.StatusAuthor != "" {
			statusProblems(cp, work, cmd, topicOf)
		}
		if len(cp.List) == 0 && cmd.Tag == "wb:close" {
			for _, topic := range topics {
				if failedTopics[topic] {
					cp.Add("%s: an earlier command for topic %q failed; close it in a later call after correction", cmd.Label(), topic)
				}
			}
		}
		if len(cp.List) == 0 && cmd.IsGroup() {
			key = applyGroup(cp, work, origins, cmd)
			keys[cmd.Scope] = key
			updates.group(previous, work, cmd, key)
			updates.created(previous, work, key, index, defaults[index], env.Now, cp)
		} else if len(cp.List) == 0 {
			p := cp
			switch cmd.Tag {
			case "wb:add":
				id = applyAdd(p, work, cmd, topicOf, mark, env.Now)
			case "wb:answer":
				applyAnswer(p, work, cmd, mark, env.Now, closedBy)
			case "wb:patch":
				id = applyPatch(p, work, cmd, mark, env.Now)
			case "wb:body":
				applyBody(p, work, origins, cmd, topicOf, mark, env.Now)
			case "wb:edit":
				applyEdit(p, work, origins, cmd, topicOf, mark, env.Now)
			case "wb:panel":
				applyPanel(p, work, origins, statusCommand(cmd, env), topicOf, mark, env.Now, env, &pendingBundles, replay, index)
			case "wb:log":
				applyLog(p, work, statusCommand(cmd, env), topicOf, env.Now)
			case "wb:reply":
				applyReply(p, work, cmd, topicOf, env.Now)
			case "wb:state":
				applyTopicState(p, work, cmd, topicOf, env.Now)
			case "wb:relate", "wb:unrelate":
				applyRelate(p, work, cmd, topicOf, env)
			case "wb:eta":
				applyTopicETA(p, work, cmd, topicOf, env.Now)
			case "wb:close":
				withdrawn = applyClose(p, work, cmd, topicOf, mark, env.Now)
			case "wb:floor":
				if floor, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok && floor > work.Counter {
					work.Counter = floor
				}
			case "wb:embed-dir":
				embedDir = true
			}
		}
		if !cmd.IsGroup() && len(cp.List) == 0 {
			updates.touchCommand(before, cmd, topicOf)
			for _, topic := range topics {
				updates.created(previous, work, topic, index, defaults[index], env.Now, cp)
				if cmd.Tag == "wb:state" {
					updates.byKey[topic].explicit = true
				}
			}
		}
		if len(cp.List) > 0 {
			work, updates, origins = before, beforeUpdates, beforeOrigins
			pendingBundles = pendingBundles[:beforeBundles]
			if cmd.IsGroup() {
				blocked[cmd.Scope] = true
			}
			for _, topic := range topics {
				failedTopics[topic] = true
			}
			p.List = append(p.List, cp.List...)
			failed = append(failed, cmd)
			continue
		}
		if cmd.IsGroup() {
			// Adoption moves guards and edit participation with the topic identity.
			if label, ok := cmd.Scope.Extra("label"); ok && before.topicKnown(label) && !work.topicKnown(label) {
				if failedTopics[label] {
					failedTopics[key] = true
				}
				if triggered[label] {
					triggered[key] = true
					delete(triggered, label)
				}
			}
			if !cmd.Scope.HasExtra() {
				continue
			}
		}
		out.Accepted++
		switch cmd.Tag {
		case "wb:panel", "wb:add":
			for _, topic := range topics {
				triggered[topic] = true
			}
		case "wb:close":
			for _, topic := range topics {
				for _, item := range before.Items {
					if item.Topic == topic {
						touched[item.ID] = true
					}
				}
			}
		}
		switch cmd.Tag {
		case "wb:add", "wb:patch":
			touched[id] = true
			out.SeenIDs = append(out.SeenIDs, id)
		case "wb:answer":
			for _, answerID := range answerIDs(&problems{}, cmd) {
				touched[answerID] = true
				out.SeenIDs = append(out.SeenIDs, answerID)
			}
		}
		if cmd.Tag == "wb:add" {
			out.IDs = append(out.IDs, id)
			item := work.Items[len(work.Items)-1]
			entries := work.topicDoc(item.Topic).Entries
			for j := len(entries) - 1; j >= 0; j-- {
				entry := entries[j]
				if entry.ItemID == id && strings.HasPrefix(entry.Text, fmt.Sprintf("Item {{%d}} added [", id)) {
					created[entry.ID] = item
					break
				}
			}
		}
		for _, id := range withdrawn {
			closedBy[id] = cmd.Label()
		}
		out.Withdrawn = append(out.Withdrawn, withdrawn...)
		effects := semanticEffects(previous, work)
		updates.recordKinds(cmd, effects)
		out.Effects = append(out.Effects, effects...)
		previous = effectSnapshot(work)
	}
	out.Failed = failedCommands(failed, keys)
	if out.Accepted == 0 && len(p.List) > 0 {
		return work, out, updates
	}
	coalesceCreated(work, created)
	// Capture command/coalescing changes before archive maintenance: eviction
	// still changes the authoritative board, but is not a user-command effect.
	out.Effects = append(out.Effects, semanticEffects(previous, work)...)
	// All command comparisons are complete before pairing edits entry values.
	starting := state.Topics
	if starting == nil {
		starting = []TopicDoc{} // known provenance: every topic is new
	}
	finishReplyPairingsWithOwned(work, &out, starting)
	stampEffectLabels(out.Effects, work)
	work.evictArchive()
	work.pruneLabels()
	work.stampChanges(mark, env.Now)
	work.stampBodyTimeProofs(origins)
	work.markMetadataRevision(out.Effects)
	byTopic := map[string][]OpenAsk{}
	for _, item := range work.Items {
		old, existed := preOpen[item.ID]
		if existed && triggered[item.Topic] && !touched[item.ID] && item.Status == StatusOpen {
			byTopic[item.Topic] = append(byTopic[item.Topic], old)
		}
	}
	topics := make([]string, 0, len(byTopic))
	for topic := range byTopic {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	for _, topic := range topics {
		items := byTopic[topic]
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		out.PreExistingOpenAsks = append(out.PreExistingOpenAsks, TopicOpenAsks{Topic: topic, Items: items})
	}
	out.MockupBundles = pendingBundles
	out.Info = joinInfo(embedDirDeprecatedInfo(embedDir), withdrawnInfo(out.Withdrawn), work.staleNudge(env.Now), work.transitionNudge(statesBefore), work.structuralWarnings())
	return work, out, updates
}

// applyClose closes a topic, keeping its place in the close order if already
// closed. Every item of
// the topic still open is withdrawn, as a patch to withdrawn would (settled
// now, answer fields kept as history); a later reopen of the topic does not
// restore them. Assumed and commented items keep their status and history.
// It returns the withdrawn IDs.
func applyClose(p *problems, work *State, cmd command, topicOf topicResolver, mark int, now time.Time) []int {
	topic, topicOK := topicOf(cmd)
	result, _ := cmd.Attr("result")
	if !topicOK {
		return nil
	}
	if !work.topicKnown(topic) {
		p.Add("%s: no items, content, or entries for topic %q", cmd.Label(), topic)
		return nil
	}
	return work.closeTopic(topic, strings.TrimSpace(result), "Topic closed.", mark, now)
}

// closeTopic applies the shared agent/user close semantics to a known topic.
func (work *State) closeTopic(topic, result, text string, mark int, now time.Time) []int {
	closed := work.topicClosed(topic)
	if !closed {
		work.ClosedTopics = append(work.ClosedTopics, topic)
	}
	if work.CloseResults == nil {
		work.CloseResults = map[string]string{}
	}
	work.CloseResults[topic] = ""
	var withdrawn []int
	for i := range work.Items {
		item := &work.Items[i]
		if item.Topic != topic || item.Status != StatusOpen {
			continue
		}
		item.Status = StatusWithdrawn
		item.Changed = mark
		work.settle(item)
		withdrawn = append(withdrawn, item.ID)
		work.eventItem(topic, item.ID, now, "Item {{%d}} withdrawn [%s] by topic close: %s", item.ID, item.Class, item.Title)
	}
	if result != "" {
		work.appendEntry(topic, Entry{Kind: EntryAgent, Text: result}, now)
	}
	if !closed {
		work.closeStateEvent(topic, text, now)
	}
	return withdrawn
}

// embedDirDeprecatedInfo returns the deprecation notice when a batch carried
// wb:embed-dir, "" otherwise.
func embedDirDeprecatedInfo(seen bool) string {
	if !seen {
		return ""
	}
	return "wb:embed-dir is deprecated and ignored; embed HTML snapshots are no longer rendered."
}

// withdrawnInfo is the update result's note on the items a close withdrew,
// "" when it withdrew none.
func withdrawnInfo(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	labels := make([]string, len(ids))
	for i, id := range ids {
		labels[i] = FormatID(id)
	}
	return "wb:close withdrew " + strings.Join(labels, ", ") + " (still open in the closed topic)."
}

// joinInfo joins the non-empty info sentences with a space.
func joinInfo(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " ")
}

// itemFields are an add or patch command's item fields, read from its field
// tags; a nil slice or pointer is a field the command did not carry.
type itemFields struct {
	title, recommend, why *string
	options, links        []string
	hasOptions, hasLinks  bool
}

func readItemFields(p *problems, cmd command) itemFields {
	// Retain each field's own XML layout; the container may mix inline and
	// block fields, and decoded bodies have already lost boundary newlines.
	cmd.Fields = append(cmd.Fields[:0:0], cmd.Fields...)
	for i := range cmd.Fields {
		field := &cmd.Fields[i]
		switch field.Tag {
		case "wb:recommend", "wb:why", "wb:option":
			if commandMarkdownBlockForm(command{Body: field.Body, Source: field.Source}) {
				field.Body, _ = dedentXMLMarkdown(field.Body, nil)
			}
		}
	}
	var f itemFields
	if s, ok := cmd.Single(p, "wb:title"); ok {
		f.title = &s
	}
	if s, ok := cmd.Single(p, "wb:recommend"); ok {
		f.recommend = &s
	}
	if s, ok := cmd.Single(p, "wb:why"); ok {
		f.why = &s
	}
	if options := cmd.FieldsOf("wb:option"); len(options) > 0 {
		f.hasOptions = true
		f.options = checkOptions(p, cmd, options)
	}
	if links := cmd.FieldsOf("wb:link"); len(links) > 0 {
		f.hasLinks = true
		f.links = links
	}
	return f
}

func checkOptions(p *problems, cmd command, options []string) []string {
	for i, option := range options {
		if strings.TrimSpace(option) == "" {
			p.Add("%s: option %s must be non-empty", cmd.At("<wb:option>"), OptionLetterFor(i))
		}
	}
	if len(options) > 26 {
		p.Add("%s: at most 26 options (a-z); got %d", cmd.At("<wb:option>"), len(options))
	}
	return options
}

func applyAdd(p *problems, work *State, cmd command, topicOf topicResolver, mark int, now time.Time) int {
	item := Item{Status: StatusOpen, Changed: mark, Asked: mark}
	before := len(p.List)
	if _, present := cmd.Attr("id"); present {
		if id, ok := wsxmlcmd.IntAttr(p, cmd, "id", true); ok {
			if work.index(id) >= 0 {
				p.Add("%s: %s is already in the store", cmd.At("id"), FormatID(id))
			} else {
				item.ID = id
			}
		}
	}
	item.Class, _ = wsxmlcmd.EnumAttr(p, cmd, "class", classValues)
	topic, topicOK := topicOf(cmd)
	item.Topic = topic
	f := readItemFields(p, cmd)
	if f.title == nil {
		p.Add("%s: required", cmd.At("<wb:title>"))
	} else if wsxmlcmd.NonEmpty(p, cmd.At("<wb:title>"), *f.title) {
		item.Title = *f.title
	}
	item.Options = f.options
	item.Links = f.links
	if f.recommend != nil {
		item.Recommendation = *f.recommend
	}
	if f.why != nil {
		item.Rationale = *f.why
	}
	checkPolicyShape(p, cmd.Label(), item)
	if len(p.List) > before || !topicOK {
		return item.ID
	}
	if item.ID == 0 {
		work.Counter++
		item.ID = work.Counter
	} else if item.ID > work.Counter {
		work.Counter = item.ID
	}
	work.reopenWithEvent(item.Topic, now)
	work.Items = append(work.Items, item)
	work.eventItem(item.Topic, item.ID, now, "Item {{%d}} added [%s]: %s", item.ID, item.Class, item.Title)
	return item.ID
}

// applyAnswer records an answer. closedBy names the close earlier in the
// batch that withdrew an item, so answering it says to move the answer
// before that close rather than to reopen the item.

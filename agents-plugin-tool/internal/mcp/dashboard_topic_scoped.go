package mcp

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Names retain caller order for legacy responses. Only flight identity sorts them.
type topicReadRequest struct {
	Mode   string
	Names  []string
	Target string
	Tail   int
	Entry  string
	Range  wsdashboard.TopicRangeQuery
}
type topicReadFlight struct {
	done chan struct{}
	view *topicHistoryView
}
type topicFlightSet struct {
	flights map[string]*topicReadFlight
	observe func(string)
}

// SetTopicHistoryObserver installs optional request-scoped instrumentation.
// Stages are emitted outside source/board locks; the observer must be concurrency safe.
func (src *DashboardSessionSource) SetTopicHistoryObserver(fn func(string)) {
	src.history.mu.Lock()
	src.history.observe = fn
	src.history.mu.Unlock()
}
func (src *DashboardSessionSource) observeTopicHistory(stage string) {
	src.history.mu.Lock()
	fn := src.history.observe
	src.history.mu.Unlock()
	if fn != nil {
		fn(stage)
	}
}
func (q topicReadRequest) normalized() string {
	q.Names = slices.Clone(q.Names)
	slices.Sort(q.Names)
	q.Names = slices.Compact(q.Names)
	raw, _ := json.Marshal(q)
	return string(raw)
}
func (q topicReadRequest) memoKey(reg wsdashboard.Registration, lang string) string {
	key := reg.ReplyID + "\x00" + lang
	switch q.Mode {
	case "tail":
		return fmt.Sprintf("%s\x00tail\x00%d", key, q.Tail)
	case "range", "entry":
		return key + "\x00" + q.normalized()
	default:
		return key
	}
}

// Read only identity, then admit the held or lazily opened board. The legacy
// reader is used only for migration, never to load the record's other parts.
func (src *DashboardSessionSource) historyBoardRecord(reg wsdashboard.Registration) (key string, record sessionRecord, board string, ok bool) {
	if src.store.boards == nil {
		return
	}
	d, err := src.store.dirs()
	if err != nil {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		keys, err := src.keysFor(d, reg.ReplyID, attempt > 0)
		if err != nil {
			continue
		}
		for _, candidate := range keys {
			identity, err := src.store.loadRecordWithBoard(d, candidate, partKey, nil, nil)
			if err != nil {
				continue
			}
			if identity.Root != reg.Project || identity.Scope != string(roleLead) || identity.Parent != "" {
				return "", sessionRecord{}, "", false
			}
			capture := func(b *wswhiteboard.BoardDB) {
				record = identity
				record.boardInstance, record.boardRevision, record.boardHeld = b.Instance(), b.Revision(), b.HeldIDs()
				record.boardStampedTopics = b.RubberStampTopics()
				board = topicHistoryBoard(record.Root, record.boardInstance, record.boardRevision, record.boardHeld, record.boardStampedTopics)
				ok = true
			}
			if src.store.boards.peekHeld(identity.Root, candidate, capture) {
				return candidate, record, board, true
			}
			_, err = src.store.loadRecordWithBoard(d, candidate, partKey|partWhiteboard, nil, func(_ *sessionRecord, _ string, _ io.Writer, legacy legacyBoardReader) error {
				return src.store.boards.useLegacy(identity.Root, candidate, legacy, true, func(slot *whiteboardSlot) error {
					if slot.board != nil {
						capture(slot.board)
					}
					return nil
				})
			})
			if err == nil && ok {
				return candidate, record, board, true
			}
		}
	}
	return "", sessionRecord{}, "", false
}
func (m *topicHistoryMemo) startTopicFlight(key string) (*topicReadFlight, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f := m.flights[key]; f != nil {
		return f, false
	}
	f := &topicReadFlight{done: make(chan struct{})}
	if m.flights == nil {
		m.flights = map[string]*topicReadFlight{}
	}
	m.flights[key] = f
	return f, true
}
func (m *topicHistoryMemo) finishTopicFlight(key string, f *topicReadFlight) {
	p := recover()
	m.mu.Lock()
	delete(m.flights, key)
	close(f.done)
	m.mu.Unlock()
	if p != nil {
		panic(p)
	}
}

// Validate the flight's own immutable dependencies, even if another request
// replaced or evicted the shared memo while this request waited.
func flightAnswer(v *topicHistoryView, board string, names []string, tickets func(string) (string, bool), image func(string) string, agents func([]string) string) ([]wswhiteboard.TopicFragment, bool) {
	if v == nil || v.board != board || agents(v.agents) != v.agentStamp {
		return nil, false
	}
	for stem, dep := range v.tickets {
		if status, ok := tickets(stem); status != dep.status || ok != dep.ok {
			return nil, false
		}
	}
	var out []wswhiteboard.TopicFragment
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || !v.known[name] {
			continue
		}
		seen[name] = true
		entry, ok := v.topics[name]
		if !ok || !imagesCurrent(entry.images, image) {
			return nil, false
		}
		out = append(out, wswhiteboard.TopicFragment{Name: name, HTML: entry.html})
	}
	return out, true
}
func (src *DashboardSessionSource) readTopicRequest(reg wsdashboard.Registration, lang string, q topicReadRequest) ([]wswhiteboard.TopicFragment, bool) {
	snap := wsdevassets.Current()
	sessionKey, record, board, ok := src.historyBoardRecord(reg)
	if !ok {
		return nil, false
	}
	names := q.Names
	if q.Target != "" {
		var name string
		var found bool
		var err error
		if !src.store.boards.peekHeld(record.Root, sessionKey, func(b *wswhiteboard.BoardDB) {
			name, found, err = b.TargetTopic(q.Target)
			record.boardStampedTopics = b.RubberStampTopics()
			record.boardInstance, record.boardRevision, record.boardHeld = b.Instance(), b.Revision(), b.HeldIDs()
			board = topicHistoryBoard(record.Root, record.boardInstance, record.boardRevision, record.boardHeld, record.boardStampedTopics)
		}) || err != nil {
			return nil, false
		}
		if !found {
			return nil, true
		}
		names = []string{name}
	}
	assetRevision, assetErr := wswhiteboard.AssetRevisionFor(snap)
	if assetErr != nil {
		return nil, false
	}
	key := fmt.Sprintf("%s\x00assets:%d", q.memoKey(reg, lang), assetRevision)
	tickets := func(stem string) (string, bool) { return src.ticketDirs.status(record.Root, stem) }
	image := src.historyImageSrc(record.Root, reg.ReplyID)
	stamp := func(ids []string) string { return src.BoardAgentStamp(reg.ReplyID, ids) }
	flightKey := fmt.Sprintf("%d\x00", snap.Gen) + board + "\x00" + reg.ReplyID + "\x00" + lang + "\x00" + q.normalized()
	for {
		if frags, hit := src.history.lookup(key, board, names, tickets, image, stamp); hit {
			return frags, true
		}
		f, leader := src.history.startTopicFlight(flightKey)
		if !leader {
			src.observeTopicHistory("topic-history-wait")
			<-f.done
			if frags, valid := flightAnswer(f.view, board, names, tickets, image, stamp); valid {
				return frags, true
			}
			continue
		}
		return func() ([]wswhiteboard.TopicFragment, bool) {
			defer src.history.finishTopicFlight(flightKey, f)
			if frags, hit := src.history.lookup(key, board, names, tickets, image, stamp); hit {
				f.view = src.history.current(key)
				return frags, true
			}
			return src.buildTopicRequest(snap, reg, lang, q, names, key, sessionKey, record, f)
		}()
	}
}
func (m *topicHistoryMemo) current(key string) *topicHistoryView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.views[key]
}
func (src *DashboardSessionSource) buildTopicRequest(snap *wsdevassets.Snapshot, reg wsdashboard.Registration, lang string, q topicReadRequest, names []string, key, sessionKey string, record sessionRecord, f *topicReadFlight) ([]wswhiteboard.TopicFragment, bool) {
	var projection *wswhiteboard.BoardDisplayProjection
	var rows *wswhiteboard.TopicRangeRows
	var err error
	found := src.store.boards.peekHeld(record.Root, sessionKey, func(b *wswhiteboard.BoardDB) {
		switch q.Mode {
		case "range":
			switch {
			case q.Range.FoldFirst > 0:
				rows, record.boardRevision, record.boardHeld, err = b.TopicFoldRange(names[0], q.Range.FoldFirst, q.Range.FoldLast)
			case q.Range.Stubs:
				rows, record.boardRevision, record.boardHeld, err = b.TopicRangeStubs(names[0], q.Range.Cursor, q.Range.Limit, q.Range.Before)
			default:
				rows, record.boardRevision, record.boardHeld, err = b.TopicRange(names[0], q.Range.Cursor, q.Range.Limit, q.Range.Before)
			}
		case "entry":
			rows, record.boardRevision, record.boardHeld, err = b.TopicEntryBody(names[0], q.Entry)
		default:
			projection, record.boardRevision, record.boardHeld, err = b.HistoryTopics(names, q.Tail)
		}
		record.boardInstance = b.Instance()
		record.boardStampedTopics = b.RubberStampTopics()
		record.boardMockups = b.MockupIndex()
	})
	if !found || err != nil || projection == nil && rows == nil {
		return nil, false
	}
	var meta *wswhiteboard.State
	if projection != nil {
		meta = projection.Metadata()
	} else {
		meta = rows.Metadata()
	}
	board := topicHistoryBoard(record.Root, record.boardInstance, record.boardRevision, record.boardHeld, record.boardStampedTopics)
	tickets := &recordedTickets{status: func(stem string) (string, bool) { return src.ticketDirs.status(record.Root, stem) }, seen: map[string]ticketDep{}}
	agents := src.boardAgents(reg.ReplyID)
	in := servedViewInput(record, reg.ReplyID)
	in.Tickets, in.Agents, in.Observe = tickets, agents, src.observeTopicHistory
	image := src.historyImageSrc(record.Root, reg.ReplyID)
	var used *[]imageDep
	in.ImageSrc = func(path string) string {
		value := image(path)
		if used != nil {
			*used = append(*used, imageDep{path: path, src: value})
		}
		return value
	}
	prev := src.history.built(key)
	src.observeTopicHistory("topic-history-build")
	rendered := map[string]topicHistoryEntry{}
	reuse := func(name, revision string, render func() (template.HTML, error)) (template.HTML, error) {
		if prev != nil {
			if old, found := prev.topics[name]; found && old.revision == revision && imagesCurrent(old.images, image) {
				rendered[name] = old
				return old.html, nil
			}
		}
		var deps []imageDep
		used = &deps
		html, err := render()
		used = nil
		src.history.rendered(name)
		if err == nil {
			rendered[name] = topicHistoryEntry{revision: revision, html: html, images: deps}
		}
		return html, err
	}
	src.observeTopicHistory("topic-history-render")
	var out []wswhiteboard.TopicFragment
	switch q.Mode {
	case "range", "entry":
		for _, doc := range meta.Topics {
			if doc.Name == names[0] {
				for _, stem := range doc.Tickets {
					tickets.TicketStatus(stem)
				}
			}
		}
		var deps []imageDep
		used = &deps
		var html template.HTML
		var value any
		if q.Mode == "range" {
			html, err = wswhiteboard.RenderRangeRowsFor(snap, rows, in, lang)
			answer := wsdashboard.TopicRange{Topic: names[0], RowsHTML: html, FirstSeq: rows.FirstSeq, LastSeq: rows.LastSeq, Remaining: rows.Remaining, Incarnation: meta.LoadedAt, Revision: meta.Seq}
			if q.Range.FoldFirst > 0 {
				answer.Fold = &wsdashboard.TopicRangeFold{First: fmt.Sprintf("e%d", q.Range.FoldFirst), Last: fmt.Sprintf("e%d", q.Range.FoldLast)}
			}
			value = answer
		} else {
			html, err = wswhiteboard.RenderEntryBodyFor(snap, rows, in, lang)
			value = wsdashboard.TopicEntry{Topic: names[0], Entry: q.Entry, BodyHTML: html, Incarnation: meta.LoadedAt, Revision: meta.Seq}
		}
		used = nil
		if err == nil {
			raw, marshalErr := json.Marshal(value)
			err = marshalErr
			rendered[names[0]] = topicHistoryEntry{html: template.HTML(raw), images: deps}
			out = []wswhiteboard.TopicFragment{{Name: names[0], HTML: template.HTML(raw)}}
			src.history.rendered(names[0])
		}
	default:
		view := wswhiteboard.BuildProjectedView(projection, in)
		view.Lang = lang
		if q.Mode == "tail" {
			out, err = wswhiteboard.RenderTopicTailFragmentsReuseFor(snap, view, names, reuse)
		} else {
			out, err = wswhiteboard.RenderTopicFragmentsReuseFor(snap, view, names, reuse)
		}
	}
	if err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
		return nil, false
	}
	known := map[string]bool{}
	for _, doc := range meta.Topics {
		known[doc.Name] = true
	}
	for _, item := range meta.Items {
		known[item.Topic] = true
	}
	if q.Mode == "range" || q.Mode == "entry" {
		known[names[0]] = true
	}
	ids, stamp := agents.captured()
	src.observeTopicHistory("topic-history-publish")
	f.view = &topicHistoryView{board: board, tickets: tickets.seen, known: known, topics: rendered, agents: ids, agentStamp: stamp}
	if wsdevassets.Current() == snap {
		src.history.store(key, board, tickets.seen, known, rendered, ids, stamp)
	}
	return out, true
}

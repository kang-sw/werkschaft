package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The dashboard daemon's session page, read through DashboardSessionSource:
// the board and its panels rendered as fragments under
// the served-page link rule (a file link is an action link for the page's
// link menu, opening the file view inside the session's project root; a
// board image inside the root is the image route's URL, relayed through the
// host page into a topic body's sandboxed frame, and path text otherwise),
// the mail correspondents, and the mailbox history bodies.
// Everything here reaches a browser, so no returned field may carry the
// session key.

var (
	_ wsdashboard.LangPageSource   = (*DashboardSessionSource)(nil)
	_ wsdashboard.ContactSource    = (*DashboardSessionSource)(nil)
	_ wsdashboard.MailPrintSource  = (*DashboardSessionSource)(nil)
	_ wsdashboard.BoardItemsSource = (*DashboardSessionSource)(nil)
)

// ReadPage reads the page parts of the session reg names, in English. It
// follows ReadSession's found/absent/transient result. A session without a board
// still reads, with HasBoard false, since the dashboard lists it for its live
// snapshot.
func (src *DashboardSessionSource) ReadPage(reg wsdashboard.Registration) (wsdashboard.PageContent, bool, error) {
	return src.ReadPageLang(reg, "")
}

// ReadPageLang is ReadPage with the board's and panels' own text (panel
// titles, counts, tooltips) in lang, a wsi18n code. The text of the board's
// items, the panel rows' own titles, and everything else the session wrote
// stays as written.
func (src *DashboardSessionSource) ReadPageLang(reg wsdashboard.Registration, lang string) (wsdashboard.PageContent, bool, error) {
	return src.ReadPageLangTiming(reg, lang, nil)
}

// ReadPageLangTiming reports request-local source spans (meta, contacts,
// mailbox, board prep and board memo decisions) without overlap.
func (src *DashboardSessionSource) ReadPageLangTiming(reg wsdashboard.Registration, lang string, timing *wsdashboard.ServerTiming) (wsdashboard.PageContent, bool, error) {
	return src.readPageLangTiming(reg, lang, timing, false)
}

func (src *DashboardSessionSource) readPageLangTiming(reg wsdashboard.Registration, lang string, timing *wsdashboard.ServerTiming, boardJSON bool) (wsdashboard.PageContent, bool, error) {
	started := timing.Start()
	key, _, record, ok, err := src.lookupRecordMode(reg, boardReadDisplay, true, false)
	timing.End("meta", started, "")
	if !ok || err != nil {
		return wsdashboard.PageContent{}, false, err
	}
	started = timing.Start()
	contacts, contactsDesc := src.readContactsMemo(reg)
	timing.End("contacts", started, contactsDesc)

	started = timing.Start()
	mailBodies, mailDesc := src.readMailBodiesMemo(key)
	var pre boardMailInput
	if record.boardDisplay != nil {
		var printDesc string
		pre.print, pre.marker, pre.hasMarker, printDesc = src.sessionMailStateMemo(reg.ReplyID, key)
		pre.ready = true
		if mailDesc == "hit" && printDesc != "hit" {
			mailDesc = printDesc
		}
	}
	timing.End("mailbox", started, mailDesc)

	page := wsdashboard.PageContent{
		Contacts:   contacts,
		MailBodies: mailBodies,
	}
	if record.boardDisplay == nil {
		return page, true, nil
	}
	started = timing.Start()
	page.HasBoard = true
	meta := record.boardDisplay.Metadata()
	page.Seq = meta.Seq
	page.BoardIncarnation = meta.LoadedAt
	page.Reasked = meta.ReaskTimes()
	page.BoardItemStates = wsdashboard.BoardItemStates(meta)
	page.BoardTargets = wsdashboard.ProjectedBoardNavigation(record.boardDisplay)
	page.References = record.boardDisplay.ReferencesFor("")
	page.ResolveReferences = record.boardDisplay.ReferencesFor
	page.SystemEntries = wsdashboard.ProjectedSystemEntries(record.boardDisplay)
	timing.End("board", started, "")
	var board boardRender
	if boardJSON {
		board, ok = src.renderBoardJSONTiming(key, record, reg.ReplyID, lang, page.Reasked, pre, timing)
	} else {
		board, ok = src.renderBoardTimingWithMail(key, record, reg.ReplyID, lang, page.Reasked, pre, timing)
	}
	if !ok {
		return wsdashboard.PageContent{}, false, fmt.Errorf("render session board failed")
	}
	page.Board = board.regions
	page.BoardUnits = board.units
	page.BoardProjection = board.projection
	page.Watch = slices.Clone(board.watch)
	page.WatchPIDs = slices.Clone(board.pids)
	page.BoardAgents = slices.Clone(board.agents)
	page.BoardAgentStamp = board.agentStamp
	return page, true, nil
}

// boardRender is one render of a session's board and panels, with what the
// stream path reads beside the regions: the files the render named
// (PageContent.Watch) and the processes whose liveness it showed
// (PageContent.WatchPIDs).
type boardRender struct {
	projection    *wswhiteboard.BoardProjection
	regions       wswhiteboard.Regions
	units         *wsdashboard.BoardUnits
	watch         []string
	externalWatch []string
	imagePaths    []string
	imageRevision uint64
	pids          []int
	agents        []string
	agentStamp    string
}

// boardMemo holds each session's latest board render per language, so a
// page re-read that changed nothing the board shows (a live-snapshot change
// re-renders only the live regions) reuses it. An entry is used only while
// its key, taken before the render read anything, still matches
// (boardMemoBase) and every file the render named still stamps the same
// (wsdashboard.StampWatched).
type boardMemo struct {
	mu          sync.Mutex
	entries     map[string]boardMemoEntry
	jsonEntries map[string]boardJSONMemoEntry
	nodes       boardNodeCache
	// observe is an opt-in test probe, installed before reads.
	observe      func(string)
	agentSources boardAgentSources
	mailbox      dashboardMailboxMemo
	// renders counts the board renders run (a test probe).
	renders int
	// topicRenders is an opt-in test probe; production retains no per-ID counters.
	topicRenders map[string]int
	// beforeStore is an opt-in test boundary, installed before rendering.
	beforeStore func()
}

type boardMemoEntry struct {
	base  string
	stamp string
	// stampOK is false when the stamp was taken over another watch list
	// than this render's: the next read renders again.
	stampOK bool
	board   boardRender
	shared  string
	topics  map[string]boardTopicMemo
}

type boardTopicMemo struct {
	revision string
	unit     wswhiteboard.TopicUnit
	watch    []string
}

// forget drops the renders and mailbox memos of session replyID, in every language.
func (m *boardMemo) forget(replyID string) {
	m.mu.Lock()
	for k := range m.entries {
		if strings.HasPrefix(k, replyID+"\x00") {
			delete(m.entries, k)
		}
	}
	for k := range m.jsonEntries {
		if strings.HasPrefix(k, replyID+"\x00") {
			delete(m.jsonEntries, k)
		}
	}
	m.mu.Unlock()
	m.nodes.forget(replyID + "\x00")
	m.mailbox.forget(replyID)
}

// boardMemoMax bounds the entries; a new key past it starts the memo over.
const boardMemoMax = 64

// renderBoard renders the board of record (session key key, reply-id
// replyID) in lang, or reuses the memoized render when none of its inputs
// changed; false when the render failed.
//
// The inputs are every input to the board render other than the live
// snapshot (boardMemoBase): an input found later joins the key. With dev
// assets on, the templates themselves change between renders, so nothing
// is memoized.
func (src *DashboardSessionSource) renderBoard(key string, record sessionRecord, replyID, lang string, reasked map[int]int64) (boardRender, bool) {
	return src.renderBoardTiming(key, record, replyID, lang, reasked, nil)
}

type boardMailInput struct {
	ready     bool
	print     string
	marker    wsmailbox.ListeningMarker
	hasMarker bool
}

func (src *DashboardSessionSource) renderBoardTiming(key string, record sessionRecord, replyID, lang string, reasked map[int]int64, timing *wsdashboard.ServerTiming) (boardRender, bool) {
	return src.renderBoardTimingWithMail(key, record, replyID, lang, reasked, boardMailInput{}, timing)
}

func (src *DashboardSessionSource) renderBoardTimingWithMail(key string, record sessionRecord, replyID, lang string, reasked map[int]int64, pre boardMailInput, timing *wsdashboard.ServerTiming) (boardRender, bool) {
	snap := wsdevassets.Current()
	started := timing.Start()
	decision := "miss"
	defer func() { timing.End("board", started, decision) }()
	assetRevision, assetErr := wswhiteboard.AssetRevisionFor(snap)
	if assetErr != nil {
		return boardRender{}, false
	}
	if !pre.ready {
		pre.print, pre.marker, pre.hasMarker, _ = src.sessionMailStateMemo(replyID, key)
		pre.ready = true
	}
	memoKey := replyID + "\x00" + lang + fmt.Sprintf("/assets/%d", assetRevision)
	base := boardMemoBaseWithMarker(record, lang, reasked, pre.print, pre.marker, pre.hasMarker)
	m := &src.boards
	m.mu.Lock()
	prev, had := m.entries[memoKey]
	m.mu.Unlock()
	var stamp string
	if had {
		stamp = boardWatchStamp(prev.board.watch)
		if prev.base == base && prev.stampOK && stamp == prev.stamp && src.BoardAgentStamp(replyID, prev.board.agents) == prev.board.agentStamp {
			decision = "hit"
			return prev.board, true
		}
	}
	shared := boardMemoSharedBaseWithMarker(record, lang, reasked, pre.print, pre.marker, pre.hasMarker)
	if had {
		shared += boardWatchStamp(prev.board.externalWatch)
	}
	topics := map[string]boardTopicMemo{}
	images := prev.board.imagePaths
	if !had || prev.board.imageRevision != record.boardRevision {
		images = servedImagePaths(record)
	}
	board, ok := src.renderBoardTopicsWithMailFor(snap, key, record, replyID, lang, images, pre, func(out *boardRender) wswhiteboard.TopicReuse {
		return func(id, revision string, render func() (wswhiteboard.TopicUnit, error)) (wswhiteboard.TopicUnit, error) {
			if old, found := prev.topics[id]; found && prev.shared == shared && old.revision == revision {
				topics[id] = old
				out.watch = append(out.watch, old.watch...)
				out.externalWatch = append(out.externalWatch, old.watch...)
				return old.unit, nil
			}
			start := len(out.externalWatch)
			src.boards.mu.Lock()
			if src.boards.topicRenders != nil {
				src.boards.topicRenders[id]++
			}
			src.boards.mu.Unlock()
			unit, err := render()
			if err == nil {
				topics[id] = boardTopicMemo{revision: revision, unit: unit, watch: slices.Clone(out.externalWatch[start:])}
			}
			return unit, err
		}
	})
	if !ok {
		return board, false
	}
	// The stamp was taken before this render, over the previous render's
	// watch list, so a file changed during the render still misses next
	// time; it is this render's stamp only when the list did not change.
	// A first render has none, and the next read renders once more.
	entry := boardMemoEntry{base: base, board: board, stamp: stamp, stampOK: had && slices.Equal(prev.board.watch, board.watch), shared: shared, topics: topics}
	if m.beforeStore != nil {
		m.beforeStore()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if wsdevassets.Current() != snap {
		return board, true
	}
	if _, replaces := m.entries[memoKey]; m.entries == nil || !replaces && len(m.entries) >= boardMemoMax {
		m.entries = map[string]boardMemoEntry{}
	}
	m.entries[memoKey] = entry
	return board, true
}

// boardMemoBase fingerprints the board render's inputs that are not files
// it names: the board's update sequence (every store write bumps it), the
// todo and agenda contents the panels read (they sit outside the board
// state and are fingerprinted independently), the language, the mailbox listening marker's presence,
// process, and that process's liveness (an armed wait shows only while it
// runs), the re-ask times, and replies, the session's reply-registry print
// (replyPrint).
func boardMemoBase(key string, record sessionRecord, lang string, reasked map[int]int64, replies string) string {
	marker, hasMarker, _ := wsmailbox.ReadListeningMarker(key)
	return boardMemoBaseWithMarker(record, lang, reasked, replies, marker, hasMarker)
}

func boardMemoBaseWithMarker(record sessionRecord, lang string, reasked map[int]int64, replies string, marker wsmailbox.ListeningMarker, hasMarker bool) string {
	h := sha256.New()
	fmt.Fprint(h, boardMemoSharedBaseWithMarker(record, lang, reasked, replies, marker, hasMarker))
	fmt.Fprintf(h, "seq\x00%d\x00", record.boardMetadata().Seq)
	fmt.Fprintf(h, "instance\x00%d\x00", record.boardInstance)
	// Board writes can change content without advancing the render sequence.
	fmt.Fprintf(h, "board\x00%d\x00", record.boardRevision)
	// Hold writes do not bump generation/boardRevision; fold sorted held IDs
	// here (not in boardMemoSharedBase) so the board memo and NonLiveFingerprint
	// invalidate while untouched topics reuse their per-topic memo units.
	fmt.Fprintf(h, "held\x00%v\x00", record.boardHeld)
	// Idle retention prunes mockup bundles without a board write, so the
	// revision above does not move: fold which bundles remain so a refresh
	// shows the "snapshot unavailable" fallback, not a frame that now 404s.
	// Per-topic units already key on each panel's MockupSrc.
	fmt.Fprintf(h, "mockups\x00%s\x00", boardMockupFingerprint(record.boardMockups))
	return hex.EncodeToString(h.Sum(nil))
}

// boardMockupFingerprint is an order-independent digest of the held board's
// mockup bundles (entry ID and SHA-256).
func boardMockupFingerprint(index map[string]string) string {
	ids := make([]string, 0, len(index))
	for id := range index {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	h := sha256.New()
	for _, id := range ids {
		fmt.Fprintf(h, "%s=%s\x00", id, index[id])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Shared inputs deliberately exclude the board sequence and folder identities:
// a commit can rewrite every topic's metadata without changing its view.
func boardMemoSharedBase(key string, record sessionRecord, lang string, reasked map[int]int64, replies string) string {
	marker, hasMarker, _ := wsmailbox.ReadListeningMarker(key)
	return boardMemoSharedBaseWithMarker(record, lang, reasked, replies, marker, hasMarker)
}

func boardMemoSharedBaseWithMarker(record sessionRecord, lang string, reasked map[int]int64, replies string, marker wsmailbox.ListeningMarker, hasMarker bool) string {
	h := sha256.New()
	fmt.Fprintf(h, "lang\x00%s\x00replies\x00%s\x00", lang, replies)
	todos, _ := json.Marshal(record.Todos)
	agenda, _ := json.Marshal(record.Agenda)
	asked, _ := json.Marshal(reasked)
	fmt.Fprintf(h, "todos\x00%s\x00agenda\x00%s\x00reasked\x00%s\x00", todos, agenda, asked)
	if hasMarker {
		fmt.Fprintf(h, "marker\x00%d\x00%t\x00", marker.PID, markerAlive(marker.PID))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// markerAlive reports whether a listening marker's process runs (a test
// seam).
var markerAlive = wsstate.ProcessAlive

// boardWatchStamp stamps every file a board render named
// (wsdashboard.StampWatched: a ticket directory by its listing, any other
// path by its stat).
func boardWatchStamp(watch []string) string {
	h := sha256.New()
	wsdashboard.StampWatched(h, watch)
	return hex.EncodeToString(h.Sum(nil))
}

// renderBoardNow renders the board and panels of record under the served
// page's link rule.
func (src *DashboardSessionSource) renderBoardNow(key string, record sessionRecord, replyID, lang string) (boardRender, bool) {
	return src.renderBoardTopics(key, record, replyID, lang, servedImagePaths(record), nil)
}

func (src *DashboardSessionSource) renderBoardTopics(key string, record sessionRecord, replyID, lang string, images []string, reuse func(*boardRender) wswhiteboard.TopicReuse) (boardRender, bool) {
	return src.renderBoardTopicsWithMail(key, record, replyID, lang, images, boardMailInput{}, reuse)
}

func (src *DashboardSessionSource) renderBoardTopicsWithMail(key string, record sessionRecord, replyID, lang string, images []string, pre boardMailInput, reuse func(*boardRender) wswhiteboard.TopicReuse) (boardRender, bool) {
	return src.renderBoardTopicsWithMailFor(wsdevassets.Current(), key, record, replyID, lang, images, pre, reuse)
}

func (src *DashboardSessionSource) renderBoardTopicsWithMailFor(snap *wsdevassets.Snapshot, key string, record sessionRecord, replyID, lang string, images []string, pre boardMailInput, reuse func(*boardRender) wswhiteboard.TopicReuse) (boardRender, bool) {
	src.boards.mu.Lock()
	src.boards.renders++
	src.boards.mu.Unlock()
	out := boardRender{imagePaths: images, imageRevision: record.boardRevision}
	// BuildView only reads the state: the served page never begins a render
	// or writes a file, so the stored board is untouched.
	// The ticket files the panels list, the ticket status directories the
	// topic badges resolve against, and the file images a topic body shows
	// change without a nudge, so the page names them (PageContent.Watch).
	watch := func(path string) {
		out.watch = append(out.watch, path)
		out.externalWatch = append(out.externalWatch, path)
	}
	for _, path := range images {
		watch(path)
	}
	in := servedViewInput(record, replyID)
	agents := src.boardAgents(replyID)
	in.Agents = agents
	in.Tickets = &whiteboardTickets{root: record.Root, watch: watch}
	docImageSrc := in.DocImageSrc
	in.DocImageSrc = func(path string) string {
		watch(docImagePath(record.Root, path))
		return docImageSrc(path)
	}
	in.Panels = servedWhiteboardPanels(record, key, replyID, lang, watch, func() ([]mailboxHistoryRecord, error) {
		return readMailboxHistory("", key)
	}, src.loadReplies)
	// An armed wait shows as long as its process runs, and a process can
	// die leaving its marker: no watched file reports that, so the page
	// names the process.
	if pre.ready {
		if pre.hasMarker {
			out.pids = []int{pre.marker.PID}
		}
	} else if marker, ok, _ := wsmailbox.ReadListeningMarker(key); ok {
		out.pids = []int{marker.PID}
	}
	var view wswhiteboard.View
	if record.boardDisplay != nil {
		view = wswhiteboard.BuildProjectedView(record.boardDisplay, in)
	} else {
		view = wswhiteboard.BuildView(record.Whiteboard, in)
	}
	out.agents, out.agentStamp = agents.captured()
	view.Lang = lang
	var topicReuse wswhiteboard.TopicReuse
	if reuse != nil {
		topicReuse = reuse(&out)
	}
	regions, units, err := wswhiteboard.RenderUnitsFor(snap, view, topicReuse)
	if err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
		return boardRender{}, false
	}
	// Lazy history has no image URLs in the initial board to change. The
	// client uses this deterministic stamp to refresh retained image frames,
	// including after reconnecting to a replacement daemon.
	incarnation := ""
	if meta := record.boardMetadata(); meta != nil && meta.LoadedAt != "" {
		incarnation = ` data-board-incarnation="` + template.HTMLEscapeString(meta.LoadedAt) + `"`
	}
	marker := template.HTML(fmt.Sprintf(`<template data-history-images="%s"%s></template>`, boardWatchStamp(images), incarnation))
	units.Shell += marker
	out.regions = regions
	out.units = wsdashboard.NewBoardUnits(units)
	return out, true
}

// BoardItems reads the session reg names' board status for the daemon's
// answer check (wsdashboard.BoardItemsSource): the IDs of the open items and
// each re-asked item's latest re-ask time. It reads the stored state and
// renders nothing. A session without a board answers an empty value and
// true; false when the session is gone.
func (src *DashboardSessionSource) BoardItems(reg wsdashboard.Registration) (wsdashboard.BoardItems, bool) {
	_, _, record, ok, err := src.lookupRecordMode(reg, boardReadMetadata, true, false)
	if !ok || err != nil {
		return wsdashboard.BoardItems{}, false
	}
	if record.Whiteboard == nil {
		return wsdashboard.BoardItems{}, true
	}
	items := wsdashboard.BoardItems{Open: map[int]bool{}, Reasked: record.Whiteboard.ReaskTimes(), Held: map[int]bool{}}
	for _, id := range record.boardHeld {
		items.Held[id] = true
	}
	for _, item := range record.Whiteboard.Items {
		if item.Status == wswhiteboard.StatusOpen {
			items.Open[item.ID] = true
		}
	}
	return items, true
}

var _ wsdashboard.ClosedTopicsSource = (*DashboardSessionSource)(nil)

// ReadClosedTopics renders n of the closed topics the served board leaves
// past its cap, from index from, under the served page's link rule; false
// when the session is gone or has no board.
func (src *DashboardSessionSource) ReadClosedTopics(reg wsdashboard.Registration, lang string, from, n int) (template.HTML, bool) {
	sessionKey, record, _, ok := src.historyBoardRecord(reg)
	if !ok {
		return "", false
	}
	var projection *wswhiteboard.BoardDisplayProjection
	var err error
	found := src.store.boards.peekHeld(record.Root, sessionKey, func(b *wswhiteboard.BoardDB) {
		projection, record.boardRevision, record.boardHeld, err = b.ClosedTopicsProjection(from, n)
		record.boardMockups = b.MockupIndex()
	})
	if !found || err != nil || projection == nil {
		return "", false
	}
	in := servedViewInput(record, reg.ReplyID)
	in.Observe = src.observeTopicHistory
	in.Agents = src.boardAgents(reg.ReplyID)
	in.Closed = &wswhiteboard.ClosedWindow{From: from, N: n}
	view := wswhiteboard.BuildProjectedView(projection, in)
	view.Lang = lang
	html, err := wswhiteboard.RenderClosedTopics(view)
	if err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
		return "", false
	}
	return html, true
}

var _ wsdashboard.BoardArchiveSource = (*DashboardSessionSource)(nil)

// BoardArchive returns the registered board in the legacy ZIP layout.
func (src *DashboardSessionSource) BoardArchive(reg wsdashboard.Registration) ([]byte, bool, error) {
	if src.store.boards == nil {
		return nil, false, errWhiteboardOwner
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	var data []byte
	err := src.store.boards.useDirectory(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		var err error
		data, err = slot.board.ExportArchive()
		return err
	})
	return data, data != nil && err == nil, err
}

var _ wsdashboard.BoardHoldSource = (*DashboardSessionSource)(nil)

// SetBoardHold sets or clears the user-side hold on one open item of reg's
// board without advancing the board's generation or poking nudges.
func (src *DashboardSessionSource) SetBoardHold(reg wsdashboard.Registration, itemID int, held bool) ([]int, bool, error) {
	if src.store.boards == nil {
		return nil, false, errWhiteboardOwner
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	run := func() ([]int, bool, error) {
		var ids []int
		var hasBoard bool
		err := src.store.boards.useDirectory(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return nil
			}
			hasBoard = true
			var err error
			ids, err = slot.board.SetHold(itemID, held)
			return err
		})
		return ids, hasBoard, err
	}
	ids, hasBoard, err := run()
	if err != nil || hasBoard {
		return ids, hasBoard, err
	}
	// If the session's board still lives only in a legacy record, import it
	// once before reporting no board.
	if _, _, record, ok, lerr := src.lookupRecordMode(reg, boardReadMetadata, true, false); !ok || lerr != nil || record.Whiteboard == nil {
		return nil, false, lerr
	}
	return run()
}

var _ wsdashboard.BoardMockupSource = (*DashboardSessionSource)(nil)

// LookupMockup returns a mockup bundle's root filename and sha256 from the
// board's in-memory index without querying SQLite.
func (src *DashboardSessionSource) LookupMockup(reg wsdashboard.Registration, entryID string) (wsdashboard.MockupLookup, bool, error) {
	if src.store.boards == nil {
		return wsdashboard.MockupLookup{}, false, errWhiteboardOwner
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	var out wsdashboard.MockupLookup
	found := false
	err := src.store.boards.useDirectory(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		rootFile, sha, ok := slot.board.LookupMockupMeta(entryID)
		if !ok {
			return nil
		}
		out = wsdashboard.MockupLookup{
			BoardDir: slot.board.Dir(),
			Instance: slot.board.Instance(),
			EntryID:  entryID,
			RootFile: rootFile,
			SHA256:   sha,
		}
		found = true
		return nil
	})
	return out, found && err == nil, err
}

// ReadMockupBundle loads one mockup snapshot zip from SQLite on cache miss.
func (src *DashboardSessionSource) ReadMockupBundle(reg wsdashboard.Registration, entryID string) (wswhiteboard.MockupBundle, bool, error) {
	if src.store.boards == nil {
		return wswhiteboard.MockupBundle{}, false, errWhiteboardOwner
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	var out wswhiteboard.MockupBundle
	found := false
	err := src.store.boards.useDirectory(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		var err error
		out, found, err = slot.board.ReadMockupBundle(entryID)
		return err
	})
	return out, found && err == nil, err
}

// SetMockupEvictor connects LoadArchive replacement to the dashboard's mockup LRU.
func (src *DashboardSessionSource) SetMockupEvictor(fn func(boardDir string)) {
	if src.store != nil && src.store.boards != nil {
		src.store.boards.SetOnLoadArchive(fn)
	}
}

var _ wsdashboard.OutsideLinkSource = (*DashboardSessionSource)(nil)

// ReadOutsideLinks lists the files outside the session root that the board
// of the session reg names links (wsdashboard.OutsideLinkSource): it renders
// the board, and the closed topics the board leaves past its cap, under the
// served page's link rule with a recorder on it, so the list holds the paths
// the page's own links carry. It runs on a click, not on a page render, and
// inlines no image. false when the session is gone.
func (src *DashboardSessionSource) ReadOutsideLinks(reg wsdashboard.Registration) ([]string, bool) {
	_, _, record, ok, err := src.lookupRecordMode(reg, boardReadFull, true, false)
	if !ok || err != nil {
		return nil, false
	}
	if record.Whiteboard == nil {
		return nil, true
	}
	var links []string
	in := servedViewInput(record, reg.ReplyID)
	in.DocImageSrc = nil
	// Every link counts, including those in history the page fetches later.
	in.LazyHistory = false
	in.FileActions, in.OutsideImage = wsdashboard.RecordOutsideLinks(in.FileActions, in.OutsideImage, func(abs string) { links = append(links, abs) })
	view := wswhiteboard.BuildView(record.Whiteboard, in)
	if err := wswhiteboard.VisitLinkTargets(view, false); err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
	}
	if err := wswhiteboard.VisitLinkTargets(closedOutsideLinkView(view), true); err != nil {
		appendDebugEvent("dashboard.page_render_failed", map[string]any{"error": err.Error()})
	}
	return links, true
}

// closedOutsideLinkView synthesizes the closed-topics pass of
// ReadOutsideLinks from a default-window view's DeferredTopics, instead
// of building the board a second time with a ClosedWindow past the cap.
// The deferred topics are exactly the capped closed topics that window
// would show, in the same order. Deferred closed topics carry no
// waiting Dependencies (waitingTopicsFromAsks skips closed waiters),
// and any Waiters on them name open topics whose anchors the first pass
// already set, so the synthesized pass discovers the same outside
// links, in the same order and with the same duplicates, as a rebuild.
// ClosedNext advances past the deferred topics and ClosedMore clears,
// matching the rebuilt view's counters.
func closedOutsideLinkView(view wswhiteboard.View) wswhiteboard.View {
	closed := view
	closed.Topics = view.DeferredTopics
	closed.DeferredTopics = nil
	closed.ClosedNext = view.ClosedNext + len(view.DeferredTopics)
	closed.ClosedMore = 0
	return closed
}

// servedViewInput is the served page's view input for a session record,
// without its panels: a full layout under the served page's link rule.
func servedViewInput(record sessionRecord, replyID string) wswhiteboard.ViewInput {
	return wswhiteboard.ViewInput{
		Layout:   wswhiteboard.LayoutFull,
		ReplyID:  replyID,
		Held:     record.boardHeld,
		FileText: servedFileText(record.Root),
		// The image's version (&v=, which the route ignores) changes the
		// rendered page when the file changes, so an edited image reaches a
		// page that already shows it: a frame remounts and relays it again.
		ImageSrc: func(path string) string {
			src := wsdashboard.ImageSrc(record.Root, replyID, path)
			if src == "" {
				return ""
			}
			if info, err := os.Stat(docImagePath(record.Root, path)); err == nil {
				src += "&v=" + wsdashboard.ImageVersion(info)
			}
			return src
		},
		// A topic body renders in a sandboxed frame that sends no cookie, so
		// its file images are never inlined: an empty src relays ImageSrc's
		// cookie-gated image URL through the same-origin host page
		// (wswhiteboard fileTarget, framedDoc's data-relay allowlist).
		DocImageSrc: func(string) string { return "" },
		FileActions: wsdashboard.FileActions(record.Root, replyID),
		// An item field's absolute image path outside the root loads, for a
		// loopback viewer, through the image route; a topic body's frame asks
		// the page to fetch it there (wswhiteboard.View OutsideImage).
		OutsideImage: wsdashboard.OutsideImage(record.Root, replyID),
		MockupSrc: func(entryID, sha string) string {
			if sha == "" || record.boardMockups[entryID] != sha {
				return ""
			}
			return wsdashboard.BoardMockupSrc(replyID, entryID)
		},
		Tickets: &whiteboardTickets{root: record.Root},
		// The served board fetches history on demand (ReadTopicHistory).
		LazyHistory: true,
	}
}

// docImagePath is the file a topic body's image path names under root, as
// the inlining resolves it before its containment check: an absolute path
// as is, a relative one against root.
func docImagePath(root, path string) string {
	native := filepath.FromSlash(path)
	if filepath.IsAbs(native) {
		return filepath.Clean(native)
	}
	return filepath.Join(root, native)
}

// servedWhiteboardPanels builds the full page's panels for the served
// dashboard. #p-tickets and #p-mailbox are retired (tickets live in the
// always-open #bgal Ticket Map system page), leaving todo and agenda, which
// the gallery's Workpanel system page shows as its working memory.
func servedWhiteboardPanels(record sessionRecord, key, replyID, lang string, watch func(path string), history func() ([]mailboxHistoryRecord, error), replies func(string) (wsmailbox.ReplyEntry, int, bool)) []wswhiteboard.Panel {
	in := whiteboardPanelInput{
		rec:        record,
		root:       record.Root,
		sessionKey: key,
		replyID:    replyID,
		lang:       lang,
		watch:      watch,
		history:    history,
		replies:    replies,
	}
	var panels []wswhiteboard.Panel
	for _, provider := range whiteboardProviders {
		if provider.id == "tickets" || provider.id == "mailbox" {
			continue
		}
		if panel, ok := provider.panel(in); ok {
			panels = append(panels, panel)
		}
	}
	return panels
}

// ReadContacts re-reads the contacts of the session reg names, as ReadPage
// reads them (wsdashboard.ContactSource).
func (src *DashboardSessionSource) ReadContacts(reg wsdashboard.Registration) ([]wsdashboard.Contact, bool) {
	return src.readContacts(reg), true
}

// servedFileText shows a file path an item's markdown names as text on a
// served page, taking a relative path from the session root the way
// the session root requires: a relative path is shown cleaned, an absolute
// path inside root relative to root, and any other absolute path as is, all
// with forward slashes.
func servedFileText(root string) func(string) string {
	return func(path string) string {
		native := filepath.FromSlash(path)
		if !filepath.IsAbs(native) {
			return filepath.ToSlash(filepath.Clean(native))
		}
		if rel, err := filepath.Rel(root, native); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(native)
	}
}

// readContacts resolves the session's mail correspondents, newest exchange
// first, reading the reply registry and each named scope's store once. An
// id: address resolves to its own reply-id and is live while its registry
// entry was seen within mailboxLivenessThreshold (a reply entry carries no
// pid, so only that half of mailboxPresenceLive applies); a named address
// resolves through its presence record's owner and is live per
// mailboxPresenceLive. Its Cwd is the registry entry's or presence record's,
// else the contact record's. An unreadable store leaves the fields it would
// fill empty.
func (src *DashboardSessionSource) readContacts(reg wsdashboard.Registration) []wsdashboard.Contact {
	contacts, _ := src.readContactsMemo(reg)
	return contacts
}

// loadReplies reads replyID's own reply-registry entry and queue length
// under one store lock (LoadReplyEntry); false when it cannot be read. It
// never clones the whole registry: callers need only this entry.
func (src *DashboardSessionSource) loadReplies(replyID string) (wsmailbox.ReplyEntry, int, bool) {
	entry, queueLen, err := wsmailbox.Paths{}.Store().LoadReplyEntry(replyID)
	if err != nil {
		return wsmailbox.ReplyEntry{}, 0, false
	}
	return entry, queueLen, true
}

// replyPrint is what the served board and page show of session replyID's
// reply-registry entry: its contacts and its reply-id unread count, never
// the rest of the entry (the heartbeat-driven LastSeen would move it on
// every refresh) or another session's entry. ok false prints that the
// registry did not read.
func replyPrint(replies wsmailbox.ReplyStore, ok bool, replyID string) string {
	if !ok {
		return "-"
	}
	contacts, _ := json.Marshal(replies.Entries[replyID].Contacts)
	return fmt.Sprintf("%s\x00%d", contacts, len(replies.Queues[replyID]))
}

// sessionMailPrint is what the served board and page show of session key's
// mail state (reply-id replyID): its reply-registry print (replyPrint), its
// history window's entry names, and its armed-wait marker. All of it lives
// in the memory-first mailbox store, outside any file a page watches.
func sessionMailPrint(replies wsmailbox.ReplyStore, ok bool, replyID, key string) string {
	var b strings.Builder
	b.WriteString(replyPrint(replies, ok, replyID))
	if key == "" {
		return b.String()
	}
	if history, err := readMailboxHistory("", key); err == nil {
		b.WriteString("\x00history")
		for _, r := range history {
			b.WriteString("\x00" + r.Name)
		}
	}
	if marker, ok, _ := wsmailbox.ReadListeningMarker(key); ok {
		fmt.Fprintf(&b, "\x00marker\x00%d", marker.PID)
	}
	return b.String()
}

// MailPrint is the session's mail print (sessionMailPrint, over every
// session key the reply-id maps to), which the daemon's refresh stamp
// folds: the store's queue hints renew it, and no file a page watches
// changes with mail (wsdashboard.MailPrintSource).
func (src *DashboardSessionSource) MailPrint(reg wsdashboard.Registration) (string, bool) {
	return src.mailPrintMemo(reg)
}

// SetBoardHolds applies a user batch without advancing board generation.
func (src *DashboardSessionSource) SetBoardHolds(reg wsdashboard.Registration, itemIDs []int, held bool) ([]int, []int, bool, error) {
	if src.store.boards == nil {
		return nil, nil, false, errWhiteboardOwner
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	run := func() ([]int, []int, bool, error) {
		var changed, ids []int
		var hasBoard bool
		err := src.store.boards.useDirectory(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return nil
			}
			hasBoard = true
			var err error
			changed, ids, err = slot.board.SetHolds(itemIDs, held)
			return err
		})
		return changed, ids, hasBoard, err
	}
	changed, ids, hasBoard, err := run()
	if err != nil || hasBoard {
		return changed, ids, hasBoard, err
	}
	// If the session's board still lives only in a legacy record, import it
	// once before reporting no board.
	if _, _, record, ok, lerr := src.lookupRecordMode(reg, boardReadMetadata, true, false); !ok || lerr != nil || record.Whiteboard == nil {
		return nil, nil, false, lerr
	}
	return run()
}

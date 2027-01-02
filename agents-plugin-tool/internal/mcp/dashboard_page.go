package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"html/template"
	"slices"
	"strconv"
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
		Contacts:             contacts,
		MailBodies:           mailBodies,
		StagedActionFailures: src.store.boards.StagedFailures(reg.ReplyID),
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
	page.PanelPriors = wsdashboard.ProjectedPanelPriors(record.boardDisplay)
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
	mu           sync.Mutex
	accessSeq    uint64
	entries      map[string]boardMemoEntry
	jsonEntries  map[string]boardJSONMemoEntry
	ticketStamps map[string]*boardTicketStamp
	nodes        boardNodeCache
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
	// afterDependentReads runs after classic rendering, before validating its
	// watch set or constructing the memo entry (an opt-in test boundary).
	afterDependentReads func()
}

type boardMemoEntry struct {
	base  string
	stamp string
	// ticketStamp is captured before rendering, never refreshed at publication.
	ticketStamp string
	// stampOK is false when the stamp was taken over another watch list
	// than this render's: the next read renders again.
	stampOK  bool
	lastUsed uint64
	board    boardRender
	shared   string
	topics   map[string]boardTopicMemo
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

// boardMemoMax bounds the entries; a new key past it evicts the least recently used entry.
const boardMemoMax = 64

func (m *boardMemo) nextUse() uint64 {
	m.accessSeq++
	return m.accessSeq
}

func evictOldestMemo[V any](entries map[string]V, lastUsed func(V) uint64) {
	var oldestKey string
	var oldestUse uint64
	first := true
	for k, v := range entries {
		u := lastUsed(v)
		if first || u < oldestUse || (u == oldestUse && k < oldestKey) {
			oldestKey, oldestUse, first = k, u, false
		}
	}
	if !first {
		delete(entries, oldestKey)
	}
}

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
	sharedBase := boardMemoSharedBaseWithMarker(record, lang, reasked, pre.print, pre.marker, pre.hasMarker)
	base := boardMemoBaseFromShared(sharedBase, record)
	m := &src.boards
	m.mu.Lock()
	prev, had := m.entries[memoKey]
	m.mu.Unlock()
	var stamp string
	if had {
		stamp = boardWatchStamp(prev.board.watch)
		ticketsCurrent := prev.ticketStamp == "" || m.ticketDirectoryStamp(record.Root, boardTicketDirectoryStamp) == prev.ticketStamp
		if prev.base == base && prev.stampOK && stamp == prev.stamp && ticketsCurrent && src.BoardAgentStamp(replyID, prev.board.agents) == prev.board.agentStamp {
			m.mu.Lock()
			if cur, ok := m.entries[memoKey]; ok && cur.base == base && cur.stamp == prev.stamp && cur.ticketStamp == prev.ticketStamp && cur.stampOK && cur.board.agentStamp == prev.board.agentStamp {
				cur.lastUsed = m.nextUse()
				m.entries[memoKey] = cur
			}
			m.mu.Unlock()
			decision = "hit"
			return prev.board, true
		}
	}
	topics := map[string]boardTopicMemo{}
	images := prev.board.imagePaths
	if !had || prev.board.imageRevision != record.boardRevision {
		images = servedImagePaths(record)
	}
	// Projected metadata omits active waiting-on ticket declarations. Stamp
	// both possible served dependency sets before BuildView resolves a ticket
	// or reads an image; never complete an incomplete stamp after those reads.
	candidates := boardWatchCandidates(record.Root, images)
	for i := range candidates {
		if candidates[i].tickets {
			candidates[i].ticketStamp = m.ticketDirectoryStamp(record.Root, boardTicketDirectoryStamp)
		}
		if had && slices.Equal(candidates[i].paths, prev.board.watch) {
			candidates[i].stamp = stamp
		} else {
			candidates[i].stamp = boardWatchStamp(candidates[i].paths)
		}
	}
	var discovered boardWatchCandidate
	var discoveredOK bool
	var shared string
	board, ok := src.renderBoardTopicsWithMailFor(snap, key, record, replyID, lang, images, pre, func(out *boardRender) wswhiteboard.TopicReuse {
		// BuildView has now declared the ticket directories, if needed. Topic
		// rendering may repeat paths, but must not introduce another dependency.
		discovered, discoveredOK = matchingBoardWatch(candidates, out.externalWatch)
		if discoveredOK {
			shared = sharedBase + discovered.stamp + discovered.ticketStamp
		}
		checked := len(out.externalWatch)
		return func(id, revision string, render func() (wswhiteboard.TopicUnit, error)) (wswhiteboard.TopicUnit, error) {
			// A newly rendered topic may expose a path discovery missed. Stop
			// reusing old units for subsequent topics as soon as that occurs.
			if discoveredOK {
				for _, path := range out.externalWatch[checked:] {
					if _, found := slices.BinarySearch(discovered.paths, path); !found {
						discoveredOK = false
						break
					}
				}
				checked = len(out.externalWatch)
			}
			if old, found := prev.topics[id]; found && prev.stampOK && discoveredOK && prev.shared == shared && old.revision == revision {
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
	if m.afterDependentReads != nil {
		m.afterDependentReads()
	}
	board.watch = canonicalBoardWatch(board.watch)
	board.externalWatch = canonicalBoardWatch(board.externalWatch)
	stampOK := discoveredOK && slices.Equal(discovered.paths, board.watch) && slices.Equal(discovered.paths, board.externalWatch)
	if !stampOK {
		// An unexpected dependency invalidates topic reuse too: an incomplete
		// shared stamp must never bless stale units on a subsequent render.
		shared, topics = "", nil
	}
	entry := boardMemoEntry{base: base, board: board, stamp: discovered.stamp, ticketStamp: discovered.ticketStamp, stampOK: stampOK, shared: shared, topics: topics}
	if m.beforeStore != nil {
		m.beforeStore()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if wsdevassets.Current() != snap {
		return board, true
	}
	if m.entries == nil {
		m.entries = map[string]boardMemoEntry{}
	}
	if _, replaces := m.entries[memoKey]; !replaces {
		for len(m.entries) >= boardMemoMax {
			evictOldestMemo(m.entries, func(e boardMemoEntry) uint64 { return e.lastUsed })
		}
	}
	entry.lastUsed = m.nextUse()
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
	return boardMemoBaseFromShared(boardMemoSharedBaseWithMarker(record, lang, reasked, replies, marker, hasMarker), record)
}

func boardMemoBaseFromShared(sharedBase string, record sessionRecord) string {
	h := sha256.New()
	fmt.Fprint(h, sharedBase)
	fmt.Fprintf(h, "seq\x00%d\x00", record.boardMetadata().Seq)
	fmt.Fprintf(h, "instance\x00%d\x00", record.boardInstance)
	// Board writes can change content without advancing the render sequence.
	fmt.Fprintf(h, "board\x00%d\x00", record.boardRevision)
	// Hold writes do not bump generation/boardRevision; fold sorted held IDs
	// here (not in boardMemoSharedBase) so the board memo and NonLiveFingerprint
	// invalidate while untouched topics reuse their per-topic memo units.
	fmt.Fprintf(h, "held\x00%v\x00", record.boardHeld)
	// Rubber-stamp writes move no revision either. Each topic's own flag is in
	// its topic revision, so the other topics still reuse their units.
	fmt.Fprintf(h, "stamped\x00%q\x00", record.boardStampedTopics)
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
	var buf [256]byte
	writeHashString(h, &buf, "lang")
	writeHashString(h, &buf, lang)
	writeHashString(h, &buf, "replies")
	writeHashString(h, &buf, replies)
	writeHashString(h, &buf, "todos")
	writeHashInt64(h, &buf, int64(len(record.Todos)))
	for i := range record.Todos {
		item := &record.Todos[i]
		writeHashString(h, &buf, item.Key)
		writeHashString(h, &buf, item.Title)
		writeHashString(h, &buf, string(item.Status))
		if item.Instruction != nil {
			writeHashBool(h, &buf, true)
			writeHashString(h, &buf, *item.Instruction)
		} else {
			writeHashBool(h, &buf, false)
		}
	}
	writeHashString(h, &buf, "agenda")
	writeHashInt64(h, &buf, int64(len(record.Agenda)))
	if len(record.Agenda) > 0 {
		keys := make([]string, 0, len(record.Agenda))
		for k := range record.Agenda {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			writeHashString(h, &buf, k)
			writeHashBytes(h, &buf, record.Agenda[k])
		}
	}
	writeHashString(h, &buf, "reasked")
	writeHashInt64(h, &buf, int64(len(reasked)))
	if len(reasked) > 0 {
		keys := make([]int, 0, len(reasked))
		for k := range reasked {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareDecimalInt)
		for _, k := range keys {
			writeHashInt64(h, &buf, int64(k))
			writeHashInt64(h, &buf, reasked[k])
		}
	}
	writeHashBool(h, &buf, hasMarker)
	if hasMarker {
		writeHashInt64(h, &buf, int64(marker.PID))
		writeHashBool(h, &buf, markerAlive(marker.PID))
	}
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

func writeHashUint64(h hash.Hash, buf *[256]byte, v uint64) {
	binary.LittleEndian.PutUint64(buf[:8], v)
	_, _ = h.Write(buf[:8])
}

func writeHashInt64(h hash.Hash, buf *[256]byte, v int64) {
	writeHashUint64(h, buf, uint64(v))
}

func writeHashBool(h hash.Hash, buf *[256]byte, v bool) {
	if v {
		buf[0] = 1
	} else {
		buf[0] = 0
	}
	_, _ = h.Write(buf[:1])
}

func writeHashString(h hash.Hash, buf *[256]byte, s string) {
	writeHashUint64(h, buf, uint64(len(s)))
	for len(s) > 0 {
		n := copy(buf[:], s)
		_, _ = h.Write(buf[:n])
		s = s[n:]
	}
}

func writeHashBytes(h hash.Hash, buf *[256]byte, b []byte) {
	writeHashUint64(h, buf, uint64(len(b)))
	if len(b) > 0 {
		_, _ = h.Write(b)
	}
}

func compareDecimalInt(a, b int) int {
	var ab, bb [24]byte
	return bytes.Compare(
		strconv.AppendInt(ab[:0], int64(a), 10),
		strconv.AppendInt(bb[:0], int64(b), 10),
	)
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
	in.SkipDeferredContent = true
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

package mcp

import (
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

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
	in.SkipDeferredContent = true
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
// board without advancing the board's generation, so no notice about the board
// itself is re-armed; only the hygiene deadline is recomputed.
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
		Layout:       wswhiteboard.LayoutFull,
		ReplyID:      replyID,
		Held:         record.boardHeld,
		RubberStamps: record.boardStampedTopics,
		FileText:     servedFileText(record.Root),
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
	return src.applyBoardHolds(reg, func(board *wswhiteboard.BoardDB) ([]int, []int, error) {
		return board.SetHolds(itemIDs, held)
	})
}

var _ wsdashboard.BoardOpenHoldSource = (*DashboardSessionSource)(nil)

// SetOpenBoardHolds holds every open unheld item (only in topics when
// non-empty), resolved, bound-checked and written under the board's own
// lock, without advancing board generation.
func (src *DashboardSessionSource) SetOpenBoardHolds(reg wsdashboard.Registration, topics []string, bound *wswhiteboard.OpenHoldBound) ([]int, []int, bool, error) {
	return src.applyBoardHolds(reg, func(board *wswhiteboard.BoardDB) ([]int, []int, error) {
		return board.SetOpenHolds(topics, bound)
	})
}

func (src *DashboardSessionSource) applyBoardHolds(reg wsdashboard.Registration, apply func(*wswhiteboard.BoardDB) ([]int, []int, error)) ([]int, []int, bool, error) {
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
			changed, ids, err = apply(slot.board)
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

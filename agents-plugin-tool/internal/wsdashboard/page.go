package wsdashboard

import (
	"html/template"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// PageSource reads the parts of a session's page that only the serving
// ws-mcp's code knows how to read: the whiteboard and its panels from the
// session record, and the mailbox correspondents and history, which are keyed
// by the session key. A SessionSource that also implements PageSource gives
// the daemon its session pages; the daemon reads the session's live snapshot
// and conversation ring (wslive) itself.
//
// Nothing a PageSource returns may carry a session key: all of it reaches a
// browser.
type PageSource interface {
	// ReadPage follows SessionSource.ReadSession's three-way result: a
	// transient error must not invalidate a page's last good content.
	ReadPage(reg Registration) (page PageContent, ok bool, err error)
}

// LangPageSource is a PageSource whose page text follows the viewer's
// language: the board and panels it renders carry text the dashboard draws
// (panel titles, counts, tooltips). The daemon reads it through ReadPageLang
// when the source has one; lang is a wsi18n code, empty for the default.
type LangPageSource interface {
	PageSource
	ReadPageLang(reg Registration, lang string) (page PageContent, ok bool, err error)
}

// BoardJSONPageSource optionally reads a served page without legacy topic HTML.
// The returned projection is immutable and theme-free. A read error makes the
// stream use the ordinary PageSource read and its legacy board events.
type BoardJSONPageSource interface {
	ReadPageBoardJSON(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error)
}

// ClosedTopicsSource is a PageSource that also renders the closed topics a
// session's board leaves past its cap (wswhiteboard.ClosedCap), for the
// board's show-more control: n of them from index from in close order, the
// most recently closed first, as one fragment that ends with the next
// show-more control when more remain. Lang is a wsi18n code, as for
// LangPageSource; ok is false when the session no longer exists or has no
// board.
type ClosedTopicsSource interface {
	ReadClosedTopics(reg Registration, lang string, from, n int) (html template.HTML, ok bool)
}

// BoardInputSource admits a tagged send from memory through inbox enqueue.
// Missing-field legacy sends do not use this optional interface.
type BoardInputSource interface {
	LockBoardIncarnation(Registration, string) (unlock func(), ok bool)
}

// BoardArchiveSource exports a session's board as a legacy-layout zip for
// the board toolbar's download. ok is false when the session has no board.
type BoardArchiveSource interface {
	BoardArchive(reg Registration) (zip []byte, ok bool, err error)
}

// BoardHoldSource sets or clears the user-side hold on one open item of a
// session's board and returns the board's sorted held item IDs. ok is false
// when the session has no board or holds are unsupported.
type BoardHoldSource interface {
	SetBoardHold(reg Registration, itemID int, held bool) (heldIDs []int, ok bool, err error)
	SetBoardHolds(reg Registration, itemIDs []int, held bool) (changedIDs []int, heldIDs []int, ok bool, err error)
}

// BoardOpenHoldSource holds every open, not-yet-held item of a session's
// board (only items in topics when topics is non-empty; unknown stems match
// nothing), resolving the IDs from board state in the same step as the write.
// A non-nil bound that no longer matches writes nothing and fails with
// *wswhiteboard.OpenHoldMismatchError. It answers like SetBoardHolds; ok is
// false when the session has no board.
type BoardOpenHoldSource interface {
	SetOpenBoardHolds(reg Registration, topics []string, bound *wswhiteboard.OpenHoldBound) (changedIDs []int, heldIDs []int, ok bool, err error)
}

// BoardCloseSource directly closes a topic without inbox or wake side effects.
// The incarnation check and mutation must share the board's admission lock.
type BoardCloseSource interface {
	UserCloseBoardTopic(reg Registration, topic, incarnation string) (wswhiteboard.UserCloseResult, bool, error)
}

// AgentBoardNoticeHost stages RAM-only next-turn input for an open hosted
// conversation. It never opens, wakes or steers one.
type AgentBoardNoticeHost interface {
	QueueBoardNotice(replyID, incarnation, topic, label string, revision uint64)
}

// MockupLookup is the in-memory metadata of one stored mockup snapshot bundle,
// used to mint capabilities and key the daemon's decoded mockup LRU without
// touching SQLite on cache hits.
type MockupLookup struct {
	BoardDir string
	Instance uint64
	EntryID  string
	RootFile string
	SHA256   string
}

// BoardMockupSource resolves mockup snapshot metadata from memory and reads
// bundle zip bytes on cache miss. SetMockupEvictor wires board archive loads
// to evict cached bundles for the replaced board directory.
type BoardMockupSource interface {
	LookupMockup(reg Registration, entryID string) (MockupLookup, bool, error)
	ReadMockupBundle(reg Registration, entryID string) (wswhiteboard.MockupBundle, bool, error)
	SetMockupEvictor(fn func(boardDir string))
}

// TopicHistorySource is a PageSource that also renders board topics with
// the complete history the served board leaves out (View.LazyHistory): the
// topics named, or, when target is set, the one topic that holds that eN,
// pN, or item-N target, shown or capped closed. Lang is a wsi18n code, as
// for LangPageSource; ok is false when the session no longer exists or has
// no board. A name or target no topic matches yields no fragment.
type TopicHistorySource interface {
	ReadTopicHistory(reg Registration, lang string, names []string, target string) (topics []wswhiteboard.TopicFragment, ok bool)
}

// PageContent is what a PageSource reads for one session.
type PageContent struct {
	// HasBoard reports whether the session has a whiteboard; Board is empty
	// when it has none.
	HasBoard bool
	// Seq is the board's update sequence number.
	Seq int
	// BoardIncarnation is the recovered load boundary, unchanged by edits.
	BoardIncarnation string
	// Board is the session's whiteboard board and panels, rendered by the
	// fragment renderer (wswhiteboard.RenderRegions) with the served
	// page's link rule: a file link renders as an action link titled with
	// its repo-relative path (View.FileText, View.FileActions, FileActions),
	// a board image inside the session's project root as the image route's
	// URL (View.ImageSrc, ImageSrc) and any other image as its path, and a
	// panel row lists its file as Path text, never as a file: URL or a
	// relative link.
	Board wswhiteboard.Regions
	// BoardUnits optionally supplies the source's cached topic decomposition.
	// It is internal render data, not a new stream or persisted contract.
	BoardUnits *BoardUnits `json:"-"`
	// BoardProjection is the optional immutable JSON decomposition.
	BoardProjection *wswhiteboard.BoardProjection `json:"-"`
	// BoardAgents are the captured relation IDs, including unavailable agents.
	BoardAgents     []string `json:"-"`
	BoardAgentStamp string   `json:"-"`
	// Reasked maps each re-asked board item's ID to its latest re-ask time,
	// epoch milliseconds (wswhiteboard.State.ReaskTimes); the page's sent
	// marks drop answers sent before it. Nil when no item was re-asked.
	Reasked map[int]int64
	// BoardItemStates is projected from the loaded board, including capped history.
	BoardItemStates map[string]BoardItemState
	// BoardTargets resolves only the anchors requested by conversation rows.
	BoardTargets      BoardTargetResolver                       `json:"-"`
	ResolveReferences func(string) wswhiteboard.ReferenceLookup `json:"-"`
	References        wswhiteboard.ReferenceLookup              `json:"-"`
	SystemEntries     SystemEntryResolver                       `json:"-"`
	PanelPriors       PanelPriorResolver                        `json:"-"`
	// Contacts are the session's mail correspondents, newest exchange first.
	Contacts []Contact
	// MailBodies maps a mailbox history entry name (a conversation ring mail
	// line's HistoryKey) to the message body, for every entry the session's
	// mailbox history still holds. Sources may share this immutable map across
	// concurrent renders; consumers must only read it.
	MailBodies map[string]string
	// StagedActionFailures are the board changes staged with messages that did
	// not take effect, oldest first and bounded by the source. A session can
	// have them without a board.
	StagedActionFailures []wsinbox.StagedActionFailure `json:",omitempty"`
	// Watch names every file and directory the read took page content from
	// that a writer may change without a nudge, so no session fingerprint
	// catches it within a stream's refresh interval: the ticket directories
	// and ticket files the panels list, and each image a topic body shows,
	// whose version its URL carries (a missing one included, since its
	// appearance changes the page), and the mailbox stores, history
	// directory, and listening marker the mailbox panel reads. A
	// stream's refresh tick skips its re-read only while every one of them
	// stats the same (stream_cache.go), so a source that reads such a file
	// and leaves it out shows a stale page until the session's next change.
	// The paths are the daemon's alone (some carry a session key) and never
	// reach a page, so they are kept out of any encoding.
	Watch []string `json:"-"`
	// WatchPIDs names the processes whose liveness the page shows and no
	// watched file covers (an armed mailbox wait whose process may die and
	// leave its marker): a stream's refresh stamp folds each one's liveness
	// at tick time, so a death re-reads the page. Like Watch, they never
	// reach a page.
	WatchPIDs []int `json:"-"`
}

// ContactSource is a PageSource that re-reads a session's contacts alone
// (PageContent.Contacts, the same read): a contact's liveness follows the
// clock and its process's lifetime, so a stream's refresh tick re-reads it
// to tell whether the page changed. ok false means it cannot (a wrapper
// over a source without the read); then, as without a ContactSource, a page
// that shows contacts is re-read on every refresh tick.
type ContactSource interface {
	ReadContacts(reg Registration) (contacts []Contact, ok bool)
}

// BoardItemsSource is a SessionSource that reads a session's board item
// status alone, without rendering the board: the daemon's answer check
// (ack_check.go) reads it to tell which answered items the session still
// left open. ok is false when the session no longer exists or the source
// cannot read it; a source without the interface gets no answer check.
type BoardItemsSource interface {
	BoardItems(reg Registration) (items BoardItems, ok bool)
}

// BoardItems is a session board's item status.
type BoardItems struct {
	// Held is the user-side board hold set; nil when the source does not expose holds.
	Held map[int]bool
	// Open holds the ID of every item whose status is open; an assumed,
	// answered, withdrawn, or superseded item, and a missing one, is absent.
	Open map[int]bool
	// Reasked maps each re-asked item's ID to its latest re-ask time, epoch
	// milliseconds (PageContent.Reasked); nil when none was re-asked.
	Reasked map[int]int64
}

// MailPrintSource is an optional SessionSource seam: a print of what a
// session's page shows from its own mail state outside any watched file (in
// ws-mcp, its reply-registry entry's contacts and its reply-id unread
// count). Mail to a reply-id sends the recipient no nudge, so a stream's
// refresh stamp folds the print, for every page, live or not. ok false
// means the source cannot print it; the stamp then folds nothing for it.
type MailPrintSource interface {
	MailPrint(reg Registration) (print string, ok bool)
}

// Contact is one mail correspondent of a session, resolved at read time.
type Contact struct {
	// Address is the correspondent's literal address: "id:<reply-id>" or a
	// named "slug@scope".
	Address string
	// ReplyID is the session the address resolves to now: an id: address's
	// own reply-id, or a named address's presence owner's reply-id. Empty
	// when a named address has no owner record.
	ReplyID string
	// LastExchange is the session's own last send to or receive from it.
	LastExchange time.Time
	// PresenceLive is the liveness of a correspondent this daemon does not
	// serve: a named address's presence record is live (its process runs and
	// it was seen recently), or an id: address's reply registry entry was
	// seen within the last 10 minutes.
	PresenceLive bool
	// Cwd is the correspondent's working directory: its reply registry entry
	// or presence record's, else the contact record's as known at the last
	// exchange. Empty when neither records one.
	Cwd string
	// PresenceUntil is when a live PresenceLive lapses with the clock alone
	// (the seen time plus the liveness window); zero when the source gives
	// none. PresencePID is the process a live named presence also needs
	// running; zero for none. Both are memory-only: the refresh stamp folds
	// the lapse they imply each tick without re-reading a store (liveAt).
	PresenceUntil time.Time
	PresencePID   int
}

// liveAt is the contact's liveness at now as far as its last read can tell:
// a live presence lapses at PresenceUntil or when PresencePID exits. A
// recovery needs a store read, so a contact read as not live stays so.
func (c Contact) liveAt(now time.Time) bool {
	if !c.PresenceLive || !c.PresenceUntil.IsZero() && !now.Before(c.PresenceUntil) {
		return false
	}
	return c.PresencePID <= 0 || processAlive(c.PresencePID)
}

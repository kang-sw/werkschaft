package wswhiteboard

// Board JSON v1 wire contract (ticket 261210, partial CSR hybrid).
//
// A client opts in with the stream query `board_json_v1=1` and, when it still
// holds a canonical JSON baseline, `board_json_rev=<rev>`. The revision
// namespace is distinct from the legacy `h=board:...` region hash: a legacy
// hash is never proof of a retained JSON baseline or fragment dictionary.
//
// Cut line. Go keeps rendering every byte of markup from the same templates
// the SSR board uses, but below TopicUnit: a topic is a tree of keyed nodes.
// A node's HTML is immutable and content-addressed; the client assembles,
// orders, places and patches nodes in place, so an unchanged node keeps its
// live DOM (cards, inputs, iframes) across deltas.
//
//   - Shell node: one element whose HTML holds exactly one BoardJSONChildren
//     marker where its ordered children go (static prefix + marker + suffix
//     of closing tags only). Kinds: topic, stream, row, fold, asks, group.
//   - Leaf node: complete markup without a children marker. Kinds: head,
//     recap, doc, gap, input, ask, answer, entry, card, static.
//   - Slot: a leaf may hold BoardJSONSlot markers, each the sole child of its
//     host element (.doc-body, .entry-body, .wb-rbody, .rtext). The marker's
//     data-ref names a body fragment in content_dict (kinds inline, block,
//     panel, panel_diff, reply, framed_doc). Bodies are independent of the
//     leaf around them, so a header or clock change never re-renders a panel.
//
// Assembly: replacing every children marker with the concatenated assembly
// of the node's children and every slot marker with its fragment's HTML
// yields exactly the legacy SSR topic bytes without data-th; Th is
// hex(sha256(those bytes + After)[:8]), equal to the legacy data-th, and is
// inserted before the section's first '>' exactly as renderTopicHTML does.
// The board is Σ(topic section + After) over TopicOrder, then the shell
// fragment (BoardShellState.Ref) — byte-identical to TopicRegions.Serialize.
//
// Hashes. RenderedFragment.Hash is a content hash over (kind, html, frame):
// it changes whenever any rendering dependency changes the bytes (lang,
// asset revision, wref targets, panel-diff predecessor, reply/page context),
// so equal hashes are interchangeable and the client dedupes by it. The
// server's render cache is keyed separately by the full dependency key
// (identity, lang, assetRev, wref dependency keys, predecessor hash, render
// context) so an unchanged node never renders twice. Fragments are
// theme-free like data-th; the dashboard pins the connection theme into
// framed documents (ThemeFrames) before the wire, without changing hashes.

// Stream capability and event names.
const (
	// BoardJSONQuery is the opt-in query parameter (value "1").
	BoardJSONQuery = "board_json_v1"
	// BoardJSONRevQuery carries the client's retained canonical revision.
	BoardJSONRevQuery = "board_json_rev"
	// BoardJSONSnapshotEvent carries a complete BoardJsonSnapshot.
	BoardJSONSnapshotEvent = "board-json-snapshot"
	// BoardJSONDeltaEvent carries a BoardJsonDelta against base_rev.
	BoardJSONDeltaEvent = "board-json-delta"
	// BoardJSONRegion is the name listed in a `resumed` handshake when the
	// client's board_json_rev already equals the current revision.
	BoardJSONRegion = "board-json"
	// BoardJSONRevPrefix scopes JSON revisions away from legacy hashes.
	BoardJSONRevPrefix = "bj1:"
	// BoardJSONChildren marks where a shell node's ordered children go.
	BoardJSONChildren = "<wb-children></wb-children>"
	// BoardJSONSlotOpen + hash + BoardJSONSlotClose is a body slot marker.
	BoardJSONSlotOpen  = `<wb-frag data-ref="`
	BoardJSONSlotClose = `"></wb-frag>`
)

// Node kinds. Shell kinds carry a children marker; leaf kinds do not.
const (
	NodeTopic  = "topic"  // the <section> shell
	NodeStream = "stream" // .topic-stream / history container shell
	NodeRow    = "row"    // one .timeline-row shell
	NodeFold   = "fold"   // details.system-run folded system log run shell
	NodeAsks   = "asks"   // open-asks container shell
	NodeGroup  = "group"  // .checks / .acks style item group shell
	NodeHead   = "head"   // .tophead (label, state, owner/ETA, chips, counts)
	NodeRecap  = "recap"  // legacy recap block
	NodeDoc    = "doc"    // topic body block (slot: doc body)
	NodeGap    = "gap"    // inert history gap
	NodeInput  = "input"  // user input header row
	NodeAsk    = "ask"    // timeline ask line
	NodeAnswer = "answer" // timeline answer line
	NodeEntry  = "entry"  // log / system / panel / reply / history entry
	NodeCard   = "card"   // open item card (policy/technical/announced/check)
	NodeStatic = "static" // any other immutable markup between siblings
)

// Fragment kinds. "node" carries a node's own markup; the rest are bodies.
const (
	FragmentNode      = "node"
	FragmentInline    = "inline"
	FragmentBlock     = "block"
	FragmentPanel     = "panel"
	FragmentPanelDiff = "panel_diff"
	FragmentReply     = "reply"
	FragmentFramedDoc = "framed_doc"
)

// BoardJsonSnapshot is the complete authoritative projection plus every
// fragment it references ("board-json-snapshot").
type BoardJsonSnapshot struct {
	Rev         string                      `json:"rev"`
	BoardShell  BoardShellState             `json:"board_shell"`
	TopicOrder  []string                    `json:"topic_order"`
	Topics      map[string]TopicProjection  `json:"topics"`
	ContentDict map[string]RenderedFragment `json:"content_dict"`
}

// BoardJsonDelta is an atomic patch against BaseRev ("board-json-delta").
// A client applies it only when BaseRev equals its canonical rev and every
// fragment the result references is present (retained or in ContentDict);
// otherwise it discards the delta whole and recovers with a snapshot.
// TopicUpserts replace whole topic projections (TopicDelta). TopicOrder is
// nil when unchanged; a non-nil pointer to an empty slice empties the board.
type BoardJsonDelta struct {
	BaseRev      string                      `json:"base_rev"`
	Rev          string                      `json:"rev"`
	BoardShell   *BoardShellState            `json:"board_shell,omitempty"`
	TopicOrder   *[]string                   `json:"topic_order,omitempty"`
	TopicUpserts map[string]TopicDelta       `json:"topic_upserts,omitempty"`
	TopicRemoves []string                    `json:"topic_removes,omitempty"`
	ContentDict  map[string]RenderedFragment `json:"content_dict,omitempty"`
	ContentEvict []string                    `json:"content_evict,omitempty"`
}

// BoardShellState is the board-level state outside the topic run: the shell
// fragment (closed-topic pager, deferred history templates, reply chrome and
// dashboard markers), and the page-level flags the legacy region carried.
type BoardShellState struct {
	Ref         string `json:"ref"`
	Mermaid     bool   `json:"mermaid"`
	Math        bool   `json:"math"`
	CountPolicy int    `json:"count_policy"`
	CountAcks   int    `json:"count_acks"`
	LazyHistory bool   `json:"lazy_history"`
}

// TopicDelta is a whole-topic replacement in a delta. Unchanged nodes keep
// their hashes, so the client's keyed patch touches only changed nodes.
type TopicDelta = TopicProjection

// TopicProjection is one topic's semantic state plus its keyed node tree.
// Semantic fields (state, owner, counts, relations, items) let the client
// guard drafts and detect conflicts; markup comes only from Nodes.
type TopicProjection struct {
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
	Relations   TopicRelations `json:"relations"`
	// Th is the legacy data-th of the assembled section; After is the
	// separator the board template writes after </section>.
	Th    string `json:"th"`
	After string `json:"after"`
	// Root is the key of the topic shell node; Nodes holds every node.
	Root  string                    `json:"root"`
	Nodes map[string]NodeProjection `json:"nodes"`
	// EntriesOrder lists the visible entry and fold-run keys in stream
	// order; Entries describes each (keys eN / pN / system:eN).
	EntriesOrder []string                   `json:"entries_order"`
	Entries      map[string]EntryProjection `json:"entries"`
	// ItemsOrder lists active (open or locked) item keys (item-N) in
	// display order; SettledItems the settled ones rendered in the topic.
	ItemsOrder   []string                  `json:"items_order"`
	Items        map[string]ItemProjection `json:"items"`
	SettledItems []HistoryItemProjection   `json:"settled_items"`
	// Pairings maps a reply entry ID to its panel placement.
	Pairings    map[string]ReplyPairFact `json:"pairings"`
	LazyHistory *LazyHistoryMeta         `json:"lazy_history,omitempty"`
	Mermaid     bool                     `json:"mermaid,omitempty"`
	Math        bool                     `json:"math,omitempty"`
}

// NodeProjection is one keyed node. Ref names its node fragment. Match is a
// compound CSS selector locating the node's root among its parent's element
// children (used as `:scope > <match>`). Children lists child node keys in
// order (shell kinds only). Slots lists body fragment hashes its markup
// references, in document order.
type NodeProjection struct {
	Kind     string   `json:"kind"`
	Ref      string   `json:"ref"`
	Match    string   `json:"match"`
	Children []string `json:"children,omitempty"`
	Slots    []string `json:"slots,omitempty"`
}

// TopicEtaState is the topic state's run clock, when it has one.
type TopicEtaState struct {
	Minutes   int64  `json:"minutes,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	DueAt     string `json:"due_at,omitempty"`
}

// TopicCounts are the authoritative header counters.
type TopicCounts struct {
	Open     int `json:"open"`
	Answered int `json:"answered"`
	Held     int `json:"held"`
	Ack      int `json:"ack"`
}

// TopicRelations are the header's related chips.
type TopicRelations struct {
	Agents  []KeyedChip `json:"agents"`
	Tickets []KeyedChip `json:"tickets"`
	Topics  []KeyedChip `json:"topics"`
	Deps    []KeyedChip `json:"deps"`
}

// KeyedChip is one related chip.
type KeyedChip struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Status string `json:"status,omitempty"`
	Anchor string `json:"anchor,omitempty"`
}

// EntryProjection is one visible stream entry or folded run. Node is its
// node key; Fold names the containing fold run, Panel the panel ID (pN) of a
// panel entry, Item the item key of an item event.
type EntryProjection struct {
	Node       string `json:"node"`
	Kind       string `json:"kind"`
	Parent     string `json:"parent,omitempty"`
	Fold       string `json:"fold,omitempty"`
	Panel      string `json:"panel,omitempty"`
	Item       string `json:"item,omitempty"`
	Historical bool   `json:"historical,omitempty"`
	Current    bool   `json:"current,omitempty"`
}

// ItemProjection is one active item card.
type ItemProjection struct {
	Node   string `json:"node"`
	Class  string `json:"class"`
	Status string `json:"status"`
	Held   bool   `json:"held,omitempty"`
	Entry  string `json:"entry,omitempty"`
}

// HistoryItemProjection is one settled item rendered in the topic.
type HistoryItemProjection struct {
	ID     string `json:"id"`
	Node   string `json:"node,omitempty"`
	Status string `json:"status"`
	Class  string `json:"class"`
}

// ReplyPairFact places a reply beside its panel: Anchor is the single
// element ID that owns the pairing (never duplicated across eN / pN).
type ReplyPairFact struct {
	Reply      string `json:"reply"`
	Panel      string `json:"panel"`
	PanelEntry string `json:"panel_entry"`
	Anchor     string `json:"anchor"`
}

// LazyHistoryMeta describes history the served board left behind gaps.
type LazyHistoryMeta struct {
	Gaps   int  `json:"gaps"`
	Hidden int  `json:"hidden"`
	More   bool `json:"more,omitempty"`
}

// RenderedFragment is immutable Go-rendered, sanitized markup. Frame is set
// for framed_doc bodies: the sandboxed srcdoc placeholder's metadata.
type RenderedFragment struct {
	Hash  string         `json:"hash"`
	Kind  string         `json:"kind"`
	HTML  string         `json:"html,omitempty"`
	Frame *FramedDocSpec `json:"frame,omitempty"`
}

// FramedDocSpec mirrors the framed document placeholder's attributes.
type FramedDocSpec struct {
	Key     string   `json:"key"`
	Topic   string   `json:"topic"`
	Entry   string   `json:"entry,omitempty"`
	Sandbox string   `json:"sandbox"`
	Relay   []string `json:"relay,omitempty"`
}

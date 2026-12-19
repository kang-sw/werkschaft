package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func (in QueuedInput) boardInputIDs() []string {
	if len(in.inboxIDs) != 0 {
		return in.inboxIDs
	}
	// Confirmed steers keep their exact claim names over restart. An
	// empty input may have been folded into another claim, so only infer
	// a missing ID from an unambiguous one-to-one mapping.
	if len(in.boardInboxIDs) == 0 && len(in.InboxClaims) == 1 {
		return []string{(wsinbox.Record{Name: in.InboxClaims[0]}).ID()}
	}
	return in.boardInboxIDs
}

// Only the retained tail can still supply drained chips. Keep IDs parallel to
// that tail, including empty positions for commands and passive wakes.
type boardQueueStamp struct {
	IDs         [][]string                 `json:"ids"`
	Fingerprint string                     `json:"fingerprint"`
	Steers      map[string]boardSteerStamp `json:"steers,omitempty"`
}

// Werk receipts carry a unique, durable ID. Keep their input evidence
// independent of edits to the ordinary queue.
type boardSteerStamp struct {
	IDs             []string `json:"ids"`
	WhiteboardFirst bool     `json:"whiteboard_first,omitempty"`
}

func (rec *Record) boardQueueTail() []QueuedInput {
	if !rec.BoardSidecarEnabled || !rec.topLevelInteractiveLead() {
		return nil
	}
	return rec.Queued[max(0, len(rec.Queued)-wsinbox.DrainedCap):]
}

func validBoardIDs(ids []string) bool {
	for _, id := range ids {
		if _, ok := wsinbox.NameForID(id); !ok {
			return false
		}
	}
	return true
}

// An older writer can preserve the stamp while consuming or editing Queued.
// Bind the IDs to the lead, absolute positions and complete wire inputs.
func (rec *Record) boardQueueFingerprint(tail []QueuedInput, ids [][]string) string {
	left := wsinbox.DrainedCap
	for _, batch := range ids {
		left -= len(batch)
		if left < 0 || !validBoardIDs(batch) {
			return ""
		}
	}
	raw, err := json.Marshal(struct {
		Lead   string
		Count  int
		Inputs []QueuedInput
		IDs    [][]string
	}{rec.ReplyID, len(rec.Queued), tail, ids})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (rec *Record) boardSidecarQueue() json.RawMessage {
	tail := rec.boardQueueTail()
	var stamp boardQueueStamp
	left := wsinbox.DrainedCap
	for i := len(tail) - 1; i >= 0 && left > 0; i-- {
		in := tail[i]
		ids := in.boardInputIDs()
		if (!in.User && !in.WhiteboardFirst) || len(ids) == 0 {
			continue
		}
		if stamp.IDs == nil {
			stamp.IDs = make([][]string, len(tail))
		}
		ids = ids[max(0, len(ids)-left):]
		stamp.IDs[i] = ids
		left -= len(ids)
	}
	if stamp.IDs != nil {
		stamp.Fingerprint = rec.boardQueueFingerprint(tail, stamp.IDs)
		if stamp.Fingerprint == "" {
			stamp.IDs = nil
		}
	}
	if rec.BoardSidecarEnabled && rec.topLevelInteractiveLead() {
		left := wsinbox.DrainedCap
		for i := len(rec.DurableSteers) - 1; i >= 0 && left > 0; i-- {
			s := rec.DurableSteers[i]
			if s.board == nil {
				continue
			}
			if stamp.Steers == nil {
				stamp.Steers = make(map[string]boardSteerStamp)
			}
			b := *s.board
			b.IDs = b.IDs[max(0, len(b.IDs)-left):]
			stamp.Steers[s.ID] = b
			left -= len(b.IDs)
		}
	}
	if stamp.IDs == nil && stamp.Steers == nil {
		return nil
	}
	raw, _ := json.Marshal(stamp)
	return raw
}

func (rec *Record) restoreBoardSidecarQueue() {
	raw := rec.BoardSidecarQueue
	rec.BoardSidecarQueue = nil
	tail := rec.boardQueueTail()
	// Leave room for indentation around each inbox ID, while bounding
	// decoding work even if the optional stamp is malformed.
	if len(raw) == 0 || !rec.BoardSidecarEnabled || !rec.topLevelInteractiveLead() || len(raw) > 384*wsinbox.DrainedCap {
		return
	}
	var stamp boardQueueStamp
	if json.Unmarshal(raw, &stamp) != nil {
		return
	}
	if len(stamp.Steers) > 0 {
		left := wsinbox.DrainedCap
		for i := range rec.DurableSteers {
			s := &rec.DurableSteers[i]
			b, ok := stamp.Steers[s.ID]
			if !ok || s.ID == "" || s.Mail != "" || len(b.IDs) == 0 || len(b.IDs) > left {
				continue
			}
			if validBoardIDs(b.IDs) {
				s.board = &b
				left -= len(b.IDs)
			}
		}
	}
	if len(stamp.IDs) != len(tail) || stamp.Fingerprint == "" {
		return
	}
	if stamp.Fingerprint != rec.boardQueueFingerprint(tail, stamp.IDs) {
		return
	}
	for i, ids := range stamp.IDs {
		tail[i].boardInboxIDs = ids
	}
}

// Immutable across Record copies. Only the active turn can recover deliveries.
// The drained inbox remains the sole source of excerpts, chips and times.
type boardActiveStamp struct {
	IDs         []string `json:"ids"`
	Fingerprint string   `json:"fingerprint"`
}

// A damaged optional stamp must not make the lead record unreadable.
func (s *boardActiveStamp) UnmarshalJSON(raw []byte) error {
	type plain boardActiveStamp
	if len(raw) > 128*wsinbox.DrainedCap || json.Unmarshal(raw, (*plain)(s)) != nil {
		*s = boardActiveStamp{}
	}
	return nil
}

// External root leads do not set TurnOpen. Their accepted prompt is identified
// by the holder and start boundary, independent of the advancing replay cursor.
// A durable prompt additionally has a unique journal ID and no holder.
func (rec *Record) boardTurnFingerprint(ids []string) string {
	if !rec.BoardSidecarEnabled || !rec.topLevelInteractiveLead() || rec.ClosedAt != "" ||
		rec.HandedOffAt != "" || rec.WSKey == "" || rec.ReplyID != wsmailbox.ReplyID(rec.WSKey) ||
		rec.TurnStartedAt == 0 || len(ids) == 0 || len(ids) > wsinbox.DrainedCap || !validBoardIDs(ids) {
		return ""
	}
	var turn string
	if rec.DurableTurn != nil {
		turn = rec.DurableTurn.ID
		if !rec.TurnOpen || turn == "" || rec.HolderID != "" {
			return ""
		}
	} else if rec.HolderID == "" {
		return ""
	}
	raw, _ := json.Marshal(struct {
		Lead, Key, Backend, Holder, Turn string
		Generation, StartSeq, Mark       uint64
		StartedAt                        int64
		Open                             bool
		IDs                              []string
	}{rec.ReplyID, rec.WSKey, rec.Backend, rec.HolderID, turn, rec.OpenGen, rec.TurnStartSeq, rec.TurnMark, rec.TurnStartedAt, rec.TurnOpen, ids})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (rec *Record) validateBoardActive() {
	if s := rec.BoardSidecarActive; s != nil && (s.Fingerprint == "" || s.Fingerprint != rec.boardTurnFingerprint(s.IDs)) {
		rec.BoardSidecarActive = nil
	}
}

func (rec *Record) checkpointBoardInputs(ids []string) {
	rec.BoardSidecarActive = nil
	if fingerprint := rec.boardTurnFingerprint(ids); fingerprint != "" {
		rec.BoardSidecarActive = &boardActiveStamp{IDs: ids, Fingerprint: fingerprint}
	}
}

// Restore only on a verified rejoin or a durable resume. A live retry must
// keep the existing warning cell, including an outstanding asynchronous apply.
func (c *conv) restoreBoardInputs() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rec.validateBoardActive()
	if s := c.rec.BoardSidecarActive; s != nil && c.wbWarning == nil {
		c.setBoardDeliveriesLocked(s.IDs)
	}
}

// BoardInputStamp holds the display projection of a drained delivery. ChipTimes
// parallels ChipIDs for answer attribution and never goes on the board. Text
// likewise never goes on the board: it is the bounded complete delivered
// text retained only in memory (per delivery, on an executor dispatch
// capture) so the dispatch prompt can quote it verbatim. It is never
// marshaled into provenance wire or any on-disk store.
type BoardInputStamp struct {
	InboxID   string   `json:"inbox_id"`
	SentAt    int64    `json:"sent_at"`
	Excerpt   string   `json:"excerpt"`
	ChipTimes []int64  `json:"-"`
	ChipIDs   []string `json:"chip_ids,omitempty"`
	Text      string   `json:"-"`
}

// BoardSidecarDelivery follows one ID while it remains in the resident
// lead's delivered tail. It never retains a record or reader; the cached
// stamp carries only the bounded in-memory Text projection above, never
// the raw record object.
type BoardSidecarDelivery struct {
	id    string
	mu    sync.Mutex
	stamp *BoardInputStamp
}

func (d *BoardSidecarDelivery) ID() string { return d.id }

// Stamp retries unavailable records on the next dispatch. A successful
// read can also yield an empty stamp for an excluded system delivery.
func (d *BoardSidecarDelivery) Stamp(read func() (BoardInputStamp, error)) (BoardInputStamp, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stamp == nil {
		stamp, err := read()
		if err != nil {
			return BoardInputStamp{}, err
		}
		d.stamp = &stamp
	}
	out := *d.stamp
	out.ChipIDs = slices.Clone(out.ChipIDs)
	out.ChipTimes = slices.Clone(out.ChipTimes)
	return out, nil
}

// Publish a fresh slice so a failed handoff can restore the entire previous
// interaction. Reuse the cells themselves, even during an in-flight read.
func (c *conv) setBoardDeliveriesLocked(ids []string) {
	ids = ids[max(0, len(ids)-wsinbox.DrainedCap):]
	known := make(map[string]*BoardSidecarDelivery, len(c.wbInputs))
	for _, d := range c.wbInputs {
		known[d.id] = d
	}
	next := make([]*BoardSidecarDelivery, len(ids))
	for i, id := range ids {
		if known[id] == nil {
			known[id] = &BoardSidecarDelivery{id: id}
		}
		next[i] = known[id]
	}
	c.wbInputs = next
	c.wbWarning = new(BoardSidecarWarning)
}

func boardDeliveryIDs(inputs []*BoardSidecarDelivery) []string {
	var ids []string
	for _, d := range inputs {
		ids = append(ids, d.id)
	}
	return ids
}

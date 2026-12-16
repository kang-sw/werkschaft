package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsinbox"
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

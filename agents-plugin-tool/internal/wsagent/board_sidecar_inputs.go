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
	return in.boardInboxIDs
}

// Only the retained tail can still supply drained chips. Keep IDs parallel to
// that tail, including empty positions for commands and passive wakes.
type boardQueueStamp struct {
	IDs         [][]string `json:"ids"`
	Fingerprint string     `json:"fingerprint"`
}

func (rec *Record) boardQueueTail() []QueuedInput {
	if !rec.BoardSidecarEnabled || !rec.topLevelInteractiveLead() {
		return nil
	}
	return rec.Queued[max(0, len(rec.Queued)-wsinbox.DrainedCap):]
}

// An older writer can preserve the stamp while consuming or editing Queued.
// Bind the IDs to the lead, absolute positions and complete wire inputs.
func (rec *Record) boardQueueFingerprint(tail []QueuedInput, ids [][]string) string {
	left := wsinbox.DrainedCap
	for _, batch := range ids {
		left -= len(batch)
		if left < 0 {
			return ""
		}
		for _, id := range batch {
			if _, ok := wsinbox.NameForID(id); !ok {
				return ""
			}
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
	if stamp.IDs == nil {
		return nil
	}
	stamp.Fingerprint = rec.boardQueueFingerprint(tail, stamp.IDs)
	if stamp.Fingerprint == "" {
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
	if len(raw) == 0 || len(tail) == 0 || len(raw) > 128*wsinbox.DrainedCap {
		return
	}
	var stamp boardQueueStamp
	if json.Unmarshal(raw, &stamp) != nil || len(stamp.IDs) != len(tail) || stamp.Fingerprint == "" {
		return
	}
	if stamp.Fingerprint != rec.boardQueueFingerprint(tail, stamp.IDs) {
		return
	}
	for i, ids := range stamp.IDs {
		tail[i].boardInboxIDs = ids
	}
}

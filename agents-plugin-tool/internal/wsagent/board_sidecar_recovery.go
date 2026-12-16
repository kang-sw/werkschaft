package wsagent

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const boardSidecarInterrupted = "whiteboard executor interrupted by restart. Check the board for partial changes before retrying"

// Discard only inert notices, including a notice whose send raced a crash
// before the request checkpoint. Unrelated dashboard messages stay queued.
func boardSidecarNotice(text string) bool {
	return text == boardSidecarDispatchNotice || strings.HasPrefix(text, "<ws:user ") &&
		strings.HasSuffix(text, ">\n"+boardSidecarDispatchNotice+"\n</ws:user>")
}

// Called instead of refreshHeld before publishing the conversation.
// Reuse this one startup snapshot for both withdrawal and held counts.
func (c *conv) restoreBoardSidecarInbox() {
	records, err := wsinbox.Held(c.inbox)
	if err != nil {
		c.r.logf("agent %s: inspect interrupted dispatch: %v\n", c.id, err)
		return
	}
	remaining := slices.DeleteFunc(records, func(input wsinbox.Record) bool {
		if !boardSidecarNotice(input.Entry.Text()) {
			return false
		}
		if _, err := wsinbox.Cancel(c.inbox, input.Name); err != nil {
			if !errors.Is(err, wsinbox.ErrGone) {
				c.r.logf("agent %s: withdraw interrupted dispatch: %v\n", c.id, err)
				return false
			}
		} else {
			c.inboxMutated(1)
		}
		return true
	})
	c.syncHeldSnapshotLocked(remaining)
}

// A held worker first passes the ordinary holder ownership check. Its replay
// cannot reconstruct the per-intent commit evidence or the inline waiter.
func (c *conv) recoverBoardSidecar() {
	if !c.recoveringBoardSidecar || c.replaying && c.rec.TurnOpen {
		return
	}
	mark := max(c.rec.BoardSidecarMark, c.turnMark)
	if !c.rec.TurnOpen && c.rec.BoardSidecarRequest == "" {
		mark = c.record().Sends
	}
	c.settleOrRetry(TurnInterrupted, boardSidecarInterrupted, mark)
}

func queuedBoardSidecarNotice(q QueuedInput) bool { return boardSidecarNotice(q.Text) }

func boardSidecarInterruption(rec Record) string {
	if rec.BoardSidecarRequest == "" {
		return ""
	}
	address := wsmailbox.ReplyIDPrefix + rec.ReplyID
	if rec.BoardSidecarJSON {
		data, _ := json.Marshal(map[string]string{"status": "failed", "request_id": rec.BoardSidecarRequest, "agent_id": address, "error": boardSidecarInterrupted})
		return string(data)
	}
	return "status: failed\nrequest_id: " + rec.BoardSidecarRequest + "\nagent_id: " + address + "\nerror: " + boardSidecarInterrupted
}

// Fold dispatch ownership and quota into the same child checkpoint that
// consumes the turn. Interim compaction boundaries retain their owner.
func (c *conv) checkpointBoardSidecar(next *Record, res TurnResult, interim bool) {
	if interim || !next.isBoardSidecar() {
		return
	}
	if c.recoveringBoardSidecar {
		next.Queued = slices.DeleteFunc(slices.Clone(next.Queued), queuedBoardSidecarNotice)
		if next.PendingCompaction != nil && next.PendingCompaction.Resume {
			next.PendingCompaction = nil
		}
	}
	if c.usageLimitSettled && res.Status == TurnFailed {
		next.BoardSidecarQuota = true
		next.BoardSidecarResetAt = 0
		if c.failure != nil && c.failure.Kind == wslive.NoticeUsageLimit {
			next.BoardSidecarResetAt = c.failure.ResetsAt
		}
	}
	next.BoardSidecarRequest, next.BoardSidecarMark, next.BoardSidecarJSON = "", 0, false
}

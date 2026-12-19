package wsagent

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const boardSidecarInterrupted = "whiteboard executor interrupted by restart. Check the board for partial changes before retrying"

const maxBoardSidecarReportBytes = 96 << 10

// CheckpointBoardSidecar records an already committed update. The caller
// holds the request lock that settlement needs to prepare its result, so
// serialize directly with the child writer without waiting on its loop.
func (r *Runner) CheckpointBoardSidecar(board, child, request, report string) error {
	c := r.resident(wsmailbox.ReplyID(child))
	if c == nil || request == "" || report == "" || len(report) > maxBoardSidecarReportBytes {
		return errors.New("invalid whiteboard checkpoint")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	if c.closed || c.rec.ClosedAt != "" || c.rec.cloneStaged || !c.rec.BoardSidecarFor(board, child) || c.rec.BoardSidecarRequest != request {
		c.mu.Unlock()
		return conflict("whiteboard request no longer active")
	}
	if c.rec.BoardSidecarInterruption == report && !c.recordDirty {
		c.mu.Unlock()
		return nil
	}
	// The board transaction cannot roll back. Retain the evidence even
	// on failure so the next record flush can carry it without replay.
	c.rec.BoardSidecarInterruption = report
	c.mu.Unlock()
	if c.deferRecordPersist {
		c.recordDirty = true
		return errors.New("whiteboard checkpoint deferred during record transition")
	}
	return c.persistRecord()
}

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
// cannot reconstruct the inline waiter or prove a successful completion.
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
	// An older writer may have preserved the unknown report while
	// starting a different dispatch. Only reuse a matching failure.
	if report := rec.BoardSidecarInterruption; report != "" && len(report) <= maxBoardSidecarReportBytes {
		if rec.BoardSidecarJSON {
			var header struct {
				RequestID string `json:"request_id"`
				Status    string `json:"status"`
			}
			if json.Unmarshal([]byte(report), &header) == nil && header.RequestID == rec.BoardSidecarRequest &&
				(header.Status == "partial" || header.Status == "failed") {
				return report
			}
		} else if line, rest, _ := strings.Cut(report, "\n"); (line == "status: partial" || line == "status: failed") &&
			strings.HasPrefix(rest, "request_id: "+rec.BoardSidecarRequest+"\n") {
			return report
		}
	}
	if rec.BoardSidecarJSON {
		data, _ := json.Marshal(map[string]string{"status": "failed", "request_id": rec.BoardSidecarRequest, "agent_id": address, "error": boardSidecarInterrupted})
		return string(data)
	}
	return "status: failed\nrequest_id: " + rec.BoardSidecarRequest + "\nagent_id: " + address + "\nerror: " + boardSidecarInterrupted
}

// Fold dispatch ownership and quota into the same child checkpoint that
// consumes the turn. Interim compaction boundaries retain their owner.
func (c *conv) checkpointBoardSidecar(next *Record, res TurnResult, interim bool, pendingKey string) {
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
		if next.BoardSidecarResetAt <= 0 {
			// Post-429 backfill only (the legacy >=90% helper): enrich the
			// persisted quarantine when a future reset is known. The
			// in-memory Notice keeps ResetsAt == 0 untouched.
			if at := c.r.quotaResetAt(next.Backend, next.AccountSlotID, next.Model); at > c.r.now().UnixMilli() {
				next.BoardSidecarResetAt = at
			}
		}
		if next.BoardSidecarResetAt <= 0 {
			// Unknown-reset cooldown anchor: stageTurnSettlement already
			// stamped LastActiveAt for this checkpoint; restamp it with
			// subsecond precision so the five-minute bound is exact. A
			// pre-existing unknown-reset quarantine keeps its original
			// anchor, so repeated failures/checks cannot slide the expiry.
			prior := c.record()
			if _, ok := boardSidecarQuotaAnchorMs(prior); !(prior.BoardSidecarQuota && prior.BoardSidecarResetAt <= 0 && ok) {
				next.LastActiveAt = c.r.now().UTC().Format(time.RFC3339Nano)
			} else {
				next.LastActiveAt = prior.LastActiveAt
			}
		}
	} else if res.Status == TurnDone {
		// A successful terminal settlement clears any runtime quarantine
		// in the same staged record; durable settlement writes it before
		// publishing, so readers never see the clear before the checkpoint.
		next.BoardSidecarQuota, next.BoardSidecarResetAt = false, 0
	}
	if pendingKey != "" {
		// The deadline can still win during this write. Leave the bounded
		// interruption report and dispatch intact for ordinary recovery.
		next.BoardSidecarAdmissionKey = pendingKey
		return
	}
	next.clearBoardSidecarDispatch()
}

func (rec *Record) clearBoardSidecarDispatch() {
	rec.BoardSidecarRequest, rec.BoardSidecarMark, rec.BoardSidecarJSON = "", 0, false
	rec.BoardSidecarInterruption, rec.BoardSidecarAdmissionKey = "", ""
}

// Retirement must not publish the turn twice or forget an admitted witness
// on a failed write. Only the loop can start the next dispatch.
func (c *conv) retireBoardSidecarDelivery() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	next := c.record()
	next.clearBoardSidecarDispatch()
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec.clearBoardSidecarDispatch()
	c.mu.Unlock()
	c.recordDirty = false
	return nil
}

// OnBoardSidecarWriteForTest lets MCP integration tests stop a specific
// child at its record write while the waiter and its clock keep running.
func (r *Runner) OnBoardSidecarWriteForTest(id string, hook func(Record) error) bool {
	c := r.resident(id)
	if c == nil {
		return false
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.onPersistRecord = hook
	return true
}

package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// BoardSidecarPromptBase identifies the two daemon-owned prompt resources.
// The zero value disables prompt-based replacement for this snapshot.
type BoardSidecarPromptBase string

// BoundTo prevents an older writer transferring a retained fingerprint to
// another executor. Only the fingerprint is persisted alongside the key.
func (base BoardSidecarPromptBase) BoundTo(childKey string) string {
	if base == "" || childKey == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-binding-v1:%d:%s%d:%s", len(base), base, len(childKey), childKey)
	return hex.EncodeToString(h.Sum(nil))
}

// BindBoardSidecar transfers one live lead's binding after the daemon has
// marked a fresh child. A failed first spawn can clear its own binding
// by naming that child as previousKey and passing an empty childKey.
func (r *Runner) BindBoardSidecar(boardKey, previousKey, childKey string) error {
	if boardKey == "" || childKey == boardKey || strings.TrimSpace(childKey) != childKey ||
		(childKey == "" && (strings.TrimSpace(previousKey) == "" || previousKey == boardKey)) {
		return badRequest("invalid whiteboard executor binding")
	}
	c := r.resident(wsmailbox.ReplyID(boardKey))
	if c == nil || r.stopping.Load() {
		return errClosed
	}
	var err error
	if !c.do(func() { err = c.commitBoardSidecar(boardKey, previousKey, childKey) }) {
		return errClosed
	}
	return err
}

// Run on the lead loop to serialize with closure and rotation. Keep wmu
// through publication so a concurrent record write cannot restore the old key.
func (c *conv) commitBoardSidecar(boardKey, previousKey, childKey string) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	next := c.record()
	if c.boardRoute.Load() != nil || c.closed || c.deferRecordPersist || next.cloneStaged || next.CloneIncomplete || next.RetiredNonRecoverable ||
		next.WSKey != boardKey || !next.topLevelInteractiveLead() || c.r.isChildRecord(next) ||
		next.ClosedAt != "" || next.HandedOffAt != "" || !next.BoardSidecarEnabled {
		return conflict("whiteboard executor requires an enabled live lead")
	}
	if next.BoardSidecarKey != previousKey {
		return conflict("whiteboard executor binding changed")
	}
	if childKey == previousKey {
		return nil
	}
	next.BoardSidecarKey = childKey
	if err := c.writeRecord(next); err != nil {
		return errors.New("could not persist whiteboard executor binding")
	}
	c.mu.Lock()
	c.rec.BoardSidecarKey = childKey
	c.mu.Unlock()
	c.recordDirty = false
	return nil
}

// BoardSidecarExplorerCaller retains the actual worker's depth, tier, policy
// and delivery parent even when its MCP connection uses a forwarding token.
func (r *Runner) BoardSidecarExplorerCaller(boardKey, childKey string) (AgentCaller, error) {
	c := r.resident(wsmailbox.ReplyID(childKey))
	if c == nil || c.isClosed() {
		return AgentCaller{}, errClosed
	}
	rec := c.record()
	if rec.WSKey != childKey || rec.Lead || rec.CompanionRole != "" || rec.ClosedAt != "" ||
		rec.handedOff() || rec.Playbook != "whiteboard-executor" || rec.Parent == nil ||
		rec.Parent.Kind != ParentLead || rec.Parent.ReplyID != wsmailbox.ReplyID(boardKey) {
		return AgentCaller{}, badRequest("invalid whiteboard executor parent")
	}
	return r.holderCaller(rec), nil
}

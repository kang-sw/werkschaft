package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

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

// boardSidecarBindWait bounds an inline-admission binding on the lead loop.
// The bound wait replaces a queued c.do request: the loop only receives on
// boardAdmission between steps, so a step that needs the parent permission
// writer (close, a permission change) can never deadlock against the
// admission read lock the spawning goroutine holds while Admit runs. On
// expiry the bind fails as busy, the spawn unwinds and releases that read
// lock, and the loop step proceeds; a loop merely busy with ordinary work
// reaches its select far sooner.
const boardSidecarBindWait = 15 * time.Second

// BindBoardSidecar transfers one live lead's binding after the daemon has
// marked a fresh child. A failed first spawn can clear its own binding
// by naming that child as previousKey and passing an empty childKey.
// It is BindBoardSidecarPrompt with no prompt base: the stored digest is
// cleared with every key transfer.
func (r *Runner) BindBoardSidecar(boardKey, previousKey, childKey string) error {
	return r.BindBoardSidecarPrompt(boardKey, previousKey, childKey, "")
}

// BindBoardSidecarPrompt atomically transfers the binding and the
// binding-affine prompt fingerprint for exactly childKey (base.BoundTo),
// clearing both when childKey is empty. Naming the already-bound child
// as both previousKey and childKey is a no-op: the digest is never
// stamped onto an unchanged child, which could be a stale executor an
// older writer transferred. The expected previousKey is revalidated in
// the same lead-loop commit, so only the CAS winner's transfer lands and
// a superseded predecessor can be retired only after it.
func (r *Runner) BindBoardSidecarPrompt(boardKey, previousKey, childKey string, base BoardSidecarPromptBase) error {
	if boardKey == "" || childKey == boardKey || strings.TrimSpace(childKey) != childKey ||
		(childKey == "" && (strings.TrimSpace(previousKey) == "" || previousKey == boardKey)) {
		return badRequest("invalid whiteboard executor binding")
	}
	c := r.resident(wsmailbox.ReplyID(boardKey))
	if c == nil || r.stopping.Load() {
		return errClosed
	}
	digest := base.BoundTo(childKey)
	commit := func() error { return c.commitBoardSidecar(boardKey, previousKey, childKey, digest) }
	if c.boardAdmission == nil || c.silent != nil {
		// Conversations without the board admission channel (synthetic
		// fixtures) keep the ordinary queued request transport.
		var err error
		if !c.do(func() { err = commit() }) {
			return errClosed
		}
		return err
	}
	granted := make(chan error, 1)
	timer := time.NewTimer(boardSidecarBindWait)
	defer timer.Stop()
	select {
	case c.boardAdmission <- func() { granted <- commit() }:
	case <-c.done:
		return errClosed
	case <-timer.C:
		return conflict("whiteboard executor binding is busy")
	}
	select {
	case err := <-granted:
		return err
	case <-c.done:
		return errClosed
	}
}

// Run on the lead loop to serialize with closure and rotation. Keep wmu
// through publication so a concurrent record write cannot restore the old key.
func (c *conv) commitBoardSidecar(boardKey, previousKey, childKey, digest string) error {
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
		// Unchanged child: never stamp a digest onto it. childKey == ""
		// cannot reach here (validation rejects an empty previousKey).
		return nil
	}
	next.BoardSidecarKey = childKey
	next.BoardSidecarPromptDigest = digest
	if err := c.writeRecord(next); err != nil {
		return errors.New("could not persist whiteboard executor binding")
	}
	c.mu.Lock()
	c.rec.BoardSidecarKey = childKey
	c.rec.BoardSidecarPromptDigest = digest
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

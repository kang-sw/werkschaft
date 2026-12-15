package wsagent

import (
	"context"
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// The claims transaction changes the authoritative record outside the normal
// patch path. Invalidate its delta base before any writer can reuse it.
func (r *Runner) changeMoveClaims(retry wsmeta.SessionMigrationRetry, commit func(context.Context, wsmeta.SessionMigrationRetry) error) error {
	r.recordBaseMu.Lock()
	defer r.recordBaseMu.Unlock()
	if err := commit(context.Background(), retry); err != nil {
		return err
	}
	delete(r.recordBase, retry.SourceReplyID)
	return nil
}

// The actor owns Mail. Serialize the commit and its in-memory publication
// with every writer, including sends that can still abort the close.
func (c *conv) beginMoveWithClaims(dst string, claimed []string) (wsmeta.SessionMigrationRetry, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if !slices.Equal(c.record().Mail, claimed) {
		return wsmeta.SessionMigrationRetry{}, fmt.Errorf("migration source claims changed during reservation")
	}
	retry, err := c.r.beginMoveTransfer(c.id, dst, claimed, c.r.opts.Now().UnixMilli())
	if err == nil && len(claimed) != 0 {
		c.setMoveClaims(nil)
	}
	return retry, err
}

// Only a failed first transfer can return ownership to Record.Mail. After
// a committed transfer the reverse sweep returns the claims to the queue.
func (c *conv) abortUntransferredMove(retry wsmeta.SessionMigrationRetry) error {
	r := c.r
	if len(retry.ClaimedMail) == 0 {
		return r.forgetSessionRedirect(c.id)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if len(c.record().Mail) != 0 {
		return fmt.Errorf("migration source received new claims before abort")
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if err := r.changeMoveClaims(retry, r.meta.AbortSessionMigrationWithClaims); err != nil {
		return err
	}
	c.setMoveClaims(retry.ClaimedMail)
	r.sessionRedirectCache.remove(c.id)
	return nil
}

// Caller holds wmu. The durable record already owns exactly this slice.
func (c *conv) setMoveClaims(mail []string) {
	c.mu.Lock()
	c.rec.Mail = mail
	c.syncStateLocked()
	c.mu.Unlock()
}

// The common close path logs a failed record write but still stops its
// loop. Never delete the retry based on that in-memory close alone.
func (r *Runner) verifyMoveClose(src, dst string) bool {
	if r.meta == nil {
		return true
	}
	rec, err := r.storedMigrationRecord(src)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: verify retired source: %v\n", src, err)
		return false
	}
	if rec != nil && (rec.ClosedAt == "" || !rec.RetiredNonRecoverable || rec.RedirectTo != dst || len(rec.Mail) != 0) {
		fmt.Fprintf(r.opts.Log, "agent %s: source close not persisted, deferring migration settlement\n", src)
		return false
	}
	return true
}

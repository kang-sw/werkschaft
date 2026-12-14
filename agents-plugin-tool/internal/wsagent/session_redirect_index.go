package wsagent

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// MailRedirect resolves replyID's single-hop Move redirect target from the
// runner's in-memory index without touching disk or wsmeta. Safe to call from
// any goroutine on the hot mailbox-send path.
func (r *Runner) MailRedirect(replyID string) (target string, ok bool) {
	if r == nil || replyID == "" {
		return "", false
	}
	m := r.sessionRedirects.Load()
	if m == nil {
		return "", false
	}
	target, ok = (*m)[replyID]
	return target, ok && target != ""
}

// RetiredByMove reports whether replyID was permanently retired by a session
// Move, checking both the in-memory redirect index and the in-memory record
// flag of any resident or closed conversation. Never performs disk or wsmeta I/O.
func (r *Runner) RetiredByMove(replyID string) bool {
	if r == nil || replyID == "" {
		return false
	}
	if _, ok := r.MailRedirect(replyID); ok {
		return true
	}
	r.mu.Lock()
	c := r.convs[replyID]
	if c != nil {
		r.mu.Unlock()
		c.mu.Lock()
		retired := c.rec.RetiredNonRecoverable
		c.mu.Unlock()
		return retired
	}
	if rec, ok := r.closed[replyID]; ok {
		retired := rec.RetiredNonRecoverable
		r.mu.Unlock()
		return retired
	}
	summary, ok := r.closedIndex[replyID]
	r.mu.Unlock()
	return ok && summary.retiredNonRecoverable
}

// loadSessionRedirectsFromMeta populates the in-memory redirect index from
// wsmeta's durable session_redirects table once during SetMeta. Store entries
// are authoritative over any record-local copies.
func (r *Runner) loadSessionRedirectsFromMeta(store *wsmeta.Store) {
	if r == nil || store == nil {
		return
	}
	rows, err := store.SessionRedirects(context.Background())
	if err != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: load session redirects: %v\n", err)
		}
		return
	}
	if len(rows) == 0 {
		return
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	cur := r.sessionRedirects.Load()
	next := make(map[string]string, len(rows)+redirectMapLen(cur))
	if cur != nil {
		maps.Copy(next, *cur)
	}
	for _, row := range rows {
		if row.SourceReplyID != "" && row.TargetReplyID != "" && row.SourceReplyID != row.TargetReplyID {
			next[row.SourceReplyID] = row.TargetReplyID
		}
	}
	r.sessionRedirects.Store(&next)
}

// mergeSessionRedirectsFromRecords merges record-local Move redirects from a
// startup record batch without overwriting authoritative wsmeta entries already
// loaded into the index.
func (r *Runner) mergeSessionRedirectsFromRecords(records []Record) {
	if r == nil || len(records) == 0 {
		return
	}
	var additions []Record
	cur := r.sessionRedirects.Load()
	for _, rec := range records {
		if !rec.RetiredNonRecoverable || rec.ReplyID == "" || rec.RedirectTo == "" || rec.ReplyID == rec.RedirectTo {
			continue
		}
		if cur != nil {
			if _, exists := (*cur)[rec.ReplyID]; exists {
				continue
			}
		}
		additions = append(additions, rec)
	}
	if len(additions) == 0 {
		return
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	cur = r.sessionRedirects.Load()
	next := make(map[string]string, len(additions)+redirectMapLen(cur))
	if cur != nil {
		maps.Copy(next, *cur)
	}
	changed := false
	for _, rec := range additions {
		if _, exists := next[rec.ReplyID]; !exists {
			next[rec.ReplyID] = rec.RedirectTo
			changed = true
		}
	}
	if changed {
		r.sessionRedirects.Store(&next)
	}
}

// mergeSessionRedirectFromRecord merges one loaded record's Move redirect when
// not already present in the index. Must not be called while holding r.mu or c.mu.
func (r *Runner) mergeSessionRedirectFromRecord(rec Record) {
	if r == nil || !rec.RetiredNonRecoverable || rec.ReplyID == "" || rec.RedirectTo == "" || rec.ReplyID == rec.RedirectTo {
		return
	}
	if cur := r.sessionRedirects.Load(); cur != nil {
		if _, exists := (*cur)[rec.ReplyID]; exists {
			return
		}
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	cur := r.sessionRedirects.Load()
	if cur != nil {
		if _, exists := (*cur)[rec.ReplyID]; exists {
			return
		}
	}
	next := make(map[string]string, redirectMapLen(cur)+1)
	if cur != nil {
		maps.Copy(next, *cur)
	}
	next[rec.ReplyID] = rec.RedirectTo
	r.sessionRedirects.Store(&next)
}

// recordSessionRedirect durably writes a Move redirect tombstone to wsmeta
// (when wired) before publishing src -> dst into the in-memory redirect index.
// Must not be called while holding r.mu or c.mu.
func (r *Runner) recordSessionRedirect(src, dst string, at time.Time) error {
	if !wsdashboard.ValidReplyID(src) {
		return fmt.Errorf("session redirect: invalid source reply-id %q", src)
	}
	if !wsdashboard.ValidReplyID(dst) {
		return fmt.Errorf("session redirect: invalid target reply-id %q", dst)
	}
	if src == dst {
		return fmt.Errorf("session redirect: source and target must differ (%q)", src)
	}
	if at.IsZero() {
		if r.opts.Now != nil {
			at = r.opts.Now()
		} else {
			at = time.Now()
		}
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if r.meta != nil {
		if err := r.meta.PutSessionRedirect(context.Background(), wsmeta.SessionRedirect{
			SourceReplyID: src,
			TargetReplyID: dst,
			RetiredAt:     at.UnixMilli(),
			Reason:        wsmeta.SessionRedirectMove,
		}); err != nil {
			return err
		}
	}
	cur := r.sessionRedirects.Load()
	next := make(map[string]string, redirectMapLen(cur)+1)
	if cur != nil {
		maps.Copy(next, *cur)
	}
	next[src] = dst
	r.sessionRedirects.Store(&next)
	return nil
}

// forgetSessionRedirect removes a Move redirect tombstone during rollback of a
// failed Move, deleting from wsmeta first (when wired) and then from memory.
// Must not be called while holding r.mu or c.mu.
func (r *Runner) forgetSessionRedirect(src string) error {
	if !wsdashboard.ValidReplyID(src) {
		return fmt.Errorf("session redirect: invalid source reply-id %q", src)
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if r.meta != nil {
		if err := r.meta.DeleteSessionRedirect(context.Background(), src); err != nil {
			return err
		}
	}
	cur := r.sessionRedirects.Load()
	if cur == nil {
		return nil
	}
	if _, exists := (*cur)[src]; !exists {
		return nil
	}
	next := make(map[string]string, len(*cur)-1)
	for k, v := range *cur {
		if k != src {
			next[k] = v
		}
	}
	r.sessionRedirects.Store(&next)
	return nil
}

func redirectMapLen(m *map[string]string) int {
	if m == nil {
		return 0
	}
	return len(*m)
}

// retiredByMoveError returns a 409 Conflict when id was permanently retired by
// a Move (either in the redirect index or on rec / in-memory runner state).
func (r *Runner) retiredByMoveError(id string, rec *Record) error {
	target, inIndex := r.MailRedirect(id)
	retired := inIndex
	if !retired && rec != nil {
		retired = rec.RetiredNonRecoverable
	}
	if !retired {
		retired = r.RetiredByMove(id)
	}
	if !retired {
		return nil
	}
	if target == "" && rec != nil {
		target = rec.RedirectTo
	}
	if target == "" {
		if mem, ok := r.memoryRecordOf(id); ok {
			target = mem.RedirectTo
		}
	}
	if target != "" {
		return conflict("session was moved to id:%s and cannot be revived", target)
	}
	return conflict("session was moved and cannot be revived")
}

func retiredByMoveRegistrationError(reg wsdashboard.Registration) error {
	if !reg.RetiredNonRecoverable {
		return nil
	}
	if reg.RedirectTo != "" {
		return conflict("session was moved to id:%s and cannot be revived", reg.RedirectTo)
	}
	return conflict("session was moved and cannot be revived")
}

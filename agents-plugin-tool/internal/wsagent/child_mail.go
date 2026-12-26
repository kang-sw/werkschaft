package wsagent

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

func (r *Runner) now() time.Time {
	if r != nil && r.opts.Now != nil {
		return r.opts.Now()
	}
	return time.Now()
}

// childMailBody formats a settled child turn result for runtime auto-mail.
// Non-empty TurnDone emits the final turn text directly (empty/whitespace-only
// emits "(no final message)"), while TurnFailed/TurnInterrupted emits a
// concise status and error line followed by any final message.
func childMailBody(res TurnResult) string {
	if res.Status == TurnDone {
		if strings.TrimSpace(res.Message) == "" {
			return "(no final message)"
		}
		return res.Message
	}
	var b strings.Builder
	status := res.Status
	if status == "" {
		status = TurnFailed
	}
	fmt.Fprintf(&b, "turn %s", status)
	if errText := strings.Join(strings.Fields(res.Error), " "); errText != "" {
		fmt.Fprintf(&b, ": %s", errText)
	}
	if diag := strings.TrimSpace(res.diagnostic); diag != "" {
		b.WriteString("\n\n")
		b.WriteString(diag)
	}
	if strings.TrimSpace(res.Message) != "" {
		b.WriteString("\n\n")
		b.WriteString(res.Message)
	}
	return b.String()
}

// postChildMail enqueues child-attributed runtime mail at parent's reply-id
// via Options.ChildMail, attaching any matching CollectionMailHold. When the
// delivery is not held by a collection, it wakes the mailbox and signals a
// resident parent's loop to flush any debounced child mail.
func (r *Runner) postChildMail(rec Record, parent ParentRef, text string) error {
	return r.admitChildMail(rec, parent, text, "")
}

// admitChildMail publishes the wake before returning. Callers checkpoint turn
// closure afterward, then finalize the admission witness.
func (r *Runner) admitChildMail(rec Record, parent ParentRef, text, key string) error {
	if r == nil {
		return errors.New("runner is nil")
	}
	if rec.silent != nil || r.IsRouterExplore(rec.ReplyID) || r.IsRouterExplore(parent.ReplyID) {
		return errClosed
	}
	if parent.ReplyID == "" {
		err := errors.New("empty parent reply-id")
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: child mail: %v\n", rec.ReplyID, err)
		}
		return err
	}
	// The runner adds turn errors outside the prepared executor message.
	// Scrub that envelope too, including errors containing a session path.
	if rec.Playbook == "whiteboard-executor" && rec.PlaybookCredential != nil {
		for _, secret := range []string{rec.WSKey, rec.PlaybookCredential.SpawnerKey} {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "[redacted]")
			}
		}
	}
	hold := r.CollectionMail(rec.WSKey, parent.ReplyID)
	if hold != nil && !hold.BeginPost() {
		return nil
	}
	keyed := key != "" && r.opts.ChildMailStore != nil
	if !keyed && r.opts.ChildMail == nil {
		err := errors.New("child mail poster is not configured")
		if hold != nil && key == "" {
			hold.PostFailed()
		}
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: child mail to %s: %v\n", rec.ReplyID, parent.ReplyID, err)
		}
		return err
	}
	replyTo := ""
	if rec.ReplyID != "" {
		replyTo = wsmailbox.ReplyIDPrefix + rec.ReplyID
	}
	env := wsmailbox.Envelope{
		ReplyTo: replyTo,
		Content: text,
		SentAt:  r.now().UTC().Format(time.RFC3339),
	}
	fresh := true
	var err error
	if keyed {
		// A typed nil would install a live queue observer on ordinary mail.
		var observer wsmailbox.QueueHold
		if hold != nil {
			observer = hold
		}
		fresh, err = r.opts.ChildMailStore().AdmitOnce(key, parent.ReplyID, env, observer)
	} else {
		err = r.opts.ChildMail(parent.ReplyID, env, hold)
	}
	if err != nil {
		if hold != nil {
			if key != "" {
				// Store observers run only on commit. Discard this unattached
				// hold without marking its collection member as skipped.
				hold.posting.Store(false)
			} else {
				hold.PostFailed()
			}
		}
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: child mail to %s: %v\n", rec.ReplyID, parent.ReplyID, err)
		}
		return err
	}
	if key != "" {
		// Before any wake: a parent that reads this mail may finish while the
		// child's checkpoint is still being written.
		r.resident(rec.ReplyID).markReported(key)
	}
	if !fresh {
		return nil
	}
	if !hold.FinishPost() {
		wswake.Mailbox.Wake()
		r.flushParentChildMail(parent.ReplyID)
	}
	return nil
}

// postParentNotice enqueues a non-replyable system notice at parent's reply-id
// via Options.ChildMail, then wakes the mailbox and flushes any resident parent.
func (r *Runner) postParentNotice(parent ParentRef, text string) error {
	if r != nil && r.IsRouterExplore(parent.ReplyID) {
		return errClosed
	}
	if parent.ReplyID == "" {
		err := errors.New("empty parent reply-id")
		if r != nil && r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: parent notice: %v\n", err)
		}
		return err
	}
	if r == nil || r.opts.ChildMail == nil {
		err := errors.New("child mail poster is not configured")
		if r != nil && r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: parent notice to %s: %v\n", parent.ReplyID, err)
		}
		return err
	}
	env := wsmailbox.Envelope{
		Label:   wsmailbox.SystemLabel,
		Content: text,
		SentAt:  r.now().UTC().Format(time.RFC3339),
	}
	if err := r.opts.ChildMail(parent.ReplyID, env, nil); err != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: parent notice to %s: %v\n", parent.ReplyID, err)
		}
		return err
	}
	wswake.Mailbox.Wake()
	r.flushParentChildMail(parent.ReplyID)
	return nil
}

// flushParentChildMail requests a nonblocking, coalesced child-mail debounce
// flush on a resident parent conversation's loop. Sets mailDebounce.flush and
// signals mailC under r.mu so a concurrent maybePark observes len(mailC) != 0
// and aborts parking. Parked and open historical associations are woken by
// their mailbox watches; their flush requests survive until registration.
func (r *Runner) flushParentChildMail(id string) {
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	if c := r.convs[id]; c != nil {
		c.mailDebounce.flush.Store(true)
		c.signalMail()
	} else if r.parked[id] || r.historicalLocked(id) {
		if r.parkedMailFlush == nil {
			r.parkedMailFlush = make(map[string]bool)
		}
		r.parkedMailFlush[id] = true
	}
	r.mu.Unlock()
}

// finalizeChildMail retires a witness only after the caller checkpoints delivery.
// Failed appends are retried by the park sweeper. Finalization never wakes.
func (r *Runner) finalizeChildMail(key string) {
	if key == "" {
		return
	}
	r.finalizeChildMails([]string{key})
}

func (r *Runner) finalizeChildMails(keys []string) {
	if r == nil || len(keys) == 0 || r.opts.ChildMailStore == nil {
		return
	}
	if err := r.opts.ChildMailStore().FinalizeAdmissions(keys); err != nil {
		r.childMailRetry.add(keys)
		r.logf("child mail finalize: %v\n", err)
	}
}

// childAdmissionKey reserves 96 bits for the runner and 160 for the intent.
// A runner without a known directory can deduplicate but cannot sweep a ring.
func (r *Runner) childAdmissionKey(rec Record, kind, identity string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%q/%d/%q/%q", rec.ReplyID, rec.OpenGen, kind, identity)))
	if r.childMailScope == "" {
		return fmt.Sprintf("child-%x", digest)
	}
	return fmt.Sprintf("%s%x", r.childMailScope, digest[:20])
}

// childTurnKey uses only persisted turn identity, unchanged by interrupted replay.
func (r *Runner) childTurnKey(rec Record) string {
	if rec.DurableTurn != nil && rec.DurableTurn.ID != "" {
		return r.childAdmissionKey(rec, "turn", "durable:"+rec.DurableTurn.ID)
	}
	return r.childAdmissionKey(rec, "turn", fmt.Sprintf("turn:%d:%d", rec.TurnStartSeq, rec.TurnStartedAt))
}

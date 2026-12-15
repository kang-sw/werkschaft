package wsagent

import (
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
	if r == nil {
		return errors.New("runner is nil")
	}
	if parent.ReplyID == "" {
		err := errors.New("empty parent reply-id")
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: child mail: %v\n", rec.ReplyID, err)
		}
		return err
	}
	hold := r.CollectionMail(rec.WSKey, parent.ReplyID)
	if hold != nil && !hold.BeginPost() {
		return nil
	}
	if r.opts.ChildMail == nil {
		err := errors.New("child mail poster is not configured")
		if hold != nil {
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
	if err := r.opts.ChildMail(parent.ReplyID, env, hold); err != nil {
		if hold != nil {
			hold.PostFailed()
		}
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: child mail to %s: %v\n", rec.ReplyID, parent.ReplyID, err)
		}
		return err
	}
	if hold == nil || !hold.Captured() || !hold.Held() {
		wswake.Mailbox.Wake()
		r.flushParentChildMail(parent.ReplyID)
	}
	return nil
}

// postParentNotice enqueues a non-replyable system notice at parent's reply-id
// via Options.ChildMail, then wakes the mailbox and flushes any resident parent.
func (r *Runner) postParentNotice(parent ParentRef, text string) error {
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
// and aborts parking. External leads and parked conversations are woken by their
// existing mailbox watches; parked flush requests survive until registration.
func (r *Runner) flushParentChildMail(id string) {
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	if c := r.convs[id]; c != nil {
		c.mailDebounce.flush.Store(true)
		c.signalMail()
	} else if r.parked[id] {
		if r.parkedMailFlush == nil {
			r.parkedMailFlush = make(map[string]bool)
		}
		r.parkedMailFlush[id] = true
	}
	r.mu.Unlock()
}

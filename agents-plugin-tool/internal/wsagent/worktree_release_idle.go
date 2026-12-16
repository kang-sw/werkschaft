package wsagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// CloseIdleWorktreeChildren closes only quiet occupants owned by callerKey.
// The release caller holds the checkout spawn reservation and exec fence.
// No cascade is used: descendants in other checkouts remain untouched.
func (r *Runner) CloseIdleWorktreeChildren(ctx context.Context, worktree, callerKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	owned := map[string]bool{}
	for _, id := range r.DescendantIDs(wsmailbox.ReplyID(callerKey)) {
		owned[id] = true
	}
	children := r.ActiveChildrenInWorktree(worktree)
	ids := []string{}
	for _, child := range children {
		if child.BoundBeforeRelease || child.State == AgentClosed {
			continue
		}
		id := strings.TrimPrefix(child.Address, "id:")
		rec, ok := r.memoryRecordOf(id)
		if callerKey == "" || !owned[id] || !ok || rec.WSKey == callerKey ||
			(child.State != AgentIdle && child.State != AgentWaiting && child.State != AgentBackground) {
			return fmt.Errorf("worktree.release refuses %s: %s (%s) is active or not an owned descendant", worktree, child.Address, child.State)
		}
		ids = append(ids, id)
	}
	// Validate every occupant before the first close. Closure rechecks the
	// actual turn/queue/start state atomically with marking each node closed.
	quiet := func(c *conv) bool {
		return !c.closed && !c.parkedOut && len(c.inboxC) == 0 && !c.mailWaitingLocked() &&
			c.held == 0 && !c.hasFreshDiskHeldLocked() && r.execLive(c.id) == 0 && !c.turn && !c.starting && !c.spawnPending && c.bgTasks <= 0 &&
			c.sends <= max(c.settled.mark, c.voided) && len(c.rec.Mail) == 0
	}
	for _, id := range ids {
		c := r.conv(id)
		waited := false
		parkRetries := 0
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			if c == nil {
				if r.worktreeReleaseChildClosed(id) {
					break
				}
				return fmt.Errorf("worktree.release: occupant %s unavailable", id)
			}
			r.atParkBoundary("quiet", c)
			c.mu.Lock()
			if c.parkedOut {
				c.mu.Unlock()
				c = r.retryUnpark(id, parkRetries)
				parkRetries++
				continue
			}
			// Only the checkpoint already covering all sends can make this
			// occupant quiet. Never follow a new turn or a heartbeat retry.
			attempt := c.settling
			if !waited && !c.closed && !c.turn && c.bgTasks <= 0 &&
				c.sends > max(c.settled.mark, c.voided) && attempt != nil && attempt.mark >= c.sends {
				c.mu.Unlock()
				if err := c.waitForSettlementAttempt(ctx, attempt); err != nil {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return ctxErr
					}
					if r.worktreeReleaseChildClosed(id) {
						break
					}
					return fmt.Errorf("worktree.release: occupant %s settlement failed: %w", id, err)
				}
				waited = true
				continue
			}
			ok := quiet(c)
			reasons := []string{}
			if !ok {
				if c.closed {
					reasons = append(reasons, "closed")
				}
				if len(c.inboxC) != 0 {
					reasons = append(reasons, fmt.Sprintf("inbox=%d", len(c.inboxC)))
				}
				if len(c.mailC) != 0 {
					reasons = append(reasons, fmt.Sprintf("mail_queue=%d", len(c.mailC)))
				}
				if c.mailDebounce.armed.Load() {
					reasons = append(reasons, "mail_debounce")
				}
				if c.held != 0 {
					reasons = append(reasons, fmt.Sprintf("held=%d", c.held))
				}
				if c.hasFreshDiskHeldLocked() {
					reasons = append(reasons, "disk_held")
				}
				if n := r.execLive(c.id); n != 0 {
					reasons = append(reasons, fmt.Sprintf("exec_live=%d", n))
				}
				if c.turn {
					reasons = append(reasons, "turn_active")
				}
				if c.starting {
					reasons = append(reasons, "starting")
				}
				if c.spawnPending {
					reasons = append(reasons, "spawn_pending")
				}
				if c.bgTasks > 0 {
					reasons = append(reasons, fmt.Sprintf("bg_tasks=%d", c.bgTasks))
				}
				if c.sends > max(c.settled.mark, c.voided) {
					reasons = append(reasons, fmt.Sprintf("sends=%d", c.sends))
				}
				if len(c.rec.Mail) != 0 {
					reasons = append(reasons, fmt.Sprintf("record_mail=%d", len(c.rec.Mail)))
				}
			}
			c.mu.Unlock()
			if !ok {
				if r.worktreeReleaseChildClosed(id) {
					break
				}
				return fmt.Errorf("worktree.release: occupant %s is active (%s)", id, strings.Join(reasons, ", "))
			}
			break
		}
	}
	for _, id := range ids {
		if r.opts.beforeWorktreeIdleClose != nil {
			r.opts.beforeWorktreeIdleClose(id)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.worktreeReleaseChildClosed(id) {
			continue
		}
		if _, err := r.closeOneWhen(id, func(c *conv) bool {
			return quiet(c) && ctx.Err() == nil
		}); err != nil {
			if err == errExpiryAborted && ctx.Err() != nil {
				return ctx.Err()
			}
			if r.worktreeReleaseChildClosed(id) {
				continue
			}
			return fmt.Errorf("worktree.release: occupant %s became active or could not close: %w", id, err)
		}
		r.releaseParent(id)
	}
	return nil
}

// Wait outside both conversation locks. A child can park and exit its loop
// immediately after publication, in which case the attempt's outcome wins.
func (c *conv) waitForSettlementAttempt(ctx context.Context, attempt *settlementAttempt) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-attempt.done:
		return attempt.err
	case <-c.done:
		select {
		case <-attempt.done:
			return attempt.err
		default:
			return errDaemonDetached
		}
	}
}

// worktreeReleaseChildClosed observes completed close bookkeeping, after the
// process/holder stop. A raced self-close therefore satisfies release safely.
func (r *Runner) worktreeReleaseChildClosed(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary, ok := r.closedIndex[id]
	return ok && !r.parked[id] && summary.state.Status == StatusClosed && r.convs[id] == nil
}

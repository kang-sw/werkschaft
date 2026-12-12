package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// CloseIdleWorktreeChildren closes only quiet occupants owned by callerKey.
// The release caller holds the checkout spawn reservation and exec fence.
// No cascade is used: descendants in other checkouts remain untouched.
func (r *Runner) CloseIdleWorktreeChildren(worktree, callerKey string) error {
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
		if callerKey == "" || !owned[id] || !ok || rec.WSKey == callerKey || (child.State != AgentIdle && child.State != AgentWaiting) {
			return fmt.Errorf("worktree.release refuses %s: %s (%s) is active or not an owned descendant", worktree, child.Address, child.State)
		}
		ids = append(ids, id)
	}
	// Validate every occupant before the first close. Closure rechecks the
	// actual turn/queue/start state atomically with marking each node closed.
	quiet := func(c *conv) bool {
		return !c.closed && !c.parkedOut && len(c.inboxC) == 0 && len(c.mailC) == 0 &&
			c.held == 0 && !c.hasFreshDiskHeldLocked() && r.execLive(c.id) == 0 && !c.turn && !c.starting && !c.spawnPending && c.bgTasks == 0 &&
			c.sends <= max(c.settled.mark, c.voided) && len(c.rec.Mail) == 0
	}
	for _, id := range ids {
		c := r.conv(id)
		if c == nil {
			return fmt.Errorf("worktree.release: occupant %s unavailable", id)
		}
		c.mu.Lock()
		ok := quiet(c)
		c.mu.Unlock()
		if !ok {
			return fmt.Errorf("worktree.release: occupant %s is active", id)
		}
	}
	for _, id := range ids {
		if _, err := r.closeOneWhen(id, quiet); err != nil {
			return fmt.Errorf("worktree.release: close %s: %w", id, err)
		}
		r.releaseParent(id)
	}
	return nil
}

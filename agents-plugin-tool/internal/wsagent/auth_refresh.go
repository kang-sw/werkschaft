package wsagent

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Auth refresh restarts a hosted lead's process so it picks up credentials
// renewed after it started (credentialStaleLocked) or recovers from a login
// failure the harness reported (NoticeLogin). Every state here is RAM-only.
const (
	authRefreshNow       = "now"
	authRefreshInterrupt = "interrupt"
	authRefreshQueue     = "queue"
	authRefreshCancel    = "cancel"
)

type authRefreshRequest struct {
	Mode                     string `json:"mode"`
	ConfirmedBackgroundTasks *int   `json:"confirmed_background_tasks"`
}

// AuthRefresh applies one dashboard refresh action to a lead session:
// now restarts an idle session, interrupt restarts even across a running
// turn, queue restarts at the next idle point (restartIfDue), and cancel
// drops a queued refresh. A restart that would end more background tasks
// than the caller confirmed is refused. An action arriving after the
// session no longer needs a refresh changes nothing.
func (r *Runner) AuthRefresh(id, mode string, confirmedBackgroundTasks int) (State, error) {
	switch mode {
	case authRefreshNow, authRefreshInterrupt, authRefreshQueue, authRefreshCancel:
	default:
		return State{}, badRequest("mode must be one of now, interrupt, queue, cancel")
	}
	if confirmedBackgroundTasks < 0 {
		return State{}, badRequest("confirmed_background_tasks must not be negative")
	}
	return r.act(id, func(c *conv) error { return c.authRefresh(mode, confirmedBackgroundTasks) })
}

// authRefresh runs in the loop.
func (c *conv) authRefresh(mode string, confirmedBackgroundTasks int) error {
	rec := c.record()
	if !rec.Lead {
		return badRequest("auth refresh applies to a lead session only")
	}
	if rec.ClosedAt != "" || rec.handedOff() {
		return endedError(rec)
	}
	if !c.r.credSlotEligible(rec.Backend) {
		return badRequest("auth refresh applies to account-slot harness sessions only")
	}
	if mode == authRefreshCancel {
		c.setAuthRefreshQueued(false)
		return nil
	}
	if !c.authRefreshDue() && !c.authRefreshQueued {
		// A repeated or late click after the refresh already happened.
		return nil
	}
	busy := c.turn || c.compacting || c.compactCommand
	compactionOwnsRestart := busy || c.summaryPending != nil || c.compactPending != nil || c.compactResume
	switch mode {
	case authRefreshQueue:
		if !c.authRefreshQueued {
			c.setAuthRefreshQueued(true)
		}
		if c.proc == nil {
			if compactionOwnsRestart || c.bgTasks > confirmedBackgroundTasks {
				return nil
			}
			// A stopped session after a login failure: its next process
			// starts with the current credentials, so start it now.
			return c.authRefreshRestart()
		}
		// Fires at once when the session already stands idle.
		c.restartIfDue()
		return nil
	case authRefreshNow:
		if busy {
			return &requestError{status: http.StatusConflict, msg: "conversation_busy"}
		}
	}
	if c.proc == nil && compactionOwnsRestart {
		return &requestError{status: http.StatusConflict, msg: "conversation_busy"}
	}
	if c.bgTasks > confirmedBackgroundTasks {
		return &requestError{status: http.StatusConflict, msg: fmt.Sprintf("background_tasks_unconfirmed: %d running", c.bgTasks)}
	}
	return c.authRefreshRestart()
}

func (c *conv) authRefreshRestart() error {
	fmt.Fprintf(c.r.opts.Log, "agent %s: restart to refresh credentials\n", c.rec.ReplyID)
	c.drainShardsForAuthRefresh()
	return c.restartProcess()
}

// drainShardsForAuthRefresh force-drains current shards for c's slot only
// when recovering from an active login failure whose slot has not already
// advanced via AccountSignedIn and whose restart is eligible to proceed.
func (c *conv) drainShardsForAuthRefresh() {
	if c == nil || c.r == nil || c.r.stopping.Load() {
		return
	}
	rec := c.record()
	if !rec.Lead || c.closed || rec.ClosedAt != "" || rec.handedOff() {
		return
	}
	sh, ok := c.r.opts.Holders.(wsholder.ShardHost)
	if !ok {
		return
	}
	harness := strings.TrimSpace(rec.Backend)
	if !c.r.credSlotEligible(harness) ||
		!c.loginFailure() ||
		c.execNotBound(rec) != nil ||
		c.released() != "" ||
		c.r.slotCredGen(harness, rec.AccountSlotID) > c.startCredGen {
		return
	}
	sh.DrainShards(harness, wscred.NormalizeAccountSlotID(rec.AccountSlotID), 0)
}

// authRefreshDue reports whether the session still needs a refresh: a live
// process older than its slot's latest sign-in, or a reported login failure.
func (c *conv) authRefreshDue() bool {
	return c.credentialStaleLocked() || c.loginFailure()
}

func (c *conv) loginFailure() bool {
	return c.failure != nil && c.failure.Kind == wslive.NoticeLogin
}

// authRefreshPending reports a queued refresh restartIfDue should run. Once
// explicitly enqueued, it stays until the user cancels or a fresh launch settles
// it (authRefreshLaunched), even if a login banner recovers first. Without a
// process the flag stays so a failed restart or a stop loses no request. It
// runs in the loop.
func (c *conv) authRefreshPending() bool {
	if !c.authRefreshQueued || c.proc == nil {
		return false
	}
	if !c.r.credSlotEligible(c.rec.Backend) {
		c.setAuthRefreshQueued(false)
		return false
	}
	return true
}

// authRefreshAfterSettingsStop honors a queued refresh once when the turn
// end's settings change stopped the process (applySettings) and nothing
// else started one: the refresh promised a live process, so it starts now
// with the current credentials. A quota failover's continuation, its pooled
// rotation and pending compaction work keep their own start. It runs in the
// loop.
func (c *conv) authRefreshAfterSettingsStop(settingsStopped bool) {
	if !settingsStopped || !c.authRefreshQueued || c.proc != nil || c.closed || c.turn {
		return
	}
	if c.summaryPending != nil || c.compactPending != nil || c.compactResume || c.released() != "" {
		return
	}
	if err := c.authRefreshRestart(); err != nil && rotationPending(err) == nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart: %v\n", c.rec.ReplyID, err)
	}
}

func (c *conv) setAuthRefreshQueued(queued bool) {
	if c.authRefreshQueued == queued {
		return
	}
	c.setStatus(func() { c.authRefreshQueued = queued })
	c.changed(false)
}

// authRefreshLaunched settles a fresh (not attached) lead launch: its
// process holds the current credentials, so a queued refresh and a login
// failure are both resolved.
func (c *conv) authRefreshLaunched() {
	login := c.loginFailure()
	if !c.authRefreshQueued && !login {
		return
	}
	c.setStatus(func() {
		c.authRefreshQueued = false
		if login {
			c.failure = nil
		}
	})
	c.syncHost(false)
	c.changed(false)
}

// recycleStaleChild restarts an idle reusable child whose resident process
// predates its slot's latest sign-in, before any input reaches it. The
// restart's own kick delivers what waits, so the caller must not dispatch
// when it reports true. A child that is not idle keeps its process.
func (c *conv) recycleStaleChild(released string) bool {
	if released != "" || c.rec.Lead || c.rec.Parent == nil || c.r.durableProcess(c.rec.Backend) {
		return false
	}
	// The generation compare is cheap; idleNow scans the runner's children.
	if !c.credentialStaleLocked() || c.compactPending != nil || c.compactResume || !c.idleNow() {
		return false
	}
	if c.execNotBound(c.rec) != nil {
		return false
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: restart to refresh credentials before its next input\n", c.rec.ReplyID)
	if err := c.restartProcess(); err != nil && rotationPending(err) == nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart: %v\n", c.rec.ReplyID, err)
	}
	return true
}

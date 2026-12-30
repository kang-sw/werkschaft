package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// A lead's failure states and MCP recovery. A broken MCP connection is
// first reconnected in-stream (the harness's mcp_reconnect control), which
// keeps the process and its background work. A server that did not come
// back makes the process restart, at the first idle point with no
// background task left: a restart ends the session's background work with
// the process. After such a restart, a server that fails again without
// having connected in the new process restarts nothing more (a restart
// loop): the session shows it broken until it connects again, and the
// user may restart by hand (Runner.Restart).

// syncHost writes the conversation's host state into its live snapshot (unless
// quiet, a replayed line: the replay's end writes the snapshot). Leads carry
// harness background tasks, failures, MCP status, retries, and recursive
// agent-origin ws/exec counts; non-lead workers carry host state only while
// they or their descendants have running agent-origin ws/exec jobs or their
// ACP harness reported a model. ReportedModel is display-only on both.
func (c *conv) syncHost(quiet bool) {
	var selfExec, descExec int
	if c.r != nil {
		selfExec, descExec = c.r.BgExecCounts(c.rec.ReplyID)
	}
	totalExec := selfExec + descExec
	var h *wslive.Host
	if c.rec.Lead {
		h = &wslive.Host{
			BackgroundTasks:   c.bgTasks,
			Background:        copyCount(c.background),
			Monitors:          copyCount(c.monitors),
			BgExecCount:       totalExec,
			BgExecSelf:        selfExec,
			BgExecDesc:        descExec,
			Failure:           c.failure,
			MCPBroken:         c.mcpBroken,
			Retry:             c.retry,
			QuotaContinuation: toLiveQuotaContinuation(c.rec.QuotaContinuation),
			ReportedModel:     c.reportedModel,
		}
	} else if totalExec > 0 || c.reportedModel != "" {
		h = &wslive.Host{
			BgExecCount:   totalExec,
			BgExecSelf:    selfExec,
			BgExecDesc:    descExec,
			ReportedModel: c.reportedModel,
		}
	}
	if c.live.setHost(h, quiet) && !quiet {
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
}

// alert takes a typed failure the harness reported: a conversation line,
// and the session's failure state until a turn succeeds.
func (c *conv) alert(n wslive.Notice, manualOnly, quiet bool) {
	if !quiet && n.Kind == wslive.NoticeUsageLimit && n.ResetsAt <= 0 {
		if at := c.r.quotaResetAt(c.rec.Backend, c.rec.AccountSlotID, c.rec.Model); at > c.r.opts.Now().UnixMilli() {
			n.ResetsAt = at
		}
	}
	c.alerted = true
	if n.Kind == wslive.NoticeUsageLimit {
		c.quotaUsageLimitAlerted = true
	}
	c.setStatus(func() { c.failure = &n })
	if !quiet {
		c.live.notice(n)
	}
	// A harness can report the same failure both before and during settlement.
	if !quiet && n.Kind == wslive.NoticeUsageLimit && !c.quotaUsageLimitHandled {
		c.quotaUsageLimitHandled = true
		c.handleUsageLimitAlert(n, manualOnly)
	}
	c.syncHost(quiet)
	c.changed(quiet)
}

// clearLoginFailureOnActivity clears a stale NoticeLogin once a resumed,
// non-alerted live event proves genuine assistant output or tool completion.
func (c *conv) clearLoginFailureOnActivity(quiet bool) {
	if quiet || c.alerted || !c.loginFailure() {
		return
	}
	c.setStatus(func() { c.failure = nil })
	c.syncHost(quiet)
	c.changed(quiet)
}

// turnSettled clears what a turn's end settles: a retry still shown, and
// the failure state once a turn ended with no failure of any kind.
func (c *conv) turnSettled(turnErr string, quiet, compactCommand bool) {
	alerted := c.alerted
	usageLimitAlerted := c.quotaUsageLimitAlerted
	c.alerted, c.quotaUsageLimitAlerted, c.quotaUsageLimitHandled, c.retry = false, false, false, nil
	c.usageLimitSettled = usageLimitAlerted
	if turnErr == "" && !alerted && c.failure != nil {
		c.setStatus(func() { c.failure = nil })
		c.changed(quiet)
	}
	// A native compaction command settles independently of the work that
	// owns a quota reservation.
	if !quiet && !compactCommand && !usageLimitAlerted && c.hasQuotaContinuation() {
		c.cancelQuotaContinuation(quiet)
	}
	c.syncHost(quiet)
}

// mcpReported takes the MCP server list the harness reported with a turn:
// a connected server is seen unless its init reported missing tools; failed
// servers and connected servers with missing tools remain due for recovery.
func (c *conv) mcpReported(servers []MCPServer, quiet bool) {
	var failed []string
	for _, s := range servers {
		switch s.Status {
		case MCPConnected:
			c.mcpConnected(s.Name)
		default:
			if s.Status == MCPFailed || c.mcpSeen[s.Name] {
				failed = append(failed, s.Name)
			}
		}
	}
	c.syncHost(quiet)
	if len(failed) > 0 && !quiet {
		c.checkMCP(failed)
	}
}

// clearProcessMCP forgets checks and server state owned by a retired process.
// mcpRestarted survives so automatic restarts still have their retry bound.
func (c *conv) clearProcessMCP() {
	c.setStatus(func() { c.mcpBroken = nil })
	c.mcpSeen, c.mcpChecking, c.mcpAgain, c.mcpAgainNames = nil, false, false, nil
	c.mcpReconnectAttempted, c.mcpAgainRefresh = nil, nil
	c.mcpInitToolsMissing, c.rejoinMCPCheck = nil, false
	c.mcpLiveOK = nil
}

// mcpConnected marks a server healthy unless its init tool table is still missing.
func (c *conv) mcpConnected(server string) {
	// Transport alone cannot restore an init-evicted tool table or cancel
	// its deferred restart. Presence and live successes clear this first.
	if c.mcpInitToolsMissing[server] {
		return
	}
	if c.mcpSeen == nil {
		c.mcpSeen = map[string]bool{}
	}
	c.mcpSeen[server] = true
	delete(c.mcpRestarted, server)
	if i := slices.Index(c.mcpBroken, server); i >= 0 {
		c.setStatus(func() { c.mcpBroken = slices.Delete(slices.Clone(c.mcpBroken), i, i+1) })
	}
}

// checkMCP reconnects the process's failed MCP servers in-stream, off the
// loop, since a reconnect answers only once the server has started again:
// named by a failure or forced tool-table refresh, else non-connected
// servers and previously seen servers absent from the status report.
// A check already running takes the names into one more after it.
func (c *conv) checkMCP(failed []string, refresh ...string) {
	refresh = slices.DeleteFunc(slices.Clone(refresh), func(s string) bool { return s == "" })
	mc := controlsFor(c.proc).mcp
	if mc == nil || c.closedMirror.Load() {
		return
	}
	for _, name := range refresh {
		if c.mcpToolBroken == nil {
			c.mcpToolBroken = map[string]bool{}
		}
		c.mcpToolBroken[name] = true
	}
	if c.mcpChecking {
		if len(failed) == 0 && len(refresh) == 0 {
			c.mcpAgain = true
		}
		for _, name := range refresh {
			if !slices.Contains(c.mcpAgainRefresh, name) {
				c.mcpAgainRefresh = append(c.mcpAgainRefresh, name)
			}
		}
		for _, name := range failed {
			if !slices.Contains(c.mcpAgainNames, name) {
				c.mcpAgainNames = append(c.mcpAgainNames, name)
			}
		}
		return
	}
	c.mcpChecking = true
	c.mcpLiveOK = nil
	proc := c.proc
	// Snapshot loop-owned state before the asynchronous status request.
	var seen []string
	for name := range c.mcpSeen {
		seen = append(seen, name)
	}
	go func() {
		var status []MCPServer
		names := slices.Clone(failed)
		for _, name := range refresh {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			st, err := mc.MCPStatus()
			if err != nil {
				c.do(func() { c.mcpChecked(proc, nil, nil, err) })
				return
			}
			status = st
			for _, s := range st {
				if s.Status != MCPConnected {
					names = append(names, s.Name)
				}
			}
			for _, name := range seen {
				if mcpStatusOf(st, name) != MCPConnected && !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		recovered := map[string]bool{}
		for _, name := range names {
			// A repeated missing-tool report proves that reconnect did not
			// restore this process's tools. Fall back to the bounded restart.
			attempt := false
			c.do(func() {
				if c.proc != proc {
					return
				}
				if slices.Contains(refresh, name) && c.mcpReconnectAttempted[name] {
					return
				}
				if c.mcpReconnectAttempted == nil {
					c.mcpReconnectAttempted = map[string]bool{}
				}
				c.mcpReconnectAttempted[name] = true
				attempt = true
			})
			if !attempt {
				recovered[name] = false
				continue
			}
			err := mc.ReconnectMCP(name)
			if err == nil {
				// The reconnect answered; the status report says whether
				// the server is up.
				var st []MCPServer
				if st, err = mc.MCPStatus(); err == nil {
					status = st
				}
			}
			recovered[name] = err == nil && mcpStatusOf(status, name) == MCPConnected
		}
		c.do(func() { c.mcpChecked(proc, status, recovered, nil) })
	}()
}

// mcpChecked takes a check's result in the loop: the servers' status, and
// for each server reconnected whether it came back.
func (c *conv) mcpChecked(proc Process, status []MCPServer, recovered map[string]bool, err error) {
	if proc != c.proc {
		// The process the check asked ended meanwhile.
		return
	}
	c.mcpChecking = false
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: mcp status: %v\n", c.rec.ReplyID, err)
	}
	for _, s := range status {
		if s.Status == MCPConnected {
			c.mcpConnected(s.Name)
		}
	}
	for name, ok := range recovered {
		switch {
		case c.mcpLiveOK[name]:
			continue
		case ok && c.mcpInitToolsMissing[name]:
			fmt.Fprintf(c.r.opts.Log, "agent %s: mcp server %s reconnected without its tools\n", c.rec.ReplyID, name)
			if c.mcpToolBroken == nil {
				c.mcpToolBroken = map[string]bool{}
			}
			c.mcpToolBroken[name] = true
		case ok:
			continue
		default:
			fmt.Fprintf(c.r.opts.Log, "agent %s: mcp server %s did not reconnect\n", c.rec.ReplyID, name)
		}
		if !slices.Contains(c.mcpBroken, name) {
			c.setStatus(func() {
				c.mcpBroken = append(slices.Clone(c.mcpBroken), name)
				slices.Sort(c.mcpBroken)
			})
		}
	}
	if c.wsToolLossEnabled() && slices.Contains(c.mcpBroken, ReservedMCPServer) && (c.turn || c.mcpInitToolsMissing[ReservedMCPServer]) {
		c.wsToolLoss.flag = true
	}
	c.syncHost(false)
	c.changed(false)
	c.mcpLiveOK = nil
	if c.mcpAgain || len(c.mcpAgainNames) != 0 || len(c.mcpAgainRefresh) != 0 {
		names, refresh := c.mcpAgainNames, c.mcpAgainRefresh
		c.mcpAgain, c.mcpAgainNames, c.mcpAgainRefresh = false, nil, nil
		c.checkMCP(names, refresh...)
	}
	if !c.turn {
		c.restartIfDue()
	}
}

// mcpStatusOf is server's status in a status report, or "".
func mcpStatusOf(status []MCPServer, server string) string {
	for _, s := range status {
		if s.Name == server {
			return s.Status
		}
	}
	return ""
}

// mcpRestartDue reports whether a broken server asks for a restart: one
// this process had connected, or one no automatic restart was for yet. It
// is read from the broken list each time, so a server that came back
// (mcpConnected) asks for none.
func (c *conv) mcpRestartDue() bool {
	for _, name := range c.mcpBroken {
		// Transport-connected cannot prove an evicted tool table recovered.
		if c.mcpToolRestarted[name] {
			continue
		}
		if c.mcpSeen[name] || !c.mcpRestarted[name] {
			return true
		}
	}
	return false
}

// restartIfDue restarts the process when a broken MCP connection, a
// stale ws-mcp route (mcpStale) or a queued credential refresh asked for it
// and the session stands at an idle point with no background task, and
// reports whether a new process runs; a failed start leaves none, with its
// error on the session.
func (c *conv) restartIfDue() bool {
	// The idle kick settles accepted compaction work before a process stop
	// can clear it. A dispatched compaction or continuation holds idle.
	if c.compactPending != nil || c.compactResume {
		return false
	}
	storeGone := c.cutoverStoreGone()
	authDue := c.authRefreshPending()
	if !(c.mcpStale || storeGone || c.mcpRestartDue() || authDue) || c.proc == nil || !c.idleNow() {
		return false
	}
	// Held, not dropped: mcpStale and the broken list stay as they are, and
	// BindExecJobs has every conversation reconsider its restart.
	if c.execNotBound(c.record()) != nil {
		return false
	}
	if c.mcpStale {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart for its stale ws-mcp route\n", c.rec.ReplyID)
	} else if storeGone {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart without the exec cutover: its hosted exec jobs are not open\n", c.rec.ReplyID)
	} else if authDue && len(c.mcpBroken) == 0 {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart to refresh credentials (queued)\n", c.rec.ReplyID)
	} else {
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart for MCP servers %v\n", c.rec.ReplyID, c.mcpBroken)
	}
	if c.mcpRestarted == nil {
		c.mcpRestarted = map[string]bool{}
	}
	for _, name := range c.mcpBroken {
		c.mcpRestarted[name] = true
		if c.mcpToolBroken[name] {
			if c.mcpToolRestarted == nil {
				c.mcpToolRestarted = map[string]bool{}
			}
			c.mcpToolRestarted[name] = true
		}
	}
	if authDue {
		c.drainShardsForAuthRefresh()
	}
	if err := c.restartProcess(); err != nil {
		if rotationPending(err) != nil {
			return true
		}
		fmt.Fprintf(c.r.opts.Log, "agent %s: restart: %v\n", c.rec.ReplyID, err)
		return false
	}
	return true
}

// restartProcess ends the process, if any, and starts a new one on the
// same backend session: it takes what is held as its first turn, or waits
// for input like after a turn.
func (c *conv) restartProcess() error {
	if c.companionHold.Load() {
		return errCompanionHandoffHeld
	}
	if err := c.r.checkStoredHarness(c.rec.Backend); err != nil {
		return err
	}
	durable := c.r.durableProcess(c.rec.Backend)
	if durable && c.r.durableStopping.Load() {
		return errDurableStopping
	}
	// Before the stop too: once the daemon is shutting down, a live process
	// is kept for its holder to outlive the daemon (letGo), and no
	// replacement could start.
	if !durable && c.r.stopping.Load() {
		return errRunnerStopping
	}
	// Before the stop: a refused start after it would leave no process to
	// retry from (restartIfDue needs one).
	if err := c.execNotBound(c.record()); err != nil {
		return err
	}
	c.requestStop("")
	return afterRotation(c.startProcess(), func(err error) error {
		if err != nil {
			c.setStatus(func() { c.lastErr = err.Error() })
			c.live.writeSnapshot()
			c.r.notify(c.rec.ReplyID, c.rec.Root)
			return err
		}
		if c.workflowModeStagedStamp != nil {
			// A deferred workflow-mode rotation owns this restart: its
			// stamp is not yet checked-published, so held input must
			// not be kicked (or announced) into the replacement
			// process yet. The rotation owner kicks and notifies only
			// after publication succeeds; on failure it retires the
			// replacement and the input stays held. Restarts without
			// a staged stamp keep the immediate kick below.
			return nil
		}
		c.kick()
		if !c.turn {
			c.armIdle()
		}
		c.r.notify(c.rec.ReplyID, c.rec.Root)
		return nil
	})
}

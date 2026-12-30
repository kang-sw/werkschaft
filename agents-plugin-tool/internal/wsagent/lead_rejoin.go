package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsholder"
)

type leadHolderOwnership uint8

const (
	leadHolderIncomplete leadHolderOwnership = iota
	leadHolderMatched
	leadHolderForeign
)

// A missing legacy field grants no launch proof, but only a supplied,
// contradictory identity proves the holder belongs to someone else.
func classifyLeadHolder(rec Record, id string, info wsholder.Info) (leadHolderOwnership, string) {
	if id != rec.HolderID || info.ID != "" && info.ID != rec.HolderID {
		return leadHolderForeign, "holder ID mismatch"
	}
	if info.Child != nil && info.Child.PID > 0 && rec.HostPID > 0 && info.Child.PID != rec.HostPID {
		return leadHolderForeign, "child PID mismatch"
	}
	var meta holderSession
	if json.Unmarshal(info.Session, &meta) != nil {
		return leadHolderIncomplete, "missing or invalid session descriptor"
	}
	for _, field := range []struct{ name, got, want string }{
		{"kind", meta.Kind, holderKindLead},
		{"backend", meta.Backend, rec.Backend},
		{"session", meta.ReplyID, rec.ReplyID},
	} {
		if field.got != "" && field.got != field.want {
			return leadHolderForeign, field.name + " mismatch"
		}
	}
	if meta.Cwd != "" && canonicalWorktreePath(meta.Cwd) != canonicalWorktreePath(rec.workDir()) {
		return leadHolderForeign, "cwd mismatch"
	}
	if info.ID == "" || meta.Kind == "" || meta.Backend == "" || meta.ReplyID == "" || meta.Cwd == "" ||
		rec.HostPID <= 0 || info.Child == nil || info.Child.PID <= 0 {
		return leadHolderIncomplete, "incomplete holder identity"
	}
	return leadHolderMatched, "matched"
}

// The record snapshot and captured hello are loop-owned, just like workerMCPEnv.
// The public admission mirror lives under c.mu for direct exec callers.
type leadRejoinAdmission struct {
	record     Record
	classified bool
	ownership  leadHolderOwnership
	env        []string
	pid        int
	restoreMCP bool
	// Deferred proof holds only process identity and a readiness signal. The
	// effective launch snapshot stays in the existing conversation record.
	nativeAutoPending bool
	nativeAutoProcGen uint64
	nativeAutoReady   <-chan struct{}
}

func (c *conv) beginLeadRejoin(rec Record) {
	if !rec.Lead || rec.HolderID == "" || c.leadRejoin != nil {
		return
	}
	c.leadRejoin = &leadRejoinAdmission{record: rec}
	c.setStatus(func() { c.leadRejoinBlocked = true })
	c.r.mu.Lock()
	c.r.voidMCPLocked(rec.ReplyID)
	c.r.mu.Unlock()
}

func (c *conv) leadRejoinDenied() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leadRejoinBlocked
}

// No token is installed in the runner here. Backends still get the saved
// secret for output redaction and capture their filtered environment at Started.
func (c *conv) captureLeadRejoinMCP(rec Record) *MCPSession {
	a := c.leadRejoin
	a.restoreMCP = true
	return &MCPSession{URL: rec.MCPURL, Token: rec.MCPToken, Started: func(env []string, pid int) {
		a.env, a.pid = slices.Clone(env), pid
	}}
}

// classifyLeadRejoin is called once per attachment, before replay or live MCP.
// True permits the attached legacy/manual path as well as verified ownership.
func (c *conv) classifyLeadRejoin(id string, info wsholder.Info) bool {
	a := c.leadRejoin
	if a == nil {
		return true
	}
	if a.classified {
		return a.ownership != leadHolderForeign
	}
	ownership, reason := classifyLeadHolder(a.record, id, info)
	if c.r.holders.isRejected(id) {
		ownership, reason = leadHolderForeign, "holder already rejected"
	}
	a.classified, a.ownership = true, ownership
	defer func() {
		// Retirement needs only the holder ID after classification. Do not
		// retain the attach snapshot or captured environment credentials.
		a.record = Record{HolderID: a.record.HolderID}
		a.env = nil
	}()
	fmt.Fprintf(c.r.opts.Log, "agent %s: lead holder ownership: %s\n", a.record.ReplyID, reason)
	if ownership == leadHolderForeign {
		c.r.holders.rejectLead(id)
		c.r.holders.rejectLead(a.record.HolderID)
		c.r.revokeToken(a.record.ReplyID)
		a.env, a.restoreMCP = nil, false
		c.update(func(rec *Record) { rec.forgetMCP() })
		c.clearReplay()
		// processGone detaches, clears the holder/proof and settles the
		// interrupted replay without stopping the foreign process.
		c.processGone()
		return false
	}
	if ownership == leadHolderMatched && c.proc != nil {
		// Verified lead ownership: the sole once-only branch for subsequent
		// launch-proof verification. Never use worker escalation side effects.
		c.queueLeadNativeAutoRejoin(a)
	}
	if c.proc != nil {
		c.restoreLeadRejoinMCP(a)
		c.events = c.proc.Events()
		c.setStatus(func() { c.leadRejoinBlocked = false })
		if gated, ok := c.proc.(interface{ allowHolderReplay() }); ok {
			gated.allowHolderReplay()
		}
	}
	return true
}

func (c *conv) restoreLeadRejoinMCP(a *leadRejoinAdmission) {
	if !a.restoreMCP {
		return
	}
	rec := a.record
	session := c.r.attachMCP(rec.ReplyID, rec.MCPToken, rec.MCPEnv, rec.workDir(), rec.HostPID, rec.Backend)
	if session == nil {
		return
	}
	c.bindExternalLeadMCP(session, rec)
	c.r.markMCPDashboardControl(rec.ReplyID, rec.MCPDashboardControl)
	c.r.markMCPWorkflowMode(rec.ReplyID, appliedWorkflowMode(rec))
	c.r.markMCPExtChatAccess(rec.ReplyID, leadExtChatAccess(rec, true, false))
	c.r.markMCPConvHistoryAccess(rec.ReplyID, rec.MCPHolder == rec.HolderID && rec.MCPConvHistoryAccess)
	c.r.markMCPComputerUseAccess(rec.ReplyID, leadComputerUseAccess(rec, true, false))
	c.r.markMCPComputerUseRemoteAccess(rec.ReplyID, leadComputerUseRemoteAccess(rec, true, false))
	c.rejoinExecCutover(rec)
	c.r.markMCPNativeReadsRemoved(rec.ReplyID, c.rejoinFSCutover(rec))
	session.Started(a.env, a.pid)
	a.env = nil
	if c.r.takeMCPWaitMiss(rec.MCPToken) {
		fmt.Fprintf(c.r.opts.Log, "agent %s: ws-mcp missed wait before restoration\n", rec.ReplyID)
		c.rejoinMCPCheck = true
	}
}

// Failed attach and hidden/released paths may retire without a transport.
// They still need the same census classification before any stop authority.
func (c *conv) leadRetirementReady(id string, inventory wsholder.Listing) bool {
	a := c.leadRejoin
	if a == nil || a.record.HolderID != id {
		return !c.r.holders.isRejected(id)
	}
	if !a.classified {
		for _, info := range inventory.Holders {
			if info.ID == id && info.Attached {
				return c.classifyLeadRejoin(id, info)
			}
		}
		return false
	}
	return a.ownership != leadHolderForeign && !c.r.holders.isRejected(id)
}

// A released conversation will have no later classification callback. Drop its
// unadmitted association and fence sweeps, rather than stopping that process.
func (c *conv) releaseUnadmittedLead(rec Record, hp holderProcess) (Record, bool) {
	if !rec.Lead || !c.leadRejoinDenied() {
		return rec, false
	}
	if a := c.leadRejoin; a != nil && a.classified && a.ownership != leadHolderForeign {
		return rec, false // a failed transport can still have proven stop authority
	}
	c.r.holders.rejectLead(rec.HolderID)
	if hp != nil {
		id, _, _ := hp.HolderInfo()
		c.r.holders.rejectLead(id)
		hp.Detach()
	}
	c.r.revokeToken(rec.ReplyID)
	rec.resetHolder("", 0)
	rec.forgetMCP()
	c.update(func(current *Record) { current.resetHolder("", 0); current.forgetMCP() })
	return rec, true
}

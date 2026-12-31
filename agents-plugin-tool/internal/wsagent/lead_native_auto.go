package wsagent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// leadNativeAutoAttestation binds the exact launch rules and admission policy
// to one holder. Sorting and deduplication never mutate the supplied rules.
func leadNativeAutoAttestation(holderID string, allowed []string) string {
	if holderID == "" || len(allowed) == 0 {
		return ""
	}
	canonical := func(rules []string) []string {
		rules = slices.Clone(rules)
		slices.Sort(rules)
		return slices.Compact(rules)
	}
	digest := sha256.New()
	writeCount := func(n int) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(n))
		digest.Write(size[:])
	}
	writeString := func(value string) {
		writeCount(len(value))
		digest.Write([]byte(value))
	}
	writeRules := func(rules []string) {
		rules = canonical(rules)
		writeCount(len(rules))
		for _, rule := range rules {
			writeString(rule)
		}
	}
	writeString("lead-native-auto:v1")
	writeString(holderID)
	writeRules(allowed)
	writeRules(nativeAutoProtectedExecTools[:])
	writeRules(append(slices.Clone(nativeAutoProtectedExecTools[:]), nativeAutoIndirectOnlyExecTools[:]...))
	return "v1:" + hex.EncodeToString(digest.Sum(nil))
}

// leadNativeAutoAllowedTools is shared by fresh launch and deferred holder
// verification. The caller supplies the launch snapshot and captured mode;
// unavailable resolution fails closed without substituting desired policy.
func (r *Runner) leadNativeAutoAllowedTools(rec Record, mode wsflowmode.ModeID) ([]string, error) {
	if resolve := r.opts.LeadNativeAutoAllowedToolsWithMode; resolve != nil {
		return resolve(rec.Backend, rec.workDir(), rec.WSKey, rec, mode, r.scratchBinding(rec))
	}
	if resolve := r.opts.LeadNativeAutoAllowedTools; resolve != nil {
		return resolve(rec.Backend, rec.workDir(), rec.WSKey, rec)
	}
	return nil, errors.New("native auto MCP allowlist resolver unavailable")
}

func (c *conv) leadNativeAutoRejoinEligible(rec Record) bool {
	return isTopLevelPlainHostedLead(rec) && !rec.WebResearchOnly &&
		c.r.supportsNativeClassification(rec.Backend) &&
		c.r.configuredLeadApprovalStrategy(rec, c.dir) == ApprovalStrategyNativeAuto
}

func (c *conv) noteLeadNativeAutoRejoin(reason string) {
	fmt.Fprintf(c.r.opts.Log, "agent %s: lead native-auto rejoin: %s\n", c.rec.ReplyID, reason)
}

// Queue only after ownership, without consulting the live discovery resolver.
// Its hosts cannot bind until StartForPublication's rejoin barrier returns.
func (c *conv) queueLeadNativeAutoRejoin(a *leadRejoinAdmission) {
	rec := a.record
	if !c.leadNativeAutoRejoinEligible(rec) {
		return
	}
	if _, _, reason := c.leadNativeAutoRejoinSnapshot(rec); reason != "" {
		c.noteLeadNativeAutoRejoin(reason)
		return
	}
	if !a.restoreMCP {
		c.noteLeadNativeAutoRejoin("MCP session unavailable")
		return
	}
	a.nativeAutoPending, a.nativeAutoProcGen = true, c.procGen
	a.nativeAutoReady = c.r.opts.LeadNativeAutoHostsReady
	if a.nativeAutoReady == nil { // standalone runners have no late-bound hosts
		ready := make(chan struct{})
		close(ready)
		a.nativeAutoReady = ready
	}
}

func (c *conv) cancelLeadNativeAutoRejoin(reason string) {
	if a := c.leadRejoin; a != nil && a.nativeAutoPending {
		a.nativeAutoPending, a.nativeAutoReady = false, nil
		c.noteLeadNativeAutoRejoin(reason)
	}
}

func (c *conv) leadNativeAutoRejoinPending() bool {
	a := c.leadRejoin
	return a != nil && a.nativeAutoPending && a.nativeAutoProcGen == c.procGen &&
		c.proc != nil && !c.closedMirror.Load() && !c.quitting
}

func (c *conv) leadNativeAutoRejoinReady() <-chan struct{} {
	if !c.leadNativeAutoRejoinPending() {
		c.cancelLeadNativeAutoRejoin("process replaced or closed")
		return nil
	}
	return c.leadRejoin.nativeAutoReady
}

// Reproject only effective, exact-holder-bound launch facts. Desired settings
// may change while the process still has its original static --allowedTools.
func (c *conv) leadNativeAutoRejoinSnapshot(rec Record) (Record, wsflowmode.ModeID, string) {
	fail := func(reason string) (Record, wsflowmode.ModeID, string) { return Record{}, "", reason }
	if rec.HolderNativeAutoID == "" {
		return fail("launch proof absent")
	}
	if rec.HolderID == "" || rec.HolderNativeAutoID != rec.HolderID {
		return fail("launch proof holder stale")
	}
	if rec.HolderNativeAutoAttestation == "" {
		return fail("attestation absent")
	}
	if !strings.HasPrefix(rec.HolderNativeAutoAttestation, "v1:") {
		return fail("attestation version unsupported")
	}
	digest, err := hex.DecodeString(strings.TrimPrefix(rec.HolderNativeAutoAttestation, "v1:"))
	if err != nil || len(digest) != sha256.Size {
		return fail("attestation fingerprint invalid")
	}
	if rec.MCPHolder != "" && rec.MCPHolder != rec.HolderID {
		return fail("MCP launch snapshot holder stale")
	}
	if rec.MCPHolder == "" || rec.MCPToken == "" || rec.MCPURL == "" || rec.MCPEnv == nil {
		return fail("MCP launch snapshot missing")
	}
	if c.mcpStale || !c.r.servesMCPURL(rec.MCPURL) {
		return fail("MCP launch route or toolset stale")
	}
	if rec.WorkflowModeApplied == "" || rec.WorkflowModeBinding == nil {
		return fail("workflow launch stamp missing")
	}
	if rec.WorkflowModeBinding.HolderID != rec.HolderID {
		return fail("workflow launch stamp holder stale")
	}
	mode, valid := validatedAppliedWorkflowMode(rec)
	if !valid {
		return fail("workflow launch stamp invalid")
	}
	rec.DashboardControlAccess = rec.MCPDashboardControl
	rec.ConvHistoryAccess = rec.MCPConvHistoryAccess
	rec.ExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	rec.ComputerUseAccess = rec.MCPComputerUseAccess
	rec.ComputerUseRemoteAccess = rec.MCPComputerUseRemoteAccess
	rec.ExecCutoverHolder = cutoverHolder(rec.ExecCutoverHolder == rec.HolderID, rec.HolderID)
	rec.NativeReadsRemovedHolder = cutoverHolder(rec.NativeReadsRemovedHolder == rec.HolderID, rec.HolderID)
	return rec, mode, ""
}

// Check the installed, started token as well as its durable snapshot. A saved
// token or route alone does not prove this daemon restored the current session.
func (c *conv) leadNativeAutoRejoinMCPCurrent(rec Record) bool {
	r := c.r
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.mcpTokens[rec.MCPToken]
	if t == nil || r.mcpTokenOf[rec.ReplyID] != rec.MCPToken || t.id != rec.ReplyID ||
		t.harness != rec.Backend || t.cwd != rec.workDir() ||
		t.url != strings.TrimSuffix(rec.MCPURL, legacyExecCutoverRouteMark) || !reflect.DeepEqual(t.env, rec.MCPEnv) {
		return false
	}
	select {
	case <-t.void:
		return false
	default:
	}
	select {
	case <-t.ready:
		return true
	default:
		return false
	}
}

// Runs once on the conversation loop after host readiness, never on the exec
// hot path or under conversation/runner locks across the resolver callback.
func (c *conv) verifyLeadNativeAutoRejoin() {
	a := c.leadRejoin
	if !c.leadNativeAutoRejoinPending() {
		c.cancelLeadNativeAutoRejoin("process replaced or closed")
		return
	}
	a.nativeAutoPending, a.nativeAutoReady = false, nil
	fail := func(reason string) {
		c.noteLeadNativeAutoRejoin(reason)
		c.reconcileLeadPermission()
		if !c.turn {
			c.applySettings()
		}
	}
	rec := c.record()
	if !c.leadNativeAutoRejoinEligible(rec) || c.dirtyPermission {
		fail("current permission intent changed")
		return
	}
	if c.activeMode != "" && c.activeMode != "auto" {
		fail("active permission mode mismatch")
		return
	}
	projection, mode, reason := c.leadNativeAutoRejoinSnapshot(rec)
	if reason != "" {
		fail(reason)
		return
	}
	if !c.leadNativeAutoRejoinMCPCurrent(rec) {
		fail("current MCP token or environment unavailable")
		return
	}
	if c.r.opts.LeadNativeAutoAllowedToolsWithMode == nil && c.r.opts.LeadNativeAutoAllowedTools == nil {
		fail("allowlist resolver unavailable")
		return
	}
	allowed, err := c.r.leadNativeAutoAllowedTools(projection, mode)
	if c.proc == nil || c.procGen != a.nativeAutoProcGen || c.leadRejoin != a || c.closedMirror.Load() || c.quitting {
		c.noteLeadNativeAutoRejoin("process replaced or closed during verification")
		return
	}
	current := c.record()
	next, nextMode, changed := c.leadNativeAutoRejoinSnapshot(current)
	if changed != "" || nextMode != mode || !c.leadNativeAutoRejoinEligible(current) || c.dirtyPermission ||
		(c.activeMode != "" && c.activeMode != "auto") ||
		current.HolderID != rec.HolderID || current.HostPID != rec.HostPID ||
		current.Backend != rec.Backend || current.ReplyID != rec.ReplyID || current.WSKey != rec.WSKey ||
		current.Root != rec.Root || current.workDir() != rec.workDir() ||
		current.HolderNativeAutoAttestation != rec.HolderNativeAutoAttestation ||
		current.MCPToken != rec.MCPToken || current.MCPURL != rec.MCPURL || !reflect.DeepEqual(current.MCPEnv, rec.MCPEnv) ||
		next.DashboardControlAccess != projection.DashboardControlAccess || next.ConvHistoryAccess != projection.ConvHistoryAccess ||
		next.ComputerUseAccess != projection.ComputerUseAccess || next.ComputerUseRemoteAccess != projection.ComputerUseRemoteAccess ||
		!slices.Equal(next.ExtChatAccess, projection.ExtChatAccess) || next.ExecCutoverHolder != projection.ExecCutoverHolder ||
		next.NativeReadsRemovedHolder != projection.NativeReadsRemovedHolder || !c.leadNativeAutoRejoinMCPCurrent(current) {
		fail("launch inputs or current intent changed during verification")
		return
	}
	if err != nil {
		fail("allowlist resolver error") // callback errors may contain credentials
		return
	}
	if len(allowed) == 0 {
		fail("allowlist resolver returned no tools")
		return
	}
	if claudeValidateNativeAutoWSRules(allowed) != nil {
		fail("allowlist resolver returned unsafe rules")
		return
	}
	if leadNativeAutoAttestation(rec.HolderID, allowed) != rec.HolderNativeAutoAttestation {
		fail("attestation fingerprint mismatch")
		return
	}
	c.setStatus(func() { c.launchedNativeAuto = true })
	c.noteLeadNativeAutoRejoin("verified launch proof restored")
}

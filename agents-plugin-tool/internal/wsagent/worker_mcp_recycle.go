package wsagent

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// worker_mcp_recycle.go retains one eligible worker's hosted MCP entry
// across a clean idle stop so the same physical shard host resumes with
// the same bearer token and live HTTP session. The entry is parked
// (fail-closed for new tools/call) before the process stops, and reuse is
// finalized only after the next launch proves the same physical host and
// static hello inputs; anything unprovable takes the fresh-entry path.

// mcpAdmissionState is the fail-closed boundary of one mcpToken. Transitions
// happen under Runner.mu with no other lock held, so an Admit is either
// admitted-and-counted or refused before any handler side effect.
type mcpAdmissionState int

const (
	mcpAdmitActive mcpAdmissionState = iota
	mcpAdmitParked
)

// shardTuple is the proven physical host serving a virtual child.
type shardTuple struct {
	coreGenID, tenantID string
	pid                 int
}

// mcpStaticKey is every non-live input a retained hello was built from.
// Live closures (grants, approval strategy, exec-launch recorder) are
// excluded: they re-resolve against the current conversation by id.
type mcpStaticKey struct {
	url, harness, cwd  string
	env                map[string]string
	cutover            string
	nativeReadsRemoved bool
	extChat            []string
	convHistory        bool
	computerUse        bool
	dashboardControl   bool
	routerExplore      bool
	fwRoot, fwCwd      string
	fwAuthority        wsfs.Authority
	fwScratch          wsfs.ScratchBinding
}

// snapshotOf captures t's static key under Runner.mu from its complete
// hello environment (harness env laid under the ws-mcp entry env, as
// mcpHello built it). routerExplore is the already-started hello's for a
// candidate, the next launch's silent fact for a staged entry.
func snapshotOf(t *mcpToken, helloEnv map[string]string, routerExplore bool) mcpStaticKey {
	k := mcpStaticKey{
		url: t.url, harness: t.harness, cwd: t.cwd,
		env:     mcpEnvWithoutPiToken(helloEnv),
		cutover: t.cutover, nativeReadsRemoved: t.nativeReadsRemoved,
		convHistory: t.convHistoryAccess, computerUse: t.computerUseAccess,
		dashboardControl: t.dashboardControlAccess, routerExplore: routerExplore,
	}
	if len(t.extChatAccess) > 0 {
		k.extChat = slices.Clone(t.extChatAccess)
	}
	if t.fileWrites != nil {
		k.fwRoot, k.fwCwd = t.fileWrites.Root, t.fileWrites.Cwd
		k.fwAuthority, k.fwScratch = t.fileWrites.Authority, t.fileWrites.Scratch
	}
	return k
}

// mcpEnvWithoutPiToken copies a complete hello environment for static
// comparison, dropping only the rotating capability credential
// (EnvPiToken). Keys compare case-sensitively, except on Windows where
// mcpHello already folds duplicates: the fold is canonicalized there so
// Path and PATH stay one variable, as the hello merge treats them. The
// copy never mutates the source map, which records and sessions share.
func mcpEnvWithoutPiToken(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	windows := runtime.GOOS == "windows"
	out := make(map[string]string, len(env))
	for name, value := range env {
		if windows {
			if strings.EqualFold(name, EnvPiToken) {
				continue
			}
			name = strings.ToUpper(name)
		} else if name == EnvPiToken {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (k mcpStaticKey) equal(o mcpStaticKey) bool {
	return k.url == o.url && k.harness == o.harness && k.cwd == o.cwd &&
		maps.Equal(k.env, o.env) && k.cutover == o.cutover &&
		k.nativeReadsRemoved == o.nativeReadsRemoved && slices.Equal(k.extChat, o.extChat) &&
		k.convHistory == o.convHistory && k.computerUse == o.computerUse &&
		k.dashboardControl == o.dashboardControl && k.routerExplore == o.routerExplore &&
		k.fwRoot == o.fwRoot && k.fwCwd == o.fwCwd && k.fwAuthority == o.fwAuthority &&
		k.fwScratch == o.fwScratch
}

// shardIdentity reads the proven tuple for holder id from the local hub,
// or refuses when the hub cannot prove one.
func (r *Runner) shardIdentity(holderID string) (shardTuple, bool) {
	reader, ok := r.opts.Holders.(shardHostIdentityReader)
	if !ok || holderID == "" {
		return shardTuple{}, false
	}
	gen, tenant, pid, ok := reader.ShardHostIdentity(holderID)
	if !ok || gen == "" || tenant == "" || pid <= 0 {
		return shardTuple{}, false
	}
	return shardTuple{coreGenID: gen, tenantID: tenant, pid: pid}, true
}

// admit joins one tools/call to entry t while it is the conversation's
// current, active entry. The release is idempotent and deferred through
// the whole dispatch by the caller.
func (t *mcpToken) admit(conversation string) func() {
	r := t.r
	r.mu.Lock()
	if conversation == "" || t.id != conversation || t.state != mcpAdmitActive ||
		r.mcpTokens[t.token] != t || r.mcpTokenOf[t.id] != t.token {
		r.mu.Unlock()
		return nil
	}
	select {
	case <-t.void:
		r.mu.Unlock()
		return nil
	default:
	}
	t.inflight++
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			t.inflight--
			r.mu.Unlock()
		})
	}
}

// credentials returns the conversation's currently valid capability and
// endpoint for forwarding, or nothing while parked or after revocation.
// The literal credential revoked at idle stop is never revived.
func (t *mcpToken) credentials(conversation string) (string, string, bool) {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if conversation != t.id || t.state != mcpAdmitActive || r.mcpTokens[t.token] != t {
		return "", "", false
	}
	select {
	case <-t.void:
		return "", "", false
	default:
	}
	capability, ok := r.tokenOf[t.id]
	if !ok || capability == "" || r.endpoint == "" {
		return "", "", false
	}
	if wt, ok := r.tokens[capability]; !ok || wt.id != t.id {
		return "", "", false
	}
	return capability, r.endpoint, true
}

// revokeCapabilityForParked atomically revalidates a parked entry at
// process-end cleanup: only when it is still the conversation's current
// parked entry, unvoided, on a runner that is neither closing nor
// stopping does it revoke just the capability token and report true.
// Every negative leaves revocation to the ordinary terminal path, so a
// failed or raced cleanup never leaves a reusable token behind.
func (r *Runner) revokeCapabilityForParked(id string, parked *mcpToken) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing || r.stopping.Load() || parked == nil ||
		r.mcpTokens[parked.token] != parked || r.mcpTokenOf[id] != parked.token ||
		parked.state != mcpAdmitParked {
		return false
	}
	select {
	case <-parked.void:
		return false
	default:
	}
	r.revokeCapabilityLocked(id)
	r.clearPendingMCPRecoveryByIDLocked(id)
	return true
}

// voidParkedMCP terminally voids id's entry when it is parked-retained,
// reporting whether it did. An active entry is never touched here: a
// live or detached process keeps its token for rejoin.
func (r *Runner) voidParkedMCP(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.mcpTokens[r.mcpTokenOf[id]]
	if t == nil || t.state != mcpAdmitParked {
		return false
	}
	r.voidMCPLocked(id)
	return true
}

// sweepParkedMCP is Runner.Close's terminal sweep for parked-retained
// entries: it voids each in RAM and wipes its persisted MCP fields.
// A conversation maybePark evicted from memory keeps its full record in
// r.closed, so the wipe reaches it too; a resident conversation's goes
// through its own update. Active entries are untouched: a detached
// process rejoins in the next daemon with its persisted token. Callers
// run it after every loop has ended, so no new park can appear.
func (r *Runner) sweepParkedMCP() {
	r.mu.Lock()
	ids := make([]string, 0, len(r.mcpTokenOf))
	for id, token := range r.mcpTokenOf {
		if t := r.mcpTokens[token]; t != nil && t.state == mcpAdmitParked {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.mu.Lock()
		conv := r.convs[id]
		rec, closed := r.closed[id]
		r.mu.Unlock()
		switch {
		case conv != nil:
			conv.update(func(rec *Record) {
				rec.Capability = ""
				rec.forgetMCP()
			})
		case closed:
			rec.Capability = ""
			rec.forgetMCP()
			if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
				if r.opts.Log != nil {
					fmt.Fprintf(r.opts.Log, "agent %s: sweep parked MCP record: %v\n", id, err)
				}
			} else {
				r.mu.Lock()
				if _, ok := r.closed[id]; ok {
					r.closed[id] = rec
				}
				r.mu.Unlock()
			}
		}
		r.voidParkedMCP(id)
	}
}

// mcpMarkTargetLocked is the entry start-time marks bind to: the staged
// provisional while a launch is pending, else the current entry. A parked
// candidate's cached fields are never overwritten by the next start.
func (r *Runner) mcpMarkTargetLocked(id string) *mcpToken {
	t := r.mcpTokens[r.mcpTokenOf[id]]
	if t != nil && t.staged != nil {
		return t.staged
	}
	return t
}

// tryWorkerMCPPark is the non-blocking first step of an idle stop. When
// the entry is retention-eligible and no admitted call is in flight, it
// parks the entry in place under Runner.mu (new admits refuse from here)
// and returns it. When admitted calls are still active it reports busy
// instead: the caller keeps the process serving events and re-arms the
// idle timer, because admitted calls may need this very loop to finish
// and parking must never block the loop on a drain. Any other
// ineligibility returns (nil, false) and the stop proceeds as an
// ordinary terminal exit. It runs in the conv loop before anything is
// cleared or closed, so the process, holder and physical-tuple evidence
// are all still live; the stored tuple must already have been proven at
// launch (finalizeWorkerMCPSession) and is only verified here against
// the live host and the actual holder PID, never synthesized at stop.
func (c *conv) tryWorkerMCPPark(reason string) (parked *mcpToken, busy bool) {
	if reason != "idle_timeout" || c.silent != nil || c.proc == nil || c.replaying || c.retiringHolder() {
		return nil, false
	}
	c.mu.Lock()
	rec, closed, quitting, turn, lastErr := c.rec, c.closed, c.quitting, c.turn, c.lastErr
	proc := c.proc
	c.mu.Unlock()
	if closed || quitting || turn || lastErr != "" || rec.Lead || rec.Parent == nil || rec.WebResearchOnly ||
		rec.CloseAfterReport || rec.SessionID == "" || rec.TurnOpen || rec.ClosedAt != "" ||
		(rec.LastTurn != nil && rec.LastTurn.Result.Status != TurnDone) ||
		!c.r.lifecycle(rec.Backend).RetainIdleShardMCP || c.r.stopping.Load() {
		return nil, false
	}
	hp, ok := proc.(holderProcess)
	if !ok {
		return nil, false
	}
	holderID, pid, held := hp.HolderInfo()
	if pid <= 0 {
		// An attached process reports no PID; the record holds it.
		pid = rec.HostPID
	}
	if !held || holderID == "" || pid <= 0 || !strings.HasPrefix(holderID, "gs-") ||
		rec.HolderID != holderID || rec.MCPHolder != holderID || rec.HostPID != pid || !c.isShardHolder() {
		return nil, false
	}
	tuple, tupleOK := c.r.shardIdentity(holderID)
	if !tupleOK || pid != tuple.pid {
		return nil, false
	}
	r := c.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, false
	}
	t := r.mcpTokens[r.mcpTokenOf[rec.ReplyID]]
	if t == nil || t.binding == nil || t.state != mcpAdmitActive || t.id != rec.ReplyID ||
		t.token != rec.MCPToken || r.mcpTokens[t.token] != t || r.mcpTokenOf[t.id] != t.token {
		return nil, false
	}
	select {
	case <-t.ready:
	default:
		return nil, false
	}
	select {
	case <-t.connected:
	default:
		return nil, false
	}
	select {
	case <-t.void:
		return nil, false
	default:
	}
	if !t.tupleOK || t.tuple != tuple {
		return nil, false
	}
	if t.inflight > 0 {
		return nil, true
	}
	t.state = mcpAdmitParked
	t.tuple, t.tupleOK = tuple, true
	t.snapshot, t.snapshotOK = snapshotOf(t, t.hello.Env, t.hello.RouterExplore), true
	return t, false
}

// finalizeWorkerMCPSession runs after startChild exposed the physical
// host, before Started or any credentials are sent. The hub identity is
// read before Runner.mu is taken, and the actual PID startChild reported
// must equal the proven tuple's PID. A plain retention launch records
// that proven tuple on its fresh entry, so a later park verifies a
// launch-time proof instead of synthesizing one at stop. A staged
// launch selects its entry here: a tuple-and-static-key match repoints
// the session at the parked candidate, which STAYS parked through the
// backend's open and is activated only on successful open (see
// activateWorkerMCPSession); any missing or mismatched proof voids the
// candidate and keeps the staged entry as the fresh one, recording the
// proven tuple on it. It reports whether the session was repointed, so
// the caller refreshes the holder record with the selected token.
func (r *Runner) finalizeWorkerMCPSession(session *MCPSession, holderID string, pid int, harnessEnv []string) bool {
	tuple, tupleOK := r.shardIdentity(holderID)
	proven := tupleOK && pid > 0 && tuple.pid == pid
	r.mu.Lock()
	defer r.mu.Unlock()
	staged := r.mcpTokens[session.Token]
	if staged == nil {
		return false
	}
	if staged.candidate == nil {
		if proven && staged.binding != nil {
			staged.tuple, staged.tupleOK = tuple, true
		}
		return false
	}
	candidate := staged.candidate
	staged.candidate = nil
	if candidate.staged == staged {
		candidate.staged = nil
	}
	match := false
	if proven && candidate.binding != nil && candidate.tupleOK && tuple == candidate.tuple &&
		candidate.state == mcpAdmitParked && candidate.snapshotOK &&
		r.mcpTokenOf[staged.id] == candidate.token {
		routerExplore := false
		if conv := r.convs[staged.id]; conv != nil {
			conv.mu.Lock()
			routerExplore = conv.silent != nil
			conv.mu.Unlock()
		}
		helloEnv := mcpHello(harnessEnv, staged.env, staged.cwd, pid, r.opts.DaemonVersion).Env
		match = candidate.snapshot.equal(snapshotOf(staged, helloEnv, routerExplore))
	}
	if match {
		delete(r.mcpTokens, staged.token)
		close(staged.void)
		// Rebind the candidate to the staged launch's selected policy
		// before Started: static marks copy by value (slices cloned, never
		// shared with the discarded staged entry) and FileWrites keeps
		// the staged statics with a Grants closure over the candidate
		// token, so eviction and void checks follow the live entry.
		candidate.cutover = staged.cutover
		candidate.nativeReadsRemoved = staged.nativeReadsRemoved
		candidate.extChatAccess = slices.Clone(staged.extChatAccess)
		candidate.convHistoryAccess = staged.convHistoryAccess
		candidate.computerUseAccess = staged.computerUseAccess
		candidate.dashboardControlAccess = staged.dashboardControlAccess
		if staged.fileWrites != nil {
			fw := *staged.fileWrites
			if conv := r.convs[staged.id]; conv != nil {
				conv.mu.Lock()
				recCopy := conv.rec
				conv.mu.Unlock()
				fw.Grants = conv.mcpFileWrites(candidate, recCopy).Grants
			}
			candidate.fileWrites = &fw
		}
		session.Token, session.URL, session.Connected = candidate.token, candidate.url, candidate.connected
		session.activateRecycle = func() bool {
			return r.activateWorkerMCPSession(candidate)
		}
		return true
	}
	select {
	case <-candidate.void:
	default:
		close(candidate.void)
	}
	delete(r.mcpTokens, candidate.token)
	r.mcpTokens[staged.token] = staged
	r.mcpTokenOf[staged.id] = staged.token
	if proven && staged.binding != nil {
		staged.tuple, staged.tupleOK = tuple, true
	}
	return false
}

// activateWorkerMCPSession admits tools/call on a reused candidate only
// after the backend's open succeeded on the verified physical host.
// A terminal void that raced the open (entry gone, voided, or no longer
// the conversation's current parked entry) fails activation, and the
// caller closes the just-opened process instead of serving it.
func (r *Runner) activateWorkerMCPSession(candidate *mcpToken) bool {
	if candidate == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if candidate.state != mcpAdmitParked || r.mcpTokens[candidate.token] != candidate ||
		r.mcpTokenOf[candidate.id] != candidate.token {
		return false
	}
	select {
	case <-candidate.void:
		return false
	default:
	}
	candidate.state = mcpAdmitActive
	return true
}

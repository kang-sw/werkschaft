package wsagent

import (
	"maps"
	"slices"
	"strings"
	"sync"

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
	mcpAdmitParking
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

// snapshotOf captures t's static key under Runner.mu. routerExplore is the
// already-started hello's for a candidate, the next launch's silent fact
// for a staged entry.
func snapshotOf(t *mcpToken, routerExplore bool) mcpStaticKey {
	k := mcpStaticKey{
		url: t.url, harness: t.harness, cwd: t.cwd,
		env:     mcpEnvWithoutPiToken(t.env),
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

func mcpEnvWithoutPiToken(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for name, value := range env {
		if strings.EqualFold(name, EnvPiToken) {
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
			if t.inflight == 0 && t.drainCh != nil {
				close(t.drainCh)
				t.drainCh = nil
			}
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

// workerMCPRetained reports (holding r.mu not required) whether id's entry
// is parked after a clean idle stop.
func (r *Runner) workerMCPRetained(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.mcpTokens[r.mcpTokenOf[id]]
	return t != nil && t.state == mcpAdmitParked
}

// discardWorkerMCPStaged drops id's provisional next-launch entry without
// touching its parked candidate, for start failures before finalization.
func (r *Runner) discardWorkerMCPStaged(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.discardStagedLocked(id)
}

func (r *Runner) discardStagedLocked(id string) {
	t := r.mcpTokens[r.mcpTokenOf[id]]
	if t == nil || t.staged == nil {
		return
	}
	staged := t.staged
	t.staged = nil
	delete(r.mcpTokens, staged.token)
	close(staged.void)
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

// beginWorkerMCPPark atomically parks id's retained entry: new
// admits refuse from the parking transition, admitted calls drain, then
// the static key and physical tuple are captured. It runs in the conv
// loop before the process is cleared or closed, and returns the parked
// entry or nil when this exit is not a clean retention stop.
func (c *conv) beginWorkerMCPPark(reason string) *mcpToken {
	if reason != "idle_timeout" || c.silent != nil {
		return nil
	}
	c.mu.Lock()
	rec, closed, quitting, turn := c.rec, c.closed, c.quitting, c.turn
	c.mu.Unlock()
	if closed || quitting || turn || rec.Lead || rec.Parent == nil || rec.WebResearchOnly ||
		!c.r.lifecycle(rec.Backend).RetainIdleShardMCP || !c.isShardHolder() {
		return nil
	}
	holderID := rec.HolderID
	if hp, ok := c.proc.(holderProcess); ok {
		if id, _, held := hp.HolderInfo(); held {
			holderID = id
		}
	}
	tuple, ok := c.r.shardIdentity(holderID)
	if !ok {
		return nil
	}
	r := c.r
	r.mu.Lock()
	t := r.mcpTokens[r.mcpTokenOf[rec.ReplyID]]
	if t == nil || t.binding == nil || t.state != mcpAdmitActive {
		r.mu.Unlock()
		return nil
	}
	t.state = mcpAdmitParking
	var drain chan struct{}
	if t.inflight > 0 {
		drain = make(chan struct{})
		t.drainCh = drain
	}
	r.mu.Unlock()
	if drain != nil {
		select {
		case <-drain:
		case <-t.void:
			return nil
		case <-r.quit:
			return nil
		}
	}
	r.mu.Lock()
	if r.mcpTokens[t.token] != t || r.mcpTokenOf[t.id] != t.token {
		r.mu.Unlock()
		return nil
	}
	select {
	case <-t.void:
		r.mu.Unlock()
		return nil
	default:
	}
	t.state = mcpAdmitParked
	t.tuple, t.tupleOK = tuple, true
	t.snapshot, t.snapshotOK = snapshotOf(t, t.hello.RouterExplore), true
	r.mu.Unlock()
	return t
}

// rollbackWorkerMCPPark voids a parked entry whose stop then failed, so a
// failed Close/StopError never leaves a reusable token behind.
func (c *conv) rollbackWorkerMCPPark() {
	c.r.mu.Lock()
	c.r.voidMCPLocked(c.rec.ReplyID)
	c.r.mu.Unlock()
	c.update(func(rec *Record) {
		rec.Capability = ""
		rec.forgetMCP()
	})
}

// finalizeWorkerMCPSession selects the actual entry for a staged launch
// after startChild exposed the physical host, before any credentials are
// sent. It reports whether the session was repointed at the candidate.
func (r *Runner) finalizeWorkerMCPSession(session *MCPSession, holderID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	staged := r.mcpTokens[session.Token]
	if staged == nil || staged.candidate == nil {
		return false
	}
	candidate := staged.candidate
	staged.candidate = nil
	if candidate.staged == staged {
		candidate.staged = nil
	}
	match := false
	if r.mcpTokenOf[staged.id] == candidate.token && candidate.state == mcpAdmitParked && candidate.snapshotOK {
		routerExplore := false
		if conv := r.convs[staged.id]; conv != nil {
			conv.mu.Lock()
			routerExplore = conv.silent != nil
			conv.mu.Unlock()
		}
		if tuple, ok := r.shardIdentity(holderID); ok && candidate.tupleOK && tuple == candidate.tuple &&
			candidate.snapshot.equal(snapshotOf(staged, routerExplore)) {
			match = true
		}
	}
	if match {
		delete(r.mcpTokens, staged.token)
		close(staged.void)
		candidate.state = mcpAdmitActive
		session.Token, session.URL, session.Connected = candidate.token, candidate.url, candidate.connected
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
	return false
}

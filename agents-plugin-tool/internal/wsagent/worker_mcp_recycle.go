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
	computerUseRemote  bool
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
		convHistory: t.convHistoryAccess, computerUse: t.computerUseAccess, computerUseRemote: t.computerUseRemoteAccess,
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
		k.computerUseRemote == o.computerUseRemote &&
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
	r.publishLiveTokensLocked()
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

// deadParkedMCPCandidate is one snapshot of a parked-retained entry whose
// proven physical tuple may have died: the exact token pointer plus the
// tuple proven at launch (full post-start tuple, never synthesized from a
// released virtual holder lookup).
type deadParkedMCPCandidate struct {
	id    string
	tok   *mcpToken
	tuple shardTuple
}

// sweepDeadParkedMCP reaps parked-retained MCP entries whose physical
// shard host is gone. A clean idle stop keeps the entry (and its cached
// HTTP session and goroutines) alive only because the same physical host
// may resume it; once that host exits, no later launch can ever reuse the
// entry, so waiting for one would leak one cached server per idle worker
// until runner shutdown. This sweep bounds that lifetime by the proven
// host's liveness instead.
//
// It snapshots proven tuples and exact token pointers under Runner.mu,
// probes each distinct physical host/PID once with opts.Alive outside all
// locks (snapshot work is bounded by the live in-memory parked entries),
// and treats only a negative answer as death evidence: a live answer —
// including a PID another process has since reused — always retains the
// entry, and the post-start tuple check at the next launch still decides
// reuse. A nil Alive (bare test harnesses that never defaulted it) skips
// the sweep entirely. The runner's one periodic park sweep calls this
// regardless of ParkIdleChildren; there is no per-worker timer.
//
// Reaping voids the hosted entry and wipes only the record's MCP fields:
// the capability maps and the record's Capability are never touched (the
// capability was already revoked at idle stop, and a concurrently issued
// replacement must survive), and the conversation stays resident-idle or
// parked and resumable with a fresh attach on its next launch. Active,
// starting (provisional/staged), and replaced entries are never touched:
// every reap revalidates the exact token pointer, its current id mapping,
// parked state, proven tuple, and absence of a provisional under
// Runner.mu before voiding.
func (r *Runner) sweepDeadParkedMCP() {
	if r.opts.Alive == nil {
		return
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	var cands []deadParkedMCPCandidate
	tuples := map[shardTuple]struct{}{}
	for id, token := range r.mcpTokenOf {
		t := r.mcpTokens[token]
		if t == nil || t.state != mcpAdmitParked || !t.tupleOK || t.tuple.pid <= 0 || t.staged != nil {
			continue
		}
		select {
		case <-t.void:
			continue
		default:
		}
		cands = append(cands, deadParkedMCPCandidate{id: id, tok: t, tuple: t.tuple})
		tuples[t.tuple] = struct{}{}
	}
	r.mu.Unlock()
	if len(cands) == 0 {
		return
	}
	dead := make(map[shardTuple]bool, len(tuples))
	for tuple := range tuples {
		if !r.opts.Alive(tuple.pid) {
			dead[tuple] = true
		}
	}
	if len(dead) == 0 {
		return
	}
	slices.SortFunc(cands, func(a, b deadParkedMCPCandidate) int {
		return strings.Compare(a.id, b.id)
	})
	for _, cand := range cands {
		if dead[cand.tuple] {
			r.reapDeadParkedMCP(cand)
		}
	}
}

// parkedMCPEntryCurrentLocked reports whether cand still names the
// conversation's current parked-retained entry with no provisional launch
// attached. Caller holds Runner.mu.
func (r *Runner) parkedMCPEntryCurrentLocked(cand deadParkedMCPCandidate) bool {
	t := cand.tok
	if t == nil || t.staged != nil || t.state != mcpAdmitParked || !t.tupleOK || t.tuple != cand.tuple ||
		r.mcpTokens[t.token] != t || r.mcpTokenOf[cand.id] != t.token {
		return false
	}
	select {
	case <-t.void:
		return false
	default:
	}
	return true
}

// reapDeadParkedMCP dispatches one dead-host candidate to its record
// owner: a resident conversation's loop, or the parked-out record under
// the grant rendezvous. A conversation that is neither (closing,
// unparking, or already gone) is left for the next sweep, never woken.
func (r *Runner) reapDeadParkedMCP(cand deadParkedMCPCandidate) {
	r.mu.Lock()
	c := r.convs[cand.id]
	parked := r.parked[cand.id]
	r.mu.Unlock()
	switch {
	case c != nil:
		r.reapDeadParkedMCPResident(c, cand)
	case parked:
		r.reapDeadParkedMCPClosed(cand)
	}
}

// reapDeadParkedMCPResident serializes the reap through the resident
// conversation's loop with a nonblocking send: a busy loop simply defers
// the reap to the next sweep instead of stalling the sweeper behind it.
// Inside the loop the callback rechecks the loop-owned state (no
// process, not closed/parked-out/expiring, record still naming the exact
// entry) before voiding under Runner.mu, then wipes the record through
// the loop's own update, again only while it still names that entry.
func (r *Runner) reapDeadParkedMCPResident(c *conv, cand deadParkedMCPCandidate) {
	if c == nil || c.silent != nil {
		return
	}
	select {
	case c.reqs <- func() {
		c.mu.Lock()
		if c.silent != nil || c.closed || c.parkedOut || c.expiring || c.proc != nil || c.rec.MCPToken != cand.tok.token {
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		r.mu.Lock()
		if r.closing || !r.parkedMCPEntryCurrentLocked(cand) {
			r.mu.Unlock()
			return
		}
		c.mu.Lock()
		recorded := c.proc == nil && c.rec.MCPToken == cand.tok.token
		c.mu.Unlock()
		if !recorded {
			r.mu.Unlock()
			return
		}
		r.voidMCPLocked(cand.id)
		r.mu.Unlock()
		_ = c.update(func(rec *Record) {
			if rec.MCPToken == cand.tok.token {
				rec.forgetMCP()
			}
		})
	}:
	case <-c.done:
	case <-r.quit:
	default:
	}
}

// reapDeadParkedMCPClosed reaps a parked-out record without waking it.
// The slot's grantRendezvous serializes with rehydration (unpark waits
// there after publishing its marker, so a synthetic unparking marker —
// which could eat a parked mail watch event — is never needed): under
// the rendezvous, Runner.mu rechecks ownership (still parked, no
// resident loop, no unparking or expiry transition, record still naming
// the exact entry), the entry is voided and r.closed updated before
// Runner.mu drops, and the record persists outside Runner.mu while an
// unpark snapshot taken afterwards already sees the wiped fields.
func (r *Runner) reapDeadParkedMCPClosed(cand deadParkedMCPCandidate) {
	slot := r.permissionSlot(cand.id, wsdashboard.SessionDir(r.opts.Dir, cand.id))
	slot.grantRendezvous.Lock()
	defer slot.grantRendezvous.Unlock()
	r.mu.Lock()
	if r.closing || !r.parked[cand.id] || r.convs[cand.id] != nil ||
		r.unparking[cand.id] != nil || r.expiring[cand.id] != nil ||
		!r.parkedMCPEntryCurrentLocked(cand) {
		r.mu.Unlock()
		return
	}
	rec, ok := r.closed[cand.id]
	if !ok || rec.MCPToken != cand.tok.token {
		r.mu.Unlock()
		return
	}
	r.voidMCPLocked(cand.id)
	rec.forgetMCP()
	r.closed[cand.id] = rec
	r.mu.Unlock()
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, cand.id), rec); err != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: reap dead-host parked MCP record: %v\n", cand.id, err)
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
		rec.CloseAfterReport || rec.WSToolLoss != nil || rec.SessionID == "" || rec.TurnOpen || rec.ClosedAt != "" ||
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

// mcpForwarding reports whether t's binding carries forwarding
// credentials. Reuse requires the same forwarding role on the parked
// candidate and the staged entry: a changed role cannot reuse.
func mcpForwarding(t *mcpToken) bool {
	return t.binding != nil && t.binding.Credentials != nil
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
	defer r.publishLiveTokensLocked()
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
		(candidate.fileWrites != nil) == (staged.fileWrites != nil) &&
		mcpForwarding(candidate) == mcpForwarding(staged) &&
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
		r.touchLiveTokenLocked(staged.token)
		close(staged.void)
		// Exact policy and tuple match: keep the candidate's own marks
		// and fileWrites untouched. Snapshot equality already proves the
		// marks the same, and the cached HTTP session holds the
		// candidate's fileWrites pointer, so overwriting either with the
		// staged entry's equal copies would break the in-place reuse.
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
	r.touchLiveTokenLocked(candidate.token)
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

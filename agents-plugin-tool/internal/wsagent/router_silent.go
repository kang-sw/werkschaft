package wsagent

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// SilentReport is a daemon-owned, single-process binding. No key, playbook
// metadata, instruction or restored record can opt into this mode.
type silentReport struct {
	backend string
	dir     string
	leadID  string
	gen     uint64
	revoked atomic.Bool
	board   *boardRoute // nil for reusable explorers
	// cardID is the router card the current turn answers. The MCP handler
	// goroutine reads it, so it is atomic: set on every new or reused turn,
	// cleared under the child mutex at settle.
	cardID atomic.Pointer[string]
	// After publication only the child loop touches prompt and receipt.
	prompt  string
	receipt chan TurnResult
}

// The underscore excludes these identities from both generations of the
// session store's filename grammar, including ordinary key restoration.
const routerKeyPrefix = "router_"

// IsRouterExploreKey is a denial guard only. A key cannot prove ownership.
func IsRouterExploreKey(key string) bool {
	return strings.HasPrefix(key, routerKeyPrefix)
}

// RouterEscalateTool is the plain explorer's only Lead-facing tool. It is
// never a board executor's, and it is not mail: the runner resolves the
// Lead and card from the caller's live binding (RouterEscalate).
const RouterEscalateTool = "router.escalate_to_lead"

var routerExploreTools = []string{
	"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols", "tickets.query",
	"git.status", "git.diff", "git.log", "transcript.read", "transcript.search",
	"whiteboard.query", "agenda.list", "agent.list",
	RouterEscalateTool,
}

// IsRouterLeadReadTool limits implicit owner targeting to these three reads.
// Transcript tools keep their own explicit target and ownership checks.
func IsRouterLeadReadTool(name string) bool {
	switch name {
	case "whiteboard.query", "agenda.list", "agent.list":
		return true
	}
	return false
}

// IsRouterExploreTool uses the same canonical names as the launch profile.
func IsRouterExploreTool(name string) bool {
	return slices.Contains(routerExploreTools, name)
}

// RouterExploreRoot is the only MCP identity lookup for a silent worker.
// Launch admission precedes the HTTP handshake, so check the resolved token
// here, separately from the lifecycle checks in routerExploreOwns.
func (r *Runner) RouterExploreRoot(callerID, callerKey string) (string, bool) {
	if r == nil {
		return "", false
	}
	c := r.resident(callerID)
	if c == nil || c.silent == nil || !r.routerExploreOwns(callerID, callerKey, c.silent.leadID) {
		return "", false
	}
	c.mu.Lock()
	root := c.rec.Root
	c.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.mcpTokens[r.mcpTokenOf[callerID]]
	if t == nil || t.id != callerID || r.convs[callerID] != c || c.silent.revoked.Load() ||
		!t.hello.RouterExplore || t.hello.Env[EnvAgentSessionKey] != callerKey {
		return "", false
	}
	select {
	case <-t.connected:
		return root, true
	default:
		return "", false
	}
}

// RouterExploreLead names the owning Lead of a live, connected, non-board
// silent explorer after re-proving the RouterExploreRoot binding. It is the
// only owner relation the MCP cache guard admits, for fs.read of that Lead's
// inbox attachments; it never grants lineage or a session of its own.
func (r *Runner) RouterExploreLead(callerID, callerKey string) (string, bool) {
	if r == nil {
		return "", false
	}
	c := r.resident(callerID)
	if c == nil || c.silent == nil || c.silent.board != nil || c.silent.leadID == "" {
		return "", false
	}
	if _, ok := r.RouterExploreRoot(callerID, callerKey); !ok || r.resident(callerID) != c {
		return "", false
	}
	return c.silent.leadID, true
}

// RouterExploreRead resolves only the three implicit owning-Lead reads for
// an authenticated plain explorer. Call it at dispatch, never for discovery
// or caching: the returned key is a transient target, not worker authority.
func (r *Runner) RouterExploreRead(callerID, callerKey, tool string) (leadKey string, children []AgentChild, ok bool) {
	if !IsRouterLeadReadTool(tool) {
		return "", nil, false
	}
	leadID, ok := r.RouterExploreLead(callerID, callerKey)
	if !ok {
		return "", nil, false
	}
	c := r.resident(callerID)
	lead, proj, ok := r.routerLead(leadID)
	if !ok || c == nil || c.silent == nil || c.silent.gen != lead.OpenGen {
		return "", nil, false
	}
	if mode, restricted := parentWorkflowModeSpec(routerLeadWorkflowMode(lead, proj)); restricted && mode.HidesTool(tool) {
		return "", nil, false
	}
	if tool == "agent.list" {
		cfg := r.opts.Config
		cfg.RepoRoot = lead.Root
		caller := LeadCaller(lead.ReplyID, lead.Root, lead.Backend, cfg)
		caller.VerifiedBackend, caller.PolicyKey = lead.Backend, lead.WSKey
		children = r.agentList(r.Children(caller.Parent), true)
	}
	return lead.WSKey, children, true
}

// RouterExploreActive rechecks the live binding even for local read tools.
func (r *Runner) RouterExploreActive(callerID, callerKey string) bool {
	_, ok := r.RouterExploreRoot(callerID, callerKey)
	return ok
}

// RouterTranscriptOwns is the dashboard's optional direct Lead exception.
// Each eligible role must prove its own live binding and caller key.
func (r *Runner) RouterTranscriptOwns(callerID, callerKey, leadID string) bool {
	if r == nil {
		return false
	}
	c := r.resident(callerID)
	if c == nil || callerKey == "" || wsmailbox.ReplyID(callerKey) != callerID {
		return false
	}
	if c.silent == nil {
		return r.boardTranscriptOwns(c, callerKey, leadID)
	}
	return c.silent.leadID == leadID && r.RouterExploreActive(callerID, callerKey)
}

// routerLead snapshots a resident lead's record together with its RAM
// workflow projection under the same c.mu hold, so router admission can
// settle the lead's workflow from one coherent pair (see
// routerLeadWorkflowMode) without resolving config or touching disk
// while later holding the child's lock.
func (r *Runner) routerLead(id string) (Record, workflowModeProjection, bool) {
	c := r.resident(id)
	if c == nil || r.stopping.Load() {
		return Record{}, workflowModeProjection{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.rec
	return rec, c.workflowMode, !c.closed && !c.parkedOut && !c.hidden && !c.isForeign() && !c.migrationHold.Load() &&
		rec.ClosedAt == "" && !rec.handedOff() && rec.topLevelInteractiveLead() &&
		rec.WSKey != "" && rec.ReplyID == id && wsmailbox.ReplyID(rec.WSKey) == id
}

// IsRouterExplore is a denial guard for ordinary delivery and tool admission.
// It intentionally also covers a revoked worker until the runner removes it.
func (r *Runner) IsRouterExplore(id string) bool {
	if r == nil {
		return false
	}
	c := r.resident(id)
	return c != nil && c.silent != nil
}

func (r *Runner) routerExploreOwns(callerID, callerKey, leadID string) bool {
	c := r.resident(callerID)
	if c == nil || c.silent == nil || strings.TrimSpace(callerKey) == "" ||
		wsmailbox.ReplyID(callerKey) != callerID || c.silent.leadID != leadID {
		return false
	}
	lead, proj, ok := r.routerLead(leadID)
	if !ok || lead.OpenGen != c.silent.gen || !c.silent.board.owns(lead) {
		return false
	}
	// Settle the lead mode from the atomic snapshot before taking the
	// child's lock: the comparison below is pure, and no lock is taken
	// (let alone a config read) while owning c.mu.
	leadMode := routerLeadWorkflowMode(lead, proj)
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.rec
	return (c.silent.board == nil || c.turn && rec.TurnOpen && rec.Playbook == "whiteboard-executor") &&
		sameWorkflowRestriction(recordParentWorkflowMode(rec), leadMode) &&
		!c.silent.revoked.Load() && !c.closed && !c.parkedOut && !c.isForeign() && !rec.Lead &&
		rec.silent == c.silent && rec.Backend == c.silent.backend && !rec.handedOff() &&
		rec.ClosedAt == "" && rec.WSKey == callerKey && rec.ReplyID == callerID &&
		rec.Parent != nil && rec.Parent.Kind == ParentLead && rec.Parent.ReplyID == leadID &&
		c.workerPermissionLevel == PermissionReadOnly
}

// silentLaunchSupport is the router-scoped admission predicate: a backend
// qualifies when it isolates native tools at launch (isolatedLaunchSupport)
// or when its adapter declares SilentRouterAllow, the prompt-time handler
// that answers every silent permission request on the router loop. The
// strict predicate and every non-router path keep their launch-time
// requirement. Minimal registrations inherit the built-in capability,
// exactly as isolatedLaunchSupport does.
func (r *Runner) silentLaunchSupport(backend string) *ExecCutoverSupport {
	support := r.opts.Backends[backend].ExecCutover
	if support == nil {
		support = builtinRegistration(backend).ExecCutover
	}
	if support == nil {
		return nil
	}
	if len(support.RejectTools) != 0 && support.SilentRouterAllow == nil {
		return nil
	}
	return support
}

func (r *Runner) routerExploreSpec(lead Record) (SpawnSpec, error) {
	return r.routerWorkerSpec(lead, "explore:small", "Read-only exploration")
}

// workflowRestrictionID normalizes a workflow mode to the only value a
// launch restriction can carry: a hiding mode restricts, and every other
// shape (wsflow, empty, or unknown) is the logical wsflow baseline a
// legacy unstamped lead reads as.
func workflowRestrictionID(id wsflowmode.ModeID) wsflowmode.ModeID {
	if _, ok := parentWorkflowModeSpec(id); ok {
		return id
	}
	return workflowModeDefault()
}

// sameWorkflowRestriction reports whether two workflow modes restrict a
// launch identically under the deny-only policy.
func sameWorkflowRestriction(a, b wsflowmode.ModeID) bool {
	return workflowRestrictionID(a) == workflowRestrictionID(b)
}

// routerSpecWorkflowMode settles the restriction a new router worker
// inherits from lead. A validated stamp or a previously-live record
// (legacy evidence) settles purely from the passed record — no lock,
// no lookup. Only a never-started lead needs its resident RAM
// projection, snapshotted atomically (record + cache) under one brief
// c.mu hold; callers must not hold the lead's mu. A vanished resident
// falls back to the record's own applied read.
func (r *Runner) routerSpecWorkflowMode(lead Record) wsflowmode.ModeID {
	if mode, validated := validatedAppliedWorkflowMode(lead); validated {
		return mode
	}
	if !workflowModeNeverStarted(lead) || !workflowModeProjected(lead) || r == nil {
		return appliedWorkflowMode(lead)
	}
	c := r.resident(lead.ReplyID)
	if c == nil {
		return appliedWorkflowMode(lead)
	}
	c.mu.Lock()
	rec, proj := c.rec, c.workflowMode
	c.mu.Unlock()
	return routerLeadWorkflowMode(rec, proj)
}

func (r *Runner) routerWorkerSpec(lead Record, tier, label string) (SpawnSpec, error) {
	cfg := r.opts.Config
	cfg.RepoRoot = lead.Root
	caller := LeadCaller(lead.ReplyID, lead.Root, lead.Backend, cfg)
	caller.VerifiedBackend, caller.PolicyKey = lead.Backend, lead.WSKey
	harness, size, mapping, bundle, err := r.resolveTierClassified(caller, tier)
	if err != nil {
		// A spawnable-gate refusal already carries its originating tag
		// (cross-harness / worker / backend availability); every other
		// resolution failure here is a genuine route problem.
		return SpawnSpec{}, routerCause(routerSubTierResolution, err)
	}
	if r.silentLaunchSupport(harness) == nil {
		return SpawnSpec{}, routerCause(routerSubSilentLaunchUnsupported, errors.New("the router backend cannot isolate native tools"))
	}
	profile := r.opts.Backends[harness].WorkerProfile
	r.mu.Lock()
	connected := r.endpoint != ""
	r.mu.Unlock()
	// Split the aggregate availability gate by originating cause; every
	// branch keeps the historical error text.
	switch {
	case tier == "explore:small" && size != "small":
		return SpawnSpec{}, routerCause(routerSubTierResolution, errors.New("isolated router worker unavailable"))
	case !isAgentWorkerProfile(profile):
		return SpawnSpec{}, routerCause(routerSubWorkerUnavailable, errors.New("isolated router worker unavailable"))
	case !connected:
		return SpawnSpec{}, routerCause(routerSubBackendUnavailable, errors.New("isolated router worker unavailable"))
	case r.opts.Keys == nil:
		return SpawnSpec{}, routerCause(routerSubWorkerUnavailable, errors.New("isolated router worker unavailable"))
	case r.mcpCommand(r.durableProcess(harness)) == nil:
		return SpawnSpec{}, routerCause(routerSubBackendUnavailable, errors.New("isolated router worker unavailable"))
	}
	if _, err := r.backend(profile, harness); err != nil {
		if errors.Is(err, ErrBackendUnavailable) {
			return SpawnSpec{}, routerCause(routerSubBackendUnavailable, err)
		}
		return SpawnSpec{}, err
	}
	if err := r.admitWorker(harness, lead.Backend); err != nil {
		return SpawnSpec{}, routerCause(routerSubCrossHarnessRefused, err)
	}
	if err := r.admitWorkerLevel(&caller.Parent, PermissionReadOnly, false); err != nil {
		return SpawnSpec{}, routerCause(routerSubParentPermissionCeiling, err)
	}
	return SpawnSpec{
		silent:  &silentReport{backend: harness, leadID: lead.ReplyID, gen: lead.OpenGen},
		Profile: profile, Root: lead.Root, Cwd: lead.workDir(), Parent: &caller.Parent,
		// The lead's settled launch restriction is the only restriction
		// this worker may inherit: a validated stamp wins, a
		// never-started lead propagates its RAM effective mode (what
		// its first launch will capture), and a previously-live
		// unstamped lead keeps the logical wsflow baseline. Deny-only,
		// so a vanilla lead's explorer and board executor lose the
		// software-workflow tools at launch (profile, env, discovery,
		// and call alike) while a wsflow lead keeps the legacy surface
		// verbatim.
		parentWorkflowMode: r.routerSpecWorkflowMode(lead),
		Model:              mapping.Model, provider: mapping.Provider, Effort: mapping.Effort,
		Tier: size, TierBundle: bundle.slug, TierBundleTier: bundle.slot,
		PermissionLevel: PermissionReadOnly, delegatedAuthority: true,
		spawnerBackend: lead.Backend, rootLeadHarness: lead.Backend, rootLeadTierBundle: lead.TierBundle,
		policyKey: lead.WSKey, Label: label,
	}, nil
}

// routerExploreEligibility reports whether the Lead is live (false is an
// ordinary stale/unavailable decline) and, when live, the genuine worker
// spec error. Callers must not collapse a broken route into unavailability.
func (r *Runner) routerExploreEligibility(leadID string) (bool, error) {
	live, _, err := r.routerExploreReadiness(leadID)
	return live, err
}

// routerExploreReadiness is routerExploreEligibility plus whether the
// resolved explorer can read attached images (false unless evidenced).
func (r *Runner) routerExploreReadiness(leadID string) (live, images bool, err error) {
	lead, _, ok := r.routerLead(leadID)
	if !ok {
		return false, false, nil
	}
	spec, err := r.routerExploreSpec(lead)
	if err != nil {
		return true, false, err
	}
	return true, r.routerReadsImages(spec), nil
}

func (r *Runner) runRouterExplore(leadID string, gen uint64, reuseID, cardID, query string) (string, <-chan TurnResult, error) {
	return r.launchRouterExplore(leadID, gen, reuseID, cardID, routerExploreInput{Query: query})
}

// launchRouterExplore accepts an empty query when attachments (including
// picks and consoles) carry the request.
func (r *Runner) launchRouterExplore(leadID string, gen uint64, reuseID, cardID string, in routerExploreInput) (string, <-chan TurnResult, error) {
	lead, _, ok := r.routerLead(leadID)
	if !ok || lead.OpenGen != gen || in.empty() {
		return "", nil, errClosed
	}
	prompt := routerExplorePrompt(leadID, in)
	receipt := make(chan TurnResult, 1)
	if reuseID != "" {
		c := r.resident(reuseID)
		if c == nil || c.silent == nil || c.silent.board != nil || c.silent.gen != gen || c.silent.leadID != leadID {
			return "", nil, errClosed
		}
		var accepted bool
		if !c.doLoop(func() {
			if c.silent.receipt == nil && !c.turn && c.proc != nil && r.routerExploreOwns(c.id, c.rec.WSKey, leadID) {
				c.silent.prompt, c.silent.receipt = prompt, receipt
				c.silent.cardID.Store(&cardID)
				c.signalInbox()
				accepted = true
			}
		}) || !accepted {
			return "", nil, conflict("explore worker is unavailable")
		}
		return reuseID, receipt, nil
	}
	spec, err := r.routerExploreSpec(lead)
	if err != nil {
		return "", nil, err
	}
	spec.silent.cardID.Store(&cardID)
	return r.spawnRouterWorker(spec, prompt, receipt)
}

func (r *Runner) spawnRouterWorker(spec SpawnSpec, prompt string, receipt chan TurnResult) (string, <-chan TurnResult, error) {
	claim, release, err := r.reserveSpawnWidth(*spec.Parent)
	if err != nil {
		return "", nil, err
	}
	defer release()
	spec.claimWidth, spec.Prompt = claim, prompt
	spec.silent.prompt, spec.silent.receipt = prompt, receipt
	// Worker instructions and backend-local journals have no place in a
	// discoverable dashboard session, even after a daemon crash or downgrade.
	spec.silent.dir, err = os.MkdirTemp("", "ws-router-")
	if err != nil {
		return "", nil, err
	}
	st, err := r.Spawn(spec)
	if err != nil {
		_ = os.RemoveAll(spec.silent.dir)
		return "", nil, err
	}
	return st.ID, receipt, nil
}

func (r *Runner) closeRouterExplore(childID string) {
	if c := r.resident(childID); c != nil && c.silent != nil {
		_, _ = c.closeRouterWhen(nil)
	}
}

func (c *conv) closeRouterWhen(permitted func(*conv) bool) (State, error) {
	c.mu.Lock()
	if permitted != nil && !permitted(c) {
		c.mu.Unlock()
		return State{}, errExpiryAborted
	}
	c.silent.revoked.Store(true)
	c.mu.Unlock()
	c.r.revokeToken(c.id)
	c.signalInbox()
	<-c.done
	return c.memoryState(), nil
}

// Never park, reattach, or leave a successor. Even an idle process exit
// invalidates the binding. Only the router can submit a follow-up.
func (c *conv) routerLoop() {
	defer func() {
		c.silent.revoked.Store(true)
		c.r.revokeToken(c.id)
		if d := c.degeneration; d != nil {
			c.settleDegeneration(d)
		}
		c.resetPiEffortForNewTurn()
		c.mu.Lock()
		c.closed = true
		c.rec.ClosedAt = c.r.now().UTC().Format(time.RFC3339)
		c.syncStateLocked()
		proc := c.proc
		c.mu.Unlock()
		if c.silent.receipt != nil {
			c.settleRouterTurn(TurnResult{ID: c.id, Status: TurnInterrupted, Error: "router worker stopped", mark: c.turnMark})
		}
		if proc != nil {
			_ = proc.Close()
			c.setStatus(func() { c.proc = nil })
		}
		rec := c.record()
		c.r.mu.Lock()
		if c.r.removeResidentLocked(c, rec) {
			c.r.unindexChildLocked(rec)
			c.r.liveOwners.CompareAndDelete(c.id, c)
			delete(c.r.convGen, c.id)
		}
		c.r.mu.Unlock()
	}()
	// Arm the first holder scan once when holders are configured: a router
	// turn launched before startup scan completes defers startProcessOnce
	// until r.scanned closes, then clears the channel so the loop never spins.
	var scannedC <-chan struct{}
	if c.r.opts.Holders != nil {
		scannedC = c.r.scanned
	}
	for !c.silent.revoked.Load() {
		select {
		case fn := <-c.reqs:
			fn()
		case <-scannedC:
			scannedC = nil
			c.startRouterTurn()
		case <-c.inboxC:
			c.startRouterTurn()
		case ev, ok := <-c.events:
			if !ok {
				if c.degenerationProcessExit() {
					continue
				}
				return
			}
			c.routerEvent(ev)
		case <-c.degenerationTimerChan():
			c.degenerationTimerFired()
		case res := <-c.degenerationResultChan():
			c.degenerationResult(res)
		case res := <-c.piEffortResultChan():
			c.piEffortResult(res)
		case <-c.worktreeCloseC:
			return
		case <-c.r.quit:
			return
		}
		c.syncAwake()
	}
}

// The loop consumes its own pending prompt exclusively. Ordinary inbox,
// slash commands, steers, delegation and restart journals never own this turn.
func (c *conv) startRouterTurn() {
	s := c.silent
	if s.prompt == "" || c.turn || c.closedMirror.Load() || s.revoked.Load() || c.degenerationTeardownActive() || c.piEffortTeardownActive() {
		return
	}
	if c.r.opts.Holders != nil && !c.r.scanDone() {
		return
	}
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
		return
	}
	prompt := s.prompt
	s.prompt = ""
	nowMs := c.r.now().UnixMilli()
	c.mu.Lock()
	c.sends++
	c.turnMark, c.rec.Sends, c.rec.TurnMark = c.sends, c.sends, c.sends
	c.rec.TurnOpen, c.turn, c.spawnPending = true, true, false
	openActivitySegment(&c.rec, nowMs)
	c.syncStateLocked()
	c.mu.Unlock()
	c.reply = ""
	if !c.r.routerExploreOwns(c.id, c.rec.WSKey, s.leadID) {
		c.settleOrRetry(TurnInterrupted, "router binding expired", c.turnMark)
		return
	}
	if c.proc == nil {
		if err := c.startProcessOnce(); err != nil {
			c.settleOrRetry(TurnFailed, err.Error(), c.turnMark)
			return
		}
	}
	var err error
	checkout := c.admitInput(func() {
		if !c.r.routerExploreOwns(c.id, c.rec.WSKey, s.leadID) {
			err = errClosed
		} else if c.r.durableProcess(c.rec.Backend) {
			_, err = c.admitDurableTurn(prompt, nil, c.turnMark, c.r.now().UnixMilli(), false, false, false, false)
		} else {
			err = c.proc.Send(prompt)
		}
	})
	if checkout != "" {
		err = checkoutReleasedRefusal(checkout)
	}
	if err != nil {
		c.settleOrRetry(TurnFailed, err.Error(), c.turnMark)
	}
}

func (c *conv) settleRouterTurn(res TurnResult) {
	c.resetDegenerationForNewTurn()
	c.resetPiEffortForNewTurn()
	s := c.silent
	if res.Status == TurnDone && !c.r.routerExploreOwns(c.id, c.rec.WSKey, s.leadID) {
		res.Status, res.Error, res.Message = TurnInterrupted, "router binding expired", ""
	}
	if res.Status != TurnDone || s.board != nil {
		s.revoked.Store(true)
		c.r.revokeToken(c.id)
	}
	// Sample waits before the lock: this direct settlement reconciles the
	// union segment like every other nonterminal stageTurnSettlement.
	waitsInactive := c.waitsInactive()
	now := c.r.now()
	c.mu.Lock()
	c.turn = false
	s.cardID.Store(nil)
	c.rec.DurableTurn = nil
	stageTurnSettlement(&c.rec, res, now, false)
	settleActivityIfWaitsInactive(&c.rec, now.UnixMilli(), waitsInactive)
	c.publishTurn(res, false)
	c.syncStateLocked()
	c.mu.Unlock()
	c.reply = ""
	c.signalSettled()
	if s.receipt != nil {
		s.receipt <- res
		s.receipt = nil
	}
}

// pendingApprovalCanceller is the optional private approval control a
// process may expose beside AnswerApproval: it writes an ACP cancelled
// outcome for a still-pending permission request. The silent seam uses
// it only as the denial fallback when the process could not build a
// reject_once answer (errNoApprovalAnswer); ordinary AnswerApproval
// semantics and stale-request failures are unchanged.
type pendingApprovalCanceller interface {
	cancelPendingApproval(req ApprovalRequest) error
}

// handleSilentRouterApproval answers one prompted permission request through
// the process approval control and reports whether an answer was written.
// The adapter's SilentRouterAllow decides against the conversation's actual
// post-workflow-filter tool set (workerAllowedTools, recorded at launch),
// never a re-derived role list. The once-only answer the process builds is
// the only answer ever sent to a silent worker, so no prompt here can
// persist an always-allow rule for later requests. A denial the process
// cannot build as reject_once falls back to a cancelled outcome where the
// process supports it; a failed fallback write is still unhandled.
func (c *conv) handleSilentRouterApproval(req ApprovalRequest) bool {
	support := c.r.silentLaunchSupport(c.rec.Backend)
	if support == nil || support.SilentRouterAllow == nil {
		return false
	}
	answerer := controlsFor(c.proc).approval
	if answerer == nil {
		return false
	}
	allow := support.SilentRouterAllow(c.rec.ReplyID, req, c.workerAllowedTools)
	err := answerer.AnswerApproval(req, allow, "")
	if err == nil {
		return true
	}
	if !allow && errors.Is(err, errNoApprovalAnswer) {
		if canceller, ok := answerer.(pendingApprovalCanceller); ok {
			if cerr := canceller.cancelPendingApproval(req); cerr == nil {
				return true
			} else {
				err = cerr
			}
		}
	}
	if c.r.opts.Log != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: answer router permission request failed: %v\n", c.rec.ReplyID, err)
	}
	return false
}

func (c *conv) routerEvent(ev Event) {
	if ev.boundaryGate != nil {
		defer close(ev.boundaryGate.done)
	}
	if ev.Replay {
		return
	}
	if len(ev.TokenUsages) != 0 {
		c.emitTokenUsages(ev.Seq, ev.TokenUsages)
	}
	// A prompted permission on the silent loop is answered here, before the
	// blanket approval-failure arm below: the adapter's declared handler
	// authorizes only the role's own operations, and a refusal returns
	// control to the worker without performing the tool. This seam runs
	// independently of normal worker auto-approval, bypass and the exec
	// cutover. An unanswerable prompt (no handler, no answerer, or no answer
	// the process could build) stays unhandled and fails the turn below.
	// A handled prompt must not mask a fatal/alert or promptless-violation
	// signal riding on the same event: those still fail the turn below.
	otherFailed := ev.Fatal != nil || ev.UnrequestedCommand != "" || ev.UnrequestedSubagent != "" || ev.Alert != nil
	if ev.Approval != nil && !otherFailed && c.handleSilentRouterApproval(*ev.Approval) {
		return
	}
	failed := otherFailed || ev.Approval != nil
	if c.turn && ev.degeneration != nil {
		c.handleDegenerationTrip(ev.degeneration)
		return
	}
	if d := c.degeneration; d != nil {
		d.toolLatched = d.toolLatched || ev.toolStarted || c.degenerationToolLatchedNow()
		if failed {
			d.cancelled = true
			c.startDegenerationL2(d)
			return
		}
		if d.aborting() || d.phase == degenerationPhaseRestore {
			if ev.TurnStart {
				d.cancelled = true
			}
			if ev.TurnEnd {
				c.degenerationConsumeTurnEnd(ev)
				c.piEffortFenceSDKTurnEnded()
			}
			return
		}
	}
	if st := c.piEffort; st != nil && ev.toolStarted {
		st.sawSideEffects = true
	}
	if st := c.piEffort; st != nil && st.phase == piEffortPhaseSend && ev.TurnStart {
		// Latch the re-sent SDK turn's start for the cancellation
		// fence (see handle in runner_events.go).
		st.sdkStarted = true
	}
	if st := c.piEffort; st != nil && (st.phase == piEffortPhaseRestore || st.phase == piEffortPhaseEffort) {
		if ev.TurnStart {
			// A replacement turn owns the process now: drop the attempt
			// and let its events flow instead of suppressing output.
			c.resetPiEffortForNewTurn()
		} else if ev.Live != nil {
			// A Fatal is never suppressed: the failure routing below
			// owns it.
			return
		}
	}
	if failed {
		reason := "router worker failed or requested an unavailable capability"
		if ev.Fatal != nil {
			reason = ev.Fatal.Error()
		}
		c.settleOrRetry(TurnFailed, reason, c.turnMark)
		return
	}
	if !c.turn || c.rec.DurableTurn != nil && (ev.TurnID != "" || ev.TurnEnd || ev.TurnStart) && ev.TurnID != c.rec.DurableTurn.ID {
		return
	}
	if ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final {
		c.accumulateFinalReply(ev.Live.Text)
	}
	if ev.TurnEnd {
		if ev.ModelFailure != "" {
			ev.TurnError = ev.ModelFailure
		}
		// Effort fallback intercepts before the router receipt can
		// publish this failure; exhaustion settles the original error.
		if c.interceptPiEffortFailure(ev) {
			return
		}
		status, reason := classifyTurnEnd(ev.TurnError, ev.TurnReason)
		c.settleOrRetry(status, reason, c.turnMark)
	}
}

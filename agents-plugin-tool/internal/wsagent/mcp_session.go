package wsagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

// mcp_session.go is the hosted path's ws-mcp attachment over HTTP: a
// harness the daemon starts reaches the daemon's ws MCP route
// (wsdashboard.ProxyHTTPPath) directly, with no launcher between them.
//
//   - Token. Each process start draws a per-session token; a new start
//     voids the one the conversation's last process had, and the token is
//     void once the process ends or the conversation closes (revokeToken).
//     A held process's token is persisted in its record (Record.MCPToken),
//     with the hello's ws-mcp environment and the holder it was drawn for,
//     and restored when a later daemon rejoins the process. Worker restoration follows holder ownership validation.
//   - Context. The token resolves to the hello the stdio launcher would
//     have sent from the same harness (mcpHello): the harness's own
//     environment, the ws-mcp entry's environment (the tool allowlist, the
//     hosted package policy), the harness PID and the working directory.
//   - Credentials. The harness reads the URL and the token from its
//     environment (EnvMCPSessionURL, EnvMCPSessionToken), takes them in a
//     protocol request (agy's session request, and Codex's per-thread
//     static http_headers on codex-cli >= 0.177.1 with env fallback for
//     older or unverifiable binaries), or, for Claude >= 2.1.358, reads them
//     from a per-launch private (0600, owner-only DACL) --mcp-config file,
//     with EnvMCPSessionURL and EnvMCPSessionToken omitted from its
//     environment (env fallback for older or unverifiable binaries). The
//     token is never in its argv, so it does not show in a process listing.

// Env names the backend sets on a harness attached over HTTP.
const (
	// EnvMCPSessionURL is the daemon's ws MCP route for the session.
	EnvMCPSessionURL = "WS_MCP_SESSION_URL"
	// EnvMCPSessionToken is the session's bearer token on that route.
	EnvMCPSessionToken = "WS_MCP_SESSION_TOKEN"
	// EnvAgentSessionKey identifies a worker's connection for descriptor
	// lookup only. It grants no hosted-lead authority or key substitution.
	EnvAgentSessionKey = wsharnessenv.WorkerSessionKey
)

// mcpStartWait bounds how long a token's first resolution waits for its
// process to start: the harness connects as soon as it runs, so only a
// start that never reports (a failed launch) reaches it.
var mcpStartWait = 10 * time.Second

// mcpRejoinWait bounds how long a persisted token pending startup recovery
// waits for its session to finish restoring before returning a transient 503.
var mcpRejoinWait = 8 * time.Second

// mcpAfterMiss is a test hook: it runs between a pending token's first lookup
// and its wait for startup recovery to settle.
var mcpAfterMiss func()

// mcpAfterStartWait is a test hook: it runs once a token enters its bounded
// wait for process start readiness (t.ready).
var mcpAfterStartWait func()

// mcpPendingRecovery tracks one persisted session token scheduled for startup
// reattach until restoration succeeds, fails, or the startup recovery pass ends.
type mcpPendingRecovery struct {
	replyID   string
	attemptID string
	done      chan struct{}
}

// newRecoveryAttemptID draws a non-secret correlation identifier for one
// pending startup token recovery attempt.
func newRecoveryAttemptID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "rec-0"
	}
	return "rec-" + hex.EncodeToString(raw)
}

// MCPSession attaches a harness's ws-mcp over the daemon's HTTP route
// instead of the stdio launcher.
type MCPSession struct {
	URL, Token string
	// Started is called by the backend once the harness runs, with the
	// whole environment it was started with and its PID (0 when unknown):
	// the context the stdio launcher would have sent in its hello. A rejoin
	// calls it too.
	Started func(env []string, pid int)
	// finalizeRecycle, when set, runs after startChild exposes the
	// physical host and before Started: it records the proven shard
	// tuple on a plain retention launch, or selects the actual entry
	// for a staged retention launch; it reports whether the session
	// was repointed at a retained candidate.
	finalizeRecycle func(holderID string, pid int, harnessEnv []string) bool
	// activateRecycle, when set by a successful retained-candidate
	// selection, admits the reused entry only after the backend's
	// open succeeded; until then it stays parked fail-closed.
	activateRecycle func() bool
	// Connected is closed once the token first resolves on the route: the
	// harness reached ws-mcp with it. A harness that drops a refused
	// server silently is checked against it.
	Connected <-chan struct{}
}

// mcpToken is one live token's state, under Runner.mu.
type mcpToken struct {
	r     *Runner
	token string
	url   string
	// harness is the record's backend identity the token was drawn for.
	harness string
	id      string
	// env is the ws-mcp entry's environment, laid over the harness's.
	env map[string]string
	cwd string
	// hello is set once ready is closed; void is closed when the token is;
	// connected is closed at the token's first resolution.
	hello     wsdashboard.ProxyHello
	ready     chan struct{}
	void      chan struct{}
	connected chan struct{}
	// cutover is the backend of a process started under the exec cutover
	// (markMCPCutover), "" otherwise.
	cutover            string
	nativeReadsRemoved bool
	extChatAccess      []string
	convHistoryAccess  bool
	computerUseAccess  bool
	// computerUseRemoteAccess is the launch's remote desktop-control snapshot.
	computerUseRemoteAccess bool
	dashboardControlAccess  bool
	// workflowMode is the lead launch's captured workflow-mode target
	// for this token's process (markMCPWorkflowMode); "" unpinned.
	workflowMode     wsflowmode.ModeID
	fileWrites       *wsfs.FileWriteSession
	recordExecLaunch func(context.Context, execjob.ModelLaunch) (bool, error)
	// binding is the stable runtime-only admission/credential source handed
	// to every resolution of this token; nil unless retention-eligible.
	binding *wsdashboard.WorkerMCPBinding
	// Retention state (worker_mcp_recycle.go), under Runner.mu.
	state      mcpAdmissionState
	inflight   int
	tuple      shardTuple
	tupleOK    bool
	snapshot   mcpStaticKey
	snapshotOK bool
	// candidate is a parked entry this staged entry may replace;
	// staged is the provisional entry a parked candidate awaits.
	candidate *mcpToken
	staged    *mcpToken
}

// newMCPToken draws a token, or "" when no random source answers.
func newMCPToken() string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	return hex.EncodeToString(raw)
}

// attachMCP binds token (a new one when empty) to conversation id for its
// next process, voiding the one it had, and returns the session to start
// it with; nil when a new token has no endpoint to go with or none could
// be drawn. A given token is a rejoined process's, which already holds
// its URL. env is the ws-mcp entry's environment, cwd the harness's working
// directory, and harness the record's backend identity. knownPID stands in for
// a PID the backend cannot report (a rejoined process, whose PID the record
// holds).
func (r *Runner) attachMCP(id, token string, env map[string]string, cwd string, knownPID int, harness string) *MCPSession {
	restore := token != ""
	if !restore {
		token = newMCPToken()
	}
	if token == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// One publication for the whole swap: a restored token moves from pending,
	// or from its own previous entry, without passing through retirement.
	defer r.publishLiveTokensLocked()
	if r.endpoint == "" && !restore {
		return nil
	}
	url := r.endpoint + wsdashboard.ProxyHTTPPath
	newToken := func() *mcpToken {
		t := &mcpToken{r: r, token: token, url: url, harness: harness, id: id, env: env, cwd: cwd,
			ready: make(chan struct{}), void: make(chan struct{}), connected: make(chan struct{})}
		if r.retentionBindingLocked(t) {
			t.binding = &wsdashboard.WorkerMCPBinding{Admit: t.admit}
			if env[EnvPiToken] != "" {
				t.binding.Credentials = t.credentials
			}
		}
		return t
	}
	if r.mcpTokens == nil {
		r.mcpTokens, r.mcpTokenOf = map[string]*mcpToken{}, map[string]string{}
	}
	session := &MCPSession{URL: url, Token: token}
	// A parked retained entry is never voided or overwritten here: the
	// launch stages its policy on a provisional entry and selection
	// happens after startChild proves the physical host (agy.go). Staging
	// requires the newly created token to be retention-eligible as well
	// (its binding is set); a launch under a backend that declares no
	// retention falls through, so the void below retires the parked
	// candidate instead of staging a provisional entry for it.
	if candidate := r.mcpTokens[r.mcpTokenOf[id]]; !restore && candidate != nil &&
		candidate.state == mcpAdmitParked && candidate.binding != nil && candidate.staged == nil &&
		r.recordedMCPTokenLocked(id) == candidate.token {
		if t := newToken(); t.binding != nil {
			t.candidate = candidate
			candidate.staged = t
			r.mcpTokens[token] = t
			r.touchLiveTokenLocked(token)
			session.Connected = t.connected
			session.Started = r.startedFunc(t, token, knownPID, harness)
			session.finalizeRecycle = func(holderID string, pid int, harnessEnv []string) bool {
				return r.finalizeWorkerMCPSession(session, holderID, pid, harnessEnv)
			}
			return session
		}
	}
	r.dropMCPLocked(id)
	t := newToken()
	r.mcpTokens[token], r.mcpTokenOf[id] = t, token
	r.touchLiveTokenLocked(token)
	r.clearPendingMCPRecoveryLocked(id, token)
	session.Connected = t.connected
	session.Started = r.startedFunc(t, token, knownPID, harness)
	if t.binding != nil && !restore {
		// A plain retention launch proves its physical tuple at start
		// (finalizeWorkerMCPSession), so a later idle park can verify
		// that launch-time proof instead of synthesizing one at stop.
		session.finalizeRecycle = func(holderID string, pid int, harnessEnv []string) bool {
			return r.finalizeWorkerMCPSession(session, holderID, pid, harnessEnv)
		}
	}
	return session
}

// retentionBindingLocked reports whether t may park across idle stops:
// a non-lead, non-silent worker of a backend declaring retention.
func (r *Runner) retentionBindingLocked(t *mcpToken) bool {
	if !r.lifecycle(t.harness).RetainIdleShardMCP {
		return false
	}
	c := r.convs[t.id]
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.rec.Lead && c.silent == nil
}

// recordedMCPTokenLocked is the persisted MCP token of conversation id.
func (r *Runner) recordedMCPTokenLocked(id string) string {
	c := r.convs[id]
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rec.MCPToken
}

func (r *Runner) startedFunc(t *mcpToken, token string, knownPID int, harness string) func([]string, int) {
	id, version := t.id, r.opts.DaemonVersion
	return func(harnessEnv []string, pid int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.mcpTokens[token] != t {
			return
		}
		select {
		case <-t.ready:
			return
		default:
		}
		if pid <= 0 {
			pid = knownPID
		}
		t.hello = mcpHello(harnessEnv, t.env, t.cwd, pid, version)
		t.hello.Harness = harness
		if c := r.convs[id]; c != nil {
			t.hello.RouterExplore = c.silent != nil
		}
		close(t.ready)
	}
}

type durableStarter interface {
	startLoop(context.Context, StartSpec) (Process, error)
}

// WrapDurableBackend adapts a Backend whose Start method implements a durable
// process loop so callers in tests outside wsagent can register ProcessDurable
// fixtures without relaxing the runner's durable-process guard.
func WrapDurableBackend(b Backend) Backend {
	if b == nil {
		return nil
	}
	if _, ok := b.(durableStarter); ok {
		return b
	}
	return durableBackendAdapter{Backend: b}
}

type durableBackendAdapter struct{ Backend }

func (a durableBackendAdapter) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	proc, err := a.Backend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	if _, ok := proc.(durableTurnProcess); ok {
		return proc, nil
	}
	return newDurableProcessAdapter(proc), nil
}

type durableProcessAdapter struct {
	Process
	events chan Event
	turnID atomic.Value // string
}

func newDurableProcessAdapter(proc Process) *durableProcessAdapter {
	a := &durableProcessAdapter{
		Process: proc,
		events:  make(chan Event, 64),
	}
	a.turnID.Store("")
	go func() {
		defer close(a.events)
		for ev := range proc.Events() {
			if ev.TurnID == "" && (ev.TurnStart || ev.TurnEnd) {
				if id, _ := a.turnID.Load().(string); id != "" {
					ev.TurnID = id
				}
			}
			a.events <- ev
		}
	}()
	return a
}

func (a *durableProcessAdapter) Events() <-chan Event { return a.events }

func (a *durableProcessAdapter) submitTurn(id, text string, _ []durableSteer, _ bool) error {
	a.turnID.Store(id)
	return a.Process.Send(text)
}

type fileCallRecorder interface {
	recordFileCall(context.Context, wsfs.FileCall) error
}

type fileCallApprover interface {
	approveFileCall(context.Context, wsfs.FileCall) error
}

// mcpFileWrites supplies the live reach shared by external and durable workers.
// Authority and recorder policy are installed separately for each process kind.
// The grants closure captures only the runner, the conversation id and the
// conversation's immutable directory (never the conv or the whole record):
// liveCapabilityGrants resolves the in-memory grants for that id/dir, so a
// binding works whether or not its conv is registered in r.convs, and a
// parked entry keeps resolving against the same id/dir after eviction.
func (c *conv) mcpFileWrites(t *mcpToken, rec Record) *wsfs.FileWriteSession {
	r, id, dir := c.r, rec.ReplyID, c.dir
	return &wsfs.FileWriteSession{Grants: func() wsfs.CapabilityGrants {
		select {
		case <-t.void:
			return wsfs.CapabilityGrants{}
		default:
		}
		return r.liveCapabilityGrants(id, dir)
	}}
}

// bindMCPFileWrites runs before an external backend can publish Started.
func (c *conv) bindMCPFileWrites(session *MCPSession, rec Record, level PermissionLevel) {
	scratch := c.r.scratchBinding(rec)
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	if t := c.r.mcpTokens[session.Token]; t != nil && t.id == rec.ReplyID {
		files := c.mcpFileWrites(t, rec)
		files.Scratch = scratch
		files.Root, files.Cwd, files.Authority = rec.Root, rec.workDir(), wsfs.Authority(level)
		t.fileWrites = files
	}
}

// bindExternalLeadMCP runs before the external lead's handshake, including rejoin.
// Rig Studio keeps its pack-confined fallback without a file binding.
func (c *conv) bindExternalLeadMCP(session *MCPSession, rec Record) {
	if rec.CompanionRole == companionRoleRigStudio {
		return
	}
	scratch := c.r.scratchBinding(rec)
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	t := c.r.mcpTokens[session.Token]
	if t == nil || t.id != rec.ReplyID {
		return
	}
	files := c.mcpFileWrites(t, rec)
	files.Scratch = scratch
	files.Root, files.Cwd = rec.Root, rec.workDir()
	admission := &c.r.permissionSlot(rec.ReplyID, c.dir).admission
	if rec.topLevelInteractiveLead() {
		files.ApproveOutside = c.approveOutsideWrite
	}
	files.PerCallAuthority = func(hold bool) (wsfs.Authority, func()) {
		release := func() {}
		if hold {
			admission.RLock()
			release = admission.RUnlock
		}
		select {
		case <-t.void:
			return "", release
		default:
		}
		c.mu.Lock()
		current, closed := c.rec, c.closed
		c.mu.Unlock()
		// The token ends with the process. c.proc is installed only after
		// Start's MCP handshake, so it cannot gate initial discovery here.
		if closed {
			return "", release
		}
		selected, explicit, readErr := c.r.cachedPermissionSelection(current.ReplyID, c.dir)
		level, _, err := c.r.resolveLeadPermission(current, selected, explicit, readErr)
		if err != nil {
			return "", release
		}
		return wsfs.Authority(level), release
	}
	t.fileWrites = files
}

// bindDurableMCP binds a just-installed daemon process before the token
// becomes ready. The connection may outlive its admission, so each call
// checks the token and the stored permission again.
func (c *conv) bindDurableMCP(session *MCPSession, rec Record, proc Process, level PermissionLevel) {
	scratch := c.r.scratchBinding(rec)
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	t := c.r.mcpTokens[session.Token]
	if t == nil || t.id != rec.ReplyID {
		return
	}
	authority := func() wsfs.Authority {
		select {
		case <-t.void:
			return ""
		default:
		}
		c.mu.Lock()
		if c.closed || c.proc == nil {
			c.mu.Unlock()
			return ""
		}
		current, workerLevel := c.rec, c.workerPermissionLevel
		c.mu.Unlock()
		if current.Lead {
			if current.CompanionRole == companionRoleRigStudio {
				return wsfs.AuthorityWorkdirWrite
			}
			selected, explicit, readErr := c.r.cachedPermissionSelection(current.ReplyID, c.dir)
			level, _, err := c.r.resolveLeadPermission(current, selected, explicit, readErr)
			if err != nil {
				return ""
			}
			return wsfs.Authority(level)
		}
		return wsfs.Authority(workerLevel)
	}
	_, liveModes := proc.(liveLeadMode)
	admission := &c.r.permissionSlot(rec.ReplyID, c.dir).admission
	slot := c.r.permissionSlot(rec.ReplyID, c.dir)
	slot.mu.Lock()
	slot.grantLaunchLevel = level
	slot.mu.Unlock()
	files := c.mcpFileWrites(t, rec)
	files.Scratch = scratch
	files.Root, files.Cwd, files.Authority = rec.Root, rec.workDir(), wsfs.Authority(level)
	files.CurrentAuthority, files.LiveAuthority = authority, rec.Lead && liveModes
	files.HoldAuthority = func() func() {
		admission.RLock()
		return admission.RUnlock
	}
	if approver, ok := proc.(fileCallApprover); ok {
		files.Approve = approver.approveFileCall
	}
	if approver, ok := proc.(outsideFileCallApprover); ok && rec.topLevelInteractiveLead() {
		files.ApproveOutside = func(ctx context.Context, call wsfs.FileCall, target string) error {
			return approver.approveOutsideFileCall(ctx, call, func(ctx context.Context) error {
				return c.approveOutsideWrite(ctx, call, target)
			})
		}
	}
	if recorder, ok := proc.(fileCallRecorder); ok && c.r.lifecycle(rec.Backend).FileWriteTools {
		files.Record = func(ctx context.Context, call wsfs.FileCall) error {
			expected := files.Authority
			if files.LiveAuthority {
				expected = call.Authority
			}
			if expected == "" || authority() != expected {
				return errors.New("the file call's session authority changed")
			}
			if err := recorder.recordFileCall(ctx, call); err != nil {
				return err
			}
			if authority() != expected {
				return errors.New("the file call's session authority changed")
			}
			return nil
		}
	}
	t.fileWrites = files
	t.recordExecLaunch = func(ctx context.Context, call execjob.ModelLaunch) (bool, error) {
		level := files.AuthorityForCall()
		readOnlyWorker := !files.LiveAuthority && files.Authority == wsfs.AuthorityReadOnly && level == wsfs.AuthorityReadOnly
		if !readOnlyWorker && level != wsfs.AuthorityWorkdirWrite && level != wsfs.AuthorityFull {
			return false, errors.New("the session cannot launch exec jobs with its current authority")
		}
		recorder, ok := proc.(execLaunchRecorder)
		if !ok {
			return false, errors.New("the session has no durable exec job recorder")
		}
		if call.Approval != nil && level == wsfs.AuthorityWorkdirWrite && c.effectiveApprovalStrategy() != ApprovalStrategyNativeAuto {
			call.RequireExplicit = true
		}
		explicit, err := recorder.recordExecLaunch(ctx, call)
		if err != nil {
			return false, err
		}
		current := files.AuthorityForCall()
		if readOnlyWorker {
			if current != wsfs.AuthorityReadOnly {
				return false, errors.New("the exec launch's authority changed")
			}
		} else {
			if current != wsfs.AuthorityWorkdirWrite && current != wsfs.AuthorityFull {
				return false, errors.New("the exec launch's authority changed")
			}
			if call.Approval == nil && current != level {
				return false, errors.New("the exec launch's authority changed")
			}
		}
		return explicit, nil
	}
}

// markMCPDashboardControl snapshots whether conversation id's attached MCP
// session opted into ws/daemon.* dashboard control at process start/attach.
func (r *Runner) markMCPDashboardControl(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.dashboardControlAccess = enabled
	}
}

// voidMCPLocked voids conversation id's token, if any; r.mu is held. A
// staged provisional entry is voided with its candidate so no start
// failure leaks an unselected entry.
func (r *Runner) voidMCPLocked(id string) {
	r.dropMCPLocked(id)
	r.publishLiveTokensLocked()
}

// dropMCPLocked is voidMCPLocked for a caller that changes more tokens under
// the same r.mu hold and publishes them together (publishLiveTokensLocked).
func (r *Runner) dropMCPLocked(id string) {
	token, ok := r.mcpTokenOf[id]
	if !ok {
		return
	}
	if t := r.mcpTokens[token]; t != nil {
		close(t.void)
		if t.staged != nil {
			close(t.staged.void)
			delete(r.mcpTokens, t.staged.token)
			r.touchLiveTokenLocked(t.staged.token)
			t.staged = nil
		}
	}
	delete(r.mcpTokens, token)
	delete(r.mcpTokenOf, id)
	r.touchLiveTokenLocked(token)
}

// mcpTokenEligibleForRecovery reports whether rec carries a persisted HTTP
// MCP token that startup reattach is scheduled to restore.
func (r *Runner) mcpTokenEligibleForRecovery(rec Record) bool {
	if r.opts.Holders == nil || rec.HolderID == "" || rec.MCPToken == "" || rec.MCPEnv == nil {
		return false
	}
	if r.durableProcess(rec.Backend) {
		return false
	}
	if rec.Lead {
		if rec.MCPHolder != "" && rec.MCPHolder != rec.HolderID {
			return false
		}
		if rec.MCPToolset != companionMCPToolset(rec.CompanionRole) {
			return false
		}
		if r.mcpURL() != "" && !r.servesMCPURL(rec.MCPURL) {
			return false
		}
		return true
	}
	if !r.opts.Backends[rec.Backend].WorkerHTTPMCP {
		return false
	}
	if rec.MCPHolder != rec.HolderID {
		return false
	}
	if r.admitWorkerRecord(rec) != nil {
		return false
	}
	if r.mcpURL() != "" && !r.servesMCPURL(rec.MCPURL) {
		return false
	}
	return true
}

// pendingMCPToken is one persisted token to register for startup recovery.
type pendingMCPToken struct {
	token    string
	recovery *mcpPendingRecovery
}

// newPendingMCPToken prepares token's registration for conversation replyID.
// It draws the attempt ID, so call it without r.mu.
func newPendingMCPToken(replyID, token string) pendingMCPToken {
	return pendingMCPToken{token, &mcpPendingRecovery{
		replyID:   replyID,
		attemptID: newRecoveryAttemptID(),
		done:      make(chan struct{}),
	}}
}

// registerPendingMCPRecovery registers token as pending startup recovery for
// conversation replyID.
func (r *Runner) registerPendingMCPRecovery(replyID, token string) {
	r.registerPendingMCPRecoveries([]pendingMCPToken{newPendingMCPToken(replyID, token)})
}

// registerPendingMCPRecoveries registers tokens in order and publishes them
// once for redaction. Call synchronously during startup before conversation
// loops or HTTP proxy requests can observe the runner.
func (r *Runner) registerPendingMCPRecoveries(tokens []pendingMCPToken) {
	if len(tokens) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.publishLiveTokensLocked()
	for _, t := range tokens {
		replyID := t.recovery.replyID
		if replyID == "" || t.token == "" || r.mcpTokens[t.token] != nil {
			continue
		}
		r.clearPendingMCPRecoveryLocked(replyID, t.token)
		if r.mcpPending == nil {
			r.mcpPending = map[string]*mcpPendingRecovery{}
			r.mcpPendingByID = map[string]string{}
		}
		r.mcpPending[t.token] = t.recovery
		r.mcpPendingByID[replyID] = t.token
		r.touchLiveTokenLocked(t.token)
	}
}

// clearPendingMCPRecovery removes and signals any pending startup recovery
// entry for conversation replyID.
func (r *Runner) clearPendingMCPRecovery(replyID string) {
	if replyID == "" {
		return
	}
	r.mu.Lock()
	r.clearPendingMCPRecoveryByIDLocked(replyID)
	r.publishLiveTokensLocked()
	r.mu.Unlock()
}

// removePendingMCPRecoveryEntryLocked drops and signals one pending entry. The
// caller publishes (publishLiveTokensLocked) before it releases r.mu.
func (r *Runner) removePendingMCPRecoveryEntryLocked(token string, p *mcpPendingRecovery) {
	delete(r.mcpPending, token)
	r.touchLiveTokenLocked(token)
	if r.mcpPendingByID[p.replyID] == token {
		delete(r.mcpPendingByID, p.replyID)
	}
	// Clear wait-miss correlation for failed/discarded tokens immediately; an
	// active token installed right before this call keeps its miss entry so
	// restoreWorkerMCP can log it via takeMCPWaitMiss.
	if r.mcpTokens[token] == nil && r.mcpWaitMisses != nil {
		delete(r.mcpWaitMisses, sha256.Sum256([]byte(token)))
	}
	close(p.done)
	if len(r.mcpPending) == 0 {
		r.mcpPending = nil
		r.mcpPendingByID = nil
		if len(r.mcpWaitMisses) == 0 {
			r.mcpWaitMisses = nil
		}
	}
}

func (r *Runner) clearPendingMCPRecoveryByIDLocked(replyID string) {
	token, ok := r.mcpPendingByID[replyID]
	if !ok {
		return
	}
	delete(r.mcpPendingByID, replyID)
	if p := r.mcpPending[token]; p != nil && p.replyID == replyID {
		r.removePendingMCPRecoveryEntryLocked(token, p)
	}
}

func (r *Runner) clearPendingMCPRecoveryLocked(replyID, token string) {
	if replyID != "" {
		r.clearPendingMCPRecoveryByIDLocked(replyID)
	}
	if token == "" {
		return
	}
	if p := r.mcpPending[token]; p != nil {
		r.removePendingMCPRecoveryEntryLocked(token, p)
	}
}

func (r *Runner) clearAllPendingMCPRecoveryLocked() {
	for token, p := range r.mcpPending {
		r.removePendingMCPRecoveryEntryLocked(token, p)
	}
	r.mcpPending = nil
	r.mcpPendingByID = nil
	r.mcpWaitMisses = nil
	r.publishLiveTokensLocked()
}

// ResolveMCPToken resolves a live session token to its process's hello and
// a channel closed once the token is void (wsdashboard.AgentMCPTokenHost).
// A token whose process has not reported its start yet waits for it, up
// to mcpStartWait; a persisted token pending startup recovery waits for its
// recovery channel, up to mcpRejoinWait; an unknown token fails at once.
func (r *Runner) ResolveMCPToken(token string) (wsdashboard.ProxyHello, <-chan struct{}, bool) {
	hello, void, reason := r.ResolveMCPTokenWithReason(token)
	return hello, void, reason == ""
}

// ResolveMCPTokenWithReason returns the same resolution with a local
// diagnostic reason on failure (wsdashboard.AgentMCPTokenDiagnostics).
func (r *Runner) ResolveMCPTokenWithReason(token string) (wsdashboard.ProxyHello, <-chan struct{}, string) {
	hello, void, reason, _, _ := r.resolveMCPTokenContext(context.Background(), token, true)
	return hello, void, reason
}

// ResolveMCPTokenContext resolves token while respecting ctx cancellation,
// returning a non-secret recoveryAttemptID when the request waited on pending
// startup recovery and transient=true when the failure is temporary (recovery
// wait timeout, request cancellation, or daemon shutdown) rather than an
// invalid or revoked token.
func (r *Runner) ResolveMCPTokenContext(ctx context.Context, token string) (wsdashboard.ProxyHello, <-chan struct{}, string, string, bool) {
	return r.resolveMCPTokenContext(ctx, token, true)
}

// ResolveCredentialToken resolves a live session token for the daemon's
// provider token route (wsdashboard.AgentCredentialHost). The session
// passes only when its backend's registration admits provider credentials
// (BackendRegistration.ProviderCredentials); the backend is the record's,
// bound when the token was drawn, never what the caller claims. Unlike
// ResolveMCPToken it is not the harness reaching ws-mcp.
func (r *Runner) ResolveCredentialToken(token string) (wsdashboard.CredentialSession, bool) {
	hello, void, reason, _, _ := r.resolveMCPTokenContext(context.Background(), token, false)
	if reason != "" {
		return wsdashboard.CredentialSession{}, false
	}
	select {
	case <-void:
		return wsdashboard.CredentialSession{}, false
	default:
	}
	reg, known := r.opts.Backends[hello.Harness]
	session := wsdashboard.CredentialSession{Conversation: hello.Conversation, Harness: hello.Harness, Permitted: known && reg.ProcessKind != ProcessDurable && reg.ProviderCredentials}
	if c := r.resident(hello.Conversation); c != nil {
		c.mu.Lock()
		session.Lead = c.rec.Lead
		c.mu.Unlock()
	}
	return session, true
}

// resolveMCPTokenContext resolves token as ResolveMCPTokenContext does;
// connect marks the token's first resolution as the harness reaching ws-mcp
// (MCPSession.Connected).
func (r *Runner) resolveMCPTokenContext(ctx context.Context, token string, connect bool) (wsdashboard.ProxyHello, <-chan struct{}, string, string, bool) {
	if token == "" {
		return wsdashboard.ProxyHello{}, nil, "missing bearer", "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reason := "token unknown"
	recoveryAttemptID := ""
	transient := false
	expired := false
	r.mu.Lock()
	t := r.mcpTokens[token]
	var pending *mcpPendingRecovery
	if t == nil {
		pending = r.mcpPending[token]
	}
	r.mu.Unlock()
	if t == nil && pending != nil {
		// This persisted token is scheduled for startup reattach: perform a
		// lock-free bounded wait until its recovery settles, ctx cancels, or
		// the daemon stops. Genuinely unknown tokens bypass this branch and
		// fail 401 immediately.
		recoveryAttemptID = pending.attemptID
		if mcpAfterMiss != nil {
			mcpAfterMiss()
		}
		select {
		case <-pending.done:
		case <-ctx.Done():
			return wsdashboard.ProxyHello{}, nil, "request canceled", recoveryAttemptID, true
		case <-r.quit:
			return wsdashboard.ProxyHello{}, nil, "daemon stopping", recoveryAttemptID, true
		default:
			wait := time.NewTimer(mcpRejoinWait)
			select {
			case <-pending.done:
			case <-ctx.Done():
				wait.Stop()
				return wsdashboard.ProxyHello{}, nil, "request canceled", recoveryAttemptID, true
			case <-r.quit:
				wait.Stop()
				return wsdashboard.ProxyHello{}, nil, "daemon stopping", recoveryAttemptID, true
			case <-wait.C:
				reason = "rejoin wait expired"
				transient = true
				expired = true
			}
			wait.Stop()
		}
		// Re-lookup active token after the wait settles: restoration installs
		// r.mcpTokens[token] before closing pending.done, so a resolved token
		// proceeds even if it finished between lookup and wait.
		r.mu.Lock()
		t = r.mcpTokens[token]
		if t == nil && expired && connect {
			r.recordMCPWaitMissLocked(token)
		}
		r.mu.Unlock()
	}
	if t == nil {
		return wsdashboard.ProxyHello{}, nil, reason, recoveryAttemptID, transient
	}
	select {
	case <-t.ready:
	case <-t.void:
		return wsdashboard.ProxyHello{}, nil, "token void", recoveryAttemptID, false
	case <-ctx.Done():
		return wsdashboard.ProxyHello{}, nil, "request canceled", recoveryAttemptID, true
	default:
		if mcpAfterStartWait != nil {
			mcpAfterStartWait()
		}
		timer := time.NewTimer(mcpStartWait)
		select {
		case <-t.ready:
			timer.Stop()
		case <-t.void:
			timer.Stop()
			return wsdashboard.ProxyHello{}, nil, "token void", recoveryAttemptID, false
		case <-ctx.Done():
			timer.Stop()
			return wsdashboard.ProxyHello{}, nil, "request canceled", recoveryAttemptID, true
		case <-timer.C:
			return wsdashboard.ProxyHello{}, nil, "process start wait expired", recoveryAttemptID, recoveryAttemptID != ""
		}
	}
	select {
	case <-t.void:
		return wsdashboard.ProxyHello{}, nil, "token void", recoveryAttemptID, false
	default:
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if connect {
		select {
		case <-t.connected:
		default:
			close(t.connected)
		}
	}
	hello := t.hello
	// The token is the binding: only this resolution names the conversation.
	hello.Conversation = t.id
	hello.ExecCutover = t.cutover
	hello.NativeReadsRemoved = t.nativeReadsRemoved
	hello.ExtChatAccess = slices.Clone(t.extChatAccess)
	hello.ConvHistoryAccess = t.convHistoryAccess
	hello.ComputerUseAccess = t.computerUseAccess
	hello.ComputerUseRemoteAccess = t.computerUseRemoteAccess
	hello.DashboardControlAccess = t.dashboardControlAccess
	hello.WorkflowMode = t.workflowMode
	hello.FileWrites = t.fileWrites
	hello.RecordExecLaunch = t.recordExecLaunch
	// One stable binding pointer per entry across every resolution and
	// reuse, so ingress can prove the cached session's identity.
	hello.WorkerMCP = t.binding
	// Both fresh and restored tokens bind to the conversation, never a call's key.
	// The closure resolves the current conv by id (no conv is retained):
	// while parked no conv is resident and approval stays manual.
	hello.ApprovalStrategy = func() string {
		select {
		case <-t.void:
			return string(ApprovalStrategyManual)
		default:
		}
		r.mu.Lock()
		current := r.convs[t.id]
		r.mu.Unlock()
		if current == nil {
			return string(ApprovalStrategyManual)
		}
		return string(current.effectiveApprovalStrategy())
	}
	return hello, t.void, "", recoveryAttemptID, false
}

// restoreToolExposure reads the active binding, not the staged launch target.
// A path without a live HTTP binding keeps the legacy renderer's facts.
func (c *conv) restoreToolExposure() WorkerToolExposure {
	rec := c.record()
	r := c.r
	r.mu.Lock()
	t := r.mcpTokens[r.mcpTokenOf[rec.ReplyID]]
	exposure := WorkerToolExposure{}
	if r.convs[rec.ReplyID] == c && t != nil && t.id == rec.ReplyID && t.harness == rec.Backend &&
		rec.MCPToken == t.token && (rec.HolderID == "" || rec.MCPHolder == rec.HolderID) {
		select {
		case <-t.ready:
			select {
			case <-t.void:
			default:
				exposure = WorkerToolExposure{Conversation: t.id, WorkflowMode: t.workflowMode,
					FileWrites: t.fileWrites, ExecCutover: t.cutover, NativeReadsRemoved: t.nativeReadsRemoved}
			}
		default:
		}
	}
	r.mu.Unlock()
	if exposure.Conversation != "" {
		// This takes c.mu and may resolve selections; never call it under r.mu.
		exposure.ApprovalStrategy = c.effectiveApprovalStrategy()
	}
	return exposure
}

// markMCPExtChatAccess binds trusted discovery state, never caller input.
func (r *Runner) markMCPExtChatAccess(id string, plugins []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.extChatAccess = slices.Clone(plugins)
	}
}

// markMCPWorkflowMode binds the lead launch's captured workflow-mode
// target onto conversation id's current ws-mcp token, so token
// resolution (the only writer of ProxyHello.WorkflowMode) pins the
// connection to the mode the launch stamped. Trusted runner state,
// never caller or wire input; "" leaves the connection unpinned.
func (r *Runner) markMCPWorkflowMode(id string, mode wsflowmode.ModeID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpTokens[r.mcpTokenOf[id]]; t != nil {
		t.workflowMode = mode
	}
}

// markMCPConvHistoryAccess binds the start-time conv_history_access snapshot
// onto conversation id's current ws-mcp token so tools/list reflects it.
func (r *Runner) markMCPConvHistoryAccess(id string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.convHistoryAccess = on
	}
}

// recordMCPWaitMissLocked tracks early timeouts while startup recovery or a
// per-token pending recovery entry can still restore the session. Cap the
// table because the bearer is untrusted until it matches.
func (r *Runner) recordMCPWaitMissLocked(token string) {
	if r.mcpPending[token] == nil {
		select {
		case <-r.rejoined:
			return
		default:
		}
	}
	const maxMisses = 256
	if len(r.mcpWaitMisses) >= maxMisses {
		return
	}
	if r.mcpWaitMisses == nil {
		r.mcpWaitMisses = make(map[[32]byte]struct{})
	}
	r.mcpWaitMisses[sha256.Sum256([]byte(token))] = struct{}{}
}

func (r *Runner) takeMCPWaitMiss(token string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.mcpWaitMisses) == 0 {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	_, missed := r.mcpWaitMisses[digest]
	delete(r.mcpWaitMisses, digest)
	if len(r.mcpWaitMisses) == 0 {
		r.mcpWaitMisses = nil
	}
	return missed
}

func (r *Runner) finishMCPRejoin() {
	r.finishMCPRejoinWithActive(nil)
}

// finishMCPRejoinWithActive closes the startup publication barrier (r.rejoined)
// and clears pending recovery entries for conversations that are no longer
// actively reattaching, while preserving entries for conversations in keep
// (e.g. a worker still awaiting an incomplete census or detached holder) until
// their own terminal restore/failure/shutdown event.
func (r *Runner) finishMCPRejoinWithActive(keep map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for token, p := range r.mcpPending {
		if keep[p.replyID] {
			continue
		}
		r.removePendingMCPRecoveryEntryLocked(token, p)
	}
	r.publishLiveTokensLocked()
	if len(r.mcpPending) == 0 {
		r.mcpPending = nil
		r.mcpPendingByID = nil
		r.mcpWaitMisses = nil
	}
	r.rejoinOnce.Do(func() { close(r.rejoined) })
}

// durableEnv returns base without inherited ws session identity or parent
// harness session variables, keeping user state such as PATH, HOME,
// USERPROFILE, WS_CACHE_HOME, and WS_CONFIG_HOME.
func durableEnv(base []string) []string {
	return wsharnessenv.DropDurable(base)
}

// mcpHello is the hello the stdio launcher would have sent for a harness
// started with harnessEnv whose ws-mcp entry carries env: the launcher
// inherits the harness's environment, the entry's environment overrides
// it, and the launcher adds the harness PID and its runtime binary.
func mcpHello(harnessEnv []string, env map[string]string, cwd string, pid int, version string) wsdashboard.ProxyHello {
	return mcpHelloForOS(runtime.GOOS, harnessEnv, env, cwd, pid, version)
}

func mcpHelloForOS(goos string, harnessEnv []string, env map[string]string, cwd string, pid int, version string) wsdashboard.ProxyHello {
	out := make(map[string]string, len(harnessEnv)+len(env)+2)
	for _, kv := range harnessEnv {
		if name, value, ok := strings.Cut(kv, "="); ok {
			if goos == "windows" {
				deleteEnvFold(out, name)
			}
			out[name] = value
		}
	}
	// The session's credentials are the harness's, not its server's.
	if goos == "windows" {
		deleteEnvFold(out, EnvMCPSessionURL)
		deleteEnvFold(out, EnvMCPSessionToken)
		for name := range env {
			deleteEnvFold(out, name)
		}
		deleteEnvFold(out, "WS_MCP_HARNESS_PID")
		deleteEnvFold(out, "WS_MCP_RUNTIME_BINARY")
	} else {
		delete(out, EnvMCPSessionURL)
		delete(out, EnvMCPSessionToken)
	}
	for name, value := range env {
		out[name] = value
	}
	out["WS_MCP_HARNESS_PID"] = strconv.Itoa(pid)
	if exe, err := os.Executable(); err == nil {
		out["WS_MCP_RUNTIME_BINARY"] = exe
	}
	return wsdashboard.ProxyHello{
		Protocol:    wsdashboard.ProxyProtocol,
		Mode:        wsdashboard.ProxyModeMCP,
		Cwd:         cwd,
		ProjectRoot: lookupEnvKey(goos, out, "WS_MCP_PROJECT_ROOT"),
		Env:         out,
		Harness:     lookupEnvKey(goos, out, "WS_MCP_HARNESS"),
		OwnerPID:    pid,
		Version:     version,
	}
}

func deleteEnvFold(m map[string]string, target string) {
	for k := range m {
		if strings.EqualFold(k, target) {
			delete(m, k)
		}
	}
}

func lookupEnvKey(goos string, m map[string]string, target string) string {
	if v, ok := m[target]; ok || goos != "windows" {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, target) {
			return v
		}
	}
	return ""
}

// mcpSessionEnv is env with session's credentials, and without any a
// parent session left behind when session is nil.
func mcpSessionEnv(env []string, session *MCPSession) []string {
	set := map[string]string{EnvMCPSessionURL: "", EnvMCPSessionToken: ""}
	if session != nil {
		set[EnvMCPSessionURL], set[EnvMCPSessionToken] = session.URL, session.Token
	}
	return harnessEnv(env, nil, nil, set)
}

// forgetMCP clears the record's ws-mcp session (Record.MCPToken).
func (rec *Record) forgetMCP() {
	rec.MCPExtChatAccess = nil
	rec.MCPComputerUseAccess, rec.MCPComputerUseRemoteAccess = false, false
	rec.MCPToken, rec.MCPURL, rec.MCPEnv, rec.MCPHolder, rec.MCPConvHistoryAccess, rec.MCPDashboardControl = "", "", nil, "", false, false
	rec.MCPToolset = ""
}

// companionMCPToolset is the tool list a companion role's process is drawn
// with; "" for roles whose list does not version.
func companionMCPToolset(role string) string {
	if role == companionRoleRigStudio {
		return strings.Join(RigStudioToolset, ",")
	}
	return ""
}

// mcpURL is the HTTP route a process started now is given, or "" when the
// runner has no endpoint.
func (r *Runner) mcpURL() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.endpoint == "" {
		return ""
	}
	return r.endpoint + wsdashboard.ProxyHTTPPath
}

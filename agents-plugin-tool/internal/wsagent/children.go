package wsagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslive"
)

// children.go manages the daemon-owned spawn tree under a lead.
//
//   - Token. A conversation started through Runner.Spawn with a recorded
//     parent and tier, whose profile allows a delegation tool, gets a capability
//     token in its attached ws-mcp's environment (EnvPiToken, beside the
//     daemon's loopback base URL in EnvPiEndpoint). The token is drawn at
//     every process start, kept in memory only, and void once the process
//     ends or the conversation closes. A held worker's record and holder
//     carry a random association nonce instead (Record.Capability), which
//     this daemon never accepts as a credential; a rejoin draws a new token
//     (restoreToken). Its key stays a parentless delegate key:
//     the token, not the key, authorizes the token route below, and only
//     for the holder's own children.
//   - Route. POST /agents/by-token/<op> (agent.spawn, agent.interrupt,
//     agent.list, agent.tiers, and legacy history reads) with the token as a bearer credential, from this
//     machine only, and only for an op one of the holder's allowed tools
//     sends (tokenOpTools). A spawn records the holder as the child's parent
//     (ParentConversation); its depth (the lead is 0) may not pass
//     MaxSpawnDepth, and its tier may not pass the holder's own.
//   - Reports. A child's settled turns are mailed to its parent
//     (Options.ChildMail) when the turn fails/interrupts or finishes done
//     without pending work (holding). A parent waiting synchronously
//     (Wait) observes c.settled / c.settleC independently of mail delivery.
//   - Holding. Derived c.holding / c.holdingShell reflect pending work on an
//     idle non-lead child (background jobs, queued inputs/mail/reports,
//     cutover/compaction continuation, or open children) and suppress
//     interim TurnDone auto-mail without holding a suppressed body.
//   - Close. Closing a conversation closes its open descendants first,
//     deepest first. A process stop (idle, settings, the stop route) does
//     not: a child's report resumes the stopped parent. A finished child
//     does not close: its process sleeps on its idle timer and the next
//     message starts it again (agent_tools.go).

// Env names the runner sets on the ws-mcp it attaches to a spawned
// conversation that may spawn (children.go).
// Retained name check: legacy environment keys forwarded by workers (TestCapabilityTokenGoesToSpawnedWorkersOnly).
const (
	// EnvPiToken is the conversation's capability token for the token
	// route.
	// The historical variable names are part of cross-version worker forwarding.
	EnvPiToken = wsharnessenv.WorkerToken
	// EnvPiEndpoint is the daemon's loopback base URL ("http://127.0.0.1:
	// <port>"), where the token route is.
	EnvPiEndpoint = wsharnessenv.WorkerEndpoint
)

// MaxSpawnDepth caps the spawn tree: a lead is depth 0, a child it spawns
// depth 1, and so on; a conversation at the cap spawns none.
const MaxSpawnDepth = 4

// tokenRoute is the id segment of the token route. It holds a dash, which
// no reply-id does, so it never names a conversation.
const tokenRoute = "by-token"

var errDaemonDetached = &requestError{status: http.StatusServiceUnavailable, msg: "the dashboard daemon detached; reissue the wait"}

var errBadToken = &requestError{status: http.StatusUnauthorized, msg: "the capability token is not valid: only a running hosted worker holds one, and it ends with the worker process"}

// SetEndpoint gives the runner the daemon's loopback base URL, which a
// token holder's ws-mcp calls back on. The daemon sets it before Start;
// with none, no token is issued.
func (r *Runner) SetEndpoint(baseURL string) {
	r.mu.Lock()
	r.endpoint = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	r.mu.Unlock()
}

// mayHoldToken reports whether a conversation's process gets a capability
// token: a spawned one (a recorded parent and tier) whose profile allows an
// agent.* tool or legacy Pi history tool. A
// conversation opened through POST /agents has neither.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
func mayHoldToken(rec Record, def Profile) bool {
	if rec.silent != nil || rec.Lead || rec.Parent == nil || rec.Tier == "" {
		return false
	}
	for _, name := range def.WSTools {
		// Retained name check: a worker's allowlist holds the Pi extension's own pi.*
		// tool names alongside agent.*.
		if strings.HasPrefix(name, "agent.") || name == "pi.list" || name == "pi.transcript" {
			return true
		}
	}
	return false
}

type workerToken struct {
	id           string
	allowedTools string
}

// issueToken draws conversation id's token for a process start, voiding
// the one its last process had, and returns it with the endpoint; both are
// empty when the runner has no endpoint.
func (r *Runner) issueToken(id, allowedTools string) (token, endpoint string) {
	if token = r.drawSecret(); token == "" {
		return "", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.endpoint == "" {
		return "", ""
	}
	if old, ok := r.tokenOf[id]; ok {
		delete(r.tokens, old)
		r.touchLiveTokenLocked(old)
	}
	if r.tokens == nil {
		r.tokens, r.tokenOf = map[string]workerToken{}, map[string]string{}
	}
	r.tokens[token], r.tokenOf[id] = workerToken{id, allowedTools}, token
	r.touchLiveTokenLocked(token)
	r.publishLiveTokensLocked()
	return token, r.endpoint
}

// drawSecret is 32 random bytes as lowercase hex, or "" when the random
// source fails.
func (r *Runner) drawSecret() string {
	source := r.random
	if source == nil {
		source = rand.Reader
	}
	raw := make([]byte, 32)
	if _, err := io.ReadFull(source, raw); err != nil {
		return ""
	}
	return hex.EncodeToString(raw)
}

// issueStartToken issues conversation id's token for a process start with
// the association nonce its record and holder persist in the token's place.
// The nonce is drawn before the token is registered, and all three results
// are empty when either draw fails: a live token without an association
// would lose forwarding on a rejoin unnoticed.
func (r *Runner) issueStartToken(id, allowedTools string) (token, endpoint, association string) {
	if association = r.drawSecret(); association == "" {
		return "", "", ""
	}
	if token, endpoint = r.issueToken(id, allowedTools); token == "" {
		return "", "", ""
	}
	return token, endpoint, association
}

// capabilityHash is the holder metadata of an association value
// (Record.Capability).
func capabilityHash(association string) string {
	if association == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(association))
	return hex.EncodeToString(sum[:])
}

// restoreToken issues a rejoined worker a new token bound to its recorded
// allowlist, and returns it with the current endpoint. It is called only
// after the holder's recorded association matches. The association itself (a
// nonce, or the token an older daemon stored) is never registered. Both
// results are empty for a worker that held no token and when none could be
// issued; restoreWorkerMCP tells the two apart.
func (r *Runner) restoreToken(rec Record) (token, endpoint string) {
	if rec.Capability == "" {
		return "", ""
	}
	return r.issueToken(rec.ReplyID, rec.MCPEnv[EnvAllowedTools])
}

// revokeToken voids conversation id's token: its process ended, or it
// closed.
func (r *Runner) revokeToken(id string) {
	r.mu.Lock()
	r.revokeCapabilityLocked(id)
	// The hosted ws-mcp session token ends with the same process.
	r.dropMCPLocked(id)
	r.clearPendingMCPRecoveryByIDLocked(id)
	r.publishLiveTokensLocked()
	r.mu.Unlock()
}

// revokeCapabilityToken revokes only the capability credential, keeping a
// parked retained MCP entry resolvable: its next launch mints a fresh
// capability while the bearer and HTTP session stay parked fail-closed.
func (r *Runner) revokeCapabilityToken(id string) {
	r.mu.Lock()
	r.revokeCapabilityLocked(id)
	r.clearPendingMCPRecoveryByIDLocked(id)
	r.publishLiveTokensLocked()
	r.mu.Unlock()
}

// revokeCapabilityLocked drops id's capability token. The caller publishes
// (publishLiveTokensLocked) before it releases r.mu.
func (r *Runner) revokeCapabilityLocked(id string) {
	if old, ok := r.tokenOf[id]; ok {
		delete(r.tokens, old)
		delete(r.tokenOf, id)
		r.touchLiveTokenLocked(old)
	}
}

// tokenHolder is the open conversation token was issued to.
func (r *Runner) tokenHolder(token string) (*conv, string, error) {
	if token == "" {
		return nil, "", errBadToken
	}
	r.mu.Lock()
	binding, ok := r.tokens[token]
	c := r.convs[binding.id]
	r.mu.Unlock()
	if !ok || c == nil {
		return nil, "", errBadToken
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, "", errBadToken
	}
	return c, binding.allowedTools, nil
}

// depth is rec's depth in its spawn tree (a lead is 0), walking the
// parent chain through the runner's records; ok is false when the chain
// cannot be traced to a lead.
func (r *Runner) depth(rec Record) (int, bool) {
	d := 0
	for range MaxSpawnDepth + 8 {
		if rec.Parent == nil {
			return d, true
		}
		d++
		if rec.Parent.Kind != ParentConversation {
			return d, true
		}
		next, ok := r.memoryRecordOf(rec.Parent.ReplyID)
		if !ok {
			return 0, false
		}
		rec = next
	}
	return 0, false
}

// tierRank orders the capability tiers; 0 is no tier.
func tierRank(tier string) int {
	switch tier {
	case "small":
		return 1
	case "medium":
		return 2
	case "large":
		return 3
	case "xlarge":
		return 4
	}
	return 0
}

// ownChild refuses an id that is not one of parent's children.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
func (r *Runner) ownChild(tool, id string, parent ParentRef) error {
	st, err := r.Lineage(id)
	if err == nil && st.Backend == BackendPi && st.Parent != nil && *st.Parent == parent {
		return nil
	}
	return &requestError{status: http.StatusNotFound, msg: fmt.Sprintf("%s: %s is not one of this conversation's Pi subagents (pi.list lists them)", tool, id)}
}

// tokenReleaseNoticeInstant is the release instant a worker token's
// worktree.released notice for worktree may act on: the instant worktree's
// release marker records. The marker is written before the notice is sent,
// under the per-worktree release lock that also covers the notice, so a true
// notice always finds it, with the instant it claims when it claims one. A
// notice for a checkout with no marker, or claiming a different instant, is
// refused (conflict); an unreadable marker refuses too.
func tokenReleaseNoticeInstant(worktree, claimed string) (time.Time, error) {
	target := canonicalWorktreePath(worktree)
	at, ok, err := wsgit.WorktreeReleasedAt(target)
	if err != nil {
		return time.Time{}, conflict("worktree.released: cannot read the release marker of %s: %v", worktree, err)
	}
	if !ok {
		return time.Time{}, conflict("worktree.released: %s has no release marker; a release notice is accepted only after worktree.release recorded the release", worktree)
	}
	if claimed = strings.TrimSpace(claimed); claimed != "" {
		want, err := time.Parse(time.RFC3339Nano, claimed)
		if err != nil || !want.Equal(at) {
			return time.Time{}, conflict("worktree.released: released_at %q does not match the release marker of %s (%s)", claimed, worktree, at.UTC().Format(time.RFC3339Nano))
		}
	}
	return at, nil
}

// tokenRootLead reports whether a token's conversation is a root lead (a
// lead nobody spawned), the only caller worktree.release's force gate admits.
func tokenRootLead(c *conv) bool {
	rec := c.record()
	return rec.Lead && rec.Parent == nil
}

// tokenOpTools is every op the token route serves, with the ws tools whose
// ws-mcp calls send it: a holder may call the op when its launch allowlist
// names any one of them. An op without a row is an unknown route, so an op
// added to the handlers alone stays closed.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
var tokenOpTools = map[string][]string{
	"agent.spawn":              {"agent.spawn"},
	AgentSpawnBatchTool:        {AgentSpawnBatchTool},
	AgentSpawnPlaybookTool:     {AgentSpawnPlaybookTool},
	AgentCollectionReleaseTool: {AgentCollectionReleaseTool},
	"agent.interrupt":          {"agent.interrupt"},
	"agent.list":               {"agent.list"},
	"agent.grant":              {"agent.grant"},
	"agent.revoke":             {"agent.revoke"},
	// Both raw spawn tools read the tiers to route a dynamic one.
	"agent.tiers": {"agent.tiers", "agent.spawn", AgentSpawnBatchTool},
	"compact":     {"compact"},
	// All three read a checkout's occupancy. Closing its idle children
	// (close_owned_idle) additionally needs worktree.release (serveToken).
	"worktree.children": {"worktree.release", "worktree.acquire", "worktree.remove"},
	"worktree.released": {"worktree.release"},
	"list":              {"pi.list"},
	"transcript":        {"pi.transcript"},
}

// checkTokenTools refuses op unless allowedTools, a holder's comma-separated
// launch allowlist, names one of tools. A list with no names is unrestricted,
// as ws-mcp reads it: a holder restored from an old record without MCPEnv has
// no recorded allowlist (restoreToken), and it must keep working. The refusal
// is a 403, never the unknown-route 404 a forwarder takes for an older daemon.
func checkTokenTools(op, allowedTools string, tools []string) error {
	named := false
	for _, name := range strings.Split(allowedTools, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if slices.Contains(tools, name) {
			return nil
		}
		named = true
	}
	if !named {
		return nil
	}
	return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: not in this worker's tool allowlist (requires %s)", op, strings.Join(tools, " or "))}
}

// serveToken serves worker calls and legacy history reads scoped to the token holder.
// The holder's launch allowlist bounds the ops before any body is read: its own
// ws-mcp filters by the same list, but a direct POST does not pass through it.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
func (r *Runner) serveToken(w http.ResponseWriter, req *http.Request, op string) {
	if local, _ := r.opts.Trusted(req); !local {
		http.Error(w, "unknown agent route", http.StatusNotFound)
		return
	}
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	select {
	case <-r.rejoined:
	case <-req.Context().Done():
		return
	case <-r.quit:
		writeAnswer(w, 0, nil, errDaemonDetached)
		return
	}
	token, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	caller, allowedTools, err := r.tokenHolder(strings.TrimSpace(token))
	if err != nil {
		writeAnswer(w, 0, nil, err)
		return
	}
	tools, known := tokenOpTools[op]
	if !known {
		http.Error(w, "unknown agent route", http.StatusNotFound)
		return
	}
	if err := checkTokenTools(op, allowedTools, tools); err != nil {
		writeAnswer(w, 0, nil, err)
		return
	}
	if op == "compact" {
		// hint is additive (T0): an older daemon's body struct without it
		// ignores the field under plain json.Unmarshal.
		var body struct {
			Target string `json:"target"`
			Resume *bool  `json:"resume"`
			Hint   string `json:"hint"`
		}
		if !decode(w, req, &body) {
			return
		}
		writeAnswer(w, http.StatusOK, r.CompactWithHint(caller.record().WSKey, body.Target, body.Resume, body.Hint), nil)
		return
	}
	if op == "worktree.children" {
		var body struct {
			Worktree       string `json:"worktree"`
			CloseOwnedIdle bool   `json:"close_owned_idle"`
		}
		if !decode(w, req, &body) {
			return
		}
		if strings.TrimSpace(body.Worktree) == "" {
			writeAnswer(w, 0, nil, badRequest("worktree.children: worktree is required"))
			return
		}
		if body.CloseOwnedIdle {
			if err := checkTokenTools("worktree.children close_owned_idle", allowedTools, []string{"worktree.release"}); err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
			err := r.CloseIdleWorktreeChildren(req.Context(), body.Worktree, caller.record().WSKey)
			writeAnswer(w, http.StatusOK, map[string]any{"closed_idle": err == nil}, err)
			return
		}
		children := r.ActiveChildrenInWorktree(body.Worktree)
		if children == nil {
			children = []BoundWorktreeChild{}
		}
		writeAnswer(w, http.StatusOK, map[string]any{"children": children}, nil)
		return
	}
	if op == "worktree.released" {
		// worktree.release's notice after it recorded the worktree's release
		// marker. It touches only conversations that release already ended
		// (bound before the marker), so a caller cannot reach any other.
		var body struct {
			Worktree    string `json:"worktree"`
			ReleasedAt  string `json:"released_at"`
			CancelTurns bool   `json:"cancel_turns"`
			// Probe asks only whether this daemon takes release notices:
			// worktree.release asks before it changes anything, and refuses
			// while live agents are bound to a daemon that would not take
			// the notice (an older one answers its unknown-route refusal).
			Probe bool `json:"probe"`
		}
		if !decode(w, req, &body) {
			return
		}
		if body.Probe {
			writeAnswer(w, http.StatusOK, map[string]any{"probe": true}, nil)
			return
		}
		if strings.TrimSpace(body.Worktree) == "" {
			writeAnswer(w, 0, nil, badRequest("worktree.released: worktree is required"))
			return
		}
		// A worker token's notice is believed only as far as the durable
		// marker bears it out: the release instant is the marker's, and a
		// notice for a checkout with no marker, or one naming another
		// instant, is refused and touches nothing. Otherwise any worker could
		// retire every binding of a checkout that was never released.
		at, err := tokenReleaseNoticeInstant(body.Worktree, body.ReleasedAt)
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		// Cancelling turns is a forced release's, which only a root lead may
		// make (worktree.release's force gate). A token belongs to a spawned
		// conversation, never to a root lead, so its notice ends the bindings
		// but cancels no turn: refusing the whole notice instead would leave
		// a normal release through a worker's ws-mcp with its earlier
		// bindings still taking input.
		cancel := body.CancelTurns && tokenRootLead(caller)
		convs := r.CheckoutReleased(body.Worktree, at, cancel)
		if convs == nil {
			convs = []ReleasedConversation{}
		}
		answer := map[string]any{"conversations": convs}
		if body.CancelTurns && !cancel {
			answer["cancel_refused"] = true
		}
		writeAnswer(w, http.StatusOK, answer, nil)
		return
	}
	if strings.HasPrefix(op, "agent.") {
		// agent.* checks each harness it spawns on itself (spawnableHarness).
		r.serveAgentToken(w, req, caller, op, allowedTools)
		return
	}
	parent := ParentRef{Kind: ParentConversation, ReplyID: caller.record().ReplyID}
	switch op {
	case "list":
		children := r.Children(parent)
		children = slices.DeleteFunc(children, func(st State) bool { return st.Backend != BackendPi })
		if children == nil {
			children = []State{}
		}
		writeAnswer(w, http.StatusOK, map[string]any{"conversations": children}, nil)
	case "transcript":
		var body struct {
			ID string `json:"id"`
		}
		if !decode(w, req, &body) {
			return
		}
		if err := r.ownChild("pi.transcript", body.ID, parent); err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		records, err := r.Transcript(body.ID)
		if records == nil {
			records = []wslive.RingRecord{}
		}
		writeAnswer(w, http.StatusOK, map[string]any{"records": records}, err)
	default:
		http.Error(w, "unknown agent route", http.StatusNotFound)
	}
}

// isClosed reports whether the conversation is closed.
func (c *conv) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// newReportID generates a short random identifier.
func newReportID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// steeredReport is a report or user message steered into the running turn:
// seq is its steer command's place among the process's (steerSeq). Mark is
// the candidate Send coverage, applied only once the harness takes it.
// Text is exactly what was steered, which the harness's taken messages
// match (steerTaken, RecoveredSteers). Mail is a steered mail's text as
// Drain gave it, set when its steer carried a sender legend: one requeued
// for a turn goes back without that legend, so its next submission
// resolves a current one (requeued).
type steeredReport struct {
	Text string `json:"text"`
	Seq  int    `json:"seq"`
	Mail string `json:"mail,omitempty"`
	Mark uint64 `json:"-"`
	// All marked steers awaiting late receipts share one published result.
	origin *steerOrigin
	// In-memory only, exactly the passive versions carried in Text.
	passive *passiveReservation
	// Clean is the steered text without transient model-only directives (such
	// as whiteboard-only or ambient directives), so a requeued steer never
	// leaks stale directives into a later turn. Empty when Text has none.
	Clean string `json:"clean,omitempty"`
	// InboxClaims names the wsinbox runner-claims entries staged for this
	// steer; they move to drained/ only once acceptance is confirmed or a
	// requeued idle turn sends them. Additive optional field (T0).
	InboxClaims []string `json:"inbox_claims,omitempty"`
	// Queued preserves the exact original dashboard inputs for a lead steer so
	// rejection or process exit requeues them verbatim into Record.Queued.
	// Additive optional field (T0).
	Queued []QueuedInput `json:"queued,omitempty"`
	// Senders are the reply ids that sent this input, taken only from the
	// mailbox or inbox delivery, never from its text. Empty when unknown.
	// Additive optional field (T0).
	Senders []string `json:"senders,omitempty"`
	// AmbientID links an unconfirmed steer to its pending compactionAmbient
	// delta (in-memory only).
	AmbientID string `json:"-"`
	// stagedIDs names the entries whose staged actions wait for Text. A lead
	// steer links them on its Queued inputs instead.
	stagedIDs []string
}

// requeued is the text a steer no run took goes to the next turn as: a
// steered mail without the legend its steer carried, else Clean (without
// transient directives), else Text.
func (s steeredReport) requeued() string {
	if s.Mail != "" {
		return s.Mail
	}
	if s.Clean != "" {
		return s.Clean
	}
	return s.Text
}

// steerWorker submits a spawned worker's marked inbox messages through the
// selected native steer path as child reports. Acknowledged transports
// retain recovery tracking; plain stdin transfers ownership on write. The
// caller checked that its turn runs and replay has finished.
func (c *conv) steerWorker() {
	if c.rec.Parent == nil || c.frozenCut() || c.unansweredSavePending {
		return
	}
	ctl := controlsFor(c.proc)
	st, confirmed := ctl.steerTransport(false)
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	if st == nil || (caps != nil && !caps.Allows(ItemSteer)) {
		return
	}
	// A refused steer in Reports must run before a later drain can
	// advance the prefix. Respect prompt and notice holds too.
	if c.holdsNotices(ctl) || c.holdsSteer(ctl) || len(c.rec.Reports) > 0 {
		return
	}
	c.steerQueuedMail()
	if len(c.rec.Mail) > 0 || c.proc == nil {
		return
	}
	if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
		c.steerDurableInbox(p)
		return
	}
	// A harness-initiated successor can bypass canKick. Never carry
	// its receipt onto a predecessor awaiting confirmation.
	if c.hasPublishedSteerAfter(0) {
		return
	}
	recs, candidate, covered := c.claimSteerInputs(nil)
	c.prepareStaged(recs)
	c.inboxMutated(len(recs))
	c.cutoverInstructionLeft(recs)
	names := steerClaimNames(recs)
	parts := recordParts(recs)
	if len(parts) == 0 {
		c.finishSteerClaims(names, true)
		return
	}
	from := c.drained
	c.steerDrainMark = candidate
	c.drained = max(c.drained, covered)
	var instructions []string
	for _, p := range parts {
		if !p.Exec && !p.SystemNotice {
			instructions = append(instructions, p.Text)
		}
	}
	text := partsText(parts)
	genuine := steeredGenuine(recs)
	s := steeredReport{Text: text, Mark: covered, InboxClaims: names, Senders: c.claimSenders(names), stagedIDs: stagedRecordIDs(recs)}
	if confirmed {
		c.steerSeq++
		s.Seq = c.steerSeq
		// Workers publish on submission and recover to Reports. Only
		// the unanswered journal needs the original queued payload.
		c.steered = append(c.steered, s)
	}
	var batch []unansweredInput
	if genuine {
		batch = []unansweredInput{inboxCandidate(newReportID(), s.Seq, queuedFromRecords(recs, from, false, true))}
	}
	saveDrain := func(rec *Record) {
		rec.TurnMark = c.turnMark
		rec.saveSteerDrain(c.drained, candidate)
		recordWorkerInstruction(rec, strings.Join(instructions, "\n\n"))
	}
	var err error
	if confirmed || genuine {
		err = c.update(func(rec *Record) {
			if confirmed {
				c.applySteeredRecord(rec)
				saveDrain(rec)
			}
			rec.stageUnanswered(batch)
		})
	}
	if err == nil {
		// A checkout release or a changed transport can cross the drain.
		current, ack := controlsFor(c.proc).steerTransport(false)
		if current == nil || ack != confirmed {
			err = fmt.Errorf("steer transport changed during input claim")
		} else {
			err = c.submitNativeSteer(current, text)
		}
	}
	if err != nil {
		if confirmed {
			c.steered = c.steered[:len(c.steered)-1]
			c.steerSeq--
		}
		c.parkedReports = 0
		saved := c.update(func(rec *Record) {
			if confirmed {
				c.applySteeredRecord(rec)
			} else {
				saveDrain(rec)
			}
			if genuine {
				rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-1, 1, 0)
			}
			rec.appendReports(splitReportTexts(text), s.stagedIDs)
		})
		c.finishSteerClaims(names, saved == nil)
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer a message: %v\n", c.rec.ReplyID, err)
		c.kick()
		c.changed(false)
		return
	}
	if genuine {
		c.noteGenuineSteer()
	}
	if !confirmed {
		c.acceptStaged(s.stagedIDs)
		c.turnMark = max(c.turnMark, covered)
		err = c.update(func(rec *Record) {
			saveDrain(rec)
			if genuine {
				rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-1, 1, 1)
			}
		})
		c.finishSteerReceipt(names, liveEvents(parts), err == nil, false)
		return
	}
	c.applyLive(liveEvents(parts))
	c.changed(false)
}

// takeReport takes a report or notice into the conversation: steered into
// the running turn when its harness takes a message mid-turn, else kept
// for its next turn (Record.Reports), which starts now when none runs. It runs in the loop.
func (c *conv) takeReport(text string) {
	c.takeSteer(text, 0)
}

func (c *conv) takeSteer(text string, mark uint64) {
	c.takeSteerLive(text, mark, userEvents(text))
}

// takeSteerLive is takeSteer with the ring's account of text (liveEvents),
// for a steer whose parts are not all the user's own.
func (c *conv) takeSteerLive(text string, mark uint64, live []wslive.Event) {
	c.takeSteerLiveWith(text, mark, live, false)
}

func (c *conv) takeSteerLiveWith(text string, mark uint64, live []wslive.Event, genuine bool) {
	if c.r.durableProcess(c.rec.Backend) {
		if p, ok := c.proc.(durableSteerProcess); ok && c.turn && c.rec.DurableTurn != nil && !c.rec.Lead &&
			!c.wrapHold && c.compactPending == nil && !c.compacting && !c.compactCommand && !c.frozenCut() && !c.unansweredSavePending &&
			!c.turnAlarmCheckOnly && (genuine || !c.compactInternalTurn) {
			queued := false
			c.admitInput(func() {
				queued = c.queueDurableSteer(p, durableSteer{Text: text, Mark: mark}, nil, nil, 0, live)
			})
			if queued {
				if genuine {
					c.noteGenuineSteer()
				}
				return
			}
		}
		// An ordinary report starts its turn, which carries any parked ones
		// with it (reportsParked).
		c.parkedReports = 0
		c.update(func(rec *Record) { rec.appendReports(splitReportTexts(text), nil) })
		c.kick()
		c.changed(false)
		return
	}
	st, confirmed := controlsFor(c.proc).steerTransport(false)
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	if st != nil && (caps == nil || caps.Allows(ItemSteer)) && c.turn && !c.rec.Lead && !c.replaying &&
		!c.wrapHold && c.compactPending == nil && !c.compacting && !c.compactCommand && !c.frozenCut() && !c.unansweredSavePending &&
		!c.turnAlarmCheckOnly && (genuine || !c.compactInternalTurn) {
		seq := c.steerSeq
		if confirmed {
			// Persist before an acknowledged write: a holder can accept it
			// and outlive the daemon before its receipt reaches the runner.
			c.steerSeq++
			seq = c.steerSeq
			c.steered = append(c.steered, steeredReport{Text: text, Seq: seq, Mark: mark})
			c.saveSteered()
		}
		var err error
		if refusedBy := c.admitInput(func() { err = st.Steer(text) }); refusedBy != "" {
			// Its checkout's release ended the binding after the caller's
			// snapshot: kept for a next turn, which kick refuses.
			err = checkoutReleasedRefusal(refusedBy)
		}
		if err == nil {
			if !confirmed {
				c.turnMark = max(c.turnMark, mark)
			}
			if genuine {
				c.noteGenuineSteer()
			}
			c.applyLive(live)
			c.changed(false)
			return
		}
		if confirmed {
			c.steered = slices.DeleteFunc(c.steered, func(s steeredReport) bool { return s.Seq == seq })
			c.saveSteered()
		}
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer a message: %v\n", c.rec.ReplyID, err)
	}
	c.parkedReports = 0
	c.update(func(rec *Record) { rec.appendReports(splitReportTexts(text), nil) })
	c.kick()
	c.changed(false)
}

// steerAnswered takes the harness's answer to a steer command: a refused
// message goes as a turn instead. Harnesses that correlate answers by prompt
// identity (ans.Text) match by exact text; strict-FIFO harnesses match by Seq.
// With no turn running, the steered messages no run took go as the next turn
// once every one is answered (unsteer). It runs in the loop.
func (c *conv) steerAnswered(ans SteerAnswer) {
	c.steerAnswers++
	if ans.Refusal == "" && ans.Text == "" && !c.rec.Lead {
		// FIFO RPC success accepts a worker steer for a possible cut.
		// Only UserTaken retires the ordinary queue and advances coverage.
		// handle persists this with the answer cursor in the same event.
		c.mu.Lock()
		c.rec.acceptNativeInput(c.steerAnswers)
		c.mu.Unlock()
	}
	if ans.Refusal != "" {
		idx := -1
		if ans.Text != "" {
			for i, s := range c.steered {
				if s.Text == ans.Text {
					idx = i
					break
				}
			}
		}
		if ans.Text == "" {
			for i, s := range c.steered {
				if s.Seq == c.steerAnswers {
					idx = i
					break
				}
			}
		}
		if idx >= 0 {
			fmt.Fprintf(c.r.opts.Log, "agent %s: the harness refused a steered message (%s); it goes as a turn\n", c.rec.ReplyID, ans.Refusal)
			c.requeueSteer(idx)
		}
	}
	if !c.turn && !c.replaying {
		c.unsteer(false)
		c.kick()
	}
}

// requeueSteer moves the one pending steer at i to its next-turn queue while
// the others stay pending.
func (c *conv) requeueSteer(i int) {
	s := c.steered[i]
	if s.Mark != 0 {
		// Requeue creates a hole through every later candidate.
		for j := i + 1; j < len(c.steered); j++ {
			c.steered[j].Mark = 0
			c.steered[j].origin = nil
		}
	}
	c.steered = slices.Delete(c.steered, i, i+1)
	delete(c.steerLive, s.Seq)
	c.dropAmbientSteer(s.AmbientID)
	c.requeueSteerEntries([]steeredReport{s})
}

// steerTaken drops a steered message the running turn took, advances that
// turn's Send coverage, acknowledges any staged inbox claims, and publishes
// its deferred live events once acceptance is confirmed. It runs in the loop.
func (c *conv) steerTaken(text string, quiet bool) {
	c.steerTakenIdentity(text, nil, quiet)
}

// steerTakenIdentity matches an accepted echo by its pre-mask identity when
// present, and by exact text otherwise.
func (c *conv) steerTakenIdentity(text string, id steerIdentity, quiet bool) {
	// After a cut a surviving queue belongs to retirement. An echo of
	// an accepted copy cannot identify a still-pending identical input.
	if c.frozenCut() && controlsFor(c.proc).queuedSteers != nil {
		return
	}
	// A quiet tagged echo was applied at or before the saved cursor and must
	// not consume a later identical steer. Reattach also delivers unseen
	// echoes beyond the cursor, which still need matching.
	if quiet && id != nil {
		return
	}
	for i, s := range c.steered {
		matched := s.Text == text
		if id != nil {
			matched = id.matches(s.Text)
		}
		if matched {
			c.steerTakenAt(i, quiet)
			return
		}
	}
}

// steerTakenAt also settles an acknowledged worker RPC at an owned cut.
// The caller matches Seq before removing the ordinary queue copy, since
// several distinct accepted steers can carry exactly the same text.
func (c *conv) steerTakenAt(i int, quiet bool) {
	s := c.steered[i]
	// Ahead of the receipt write, which drops the link to these actions.
	c.acceptStaged(s.allStagedIDs())
	c.submittedRemoteMail(s.Mail)
	mark := consumeSteerMark(s.Mark, i, func(j int) *uint64 { return &c.steered[j].Mark })
	c.steered = slices.Delete(c.steered, i, i+1)
	live := c.steerLive[s.Seq]
	delete(c.steerLive, s.Seq)
	var ids []string
	if c.rec.BoardSidecarEnabled {
		ids, _ = boardUserInputs(s.Queued)
	}
	c.passive.acceptSteer(s.passive)
	saved := c.recordSteerReceipt(s, mark, ids)
	if s.AmbientID != "" {
		c.compactionAmbientSteerAccepted(s.AmbientID)
	}
	// Recovered leads have no in-memory events. Publish only once
	// the receipt has removed the matching steer from disk.
	if len(live) == 0 {
		live = c.liveFromSteered(s)
	}
	c.finishSteerReceipt(s.InboxClaims, live, saved, quiet)
	// Resume an idle kick or the successor's deferred steer.
	if !c.replaying && !quiet && c.rec.Parent != nil && (!c.turn && len(c.steered) == 0 || c.turn && s.origin != nil) {
		c.signalInbox()
	}
}

func (c *conv) liveFromSteered(s steeredReport) []wslive.Event {
	if len(s.Queued) > 0 {
		shown := make([]livePart, 0, len(s.Queued))
		for _, input := range s.Queued {
			if input.Text != "" {
				shown = append(shown, livePart{Text: input.Text, Exec: input.Exec})
			}
		}
		return liveEvents(shown)
	}
	if c.rec.Lead && s.Mail != "" {
		return []wslive.Event{*wakeEvent("mail", "mailbox", "", s.Text).Live}
	}
	return nil
}

// unsteer moves untaken messages to the next turn after the harness can no
// longer take them. For ACP, a live TurnEnd may precede a newly written steer,
// and SteerAnswer precedes UserTaken: neither permits requeueing that steer.
// Its explicit refusal, acceptance, or process exit settles it instead.
// recovered permits requeueing persisted pre-write leftovers after an idle
// replay, when the runner has submitted no new input. It runs in the loop.
func (c *conv) unsteer(recovered bool) {
	if len(c.steered) == 0 || c.turn {
		return
	}
	ctl := controlsFor(c.proc)
	// A restored frozen queue may have lost the final acknowledgement.
	// Its untaken suffix stays local until the idle clear succeeds.
	retire := c.frozenCut() && ctl.queuedSteers != nil
	if ctl.replacesTurn {
		if !recovered {
			return
		}
	} else if !retire || !recovered {
		for _, s := range c.steered {
			if s.Seq > c.steerAnswers {
				return
			}
		}
	}
	// The cut retires a surviving backend queue once, including both
	// accepted and unconfirmed copies, before dispatching compaction.
	if st := ctl.reports; st != nil && !retire {
		if err := st.ClearSteered(); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: drop the steered reports the run did not take: %v\n", c.rec.ReplyID, err)
			c.stopProcess("")
		}
	}
	c.requeueSteered()
}

// requeueSteered moves every unconfirmed steer to its appropriate next-turn
// queue (Record.Queued for lead dashboard steers, Record.Mail for lead mail
// steers, Record.Reports for worker steers): the process ended, or the run
// ended without them. It reports whether there were any. It runs in the loop.
func (c *conv) requeueSteered() bool {
	if len(c.steered) == 0 {
		return false
	}
	entries := c.steered
	c.steered = nil
	for _, s := range entries {
		delete(c.steerLive, s.Seq)
		c.dropAmbientSteer(s.AmbientID)
	}
	c.requeueSteerEntries(entries)
	return true
}

func (c *conv) requeueSteerEntries(entries []steeredReport) {
	if len(entries) == 0 {
		return
	}
	var queued []QueuedInput
	var mail []string
	var claims []string
	var reports []steeredReport
	for _, s := range entries {
		switch {
		case len(s.Queued) > 0:
			queued = append(queued, s.Queued...)
		case c.rec.Lead && s.Mail != "":
			mail = append(mail, s.Mail)
			// A requeued steer has no sender to notify. Keep any earlier
			// held senders aligned with their original messages.
			if len(c.heldSenders) > 0 {
				c.holdSender("")
			}
		default:
			reports = append(reports, s)
			claims = append(claims, s.InboxClaims...)
		}
	}
	if len(reports) > 0 {
		c.parkedReports = 0
	}
	err := c.update(func(rec *Record) {
		// Inside the cutover window the journal survives this requeue
		// write verbatim instead of being candidate-discarded here and
		// restored by a later write: the requeued texts ride
		// Queued/Mail/Reports below and applySteeredRecord clears the
		// persisted Steered list in this same write, so a crash after
		// it neither loses the journal nor requeues twice on restart.
		// Ordinary process loss discards candidates exactly as before.
		if len(c.steered) == 0 {
			if !c.cutoverProtected() {
				rec.discardCandidates()
			}
		} else if !c.cutoverProtected() {
			// A single refusal leaves the other receipts in flight.
			rec.settleUnanswered(rec.UnansweredInputs.nativeCandidate(entries[0].Seq), 1, 0)
		}
		c.applySteeredRecord(rec)
		if len(queued) > 0 {
			rec.Queued = append(rec.Queued, queued...)
		}
		if len(mail) > 0 {
			rec.Mail = append(rec.Mail, mail...)
		}
		for _, s := range reports {
			rec.appendReports(splitReportTexts(s.requeued()), s.stagedIDs)
		}
	})
	c.finishSteerClaims(claims, err == nil)
}

func (c *conv) applySteeredRecord(rec *Record) {
	// Once no published candidate remains, a receipt or requeue owns
	// the full drain again. Partial open-turn counts stay untouched.
	if len(rec.SteerMarks) != 0 && rec.Drained < c.drained && !c.hasPublishedSteerAfter(rec.Drained) {
		rec.Drained = c.drained
	}
	settled := rec.settledSteers()
	rec.Steered = slices.Clone(c.steered)
	rec.SteerSeq, rec.TurnMark = c.steerSeq, c.turnMark
	rec.noteSettledSteers(settled)
	rec.SteerMarks = nil
	for i, s := range c.steered {
		rec.Steered[i].origin = nil
		if s.Mark != 0 {
			if rec.SteerMarks == nil {
				rec.SteerMarks = map[int]uint64{}
			}
			rec.SteerMarks[s.Seq] = s.Mark
		}
	}
}

func (c *conv) committedClaims() []string {
	out := slices.Clone(c.pendingSteerClaims)
	for _, q := range c.rec.Queued {
		out = append(out, q.InboxClaims...)
	}
	for _, s := range c.steered {
		out = append(out, s.InboxClaims...)
	}
	return out
}

func (c *conv) needsSteeredRecord() bool {
	return c.rec.HolderID != "" || len(c.rec.Steered) > 0 || c.rec.TurnMark != c.turnMark || c.rec.Lead && len(c.steered) > 0
}

func (c *conv) saveSteered() {
	if c.needsSteeredRecord() {
		c.update(c.applySteeredRecord)
	}
}

// descendsFrom reports whether a record with parent p is a descendant edge of
// the walk below.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
func descendsFrom(p *ParentRef, backend, profile string) bool {
	return p != nil && (p.Kind == ParentConversation || p.Kind == ParentLead && (backend == BackendPi || isAgentWorkerProfile(profile)))
}

// descendants are conversation id's open descendants through
// conversation parents, and through a lead's mailbox reply-id (its
// conversation id) for the Pi children it spawned, deepest first.
// Retained name check: legacy Pi history and wire tool names (TestRetiredPiListUsesCallerOwnership).
func (r *Runner) descendants(id string) []string {
	type liveEntry struct {
		id string
		c  *conv
	}
	r.mu.Lock()
	live := make([]liveEntry, 0, len(r.convs))
	for cid, c := range r.convs {
		live = append(live, liveEntry{id: cid, c: c})
	}
	byParent := map[string][]string{}
	for cid := range r.parked {
		rec := r.closed[cid]
		if descendsFrom(rec.Parent, rec.Backend, rec.Profile) {
			byParent[rec.Parent.ReplyID] = append(byParent[rec.Parent.ReplyID], cid)
		}
	}
	r.mu.Unlock()
	for _, e := range live {
		e.c.mu.Lock()
		p, backend, profile := e.c.rec.Parent, e.c.rec.Backend, e.c.rec.Profile
		e.c.mu.Unlock()
		if descendsFrom(p, backend, profile) {
			byParent[p.ReplyID] = append(byParent[p.ReplyID], e.id)
		}
	}
	var out []string
	seen := map[string]bool{id: true}
	var walk func(string)
	walk = func(parent string) {
		for _, cid := range byParent[parent] {
			if seen[cid] {
				continue
			}
			seen[cid] = true
			walk(cid)
			out = append(out, cid)
		}
	}
	walk(id)
	// A parked descendant is closed through its loop: rehydrate it.
	r.unparkIDs(out)
	return out
}

// waitChecked, set by tests alone, runs in a wait after its check found no
// turn to answer it and before it blocks.
var waitChecked func()

// wait is Wait. It waits for a settled turn covering the messages sent when
// Wait was called, independently of parent mail delivery.
func (r *Runner) wait(ctx context.Context, id string, timeout time.Duration, _ bool) (TurnResult, error) {
	if r.isParked(id) {
		r.unpark(id)
	}
	r.mu.Lock()
	c, open := r.convs[id]
	r.mu.Unlock()
	if open && c.silent != nil {
		return TurnResult{}, errClosed
	}
	rec, closed := r.loadClosedRecord(id)
	switch {
	case closed:
		return closedTurn(rec), nil
	case !open:
		return TurnResult{}, errUnknown
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	c.mu.Lock()
	target := c.sends
	c.mu.Unlock()
	// settled is the turn that answers the wait, if one settled, else the
	// channel the next settle closes and whether the conversation ended.
	// One mu hold reads them all, so no settle falls between the check
	// and the channel.
	settled := func() (res TurnResult, ok bool, next chan struct{}, ended bool) {
		c.mu.Lock()
		last := c.settled
		next, ended = c.settleC, c.closed
		ok = last.n > 0 && last.mark >= target
		c.mu.Unlock()
		if !ok {
			return TurnResult{}, false, next, ended
		}
		return last, true, nil, false
	}
	end := func(status string) (TurnResult, error) {
		if res, ok, _, _ := settled(); ok {
			return res, nil
		}
		return TurnResult{ID: id, Status: status}, nil
	}
	for {
		res, ok, ch, ended := settled()
		if ok {
			return res, nil
		}
		if ended {
			return end(TurnClosed)
		}
		if waitChecked != nil {
			waitChecked()
		}
		select {
		case <-ch:
		case <-c.done:
			if !c.isClosed() {
				return TurnResult{}, errDaemonDetached
			}
			return end(TurnClosed)
		case <-timer.C:
			return end(TurnRunning)
		case <-ctx.Done():
			return end(TurnRunning)
		}
	}
}

// closedTurn answers a wait on closed conversation rec: its last settled
// turn status when that stamp took every message sent it, else TurnClosed.
func closedTurn(rec Record) TurnResult {
	last := rec.LastTurn
	if last == nil || last.Mark < rec.Sends || last.Result.Status == "" {
		return TurnResult{ID: rec.ReplyID, Status: TurnClosed}
	}
	return TurnResult{ID: rec.ReplyID, Status: last.Result.Status}
}

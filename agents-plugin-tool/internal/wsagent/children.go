package wsagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// children.go manages the daemon-owned spawn tree under a lead.
//
//   - Token. A conversation started through Runner.Spawn with a recorded
//     parent and tier, whose profile allows a delegation tool, gets a capability
//     token in its attached ws-mcp's environment (EnvPiToken, beside the
//     daemon's loopback base URL in EnvPiEndpoint). The token is drawn at
//     every process start, persisted privately for held workers, and void
//     once the process ends or the conversation closes. Its key stays a parentless delegate key:
//     the token, not the key, authorizes the token route below, and only
//     for the holder's own children.
//   - Route. POST /agents/by-token/<op> (agent.spawn, agent.interrupt,
//     agent.list, agent.tiers, and legacy history reads) with the token as a bearer credential, from this
//     machine only. A spawn records the holder as the child's parent
//     (ParentConversation); its depth (the lead is 0) may not pass
//     MaxSpawnDepth, and its tier may not pass the holder's own.
//   - Reports. A child's reported turn waits in its record
//     (Record.PendingReports) until the runner hands it to the parent:
//     steered into the parent's running turn, else kept for its next turn
//     (Record.Reports), which starts at once when none runs. A parent
//     blocked in a wait on that child takes it as the wait's answer
//     instead.
//   - Holds. A conversation's done turn is not reported upstream (no
//     report, no wait answer) while a child of its own is open: from a
//     message it was sent until its report reaches the parent, or it
//     closes. A failed or interrupted turn is never held.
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
	EnvPiToken = "WS_MCP_PI_TOKEN"
	// EnvPiEndpoint is the daemon's loopback base URL ("http://127.0.0.1:
	// <port>"), where the token route is.
	EnvPiEndpoint = "WS_MCP_PI_ENDPOINT"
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
	if rec.Lead || rec.Parent == nil || rec.Tier == "" {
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
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", ""
	}
	token = hex.EncodeToString(raw)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.endpoint == "" {
		return "", ""
	}
	if old, ok := r.tokenOf[id]; ok {
		delete(r.tokens, old)
	}
	if r.tokens == nil {
		r.tokens, r.tokenOf = map[string]workerToken{}, map[string]string{}
	}
	r.tokens[token], r.tokenOf[id] = workerToken{id, allowedTools}, token
	return token, r.endpoint
}

// revokeToken voids conversation id's token: its process ended, or it
// closed.
func capabilityHash(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// restoreToken is called only after the holder's recorded association matches.
func (r *Runner) restoreToken(rec Record) {
	if rec.Capability == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tokens == nil {
		r.tokens, r.tokenOf = map[string]workerToken{}, map[string]string{}
	}
	r.tokens[rec.Capability] = workerToken{rec.ReplyID, rec.MCPEnv[EnvAllowedTools]}
	r.tokenOf[rec.ReplyID] = rec.Capability
}

func (r *Runner) revokeToken(id string) {
	r.mu.Lock()
	if old, ok := r.tokenOf[id]; ok {
		delete(r.tokens, old)
		delete(r.tokenOf, id)
	}
	// The hosted ws-mcp session token ends with the same process.
	r.voidMCPLocked(id)
	r.clearPendingMCPRecoveryByIDLocked(id)
	r.mu.Unlock()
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

// serveToken serves worker calls and legacy history reads scoped to the token holder.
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
			err := r.CloseIdleWorktreeChildren(body.Worktree, caller.record().WSKey)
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

// newReportID tells one pending report from another.
func newReportID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// deliverLater hands conversation id's pending reports to its parent off
// the caller's goroutine: the handover runs in the parent's loop, and no
// loop waits on another's.
func (r *Runner) deliverLater(id string) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		r.deliver(id)
	}()
}

// deliver hands open conversation id's pending reports
// (Record.PendingReports) to its open conversation parent, taking them
// from the child's record in the same step of the parent's loop, so the
// parent never reads the child with a report in neither place
// (holdsReport). That step runs inside a step of the child's own loop,
// which waits for it: the child's record is its loop's to copy unlocked,
// so the take must not overlap the loop's other work. Neither loop waits
// on another conversation's loop elsewhere, and a parent is never its
// child's descendant, so the nesting cannot cycle. A report whose parent
// is closed or unknown, or whose own conversation closed, stays where it
// is. A usage-limit failure's report goes to the nearest ancestor whose
// quota is not out instead, as its exhaustion report (quota_hop.go).
func (r *Runner) deliver(id string) {
	child := r.convKnown(id)
	if child == nil {
		return
	}
	ready := func(p PendingReport) bool { return r.collectionReportReady(id, p.ID) }
	// routeExhausted consumes metadata; retain its text across failed admission.
	texts := map[string]string{}
	childRetries, parentRetries := 0, 0
	for child != nil {
		select {
		case <-r.quit:
			return
		default:
		}
		rec := child.record()
		if len(rec.PendingReports) == 0 || rec.Parent == nil || rec.Parent.Kind != ParentConversation || !slices.ContainsFunc(rec.PendingReports, ready) {
			return
		}
		parent := r.convKnown(rec.Parent.ReplyID)
		if parent == nil {
			return
		}
		r.atParkBoundary("reportChild", child)
		r.atParkBoundary("reportParent", parent)
		// Read outside either loop; the last report carries this nudge.
		nudge := r.worktreeNudge(rec)
		parentRan := true
		childRan := child.do(func() {
			if child.closed || child.quitting {
				return
			}
			for id, text := range child.routeExhausted(parent) {
				texts[id] = text
			}
			child.prepareCollectionReports(texts)
			if !slices.ContainsFunc(child.rec.PendingReports, ready) {
				return
			}
			parentRan = parent.do(func() {
				if parent.closed || parent.quitting {
					return
				}
				taken := child.takePendingReports(ready)
				// Waiting mail goes ahead of the reports in the same wake.
				parent.takeReportsWithMail(child.reportTexts(taken, nudge, func(id string) string { return texts[id] }))
			})
		})
		if !childRan && child.isParkedOut() {
			child = r.retryUnpark(id, childRetries)
			childRetries++
			continue
		}
		if !parentRan && parent.isParkedOut() {
			if r.retryUnpark(rec.Parent.ReplyID, parentRetries) == nil {
				return
			}
			parentRetries++
			continue
		}
		return
	}
}

// deliverPending hands every open conversation's pending reports to its
// parent: after a daemon start loaded them all, since a child loaded
// before its parent found none to hand them to.
func (r *Runner) deliverPending() {
	type entry struct {
		id string
		c  *conv
	}
	r.mu.Lock()
	snap := make([]entry, 0, len(r.convs))
	for id, c := range r.convs {
		snap = append(snap, entry{id: id, c: c})
	}
	r.mu.Unlock()
	var ids []string
	for _, e := range snap {
		e.c.mu.Lock()
		pending := len(e.c.rec.PendingReports) > 0
		e.c.mu.Unlock()
		if pending {
			ids = append(ids, e.id)
		}
	}
	for _, id := range ids {
		r.deliverLater(id)
	}
}

// steeredReport is a report or user message steered into the running turn:
// seq is its steer command's place among the process's (steerSeq). Mark is
// the Send coverage of a user message, applied only once Pi takes it.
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
	// AmbientID links an unconfirmed steer to its pending compactionAmbient
	// delta (in-memory only).
	AmbientID string `json:"-"`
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
// same acknowledged, recoverable native steer path as child reports. The
// caller checked that its turn runs and replay has finished.
func (c *conv) steerWorker() {
	if c.rec.Parent == nil {
		return
	}
	ctl := controlsFor(c.proc)
	if ctl.reports == nil {
		return
	}
	// A worker's drain covers every send so far (Drained), so it cannot
	// leave a held notice behind: while notices wait (holdsNotices) or a
	// permission/question prompt is pending (holdsSteer), steered messages wait.
	if c.holdsNotices(ctl) || c.holdsSteer(ctl) || len(c.rec.Reports) > 0 || len(c.rec.Mail) > 0 {
		return
	}
	if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
		c.steerDurableInbox(p)
		return
	}
	// Only entries marked Steer (user-promoted steers, daemon system and exec
	// notices) are drained mid-turn; ordinary sends wait for the turn end.
	// Serialize the drain and its coverage against Send, as kick does for
	// prompts.
	c.mu.Lock()
	recs, _ := wsinbox.DrainSteer(c.inbox)
	c.consumeHeldRecordsLocked(recs)
	covered := c.sends
	c.mu.Unlock()
	c.inboxMutated(len(recs))
	c.cutoverInstructionLeft(recs)
	parts := recordParts(recs)
	if len(parts) == 0 {
		return
	}
	c.drained = covered
	var workerInstructionParts []string
	if !c.rec.Lead {
		for _, p := range parts {
			if !p.Exec && !p.SystemNotice {
				if t := strings.TrimSpace(p.Text); t != "" {
					workerInstructionParts = append(workerInstructionParts, t)
				}
			}
		}
	}
	workerInstruction := strings.Join(workerInstructionParts, "\n\n")
	c.update(func(rec *Record) {
		rec.Drained = covered
		recordWorkerInstruction(rec, workerInstruction)
	})
	c.takeSteerLive(partsText(parts), covered, liveEvents(parts))
	if steeredGenuine(recs) {
		c.noteGenuineSteer()
	}
}

// takeReport takes a child's report into the conversation: steered into
// the running turn when its harness takes a message mid-turn and tells
// which it took (reportSteerer), else kept for its next turn
// (Record.Reports), which starts now when none runs. It runs in the loop.
func (c *conv) takeReport(text string) {
	c.takeSteer(text, 0)
}

func (c *conv) takeSteer(text string, mark uint64) {
	c.takeSteerLive(text, mark, userEvents(text))
}

// takeSteerLive is takeSteer with the ring's account of text (liveEvents),
// for a steer whose parts are not all the user's own.
func (c *conv) takeSteerLive(text string, mark uint64, live []wslive.Event) {
	if c.r.durableProcess(c.rec.Backend) {
		if p, ok := c.proc.(durableSteerProcess); ok && c.turn && c.rec.DurableTurn != nil && !c.rec.Lead &&
			!c.wrapHold && c.compactPending == nil && !c.compacting && !c.compactCommand && !c.compactInternalTurn {
			queued := false
			c.admitInput(func() {
				queued = c.queueDurableSteer(p, durableSteer{Text: text, Mark: mark}, nil, live)
			})
			if queued {
				return
			}
		}
		// An ordinary report starts its turn, which carries any parked ones
		// with it (reportsParked).
		c.parkedReports = 0
		c.update(func(rec *Record) { rec.Reports = append(rec.Reports, splitReportTexts(text)...) })
		c.kick()
		c.changed(false)
		return
	}
	if st := controlsFor(c.proc).reports; st != nil && c.turn && !c.rec.Lead && !c.replaying && !c.wrapHold && c.compactPending == nil && !c.compacting && !c.compactCommand && !c.compactInternalTurn {
		// Persist before the backend write. A holder can accept the steer and
		// outlive this daemon before its acknowledgement reaches the runner.
		c.steerSeq++
		seq := c.steerSeq
		c.steered = append(c.steered, steeredReport{Text: text, Seq: seq, Mark: mark})
		c.saveSteered()
		var err error
		if refusedBy := c.admitInput(func() { err = st.Steer(text) }); refusedBy != "" {
			// Its checkout's release ended the binding after the caller's
			// snapshot: kept for a next turn, which kick refuses.
			err = checkoutReleasedRefusal(refusedBy)
		}
		if err == nil {
			c.applyLive(live)
			c.changed(false)
			return
		}
		c.steered = slices.DeleteFunc(c.steered, func(s steeredReport) bool { return s.Seq == seq })
		c.saveSteered()
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer a message: %v\n", c.rec.ReplyID, err)
	}
	c.parkedReports = 0
	c.update(func(rec *Record) { rec.Reports = append(rec.Reports, splitReportTexts(text)...) })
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
		if idx < 0 {
			for i, s := range c.steered {
				if s.Seq == c.steerAnswers {
					idx = i
					break
				}
			}
		}
		if idx >= 0 {
			s := c.steered[idx]
			fmt.Fprintf(c.r.opts.Log, "agent %s: the harness refused a steered message (%s); it goes as a turn\n", c.rec.ReplyID, ans.Refusal)
			c.steered = slices.Delete(c.steered, idx, idx+1)
			delete(c.steerLive, s.Seq)
			c.dropAmbientSteer(s.AmbientID)
			c.requeueSteerEntries([]steeredReport{s})
		}
	}
	if !c.turn && !c.replaying {
		c.unsteer(false)
		c.kick()
	}
}

// steerTaken drops a steered message the running turn took, advances that
// turn's Send coverage, acknowledges any staged inbox claims, and publishes
// its deferred live events once acceptance is confirmed. It runs in the loop.
func (c *conv) steerTaken(text string, quiet bool) {
	for i, s := range c.steered {
		if s.Text == text {
			c.submittedRemoteMail(s.Mail)
			c.turnMark = max(c.turnMark, s.Mark)
			c.steered = slices.Delete(c.steered, i, i+1)
			live := c.steerLive[s.Seq]
			delete(c.steerLive, s.Seq)
			c.saveSteered()
			if s.AmbientID != "" {
				c.compactionAmbientSteerAccepted(s.AmbientID)
			}
			if len(s.InboxClaims) > 0 {
				if err := wsinbox.AcknowledgeClaims(c.inbox, s.InboxClaims); err != nil {
					fmt.Fprintf(c.r.opts.Log, "agent %s: acknowledge steered claims: %v\n", c.rec.ReplyID, err)
				} else {
					c.inboxMutated(len(s.InboxClaims))
				}
			}
			// A confirmed lead steer deferred its user/wake bubble until
			// acceptance; because saveSteered above already removed s from
			// Record.Steered, publishing here runs once even when acceptance
			// arrives during replay (quiet == true) without duplicating on a
			// later replay.
			if len(live) == 0 {
				live = c.liveFromSteered(s)
			}
			if len(live) > 0 {
				c.applyLive(live)
			}
			if len(live) > 0 || len(s.InboxClaims) > 0 {
				c.changed(quiet)
			}
			return
		}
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
	if ctl.replacesTurn {
		if !recovered {
			return
		}
	} else {
		for _, s := range c.steered {
			if s.Seq > c.steerAnswers {
				return
			}
		}
	}
	if st := ctl.reports; st != nil {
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
	var reports []string
	for _, s := range entries {
		switch {
		case len(s.Queued) > 0:
			queued = append(queued, s.Queued...)
		case c.rec.Lead && s.Mail != "":
			mail = append(mail, s.Mail)
		default:
			reports = append(reports, splitReportTexts(s.requeued())...)
		}
	}
	if len(reports) > 0 {
		c.parkedReports = 0
	}
	c.update(func(rec *Record) {
		c.applySteeredRecord(rec)
		if len(queued) > 0 {
			rec.Queued = append(rec.Queued, queued...)
		}
		if len(mail) > 0 {
			rec.Mail = append(rec.Mail, mail...)
		}
		if len(reports) > 0 {
			rec.Reports = append(rec.Reports, reports...)
		}
	})
}

func (c *conv) applySteeredRecord(rec *Record) {
	rec.Steered = slices.Clone(c.steered)
	rec.SteerSeq, rec.TurnMark = c.steerSeq, c.turnMark
	rec.SteerMarks = nil
	for _, s := range c.steered {
		if s.Mark != 0 {
			if rec.SteerMarks == nil {
				rec.SteerMarks = map[int]uint64{}
			}
			rec.SteerMarks[s.Seq] = s.Mark
		}
	}
}

func (c *conv) committedClaims() []string {
	var out []string
	for _, q := range c.rec.Queued {
		out = append(out, q.InboxClaims...)
	}
	for _, s := range c.steered {
		out = append(out, s.InboxClaims...)
	}
	return out
}

func (c *conv) saveSteered() {
	if c.rec.HolderID == "" && len(c.rec.Steered) == 0 && c.rec.TurnMark == c.turnMark && !(c.rec.Lead && len(c.steered) > 0) {
		return
	}
	c.update(func(rec *Record) {
		c.applySteeredRecord(rec)
	})
}

// holdsReport reports whether a done turn of the conversation waits for
// running background tasks or its children: background work still running on
// a worker (a harness background task, or a hosted exec job it owns), an
// exec cutover instruction a worker's turn owes and no turn took yet
// (sendCutoverInstruction), an unread or queued exec completion notice not
// refused by wake admission, a child's report it holds and no turn took yet
// (steered and not taken, or kept for the next turn), or a child of its own
// that is open (openChildOf). It runs in the loop.
func (c *conv) holdsReport() bool {
	return c.shellHoldsReport() || c.otherWorkHoldsReport() || c.hasOpenReportChild()
}

func (c *conv) shellHoldsReport() bool {
	return !c.rec.Lead && (c.bgTasks > 0 || c.bgGraceTimer != nil || c.ownsLiveExec())
}

func (c *conv) otherWorkHoldsReport() bool {
	return (!c.rec.Lead && (c.cutoverNudge != "" || c.cutoverInstructing)) ||
		len(c.steered) > 0 || len(c.rec.Reports) > 0 || c.compactHoldsReport() ||
		c.pendingExecNoticeHoldsReport()
}

// pendingExecNoticeHoldsReport reports whether an unread or queued exec
// completion notice awaits a turn in memory without touching disk. Ordinary
// user/mail sends do not hold an already-completed turn's report. A refused
// wake leaves the conversation asleep, so it releases any held report instead
// of holding.
func (c *conv) pendingExecNoticeHoldsReport() bool {
	if c.rec.Lead {
		return false
	}
	c.mu.Lock()
	wakeRefused := c.wakeRefused
	heldExec := c.heldExec
	queuedExec := slices.ContainsFunc(c.rec.Queued, func(q QueuedInput) bool { return q.Exec })
	c.mu.Unlock()
	return !wakeRefused && (heldExec > 0 || queuedExec)
}

func (c *conv) hasOpenReportChild() bool {
	ref := ParentRef{Kind: ParentConversation, ReplyID: c.rec.ReplyID}
	c.r.mu.Lock()
	var kids []*conv
	if c.r.childrenIndex != nil {
		for id := range c.r.childrenIndex[ref] {
			if k := c.r.convs[id]; k != nil && k != c {
				kids = append(kids, k)
			}
		}
	} else {
		for _, k := range c.r.convs {
			if k != c {
				kids = append(kids, k)
			}
		}
	}
	c.r.mu.Unlock()
	for _, k := range kids {
		if k.openChildOf(ref) {
			return true
		}
	}
	return false
}

// refreshShellHold mirrors the hold reason for snapshot readers. The loop owns
// report bookkeeping, so it computes the reason before publishing it under mu.
func (c *conv) refreshShellHold() bool {
	if c.heldRes == nil {
		return false
	}
	shellOnly := c.shellHoldsReport() && !c.otherWorkHoldsReport() && !c.hasOpenReportChild()
	c.mu.Lock()
	changed := c.holdingShell != shellOnly
	c.holdingShell = shellOnly
	c.mu.Unlock()
	return changed
}

// openChildOf reports whether the conversation is an open child of parent:
// a message was sent it that no settled turn covered yet and the page did
// not cancel (voidCancelled), a turn of it runs or is held for its own
// children, or a report of it waits to be handed over. A closed child is not open. A settle clears TurnOpen and
// adds the pending report in one record update (publish), so no read
// falls between them.
func (c *conv) openChildOf(parent ParentRef) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.rec.Parent == nil || *c.rec.Parent != parent {
		return false
	}
	// Input a refused wake keeps (wakeRefused) is asleep: it holds no
	// report of the parent's.
	return c.rec.TurnOpen || len(c.rec.PendingReports) > 0 || c.holding || c.bgTasks > 0 ||
		!c.wakeRefused && (len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || c.sends > max(c.settled.mark, c.voided))
}

// releaseHeld reports the done turn held for the children (settleTurn)
// once nothing is left to wait for: a child closed with its report never
// sent. It runs in the loop.
func (c *conv) releaseHeld() {
	if c.heldRes == nil || c.turn || c.closed {
		return
	}
	if c.holdsReport() {
		if c.refreshShellHold() {
			c.watched()
		}
		return
	}
	res := *c.heldRes
	if !c.r.durableProcess(c.rec.Backend) {
		c.hold(nil)
	}
	c.publish(res, false)
}

// releaseLater releases conversation id's done turn held for its
// children (releaseHeld) off the caller's goroutine, which may be another
// conversation's loop: no loop waits on another's.
func (r *Runner) releaseLater(id string) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		if c := r.resident(id); c != nil {
			c.do(c.releaseHeld)
		}
	}()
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

// wait is Wait. asParent marks the wait as the conversation parent's own
// (the token route's): a turn that settles while it waits is handed to no
// other path (publish), and a settled turn it answers with takes that
// turn's pending report, so the wait's answer is the report's delivery.
// A turn whose report the runner already handed to the parent answers
// such a wait with its status alone, marked Delivered.
func (r *Runner) wait(ctx context.Context, id string, timeout time.Duration, asParent bool) (TurnResult, error) {
	if r.isParked(id) {
		r.unpark(id)
	}
	r.mu.Lock()
	c, open := r.convs[id]
	r.mu.Unlock()
	rec, closed := r.loadClosedRecord(id)
	switch {
	case closed:
		return closedTurn(rec, asParent), nil
	case !open:
		return TurnResult{}, errUnknown
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	c.mu.Lock()
	target := c.sends
	if asParent {
		if c.parentWaits == nil {
			c.parentWaits = map[uint64]int{}
		}
		c.parentWaits[target]++
	}
	c.mu.Unlock()
	// settled is the turn that answers the wait, if one settled, else the
	// channel the next settle closes and whether the conversation ended.
	// One mu hold reads them all, so no settle falls between the check
	// and the channel. The wait's registration leaves in the same hold,
	// when a turn answers it or the wait is leaving, so a settle that
	// counted the wait is always the answer.
	settled := func(leaving bool) (res TurnResult, ok bool, next chan struct{}, ended bool) {
		c.mu.Lock()
		last, report := c.settled, c.settledReport
		next, ended = c.settleC, c.closed
		ok = last.n > 0 && last.mark >= target
		if asParent && (ok || leaving) {
			c.unwait(target)
		}
		c.mu.Unlock()
		if !ok {
			return TurnResult{}, false, next, ended
		}
		if asParent && report != "" {
			// The turn's report is this wait's to deliver only while it
			// still waits in the record: one the runner took meanwhile
			// already reached the parent, so the answer says so instead
			// of repeating it.
			// The take runs in the child's loop, whose record copies it
			// must not overlap (deliver); a loop that ended copies none.
			handed := false
			take := func() {
				c.update(func(rec *Record) {
					n := len(rec.PendingReports)
					rec.PendingReports = slices.DeleteFunc(rec.PendingReports, func(p PendingReport) bool { return p.ID == report })
					handed = len(rec.PendingReports) == n
				})
				if !handed {
					c.forgetCollectionReport(report)
					last.collectionMember.noReport()
				}
			}
			if !c.do(take) {
				take()
			}
			if handed {
				last.Message, last.Error, last.Delivered = "", "", true
			}
		}
		return last, true, nil, false
	}
	end := func(status string) (TurnResult, error) {
		if res, ok, _, _ := settled(true); ok {
			return res, nil
		}
		return TurnResult{ID: id, Status: status}, nil
	}
	for {
		res, ok, ch, ended := settled(false)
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

// closedTurn answers a wait on closed conversation rec: its last reported
// turn when that turn took every message sent it, since a child may be
// closed (a dashboard close) before its parent asks, else
// TurnClosed. As for an open child, a conversation parent's wait gets the
// turn marked Delivered when the runner handed its report over, and in
// full when a wait of its own took it; a report still pending stays there
// for a reopened child to deliver.
func closedTurn(rec Record, asParent bool) TurnResult {
	last := rec.LastTurn
	if last == nil || last.Mark < rec.Sends {
		return TurnResult{ID: rec.ReplyID, Status: TurnClosed}
	}
	res := last.Result
	if asParent && last.ID != "" {
		if slices.ContainsFunc(rec.PendingReports, func(p PendingReport) bool { return p.ID == last.ID }) {
			return TurnResult{ID: rec.ReplyID, Status: TurnClosed}
		}
		res.Message, res.Error, res.Delivered = "", "", true
	}
	return res
}

// unwait ends a conversation parent's wait for target. Under mu, once per
// wait: in the settled check that answers it, or in the one it leaves
// through.
func (c *conv) unwait(target uint64) {
	if c.parentWaits[target]--; c.parentWaits[target] <= 0 {
		delete(c.parentWaits, target)
	}
}

// parentWaitTakes reports whether a conversation parent's wait answers with
// a turn covering mark sends. Under mu.
func (c *conv) parentWaitTakes(mark uint64) bool {
	for target, n := range c.parentWaits {
		if n > 0 && target <= mark {
			return true
		}
	}
	return false
}

// ReportText is a settled turn's report as its parent reads it (a lead's
// completion mail, a Pi worker's steered message or turn): a head naming
// the child and how its turn ended, then its final assistant message, then
// any unreleased-worktree block (TurnReport.WorktreeNudge).
func ReportText(rep TurnReport) string {
	return reportBody(rep) + rep.WorktreeNudge
}

func reportBody(rep TurnReport) string {
	if rep.Text != "" {
		return rep.Text
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[subagent %s", AgentAddress(rep.Result.ID))
	if label := rep.Child.Label; label != "" {
		fmt.Fprintf(&b, " %q", label)
	}
	fmt.Fprintf(&b, "] turn %s", rep.Result.Status)
	if rep.Result.Error != "" {
		fmt.Fprintf(&b, ": %s", strings.Join(strings.Fields(rep.Result.Error), " "))
	}
	b.WriteString("\n")
	if rep.Result.Message != "" {
		b.WriteString("\n" + rep.Result.Message + "\n")
	} else if rep.Result.Status == TurnDone {
		b.WriteString("\n(no final message)\n")
	}
	return b.String()
}

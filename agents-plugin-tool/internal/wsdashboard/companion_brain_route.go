package wsdashboard

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
)

// companionBrainRoute lazily attaches or launches the Mobile Full Lead
// (Brain, companion-work) session embedded inside the Companion Messenger
// compact iframe (/s/<brainRid>?frame=1&compact=1).
const (
	companionBrainRoute                = "/api/companion/brain"
	companionBrainEvent                = "companion-brain-state"
	companionBrainPhaseKind            = "brain_phase"
	companionBrainPhaseWorking         = "working"
	companionBrainPhaseWaitingSubagent = "waiting_subagent"
	companionBrainPhaseBgJob           = "bg_job"
	companionBrainPhaseIdle            = "idle"
	companionBrainStateRingCap         = 24
)

// CompanionBrainInfo is the JSON payload returned by GET /api/companion/brain.
type CompanionBrainInfo struct {
	Epoch            string `json:"epoch,omitempty"`
	ReplyID          string `json:"replyId"`
	WSKey            string `json:"wsKey,omitempty"`
	Harness          string `json:"harness,omitempty"`
	Model            string `json:"model,omitempty"`
	Tier             string `json:"tier,omitempty"`
	PersonaName      string `json:"personaName,omitempty"`
	Ready            bool   `json:"ready"`
	SeededFromLegacy bool   `json:"seededFromLegacy,omitempty"`
	Error            string `json:"error,omitempty"`
	// Unread is the daemon's in-RAM count of unread normal Brain replies
	// (additive T0; companion_brain_unread.go).
	Unread int `json:"unread,omitempty"`
	// OwnWorking, Phase, RunningSubagents, and RunningExecJobs expose the
	// Brain lead's live RAM activity snapshot (additive T0).
	OwnWorking       bool   `json:"ownWorking"`
	Phase            string `json:"phase"`
	RunningSubagents int    `json:"runningSubagents"`
	RunningExecJobs  int    `json:"runningExecJobs"`
	// ActivitySeq is the hub stream cursor for this published activity pair.
	ActivitySeq *int64 `json:"activity_seq,omitempty"`
}

// CompanionBrainStateEvent is the additive T0 rail SSE payload published under
// event: companion-brain-state whenever Brain transitions state or hands off
// to a new replyId (e.g. brain_phase, user_message, brain_work_start,
// subagent_event, brain_reply, brain_idle, handoff).
type CompanionBrainStateEvent struct {
	Epoch            string                `json:"epoch,omitempty"`
	Kind             string                `json:"kind"`
	ReplyID          string                `json:"replyId"`
	Seq              int64                 `json:"seq"`
	Mood             *CompanionMoodPayload `json:"mood,omitempty"`
	OwnWorking       bool                  `json:"ownWorking"`
	Phase            string                `json:"phase"`
	RunningSubagents int                   `json:"runningSubagents"`
	RunningExecJobs  int                   `json:"runningExecJobs"`
	// Key identifies the subagent id or mail ring entry of a keyed kind
	// (brain_subagent_*, brain_mail_*); it matches the viewed-session relay's
	// token key so the client can dedupe the two sources.
	Key string `json:"key,omitempty"`
}

type companionBrainActivity struct {
	replyID          string
	ownWorking       bool
	phase            string
	runningSubagents int
	runningExecJobs  int
}

func deriveBrainPhase(ownWorking bool, runningSubagents, runningExecJobs int) string {
	switch {
	case ownWorking:
		return companionBrainPhaseWorking
	case runningSubagents > 0:
		return companionBrainPhaseWaitingSubagent
	case runningExecJobs > 0:
		return companionBrainPhaseBgJob
	default:
		return companionBrainPhaseIdle
	}
}

func normalizeBrainActivity(act companionBrainActivity) companionBrainActivity {
	act.replyID = strings.TrimSpace(act.replyID)
	act.runningSubagents = max(0, act.runningSubagents)
	act.runningExecJobs = max(0, act.runningExecJobs)
	if act.replyID == "" {
		act.ownWorking = false
		act.runningSubagents = 0
		act.runningExecJobs = 0
	}
	act.phase = deriveBrainPhase(act.ownWorking, act.runningSubagents, act.runningExecJobs)
	return act
}

type companionBrainStateRecord struct {
	seq     int64
	payload []byte
}

// companionBrainStateHub broadcasts companion-brain-state events to open rail
// streams using a small ring so back-to-back transitions (e.g. handoff or
// user_message -> brain_work_start) are never coalesced away before flush,
// alongside the latest-value Brain activity snapshot for initial hydration and
// level-independent phase transitions.
type companionBrainStateHub struct {
	mu       sync.Mutex
	seq      int64
	ring     []companionBrainStateRecord
	wake     chan struct{}
	activity companionBrainActivity
	actSeq   int64
	actBytes []byte
}

func (h *companionBrainStateHub) current() (int64, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.seq, h.wake
}

func (h *companionBrainStateHub) since(after int64) (int64, [][]byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	var out [][]byte
	for _, rec := range h.ring {
		if rec.seq > after {
			out = append(out, rec.payload)
		}
	}
	return h.seq, out, h.wake
}

// initial builds the immediate connect snapshot for a rail SSE stream and
// returns the seq watermark from which subsequent drainSince calls continue.
func (h *companionBrainStateHub) initial(epoch string, mood *CompanionMoodPayload) (int64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	act := normalizeBrainActivity(h.activity)
	ev := CompanionBrainStateEvent{
		Epoch:            epoch,
		Kind:             companionBrainPhaseKind,
		ReplyID:          act.replyID,
		Seq:              h.seq,
		Mood:             mood,
		OwnWorking:       act.ownWorking,
		Phase:            act.phase,
		RunningSubagents: act.runningSubagents,
		RunningExecJobs:  act.runningExecJobs,
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return h.seq, nil, h.wake
	}
	return h.seq, payload, h.wake
}

// drainSince returns queued ring events and any newer activity snapshot after
// the caller's seq cursor, ordered strictly by ascending seq so client seq
// filters never drop out-of-order events.
func (h *companionBrainStateHub) drainSince(after int64) (int64, [][]byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	var out [][]byte
	actPending := h.actSeq > after && len(h.actBytes) > 0
	for _, rec := range h.ring {
		if rec.seq <= after {
			continue
		}
		if actPending && rec.seq > h.actSeq {
			out = append(out, h.actBytes)
			actPending = false
		}
		out = append(out, rec.payload)
	}
	if actPending {
		out = append(out, h.actBytes)
	}
	return h.seq, out, h.wake
}

func (h *companionBrainStateHub) appendRecordLocked(ev CompanionBrainStateEvent) int64 {
	h.seq++
	ev.Seq = h.seq
	payload, err := json.Marshal(ev)
	if err != nil {
		h.seq--
		return 0
	}
	h.ring = append(h.ring, companionBrainStateRecord{seq: ev.Seq, payload: payload})
	if len(h.ring) > companionBrainStateRingCap {
		h.ring = h.ring[len(h.ring)-companionBrainStateRingCap:]
	}
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
	return ev.Seq
}

func (h *companionBrainStateHub) publish(epoch, kind, replyID, key string, mood *CompanionMoodPayload) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	act := normalizeBrainActivity(h.activity)
	return h.appendRecordLocked(CompanionBrainStateEvent{
		Epoch:            epoch,
		Kind:             kind,
		ReplyID:          replyID,
		Mood:             mood,
		OwnWorking:       act.ownWorking,
		Phase:            act.phase,
		RunningSubagents: act.runningSubagents,
		RunningExecJobs:  act.runningExecJobs,
		Key:              key,
	})
}

func (h *companionBrainStateHub) publishHandoff(epoch, replyID string, next companionBrainActivity, mood *CompanionMoodPayload) int64 {
	next.replyID = replyID
	next = normalizeBrainActivity(next)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.activity = next
	h.actSeq = 0
	h.actBytes = nil
	return h.appendRecordLocked(CompanionBrainStateEvent{
		Epoch:            epoch,
		Kind:             "handoff",
		ReplyID:          next.replyID,
		Mood:             mood,
		OwnWorking:       next.ownWorking,
		Phase:            next.phase,
		RunningSubagents: next.runningSubagents,
		RunningExecJobs:  next.runningExecJobs,
	})
}

func (h *companionBrainStateHub) setActivity(epoch string, next companionBrainActivity, mood *CompanionMoodPayload) bool {
	next = normalizeBrainActivity(next)
	h.mu.Lock()
	defer h.mu.Unlock()
	cur := normalizeBrainActivity(h.activity)
	if next == cur {
		h.activity = next
		return false
	}
	h.seq++
	seq := h.seq
	ev := CompanionBrainStateEvent{
		Epoch:            epoch,
		Kind:             companionBrainPhaseKind,
		ReplyID:          next.replyID,
		Seq:              seq,
		Mood:             mood,
		OwnWorking:       next.ownWorking,
		Phase:            next.phase,
		RunningSubagents: next.runningSubagents,
		RunningExecJobs:  next.runningExecJobs,
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		h.seq--
		return false
	}
	h.activity = next
	h.actSeq = seq
	h.actBytes = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
	return true
}

var companionBrainUnavailable = configError{404, "upgrade_required", "This daemon has no companion brain endpoint."}

// SetCompanionBrain installs the callback backing GET /api/companion/brain;
// nil removes it.
func (d *Daemon) SetCompanionBrain(fn func() (CompanionBrainInfo, error)) {
	if fn == nil {
		d.companionBrain.Store(nil)
		return
	}
	d.companionBrain.Store(&fn)
}

// SetCompanionBrainReplyID records the active Companion Brain (companion-work)
// replyID atomically (zero lock contention on read) so the Puppeteer director
// observes it directly regardless of tab focus. When rid changes to a new
// ID, including an empty identity after close, it publishes a "companion-brain-state" { kind: "handoff" }
// rail SSE event so open Messenger popups reload onto the new Brain session.
func (d *Daemon) SetCompanionBrainReplyID(rid string) {
	if d == nil {
		return
	}
	rid = strings.TrimSpace(rid)
	var nextPtr *string
	var initialAct companionBrainActivity
	if rid != "" {
		nextPtr = &rid
		initialAct = d.computeBrainActivity(rid, nil)
	}
	d.companionBrainReplyMu.Lock()
	prevPtr := d.companionBrainReplyID.Swap(nextPtr)
	prev := ""
	if prevPtr != nil {
		prev = *prevPtr
	}
	if rid != prev {
		d.companionBrainReplyGen++
		if fn := d.companionBrainReplyAfterStore; fn != nil {
			fn(rid)
		}
		d.director.resetBrainFor(rid)
		d.companionBrainUnread.reset(d.companionEpoch(), rid)
		d.notifyRemoteDirectory()
		// Empty identity is significant to remote controls during explicit Reset.
		d.companionBrainStates.publishHandoff(d.companionEpoch(), rid, initialAct, d.companionMoodPayload())
	}
	d.companionBrainReplyMu.Unlock()
}

// ClearCompanionBrainReplyIDIf clears only the closed Brain, leaving a newer
// session registered by a concurrent launch untouched.
func (d *Daemon) ClearCompanionBrainReplyIDIf(expected string) bool {
	if d == nil {
		return false
	}
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return false
	}
	d.companionBrainReplyMu.Lock()
	defer d.companionBrainReplyMu.Unlock()
	cur := d.companionBrainReplyID.Load()
	if cur == nil || *cur != expected {
		return false
	}
	d.companionBrainReplyID.Store(nil)
	d.companionBrainReplyGen++
	if fn := d.companionBrainReplyAfterStore; fn != nil {
		fn("")
	}
	d.director.resetBrainFor("")
	d.companionBrainUnread.reset(d.companionEpoch(), "")
	d.notifyRemoteDirectory()
	d.companionBrainStates.publishHandoff(d.companionEpoch(), "", companionBrainActivity{}, d.companionMoodPayload())
	return true
}

func brainOwnWorking(snap *wslive.Snapshot) bool {
	if snap == nil || snap.Lead.Phase == wslive.PhasePermission {
		return false
	}
	return snap.Lead.TurnStartedAt > 0 || leadWorking(snap.Lead.Phase)
}

func (d *Daemon) brainExecJobCount(replyID string) int {
	if d == nil || replyID == "" {
		return 0
	}
	if d.hostedExecJobs != nil {
		return max(0, d.hostedExecJobs()[replyID])
	}
	if svc := d.execHUD.Load(); svc != nil && *svc != nil {
		count := 0
		for _, j := range (*svc).Jobs(replyID) {
			if j.State == execjob.HostedRunning {
				count++
			}
		}
		return count
	}
	return 0
}

func (d *Daemon) computeBrainActivity(replyID string, snap *wslive.Snapshot) companionBrainActivity {
	replyID = strings.TrimSpace(replyID)
	if d == nil || replyID == "" {
		return normalizeBrainActivity(companionBrainActivity{})
	}
	if d.index != nil {
		if s, ok := d.index.Session(replyID); ok && (s.EndedAt != "" || s.HostStopped) {
			return normalizeBrainActivity(companionBrainActivity{replyID: replyID})
		}
	}
	if snap == nil && d.snapshots != nil {
		snap = d.snapshots.lastKnown(d.dir, replyID)
	}
	var ownWorking bool
	var runningSubagents int
	execCount := d.brainExecJobCount(replyID)
	if snap != nil {
		ownWorking = brainOwnWorking(snap)
		for _, a := range snap.Agents {
			if activeChild(a) {
				runningSubagents++
			}
		}
		bg, mon := taskBadgeCounts(snap)
		execCount += bg + mon
	}
	return normalizeBrainActivity(companionBrainActivity{
		replyID:          replyID,
		ownWorking:       ownWorking,
		runningSubagents: runningSubagents,
		runningExecJobs:  execCount,
	})
}

func (d *Daemon) companionBrainIdentity() (string, uint64, uint64) {
	if d == nil {
		return "", 0, 0
	}
	d.companionBrainReplyMu.Lock()
	defer d.companionBrainReplyMu.Unlock()
	d.companionBrainActivityTicket++
	return d.CompanionBrainReplyID(), d.companionBrainReplyGen, d.companionBrainActivityTicket
}

func (d *Daemon) publishBrainActivityIfCurrent(replyID string, gen, ticket uint64, act companionBrainActivity) {
	if d == nil || replyID == "" {
		return
	}
	d.companionBrainReplyMu.Lock()
	defer d.companionBrainReplyMu.Unlock()
	if d.companionBrainReplyGen != gen || d.CompanionBrainReplyID() != replyID || ticket < d.companionBrainActivityPublished {
		return
	}
	d.companionBrainActivityPublished = ticket
	d.companionBrainStates.setActivity(d.companionEpoch(), act, d.companionMoodPayload())
}

func (d *Daemon) observeBrainActivitySnapshot(replyID string, snap *wslive.Snapshot) {
	if d == nil || replyID == "" {
		return
	}
	brainID, gen, ticket := d.companionBrainIdentity()
	if brainID == "" || replyID != brainID {
		return
	}
	act := d.computeBrainActivity(brainID, snap)
	d.publishBrainActivityIfCurrent(brainID, gen, ticket, act)
}

func (d *Daemon) refreshBrainActivity() {
	if d == nil {
		return
	}
	brainID, gen, ticket := d.companionBrainIdentity()
	if brainID == "" {
		return
	}
	act := d.computeBrainActivity(brainID, nil)
	d.publishBrainActivityIfCurrent(brainID, gen, ticket, act)
}

// CompanionBrainReplyID returns the currently registered Companion Brain
// replyID, or "" when none is active.
func (d *Daemon) CompanionBrainReplyID() string {
	if d == nil {
		return ""
	}
	if p := d.companionBrainReplyID.Load(); p != nil {
		return *p
	}
	return ""
}

// PublishCompanionBrainState broadcasts an additive T0 "companion-brain-state"
// event on every open shell rail SSE stream and returns its monotonic seq.
func (d *Daemon) PublishCompanionBrainState(kind, replyID string) int64 {
	return d.PublishCompanionBrainStateKeyed(kind, replyID, "")
}

// PublishCompanionBrainStateKeyed is PublishCompanionBrainState with an
// additive key (subagent id or mail ring entry name) for the keyed kinds.
func (d *Daemon) PublishCompanionBrainStateKeyed(kind, replyID, key string) int64 {
	if d == nil {
		return 0
	}
	kind = strings.TrimSpace(kind)
	replyID = strings.TrimSpace(replyID)
	if kind == "" || replyID == "" {
		return 0
	}
	return d.companionBrainStates.publish(d.companionEpoch(), kind, replyID, strings.TrimSpace(key), d.companionMoodPayload())
}

func (d *Daemon) registerCompanionBrainRoute(mux *http.ServeMux) {
	mux.HandleFunc(companionBrainRoute, d.handleCompanionBrain)
	mux.HandleFunc(companionBrainReadRoute, d.handleCompanionBrainRead)
}

// companionBrainViewer decides who may open the Brain handshake. A browser on
// this machine passes as before (localBrowseViewer; local is true). In LAN mode
// a remote browser also passes when it proves the LAN access token itself
// (the query token or the cookie), without a cross-site fetch or foreign
// Origin; the access guard has already demanded the same token, so this is
// defense in depth for a handler reached without it. A loopback request that
// fails localBrowseViewer stays refused, and an unauthenticated LAN request
// never passes.
func (d *Daemon) companionBrainViewer(r *http.Request) (local, ok bool) {
	if localBrowseViewer(r) {
		return true, true
	}
	if localViewer(r) || !d.lan || crossSiteFetch(r) {
		return false, false
	}
	if r.Header.Get("Origin") != "" && !sameOrigin(r) {
		return false, false
	}
	return false, d.lanTokenProven(r)
}

// lanTokenProven reports whether r carries the LAN access token itself (the
// query token or the cookie). It checks no peer, mode or origin: callers do.
func (d *Daemon) lanTokenProven(r *http.Request) bool {
	token, err := d.lanToken()
	if err != nil {
		return false
	}
	if tokenMatches(r.URL.Query().Get(lanTokenParam), token) {
		return true
	}
	c, err := r.Cookie(lanTokenCookie)
	return err == nil && tokenMatches(c.Value, token)
}

func (d *Daemon) handleCompanionBrain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	local, ok := d.companionBrainViewer(r)
	if !ok {
		writeConfigError(w, configForbidden)
		return
	}
	fn := d.companionBrain.Load()
	if fn == nil || *fn == nil {
		writeConfigError(w, companionBrainUnavailable)
		return
	}
	info, err := (*fn)()
	if info.Epoch == "" {
		info.Epoch = d.companionEpoch()
	}
	act := normalizeBrainActivity(companionBrainActivity{})
	if err == nil {
		brainID, gen, ticket := d.companionBrainIdentity()
		act = d.computeBrainActivity(info.ReplyID, nil)
		if brainID == info.ReplyID {
			d.publishBrainActivityIfCurrent(brainID, gen, ticket, act)
		}
		if brainID != "" || gen != 0 {
			// Read the published activity and its stream cursor together. A newer
			// observation or handoff may have superseded this computation.
			h := &d.companionBrainStates
			h.mu.Lock()
			act = normalizeBrainActivity(h.activity)
			seq := h.seq
			info.ActivitySeq = &seq
			h.mu.Unlock()
			if info.ReplyID != act.replyID {
				// A handoff superseded the callback's session metadata too.
				info = CompanionBrainInfo{Epoch: info.Epoch, ReplyID: act.replyID, Ready: act.replyID != "", ActivitySeq: &seq}
			}
		} else if info.ReplyID == "" {
			seq, _ := d.companionBrainStates.current()
			info.ActivitySeq = &seq
		}
		info.Unread = d.companionBrainUnread.count(info.ReplyID)
	}
	info.OwnWorking = act.ownWorking
	info.Phase = act.phase
	info.RunningSubagents = act.runningSubagents
	info.RunningExecJobs = act.runningExecJobs
	if !local {
		// The messenger never reads the ws session key; a remote viewer does
		// not receive the credential of the hosted lead.
		info.WSKey = ""
	}
	if err != nil {
		info.Ready = false
		if info.Error == "" {
			info.Error = err.Error()
		}
		writeJSON(w, http.StatusServiceUnavailable, info)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

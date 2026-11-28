package wsdashboard

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// --- Daemon bridge methods (also satisfy internal/mcp CompanionHost) ---------

// CompanionPosture reports the current posture ("laptop" or "phone") for owner.
func (d *Daemon) CompanionPosture(owner string) string {
	return d.companionPhone.PostureFor(owner)
}

// CompanionUnreadPhoneCount reports the number of unread user phone messages.
func (d *Daemon) CompanionUnreadPhoneCount() int {
	return d.companionPhone.UnreadAgentCount()
}

// CompanionSpeak publishes a quip/speech bubble command to the companion stage.
func (d *Daemon) CompanionSpeak(sessionID, text string, ttlMS int) bool {
	if sessionID == "" {
		sessionID = companionPhoneBroadcastSession
	}
	if ttlMS <= 0 {
		ttlMS = companionDefaultTTL
	}
	return d.PublishCompanionCommand(CompanionCommand{
		SessionID: sessionID,
		Quip:      text,
		TTLms:     ttlMS,
	})
}

// CompanionFace publishes an expression command to the companion stage.
func (d *Daemon) CompanionFace(sessionID, expression string, ttlMS int) bool {
	if sessionID == "" {
		sessionID = companionPhoneBroadcastSession
	}
	if ttlMS <= 0 {
		ttlMS = companionDefaultTTL
	}
	return d.PublishCompanionCommand(CompanionCommand{
		SessionID:  sessionID,
		Expression: strings.TrimSpace(expression),
		TTLms:      ttlMS,
	})
}

// CompanionMotion publishes a gesture/prop command to the companion stage.
func (d *Daemon) CompanionMotion(sessionID, gesture, prop string, ttlMS int) bool {
	if sessionID == "" {
		sessionID = companionPhoneBroadcastSession
	}
	if ttlMS <= 0 {
		ttlMS = companionDefaultTTL
	}
	gesture = d.alignCompanionPhoneGesture("", gesture)
	return d.PublishCompanionCommand(CompanionCommand{
		SessionID: sessionID,
		Gesture:   strings.TrimSpace(gesture),
		Prop:      strings.TrimSpace(prop),
		TTLms:     ttlMS,
	})
}

// CompanionPhonePickup picks up the desk smartphone, locks the Embodiment Lease,
// drains unread messages, and broadcasts both companion-phone and companion-command.
func (d *Daemon) CompanionPhonePickup(owner string) (CompanionPhoneReadResult, error) {
	res, _, err := d.companionPhone.PhonePickup(owner)
	if err != nil {
		return CompanionPhoneReadResult{}, err
	}
	d.PublishCompanionCommand(CompanionCommand{
		SessionID: companionPhoneBroadcastSession,
		Gesture:   "phone_pickup",
		Prop:      "smartphone",
		TTLms:     CompanionCommandMaxTTL,
	})
	return res, nil
}

// CompanionPhoneRead reads newly arrived unread messages while holding the phone.
func (d *Daemon) CompanionPhoneRead(owner string) (CompanionPhoneReadResult, error) {
	res, _, err := d.companionPhone.PhoneRead(owner)
	if err != nil {
		return CompanionPhoneReadResult{}, err
	}
	return res, nil
}

// CompanionPhoneSend posts a companion reply into the messenger thread and
// triggers an optional facial expression reaction on the VRM stage.
func (d *Daemon) CompanionPhoneSend(owner, text, tone string) (CompanionPhoneMessage, error) {
	msg, _, err := d.companionPhone.PhoneSend(owner, text, tone, nil)
	if err != nil {
		return CompanionPhoneMessage{}, err
	}
	expr := companionPhoneToneToExpression(tone)
	cmd := CompanionCommand{
		SessionID:  companionPhoneBroadcastSession,
		Gesture:    "phone_typing",
		Expression: expr,
		Prop:       "smartphone",
		TTLms:      companionDefaultTTL,
	}
	d.PublishCompanionCommand(cmd)
	return msg, nil
}

// CompanionPhonePutdown puts the smartphone back on the desk ("normal" or
// "facedown_merong") and transitions to "ambient" (free lease) or "work" (keep lease).
func (d *Daemon) CompanionPhonePutdown(owner, style, next string) (CompanionPhoneSnapshot, error) {
	snap, changed, err := d.companionPhone.PhonePutdown(owner, style, next)
	if err != nil {
		return CompanionPhoneSnapshot{}, err
	}
	// The putdown gesture goes out even when the store had nothing to clear:
	// a stage whose pose drifted from the lease (a lost snapshot or command)
	// re-converges, and the stage treats a putdown on a resting phone as a
	// no-op.
	gesture := "phone_putdown"
	expr := "idle"
	if style == CompanionPutdownFacedownMerong {
		gesture = "phone_merong_facedown"
		expr = "merong"
	}
	d.PublishCompanionCommand(CompanionCommand{
		SessionID:  companionPhoneBroadcastSession,
		Gesture:    gesture,
		Expression: expr,
		Prop:       "smartphone",
		TTLms:      4500,
	})
	if changed && snap.UnreadAgent > 0 && !snap.Unavailable && snap.Posture == CompanionPostureLaptop && snap.LeaseOwner == "" {
		d.notifyCompanionWake("release-unread")
	}
	return snap, nil
}

// CompanionReleaseOnTurnEnd releases any held Embodiment Lease at turn end,
// except that while the Messenger is open a phone held by owner stays in
// hand (deadline renewed) so the conversation does not bounce the phone to
// the desk after every reply. Close, crash, failed-turn, and zero-progress
// paths use CompanionForceRelease, which always releases.
func (d *Daemon) CompanionReleaseOnTurnEnd(owner string) bool {
	if d.companionPhone.RetainHoldOnTurnEnd(owner) {
		d.CompanionResetBurst(owner)
		return false
	}
	return d.CompanionForceRelease(owner)
}

// CompanionExpireIfPastDeadline runs the sliding-deadline check, first
// expiring stale Messenger presence (a tab that vanished without a close
// beacon), and broadcasts phone_putdown when the expired lease held the
// phone so the stage never keeps a phone the server already put down.
// Returns (leaseExpired, delegationExpired, hasUnread).
func (d *Daemon) CompanionExpireIfPastDeadline(now time.Time, hasLiveTier2Children bool) (bool, bool, bool) {
	d.pruneCompanionMessengerPresence(now)
	_, leaseExpired, delegationExpired, wasPhone, hasUnread := d.companionPhone.expireIfPastDeadline(now, hasLiveTier2Children)
	if leaseExpired && wasPhone {
		d.PublishCompanionCommand(CompanionCommand{
			SessionID: companionPhoneBroadcastSession,
			Gesture:   "phone_putdown",
			Prop:      "smartphone",
			TTLms:     3000,
		})
	}
	return leaseExpired, delegationExpired, hasUnread
}

// alignCompanionPhoneGesture reconciles a phone gesture an agent asked for
// (ws/companion.act or ws/companion.motion) with the Embodiment Lease, so the
// stage pose and the server lease cannot disagree: pickup/typing take the
// phone into owner's hand (or are dropped when another live session holds
// it), and putdown/merong release it. Non-phone gestures pass through.
//
// An ownerless caller (ws/companion.motion) cannot move the lease, so its
// phone gesture passes only when it agrees with the current posture.
func (d *Daemon) alignCompanionPhoneGesture(owner, gesture string) string {
	g := strings.ToLower(strings.TrimSpace(gesture))
	owner = strings.TrimSpace(owner)
	if owner == "" {
		held := d.companionPhone.PostureFor("") == CompanionPosturePhone
		switch g {
		case "phone_pickup", "phone_typing":
			if !held {
				return ""
			}
		case "phone_putdown", "phone_merong_facedown":
			if held {
				return ""
			}
		}
		return gesture
	}
	switch g {
	case "phone_pickup", "phone_typing":
		if !d.companionPhone.HoldForAct(owner) {
			return ""
		}
	case "phone_putdown", "phone_merong_facedown":
		style := CompanionPutdownNormal
		if g == "phone_merong_facedown" {
			style = CompanionPutdownFacedownMerong
		}
		snap, changed, err := d.companionPhone.PhonePutdown(owner, style, CompanionPutdownNextAmbient)
		if err != nil {
			return ""
		}
		if changed && snap.UnreadAgent > 0 && !snap.Unavailable && snap.Posture == CompanionPostureLaptop && snap.LeaseOwner == "" {
			d.notifyCompanionWake("release-unread")
		}
	}
	return gesture
}

// CompanionForceRelease releases holder's Embodiment Lease (turn end, close, or
// crash), emits phone_putdown visuals when needed, and triggers an unread re-wake
// when messages are still waiting and the messenger is not unavailable ((1739),
// (1743), (1749)).
func (d *Daemon) CompanionForceRelease(holder string) bool {
	d.CompanionResetBurst(holder)
	snap, changed, wasPhone, hasUnread := d.companionPhone.forceRelease(holder)
	if changed && wasPhone {
		d.PublishCompanionCommand(CompanionCommand{
			SessionID: companionPhoneBroadcastSession,
			Gesture:   "phone_putdown",
			TTLms:     3000,
		})
	}
	if changed && hasUnread && !snap.Unavailable {
		d.notifyCompanionWake("release-unread")
	}
	return changed
}

// SetCompanionWake registers the daemon-side Tier-1 burst wake callback.
func (d *Daemon) SetCompanionWake(fn func(reason string)) {
	if fn == nil {
		d.companionWake.Store(nil)
		return
	}
	d.companionWake.Store(&fn)
}

// SetCompanionHolderAlive installs the live-session check used during CAS
// Embodiment Lease acquisition ((1739)).
func (d *Daemon) SetCompanionHolderAlive(fn func(holder string) bool) {
	d.companionPhone.SetHolderAlive(fn)
}

func (d *Daemon) notifyCompanionWake(reason string) {
	if fn := d.companionWake.Load(); fn != nil && *fn != nil {
		go (*fn)(reason)
	}
}

// CompanionPhone returns the daemon's in-memory CompanionPhoneStore.
func (d *Daemon) CompanionPhone() *CompanionPhoneStore {
	return &d.companionPhone
}

// CompanionDirectorEnabled reports whether companion agent mode is active
// (dashboard.companion_enabled && dashboard.companion_director == "agent").
func (d *Daemon) CompanionDirectorEnabled() bool {
	cfg := d.companion.current().config
	return cfg.Enabled && cfg.Director == "agent"
}

// companionResolvePackID resolves a pack selector (including literal "auto")
// through the pack store's deterministic auto-resolution rules so daemon
// helpers never pass literal "auto" into snap.byID.
func (d *Daemon) companionResolvePackID(selector, harness, model string) string {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return ""
	}
	if selector != "auto" {
		return selector
	}
	return d.companionPacks.snapshot(d.companionOptions()).resolveAuto(harness, model).PackID
}

// companionActivePackID returns the resolved pack ID of the most recently
// focused director stream, or the configured pack ID (resolving "auto" via
// the pack store; empty if no VRM pack is active).
func (d *Daemon) companionActivePackID() string {
	packID := ""
	focusSessionID := ""
	d.director.mu.Lock()
	var bestSeq uint64
	for _, f := range d.director.streams {
		if f.seq >= bestSeq && f.pack != "" {
			bestSeq = f.seq
			packID = f.pack
			focusSessionID = f.sessionID
		}
	}
	if focusSessionID == "" {
		focusSessionID = d.director.focusLocked().sessionID
	}
	d.director.mu.Unlock()
	if packID == "" {
		packID = d.companion.current().config.Pack
	}
	harness := ""
	if strings.TrimSpace(packID) == "auto" && focusSessionID != "" && d.index != nil {
		if s, ok := d.index.Session(focusSessionID); ok {
			harness = s.Registration.Harness
		}
	}
	return d.companionResolvePackID(packID, harness, "")
}

// CompanionActivePersona returns the currently focused pack's persona and
// resolved language for building the Tier-1 Companion persona prompt.
func (d *Daemon) CompanionActivePersona() (*CompanionPersona, string) {
	pack := d.companionPackFor(d.companionActivePackID())
	lang := ""
	if pack.persona != nil {
		lang = pack.persona.QuipLanguage
	}
	if lang == "" {
		lang = d.companionWorkflowLang()
	}
	return pack.persona, lang
}

// CompanionActiveRoot resolves the workspace root for daemon-launched companion
// sessions: the focused session's project root first, then any live indexed
// session's project root, then a registered workspace root (preferring Git
// repositories). Returns "" when no session or workspace is registered.
func (d *Daemon) CompanionActiveRoot() string {
	d.director.mu.Lock()
	focusID := d.director.focusLocked().sessionID
	d.director.mu.Unlock()
	if focusID != "" && d.index != nil {
		if s, ok := d.index.Session(focusID); ok && strings.TrimSpace(s.Project) != "" {
			return s.Project
		}
	}
	if d.index != nil {
		var fallback string
		for _, s := range d.index.Sessions() {
			if s.Hidden || strings.TrimSpace(s.Project) == "" {
				continue
			}
			if s.Live {
				return s.Project
			}
			if fallback == "" {
				fallback = s.Project
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	if d.workspaces != nil {
		var fallback string
		for _, w := range d.workspaces.workspaces() {
			if strings.TrimSpace(w.Path) == "" {
				continue
			}
			if w.Repo {
				return w.Path
			}
			if fallback == "" {
				fallback = w.Path
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	return ""
}

// --- HTTP routes -------------------------------------------------------------

func (d *Daemon) registerCompanionPhoneRoutes(mux *http.ServeMux) {
	mux.HandleFunc(companionPhoneThreadRoute, d.handleCompanionPhoneThread)
	mux.HandleFunc(companionPhoneSendRoute, d.handleCompanionPhoneSend)
	mux.HandleFunc(companionPhoneMarkReadRoute, d.handleCompanionPhoneMarkRead)
	mux.HandleFunc(companionPhoneResetSummaryRoute, d.handleCompanionPhoneResetSummary)
	mux.HandleFunc(companionMessengerPresenceRoute, d.handleCompanionMessengerPresence)
}

func (d *Daemon) handleCompanionPhoneThread(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !companionReadMethod(w, r) {
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		return
	}
	d.companionPhone.SetMoodProviderIfNil(d.companionMoodPayload)
	writeJSON(w, http.StatusOK, d.companionPhone.Snapshot())
}

func (d *Daemon) handleCompanionPhoneSend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, companionPhoneBodyLimit)
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid companion phone payload", http.StatusBadRequest)
		return
	}
	if boundCompanionPhoneText(body.Text) == "" {
		http.Error(w, "message text is required", http.StatusBadRequest)
		return
	}
	d.companionPhone.SetMoodProviderIfNil(d.companionMoodPayload)
	d.ObserveCompanionMood(CompanionMoodEventUserMessage)
	msg, snap, err := d.companionPhone.EnqueueUserMessage(body.Text)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.PublishCompanionCommand(CompanionCommand{
		SessionID: companionPhoneBroadcastSession,
		Gesture:   "phone_buzz",
		Prop:      "smartphone",
		TTLms:     4000,
	})
	d.notifyCompanionWake("user-message")
	writeJSON(w, http.StatusOK, map[string]any{
		"message": msg,
		"thread":  snap,
	})
}

func (d *Daemon) handleCompanionPhoneMarkRead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, d.companionPhone.MarkClientRead())
}

func (d *Daemon) handleCompanionPhoneResetSummary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, d.companionPhone.ResetSummary())
}

package wsdashboard

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Companion phone lifecycle states and postures (4-state embodiment contract).
// All state stays strictly in memory (zero per-message/per-tick file I/O per
// performance.md).
const (
	CompanionStateLaptopAmbient = "laptop_ambient"
	CompanionStateLaptopSleepy  = "laptop_sleepy"
	CompanionStatePhoneActive   = "phone_active"
	CompanionStateLaptopWork    = "laptop_work"

	CompanionPostureLaptop = "laptop"
	CompanionPosturePhone  = "phone"

	CompanionPutdownNormal         = "normal"
	CompanionPutdownFacedownMerong = "facedown_merong"

	CompanionPutdownNextAmbient = "ambient"
	CompanionPutdownNextWork    = "work"

	// CompanionLeaseIdleTimeout is the sliding idle deadline for a held
	// Embodiment Lease when no Tier-2 delegation is in flight ((1739)).
	CompanionLeaseIdleTimeout = 5 * time.Minute
	// CompanionLeaseDelegationTimeout is the sliding in-flight deadline while at
	// least one Tier-2 delegation is active or queued ((1739), (1748)).
	CompanionLeaseDelegationTimeout = 30 * time.Minute
	// CompanionWakeMaxRetries bounds consecutive Tier-1 wake/turn failures
	// before the messenger enters the unavailable state ((1749)).
	CompanionWakeMaxRetries = 3

	companionPhoneMaxMessages  = 50
	companionPhoneMaxSummaries = 10
	companionPhoneMaxTextRunes = 2000
	companionPhoneBodyLimit    = 16 << 10
	companionPhoneEvent        = "companion-phone"

	companionPhoneThreadRoute       = "/api/companion/phone/thread"
	companionPhoneSendRoute         = "/api/companion/phone/send"
	companionPhoneMarkReadRoute     = "/api/companion/phone/mark-read"
	companionPhoneResetSummaryRoute = "/api/companion/phone/reset-summary"

	// companionPhoneBroadcastSession targets the active shell companion
	// regardless of which session tab is focused.
	companionPhoneBroadcastSession = "*"
)

var (
	// ErrCompanionPhoneOnDesk is returned when a caller tries to read or send on
	// the companion phone while posture is still "laptop".
	ErrCompanionPhoneOnDesk = errors.New("Smartphone is on the desk — call ws/companion.phone_pickup first to check or reply.")
	// ErrCompanionPhoneHeldByOther is returned when another live owner holds the
	// active Embodiment Lease.
	ErrCompanionPhoneHeldByOther = errors.New("lease_held: Smartphone is currently held by another session.")
)

// CompanionPhoneConfirmCard is an optional 1-Click confirmation card attached
// to a companion messenger reply (styled in Phase 1, executed in Phase 2).
type CompanionPhoneConfirmCard struct {
	ID      string   `json:"id"`
	Tool    string   `json:"tool,omitempty"`
	Title   string   `json:"title"`
	Desc    string   `json:"desc,omitempty"`
	Targets []string `json:"targets,omitempty"`
	Status  string   `json:"status,omitempty"`
	Receipt string   `json:"receipt,omitempty"`
}

// CompanionPhoneMessage is one entry in the bounded in-memory messenger ring.
type CompanionPhoneMessage struct {
	ID          string                     `json:"id"`
	Sender      string                     `json:"sender"` // "user" | "companion"
	Text        string                     `json:"text"`
	Tone        string                     `json:"tone,omitempty"`
	CreatedAt   int64                      `json:"createdAt"`
	ConfirmCard *CompanionPhoneConfirmCard `json:"confirmCard,omitempty"`
}

// CompanionPhoneRotationMeta summarizes the Tier-1 BoundedRotation memory state.
type CompanionPhoneRotationMeta struct {
	Turns      int `json:"turns"`
	MaxTurns   int `json:"maxTurns"`
	SummaryCap int `json:"summaryCap"`
}

// CompanionPendingApproval describes an active companion-work 1-click approval
// banner request rendered as a daemon-owned pause status echo in the Tier-1
// messenger thread ((1728)=a, (1750)).
type CompanionPendingApproval struct {
	RequestID string `json:"requestId"`
	Tool      string `json:"tool"`
	Summary   string `json:"summary,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// CompanionPhoneSnapshot is the wire shape returned by GET /api/companion/phone/thread
// and broadcast over the rail SSE stream as event: companion-phone.
type CompanionPhoneSnapshot struct {
	Seq uint64 `json:"seq"`
	// Epoch identifies this store instance (its first-use time in Unix ms):
	// Seq restarts with a new daemon, so a client accepts any snapshot whose
	// epoch differs and otherwise drops one whose seq went backwards.
	Epoch              int64                      `json:"epoch,omitempty"`
	MessengerOpen      bool                       `json:"messengerOpen,omitempty"`
	State              string                     `json:"state"`
	Posture            string                     `json:"posture"`
	LeaseOwner         string                     `json:"leaseOwner,omitempty"`
	PhoneFaceDown      bool                       `json:"phoneFaceDown,omitempty"`
	Typing             bool                       `json:"typing,omitempty"`
	DelegationInFlight bool                       `json:"delegationInFlight,omitempty"`
	Unavailable        bool                       `json:"unavailable,omitempty"`
	PendingApproval    *CompanionPendingApproval  `json:"pendingApproval,omitempty"`
	Messages           []CompanionPhoneMessage    `json:"messages"`
	UnreadClient       int                        `json:"unreadClient"`
	UnreadAgent        int                        `json:"unreadAgent"`
	Tier1Summary       []string                   `json:"tier1Summary"`
	RotationMeta       CompanionPhoneRotationMeta `json:"rotationMeta"`
	Mood               *CompanionMoodPayload      `json:"mood,omitempty"`
}

// CompanionPhoneReadResult is returned to MCP callers of phone_pickup / phone_read.
type CompanionPhoneReadResult struct {
	State        string                  `json:"state"`
	Posture      string                  `json:"posture"`
	LeaseOwner   string                  `json:"leaseOwner,omitempty"`
	Unread       []CompanionPhoneMessage `json:"unread"`
	Recent       []CompanionPhoneMessage `json:"recent"`
	Tier1Summary []string                `json:"tier1Summary,omitempty"`
}

// CompanionPhoneStore holds the in-memory 4-state embodiment machine,
// Embodiment Lease, bounded 50-message thread ring, unread user queue, and
// 10-entry Tier-1 summary ring. Zero disk I/O.
type CompanionPhoneStore struct {
	mu                 sync.Mutex
	now                func() time.Time
	holderAlive        func(holder string) bool
	onUserMessage      func(CompanionPhoneMessage)
	moodProvider       func() *CompanionMoodPayload
	seq                uint64
	msgSeq             uint64
	state              string
	posture            string
	leaseOwner         string
	deadline           time.Time
	delegationInFlight bool
	wakeAcquire        bool
	typing             bool
	unavailable        bool
	wakeFailures       int
	phoneFaceDown      bool
	pendingApprovals   []CompanionPendingApproval
	messages           []CompanionPhoneMessage
	unreadAgent        []CompanionPhoneMessage
	unreadClient       int
	tier1Summary       []string
	turns              int
	payload            []byte
	wake               chan struct{}
	epoch              int64
	// presence maps a Messenger client id to its last open/heartbeat time
	// (companion_phone_presence.go); messengerOpen caches len(presence) > 0.
	presence      map[string]time.Time
	messengerOpen bool
	// persist receives each history delta under s.mu; it must never block
	// (companion_messenger_ring.go queues to its own writer goroutine).
	persist func(companionMessengerRecord)
}

func (s *CompanionPhoneStore) initLocked() {
	if s.epoch == 0 {
		s.epoch = time.Now().UnixMilli()
	}
	if s.state == "" {
		s.state = CompanionStateLaptopAmbient
	}
	if s.posture == "" {
		s.posture = CompanionPostureLaptop
	}
	if s.wake == nil {
		s.wake = make(chan struct{})
	}
}

func (s *CompanionPhoneStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *CompanionPhoneStore) snapshotLocked() CompanionPhoneSnapshot {
	s.initLocked()
	msgs := make([]CompanionPhoneMessage, len(s.messages))
	copy(msgs, s.messages)
	summaries := make([]string, len(s.tier1Summary))
	copy(summaries, s.tier1Summary)
	var pending *CompanionPendingApproval
	if len(s.pendingApprovals) > 0 {
		p := s.pendingApprovals[0]
		pending = &p
	}
	var mood *CompanionMoodPayload
	if s.moodProvider != nil {
		mood = s.moodProvider()
	}
	return CompanionPhoneSnapshot{
		Seq:                s.seq,
		Epoch:              s.epoch,
		MessengerOpen:      s.messengerOpen,
		State:              s.state,
		Posture:            s.posture,
		LeaseOwner:         s.leaseOwner,
		PhoneFaceDown:      s.phoneFaceDown,
		Typing:             s.typing,
		DelegationInFlight: s.delegationInFlight,
		Unavailable:        s.unavailable,
		PendingApproval:    pending,
		Messages:           msgs,
		UnreadClient:       s.unreadClient,
		UnreadAgent:        len(s.unreadAgent),
		Tier1Summary:       summaries,
		RotationMeta: CompanionPhoneRotationMeta{
			Turns:      s.turns,
			MaxTurns:   companionPoolMaxTurns,
			SummaryCap: companionPhoneMaxSummaries,
		},
		Mood: mood,
	}
}

func (s *CompanionPhoneStore) renewDeadlineLocked() {
	if s.delegationInFlight {
		s.deadline = s.clock().Add(CompanionLeaseDelegationTimeout)
	} else {
		s.deadline = s.clock().Add(CompanionLeaseIdleTimeout)
	}
}

// holderIsLiveLocked reports whether s.leaseOwner currently names a live
// session. When holderAlive is configured and reports false, the stale holder
// is cleared so a relaunched Tier-1 with a new key can acquire immediately
// ((1739)).
func (s *CompanionPhoneStore) holderIsLiveLocked() bool {
	if s.leaseOwner == "" {
		return false
	}
	if s.holderAlive != nil && !s.holderAlive(s.leaseOwner) {
		s.leaseOwner = ""
		s.wakeAcquire = false
		return false
	}
	return true
}

// SetHolderAlive installs an optional live-holder predicate checked during CAS
// acquire. Nil treats any non-empty holder as live.
func (s *CompanionPhoneStore) SetHolderAlive(fn func(holder string) bool) {
	s.mu.Lock()
	s.holderAlive = fn
	s.mu.Unlock()
}

// SetOnUserMessage installs an optional in-memory hook invoked (after releasing
// s.mu) whenever a user messenger message is enqueued.
func (s *CompanionPhoneStore) SetOnUserMessage(fn func(CompanionPhoneMessage)) {
	s.mu.Lock()
	s.onUserMessage = fn
	s.mu.Unlock()
}

// SetMoodProvider installs an optional zero-I/O mood snapshot callback stamped
// onto every CompanionPhoneSnapshot (additive T0 field).
func (s *CompanionPhoneStore) SetMoodProvider(fn func() *CompanionMoodPayload) {
	s.mu.Lock()
	s.moodProvider = fn
	s.payload = nil
	s.mu.Unlock()
}

// SetMoodProviderIfNil installs fn only when no mood provider is set yet.
func (s *CompanionPhoneStore) SetMoodProviderIfNil(fn func() *CompanionMoodPayload) {
	s.mu.Lock()
	if s.moodProvider == nil && fn != nil {
		s.moodProvider = fn
		s.payload = nil
	}
	s.mu.Unlock()
}

// LatestSummary returns the most recent 1-line messenger exchange summary for
// the ambient director backfeed ((1730)=a), or "" when none exists.
func (s *CompanionPhoneStore) LatestSummary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tier1Summary) == 0 {
		return ""
	}
	return s.tier1Summary[len(s.tier1Summary)-1]
}

func (s *CompanionPhoneStore) publishLocked() CompanionPhoneSnapshot {
	s.seq++
	snap := s.snapshotLocked()
	if data, err := json.Marshal(snap); err == nil {
		s.payload = data
	}
	if s.wake != nil {
		close(s.wake)
	}
	s.wake = make(chan struct{})
	return snap
}

// Snapshot returns a copy of the current phone thread and embodiment state.
func (s *CompanionPhoneStore) Snapshot() CompanionPhoneSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// Current returns the latest sequence, marshaled snapshot payload, and wake
// channel for SSE rail stream delivery.
func (s *CompanionPhoneStore) Current() (uint64, []byte, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.payload == nil {
		if data, err := json.Marshal(s.snapshotLocked()); err == nil {
			s.payload = data
		}
	}
	return s.seq, s.payload, s.wake
}

// InvalidatePayload clears the cached marshaled SSE snapshot so the next
// Current() call re-reads live additive fields (such as mood) with zero disk I/O.
func (s *CompanionPhoneStore) InvalidatePayload() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.payload = nil
	s.mu.Unlock()
}

// EmbodimentLeaseActive reports whether the companion embodiment is currently
// leased (phone_active, laptop_work, wake-acquired, or delegation in flight),
// pausing Tier-1 ambient director ticks.
func (s *CompanionPhoneStore) EmbodimentLeaseActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	hadOwner := s.leaseOwner != ""
	live := s.holderIsLiveLocked()
	if hadOwner && !live {
		s.publishLocked()
	}
	return s.state == CompanionStatePhoneActive || s.state == CompanionStateLaptopWork || s.delegationInFlight || live
}

// PostureFor reports the effective posture ("laptop" or "phone") for owner.
// When owner is empty or matches the active lease owner while phone_active, it
// reports "phone"; otherwise "laptop".
func (s *CompanionPhoneStore) PostureFor(owner string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.posture != CompanionPosturePhone {
		return CompanionPostureLaptop
	}
	owner = strings.TrimSpace(owner)
	if owner == "" || s.leaseOwner == "" || s.leaseOwner == owner {
		return CompanionPosturePhone
	}
	return CompanionPostureLaptop
}

// UnreadAgentCount returns the number of unread user phone messages waiting
// for pickup/read. O(1) memory-only read.
func (s *CompanionPhoneStore) UnreadAgentCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.unreadAgent)
}

// OldestUnreadID returns the ID of the oldest unread user phone message, or ""
// when the unread queue is empty. Used by companionRuntime to detect a Tier-1
// turn that exited without making progress on unread mail ((1749)).
func (s *CompanionPhoneStore) OldestUnreadID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.unreadAgent) == 0 {
		return ""
	}
	return s.unreadAgent[0].ID
}

// LatestUnreadHint returns a compact one-line preview of the newest unread user
// message for recall-provider queries (never echoed verbatim before phone_pickup).
func (s *CompanionPhoneStore) LatestUnreadHint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.unreadAgent) == 0 {
		return ""
	}
	return companionCut(s.unreadAgent[len(s.unreadAgent)-1].Text, 160)
}

func boundCompanionPhoneText(text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= companionPhoneMaxTextRunes {
		return text
	}
	r := []rune(text)
	return string(r[:companionPhoneMaxTextRunes])
}

func appendBoundedMessage(ring []CompanionPhoneMessage, msg CompanionPhoneMessage, capLimit int) []CompanionPhoneMessage {
	ring = append(ring, msg)
	if len(ring) > capLimit {
		ring = append([]CompanionPhoneMessage(nil), ring[len(ring)-capLimit:]...)
	}
	return ring
}

func appendBoundedSummary(ring []string, line string, capLimit int) []string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ring
	}
	ring = append(ring, line)
	if len(ring) > capLimit {
		ring = append([]string(nil), ring[len(ring)-capLimit:]...)
	}
	return ring
}

// EnqueueUserMessage records a user-authored messenger message, queues it in
// the unread agent inbox, and wakes SSE listeners.
func (s *CompanionPhoneStore) EnqueueUserMessage(text string) (CompanionPhoneMessage, CompanionPhoneSnapshot, error) {
	text = boundCompanionPhoneText(text)
	if text == "" {
		return CompanionPhoneMessage{}, CompanionPhoneSnapshot{}, errors.New("message text is required")
	}
	s.mu.Lock()
	s.initLocked()
	s.msgSeq++
	msg := CompanionPhoneMessage{
		ID:        "cm-" + strconv.FormatUint(s.msgSeq, 10),
		Sender:    "user",
		Text:      text,
		CreatedAt: s.clock().UnixMilli(),
	}
	s.messages = appendBoundedMessage(s.messages, msg, companionPhoneMaxMessages)
	s.persistMessageLocked(msg)
	s.unreadAgent = appendBoundedMessage(s.unreadAgent, msg, companionPhoneMaxMessages)
	// A buzzing notification wakes a sleepy companion, clears unavailable/retry
	// state ((1749)), and turns attention back to the phone screen.
	if s.state == CompanionStateLaptopSleepy {
		s.state = CompanionStateLaptopAmbient
	}
	s.phoneFaceDown = false
	s.wakeFailures = 0
	s.unavailable = false
	snap := s.publishLocked()
	cb := s.onUserMessage
	s.mu.Unlock()
	if cb != nil {
		cb(msg)
	}
	return msg, snap, nil
}

// ConsumeUnreadForAct drains and returns all currently unread user messages for
// an interrupting ws/companion.act wake, publishing the updated snapshot
// (UnreadAgent=0) so content-free wake nudges and turn-end release checks see
// an empty inbox and never re-wake Tier-1 for messages already delivered (D7, D11).
func (s *CompanionPhoneStore) ConsumeUnreadForAct() []CompanionPhoneMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if len(s.unreadAgent) == 0 {
		return nil
	}
	unread := make([]CompanionPhoneMessage, len(s.unreadAgent))
	copy(unread, s.unreadAgent)
	s.unreadAgent = nil
	s.wakeFailures = 0
	s.unavailable = false
	s.publishLocked()
	return unread
}

// AcquireOnWake acquires the Embodiment Lease in laptop posture for a Tier-1
// wake delivery (user message or delegation completion) without switching visual
// state into laptop_work until a delegation is in flight or Tier-1 invokes a
// laptop-posture work tool ((1739)).
func (s *CompanionPhoneStore) AcquireOnWake(owner string) (CompanionPhoneSnapshot, bool) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return s.Snapshot(), false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return s.snapshotLocked(), false
	}
	if s.posture == CompanionPosturePhone && s.leaseOwner == owner {
		s.renewDeadlineLocked()
		return s.snapshotLocked(), true
	}
	changed := s.leaseOwner != owner || s.posture != CompanionPostureLaptop || s.state == CompanionStateLaptopSleepy
	s.leaseOwner = owner
	s.posture = CompanionPostureLaptop
	if s.delegationInFlight {
		if s.state != CompanionStateLaptopWork {
			s.state = CompanionStateLaptopWork
			changed = true
		}
		s.wakeAcquire = false
	} else if s.state != CompanionStateLaptopWork {
		s.state = CompanionStateLaptopAmbient
		s.wakeAcquire = true
	}
	s.renewDeadlineLocked()
	if changed {
		return s.publishLocked(), true
	}
	return s.snapshotLocked(), true
}

// SetDelegationInFlight marks whether at least one Tier-2 delegation is active
// or queued ((1739), (1748)). While true, laptop posture shows laptop_work and
// uses the longer delegation deadline.
func (s *CompanionPhoneStore) SetDelegationInFlight(inFlight bool) CompanionPhoneSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	changed := s.delegationInFlight != inFlight
	s.delegationInFlight = inFlight
	if inFlight {
		s.wakeAcquire = false
		if s.posture == CompanionPostureLaptop && s.state != CompanionStateLaptopWork {
			s.state = CompanionStateLaptopWork
			changed = true
		}
		s.renewDeadlineLocked()
	} else {
		if s.posture == CompanionPostureLaptop && s.state == CompanionStateLaptopWork && !s.holderIsLiveLocked() {
			s.state = CompanionStateLaptopAmbient
			s.deadline = time.Time{}
			changed = true
		} else if s.holderIsLiveLocked() || s.posture == CompanionPosturePhone {
			s.renewDeadlineLocked()
		} else {
			s.deadline = time.Time{}
		}
	}
	if changed {
		return s.publishLocked()
	}
	return s.snapshotLocked()
}

// RenewLease refreshes the sliding deadline for owner (5m idle or 30m when a
// delegation is in flight).
func (s *CompanionPhoneStore) RenewLease(owner string) bool {
	owner = strings.TrimSpace(owner)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if owner != "" && s.leaseOwner != owner {
		return false
	}
	if s.leaseOwner == "" && !s.delegationInFlight {
		return false
	}
	s.renewDeadlineLocked()
	return true
}

// RenewDelegationLease refreshes the sliding in-flight delegation deadline on
// Tier-2 or spawned engineering-agent turn activity ((1739), (1748)).
func (s *CompanionPhoneStore) RenewDelegationLease() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if !s.delegationInFlight {
		return false
	}
	s.deadline = s.clock().Add(CompanionLeaseDelegationTimeout)
	return true
}

// SetTyping updates the phone_active typing visual state on the companion-phone
// SSE snapshot ((1743)).
func (s *CompanionPhoneStore) SetTyping(owner string, typing bool) bool {
	owner = strings.TrimSpace(owner)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.posture != CompanionPosturePhone {
		typing = false
	}
	if owner != "" && s.leaseOwner != "" && s.leaseOwner != owner {
		return false
	}
	if s.typing == typing {
		return false
	}
	s.typing = typing
	s.publishLocked()
	return true
}

// BeginApprovalPause records a pending companion-work 1-click confirmation
// request so the Tier-1 messenger renders a daemon-owned status echo while
// paused ((1728)=a, (1750)). Purely in-memory (zero disk I/O).
func (s *CompanionPhoneStore) BeginApprovalPause(requestID, tool, summary string) CompanionPhoneSnapshot {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return s.Snapshot()
	}
	tool = strings.TrimSpace(tool)
	summary = clampString(strings.TrimSpace(summary), 240)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	for _, existing := range s.pendingApprovals {
		if existing.RequestID == requestID {
			return s.snapshotLocked()
		}
	}
	s.pendingApprovals = append(s.pendingApprovals, CompanionPendingApproval{
		RequestID: requestID,
		Tool:      tool,
		Summary:   summary,
		CreatedAt: s.clock().UnixMilli(),
	})
	return s.publishLocked()
}

// EndApprovalPause clears the matching pending companion-work approval pause
// echo once the 1-click confirmation banner settles (approve, deny, dismiss,
// timeout, or tab disconnect). Purely in-memory (zero disk I/O).
func (s *CompanionPhoneStore) EndApprovalPause(requestID string) CompanionPhoneSnapshot {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return s.Snapshot()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	idx := -1
	for i, existing := range s.pendingApprovals {
		if existing.RequestID == requestID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return s.snapshotLocked()
	}
	s.pendingApprovals = append(s.pendingApprovals[:idx], s.pendingApprovals[idx+1:]...)
	return s.publishLocked()
}

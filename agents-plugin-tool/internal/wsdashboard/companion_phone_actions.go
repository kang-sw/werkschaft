package wsdashboard

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RecordWakeFailure increments consecutive Tier-1 wake/turn failure count and
// marks the messenger unavailable once CompanionWakeMaxRetries is reached
// ((1749)).
func (s *CompanionPhoneStore) RecordWakeFailure() (CompanionPhoneSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	s.wakeFailures++
	if s.wakeFailures >= CompanionWakeMaxRetries {
		if !s.unavailable {
			s.unavailable = true
			return s.publishLocked(), true
		}
		return s.snapshotLocked(), true
	}
	return s.snapshotLocked(), false
}

// ResetWakeFailures clears consecutive wake failure count and unavailable state.
func (s *CompanionPhoneStore) ResetWakeFailures() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	wasUnavailable := s.unavailable
	s.wakeFailures = 0
	s.unavailable = false
	if wasUnavailable {
		s.publishLocked()
	}
}

// PhonePickup transitions posture to "phone" / state to "phone_active", atomically
// acquires the Embodiment Lease via CAS (failing with ErrCompanionPhoneHeldByOther
// only while a different holder's session is live), and drains unread user messages.
func (s *CompanionPhoneStore) PhonePickup(owner string) (CompanionPhoneReadResult, CompanionPhoneSnapshot, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		owner = "lead"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return CompanionPhoneReadResult{}, CompanionPhoneSnapshot{}, ErrCompanionPhoneHeldByOther
	}
	s.posture = CompanionPosturePhone
	s.state = CompanionStatePhoneActive
	s.leaseOwner = owner
	s.wakeAcquire = false
	s.phoneFaceDown = false
	s.wakeFailures = 0
	s.unavailable = false
	s.renewDeadlineLocked()

	unread := make([]CompanionPhoneMessage, len(s.unreadAgent))
	copy(unread, s.unreadAgent)
	s.unreadAgent = nil

	snap := s.publishLocked()
	return CompanionPhoneReadResult{
		State:        snap.State,
		Posture:      snap.Posture,
		LeaseOwner:   snap.LeaseOwner,
		Unread:       unread,
		Recent:       recentPhoneMessages(snap.Messages, 10),
		Tier1Summary: snap.Tier1Summary,
	}, snap, nil
}

// PhoneRead drains newly arrived unread messages while posture is "phone".
func (s *CompanionPhoneStore) PhoneRead(owner string) (CompanionPhoneReadResult, CompanionPhoneSnapshot, error) {
	owner = strings.TrimSpace(owner)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.posture != CompanionPosturePhone {
		return CompanionPhoneReadResult{}, CompanionPhoneSnapshot{}, ErrCompanionPhoneOnDesk
	}
	if owner != "" && s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return CompanionPhoneReadResult{}, CompanionPhoneSnapshot{}, ErrCompanionPhoneHeldByOther
	}
	s.renewDeadlineLocked()
	unread := make([]CompanionPhoneMessage, len(s.unreadAgent))
	copy(unread, s.unreadAgent)
	s.unreadAgent = nil

	var snap CompanionPhoneSnapshot
	if len(unread) > 0 {
		snap = s.publishLocked()
	} else {
		snap = s.snapshotLocked()
	}
	return CompanionPhoneReadResult{
		State:        snap.State,
		Posture:      snap.Posture,
		LeaseOwner:   snap.LeaseOwner,
		Unread:       unread,
		Recent:       recentPhoneMessages(snap.Messages, 10),
		Tier1Summary: snap.Tier1Summary,
	}, snap, nil
}

// PhoneSend appends a companion reply while posture is "phone", increments
// unreadClient, and notifies SSE listeners.
func (s *CompanionPhoneStore) PhoneSend(owner, text, tone string, confirmCard *CompanionPhoneConfirmCard) (CompanionPhoneMessage, CompanionPhoneSnapshot, error) {
	owner = strings.TrimSpace(owner)
	text = boundCompanionPhoneText(text)
	tone = strings.TrimSpace(tone)
	if text == "" {
		return CompanionPhoneMessage{}, CompanionPhoneSnapshot{}, errors.New("reply text is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.posture != CompanionPosturePhone {
		return CompanionPhoneMessage{}, CompanionPhoneSnapshot{}, ErrCompanionPhoneOnDesk
	}
	if owner != "" && s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return CompanionPhoneMessage{}, CompanionPhoneSnapshot{}, ErrCompanionPhoneHeldByOther
	}
	s.msgSeq++
	msg := CompanionPhoneMessage{
		ID:          "cm-" + strconv.FormatUint(s.msgSeq, 10),
		Sender:      "companion",
		Text:        text,
		Tone:        tone,
		CreatedAt:   s.clock().UnixMilli(),
		ConfirmCard: confirmCard,
	}
	s.messages = appendBoundedMessage(s.messages, msg, companionPhoneMaxMessages)
	s.unreadClient++
	s.turns++
	s.persistMessageLocked(msg)
	s.wakeFailures = 0
	s.unavailable = false
	s.renewDeadlineLocked()
	snap := s.publishLocked()
	return msg, snap, nil
}

// PhonePutdown returns posture to "laptop" with style ("normal"|"facedown_merong")
// and next ("ambient"|"work"). When a delegation is in flight, next="ambient"
// settles to laptop_work with the lease still held ((1739)).
func (s *CompanionPhoneStore) PhonePutdown(owner, style, next string) (CompanionPhoneSnapshot, bool, error) {
	owner = strings.TrimSpace(owner)
	style = strings.TrimSpace(style)
	if style == "" {
		style = CompanionPutdownNormal
	}
	if style != CompanionPutdownNormal && style != CompanionPutdownFacedownMerong {
		return CompanionPhoneSnapshot{}, false, fmt.Errorf("invalid putdown style %q (want %q or %q)", style, CompanionPutdownNormal, CompanionPutdownFacedownMerong)
	}
	next = strings.TrimSpace(next)
	if next == "" {
		next = CompanionPutdownNextAmbient
	}
	if next != CompanionPutdownNextAmbient && next != CompanionPutdownNextWork {
		return CompanionPhoneSnapshot{}, false, fmt.Errorf("invalid putdown next %q (want %q or %q)", next, CompanionPutdownNextAmbient, CompanionPutdownNextWork)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if owner != "" && s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return CompanionPhoneSnapshot{}, false, ErrCompanionPhoneHeldByOther
	}
	if s.posture != CompanionPosturePhone {
		if next == CompanionPutdownNextWork {
			if owner != "" {
				s.leaseOwner = owner
			}
			changed := s.state != CompanionStateLaptopWork || s.wakeAcquire
			s.state = CompanionStateLaptopWork
			s.wakeAcquire = false
			s.renewDeadlineLocked()
			if changed {
				return s.publishLocked(), true, nil
			}
			return s.snapshotLocked(), false, nil
		}
		if s.delegationInFlight {
			changed := s.state != CompanionStateLaptopWork || s.wakeAcquire
			s.state = CompanionStateLaptopWork
			s.wakeAcquire = false
			s.renewDeadlineLocked()
			if changed {
				return s.publishLocked(), true, nil
			}
			return s.snapshotLocked(), false, nil
		}
		if s.state == CompanionStateLaptopWork || s.leaseOwner != "" {
			s.leaseOwner = ""
			s.wakeAcquire = false
			s.deadline = time.Time{}
			s.state = CompanionStateLaptopAmbient
			return s.publishLocked(), true, nil
		}
		return s.snapshotLocked(), false, nil
	}

	s.posture = CompanionPostureLaptop
	s.phoneFaceDown = style == CompanionPutdownFacedownMerong
	s.wakeAcquire = false
	s.typing = false
	if next == CompanionPutdownNextAmbient {
		s.appendSummaryLocked(summarizeLatestPhoneExchange(s.messages, style))
	}
	if next == CompanionPutdownNextWork || s.delegationInFlight {
		if owner != "" {
			s.leaseOwner = owner
		}
		s.state = CompanionStateLaptopWork
		s.renewDeadlineLocked()
	} else {
		s.leaseOwner = ""
		s.deadline = time.Time{}
		s.state = CompanionStateLaptopAmbient
	}
	return s.publishLocked(), true, nil
}

// ForceRelease releases holder's Embodiment Lease (on turn end, Tier-1 close/crash,
// or explicit forced cleanup). Passing an empty holder releases regardless of
// current holder. When a delegation is in flight, holder is cleared so a
// relaunched Tier-1 can acquire, while posture settles to laptop_work and visual
// delegation state continues ((1739), (1743)). Returns (snapshot, changed, hasUnread).
func (s *CompanionPhoneStore) ForceRelease(holder string) (CompanionPhoneSnapshot, bool, bool) {
	snap, changed, _, hasUnread := s.forceRelease(holder)
	return snap, changed, hasUnread
}

func (s *CompanionPhoneStore) forceRelease(holder string) (CompanionPhoneSnapshot, bool, bool, bool) {
	holder = strings.TrimSpace(holder)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if holder != "" && s.leaseOwner != "" && s.leaseOwner != holder {
		return s.snapshotLocked(), false, false, false
	}
	wasPhone := s.posture == CompanionPosturePhone || s.state == CompanionStatePhoneActive
	wasHeld := wasPhone || s.leaseOwner != "" || (!s.delegationInFlight && s.state == CompanionStateLaptopWork)
	if !wasHeld {
		return s.snapshotLocked(), false, false, len(s.unreadAgent) > 0
	}
	if wasPhone {
		s.posture = CompanionPostureLaptop
		s.phoneFaceDown = false
		s.appendSummaryLocked(summarizeLatestPhoneExchange(s.messages, CompanionPutdownNormal))
	}
	s.leaseOwner = ""
	s.wakeAcquire = false
	s.typing = false
	if s.delegationInFlight {
		s.state = CompanionStateLaptopWork
		if s.deadline.IsZero() {
			s.renewDeadlineLocked()
		}
	} else {
		s.state = CompanionStateLaptopAmbient
		s.deadline = time.Time{}
	}
	return s.publishLocked(), true, wasPhone, len(s.unreadAgent) > 0
}

// ReleaseOnTurnEnd is the turn-end failsafe hook: delegates to ForceRelease so
// an unclosed phone_active or laptop_work lease settles cleanly per (1739).
func (s *CompanionPhoneStore) ReleaseOnTurnEnd(owner string) (CompanionPhoneSnapshot, bool) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return s.Snapshot(), false
	}
	snap, changed, _ := s.ForceRelease(owner)
	return snap, changed
}

// ExpireIfPastDeadline checks whether the active Embodiment Lease has passed
// its sliding deadline. While a delegation is in flight and hasLiveTier2Children
// is true, the deadline is renewed instead of expiring ((1748)). Returns
// (snap, leaseExpired, delegationExpired, hasUnread).
func (s *CompanionPhoneStore) ExpireIfPastDeadline(now time.Time, hasLiveTier2Children bool) (CompanionPhoneSnapshot, bool, bool, bool) {
	snap, leaseExpired, delegationExpired, _, hasUnread := s.expireIfPastDeadline(now, hasLiveTier2Children)
	return snap, leaseExpired, delegationExpired, hasUnread
}

// expireIfPastDeadline is ExpireIfPastDeadline that also reports whether the
// expired lease held the phone, so the daemon can broadcast phone_putdown.
// While the Messenger is open and a live holder keeps the phone in hand, the
// idle deadline slides instead of expiring: the companion stays on the phone
// as long as the user is looking at the conversation.
func (s *CompanionPhoneStore) expireIfPastDeadline(now time.Time, hasLiveTier2Children bool) (snap CompanionPhoneSnapshot, leaseExpired, delegationExpired, wasPhone, hasUnread bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.deadline.IsZero() || now.Before(s.deadline) {
		return s.snapshotLocked(), false, false, false, false
	}
	wasPhone = s.posture == CompanionPosturePhone || s.state == CompanionStatePhoneActive
	if s.delegationInFlight {
		if hasLiveTier2Children {
			s.deadline = now.Add(CompanionLeaseDelegationTimeout)
			return s.snapshotLocked(), false, false, false, false
		}
		s.delegationInFlight = false
		s.leaseOwner = ""
		s.wakeAcquire = false
		s.typing = false
		s.posture = CompanionPostureLaptop
		s.phoneFaceDown = false
		s.state = CompanionStateLaptopAmbient
		s.deadline = time.Time{}
		return s.publishLocked(), true, true, wasPhone, len(s.unreadAgent) > 0
	}
	if wasPhone && s.messengerOpenLocked(now) && s.holderIsLiveLocked() {
		s.deadline = now.Add(CompanionLeaseIdleTimeout)
		return s.snapshotLocked(), false, false, false, false
	}
	if wasPhone {
		s.appendSummaryLocked(summarizeLatestPhoneExchange(s.messages, CompanionPutdownNormal))
	}
	s.leaseOwner = ""
	s.wakeAcquire = false
	s.typing = false
	s.posture = CompanionPostureLaptop
	s.phoneFaceDown = false
	s.state = CompanionStateLaptopAmbient
	s.deadline = time.Time{}
	return s.publishLocked(), true, false, wasPhone, len(s.unreadAgent) > 0
}

// HoldForAct puts the phone in owner's hand for a ws/companion.act
// phone_pickup/phone_typing gesture, so the visual never shows a phone the
// lease does not hold. Unlike PhonePickup it leaves the unread inbox alone
// (the act carries no read). Reports false when another live session holds
// the lease; the caller then drops the gesture.
func (s *CompanionPhoneStore) HoldForAct(owner string) bool {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.leaseOwner != "" && s.leaseOwner != owner && s.holderIsLiveLocked() {
		return false
	}
	changed := s.posture != CompanionPosturePhone || s.state != CompanionStatePhoneActive || s.leaseOwner != owner || s.phoneFaceDown
	s.posture = CompanionPosturePhone
	s.state = CompanionStatePhoneActive
	s.leaseOwner = owner
	s.wakeAcquire = false
	s.phoneFaceDown = false
	s.renewDeadlineLocked()
	if changed {
		s.publishLocked()
	}
	return true
}

// MigrateLease moves an Embodiment Lease held by from to to, keeping posture,
// state, and deadline: a companion-body handoff swaps sessions without the
// phone visibly leaving the companion's hand. Reports whether it moved.
func (s *CompanionPhoneStore) MigrateLease(from, to string) bool {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || to == "" || from == to {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.leaseOwner != from {
		return false
	}
	s.leaseOwner = to
	s.publishLocked()
	return true
}

// RetainHoldOnTurnEnd keeps owner's phone in hand across a turn end while the
// Messenger is open: it renews the idle deadline and reports true when owner
// holds the phone and at least one Messenger client is open. The caller then
// skips the turn-end release.
func (s *CompanionPhoneStore) RetainHoldOnTurnEnd(owner string) bool {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.posture != CompanionPosturePhone || s.leaseOwner != owner || !s.messengerOpenLocked(s.clock()) {
		return false
	}
	s.typing = false
	s.renewDeadlineLocked()
	s.publishLocked()
	return true
}

// appendSummaryLocked appends one exchange line to the Tier-1 summary ring
// and records it to the history log.
func (s *CompanionPhoneStore) appendSummaryLocked(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	s.tier1Summary = appendBoundedSummary(s.tier1Summary, line, companionPhoneMaxSummaries)
	if s.persist != nil {
		s.persist(companionMessengerRecord{Type: companionRingSummary, Summary: line, MsgSeq: s.msgSeq, Turns: s.turns})
	}
}

func (s *CompanionPhoneStore) persistMessageLocked(msg CompanionPhoneMessage) {
	if s.persist != nil {
		m := msg
		s.persist(companionMessengerRecord{Type: companionRingMessage, Message: &m, MsgSeq: s.msgSeq, Turns: s.turns})
	}
}

// SetSleepy toggles between laptop_ambient and laptop_sleepy when the
// Embodiment Lease is free.
func (s *CompanionPhoneStore) SetSleepy(sleepy bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	hadOwner := s.leaseOwner != ""
	live := s.holderIsLiveLocked()
	cleared := hadOwner && !live
	if s.delegationInFlight || live || s.state == CompanionStatePhoneActive || s.state == CompanionStateLaptopWork {
		if cleared {
			s.publishLocked()
		}
		return false
	}
	want := CompanionStateLaptopAmbient
	if sleepy {
		want = CompanionStateLaptopSleepy
	}
	if s.state == want {
		if cleared {
			s.publishLocked()
		}
		return false
	}
	s.state = want
	s.publishLocked()
	return true
}

// MarkClientRead zeroes unreadClient when the user opens or views the popup.
func (s *CompanionPhoneStore) MarkClientRead() CompanionPhoneSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if s.unreadClient == 0 {
		return s.snapshotLocked()
	}
	s.unreadClient = 0
	return s.publishLocked()
}

// ResetSummary clears the Tier-1 backfeed summary ring and resets the rotation counter.
func (s *CompanionPhoneStore) ResetSummary() CompanionPhoneSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	s.tier1Summary = nil
	s.turns = 0
	if s.persist != nil {
		s.persist(companionMessengerRecord{Type: companionRingResetSummary, MsgSeq: s.msgSeq})
	}
	return s.publishLocked()
}

func recentPhoneMessages(msgs []CompanionPhoneMessage, limit int) []CompanionPhoneMessage {
	if len(msgs) <= limit {
		out := make([]CompanionPhoneMessage, len(msgs))
		copy(out, msgs)
		return out
	}
	out := make([]CompanionPhoneMessage, limit)
	copy(out, msgs[len(msgs)-limit:])
	return out
}

func summarizeLatestPhoneExchange(msgs []CompanionPhoneMessage, style string) string {
	if len(msgs) == 0 {
		return ""
	}
	var lastUser, lastCompanion string
	for i := len(msgs) - 1; i >= 0; i-- {
		if lastCompanion == "" && msgs[i].Sender == "companion" {
			lastCompanion = companionCut(msgs[i].Text, 64)
		} else if lastUser == "" && msgs[i].Sender == "user" {
			lastUser = companionCut(msgs[i].Text, 64)
		}
		if lastUser != "" && lastCompanion != "" {
			break
		}
	}
	tag := ""
	if style == CompanionPutdownFacedownMerong {
		tag = " [merong]"
	}
	switch {
	case lastUser != "" && lastCompanion != "":
		return fmt.Sprintf("User: %s -> Companion: %s%s", lastUser, lastCompanion, tag)
	case lastCompanion != "":
		return fmt.Sprintf("Companion: %s%s", lastCompanion, tag)
	case lastUser != "":
		return fmt.Sprintf("User: %s%s", lastUser, tag)
	default:
		return ""
	}
}

func companionPhoneToneToExpression(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "laugh", "happy", "smile", "cheer":
		return "happy"
	case "merong", "cheeky", "playful", "wink":
		return "merong"
	case "annoyed", "pout", "grumpy":
		return "annoyed"
	case "startled", "surprised", "oo":
		return "startled"
	case "sad", "cry", "sorry":
		return "cry"
	case "focused", "serious", "work":
		return "focused"
	case "sleepy", "tired":
		return "idle_doze"
	default:
		return ""
	}
}

package wsinbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// StagedMessage reserves one validated user send without creating a visible
// inbox entry. Admission and fallback share its original ID and chip times.
type StagedMessage struct {
	record  Record
	journal bool
	used    atomic.Bool
}

// VoiceInput and attachments (images, picks, consoles) are stageable:
// Entry.Text() synthesizes the voice wrapper later, so routed and declined
// sends keep the original fields and every attachment.
func stageableMessage(add Entry) bool {
	return add.User && !add.Interrupt && add.Command == nil && add.Cron == nil && !add.SystemNotice &&
		add.EventID == "" && add.SteeredFrom == ""
}

// StageMessage accepts validated composer input, attachments included.
// add.Routing is transient classifier input: Normalize drops it, so it is
// detached and reattached to the staged record. journal preserves
// the page's answer policy even for fields dropped during normalization.
func StageMessage(add Entry, now time.Time, journal bool) (*StagedMessage, error) {
	if !stageableMessage(add) {
		return nil, fmt.Errorf("%w: unsupported staged message", ErrInvalid)
	}
	record, err := prepareSend(add, now)
	if err != nil {
		return nil, err
	}
	// Normalize builds fresh slices but retains the browser's offset pointer.
	if add.UTCOffsetMinutes != nil {
		offset := *add.UTCOffsetMinutes
		record.Entry.UTCOffsetMinutes = &offset
	}
	record.Entry.Routing = cloneRouting(add.Routing)
	journal = journal || len(record.Entry.Chips)+len(record.Entry.Topics) != 0
	return &StagedMessage{record: record, journal: journal}, nil
}

// Entry detaches all mutable fields. A classifier can outlive its deadline
// and a declined admission must leave the original intact for publication.
func (m *StagedMessage) Entry() Entry {
	e := m.record.Entry
	e.Parts = slices.Clone(e.Parts)
	e.Chips = slices.Clone(e.Chips)
	e.Topics = slices.Clone(e.Topics)
	e.Mentions = slices.Clone(e.Mentions)
	e.CloseRequests = slices.Clone(e.CloseRequests)
	e.StagedActions = cloneStagedActions(e.StagedActions)
	e.Picks = slices.Clone(e.Picks)
	e.Images = slices.Clone(e.Images)
	e.ImageNums = slices.Clone(e.ImageNums)
	if e.Consoles != nil {
		consoles := make([]Console, len(e.Consoles))
		for i, c := range e.Consoles {
			c.Lines = slices.Clone(c.Lines)
			consoles[i] = c
		}
		e.Consoles = consoles
	}
	e.Routing = cloneRouting(e.Routing)
	if e.UTCOffsetMinutes != nil {
		offset := *e.UTCOffsetMinutes
		e.UTCOffsetMinutes = &offset
	}
	return e
}

func cloneRouting(in *RouterInput) *RouterInput {
	if in == nil {
		return nil
	}
	out := *in
	out.Attachments = slices.Clone(in.Attachments)
	return &out
}

// Journaled reports whether this send needs answer replay, including when
// normalization removed an empty answer from the original request.
func (m *StagedMessage) Journaled() bool { return m.journal }

// Commit transfers ownership once. A rejected route publishes the same
// record through Send's commit path. Answers always need journaled delivery.
func (m *StagedMessage) Commit(dir string, canSteer bool, admit func(Record) bool) (id string, routed bool, err error) {
	if m.journal {
		admit = nil
	}
	return m.CommitBoard(dir, canSteer, admit)
}

// CommitBoard also offers structured answers to a target that durably stages
// the original record and its answer journal before accepting ownership.
func (m *StagedMessage) CommitBoard(dir string, canSteer bool, admit func(Record) bool) (id string, routed bool, err error) {
	if m.record.Name == "" || !m.used.CompareAndSwap(false, true) {
		return "", false, ErrGone
	}
	record := m.record
	record.Entry.Steer = record.Entry.Steer && canSteer
	// A staged action takes effect only on a turn the Lead receives.
	if len(record.Entry.StagedActions) != 0 {
		admit = nil
	}
	// If normalization dropped every answer, the candidate no longer
	// carries the evidence for the journal decision. Fall back to Lead
	// with the original journal policy intact.
	if admit != nil && (!m.journal || len(record.Entry.Chips)+len(record.Entry.Topics) != 0) {
		candidate := record
		candidate.Entry = m.Entry()
		candidate.Entry.Steer = record.Entry.Steer
		if admit(candidate) {
			return record.ID(), true, nil
		}
	}
	if _, err := publishSend(dir, record, m.journal); err != nil {
		return "", false, err
	}
	return record.ID(), false, nil
}

// CommitLead publishes the staged record to the Lead inbox with a steer
// decision already made by the caller; no capability mask or admission
// applies. It transfers ownership once and keeps the journal policy, so
// answers stay replayable. routed is always false: nothing was admitted
// elsewhere.
func (m *StagedMessage) CommitLead(dir string, steer bool) (id string, routed bool, err error) {
	if m.record.Name == "" || !m.used.CompareAndSwap(false, true) {
		return "", false, ErrGone
	}
	record := m.record
	record.Entry.Steer = steer
	if _, err := publishSend(dir, record, m.journal); err != nil {
		return "", false, err
	}
	return record.ID(), false, nil
}

// RouterHandoffDefaultText stands in for a handoff the user sent without text.
const RouterHandoffDefaultText = "Follow up on this Explore response."

// SendRouterHandoff publishes a user send plus trusted server-built context.
// The context is appended to Parts after Normalize, so the user's own text
// keeps the maxTextBytes cap while the delivered entry may exceed it. The
// context is always a separate final Part after at least one user text
// Part (exactly one for a composer send): a handoff without text, even one
// carrying attachments or answers, gets RouterHandoffDefaultText as that
// Part. Steer and journal policy behave as in SendJournaled/Send.
func SendRouterHandoff(dir string, add Entry, now time.Time, journal bool, context string) (name string, merged bool, err error) {
	record, err := prepareSend(add, now)
	if errors.Is(err, ErrEmpty) && strings.TrimSpace(context) != "" {
		add.Parts = append(slices.Clone(add.Parts), RouterHandoffDefaultText)
		record, err = prepareSend(add, now)
	}
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(context) != "" {
		if len(record.Entry.Parts) == 0 {
			record.Entry.Parts = []string{RouterHandoffDefaultText}
		}
		record.Entry.Parts = append(slices.Clip(record.Entry.Parts), context)
	}
	journal = journal || len(record.Entry.Chips)+len(record.Entry.Topics) != 0
	name, err = publishSend(dir, record, journal)
	return name, false, err
}

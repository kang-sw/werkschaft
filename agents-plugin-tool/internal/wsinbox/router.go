package wsinbox

import (
	"fmt"
	"slices"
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

// VoiceInput alone is stageable: Entry.Text() synthesizes the voice
// wrapper later, so routed and declined sends keep the original fields.
func stageableMessage(add Entry) bool {
	return add.User && !add.Interrupt && add.Command == nil && add.Cron == nil && !add.SystemNotice &&
		add.EventID == "" && add.SteeredFrom == "" &&
		len(add.Images)+len(add.ImageNums)+len(add.Picks)+len(add.Consoles) == 0
}

// StageMessage accepts attachment-free composer input. journal preserves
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
	if e.UTCOffsetMinutes != nil {
		offset := *e.UTCOffsetMinutes
		e.UTCOffsetMinutes = &offset
	}
	return e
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

// Package wsmeeting batches memory-only meeting transcripts for idle lead turns.
package wsmeeting

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	SilenceGap       = 2500 * time.Millisecond
	BatchWindow      = 25 * time.Second
	DeliveryInterval = 15 * time.Second
	AlarmRecheck     = 2 * time.Second
	// Mirror the watcher's default budgets without coupling production packages.
	AlarmDebounce       = 8 * time.Second
	AlarmStage1Timeout  = 60 * time.Second
	AlarmGrace          = 5 * time.Second
	AlarmHoldLimit      = AlarmDebounce + AlarmStage1Timeout + AlarmGrace
	MaxUndeliveredBytes = 256 * 1024
)

var (
	ErrLeadBusy   = errors.New("meeting lead is busy")
	ErrTargetGone = errors.New("meeting target is gone")
)

type Segment struct {
	Speaker    string
	Start, End float64
	Text       string
}

type Options struct {
	Deliver      func(replyID, text string) error
	AlarmPending func(replyID string) bool
	OnTargetGone func(replyID string)
	Now          func() time.Time
	AfterFunc    func(time.Duration, func()) func()
	Log          io.Writer
}

type batch struct {
	number     int
	diarized   bool
	lines      []Segment
	start, end float64
}
type record struct {
	id, replyID       string
	open              *batch
	batches           []*batch
	count, utterances int
	lastSpeaker       string
	duration          float64
	ended             bool
	reason            string
	stopBoundary      func()
	boundarySeq       uint64
}
type conversation struct {
	records        []*record
	idle, inFlight bool
	epoch          uint64
	stop           func()
	timerSeq       uint64
	lastStart      time.Time
	started        bool
	holdUntil      time.Time
	holding        bool
	bytes, dropped int
}

// Hub owns transient queues only; no transcript or delivery state is persisted.
type Hub struct {
	mu            sync.Mutex
	opts          Options
	conversations map[string]*conversation
	meetings      map[string]*record
	notifications map[*struct{ id string }]func()
	closed        bool
}

func NewHub(o Options) *Hub {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.AfterFunc == nil {
		o.AfterFunc = func(d time.Duration, f func()) func() {
			t := time.AfterFunc(d, f)
			return func() { t.Stop() }
		}
	}
	return &Hub{opts: o, conversations: make(map[string]*conversation), meetings: make(map[string]*record), notifications: make(map[*struct{ id string }]func())}
}

// Begin queues behind every undrained record, including a stopped meeting.
func (h *Hub) Begin(replyID, meetingID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.meetings[meetingID] != nil {
		return
	}
	s := h.conversations[replyID]
	if s == nil {
		// The runner is the final idle authority, including before our first hook.
		s = &conversation{idle: true}
		h.conversations[replyID] = s
	}
	r := &record{id: meetingID, replyID: replyID}
	h.meetings[meetingID] = r
	s.records = append(s.records, r)
}

func (h *Hub) Append(meetingID string, segs []Segment, chunkEnd float64, diarized bool) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.meetings[meetingID]
	if h.closed || r == nil {
		return 0
	}
	if r.ended {
		return r.utterances
	}
	cancelBoundary(r)
	s := h.conversations[r.replyID]
	if chunkEnd > r.duration {
		r.duration = chunkEnd
	}
	for _, seg := range segs {
		if seg.Text == "" {
			continue
		}
		if r.utterances == 0 || r.lastSpeaker != seg.Speaker {
			r.utterances++
		}
		r.lastSpeaker = seg.Speaker
		if r.open != nil && (seg.Start-r.open.end >= SilenceGap.Seconds() || seg.Start-r.open.start >= BatchWindow.Seconds()) {
			closeBatch(r)
		}
		if r.open == nil {
			r.open = &batch{number: r.count + 1, diarized: diarized, start: seg.Start, end: seg.End}
		}
		b := r.open
		b.diarized = b.diarized && diarized
		n := len(b.lines)
		if n > 0 && b.lines[n-1].Speaker == seg.Speaker {
			old := &b.lines[n-1]
			s.bytes -= lineBytes(*old)
			old.Text += " " + seg.Text
			if seg.End > old.End {
				old.End = seg.End
			}
			s.bytes += lineBytes(*old)
		} else {
			b.lines = append(b.lines, seg)
			s.bytes += lineBytes(seg)
		}
		if seg.End > b.end {
			b.end = seg.End
		}
		if b.end-b.start >= BatchWindow.Seconds() {
			closeBatch(r)
		}
		h.trim(s)
	}
	if r.open != nil && (chunkEnd-r.open.end >= SilenceGap.Seconds() || chunkEnd-r.open.start >= BatchWindow.Seconds()) {
		closeBatch(r)
	}
	if r.open != nil {
		// Capture seals at 1 s silence and sends nothing during continued
		// silence. Finish the unobserved silence budget on the wall clock.
		trailing := chunkEnd - r.open.end
		if trailing < 0 {
			trailing = 0
		}
		delay := SilenceGap - time.Duration(trailing*float64(time.Second))
		seq := r.boundarySeq
		r.stopBoundary = h.opts.AfterFunc(delay, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.closed || h.meetings[meetingID] != r || r.ended || r.boundarySeq != seq {
				return
			}
			r.stopBoundary = nil
			closeBatch(r)
			// Keep delivery deferred and subject to idle/cooldown/alarm gates.
			h.schedule(r.replyID, s, 0)
		})
	}
	h.schedule(r.replyID, s, 0)
	return r.utterances
}

func cancelBoundary(r *record) {
	r.boundarySeq++
	if r.stopBoundary != nil {
		r.stopBoundary()
		r.stopBoundary = nil
	}
}

func closeBatch(r *record) {
	cancelBoundary(r)
	if r.open == nil {
		return
	}
	r.count++
	if len(r.open.lines) > 0 {
		r.batches = append(r.batches, r.open)
	}
	r.open = nil
}

func (h *Hub) End(meetingID, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.meetings[meetingID]
	if h.closed || r == nil || r.ended {
		return
	}
	closeBatch(r)
	r.ended, r.reason = true, reason
	h.schedule(r.replyID, h.conversations[r.replyID], 0)
}

// OnLeadIdle must return to the runner loop before Deliver can enter c.do.
func (h *Hub) OnLeadIdle(replyID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.conversations[replyID]; !h.closed && s != nil {
		s.idle = true
		s.epoch++
		h.schedule(replyID, s, 0)
	}
}

func (h *Hub) pending(s *conversation) bool {
	for _, r := range s.records {
		if len(r.batches) > 0 || r.ended {
			return true
		}
		// An open record is a FIFO barrier for subsequent records.
		if !r.ended {
			return false
		}
	}
	return false
}

// schedule keeps one one-shot timer per conversation, including cooldowns.
func (h *Hub) schedule(id string, s *conversation, delay time.Duration) {
	if h.closed || !s.idle || s.inFlight || s.stop != nil || !h.pending(s) {
		return
	}
	if s.started {
		if left := s.lastStart.Add(DeliveryInterval).Sub(h.opts.Now()); left > delay {
			delay = left
		}
	}
	s.timerSeq++
	seq := s.timerSeq
	s.stop = h.opts.AfterFunc(delay, func() { h.attempt(id, s, seq) })
}

func (h *Hub) attempt(id string, s *conversation, seq uint64) {
	h.mu.Lock()
	if h.closed || h.conversations[id] != s || s.timerSeq != seq {
		h.mu.Unlock()
		return
	}
	s.stop = nil
	if !s.idle || s.inFlight || !h.pending(s) {
		h.mu.Unlock()
		return
	}
	now := h.opts.Now()
	if s.started && now.Before(s.lastStart.Add(DeliveryInterval)) {
		h.schedule(id, s, 0)
		h.mu.Unlock()
		return
	}
	// Reserve the attempt while calling the owner's predicate outside our lock.
	s.inFlight = true
	epoch := s.epoch
	h.mu.Unlock()
	pending := h.opts.AlarmPending != nil && h.opts.AlarmPending(id)
	h.mu.Lock()
	if h.closed || h.conversations[id] != s {
		h.mu.Unlock()
		return
	}
	now = h.opts.Now()
	if pending {
		if !s.holding {
			s.holding = true
			s.holdUntil = now.Add(AlarmHoldLimit)
		}
		if now.Before(s.holdUntil) {
			delay := AlarmRecheck
			if left := s.holdUntil.Sub(now); left < delay {
				delay = left
			}
			s.inFlight = false
			h.schedule(id, s, delay)
			h.mu.Unlock()
			return
		}
	}
	text, sent := render(s)
	dropped := s.dropped
	s.idle = false
	h.mu.Unlock()

	err := ErrLeadBusy
	start := h.opts.Now()
	if h.opts.Deliver != nil {
		err = h.opts.Deliver(id, text)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.conversations[id] != s {
		return
	}
	s.inFlight = false
	switch err {
	case nil:
		s.started, s.lastStart = true, start
		s.holding = false
		s.dropped -= dropped
		h.consume(s, sent)
		// A newer idle observation may have arrived before Deliver returned.
		h.schedule(id, s, 0)
	case ErrTargetGone:
		h.discard(id, s, "target gone")
		h.notifyGone(id)
	default:
		// No retry timer after a busy refusal. A newer idle observation is valid.
		if s.epoch != epoch {
			s.idle = true
			h.schedule(id, s, 0)
		}
	}
}

func (h *Hub) OnLeadClosed(replyID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if s := h.conversations[replyID]; s != nil {
		h.discard(replyID, s, "lead closed")
	}
	h.notifyGone(replyID)
}

func (h *Hub) discard(id string, s *conversation, reason string) {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	for _, r := range s.records {
		cancelBoundary(r)
		delete(h.meetings, r.id)
	}
	delete(h.conversations, id)
	if h.opts.Log != nil {
		fmt.Fprintf(h.opts.Log, "meeting: discarded undelivered queue for %q (%s)\n", id, reason)
	}
}

// Lifecycle hooks can run on the runner loop, so owner cleanup is deferred too.
func (h *Hub) notifyGone(id string) {
	if h.opts.OnTargetGone == nil {
		return
	}
	key := &struct{ id string }{id}
	h.notifications[key] = h.opts.AfterFunc(0, func() {
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return
		}
		delete(h.notifications, key)
		h.mu.Unlock()
		h.opts.OnTargetGone(id)
	})
}

// Close cancels timers and releases all retained transcript memory.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, s := range h.conversations {
		if s.stop != nil {
			s.stop()
		}
		for _, r := range s.records {
			cancelBoundary(r)
		}
	}
	for _, stop := range h.notifications {
		stop()
	}
	h.conversations = make(map[string]*conversation)
	h.meetings = make(map[string]*record)
	h.notifications = make(map[*struct{ id string }]func())
}

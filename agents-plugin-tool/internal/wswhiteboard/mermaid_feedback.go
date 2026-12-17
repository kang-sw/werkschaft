package wswhiteboard

import (
	"container/heap"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	mermaidFeedbackCap       = 256
	mermaidFeedbackTTL       = 10 * time.Minute
	renderFeedbackSessionCap = 32
)

type feedbackQueue struct {
	session string
	mermaid bool
}

type feedbackKey struct {
	feedbackQueue
	panel, entry, kind, cause string
	view, chart               int
}

type mermaidFeedback struct {
	feedbackKey
	message  string
	at       time.Time
	reported bool
	slot     int
	order    uint64
}

// Each entry belongs to a session FIFO and the global expiry heap. The heap
// slot lets a busy session evict its own oldest report without a global scan.
type feedbackHeap []*mermaidFeedback

func (h feedbackHeap) Len() int           { return len(h) }
func (h feedbackHeap) Less(i, j int) bool { return h[i].order < h[j].order }
func (h feedbackHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].slot, h[j].slot = i, j
}
func (h *feedbackHeap) Push(x any) {
	e := x.(*mermaidFeedback)
	e.slot = len(*h)
	*h = append(*h, e)
}
func (h *feedbackHeap) Pop() any {
	last := len(*h) - 1
	e := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	return e
}

type mermaidFeedbackStore struct {
	mu      sync.Mutex
	entries feedbackHeap
	queues  map[feedbackQueue][]*mermaidFeedback
	seen    map[feedbackKey]bool
	order   uint64
}

var browserMermaidFeedback mermaidFeedbackStore

// RecordMermaidError deduplicates immutable diagram versions by entry, even
// after delivery. Browser diagnostics are advisory and never persisted.
func RecordMermaidError(session, panel, entry, message string) {
	browserMermaidFeedback.record(session, panel, entry, message, time.Now())
}

func (s *mermaidFeedbackStore) record(session, panel, entry, message string, now time.Time) {
	s.add(feedbackKey{
		feedbackQueue: feedbackQueue{session: session, mermaid: true},
		panel:         panel, entry: entry,
	}, message, now)
}

// ValidRenderLocation checks the one-based browser ordinals. Only charts
// have a chart ordinal.
func ValidRenderLocation(kind string, view, chart int) bool {
	const maxIndex = 1_000_000
	return view >= 1 && view <= maxIndex &&
		(kind == "view" && chart == 0 || kind == "chart" && chart >= 1 && chart <= maxIndex)
}

// RecordRenderError retains distinct chart and view failures within an entry.
func RecordRenderError(session, panel, entry, kind string, view, chart int, message string) {
	if !ValidRenderLocation(kind, view, chart) {
		return
	}
	browserMermaidFeedback.add(feedbackKey{
		feedbackQueue: feedbackQueue{session: session},
		panel:         panel, entry: entry, kind: kind, view: view, chart: chart,
	}, message, time.Now())
}

func (s *mermaidFeedbackStore) add(key feedbackKey, message string, now time.Time) {
	message = conciseMermaidError(message)
	if key.session == "" || key.panel == "" || key.entry == "" || message == "" {
		return
	}
	// Keep only the clipped text, even if the original included a large stack.
	message = strings.Clone(message)
	if !key.mermaid {
		key.cause = message
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	if s.seen[key] {
		return
	}
	if s.queues == nil {
		s.queues = make(map[feedbackQueue][]*mermaidFeedback)
		s.seen = make(map[feedbackKey]bool)
	}
	q := s.queues[key.feedbackQueue]
	if !key.mermaid && len(q) >= renderFeedbackSessionCap {
		s.evict(q[0])
	} else if len(s.entries) >= mermaidFeedbackCap {
		s.evict(s.entries[0])
	}
	s.order++
	e := &mermaidFeedback{feedbackKey: key, message: message, at: now, order: s.order}
	s.seen[key] = true
	heap.Push(&s.entries, e)
	s.queues[e.feedbackQueue] = append(s.queues[e.feedbackQueue], e)
}

func (s *mermaidFeedbackStore) evict(e *mermaidFeedback) {
	heap.Remove(&s.entries, e.slot)
	delete(s.seen, e.feedbackKey)
	q := s.queues[e.feedbackQueue]
	q[0] = nil
	if len(q) == 1 {
		delete(s.queues, e.feedbackQueue)
	} else {
		s.queues[e.feedbackQueue] = q[1:]
	}
}

func (s *mermaidFeedbackStore) prune(now time.Time) {
	for len(s.entries) > 0 && now.Sub(s.entries[0].at) >= mermaidFeedbackTTL {
		s.evict(s.entries[0])
	}
}

func conciseMermaidError(message string) string {
	if i := strings.IndexAny(message, "\r\n\u0085\u2028\u2029"); i >= 0 {
		message = message[:i]
	}
	message = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message))
	if len(message) > 240 {
		message = message[:240]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	return message
}

// TakeMermaidErrors reports only pending Mermaid errors for this session.
func TakeMermaidErrors(session string) []string {
	return browserMermaidFeedback.take(session, time.Now())
}

func (s *mermaidFeedbackStore) take(session string, now time.Time) []string {
	return s.drain(session, now, false)
}

// TakeRenderErrors reports all pending browser errors for this session once.
func TakeRenderErrors(session string) []string {
	return browserMermaidFeedback.drain(session, time.Now(), true)
}

func (s *mermaidFeedbackStore) drain(session string, now time.Time, all bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
	var result []string
	for _, e := range s.queues[feedbackQueue{session: session, mermaid: true}] {
		if !e.reported {
			result = append(result, fmt.Sprintf("Mermaid %s (%s) failed in the browser: %s; correct the diagram in a new panel version.", e.panel, e.entry, e.message))
			e.reported = true
		}
	}
	if all {
		for _, e := range s.queues[feedbackQueue{session: session}] {
			if e.reported {
				continue
			}
			location := fmt.Sprintf("%s (%s), view %d", e.panel, e.entry, e.view)
			fix := "Correct the <ws:view> markup"
			if e.kind == "chart" {
				location += fmt.Sprintf(", chart %d", e.chart)
				fix = "Correct the <v:chart> Vega-Lite specification"
			}
			result = append(result, fmt.Sprintf("%s failed in the browser: %s. %s in a new panel version.", location, e.message, fix))
			e.reported = true
		}
	}
	return result
}

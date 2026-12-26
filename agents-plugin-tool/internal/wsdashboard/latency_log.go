// latency_log.go holds the daemon-global slow dashboard HTTP request ring
// (the "Server" tab of the dashboard Latency Log) and its snapshot/clear
// route contract. The timing middleware that feeds it lives in
// latency_log_middleware.go.
package wsdashboard

import (
	"net/http"
	"sync"
	"time"
)

// ServerLatencyLogPath serves the daemon-global slow short dashboard HTTP
// request ring: GET/HEAD return a newest-first snapshot
// (serverLatencySnapshot), DELETE clears the ring (serverLatencyClearResult).
// Local viewers only; it rides the normal accessGuard localhost cookie (never
// accessExempt), and the route itself is never recorded into the ring.
const ServerLatencyLogPath = "/api/self/latency-log"

const (
	// serverLatencyThreshold is the inclusive end-to-end handler duration at
	// which a completed eligible request is recorded (399ms skipped, 400ms kept).
	serverLatencyThreshold = 400 * time.Millisecond
	// serverLatencyCapacity bounds the ring; older entries are overwritten.
	serverLatencyCapacity = 10
)

// serverLatencyEntry is one recorded slow request. It carries sanitized
// metadata only: Route is an allowlist-normalized template (registered mux
// pattern or fixed sub-route template such as "/s/{session}/fragment", unknown
// prefix tails collapsed to "<pattern>*"), never a raw path segment, query
// string, header, cookie, token, or body. SessionLabel is a best-effort
// display label resolved only on the slow path for /s/<validReplyID>/...
// requests; it is empty when unresolvable and never falls back to the raw ID.
// Phases holds Server-Timing names and milliseconds, never descriptions; the
// audit counters are numeric totals over the request's audit reads.
type serverLatencyEntry struct {
	Route        string `json:"route"`
	Method       string `json:"method"`
	Status       int    `json:"status"`
	DurationMS   int64  `json:"duration_ms"`
	CompletedAt  string `json:"completed_at"` // RFC 3339 with milliseconds, UTC
	CompletedMS  int64  `json:"completed_at_ms"`
	SessionLabel string `json:"session_label,omitempty"`

	QueueWaitMS     int64 `json:"queue_wait_ms,omitempty"`
	Attempts        int   `json:"attempts,omitempty"`
	SegmentsVisited int   `json:"segments_visited,omitempty"`
	ArchivesOpened  int   `json:"archives_opened,omitempty"`
	BytesInflated   int64 `json:"bytes_inflated,omitempty"`
	// Phases is never written after the entry is recorded: snapshots share it.
	Phases map[string]float64 `json:"phases,omitempty"`
}

// serverLatencySnapshot is the GET body of ServerLatencyLogPath. Entries are
// newest first and never exceed Capacity; an empty ring yields an empty
// (non-null) array.
type serverLatencySnapshot struct {
	ThresholdMS int64                `json:"threshold_ms"`
	Capacity    int                  `json:"capacity"`
	Entries     []serverLatencyEntry `json:"entries"`
}

// serverLatencyClearResult is the DELETE body of ServerLatencyLogPath.
type serverLatencyClearResult struct {
	OK      bool `json:"ok"`
	Removed int  `json:"removed"`
}

// serverLatencyRing is the fixed 10-slot daemon-RAM ring. Its zero value is
// ready to use, so Daemon embeds it by value and no caller nil-checks it. The
// mutex is taken only on the slow (>= threshold) path and by the route.
type serverLatencyRing struct {
	// now is the clock seam the timing middleware reads at request start and
	// completion; nil means time.Now. Tests set it before serving.
	now func() time.Time

	mu      sync.Mutex
	entries [serverLatencyCapacity]serverLatencyEntry
	next    int // slot the next record overwrites
	count   int // filled slots, at most serverLatencyCapacity
}

func (l *serverLatencyRing) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// record stores e, overwriting the oldest entry once the ring is full.
func (l *serverLatencyRing) record(e serverLatencyEntry) {
	l.mu.Lock()
	l.entries[l.next] = e
	l.next = (l.next + 1) % serverLatencyCapacity
	if l.count < serverLatencyCapacity {
		l.count++
	}
	l.mu.Unlock()
}

// Snapshot returns the recorded entries newest first; never nil.
func (l *serverLatencyRing) Snapshot() []serverLatencyEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]serverLatencyEntry, 0, l.count)
	for i := 1; i <= l.count; i++ {
		out = append(out, l.entries[(l.next-i+serverLatencyCapacity)%serverLatencyCapacity])
	}
	return out
}

// Clear empties the ring and returns how many entries it removed.
func (l *serverLatencyRing) Clear() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := l.count
	l.entries = [serverLatencyCapacity]serverLatencyEntry{}
	l.next, l.count = 0, 0
	return removed
}

// handleServerLatencyLog serves ServerLatencyLogPath. accessGuard already
// required the localhost cookie (or LAN credential) and denied non-local
// viewers early; the handler repeats the localViewer check so the contract
// holds on its own.
func (d *Daemon) handleServerLatencyLog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !localViewer(r) {
		lockError(w, http.StatusForbidden, "forbidden", "")
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if crossSiteFetch(r) || (r.Header.Get("Origin") != "" && !sameOrigin(r)) {
			lockError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			return
		}
		writeJSON(w, http.StatusOK, serverLatencySnapshot{
			ThresholdMS: serverLatencyThreshold.Milliseconds(),
			Capacity:    serverLatencyCapacity,
			Entries:     d.latencyLog.Snapshot(),
		})
	case http.MethodDelete:
		if _, own := TrustedWrite(r); !own || crossSiteFetch(r) {
			lockError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		writeJSON(w, http.StatusOK, serverLatencyClearResult{OK: true, Removed: d.latencyLog.Clear()})
	default:
		w.Header().Set("Allow", "GET, HEAD, DELETE")
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
	}
}

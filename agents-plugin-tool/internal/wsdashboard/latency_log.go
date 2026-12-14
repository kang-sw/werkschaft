// latency_log.go holds the daemon-global slow dashboard HTTP request ring
// (the "Server" tab of the dashboard Latency Log) and its snapshot/clear
// route contract.
package wsdashboard

import "time"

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
type serverLatencyEntry struct {
	Route        string `json:"route"`
	Method       string `json:"method"`
	Status       int    `json:"status"`
	DurationMS   int64  `json:"duration_ms"`
	CompletedAt  string `json:"completed_at"` // RFC 3339 with milliseconds, UTC
	CompletedMS  int64  `json:"completed_at_ms"`
	SessionLabel string `json:"session_label,omitempty"`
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

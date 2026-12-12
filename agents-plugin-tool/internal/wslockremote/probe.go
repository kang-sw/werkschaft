package wslockremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
)

// ValidateProbeTimeoutSec accepts an optional caller deadline; probes do not
// inherit build-profile timeouts.
func ValidateProbeTimeoutSec(sec int64) error {
	if sec < 0 || sec > math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("probe timeout_sec must be between 0 and %d", math.MaxInt64/int64(time.Second))
	}
	return nil
}

// ProbeResult is additive telemetry, independent of lock slot/queue metadata.
// CPU budget trips and accounting failures use the existing fenced outcome so
// old outcome readers work. CircuitBreaker distinguishes exceeded CPU budget
// from unavailable accounting; CPU measurements are present only for trips.
type ProbeResult struct {
	Outcome        string  `json:"outcome"`
	Code           int     `json:"exit_code"`
	CircuitBreaker string  `json:"circuit_breaker,omitempty"`
	CPUPercent     float64 `json:"cpu_percent,omitempty"`
	WindowSec      float64 `json:"window_sec,omitempty"`
	ElapsedMs      int64   `json:"elapsed_ms,omitempty"`
	GuardReason    string  `json:"guard_reason,omitempty"`
	GuardProcess   string  `json:"guard_process,omitempty"`
}

func probeResultMarker(id string) string { return "ws-mcp probe[" + id + "]: result=" }

// FormatProbeResult is written after joined payload output, in one write.
func FormatProbeResult(id string, result ProbeResult) string {
	raw, err := json.Marshal(result)
	if err != nil {
		return ""
	}
	return probeResultMarker(id) + string(raw) + "\n"
}

// ParseProbeResult accepts the last complete matching result only when its exit
// agrees with the holder's recorded exit. Payload lines cannot replace it later.
func ParseProbeResult(tail []byte, id string, exit int) (ProbeResult, bool) {
	var result ProbeResult
	if id == "" {
		return result, false
	}
	marker := []byte(probeResultMarker(id))
	at := bytes.LastIndex(tail, marker)
	if at < 0 {
		return result, false
	}
	raw := tail[at+len(marker):]
	if end := bytes.IndexByte(raw, '\n'); end >= 0 {
		raw = raw[:end]
	}
	if json.Unmarshal(raw, &result) != nil || result.Code != exit || !wslock.ValidOutcome(result.Outcome) {
		return ProbeResult{}, false
	}
	return result, true
}

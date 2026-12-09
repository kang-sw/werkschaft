package wslock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Attempt outcomes reported by a lock controller and recorded by the daemon.
// A payload that itself exits TimeoutExitCode before its deadline is OutcomeFail;
// only the controller's own deadline produces OutcomeTimeout.
const (
	OutcomeReleased  = "released"
	OutcomePass      = "pass"
	OutcomeFail      = "fail"
	OutcomeTimeout   = "timeout"
	OutcomeFenced    = "fenced"
	OutcomeStopped   = "stopped"
	OutcomeCancelled = "cancelled"
)

// TimeoutExitCode is the controller's exit code when the payload deadline fires.
const TimeoutExitCode = 124

// GuardBlockedExitCode and GuardTerminatedExitCode report declarative
// guard_processes rejections without inventing new ValidOutcome values (T0).
const (
	GuardBlockedExitCode    = 75
	GuardTerminatedExitCode = 76

	// GuardReasonBlocked and GuardReasonTerminated are machine-readable guard
	// causes carried in additive notice, wake, and history Reason fields.
	GuardReasonBlocked    = "guard_blocked"
	GuardReasonTerminated = "guard_terminated"
)

// MaxTimeoutSec bounds an invocation or profile timeout (7 days). Zero means none.
const MaxTimeoutSec = 604800

// Fetch states for a remote attempt's declared fetch paths.
const (
	FetchOK      = "ok"
	FetchPartial = "partial"
	FetchFailed  = "failed"
	FetchSkipped = "skipped"
)

// FetchStatus reports remote fetch_paths retrieval next to the command's exit
// code. A missing declared path makes the state partial, never failed.
type FetchStatus struct {
	Dest    string   `json:"dest,omitempty"`
	State   string   `json:"state"`
	Fetched []string `json:"fetched"`
	Missing []string `json:"missing"`
	Error   string   `json:"error,omitempty"`
}

// ValidateTimeoutSec accepts 0 (no timeout) through MaxTimeoutSec.
func ValidateTimeoutSec(sec int64) error {
	if sec < 0 || sec > MaxTimeoutSec {
		return fmt.Errorf("timeout_sec must be between 0 and %d", MaxTimeoutSec)
	}
	return nil
}

// ValidOutcome reports whether o is a recognized attempt outcome.
func ValidOutcome(o string) bool {
	return OutcomeRank(o) > 0
}

// OutcomeRank orders outcomes for one attempt: timeout and fenced outrank
// stopped and cancelled, which outrank the exit-code-derived pass and fail.
// Released is neutral and below all controller evidence. Unknown or empty outcomes rank 0.
func OutcomeRank(o string) int {
	switch o {
	case OutcomeReleased:
		return 1
	case OutcomeTimeout, OutcomeFenced:
		return 4
	case OutcomeStopped, OutcomeCancelled:
		return 3
	case OutcomePass, OutcomeFail:
		return 2
	}
	return 0
}

// MergeOutcome returns the higher-precedence outcome; a tie keeps current.
func MergeOutcome(current, next string) string {
	if OutcomeRank(next) > OutcomeRank(current) {
		return next
	}
	return current
}

// OutcomeFromExit derives pass or fail from a payload exit code.
func OutcomeFromExit(code int) string {
	if code == 0 {
		return OutcomePass
	}
	return OutcomeFail
}

func resultMarker(domain, key string) string {
	return "ws-mcp lock[" + domain + "]: " + key + "="
}

// FormatResult renders the controller's final stderr status: an optional
// fetch line followed by the trailer `ws-mcp lock[<domain>]: outcome=<o> exit=<n>`.
// Callers write the returned string in one write as the last stderr output.
func FormatResult(domain, outcome string, exit int, fetch *FetchStatus) string {
	var b strings.Builder
	if fetch != nil {
		f := *fetch
		if f.Fetched == nil {
			f.Fetched = []string{}
		}
		if f.Missing == nil {
			f.Missing = []string{}
		}
		raw, err := json.Marshal(f)
		if err == nil {
			b.WriteString(resultMarker(domain, "fetch"))
			b.Write(raw)
			b.WriteByte('\n')
		}
	}
	b.WriteString(resultMarker(domain, "outcome"))
	b.WriteString(outcome)
	b.WriteString(" exit=")
	b.WriteString(strconv.Itoa(exit))
	b.WriteByte('\n')
	return b.String()
}

// ParseResult finds the last well-formed trailer for domain in an output tail.
// The trailer may follow a partial payload line and may be followed by late
// payload lines. It is accepted only when its exit equals the recorded exit;
// a mismatch rejects the result without falling back to an earlier trailer.
// The fetch status is the last fetch line for domain preceding that trailer.
func ParseResult(tail []byte, domain string, exit int) (outcome string, fetch *FetchStatus, ok bool) {
	if domain == "" {
		return "", nil, false
	}
	marker := []byte(resultMarker(domain, "outcome"))
	end := len(tail)
	for end > 0 {
		at := bytes.LastIndex(tail[:end], marker)
		if at < 0 {
			return "", nil, false
		}
		end = at
		o, code, good := parseTrailerRest(lineRest(tail[at+len(marker):]))
		if !good {
			continue
		}
		if code != exit {
			return "", nil, false
		}
		return o, parseFetchBefore(tail[:at], domain), true
	}
	return "", nil, false
}

func lineRest(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSuffix(string(b), "\r")
}

func parseTrailerRest(rest string) (string, int, bool) {
	o, n, found := strings.Cut(rest, " exit=")
	if !found || !ValidOutcome(o) {
		return "", 0, false
	}
	code, err := strconv.Atoi(n)
	if err != nil {
		return "", 0, false
	}
	return o, code, true
}

func parseFetchBefore(b []byte, domain string) *FetchStatus {
	marker := []byte(resultMarker(domain, "fetch"))
	at := bytes.LastIndex(b, marker)
	if at < 0 {
		return nil
	}
	var fs FetchStatus
	if err := json.Unmarshal([]byte(lineRest(b[at+len(marker):])), &fs); err != nil || fs.State == "" {
		return nil
	}
	return &fs
}

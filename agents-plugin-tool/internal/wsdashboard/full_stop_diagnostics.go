// full_stop_diagnostics.go projects full-stop remaining entries into
// bounded, allowlisted log records. The HTTP wire answer is unchanged:
// projection happens only for the daemon log, and only values that match a
// known safe format or a known safe error template are kept. Anything else
// is omitted (identity-like fields) or replaced with a redacted
// classification (the error), never copied as free text. The holder's
// Session blob is never read here.
package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// fullStopDiagnosticMaxItems bounds the remaining-item records one full
// stop writes to the log; the aggregate summary after them reports how
// many of the total were omitted.
const fullStopDiagnosticMaxItems = 1000

// fullStopDiagnosticMaxString bounds every projected string, in runes.
const fullStopDiagnosticMaxString = 512

// fullStopErrorRedacted stands in for a stop failure whose text matches no
// known safe template, so the record still says the item failed without
// copying arbitrary (possibly secret-bearing) prose into the log.
const fullStopErrorRedacted = "error_redacted"

// fullStopRemoteCleanupUnrecorded is the log value for a remote-shaped
// remaining entry whose cleanup state is empty or not an allowlisted proof
// value, so an absent proof reads as an explicit unrecorded state rather
// than a silently omitted field.
const fullStopRemoteCleanupUnrecorded = "unrecorded"

// fullStopRemainingDiagnostic is one projected remaining entry. Field
// order is the log record's key order; a zero value means the wire value
// was absent or failed its format check and is omitted.
type fullStopRemainingDiagnostic struct {
	ID         string `json:"id,omitempty"`
	PID        int    `json:"pid,omitempty"`
	Attached   bool   `json:"attached"`
	Cause      string `json:"cause,omitempty"`
	LockDomain string `json:"lock_domain,omitempty"`
	// LockProfile is the validated remote profile token, and
	// RemoteCleanupState is an allowlisted proof value or the explicit
	// unrecorded marker for remote-shaped entries. Both are omitted for
	// non-remote failures.
	LockProfile              string `json:"lock_profile,omitempty"`
	RemoteCleanupState       string `json:"remote_cleanup_state,omitempty"`
	RemoteUnverifiedTerminal bool   `json:"remote_unverified_terminal,omitempty"`
	Error                    string `json:"error,omitempty"`
}

// projectFullStopRemaining copies only the allowlisted fields of failure,
// each through its value-level format check. Session and every other Info
// field are deliberately never consulted.
func projectFullStopRemaining(failure wsholder.StopFailure) fullStopRemainingDiagnostic {
	d := fullStopRemainingDiagnostic{
		ID:         boundFullStopDiagnostic(safeFullStopID(failure.ID)),
		Attached:   failure.Attached,
		Cause:      safeFullStopCause(failure.Cause),
		LockDomain: boundFullStopDiagnostic(safeFullStopLockDomain(failure.LockDomain)),
		Error:      safeFullStopError(failure.Error),
	}
	if profile := safeFullStopLockProfile(failure.LockProfile); profile != "" {
		d.LockProfile = boundFullStopDiagnostic(profile)
	}
	d.RemoteCleanupState = safeFullStopRemoteCleanupState(failure)
	if failure.RemoteUnverifiedTerminal && d.LockProfile != "" && d.LockDomain != "" &&
		d.RemoteCleanupState == fullStopRemoteCleanupUnrecorded {
		d.RemoteUnverifiedTerminal = true
	}
	if failure.PID > 0 {
		d.PID = failure.PID
	}
	return d
}

// safeFullStopLockProfile keeps a remote profile only when it is a valid
// safe profile token (wslockremote.ValidateProfileName). Anything else -
// endpoints, credentials, free text, the reserved local name - is omitted.
func safeFullStopLockProfile(profile string) string {
	if wslockremote.ValidateProfileName(profile) == nil {
		return profile
	}
	return ""
}

// safeFullStopRemoteCleanupState projects the cleanup proof allowlist:
// acked and never_started pass through, and a remote-shaped entry (a lock
// profile or the unverified-terminal marker is present) with any other
// value - including empty - reads as unrecorded. Non-remote failures omit
// the field. The raw value is never copied unless it is allowlisted.
func safeFullStopRemoteCleanupState(failure wsholder.StopFailure) string {
	switch failure.RemoteCleanupState {
	case "acked", "never_started":
		return failure.RemoteCleanupState
	}
	if failure.LockProfile != "" || failure.RemoteUnverifiedTerminal {
		return fullStopRemoteCleanupUnrecorded
	}
	return ""
}

// logFullStopRemaining writes up to fullStopDiagnosticMaxItems structured
// records (one JSON object per line) and then the aggregate summary, so
// the counts survive even when later log output rotates the earlier
// lines away. The caller keeps the same stopped/total numbers the wire
// answer carries.
func logFullStopRemaining(log io.Writer, stopped int, remaining []wsholder.StopFailure) {
	if log == nil {
		return
	}
	total := len(remaining)
	logged := min(total, fullStopDiagnosticMaxItems)
	var b strings.Builder
	if logged > 0 {
		b.Grow(logged * 128)
	}
	for i := 0; i < logged; i++ {
		line, err := json.Marshal(projectFullStopRemaining(remaining[i]))
		if err != nil {
			// Unreachable for this struct (plain strings, an int and a
			// bool); keep the record count honest with a bare record.
			line = []byte(`{"attached":false}`)
		}
		fmt.Fprintf(&b, "dashboard: full stop remaining %s\n", line)
	}
	fmt.Fprintf(&b, "dashboard: full stop incomplete: %d session(s) stopped, %d remain (total=%d logged=%d omitted=%d); the daemon keeps running\n",
		stopped, total, total, logged, total-logged)
	_, _ = io.WriteString(log, b.String())
}

// safeFullStopID recognizes the identities StopAll actually reports:
// a legacy process holder id (wsholder.ValidID), a mapped Go-child
// holder id (gc-/gp-/gs-), a hosted exec id (exec_<word>-<word>-<word>
// or the legacy exec-<unixMilli>-<16hex>), or a durable holder id,
// whose suffix is a session reply id (ValidReplyID). Anything else --
// an endpoint, a credential, free text -- is omitted rather than
// logged.
func safeFullStopID(id string) string {
	if wsholder.ValidID(id) || isFullStopExecID(id) {
		return id
	}
	for _, prefix := range []string{"gc-", "gp-", "gs-"} {
		if rest, ok := strings.CutPrefix(id, prefix); ok && isFullStopSafeToken(rest, 125) {
			return id
		}
	}
	if suffix, ok := strings.CutPrefix(id, durableHolderPrefix); ok && ValidReplyID(suffix) {
		return id
	}
	return ""
}

// isFullStopExecID recognizes the hosted exec id families: the
// three-word form (exec_<word>-<word>-<word>) and the legacy form
// (exec-<unixMilli>-<16 lowercase hex>).
func isFullStopExecID(id string) bool {
	if rest, ok := strings.CutPrefix(id, "exec_"); ok {
		words := strings.Split(rest, "-")
		if len(words) != 3 {
			return false
		}
		for _, w := range words {
			if w == "" {
				return false
			}
			for i := 0; i < len(w); i++ {
				if w[i] < 'a' || w[i] > 'z' {
					return false
				}
			}
		}
		return true
	}
	rest, ok := strings.CutPrefix(id, "exec-")
	if !ok {
		return false
	}
	millis, hexPart, found := strings.Cut(rest, "-")
	if !found || len(millis) == 0 || len(millis) > 19 || len(hexPart) != 16 {
		return false
	}
	for i := 0; i < len(millis); i++ {
		if millis[i] < '0' || millis[i] > '9' {
			return false
		}
	}
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// safeFullStopCause keeps only the attach causes a holder can report.
func safeFullStopCause(cause wsholder.Cause) string {
	switch cause {
	case wsholder.CauseNoAnswer, wsholder.CauseProtocol, wsholder.CauseToken:
		return string(cause)
	default:
		return ""
	}
}

// safeFullStopLockDomain keeps a lock domain only when it is a
// canonical UUID, the form locally drawn domains take. Endpoints,
// credentials and free text are not UUIDs and are omitted.
func safeFullStopLockDomain(domain string) string {
	if isFullStopUUID(domain) {
		return domain
	}
	return ""
}

func isFullStopUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// isFullStopSafeToken reports whether s is a non-empty token of the
// holder-id alphabet (alphanumerics, '_' and '-', starting with an
// alphanumeric) of at most maxLen bytes.
func isFullStopSafeToken(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && (c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

func boundFullStopDiagnostic(s string) string {
	if utf8.RuneCountInString(s) <= fullStopDiagnosticMaxString {
		return s
	}
	return string([]rune(s)[:fullStopDiagnosticMaxString])
}

// safeFullStopError preserves a stop failure only when it is a known safe
// sentence, a known template carrying nothing but a decimal pid, the
// safe prefix of a known template whose wrapped suffix is dropped, or a
// known machine code with its peer-supplied message dropped. Every other
// text -- OS errors with paths, transport errors with endpoints, joined
// errors past their first known line -- becomes fullStopErrorRedacted.
func safeFullStopError(s string) string {
	if s == "" {
		return ""
	}
	if safe, ok := knownFullStopError(s); ok {
		return boundFullStopDiagnostic(safe)
	}
	return fullStopErrorRedacted
}

func knownFullStopError(s string) (string, bool) {
	switch s {
	case wsholder.ErrStartTimeMismatch.Error(),
		wsholder.ErrUnknownHolder.Error(),
		wsholder.ErrUnknownHolderIncomplete.Error(),
		wsholder.ErrStopping.Error(),
		wsholder.ErrExitAckPending.Error(),
		ErrUnknownDurableSession.Error(),
		context.DeadlineExceeded.Error(),
		context.Canceled.Error(),
		"the holder still runs after the stop",
		"the durable session is still open",
		"the durable session record is unavailable",
		"durable sessions are stopping for Full Quit",
		"Go holder inventory is unavailable",
		"Go holder connection is unavailable",
		"Go holder shutdown is incomplete",
		"Core tenant inventory is incomplete":
		return s, true
	}
	// Templates whose only variable part is a decimal pid.
	for _, tmpl := range []struct{ prefix, suffix string }{
		{"the start time of process ", " could not be read, so it was not killed"},
		{"holder process ", " did not end"},
		{"invalid holder pid ", "; not killed"},
	} {
		if safe, ok := fullStopDecimalTemplate(s, tmpl.prefix, tmpl.suffix, true); ok {
			return safe, true
		}
	}
	// Known sentences whose wrapped or joined tail is dropped: the
	// returned value is the safe prefix alone, so a secret carried in
	// the tail never reaches the log.
	for _, prefix := range []string{
		"the locked job's containment domain is not proven empty",
		"the durable session could not be marked closed",
		"Go child remains live",
		"Go child remains unacknowledged",
		wsholder.ErrDetached.Error(),
		"holder: the child started, but its input was not delivered",
	} {
		if fullStopHasSafePrefix(s, prefix) {
			return prefix, true
		}
	}
	// Legacy holder protocol refusal: "holder: <code>: <message>".
	// The code is the classification; the message is peer free text.
	if rest, ok := strings.CutPrefix(s, "holder: "); ok {
		if code, _, found := strings.Cut(rest, ": "); found && fullStopLegacyHolderCode(code) {
			return "holder: " + code, true
		}
	}
	// Go holder (wsholdergo) refusal: "<code>: <message>". Same rule.
	if code, _, found := strings.Cut(s, ": "); found && fullStopCoreCode(code) {
		return code, true
	}
	return "", false
}

// fullStopHasSafePrefix reports whether s is prefix alone or prefix plus a
// wrapped (": ") or joined ("\n") tail.
func fullStopHasSafePrefix(s, prefix string) bool {
	return s == prefix || strings.HasPrefix(s, prefix+": ") || strings.HasPrefix(s, prefix+"\n")
}

// fullStopDecimalTemplate matches prefix + decimal + suffix at the start
// of s, requiring the remainder to be empty or a wrapped/joined tail,
// and returns only the matched template text.
func fullStopDecimalTemplate(s, prefix, suffix string, allowNegative bool) (string, bool) {
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return "", false
	}
	digits := rest
	if allowNegative {
		digits = strings.TrimPrefix(digits, "-")
	}
	n := 0
	for n < len(digits) && digits[n] >= '0' && digits[n] <= '9' {
		n++
	}
	if n == 0 {
		return "", false
	}
	matched := prefix + rest[:len(rest)-len(digits)+n] + suffix
	if tail, ok := strings.CutPrefix(s, matched); ok && (tail == "" || strings.HasPrefix(tail, ": ") || strings.HasPrefix(tail, "\n")) {
		return matched, true
	}
	return "", false
}

// fullStopLegacyHolderCode reports whether code is a refusal code the
// legacy holder protocol defines. The message that follows it in the
// wire error is not preserved.
func fullStopLegacyHolderCode(code string) bool {
	switch code {
	case "already_spawned", "bad_request", "input_closed", "input_overflow",
		"no_child", "not_pty", "protocol", "resize_failed", "signal_failed",
		"spawn_failed", "stopping", "token", "unknown_op":
		return true
	default:
		return false
	}
}

// fullStopCoreCode reports whether code is a refusal code the Go holder
// wire protocol defines. The message that follows it in the wire error
// is not preserved.
func fullStopCoreCode(code string) bool {
	switch code {
	case "adapter", "authentication", "capacity", "cleanup_failed",
		"cleanup_pending", "closed", "detached", "disconnected",
		"drain_only", "draining", "executable", "frame_too_large",
		"id_conflict", "identity", "identity_uncertain",
		"incarnation_changed", "input_closed", "internal",
		"invalid_limits", "invalid_record", "inventory_incomplete",
		"malformed", "not_exited", "not_found", "not_running",
		"not_started", "outcome_unknown", "pending", "process",
		"quarantined", "request_id", "result_expired", "shard_close_expired",
		"shard_exited", "slow_consumer", "startup_ownership",
		"tenant_quarantined", "unsupported_feature", "unsupported_operation",
		"unsupported_record", "unsupported_signal", "validation":
		return true
	default:
		return false
	}
}

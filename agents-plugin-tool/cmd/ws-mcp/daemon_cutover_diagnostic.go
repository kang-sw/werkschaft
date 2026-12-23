package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Bounded, attempt-correlated transfer of the typed cutover diagnostic
// from a detached dashboard successor back to its starter.
//
// A detached successor (cold spawn, launchd, or a prepared replacement,
// including the Windows fallback spawn) cannot hand its typed
// *wsdashboard.CutoverError to the starter: the starter only observes the
// endpoint file and its own failure-path preflight. That preflight runs
// the records/holders inventory, never the process census, so a start
// refused solely because CLI ws-mcp processes survive looks clean there
// and the starter fell back to generic guidance with no reason,
// sub_reason, survivors, or quarantine_path. The successor did know the
// classification; it previously reached only its stderr log.
//
// Mechanism (advisory diagnostics only; it never decides to force-stop
// anything, and older binaries never participate):
//
//   - The starter mints a random 16-byte nonce per spawn/prepare attempt
//     and appends it as the private --cutover-diag-id dashboard flag.
//     dashboardStarters only ever launches a staged copy (or the path)
//     of its own executable, so the flag reaches exactly one same-build
//     child; no other starter appends it, and a child started without
//     it behaves exactly as before.
//   - The child validates the nonce format, derives the single slot
//     path itself (daemon-cutover-diagnostic.json under its dashboard
//     directory), and writes the sanitized typed diagnostic there with
//     an atomic 0600 rename at exactly two moments: when startup fails
//     with a cutover-classified error, and when the locked cutover
//     reports a successful quarantine batch. Ordinary failures write
//     nothing.
//   - The starter, after Ensure returns, reads the slot once (with a
//     short bounded poll on the failure path to close the race with a
//     just-exiting child), requires the payload nonce to equal its
//     latest minted nonce, and merges only still-empty diagnostic
//     fields over the diagnostic its own error chain already carried.
//     Stale payloads from an earlier attempt, a concurrent starter, or
//     a previous boot therefore never apply.
//
// The slot is one bounded file (storage type: a transient single-slot
// diagnostic, like endpoint.json), 0600, capped at
// daemonCutoverDiagnosticMaxBytes with a capped survivor list. It is
// written at most once per failure/quarantine, never on hot paths, and
// the stderr diagnostic line and the Windows breakaway handshake are
// untouched: an unclassified failure still produces no file, no reason,
// and the baseline stderr fatal.
const (
	daemonCutoverDiagFlag       = "cutover-diag-id"
	daemonCutoverDiagSlotName   = "daemon-cutover-diagnostic.json"
	daemonCutoverDiagMaxBytes   = 8192
	daemonCutoverDiagMaxSurv    = 32
	daemonCutoverDiagNonceBytes = 16

	// daemonCutoverDiagnosticAwaitBudget bounds the starter's post-Ensure
	// poll for a just-exiting detached child's slot write. The write
	// precedes the child's exit, so the common paths (exit channel,
	// endpoint budget expiry) already observe it; the poll only closes
	// the residual race and never extends the wait materially.
	daemonCutoverDiagnosticAwaitBudget   = 1 * time.Second
	daemonCutoverDiagnosticAwaitInterval = 25 * time.Millisecond
)

// daemonCutoverDiagPayload is the on-disk slot shape: the attempt nonce
// plus the sanitized typed diagnostic.
type daemonCutoverDiagPayload struct {
	ID         string                        `json:"id"`
	Diagnostic wsdashboard.CutoverDiagnostic `json:"diagnostic"`
}

func validDaemonCutoverDiagID(id string) bool {
	if len(id) != daemonCutoverDiagNonceBytes*2 {
		return false
	}
	raw, err := hex.DecodeString(id)
	return err == nil && hex.EncodeToString(raw) == id
}

var daemonCutoverDiagReasons = map[string]bool{
	"cutover_holders_active":     true,
	"cutover_records_unresolved": true,
}

var daemonCutoverDiagSubReasons = map[string]bool{
	wsdashboard.CutoverSubReasonFloorUnknown:          true,
	wsdashboard.CutoverSubReasonBelowFloor:            true,
	wsdashboard.CutoverSubReasonTerminationFailed:     true,
	wsdashboard.CutoverSubReasonNotCrossing:           true,
	wsdashboard.CutoverSubReasonIntentCorrupt:         true,
	wsdashboard.CutoverSubReasonStageFailed:           true,
	wsdashboard.CutoverSubReasonSurvivorsPresent:      true,
	wsdashboard.CutoverSubReasonCensusIncomplete:      true,
	wsdashboard.CutoverSubReasonHoldersActive:         true,
	wsdashboard.CutoverSubReasonRecordsUnresolved:     true,
	wsdashboard.CutoverSubReasonFloorRecoveryRequired: true,
}

func daemonCutoverDiagnosticEmpty(diag wsdashboard.CutoverDiagnostic) bool {
	return diag.Reason == "" && diag.SubReason == "" && len(diag.Survivors) == 0 &&
		diag.QuarantinePath == "" && diag.Floor == ""
}

// sanitizeDaemonCutoverDiagnostic bounds a diagnostic crossing the
// file boundary (in either direction): unknown reason/sub_reason values
// are dropped so no unrelated or future-shaped failure can become a
// starter kill trigger, the floor is canonicalized, the quarantine path
// must stay inside dir, and survivors are deduplicated, capped, and
// stripped of the excluded (owning) PID and any non-image text.
func sanitizeDaemonCutoverDiagnostic(diag wsdashboard.CutoverDiagnostic, dir string, excludePID int) wsdashboard.CutoverDiagnostic {
	out := wsdashboard.CutoverDiagnostic{}
	if daemonCutoverDiagReasons[diag.Reason] {
		out.Reason = diag.Reason
	}
	if daemonCutoverDiagSubReasons[diag.SubReason] {
		out.SubReason = diag.SubReason
	}
	if diag.Floor != "" {
		if minor, ok := daemonRecoverMinor(diag.Floor); ok {
			out.Floor = minor.String()
		}
	}
	if diag.QuarantinePath != "" && dir != "" {
		if p := cleanDaemonCutoverQuarantinePath(diag.QuarantinePath, dir); p != "" {
			out.QuarantinePath = p
		}
	}
	seen := make(map[int]bool, len(diag.Survivors))
	for _, s := range diag.Survivors {
		if len(out.Survivors) >= daemonCutoverDiagMaxSurv {
			break
		}
		if s.PID <= 0 || s.PID == excludePID || seen[s.PID] {
			continue
		}
		image := sanitizeDaemonCutoverImage(s.Image)
		if image == "" {
			continue
		}
		seen[s.PID] = true
		out.Survivors = append(out.Survivors, wsdashboard.CutoverSurvivor{PID: s.PID, Image: image})
	}
	return out
}

func cleanDaemonCutoverQuarantinePath(path, dir string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	cleanDir := filepath.Clean(dir)
	cleanPath := filepath.Clean(path)
	if cleanPath == cleanDir {
		return ""
	}
	rel, err := filepath.Rel(cleanDir, cleanPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return cleanPath
}

func sanitizeDaemonCutoverImage(image string) string {
	image = filepath.Base(strings.TrimSpace(image))
	if image == "" || image == "." || len(image) > 128 {
		return ""
	}
	for i := 0; i < len(image); i++ {
		c := image[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' {
			continue
		}
		return ""
	}
	return image
}

// appendDaemonCutoverDiagFlag returns a copy of args carrying exactly
// one private --cutover-diag-id flag for id (none for an empty/invalid
// id). Callers may use it only for a same-build detached candidate:
// an older binary would reject the unknown flag.
func appendDaemonCutoverDiagFlag(args []string, id string) []string {
	out := make([]string, 0, len(args)+1)
	prefix := "--" + daemonCutoverDiagFlag + "="
	for _, a := range args {
		if strings.HasPrefix(a, prefix) || a == "--"+daemonCutoverDiagFlag {
			continue
		}
		out = append(out, a)
	}
	if validDaemonCutoverDiagID(id) {
		out = append(out, prefix+id)
	}
	return out
}

// mergeDaemonCutoverDiagnostic fills still-empty fields of primary (the
// starter's own error-chain diagnostic, plus any in-process successor
// quarantine) from the validated detached diagnostic. Fields the
// primary already carries always win; the detached value is advisory
// evidence only and can never replace a typed in-process result.
func mergeDaemonCutoverDiagnostic(primary, detached wsdashboard.CutoverDiagnostic) wsdashboard.CutoverDiagnostic {
	out := primary
	if out.Reason == "" {
		out.Reason = detached.Reason
	}
	if out.SubReason == "" {
		out.SubReason = detached.SubReason
	}
	if len(out.Survivors) == 0 {
		out.Survivors = detached.Survivors
	}
	if out.QuarantinePath == "" {
		out.QuarantinePath = detached.QuarantinePath
	}
	if out.Floor == "" {
		out.Floor = detached.Floor
	}
	return out
}

// daemonCutoverDiagnosticWriter is the detached child's side: it writes
// the sanitized diagnostic into the single slot for one attempt nonce.
type daemonCutoverDiagnosticWriter struct {
	dir string
	id  string
}

// newDaemonCutoverDiagnosticWriter returns nil (transfer disabled) for
// an empty dashboard directory or a malformed nonce: a bad flag value
// must never fail or alter startup.
func newDaemonCutoverDiagnosticWriter(dir, id string) *daemonCutoverDiagnosticWriter {
	if dir == "" || !validDaemonCutoverDiagID(id) {
		return nil
	}
	return &daemonCutoverDiagnosticWriter{dir: dir, id: id}
}

func daemonCutoverDiagSlotPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, daemonCutoverDiagSlotName)
}

// write sanitizes diag and atomically replaces the slot. It reports
// false (and writes nothing) for a disabled writer or an empty
// post-sanitize diagnostic, so ordinary failures leave no trace.
func (w *daemonCutoverDiagnosticWriter) write(diag wsdashboard.CutoverDiagnostic) bool {
	if w == nil || w.dir == "" || !validDaemonCutoverDiagID(w.id) {
		return false
	}
	clean := sanitizeDaemonCutoverDiagnostic(diag, w.dir, os.Getpid())
	if daemonCutoverDiagnosticEmpty(clean) {
		return false
	}
	raw, err := json.Marshal(daemonCutoverDiagPayload{ID: w.id, Diagnostic: clean})
	if err != nil || len(raw) > daemonCutoverDiagMaxBytes {
		return false
	}
	tmp, err := os.CreateTemp(w.dir, ".daemon-cutover-diagnostic-*.tmp")
	if err != nil {
		return false
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // No-op once renamed into place.
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return false
	}
	// Best-effort durability: this is advisory diagnostic data, so a
	// sync failure must neither fail startup nor discard the write.
	_ = tmp.Sync()
	if err := tmp.Close(); err != nil {
		return false
	}
	// Rename replaces an existing slot on every platform (not
	// atomically off Unix); retry briefly so a transient scanner lock
	// on the previous attempt's file cannot lose this payload.
	slot := daemonCutoverDiagSlotPath(w.dir)
	for attempt := 0; attempt < 3; attempt++ {
		if err := os.Rename(tmpName, slot); err == nil {
			return true
		}
		if attempt < 2 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return false
}

// daemonCutoverDiagnosticTransfer is the starter's side: it mints the
// per-attempt nonce handed to each detached spawn/prepare and reads
// back the matching slot payload after Ensure returns.
type daemonCutoverDiagnosticTransfer struct {
	dir        string
	excludePID int
	now        func() time.Time
	sleep      func(time.Duration)

	mu        sync.Mutex
	latestID  string
	attempted bool
}

func newDaemonCutoverDiagnosticTransfer(dir string) *daemonCutoverDiagnosticTransfer {
	return &daemonCutoverDiagnosticTransfer{
		dir:        dir,
		excludePID: os.Getpid(),
		now:        time.Now,
		sleep:      time.Sleep,
	}
}

func (t *daemonCutoverDiagnosticTransfer) slotPath() string {
	if t == nil {
		return ""
	}
	return daemonCutoverDiagSlotPath(t.dir)
}

// mint starts a new attempt: it generates the nonce for the next
// detached spawn/prepare and removes any stale slot content so an
// earlier attempt's payload can never be mistaken for this one's
// (the nonce check on read is the authoritative guard; removal is
// hygiene). Empty return (randomness failure) disables the transfer
// for that attempt and the child simply receives no flag.
func (t *daemonCutoverDiagnosticTransfer) mint() string {
	if t == nil {
		return ""
	}
	var b [daemonCutoverDiagNonceBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	id := hex.EncodeToString(b[:])
	t.mu.Lock()
	t.latestID = id
	t.attempted = true
	t.mu.Unlock()
	if p := t.slotPath(); p != "" {
		_ = os.Remove(p)
	}
	return id
}

// readLatest returns the sanitized diagnostic for the latest minted
// attempt, or empty when there is no attempt, no slot, a stale or
// malformed payload, an oversized file, or a non-regular slot.
func (t *daemonCutoverDiagnosticTransfer) readLatest() wsdashboard.CutoverDiagnostic {
	if t == nil || t.dir == "" {
		return wsdashboard.CutoverDiagnostic{}
	}
	t.mu.Lock()
	latest := t.latestID
	attempted := t.attempted
	t.mu.Unlock()
	if !attempted || !validDaemonCutoverDiagID(latest) {
		return wsdashboard.CutoverDiagnostic{}
	}
	path := t.slotPath()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > daemonCutoverDiagMaxBytes {
		return wsdashboard.CutoverDiagnostic{}
	}
	f, err := os.Open(path)
	if err != nil {
		return wsdashboard.CutoverDiagnostic{}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, daemonCutoverDiagMaxBytes+1))
	if err != nil || len(raw) > daemonCutoverDiagMaxBytes {
		return wsdashboard.CutoverDiagnostic{}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var payload daemonCutoverDiagPayload
	if err := dec.Decode(&payload); err != nil {
		return wsdashboard.CutoverDiagnostic{}
	}
	if dec.More() {
		return wsdashboard.CutoverDiagnostic{}
	}
	if len(payload.ID) != len(latest) || subtle.ConstantTimeCompare([]byte(payload.ID), []byte(latest)) != 1 {
		return wsdashboard.CutoverDiagnostic{}
	}
	return sanitizeDaemonCutoverDiagnostic(payload.Diagnostic, t.dir, t.excludePID)
}

// awaitLatest polls readLatest for at most budget, sleeping interval
// between attempts through the injected clock/sleep seams. A budget
// of zero (or no attempt) is a single read.
func (t *daemonCutoverDiagnosticTransfer) awaitLatest(budget, interval time.Duration) wsdashboard.CutoverDiagnostic {
	if t == nil {
		return wsdashboard.CutoverDiagnostic{}
	}
	if diag := t.readLatest(); !daemonCutoverDiagnosticEmpty(diag) {
		return diag
	}
	t.mu.Lock()
	attempted := t.attempted
	t.mu.Unlock()
	if !attempted || budget <= 0 || interval <= 0 {
		// No spawn/prepare ever minted an attempt (early Ensure
		// refusal): polling could never observe a payload.
		return wsdashboard.CutoverDiagnostic{}
	}
	now := t.now
	if now == nil {
		now = time.Now
	}
	sleep := t.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	deadline := now().Add(budget)
	for now().Before(deadline) {
		sleep(interval)
		if diag := t.readLatest(); !daemonCutoverDiagnosticEmpty(diag) {
			return diag
		}
	}
	return wsdashboard.CutoverDiagnostic{}
}

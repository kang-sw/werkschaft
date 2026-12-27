package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Structured cutover diagnostics (additive, T0).
//
// CutoverError carries the stable starter reason plus the optional
// sub_reason, surviving processes and quarantine path collected by the
// locked cutover ladder (holder_cutover_ladder.go). The reason sentinel
// chain is preserved through Unwrap so CutoverReason and errors.Is keep
// working for every existing caller; cmd/ws-mcp and the future
// daemon-recover CLI consume ExtractCutoverDiagnostic instead of parsing
// message text. Older binaries ignore the extra fields entirely: the
// starter JSON gains only optional members, and no on-disk format changes.

// Stable sub_reason values for cutover refusals. They are diagnostic only:
// the reason sentinel (cutover_holders_active /
// cutover_records_unresolved, or a minor-floor sentinel) remains the
// contract older callers switch on.
const (
	// CutoverSubReasonFloorUnknown means the historical minor floor is
	// corrupt/unreadable with no trusted reconstruction evidence.
	CutoverSubReasonFloorUnknown = "floor_unknown"
	// CutoverSubReasonBelowFloor means the candidate is below a known floor.
	CutoverSubReasonBelowFloor = "below_floor"
	// CutoverSubReasonTerminationFailed means a consented force-stop was
	// attempted and survivors remain (or proof stayed incomplete).
	CutoverSubReasonTerminationFailed = "termination_failed"
	// CutoverSubReasonNotCrossing means no minor crossing was established.
	CutoverSubReasonNotCrossing = "not_crossing"
	// CutoverSubReasonIntentCorrupt means the persisted cutover intent
	// marker is malformed/truncated/future-schema.
	CutoverSubReasonIntentCorrupt = "intent_corrupt"
	// CutoverSubReasonStageFailed means the read-only cutover stage still
	// fails after the ladder's bounded retries/remediation.
	CutoverSubReasonStageFailed = "stage_failed"
	// CutoverSubReasonSurvivorsPresent means OS census still reports
	// in-scope survivors and no force-stop was permitted (no consent, a
	// non-crossing start, or floor repair without a confirmed crossing).
	CutoverSubReasonSurvivorsPresent = "survivors_present"
	// CutoverSubReasonCensusIncomplete means the process census could not
	// prove its result (incomplete proof or backend refusal).
	CutoverSubReasonCensusIncomplete = "census_incomplete"
	// CutoverSubReasonHoldersActive mirrors identified active holder work.
	CutoverSubReasonHoldersActive = "holders_active"
	// CutoverSubReasonRecordsUnresolved is the generic unresolved class.
	CutoverSubReasonRecordsUnresolved = "records_unresolved"
	// CutoverSubReasonFloorRecoveryRequired means a corrupt floor must be
	// repaired under the lock (with zero-survivor proof) before admission.
	CutoverSubReasonFloorRecoveryRequired = "floor_recovery_required"
)

// CutoverSurvivor is one surviving in-scope process in cutover
// diagnostics. It mirrors wsproctree.Survivor without coupling the
// starter JSON shape to the process backend.
type CutoverSurvivor struct {
	PID   int    `json:"pid"`
	Image string `json:"image"`
}

func cutoverSurvivors(in []wsproctree.Survivor) []CutoverSurvivor {
	if len(in) == 0 {
		return nil
	}
	out := make([]CutoverSurvivor, 0, len(in))
	for _, s := range in {
		out = append(out, CutoverSurvivor{PID: s.PID, Image: s.Image})
	}
	return out
}

// CutoverDiagnostic is the extracted, JSON-ready view of a cutover
// failure for cmd/ws-mcp (starter JSON) and the daemon-recover CLI.
// Empty fields are omitted by callers encoding it as JSON.
type CutoverDiagnostic struct {
	Reason         string            `json:"reason,omitempty"`
	SubReason      string            `json:"sub_reason,omitempty"`
	Survivors      []CutoverSurvivor `json:"survivors,omitempty"`
	QuarantinePath string            `json:"quarantine_path,omitempty"`
	Floor          string            `json:"floor,omitempty"`
}

// CutoverError is the typed diagnostic error produced by the locked
// cutover ladder. Reason is a stable starter reason ("",
// "cutover_holders_active" or "cutover_records_unresolved"); Unwrap
// exposes the matching sentinel plus the underlying cause so existing
// errors.Is classification is preserved. When a holders-active error is
// converted to the unresolved class (opt-in attempts), the conversion
// severs the holders-active chain while copying the diagnostic fields
// (see asCutoverRecordsUnresolved).
type CutoverError struct {
	Reason         string
	SubReason      string
	Survivors      []CutoverSurvivor
	QuarantinePath string
	Floor          string
	Err            error
}

func (e *CutoverError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Reason != "" {
		return e.Reason
	}
	return "cutover failed"
}

func (e *CutoverError) Unwrap() []error {
	var out []error
	if s := cutoverReasonSentinel(e.Reason); s != nil {
		out = append(out, s)
	}
	if e.Err != nil {
		out = append(out, e.Err)
	}
	return out
}

func cutoverReasonSentinel(reason string) error {
	switch reason {
	case "cutover_holders_active":
		return ErrCutoverHoldersActive
	case "cutover_records_unresolved":
		return ErrCutoverRecordsUnresolved
	default:
		return nil
	}
}

func cutoverReasonForError(err error) string {
	if r := CutoverReason(err); r != "" {
		return r
	}
	return "cutover_records_unresolved"
}

// newCutoverDiagnosticError builds a CutoverError in the unresolved or
// holders-active class from an already-classified cause. A nil cause
// yields a plain diagnostic carrying only the supplied fields.
func newCutoverDiagnosticError(reason, subReason string, survivors []CutoverSurvivor, quarantinePath, floor string, cause error) *CutoverError {
	if cause != nil && reason == "" {
		reason = cutoverReasonForError(cause)
	}
	if subReason == "" && cause != nil {
		subReason = inferCutoverSubReason(cause)
	}
	return &CutoverError{
		Reason:         reason,
		SubReason:      subReason,
		Survivors:      survivors,
		QuarantinePath: quarantinePath,
		Floor:          floor,
		Err:            cause,
	}
}

// withCutoverDiagnostic attaches diagnostic fields to err without
// changing its classification: when err already carries a *CutoverError
// a copy with the new fields wins; otherwise a wrapping CutoverError is
// layered over the classified cause.
func withCutoverDiagnostic(err error, subReason string, survivors []CutoverSurvivor, quarantinePath, floor string) error {
	if err == nil {
		return nil
	}
	var ce *CutoverError
	if errors.As(err, &ce) {
		cp := *ce
		if subReason != "" && cp.SubReason == "" {
			cp.SubReason = subReason
		}
		if len(survivors) > 0 && len(cp.Survivors) == 0 {
			cp.Survivors = survivors
		}
		if quarantinePath != "" && cp.QuarantinePath == "" {
			cp.QuarantinePath = quarantinePath
		}
		if floor != "" && cp.Floor == "" {
			cp.Floor = floor
		}
		if cp.Reason == "" {
			cp.Reason = cutoverReasonForError(err)
		}
		return &cp
	}
	classified := classifyCutoverError(err)
	return newCutoverDiagnosticError(CutoverReason(classified), subReason, survivors, quarantinePath, floor, classified)
}

// ExtractCutoverDiagnostic resolves the typed diagnostic carried by err
// for cmd/ws-mcp and daemon-recover. A *CutoverError anywhere in the
// chain wins; otherwise the diagnostic is derived from the well-known
// sentinels and typed floor errors so plain wrapped failures still
// surface a stable sub_reason and floor. It never touches the process
// table or the filesystem.
func ExtractCutoverDiagnostic(err error) CutoverDiagnostic {
	if err == nil {
		return CutoverDiagnostic{}
	}
	var d CutoverDiagnostic
	var ce *CutoverError
	if errors.As(err, &ce) {
		d = CutoverDiagnostic{
			Reason:         ce.Reason,
			SubReason:      ce.SubReason,
			Survivors:      ce.Survivors,
			QuarantinePath: ce.QuarantinePath,
			Floor:          ce.Floor,
		}
	}
	if d.Reason == "" {
		d.Reason = CutoverReason(err)
	}
	if d.SubReason == "" {
		d.SubReason = inferCutoverSubReason(err)
	}
	if d.Floor == "" {
		if fe := (*MinorFloorError)(nil); errors.As(err, &fe) {
			d.Floor = fe.Floor.String()
		} else if re := (*MinorFloorRecoveryRequiredError)(nil); errors.As(err, &re) && re.HasEffectiveFloor {
			d.Floor = re.EffectiveFloor.String()
		}
	}
	return d
}

func inferCutoverSubReason(err error) string {
	switch {
	case errors.Is(err, ErrMinorFloorUnknownProvenance):
		return CutoverSubReasonFloorUnknown
	case errors.Is(err, ErrMinorFloorRecoveryRequired):
		return CutoverSubReasonFloorRecoveryRequired
	case errors.Is(err, ErrBelowMinorFloor):
		return CutoverSubReasonBelowFloor
	case errors.Is(err, errHolderCutoverIntentCorrupt):
		return CutoverSubReasonIntentCorrupt
	case errors.Is(err, ErrCutoverHoldersActive):
		return CutoverSubReasonHoldersActive
	case errors.Is(err, ErrCutoverRecordsUnresolved):
		return CutoverSubReasonRecordsUnresolved
	default:
		return ""
	}
}

// CutoverAdmission is the read-only admission evidence returned by
// InspectCutoverAdmission for the daemon-recover CLI. Inspecting never
// accesses processes, never writes, and never kills: Floor is the
// trusted known floor ("0.56" style) when one is established, Crossing
// is the dynamic candidate-over-floor verdict, and SubReason explains a
// non-crossing or unknown-provenance result.
type CutoverAdmission struct {
	Candidate string `json:"candidate,omitempty"`
	Crossing  bool   `json:"crossing"`
	Floor     string `json:"floor,omitempty"`
	SubReason string `json:"sub_reason,omitempty"`
}

// InspectCutoverAdmission is strictly read-only: it reads the minor
// floor state (physical file, witness and verified quarantine audit
// evidence) and reports whether candidateVersion would cross the
// trusted floor. A corrupt floor resolves against reconstruction
// evidence only; with no evidence it reports floor_unknown and never a
// crossing. An absent floor reports a crossing only when destructive
// permission exists (see absentFloorDestructiveCrossing): established
// legacy state and no known endpoint at or above the candidate. The
// locked ladder still runs its strict read-only preflight on every
// absent floor; admission here answers the narrower question of
// whether anything may be stopped. The candidate is compared
// dynamically (candidate > floor, gated by the historical cutover
// minimum) so every later minor transition crosses exactly like the
// first migration crossing.
func InspectCutoverAdmission(dir, candidateVersion string) CutoverAdmission {
	adm := CutoverAdmission{Candidate: candidateVersion}
	candidate, ok := parseMinorFromVersion(candidateVersion)
	if !ok {
		adm.SubReason = CutoverSubReasonNotCrossing
		return adm
	}
	state := ReadMinorFloorState(dir)
	if state.PhysicalError != nil {
		eff, hasEff := state.EffectiveFloor()
		if !hasEff {
			adm.SubReason = CutoverSubReasonFloorUnknown
			return adm
		}
		adm.Floor = eff.String()
		adm.Crossing = candidateCrosses(candidate, eff, true)
		if !adm.Crossing {
			adm.SubReason = CutoverSubReasonNotCrossing
		}
		return adm
	}
	if !state.HasPhysical {
		if !absentFloorDestructiveCrossing(dir, candidate) {
			adm.SubReason = CutoverSubReasonNotCrossing
			return adm
		}
		adm.Crossing = true
		return adm
	}
	adm.Floor = state.Physical.String()
	adm.Crossing = candidateCrosses(candidate, state.Physical, true)
	if !adm.Crossing {
		adm.SubReason = CutoverSubReasonNotCrossing
	}
	return adm
}

// candidateCrosses is the dynamic crossing predicate: the candidate
// must reach the historical cutover minimum and exceed the trusted
// floor. hasFloor=false means proven legacy absence (established by
// the caller when required).
func candidateCrosses(candidate, floor MinorVersion, hasFloor bool) bool {
	if candidate.Compare(holderCutoverFloor) < 0 {
		return false
	}
	if hasFloor && candidate.Compare(floor) <= 0 {
		return false
	}
	return true
}

// HasEstablishedCutoverState reports whether dir already holds state
// from a previously running daemon (pure filesystem existence probe;
// never opens files for content and never creates dir).
func HasEstablishedCutoverState(dir string) bool {
	return establishedCutoverState(dir)
}

// establishedCutoverState reports whether dir already holds state from
// a previously running daemon (endpoint, sticky port, cutover intent,
// holder trees in either root, hosted-exec store or its sidecars,
// session records, or quarantine evidence), as opposed to a fresh
// install directory that merely exists. It is a pure filesystem
// existence probe: no file is opened for content and nothing is written.
func establishedCutoverState(dir string) bool {
	if dir == "" {
		return false
	}
	names := []string{
		endpointFileName, lastPortFileName, holderCutoverIntentFile,
		"holders", "holders-go", filepath.Join("live", "holders-go"),
		"exec-jobs.db", "exec-jobs.db-wal", "exec-jobs.db-shm", "exec-jobs.db-journal",
		sessionsDirName, wsquarantine.DirName,
	}
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// absentFloorDestructiveCrossing reports whether an absent physical
// floor permits a destructive stop for candidate: the candidate must
// reach the historical cutover minimum, the directory must hold
// established legacy state, and no known endpoint may name the
// candidate minor or a newer one (a same/higher endpoint proves this
// is not a prior-minor crossing at all, so same-minor workers are
// never forced). It is the single permission predicate shared by the
// locked ladder and InspectCutoverAdmission so they cannot disagree
// into a kill; the ladder's strict no-floor preflight runs regardless.
func absentFloorDestructiveCrossing(dir string, candidate MinorVersion) bool {
	if candidate.Compare(holderCutoverFloor) < 0 {
		return false
	}
	if !establishedCutoverState(dir) {
		return false
	}
	if ep, err := ReadEndpoint(dir); err == nil && ep.Version != "" {
		if prior, ok := parseMinorFromVersion(ep.Version); ok && prior.Compare(candidate) >= 0 {
			return false
		}
	}
	return true
}

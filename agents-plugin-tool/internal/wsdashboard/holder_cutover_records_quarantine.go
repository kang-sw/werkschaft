package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// quarantineCutoverRecords is the post-floor quarantine step for corrupt
// holder-record evidence that permanently blocks cutover staging. It must
// be called ONLY under dashboard.lock, AFTER the trusted minor floor has
// been verified/committed, zero live survivors have been OS-verified, and
// the recovery intent is recorded — exactly the preconditions under which
// the caller has already seen staging fail repeatedly on corrupt-record
// evidence. The caller restages normally afterwards; the strict
// no-consent preflight and the normal consented stage APIs are unchanged
// and perform no quarantine themselves.
//
// The record pass is single-pass: wsmeta collects durable, common
// (deltas/cursors assembled), legacy agent.json and session_index evidence
// in one snapshot traversal, applying holderCutoverStrictRecordValidator
// per source alongside the store shape rules. A source that only the
// dashboard classification can judge (invalid record timestamps, strict
// record shape) therefore retires alone in that same pass — healthy
// shadow sources for the same reply-id and healthy session_index display
// rows survive, and there is no per-reply-id force-retire rescan.
//
// Registration files are the remaining evidence the store pass does not
// census on the complete-import path. A streaming candidate visit (one
// candidate in memory at a time; only corrupt registration ids are
// retained) reclassifies what survives the record pass and moves bad
// on-disk registration files intact through the verified point path
// (complete import reads the disk file fresh, never an index census). A
// candidate still record-corrupt after the record pass is left untouched
// and fails closed: its evidence appeared or changed after collection
// and must be reclassified by a rerun, never wholesale deleted by id.
// Recoverable dead-binding candidates are left for the normal consented
// stage/repair path. Store-level or transient snapshot failures abort
// before any retirement in the record pass and fail closed here without
// touching registration files. Rerunning after an interruption is safe:
// retired entries are gone and moved files are absent, so the run
// converges.
func quarantineCutoverRecords(ctx context.Context, dir string, batch *wsquarantine.Batch) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("holder cutover record quarantine: empty dashboard directory")
	}
	if batch == nil {
		return fmt.Errorf("holder cutover record quarantine: nil quarantine batch")
	}

	if err := wsmeta.QuarantineHolderCutoverRecordsWithValidator(ctx, dir, batch, holderCutoverStrictRecordValidator); err != nil {
		return fmt.Errorf("holder cutover record quarantine: %w", err)
	}

	// Streaming registration pass: classify each surviving candidate as it
	// is emitted and retain only the ids whose registration file must
	// move. Record bytes are released with each visitor call, so memory
	// stays bounded by the corrupt-candidate count, not the store size.
	var regMoves []string
	err := wsmeta.VisitHolderCutoverCandidates(ctx, dir, func(cand wsmeta.HolderCutoverCandidate) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, _, classifyErr := classifyHolderCutoverCandidate(dir, cand)
		if classifyErr == nil {
			return nil
		}
		if !errors.Is(classifyErr, errHolderCutoverCorrupt) {
			return classifyErr
		}
		if holderCutoverCandidateRecordCorrupt(cand) {
			// The single-pass record quarantine already retired every
			// record source this classification can prove corrupt.
			// Evidence that is still record-corrupt here changed after
			// that pass; fail closed for a rerun to reclassify it.
			return classifyErr
		}
		if holderCutoverCandidateRegistrationCorrupt(dir, cand) {
			regMoves = append(regMoves, cand.ReplyID)
			return nil
		}
		return classifyErr
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("holder cutover record quarantine: %w", err)
	}
	for _, id := range regMoves {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := moveHolderCutoverRegistrationToQuarantine(dir, id, batch); err != nil {
			return err
		}
	}
	return nil
}

// holderCutoverStrictRecordValidator is the dashboard's strict per-source
// record check, folded into the wsmeta quarantine pass: the record must
// decode into the cutover record shape, carry a readable schema version
// and matching reply-id, and carry valid closed_at/handed_off_at
// timestamps. It returns "" for an acceptable record or a stable reason
// code otherwise.
func holderCutoverStrictRecordValidator(id string, raw []byte) string {
	var rec holderCutoverRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "malformed"
	}
	if rec.SchemaVersion < 0 || rec.SchemaVersion > wsmeta.SchemaVersion {
		return "future_schema"
	}
	if rec.ReplyID != id {
		return "mismatched_reply_id"
	}
	if !validHolderCutoverTimestamp(rec.ClosedAt) || !validHolderCutoverTimestamp(rec.HandedOffAt) {
		return "invalid_record_timestamp"
	}
	return ""
}

// holderCutoverCandidateRecordCorrupt reports whether the candidate's
// effective record fails the strict validator above.
func holderCutoverCandidateRecordCorrupt(cand wsmeta.HolderCutoverCandidate) bool {
	if !cand.HasRecord {
		return false
	}
	return holderCutoverStrictRecordValidator(cand.ReplyID, cand.Record) != ""
}

// holderCutoverCandidateRegistrationCorrupt mirrors the registration checks
// in classifyHolderCutoverCandidate: on the complete-index path the fresh
// on-disk point read governs, on the legacy path the traversed bytes do.
func holderCutoverCandidateRegistrationCorrupt(dir string, cand wsmeta.HolderCutoverCandidate) bool {
	id := cand.ReplyID
	if cand.RegistrationFromIndex {
		_, _, err := freshHolderCutoverRegistration(dir, id)
		return err != nil
	}
	if !cand.HasRegistration {
		return false
	}
	if len(cand.RegistrationJSON) > holderCutoverRecordLimit {
		return true
	}
	var reg holderCutoverRegistration
	if err := json.Unmarshal(cand.RegistrationJSON, &reg); err != nil {
		return true
	}
	if reg.ReplyID == "" || reg.ReplyID != id {
		return true
	}
	return validateHolderCutoverRegistrationSchema(id, reg.SchemaVersion) != nil
}

// moveHolderCutoverRegistrationToQuarantine moves one candidate's on-disk
// registration file intact into the batch. The move goes only through the
// verified point path (non-symlink sessions/ and session directories pinned
// by identity before the move and reverified after); a final-component
// symlink moves as a link and its target is never followed. An absent file
// is already-quarantined evidence from an interrupted prior run. The file
// is re-read fresh immediately before the move: one that is now absent or
// healthy — replaced after classification — is left in place for a rerun
// to reclassify instead of being moved stale.
func moveHolderCutoverRegistrationToQuarantine(dir, id string, batch *wsquarantine.Batch) error {
	if !ValidReplyID(id) {
		return fmt.Errorf("%w: registration has an invalid reply-id", errHolderCutoverCorrupt)
	}
	ancestors, dirsExist, err := statHolderCutoverAncestors(dir, id)
	if err != nil {
		return fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !dirsExist {
		return nil
	}
	path := RegistrationPath(dir, id)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: registration %s is unreadable", errHolderCutoverCorrupt, id)
	}
	if info.IsDir() || (info.Mode()&os.ModeSymlink == 0 && !info.Mode().IsRegular()) {
		return fmt.Errorf("%w: registration %s is unreadable: unsupported file type", errHolderCutoverCorrupt, id)
	}
	// Fresh recheck immediately before the move (skipped for a symlink
	// final component, which the fresh point read refuses as unsafe even
	// though the link itself is movable evidence): a file the fresh read
	// now proves absent or healthy was replaced after classification.
	if info.Mode()&os.ModeSymlink == 0 {
		_, hasReg, ferr := freshHolderCutoverRegistration(dir, id)
		if ferr == nil && !hasReg {
			return nil
		}
		if ferr == nil && hasReg {
			// Fresh read succeeds: the corrupt evidence classification
			// saw (malformed/mismatched/future) is gone from the
			// current bytes, so there is nothing to move.
			return nil
		}
		// ferr != nil: still corrupt or unsafe per the fresh read; fall
		// through to the verified move below, which re-stats ancestors
		// and refuses unsafe paths.
	}
	if _, err := batch.AddFile(path, map[string]string{"reply_id": id, "reason": "registration_corrupt"}); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("holder cutover record quarantine registration %s: %w", id, err)
	}
	forgetRegistration(path)
	if err := verifyHolderCutoverAncestors(dir, id, ancestors); err != nil {
		return fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	return nil
}

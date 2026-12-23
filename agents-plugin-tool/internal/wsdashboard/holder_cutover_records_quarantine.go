package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// quarantineCutoverRecords is the post-floor quarantine step for corrupt
// holder-record evidence that permanently blocks cutover staging
// (decision (6732)). It must be called ONLY under dashboard.lock, AFTER the
// trusted minor floor has been verified/committed, zero live survivors have
// been OS-verified, and the recovery intent is recorded — exactly the
// preconditions under which the caller has already seen staging fail
// repeatedly on corrupt-record evidence. The caller restages normally
// afterwards; the strict no-consent preflight and the normal consented
// stage APIs are unchanged and perform no quarantine themselves.
//
// Phase 1 (wsmeta) tolerantly collects authoritative agent-record evidence
// that dies before any candidate visitor (malformed/future/mismatched/
// incomplete durable and common rows including delta/cursor overlays,
// orphan overlays, ambiguous projection sets, and — on the legacy
// incomplete-import traversal — unusable agent.json/registration.json
// files), preserves the affected raw rows via batch.AddRawRows, moves
// legacy files intact via batch.AddFile, and transactionally retires only
// the bad sources. Healthy records — including a healthy durable record
// shadowing a bad common row, or a healthy projection behind a bad durable
// row — are retained.
//
// Phase 2 re-runs the ordinary candidate classification read-only. A
// candidate the classification proves corrupt because its agent record is
// unusable (future schema, mismatched reply-id, invalid timestamps) is
// retired through wsmeta.QuarantineHolderRecordByID; a candidate corrupt
// only in its registration evidence has its on-disk registration file
// moved intact into the batch through the existing verified point path
// (complete import reads the disk file fresh, never an index census).
// Recoverable dead-binding candidates are left for the normal consented
// stage/repair path. Store-level or transient snapshot failures abort
// before any retirement in phase 1 and fail closed here without touching
// registration files. Rerunning after an interruption is safe: retired
// entries are gone and moved files are absent, so the run converges.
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

	if err := wsmeta.QuarantineHolderCutoverRecords(ctx, dir, batch); err != nil {
		return fmt.Errorf("holder cutover record quarantine: %w", err)
	}

	var candidates []wsmeta.HolderCutoverCandidate
	err := wsmeta.VisitHolderCutoverCandidates(ctx, dir, func(cand wsmeta.HolderCutoverCandidate) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidates = append(candidates, cand)
		return nil
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("holder cutover record quarantine: %w", err)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ReplyID < candidates[j].ReplyID })

	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, _, classifyErr := classifyHolderCutoverCandidate(dir, cand)
		if classifyErr == nil {
			continue // settled or recoverable: normal stage/repair owns it
		}
		if !errors.Is(classifyErr, errHolderCutoverCorrupt) {
			return classifyErr
		}
		recordBad := holderCutoverCandidateRecordCorrupt(cand)
		regBad := holderCutoverCandidateRegistrationCorrupt(dir, cand)
		if recordBad {
			if err := wsmeta.QuarantineHolderRecordByID(ctx, dir, batch, cand.ReplyID); err != nil {
				return fmt.Errorf("holder cutover record quarantine: %w", err)
			}
		}
		if regBad {
			if err := moveHolderCutoverRegistrationToQuarantine(dir, cand.ReplyID, batch); err != nil {
				return err
			}
		}
		if !recordBad && !regBad {
			// Corrupt by classification but neither record nor registration
			// evidence isolates as movable (for example file evidence that
			// changed under the fresh point read): fail closed.
			return classifyErr
		}
	}
	return nil
}

// holderCutoverCandidateRecordCorrupt mirrors the record checks in
// classifyHolderCutoverCandidate (schema range, reply-id identity, record
// timestamps) so phase 2 can isolate record-caused corruption.
func holderCutoverCandidateRecordCorrupt(cand wsmeta.HolderCutoverCandidate) bool {
	if !cand.HasRecord {
		return false
	}
	var rec holderCutoverRecord
	if err := json.Unmarshal(cand.Record, &rec); err != nil {
		return true
	}
	if rec.SchemaVersion < 0 || rec.SchemaVersion > wsmeta.SchemaVersion {
		return true
	}
	if rec.ReplyID != cand.ReplyID {
		return true
	}
	return !validHolderCutoverTimestamp(rec.ClosedAt) || !validHolderCutoverTimestamp(rec.HandedOffAt)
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
// is already-quarantined evidence from an interrupted prior run.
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

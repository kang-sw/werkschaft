package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// errHolderCutoverCorrupt marks unrecoverable cutover record evidence
// (malformed, future-schema, unreadable, or unsafe paths). It never wraps
// ErrCutoverHoldersActive: corruption stays in the unresolved class even
// under cutover consent.
var errHolderCutoverCorrupt = errors.New("holder cutover records are corrupt or unreadable")

// holderRegistrationRepair is one post-floor registration-only repair staged
// by planHolderCutoverRecords. It carries only the record holder facts the
// repair needs; agent-record bindings are never pre-cleared here.
type holderRegistrationRepair struct {
	id        string
	codes     []string
	holderID  string
	lead      bool
	hasRecord bool
}

// holderRecordPlan is the read-only staged cutover plan: agentIDs are the
// dead binding/durable/turn candidates a later wsagent lifecycle step must
// settle/replay (including association mismatches, missing counterparts and
// bindingless registrations), excluding settled historical sessions.
// repairs are the registration-only fixes applied after the minor floor via
// reconcileRegistrations. Planning performs no writes.
type holderRecordPlan struct {
	agentIDs []string
	repairs  []holderRegistrationRepair
}

type holderCutoverCandidateEntry struct {
	id          string
	rec         holderCutoverRecord
	hasRecord   bool
	reg         holderCutoverRegistration
	hasReg      bool
	reasons     []string
	codes       []string
	needsRepair bool
}

// planHolderCutoverRecords stages the cutover reconciliation plan read-only.
// With consent=false (the strict preflight path) any recoverable candidate
// refuses with an error wrapping ErrCutoverHoldersActive so the caller can
// request consent, while corruption refuses as errHolderCutoverCorrupt. With
// consent=true recoverable candidates return a plan; corruption still errors.
func planHolderCutoverRecords(ctx context.Context, dir string, consent bool) (holderRecordPlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return holderRecordPlan{}, err
	}
	if dir == "" {
		return holderRecordPlan{}, errors.New("holder cutover records: empty dashboard directory")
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
			return holderRecordPlan{}, err
		}
		return holderRecordPlan{}, fmt.Errorf("%w: %v", errHolderCutoverCorrupt, err)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ReplyID < candidates[j].ReplyID })

	var entries []holderCutoverCandidateEntry
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return holderRecordPlan{}, err
		}
		if seen[cand.ReplyID] {
			return holderRecordPlan{}, fmt.Errorf("%w: agent record %s is ambiguous: repeated authoritative row", errHolderCutoverCorrupt, cand.ReplyID)
		}
		seen[cand.ReplyID] = true
		entry, settled, err := classifyHolderCutoverCandidate(dir, cand)
		if err != nil {
			return holderRecordPlan{}, err
		}
		if settled {
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) > 0 && !consent {
		return holderRecordPlan{}, fmt.Errorf("%s: %w", entries[0].reasons[0], ErrCutoverHoldersActive)
	}
	plan := holderRecordPlan{}
	for _, entry := range entries {
		plan.agentIDs = append(plan.agentIDs, entry.id)
		if entry.needsRepair {
			plan.repairs = append(plan.repairs, holderRegistrationRepair{
				id: entry.id, codes: entry.codes,
				holderID: entry.rec.HolderID, lead: entry.rec.Lead, hasRecord: entry.hasRecord,
			})
		}
	}
	sort.Strings(plan.agentIDs)
	sort.Slice(plan.repairs, func(i, j int) bool { return plan.repairs[i].id < plan.repairs[j].id })
	return plan, nil
}

func classifyHolderCutoverCandidate(dir string, cand wsmeta.HolderCutoverCandidate) (holderCutoverCandidateEntry, bool, error) {
	id := cand.ReplyID
	entry := holderCutoverCandidateEntry{id: id, hasRecord: cand.HasRecord}
	if cand.HasRecord {
		if err := json.Unmarshal(cand.Record, &entry.rec); err != nil {
			return entry, false, fmt.Errorf("%w: agent record %s is malformed", errHolderCutoverCorrupt, id)
		}
		if entry.rec.SchemaVersion < 0 || entry.rec.SchemaVersion > wsmeta.SchemaVersion {
			return entry, false, fmt.Errorf("%w: agent record %s has future schema_version %d", errHolderCutoverCorrupt, id, entry.rec.SchemaVersion)
		}
		if entry.rec.ReplyID != id {
			return entry, false, fmt.Errorf("%w: agent record %s has a mismatched reply-id", errHolderCutoverCorrupt, id)
		}
		if !validHolderCutoverTimestamp(entry.rec.ClosedAt) || !validHolderCutoverTimestamp(entry.rec.HandedOffAt) {
			return entry, false, fmt.Errorf("%w: holder association %s has an invalid record timestamp", errHolderCutoverCorrupt, id)
		}
	}
	switch {
	case cand.RegistrationFromIndex:
		reg, hasReg, err := freshHolderCutoverRegistration(dir, id)
		if err != nil {
			return entry, false, err
		}
		entry.reg, entry.hasReg = reg, hasReg
	case cand.HasRegistration:
		if len(cand.RegistrationJSON) > holderCutoverRecordLimit {
			return entry, false, fmt.Errorf("%w: registration %s is malformed: exceeds size limit", errHolderCutoverCorrupt, id)
		}
		if err := json.Unmarshal(cand.RegistrationJSON, &entry.reg); err != nil {
			return entry, false, fmt.Errorf("%w: registration %s is malformed", errHolderCutoverCorrupt, id)
		}
		if entry.reg.ReplyID == "" || entry.reg.ReplyID != id {
			return entry, false, fmt.Errorf("%w: registration %s has a mismatched reply-id", errHolderCutoverCorrupt, id)
		}
		if err := validateHolderCutoverRegistrationSchema(id, entry.reg.SchemaVersion); err != nil {
			return entry, false, err
		}
		entry.hasReg = true
	}

	if entry.hasRecord && entry.hasReg && validateHolderCutoverAssociation(id, entry.rec, entry.reg) == nil {
		return entry, true, nil
	}
	if entry.hasRecord && !holderCutoverRecordAssociated(entry.rec) && !holderCutoverWork(entry.rec) &&
		(!entry.hasReg || !entry.reg.associated()) {
		return entry, true, nil
	}

	add := func(reason, code string) {
		entry.reasons = append(entry.reasons, reason)
		entry.codes = append(entry.codes, code)
	}
	unresolvedHost := fmt.Sprintf("holder association %s has an unresolved host process", id)
	conflictingShared := fmt.Sprintf("holder association %s has a conflicting shared holder", id)
	unresolvedTurn := fmt.Sprintf("holder association %s has unresolved turn state", id)
	invalidRegTS := fmt.Sprintf("holder association %s has an invalid registration timestamp", id)
	noStopped := fmt.Sprintf("holder association %s has no durable stopped registration", id)
	switch {
	case !entry.hasRecord:
		add(fmt.Sprintf("holder association %s has no authoritative agent record", id), "missing_agent_record")
		if entry.reg.HostPID != 0 {
			add(unresolvedHost, "stale_host_pid")
		}
		if entry.reg.SharedHolderID != "" {
			add(conflictingShared, "shared_holder_conflict")
		}
		if !entry.reg.timestampsValid() {
			add(invalidRegTS, "invalid_registration_timestamp")
		}
		if !entry.reg.stopped() {
			add(noStopped, "missing_stopped_proof")
		}
	case !entry.hasReg:
		add(fmt.Sprintf("holder association %s has no authoritative registration", id), "missing_registration")
		if entry.rec.HostPID != 0 {
			add(unresolvedHost, "stale_host_pid")
		}
		if holderCutoverWork(entry.rec) {
			add(unresolvedTurn, "unresolved_turn_state")
		}
	default:
		if entry.rec.HostPID != 0 || entry.reg.HostPID != 0 {
			add(unresolvedHost, "stale_host_pid")
		}
		if holderCutoverSharedConflict(entry.rec, entry.reg) {
			add(conflictingShared, "shared_holder_conflict")
		}
		if holderCutoverWork(entry.rec) {
			add(unresolvedTurn, "unresolved_turn_state")
		}
		if !entry.reg.timestampsValid() {
			add(invalidRegTS, "invalid_registration_timestamp")
		}
		if !entry.reg.stopped() {
			add(noStopped, "missing_stopped_proof")
		}
	}
	if len(entry.reasons) == 0 {
		// Defensive: a candidate that reached here without a classified
		// reason is still a dead-binding candidate, never silently settled.
		add(fmt.Sprintf("holder association %s has an unresolved host process", id), "stale_host_pid")
	}
	entry.needsRepair = holderCutoverNeedsRegistrationRepair(entry)
	return entry, false, nil
}

// freshHolderCutoverRegistration point-reads one candidate's registration
// from disk (the complete-index path discards the advisory index clone).
// The read is safeguarded before and after: sessions/ and the session
// directory must be non-symlink directories with unchanged identities, the
// registration must be a bounded regular non-symlink file with an unchanged
// stamp after the read, and future-schema evidence is corrupt. Errors name
// only the reply-id and the refusal class; registration contents (including
// unknown members that may hold capabilities) never surface in them.
func freshHolderCutoverRegistration(dir, id string) (holderCutoverRegistration, bool, error) {
	if !ValidReplyID(id) {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration has an invalid reply-id", errHolderCutoverCorrupt)
	}
	ancestors, dirsExist, err := statHolderCutoverAncestors(dir, id)
	if err != nil {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !dirsExist {
		return holderCutoverRegistration{}, false, nil
	}
	path := RegistrationPath(dir, id)
	before, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !exists {
		return holderCutoverRegistration{}, false, nil
	}
	if before.size > holderCutoverRecordLimit {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is malformed: exceeds size limit", errHolderCutoverCorrupt, id)
	}
	reg, err := ReadRegistrationFresh(dir, id)
	if err != nil {
		switch {
		case errors.Is(err, errRegistrationMismatch):
			return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s has a mismatched reply-id", errHolderCutoverCorrupt, id)
		case errors.Is(err, fs.ErrNotExist):
			return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unstable: disappeared while reading", errHolderCutoverCorrupt, id)
		default:
			var syntaxErr *json.SyntaxError
			var typeErr *json.UnmarshalTypeError
			if errors.As(err, &syntaxErr) || errors.As(err, &typeErr) {
				return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is malformed", errHolderCutoverCorrupt, id)
			}
			return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unreadable", errHolderCutoverCorrupt, id)
		}
	}
	if err := verifyHolderCutoverAncestors(dir, id, ancestors); err != nil {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	after, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !exists || !sameHolderCutoverStamp(before, after) {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s is unstable: changed while reading", errHolderCutoverCorrupt, id)
	}
	if err := validateHolderCutoverRegistrationSchema(id, reg.SchemaVersion); err != nil {
		return holderCutoverRegistration{}, false, err
	}
	if reg.ReplyID != id {
		return holderCutoverRegistration{}, false, fmt.Errorf("%w: registration %s has a mismatched reply-id", errHolderCutoverCorrupt, id)
	}
	return holderCutoverRegistration{
		SchemaVersion: reg.SchemaVersion, ReplyID: reg.ReplyID, Hosted: reg.Hosted,
		Agent: reg.Agent, HostPID: reg.HostPID, SharedHolderID: reg.SharedHolderID,
		HostStopped: reg.HostStopped, HostStoppedAt: reg.HostStoppedAt, EndedAt: reg.EndedAt,
	}, true, nil
}

func holderCutoverWork(rec holderCutoverRecord) bool {
	return rec.TurnOpen || hasHolderCutoverDurableTurn(rec.DurableTurn) || len(rec.DurableSteers) != 0
}

func holderCutoverSharedConflict(rec holderCutoverRecord, reg holderCutoverRegistration) bool {
	return reg.SharedHolderID != "" &&
		(!rec.Lead || !strings.HasPrefix(rec.HolderID, "gs-") || reg.SharedHolderID != rec.HolderID)
}

func holderCutoverNeedsRegistrationRepair(entry holderCutoverCandidateEntry) bool {
	if !entry.hasReg {
		return true
	}
	if entry.reg.HostPID != 0 || !entry.reg.timestampsValid() || !entry.reg.stopped() {
		return true
	}
	if entry.reg.SharedHolderID != "" {
		if !entry.hasRecord || holderCutoverSharedConflict(entry.rec, entry.reg) {
			return true
		}
	}
	return false
}

// reconcileRegistrations applies the plan's registration-only repairs. It is
// the post-floor step of the cutover: callers must invoke it only after the
// minor floor has durably advanced, and never during preflight. Repairs are
// idempotent (an already-reconciled registration is not rewritten), preserve
// every unknown registration member and all history fields except the stale
// binding evidence being reconciled (host_pid, conflicting shared_holder_id,
// an invalid ended_at, and stale stop/exit fields), and never touch agent
// records — holder bindings stay in place for wsagent lifecycle settlement.
// Each repair writes one audit line naming only the reply-id, reason codes
// and actions; no record or registration contents are logged.
func (p holderRecordPlan) reconcileRegistrations(dir string, logw io.Writer) error {
	if len(p.repairs) == 0 {
		return nil
	}
	if dir == "" {
		return errors.New("holder cutover reconcile: empty dashboard directory")
	}
	if logw == nil {
		logw = io.Discard
	}
	repairs := append([]holderRegistrationRepair(nil), p.repairs...)
	sort.Slice(repairs, func(i, j int) bool { return repairs[i].id < repairs[j].id })
	nowStamp := time.Now().UTC().Format(time.RFC3339)
	for _, rep := range repairs {
		if !ValidReplyID(rep.id) {
			return fmt.Errorf("holder cutover reconcile: invalid reply-id %q", rep.id)
		}
		codes := strings.Join(rep.codes, ",")
		if codes == "" {
			codes = "registration_repair"
		}
		raw, stamp, ancestors, exists, err := readHolderCutoverRegistrationRaw(dir, rep.id)
		if err != nil {
			return fmt.Errorf("holder cutover reconcile registration %s: %w", rep.id, err)
		}
		if !exists {
			fmt.Fprintf(logw, "holder-cutover reconcile: reply_id=%s reasons=%s action=none result=registration_missing\n", rep.id, codes)
			continue
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			return fmt.Errorf("%w: registration %s is malformed", errHolderCutoverCorrupt, rep.id)
		}
		var typed holderCutoverRegistration
		if err := json.Unmarshal(raw, &typed); err != nil {
			return fmt.Errorf("%w: registration %s is malformed", errHolderCutoverCorrupt, rep.id)
		}
		if typed.ReplyID != rep.id {
			return fmt.Errorf("%w: registration %s has a mismatched reply-id", errHolderCutoverCorrupt, rep.id)
		}
		if err := validateHolderCutoverRegistrationSchema(rep.id, typed.SchemaVersion); err != nil {
			return err
		}
		actions := []string{}
		if typed.HostPID != 0 {
			members["host_pid"] = json.RawMessage("0")
			actions = append(actions, "clear_host_pid")
		}
		if typed.SharedHolderID != "" {
			consistent := rep.hasRecord && rep.lead && strings.HasPrefix(rep.holderID, "gs-") && typed.SharedHolderID == rep.holderID
			if !consistent {
				if rep.hasRecord && rep.lead && strings.HasPrefix(rep.holderID, "gs-") && rep.holderID != "" {
					encoded, _ := json.Marshal(rep.holderID)
					members["shared_holder_id"] = encoded
					actions = append(actions, "repair_shared_holder_id")
				} else {
					delete(members, "shared_holder_id")
					actions = append(actions, "clear_shared_holder_id")
				}
			}
		}
		if !validHolderCutoverTimestamp(typed.EndedAt) {
			delete(members, "ended_at")
			typed.EndedAt = ""
			actions = append(actions, "clear_invalid_ended_at")
		}
		running := !typed.stopped()
		wakeable := running && typed.Hosted && !typed.Agent && rep.hasRecord && rep.lead
		if running {
			members["host_stopped"] = json.RawMessage("true")
			actions = append(actions, "mark_host_stopped")
		}
		if wakeable {
			// A cutover retires the process but leaves the lead available for
			// remote mail. Exit details may belong to a previous launch.
			members["host_exit_reason"] = json.RawMessage(`"idle_timeout"`)
			delete(members, "host_exit_code")
			delete(members, "host_exit_signal")
			actions = append(actions, "record_idle_timeout")
		}
		// An empty stop time can identify a never-started lead. Preserve it
		// on settled rows, but replace malformed nonempty timestamps.
		if wakeable || (running && typed.HostStoppedAt == "") || !validHolderCutoverTimestamp(typed.HostStoppedAt) {
			encoded, _ := json.Marshal(nowStamp)
			members["host_stopped_at"] = encoded
			actions = append(actions, "stamp_host_stopped_at")
		}
		if len(actions) == 0 {
			fmt.Fprintf(logw, "holder-cutover reconcile: reply_id=%s reasons=%s action=none result=already_reconciled\n", rep.id, codes)
			continue
		}
		newRaw, err := json.MarshalIndent(members, "", "  ")
		if err != nil {
			return fmt.Errorf("holder cutover reconcile registration %s: %w", rep.id, err)
		}
		var notifyReg Registration
		_ = json.Unmarshal(newRaw, &notifyReg)
		if notifyReg.ReplyID == "" {
			notifyReg.ReplyID = rep.id
		}
		if err := writeHolderCutoverRegistrationRaw(dir, rep.id, newRaw, notifyReg, stamp, ancestors); err != nil {
			return fmt.Errorf("holder cutover reconcile registration %s: %w", rep.id, err)
		}
		fmt.Fprintf(logw, "holder-cutover reconcile: reply_id=%s reasons=%s action=%s result=repaired\n", rep.id, codes, strings.Join(actions, ","))
	}
	return nil
}

// readHolderCutoverRegistrationRaw reads one registration for post-floor
// repair under the same point-path safeguards as the fresh planning read:
// verified non-symlink ancestors pinned by identity before and after, a
// bounded regular non-symlink file, and an unchanged file stamp after the
// read. It also returns that stamp and the ancestor identities so the
// paired write can refuse any swap that lands after planning or after this
// read. A missing ancestor directory or file reports exists=false.
func readHolderCutoverRegistrationRaw(dir, id string) ([]byte, holderCutoverStamp, holderCutoverAncestors, bool, error) {
	if !ValidReplyID(id) {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration has an invalid reply-id", errHolderCutoverCorrupt)
	}
	ancestors, dirsExist, err := statHolderCutoverAncestors(dir, id)
	if err != nil {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !dirsExist {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, nil
	}
	path := RegistrationPath(dir, id)
	before, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !exists {
		return nil, holderCutoverStamp{}, ancestors, false, nil
	}
	if before.size > holderCutoverRecordLimit {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is malformed: exceeds size limit", errHolderCutoverCorrupt, id)
	}
	raw, err := wsstate.ReadFileOnce(path)
	if err != nil {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unreadable", errHolderCutoverCorrupt, id)
	}
	if len(raw) > holderCutoverRecordLimit {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is malformed: exceeds size limit", errHolderCutoverCorrupt, id)
	}
	if err := verifyHolderCutoverAncestors(dir, id, ancestors); err != nil {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	after, exists, err := statHolderCutoverRegular(path)
	if err != nil {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
	}
	if !exists || !sameHolderCutoverStamp(before, after) {
		return nil, holderCutoverStamp{}, holderCutoverAncestors{}, false, fmt.Errorf("%w: registration %s is unstable: changed while reading", errHolderCutoverCorrupt, id)
	}
	return raw, before, ancestors, true, nil
}

// writeHolderCutoverRegistrationRaw replaces one registration only through
// the verified point path captured by readHolderCutoverRegistrationRaw: the
// ancestor directory identities and the file stamp must still match before
// the temporary file is created and again before the atomic replace. It
// never creates a missing parent (no MkdirAll through an unverified
// sessions/ or session directory), so a swap after planning refuses instead
// of writing through a symlink to a location outside the dashboard.
func writeHolderCutoverRegistrationRaw(dir, id string, raw []byte, notifyReg Registration, expectedFile holderCutoverStamp, expectedAncestors holderCutoverAncestors) error {
	if !ValidReplyID(id) {
		return fmt.Errorf("%w: registration has an invalid reply-id", errHolderCutoverCorrupt)
	}
	verify := func() error {
		if err := verifyHolderCutoverAncestors(dir, id, expectedAncestors); err != nil {
			return fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
		}
		stamp, exists, err := statHolderCutoverRegular(RegistrationPath(dir, id))
		if err != nil {
			return fmt.Errorf("%w: registration %s is unsafe: %v", errHolderCutoverCorrupt, id, err)
		}
		if !exists || !sameHolderCutoverStamp(expectedFile, stamp) {
			return fmt.Errorf("%w: registration %s is unstable: changed before repair", errHolderCutoverCorrupt, id)
		}
		return nil
	}
	if err := verify(); err != nil {
		return err
	}
	sessionDir := SessionDir(dir, id)
	tmp, err := wsstate.CreateTemp(sessionDir, registrationFileName+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := verify(); err != nil {
		_ = os.Remove(name)
		return err
	}
	path := filepath.Join(sessionDir, registrationFileName)
	err = wsstate.AtomicReplaceFile(name, path)
	forgetRegistration(path)
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	notifyRegistration(dir, id, &notifyReg)
	return nil
}

package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const (
	legacyKeyPendingReports      = "pending_reports"
	legacyKeyHeldTurn            = "held_turn"
	legacyKeyDurableHeldReportID = "durable_held_report_id"
	legacyKeyReportID            = "report_id"
	legacyKeyLastReportedTurn    = "last_reported_turn"
)

var legacyChildMailKeys = []string{
	legacyKeyPendingReports,
	legacyKeyHeldTurn,
	legacyKeyDurableHeldReportID,
	legacyKeyReportID,
	legacyKeyLastReportedTurn,
}

type legacyPendingReport struct {
	ID     string     `json:"id"`
	Result TurnResult `json:"result"`
	Mark   uint64     `json:"mark,omitempty"`
}

type legacyMailItem struct {
	identity   string
	res        TurnResult
	pendingIdx int
	isHeld     bool
}

func hasLegacyChildMailKeys(unknown map[string]json.RawMessage) bool {
	for _, k := range legacyChildMailKeys {
		if _, ok := unknown[k]; ok {
			return true
		}
	}
	return false
}

// legacyMailSettledQuiet reports whether rec carries no undelivered or
// undecodable retired child-mail payload. It is memory-only and never logs.
func legacyMailSettledQuiet(rec Record) bool {
	state, ok := legacyOutstandingMail(rec, nil)
	return ok && len(state.items) == 0
}

// historicalLegacyMailPending reports whether an open historical association
// must stay protected from expiry because its retired child-mail payload is
// still owed or cannot be decoded safely.
func historicalLegacyMailPending(rec Record) bool {
	return hasLegacyChildMailKeys(rec.unknown) && !legacyMailSettledQuiet(rec)
}

func jsonRawIsNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// legacyMailState derives outstanding identities solely from the persisted record.
// Keep raw last-turn bodies and IDless ordinals identical across replay and cleanup.
type legacyMailState struct {
	pending               []legacyPendingReport
	held                  *TurnResult
	durableHeldID         string
	persistedPendingCount int
	lastPendingIdx        int
	last                  legacyPendingReport
	items                 []legacyMailItem
	heldOverlapped        bool
}

func legacyOutstandingMail(rec Record, logf func(string, ...any)) (legacyMailState, bool) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// A partial decode can change both duplicate suppression and IDless
	// ordinals. Neither drain nor cleanup may use that partial inventory.
	decode := func(key string, value any) bool {
		raw := rec.unknown[key]
		if jsonRawIsNull(raw) {
			return true
		}
		if err := json.Unmarshal(raw, value); err != nil {
			logf("agent %s: decode legacy %s: %v\n", rec.ReplyID, key, err)
			return false
		}
		return true
	}
	var pending []legacyPendingReport
	var held *TurnResult
	var durableHeldID, reportID string
	var last legacyPendingReport
	if !decode(legacyKeyPendingReports, &pending) || !decode(legacyKeyHeldTurn, &held) ||
		!decode(legacyKeyDurableHeldReportID, &durableHeldID) || !decode(legacyKeyReportID, &reportID) ||
		!decode("last_turn", &last) {
		return legacyMailState{}, false
	}

	// Historical records use either an ID or a turn stamp here. A malformed
	// value makes the raw last-turn delivery decision ambiguous.
	if raw := bytes.TrimSpace(rec.unknown[legacyKeyLastReportedTurn]); len(raw) != 0 {
		var reportedID string
		var stamp lastTurn
		if raw[0] == '{' {
			if !decode(legacyKeyLastReportedTurn, &stamp) {
				return legacyMailState{}, false
			}
		} else if !decode(legacyKeyLastReportedTurn, &reportedID) {
			return legacyMailState{}, false
		}
	}
	persistedPendingCount := len(pending)
	// Feed the historical callback result through the pending queue before held.
	lastPendingIdx := -1
	if last.Result.Message != "" || last.Result.Error != "" {
		for i, p := range pending {
			if reportID != "" && p.ID == reportID {
				lastPendingIdx = i
			}
		}
		if lastPendingIdx < 0 {
			lastPendingIdx = len(pending)
			pending = append(pending, legacyPendingReport{ID: reportID, Result: last.Result, Mark: last.Mark})
		}
	}
	items, heldOverlapped := buildLegacyMailItems(pending, held, durableHeldID)
	for j := range items {
		item := &items[j]
		if !item.isHeld && pending[item.pendingIdx].ID == "" {
			item.identity = fmt.Sprintf("pending:%d", persistedPendingCount-item.pendingIdx)
			if item.pendingIdx >= persistedPendingCount {
				item.identity = "last"
			}
		}
	}
	return legacyMailState{pending: pending, held: held, durableHeldID: durableHeldID, persistedPendingCount: persistedPendingCount, lastPendingIdx: lastPendingIdx, last: last, items: items, heldOverlapped: heldOverlapped}, true
}

// drainLegacyChildMail runs during daemon startup before expireBeforeServing and
// coldParkable. It drains any undelivered legacy pending_reports and held_turn
// entries from open records to reachable open parents, updates held LastTurn
// stamps with TurnMark, strips all five retired report keys from a cloned
// rec.unknown across all open records while preserving unrelated unknown keys,
// and syncs all for each successfully persisted open record so
// retainStartupClosed does not restore pre-migration parked entries.
func (r *Runner) drainLegacyChildMail(all, open []Record, dead map[string]*admissionRefusal) ([]Record, []string) {
	needsMigration := false
	for _, rec := range open {
		if hasLegacyChildMailKeys(rec.unknown) {
			needsMigration = true
			break
		}
	}
	if !needsMigration {
		return open, nil
	}

	allByID := make(map[string]int, len(all))
	for i := range all {
		allByID[all[i].ReplyID] = i
	}
	openByID := make(map[string]bool, len(open))
	for _, rec := range open {
		openByID[rec.ReplyID] = true
	}
	regCache := make(map[string]legacyReachability)
	var drainedParents []string
	drainedSeen := make(map[string]bool)

	for i := range open {
		rec := open[i]
		if !hasLegacyChildMailKeys(rec.unknown) {
			continue
		}
		cloned := maps.Clone(rec.unknown)

		state, ok := legacyOutstandingMail(rec, r.logf)
		if !ok {
			continue
		}
		if rec.historicalAssociation && len(state.items) == 0 {
			// Inert bookkeeping keys on an already-settled historical record
			// keep its durable bytes untouched; only real owed payload migrates.
			continue
		}
		pending := state.pending
		held := state.held
		durableHeldID := state.durableHeldID
		persistedPendingCount := state.persistedPendingCount
		lastPendingIdx := state.lastPendingIdx
		last := state.last
		items := state.items
		heldOverlapped := state.heldOverlapped
		reach := legacyClosed
		if len(items) > 0 && !rec.Lead && rec.Parent != nil {
			reach = r.legacyParentReachable(rec.Parent, all, allByID, openByID, dead, regCache)
			// Unresolved real deliveries retain their persisted payload for retry.
			if reach == legacyRetry {
				continue
			}
		}
		var admitted []legacyMailItem
		keepPendingFrom := -1
		keepHeld := false
		failedFirst := false

		if len(items) > 0 && !rec.Lead && rec.Parent != nil && reach == legacyReachable {
			nudge := r.worktreeNudge(rec)
			postedAll := true
			for idx, item := range items {
				text := childMailBody(item.res)
				if idx == len(items)-1 {
					text += nudge
				}
				if err := r.admitChildMail(rec, *rec.Parent, text, r.childAdmissionKey(rec, "legacy", item.identity)); err != nil {
					postedAll = false
					if idx == 0 {
						failedFirst = true
					}
					if item.isHeld {
						keepHeld = true
					} else {
						keepPendingFrom = item.pendingIdx
						if held != nil && !heldOverlapped {
							keepHeld = true
						}
					}
					if idx > 0 && !drainedSeen[rec.Parent.ReplyID] {
						drainedSeen[rec.Parent.ReplyID] = true
						drainedParents = append(drainedParents, rec.Parent.ReplyID)
					}
					break
				}
				admitted = append(admitted, item)
			}
			if postedAll && !drainedSeen[rec.Parent.ReplyID] {
				drainedSeen[rec.Parent.ReplyID] = true
				drainedParents = append(drainedParents, rec.Parent.ReplyID)
			}
		}

		if failedFirst {
			// Nothing posted yet; preserve undelivered reports to avoid silent loss.
			continue
		}

		if keepPendingFrom >= 0 && keepPendingFrom < persistedPendingCount {
			if raw, err := json.Marshal(pending[keepPendingFrom:persistedPendingCount]); err != nil {
				r.logf("agent %s: encode remaining legacy %s: %v\n", rec.ReplyID, legacyKeyPendingReports, err)
			} else {
				cloned[legacyKeyPendingReports] = raw
			}
		} else {
			delete(cloned, legacyKeyPendingReports)
		}

		if !keepHeld {
			if held != nil && rec.Parent != nil {
				status := held.Status
				if status == "" {
					status = TurnDone
				}
				if rec.LastTurn == nil || rec.LastTurn.Mark < rec.TurnMark || rec.LastTurn.Result.Status == "" {
					rec.LastTurn = turnStamp(rec.TurnMark, status)
				}
			}
			delete(cloned, legacyKeyHeldTurn)
			delete(cloned, legacyKeyDurableHeldReportID)
		}

		if _, ok := cloned["last_turn"]; ok && (keepPendingFrom < 0 || lastPendingIdx < keepPendingFrom) {
			delete(cloned, "last_turn")
			if last.Result.Status != "" && (rec.LastTurn == nil || rec.LastTurn.Mark <= last.Mark) {
				rec.LastTurn = turnStamp(last.Mark, last.Result.Status)
			}
		}
		if _, retained := cloned["last_turn"]; !retained {
			delete(cloned, legacyKeyReportID)
			delete(cloned, legacyKeyLastReportedTurn)
		}

		if len(cloned) == 0 {
			rec.unknown = nil
		} else {
			rec.unknown = cloned
		}

		dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
		if err := r.persistAgentRecord(dir, rec); err != nil {
			r.logf("agent %s: persist legacy child mail migration: %v\n", rec.ReplyID, err)
			continue
		}
		// Keep witnesses for duplicate IDs still present in the retained suffix.
		retained := make(map[string]bool)
		if keepPendingFrom >= 0 {
			for _, p := range pending[keepPendingFrom:] {
				if p.ID != "" {
					retained["id:"+p.ID] = true
				}
			}
		}
		if keepHeld && durableHeldID != "" {
			retained["id:"+durableHeldID] = true
		}
		var finalizeKeys []string
		for _, item := range admitted {
			if !retained[item.identity] {
				finalizeKeys = append(finalizeKeys, r.childAdmissionKey(rec, "legacy", item.identity))
			}
		}
		r.finalizeChildMails(finalizeKeys)
		open[i] = rec
		if idx, ok := allByID[rec.ReplyID]; ok && all[idx].ClosedAt == "" && !all[idx].handedOff() {
			all[idx] = rec
		}
	}

	return open, drainedParents
}

func buildLegacyMailItems(pending []legacyPendingReport, held *TurnResult, durableHeldID string) ([]legacyMailItem, bool) {
	items := make([]legacyMailItem, 0, len(pending)+1)
	seenIDs := make(map[string]bool, len(pending))
	for i, p := range pending {
		if p.ID != "" {
			if seenIDs[p.ID] {
				continue
			}
			seenIDs[p.ID] = true
		}
		identity := "id:" + p.ID
		if p.ID == "" {
			identity = fmt.Sprintf("pending:%d", len(pending)-i)
		}
		items = append(items, legacyMailItem{identity: identity, res: p.Result, pendingIdx: i})
	}
	if held == nil {
		return items, false
	}
	overlapped := durableHeldID != "" && seenIDs[durableHeldID]
	if !overlapped {
		identity := "held"
		if durableHeldID != "" {
			identity = "id:" + durableHeldID
		}
		items = append(items, legacyMailItem{identity: identity, res: *held, isHeld: true})
	}
	return items, overlapped
}

type legacyReachability uint8

const (
	legacyClosed legacyReachability = iota
	legacyReachable
	legacyRetry
)

func legacyReachableIf(ok bool) legacyReachability {
	if ok {
		return legacyReachable
	}
	return legacyClosed
}

func (r *Runner) legacyParentReachable(
	parent *ParentRef,
	all []Record,
	allByID map[string]int,
	openByID map[string]bool,
	dead map[string]*admissionRefusal,
	regCache map[string]legacyReachability,
) legacyReachability {
	if parent == nil || parent.ReplyID == "" {
		return legacyClosed
	}
	switch parent.Kind {
	case ParentConversation:
		_, ok := openByID[parent.ReplyID]
		return legacyReachableIf(ok && dead[parent.ReplyID] == nil)
	case ParentLead:
		idx, inAll := allByID[parent.ReplyID]
		if inAll {
			rec := &all[idx]
			if rec.ClosedAt != "" {
				return legacyClosed
			}
			if !rec.handedOff() {
				_, ok := openByID[parent.ReplyID]
				return legacyReachableIf(ok && dead[parent.ReplyID] == nil)
			}
			if !rec.Lead {
				return legacyClosed
			}
		}
		if cached, ok := regCache[parent.ReplyID]; ok {
			return cached
		}
		reachable := r.externalLeadReachable(parent.ReplyID, inAll)
		regCache[parent.ReplyID] = reachable
		return reachable
	default:
		return legacyClosed
	}
}

func (r *Runner) externalLeadReachable(replyID string, hadHandedOffRecord bool) legacyReachability {
	if r.opts.Dir == "" {
		return legacyReachableIf(!hadHandedOffRecord)
	}
	reg, err := wsdashboard.ReadRegistrationFresh(r.opts.Dir, replyID)
	if err == nil {
		return legacyReachableIf(reg.EndedAt == "" && !reg.Hosted && !reg.Agent)
	}
	if errors.Is(err, os.ErrNotExist) {
		return legacyReachableIf(!hadHandedOffRecord)
	}
	r.logf("agent %s: read parent registration: %v\n", replyID, err)
	return legacyRetry
}

func (r *Runner) logf(format string, args ...any) {
	if r != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, format, args...)
	}
}

// flushDrainedLegacyParents clears the 30s child-mail debounce for any resident
// or cold-parked parent that received drained legacy child reports at startup.
func (r *Runner) flushDrainedLegacyParents(parents []string) {
	for _, id := range parents {
		r.flushParentChildMail(id)
		if r.isParked(id) {
			if c := r.unpark(id); c != nil {
				r.flushParentChildMail(id)
			}
		}
	}
}

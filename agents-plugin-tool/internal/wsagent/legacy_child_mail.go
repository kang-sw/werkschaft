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

func jsonRawIsNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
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

	allByID := make(map[string]Record, len(all))
	for _, rec := range all {
		allByID[rec.ReplyID] = rec
	}
	openByID := make(map[string]Record, len(open))
	for _, rec := range open {
		openByID[rec.ReplyID] = rec
	}
	regCache := make(map[string]bool)
	var drainedParents []string
	drainedSeen := make(map[string]bool)
	var synced map[string]bool

	for i := range open {
		rec := open[i]
		if !hasLegacyChildMailKeys(rec.unknown) {
			continue
		}
		cloned := maps.Clone(rec.unknown)

		var pending []legacyPendingReport
		pendingDecodeErr := false
		if raw, ok := cloned[legacyKeyPendingReports]; ok && !jsonRawIsNull(raw) {
			if err := json.Unmarshal(raw, &pending); err != nil {
				pendingDecodeErr = true
				r.logf("agent %s: decode legacy %s: %v\n", rec.ReplyID, legacyKeyPendingReports, err)
			}
		}

		var held *TurnResult
		heldDecodeErr := false
		if raw, ok := cloned[legacyKeyHeldTurn]; ok && !jsonRawIsNull(raw) {
			if err := json.Unmarshal(raw, &held); err != nil {
				heldDecodeErr = true
				r.logf("agent %s: decode legacy %s: %v\n", rec.ReplyID, legacyKeyHeldTurn, err)
			}
		}

		var durableHeldID string
		if raw, ok := cloned[legacyKeyDurableHeldReportID]; ok && !jsonRawIsNull(raw) {
			if err := json.Unmarshal(raw, &durableHeldID); err != nil {
				r.logf("agent %s: decode legacy %s: %v\n", rec.ReplyID, legacyKeyDurableHeldReportID, err)
			}
		}

		items, heldOverlapped := buildLegacyMailItems(pending, held, durableHeldID)
		keepPendingFrom := -1
		keepHeld := false
		failedFirst := false

		if len(items) > 0 && !rec.Lead && rec.Parent != nil && r.legacyParentReachable(rec.Parent, allByID, openByID, dead, regCache) {
			nudge := r.worktreeNudge(rec)
			postedAll := true
			for idx, item := range items {
				text := childMailBody(item.res)
				if idx == len(items)-1 {
					text += nudge
				}
				if err := r.postChildMail(rec, *rec.Parent, text); err != nil {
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
			}
			if postedAll && !drainedSeen[rec.Parent.ReplyID] {
				drainedSeen[rec.Parent.ReplyID] = true
				drainedParents = append(drainedParents, rec.Parent.ReplyID)
			}
		}

		if failedFirst && !pendingDecodeErr && !heldDecodeErr {
			// Nothing posted yet; preserve undelivered reports to avoid silent loss.
			continue
		}

		if !pendingDecodeErr {
			if keepPendingFrom >= 0 {
				if raw, err := json.Marshal(pending[keepPendingFrom:]); err != nil {
					r.logf("agent %s: encode remaining legacy %s: %v\n", rec.ReplyID, legacyKeyPendingReports, err)
				} else {
					cloned[legacyKeyPendingReports] = raw
				}
			} else {
				delete(cloned, legacyKeyPendingReports)
			}
		}

		if !heldDecodeErr && !keepHeld {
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

		delete(cloned, legacyKeyReportID)
		delete(cloned, legacyKeyLastReportedTurn)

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
		open[i] = rec
		allByID[rec.ReplyID] = rec
		if synced == nil {
			synced = make(map[string]bool)
		}
		synced[rec.ReplyID] = true
	}

	if len(synced) > 0 {
		for i := range all {
			if synced[all[i].ReplyID] && all[i].ClosedAt == "" && !all[i].handedOff() {
				all[i] = allByID[all[i].ReplyID]
			}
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
		items = append(items, legacyMailItem{res: p.Result, pendingIdx: i})
	}
	if held == nil {
		return items, false
	}
	overlapped := durableHeldID != "" && seenIDs[durableHeldID]
	if !overlapped {
		items = append(items, legacyMailItem{res: *held, isHeld: true})
	}
	return items, overlapped
}

func (r *Runner) legacyParentReachable(
	parent *ParentRef,
	allByID map[string]Record,
	openByID map[string]Record,
	dead map[string]*admissionRefusal,
	regCache map[string]bool,
) bool {
	if parent == nil || parent.ReplyID == "" {
		return false
	}
	switch parent.Kind {
	case ParentConversation:
		_, ok := openByID[parent.ReplyID]
		return ok && dead[parent.ReplyID] == nil
	case ParentLead:
		rec, inAll := allByID[parent.ReplyID]
		if inAll {
			if rec.ClosedAt != "" {
				return false
			}
			if !rec.handedOff() {
				_, ok := openByID[parent.ReplyID]
				return ok && dead[parent.ReplyID] == nil
			}
			if !rec.Lead {
				return false
			}
		}
		if cached, ok := regCache[parent.ReplyID]; ok {
			return cached
		}
		reachable := r.externalLeadReachable(parent.ReplyID, inAll)
		regCache[parent.ReplyID] = reachable
		return reachable
	default:
		return false
	}
}

func (r *Runner) externalLeadReachable(replyID string, hadHandedOffRecord bool) bool {
	if r.opts.Dir == "" {
		return !hadHandedOffRecord
	}
	reg, err := wsdashboard.ReadRegistrationFresh(r.opts.Dir, replyID)
	if err == nil {
		return reg.EndedAt == "" && !reg.Hosted && !reg.Agent
	}
	if errors.Is(err, os.ErrNotExist) {
		return !hadHandedOffRecord
	}
	r.logf("agent %s: read parent registration: %v\n", replyID, err)
	return false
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

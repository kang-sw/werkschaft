package execjob

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// LockDomainProbe is an optional projector capability used at stop boundaries.
// It never fences: absent records and OS-proven empty domains return true.
// Unknown identities, failed OS proofs and non-empty domains return false/error.
type LockDomainProbe interface {
	DomainEmpty(lane, domain string) (bool, error)
}

func (h *Hosted) rememberOrphanLock(info wsholder.Info) {
	var s hostedHolderSession
	if json.Unmarshal(info.Session, &s) != nil || s.LockDomain == "" {
		return
	}
	h.mu.Lock()
	if h.lockOrphans == nil {
		h.lockOrphans = map[string]HostedJobRow{}
	}
	h.lockOrphans[info.ID] = HostedJobRow{ID: s.ExecID, Owner: s.Owner, HolderID: info.ID, LockDomain: s.LockDomain, LockLane: s.LockLane, LockProfile: s.LockProfile}
	h.mu.Unlock()
}

func (h *Hosted) lockRows(holder string) []HostedJobRow {
	h.mu.Lock()
	defer h.mu.Unlock()
	rows := []HostedJobRow{}
	for _, j := range h.jobs {
		if j.row.LockDomain != "" && (holder == "" || j.row.HolderID == holder) {
			row := j.row
			if j.remoteCleanupPending {
				row.RemoteCleanupState = ""
			}
			rows = append(rows, row)
		}
	}
	for _, row := range h.lockOrphans {
		if holder == "" || row.HolderID == holder {
			rows = append(rows, row)
		}
	}
	return rows
}

func (h *Hosted) lockFailure(row HostedJobRow) *wsholder.StopFailure {
	if row.RemoteCleanupProven() {
		return nil
	}
	probe, ok := h.opts.Locks.(LockDomainProbe)
	var empty bool
	var err error
	if row.LockProfile != "" {
		if remote, supported := h.opts.Locks.(interface {
			DomainEmptyProfile(profile, lane, domain string) (bool, error)
		}); supported {
			empty, err = remote.DomainEmptyProfile(row.LockProfile, row.LockLane, row.LockDomain)
		} else {
			err = fmt.Errorf("remote profile %q cleanup has not been acknowledged", row.LockProfile)
		}
	} else if ok {
		empty, err = probe.DomainEmpty(row.LockLane, row.LockDomain)
	} else {
		err = errors.New("lock domain emptiness probe is unavailable")
	}
	if empty && err == nil {
		return nil
	}
	message := "the locked job's containment domain is not proven empty"
	if err != nil {
		message += ": " + err.Error()
	}
	session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: row.ID, Owner: row.Owner, LockDomain: row.LockDomain, LockLane: row.LockLane, LockProfile: row.LockProfile})
	return &wsholder.StopFailure{Info: wsholder.Info{ID: row.HolderID, Session: session}, LockDomain: row.LockDomain, Error: message}
}

// LockSurvivors is the full-quit hook. Terminal rows remain eligible: a
// controller exit alone cannot prove that its detached domain ended. No
// automatic kill of Alive/Unknown supervisors is authorized by this census.
func (h *Hosted) LockSurvivors() []wsholder.StopFailure {
	failures := []wsholder.StopFailure{}
	for _, row := range h.lockRows("") {
		if failure := h.lockFailure(row); failure != nil {
			failures = append(failures, *failure)
		}
	}
	sort.Slice(failures, func(i, j int) bool { return failures[i].LockDomain < failures[j].LockDomain })
	return failures
}

func (h *Hosted) reapHolderLocks(holder string) error {
	var result error
	for _, row := range h.lockRows(holder) {
		if h.opts.Locks != nil {
			h.opts.Locks.Untrack(row.LockDomain)
		}
		if failure := h.lockFailure(row); failure != nil {
			result = errors.Join(result, fmt.Errorf("%s: %s", row.LockDomain, failure.Error))
		} else {
			h.mu.Lock()
			delete(h.lockOrphans, holder)
			h.mu.Unlock()
		}
	}
	return result
}

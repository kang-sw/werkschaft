package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslockremote"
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

// knownTerminalState is the closed set of persisted terminal states a
// remote-unverified override may consider. HostedJobRow.Terminal alone also
// accepts empty and unknown states, which stay fail-closed.
func knownTerminalState(state string) bool {
	switch state {
	case HostedExited, HostedStopped, HostedFailed, HostedLost, HostedTimedOut:
		return true
	}
	return false
}

// remoteUnverifiedTerminalRow reports whether row is exactly a durable
// known-terminal remote row with no cleanup proof recorded: known terminal
// state, nonempty domain, a safe (validated) remote profile, and empty raw
// cleanup state. It reads no Session data.
func remoteUnverifiedTerminalRow(row HostedJobRow) bool {
	return knownTerminalState(row.State) && row.LockDomain != "" &&
		row.RemoteCleanupState == "" && wslockremote.ValidateProfileName(row.LockProfile) == nil
}

// lockCensusEntry is one census row plus the facts the remote-unverified
// marker needs beyond the census copy: the raw (pre-blanking) cleanup state,
// whether proof is pending a terminal Put, whether a qualifying blank
// terminal snapshot was durably persisted, and whether the row is an orphan
// (orphans are never durable job rows and never carry the marker).
type lockCensusEntry struct {
	row               HostedJobRow // Census copy: pending proof is blanked.
	rawCleanupState   string
	pending           bool
	durableUnverified bool
	orphan            bool
}

func (e lockCensusEntry) remoteUnverifiedTerminal() bool {
	if e.orphan || e.pending || !e.durableUnverified {
		return false
	}
	if e.rawCleanupState != "" || e.row.RemoteCleanupState != "" {
		return false
	}
	return remoteUnverifiedTerminalRow(e.row)
}

func (h *Hosted) lockCensusEntries(holder string) []lockCensusEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	entries := []lockCensusEntry{}
	for _, j := range h.jobs {
		if j.row.LockDomain != "" && (holder == "" || j.row.HolderID == holder) {
			entry := lockCensusEntry{
				rawCleanupState:   j.row.RemoteCleanupState,
				pending:           j.remoteCleanupPending,
				durableUnverified: j.durableRemoteUnverifiedTerminal.Load(),
			}
			row := j.row
			if j.remoteCleanupPending {
				row.RemoteCleanupState = ""
			}
			entry.row = row
			entries = append(entries, entry)
		}
	}
	for _, row := range h.lockOrphans {
		if holder == "" || row.HolderID == holder {
			entries = append(entries, lockCensusEntry{row: row, rawCleanupState: row.RemoteCleanupState, orphan: true})
		}
	}
	return entries
}

func (h *Hosted) lockRows(holder string) []HostedJobRow {
	entries := h.lockCensusEntries(holder)
	rows := make([]HostedJobRow, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, e.row)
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
	return &wsholder.StopFailure{Info: wsholder.Info{ID: row.HolderID, Session: session}, LockDomain: row.LockDomain, LockProfile: row.LockProfile, RemoteCleanupState: row.RemoteCleanupState, Error: message}
}

// LockSurvivors is the full-quit hook. Terminal rows remain eligible: a
// controller exit alone cannot prove that its detached domain ended. No
// automatic kill of Alive/Unknown supervisors is authorized by this census.
func (h *Hosted) LockSurvivors() []wsholder.StopFailure {
	failures := []wsholder.StopFailure{}
	for _, entry := range h.lockCensusEntries("") {
		if failure := h.lockFailure(entry.row); failure != nil {
			if entry.remoteUnverifiedTerminal() {
				failure.RemoteUnverifiedTerminal = true
				failure.LockProfile = entry.row.LockProfile
				failure.RemoteCleanupState = ""
			}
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

// fenceStoppedLock is explicit stop authority, unlike the passive shutdown census.
// Fence terminates the domain even when peer controllers pin its named job handle.
func (h *Hosted) fenceStoppedLock(j *hostedJob) error {
	h.mu.Lock()
	row := j.row
	h.mu.Unlock()
	if row.LockDomain == "" || row.LockProfile != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var empty bool
	var err error
	if f, ok := h.opts.Locks.(interface {
		FenceDomain(context.Context, string, string) (bool, error)
	}); ok {
		empty, err = f.FenceDomain(ctx, row.LockLane, row.LockDomain)
	} else {
		err = errors.New("lock domain fencer is unavailable")
	}
	var failure error
	if !empty || err != nil {
		failure = fmt.Errorf("locked domain %s is not proven empty after explicit stop (domain remained non-empty or OS proof is unavailable)", row.LockDomain)
		if err != nil {
			failure = fmt.Errorf("%w: %v", failure, err)
		}
	}
	const caveat = "job_breakaway enabled: broken-away helpers are outside JobObject accounting"
	fencePrefix := fmt.Sprintf("locked domain %s is not proven empty after explicit stop", row.LockDomain)
	stripFenceSegment := func(s string) string {
		if strings.HasPrefix(s, fencePrefix) {
			return ""
		}
		if idx := strings.Index(s, "; "+fencePrefix); idx >= 0 {
			return s[:idx]
		}
		return s
	}
	h.mu.Lock()
	baseErr := stripFenceSegment(j.row.Error)
	nextErr := baseErr
	if failure != nil {
		if nextErr != "" {
			nextErr += "; "
		}
		nextErr += failure.Error()
	}

	baseNotice := stripFenceSegment(j.row.LockNotice)
	if baseNotice == caveat {
		baseNotice = ""
	} else {
		baseNotice = strings.TrimSuffix(baseNotice, "; "+caveat)
	}
	nextNotice := baseNotice
	if failure != nil {
		if nextNotice != "" {
			nextNotice += "; "
		}
		nextNotice += failure.Error()
	}
	if row.LockJobBreakaway {
		if nextNotice != "" {
			nextNotice += "; "
		}
		nextNotice += caveat
	}

	changed := nextErr != j.row.Error || nextNotice != j.row.LockNotice
	if !changed {
		h.mu.Unlock()
		return failure
	}
	j.row.Error = nextErr
	j.row.LockNotice = nextNotice
	saved, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.save(j, saved, rev)
	return failure
}

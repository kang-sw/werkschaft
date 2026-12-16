package wsdashboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// SetLockHistory binds eagerly; CloseLockHistory closes the bound store after Hosted.
func (d *Daemon) SetLockHistory(h *wslockhistory.Store) {
	d.lockHistoryOpenMu.Lock()
	defer d.lockHistoryOpenMu.Unlock()
	if !d.lockHistoryClosed {
		d.lockHistory.Store(h)
	}
}

// SetLockHistoryOpener registers a cold history store without touching disk.
func (d *Daemon) SetLockHistoryOpener(open func() (*wslockhistory.Store, error)) {
	d.lockHistoryOpenMu.Lock()
	defer d.lockHistoryOpenMu.Unlock()
	if !d.lockHistoryClosed && !d.lockHistoryAttempted {
		d.lockHistoryOpen = open
	}
}

func (d *Daemon) lockHistoryStore() *wslockhistory.Store {
	d.lockHistoryOpenMu.Lock()
	defer d.lockHistoryOpenMu.Unlock()
	if d.lockHistoryClosed {
		return nil
	}
	if h := d.lockHistory.Load(); h != nil {
		return h
	}
	if !d.lockHistoryAttempted && d.lockHistoryOpen != nil {
		d.lockHistoryAttempted = true
		open := d.lockHistoryOpen
		d.lockHistoryOpen = nil
		// Open's startup prune may notify while openMu is held; Record may notify
		// while lockHistoryMu is held. LockHistoryChanged -> Projector.Changed only
		// bumps RAM revision and closes its watch channel under the projector mutex.
		// It never synchronously calls a history consumer, so neither mutex re-enters.
		h, err := open()
		if err != nil {
			if d.log != nil {
				fmt.Fprintf(d.log, "dashboard: execution history unavailable: %v\n", err)
			}
			return nil
		}
		d.lockHistory.Store(h)
	}
	return d.lockHistory.Load()
}

// CloseLockHistory refuses future opens, including when history was never used.
func (d *Daemon) CloseLockHistory() error {
	d.lockHistoryOpenMu.Lock()
	defer d.lockHistoryOpenMu.Unlock()
	d.lockHistoryClosed = true
	d.lockHistoryOpen = nil
	if h := d.lockHistory.Swap(nil); h != nil {
		return h.Close()
	}
	return nil
}

// LockHistoryChanged shares the projector's memory-only watch with live changes.
func (d *Daemon) LockHistoryChanged() {
	if svc := d.LockService(); svc != nil {
		if p := svc.LockProjection(); p != nil {
			p.Changed()
		}
	}
}
func (d *Daemon) recordLockHistory(e wslockhistory.Entry) error {
	d.lockHistoryMu.Lock()
	defer d.lockHistoryMu.Unlock()
	return d.recordLockHistoryLocked(e)
}

func (d *Daemon) recordLockHistoryLocked(e wslockhistory.Entry) error {
	if h := d.lockHistoryStore(); h != nil {
		if svc := d.LockService(); svc != nil {
			if p := svc.LockProjection(); p != nil {
				e.Outcome = wslock.MergeOutcome(p.LockOutcome(e.AttemptID), e.Outcome)
			}
		}
		_, _, err := h.Record(e)
		return err
	}
	return nil
}

// RecordLockFinished is the direct in-process HostedOptions.LockFinished sink.
// Controller wakes may enrich this row later, or may already have inserted it.
func (d *Daemon) RecordLockFinished(f execjob.LockFinish) {
	e := wslockhistory.Entry{AttemptID: f.Domain, HostID: f.Profile, Lane: f.Lane, ExecID: f.ExecID, Owner: f.Owner,
		Outcome: f.Outcome, ExitCode: f.ExitCode, Signal: f.Signal, Command: f.Command, CallReason: f.CallReason, Cwd: f.Cwd,
		TimeoutSec: f.TimeoutSec, SyncDirs: f.Sync, FetchPaths: f.Fetch, FetchStatus: f.FetchStatus,
		Exclusive: f.Exclusive, Priority: f.Priority, JobBreakaway: f.JobBreakaway}
	// Hosted start is the holder spawn clock, not proof of lock acquisition.
	if f.Outcome != wslock.OutcomeCancelled && !f.StartedAt.IsZero() {
		e.StartedAt = f.StartedAt.UnixMilli()
	}
	if !f.FinishedAt.IsZero() {
		e.FinishedAt = f.FinishedAt.UnixMilli()
	}
	if err := d.recordLockHistory(e); err != nil && d.log != nil {
		fmt.Fprintf(d.log, "dashboard: execution history: %v\n", err)
	}
}

// SetLockProfiles replaces the configured host names in memory. Configuration
// reloads call this off the GET path; no profile probe or filesystem read occurs
// when rendering the timeline. Names alone never authorize identity evidence.
func (d *Daemon) SetLockProfiles(names []string) {
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	d.setLockProfilesLocked(names, nil)
}

func (d *Daemon) setLockProfilesLocked(names []string, fingerprints map[string]string) {
	next := []string{}
	seen := map[string]bool{}
	for _, name := range names {
		if name != "local" && !seen[name] && wslockremote.ValidateProfileName(name) == nil {
			seen[name] = true
			next = append(next, name)
		}
	}
	sort.Strings(next)
	old := d.lockProfiles.Swap(&next)
	previous := map[string]string{}
	if current := d.lockProfileFingerprints.Load(); current != nil {
		previous = *current
	}
	admitted := make(map[string]string, len(next))
	for _, name := range next {
		if fp := fingerprints[name]; fp != "" {
			admitted[name] = fp
		}
	}
	fingerprints = admitted
	d.lockProfileFingerprints.Store(&fingerprints)
	d.lockIdentityEpoch.Add(1)
	d.lockIdentityMemos = nil
	if svc := d.LockService(); svc != nil {
		if p := svc.LockProjection(); p != nil {
			p.SetProfileFingerprints(fingerprints)
			p.SetConfiguredProfiles(next)
		}
	}
	if old == nil || !reflect.DeepEqual(*old, next) {
		d.LockHistoryChanged()
	}
	d.reconcileLockMetrics(false, previous)
}
func (d *Daemon) loadLockProfiles() {
	d.lockProfileLoadMu.Lock()
	defer d.lockProfileLoadMu.Unlock()
	opts := wsconfig.Options{}
	if d.config != nil {
		opts = d.config.Options
	}
	raw, _ := wsconfig.GlobalOverride(opts, wslockremote.ProfilesConfigKey)
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		profiles = nil
	}
	names := make([]string, 0, len(profiles))
	fingerprints := make(map[string]string, len(profiles))
	for name, profile := range profiles {
		names = append(names, name)
		fingerprints[name] = profile.IdentityFingerprint()
	}
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	d.setLockProfilesLocked(names, fingerprints)
}

// finishLockFence serializes the attribution commit with history insertion,
// including a completion that sampled its outcome before the fence returned.
func (d *Daemon) finishLockFence(domain string, success bool) {
	d.lockHistoryMu.Lock()
	defer d.lockHistoryMu.Unlock()
	if svc := d.LockService(); svc != nil {
		svc.LockProjection().EndFence(domain, success)
	}
	if !success {
		return
	}
	if h := d.lockHistoryStore(); h != nil {
		for _, e := range h.Snapshot().Entries {
			if e.AttemptID == domain {
				e.Outcome = wslock.OutcomeFenced
				if _, _, err := h.Record(e); err != nil && d.log != nil {
					fmt.Fprintf(d.log, "dashboard: fenced history: %v\n", err)
				}
				break
			}
		}
	}
}

// drainExternalGone runs outside the projector lock; recording consults attribution.
func (d *Daemon) drainExternalGone(p *wslockview.Projector) {
	for _, e := range p.DrainExternalGone() {
		err := d.recordLockHistory(wslockhistory.Entry{AttemptID: e.AttemptID, HostID: e.HostID, Lane: e.Lane, Owner: e.Owner, PID: e.PID, External: true, Outcome: wslock.OutcomeReleased, StartedAt: e.StartedAt, FinishedAt: e.FinishedAt})
		if err != nil && d.log != nil {
			fmt.Fprintf(d.log, "dashboard: external execution history: %v\n", err)
		}
	}
}

func remoteHolderPID(raw json.RawMessage) int {
	var identity wslock.Identity
	_ = json.Unmarshal(raw, &identity)
	return identity.PID
}

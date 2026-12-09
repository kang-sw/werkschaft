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

// SetLockHistory binds a daemon-owned store; its owner closes it after Hosted.
func (d *Daemon) SetLockHistory(h *wslockhistory.Store) { d.lockHistory.Store(h) }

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
	if h := d.lockHistory.Load(); h != nil {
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
		Outcome: f.Outcome, ExitCode: f.ExitCode, Signal: f.Signal, Command: f.Command, Cwd: f.Cwd,
		TimeoutSec: f.TimeoutSec, SyncDirs: f.Sync, FetchPaths: f.Fetch, FetchStatus: f.FetchStatus,
		Exclusive: f.Exclusive, Priority: f.Priority, JobBreakaway: f.JobBreakaway}
	if !f.StartedAt.IsZero() {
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
// when rendering the timeline.
func (d *Daemon) SetLockProfiles(names []string) {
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
	if old == nil || !reflect.DeepEqual(*old, next) {
		d.LockHistoryChanged()
	}
}
func (d *Daemon) loadLockProfiles() {
	opts := wsconfig.Options{}
	if d.config != nil {
		opts = d.config.Options
	}
	raw, _ := wsconfig.GlobalOverride(opts, wslockremote.ProfilesConfigKey)
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return
	}
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	d.SetLockProfiles(names)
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
	if h := d.lockHistory.Load(); h != nil {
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

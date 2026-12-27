package wsdashboard

import (
	"reflect"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// lockIdentityMemo belongs to one transport connection. A repeated startup
// declaration must not roll back newer live job evidence. A clear, reload,
// projector replacement or reconnect makes the next frame first evidence again.
type lockIdentityMemo struct {
	projector   *wslockview.Projector
	epoch       uint64
	fingerprint string
	queueID     string
	lanes       map[string]wslock.DeclaredLane
}

func (d *Daemon) lockFingerprint(profile string) string {
	if current := d.lockProfileFingerprints.Load(); current != nil {
		return (*current)[profile]
	}
	return ""
}

// Caller holds lockIdentityMu. Reconcile before publishing the service. The
// service owner opens the optional cache; an absent first config generation
// must leave its private startup restore intact.
func (d *Daemon) bindLockIdentity(svc LockService) {
	if svc == nil {
		return
	}
	p := svc.LockProjection()
	if p == nil {
		return
	}
	if current := d.lockProfileFingerprints.Load(); current != nil {
		p.SetProfileFingerprints(*current)
	}

	if names := d.lockProfiles.Load(); names != nil {
		p.SetConfiguredProfiles(*names)
	}
}

// LockHosts reads one configuration generation, including profiles that have
// no telemetry or whose projector failed to open.
func (d *Daemon) LockHosts() []execjob.LockHost {
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	names := d.lockProfiles.Load()
	if names == nil || len(*names) == 0 {
		return nil
	}
	var p *wslockview.Projector
	if svc := d.LockService(); svc != nil {
		p = svc.LockProjection()
	}
	now := time.Now
	if d.lockMetrics != nil {
		now = d.lockMetrics.clock.now
	}
	return p.CachedLockHosts(*names, now())
}

// Observe only captured, current-generation evidence. All operations here read
// RAM or enqueue an actual delta; SQLite writes run on the projector's writer.
// Never call while holding the metrics mutex.
func (d *Daemon) observeLockTelemetry(profile string, frame wslockremote.TelemetryFrame, sample lockLaneSample, memo *lockIdentityMemo) {
	if frame.ProfileFingerprint == "" || (frame.QueueID == "" && sample.lanes == nil) {
		return
	}
	d.lockIdentityMu.Lock()
	defer d.lockIdentityMu.Unlock()
	if d.lockFingerprint(profile) != frame.ProfileFingerprint {
		return
	}
	svc := d.LockService()
	if svc == nil {
		return
	}
	p := svc.LockProjection()
	if p == nil {
		return
	}
	// The identity memo suppresses repeat declarations only. An identical
	// full snapshot (even {}) renews the host observation on every frame.
	if sample.lanes != nil {
		p.ObserveRemoteLanes(profile, frame.ProfileFingerprint, sample.lanes, sample.at)
	}
	if frame.QueueID == "" {
		return
	}
	if memo == nil {
		if d.lockIdentityMemos == nil {
			d.lockIdentityMemos = map[string]*lockIdentityMemo{}
		}
		memo = d.lockIdentityMemos[profile]
		if memo == nil {
			memo = &lockIdentityMemo{}
			d.lockIdentityMemos[profile] = memo
		}
	}
	epoch := d.lockIdentityEpoch.Load()
	if memo.projector == p && memo.epoch == epoch &&
		memo.fingerprint == frame.ProfileFingerprint && memo.queueID == frame.QueueID &&
		reflect.DeepEqual(memo.lanes, frame.DeclaredLanes) &&
		p.RemoteIdentityLive(profile, frame.ProfileFingerprint) {
		return
	}
	p.ObserveRemoteIdentity(profile, frame.ProfileFingerprint, frame.QueueID, frame.DeclaredLanes)
	*memo = lockIdentityMemo{projector: p, epoch: epoch, fingerprint: frame.ProfileFingerprint,
		queueID: frame.QueueID, lanes: wslock.CloneDeclaredLanes(frame.DeclaredLanes)}
}

// Reloads cancel old transports proactively. Their owners join before starting
// replacements; the existing last-modal deadline still bounds demand.
func (d *Daemon) reconcileLockMetrics(replace bool, previous map[string]string) {
	if m := d.lockMetrics; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		for profile := range m.hosts {
			if profile != lockMetricsLocalHost && (replace || !d.lockProfileConfigured(profile) || previous[profile] != d.lockFingerprint(profile)) {
				delete(m.hosts, profile)
			}
		}
		streamer, capable := d.LockService().(LockTelemetryStreamer)
		for profile, remote := range m.remotes {
			if !capable || !d.lockProfileConfigured(profile) {
				delete(m.hosts, profile)
				m.stopRemoteLocked(remote)
				continue
			}
			remote.streamer = streamer
			if replace || remote.fingerprint != d.lockFingerprint(profile) {
				delete(m.hosts, profile)
				remote.cancel()
			}
		}
		m.invalidateModalLocked()
	}
}

func (d *Daemon) lockProfileConfigured(profile string) bool {
	if names := d.lockProfiles.Load(); names != nil {
		for _, name := range *names {
			if name == profile {
				return true
			}
		}
	}
	return false
}

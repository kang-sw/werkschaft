package wsdashboard

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// A cancelled stream remains registered until its transport has joined. A
// modal reopening during teardown requests a replacement, never a second SSH.
type lockMetricsRemote struct {
	daemon      *Daemon
	fingerprint string
	ctx         context.Context
	cancel      context.CancelFunc
	streamer    LockTelemetryStreamer
	lastModal   time.Time
	wanted      bool
	status      string
	err         string
	retry       int
}

func (m *lockMetricsManager) invalidateModalLocked() {
	for key := range m.cache {
		if key.scope == lockMetricsScopeModal {
			delete(m.cache, key)
		}
	}
}

// Called even for a reused modal answer. Profile config and the service are
// already in memory; the actual transport starts outside the request's lock.
func (m *lockMetricsManager) ensureRemotesLocked(d *Daemon, now time.Time) {
	var profiles []string
	if names := d.lockProfiles.Load(); names != nil {
		profiles = *names
	}
	if !slices.Equal(profiles, m.remoteProfiles) {
		m.remoteProfiles = slices.Clone(profiles)
		m.invalidateModalLocked()
	}
	streamer, capable := d.LockService().(LockTelemetryStreamer)
	for profile, remote := range m.remotes {
		if !capable || !slices.Contains(profiles, profile) {
			m.stopRemoteLocked(remote)
		}
	}
	if !capable {
		return
	}
	for _, profile := range profiles {
		if remote := m.remotes[profile]; remote != nil {
			if remote.fingerprint != d.lockFingerprint(profile) {
				remote.cancel()
				delete(m.hosts, profile)
			}
			remote.lastModal, remote.wanted, remote.streamer = now, true, streamer
			if remote.ctx.Err() != nil {
				remote.status, remote.err = lockHostConnecting, ""
				m.invalidateModalLocked()
			}
			continue
		}
		m.startRemoteLocked(d, profile, streamer, now)
	}
}

func (m *lockMetricsManager) startRemoteLocked(d *Daemon, profile string, streamer LockTelemetryStreamer, now time.Time) {
	ctx, cancel := context.WithCancel(context.Background())
	remote := &lockMetricsRemote{daemon: d, fingerprint: d.lockFingerprint(profile), ctx: ctx, cancel: cancel, streamer: streamer,
		lastModal: now, wanted: true, status: lockHostConnecting}
	m.remotes[profile] = remote
	m.invalidateModalLocked()
	m.remoteWG.Add(1)
	go m.runRemote(profile, remote)
}

func (m *lockMetricsManager) stopRemoteLocked(remote *lockMetricsRemote) {
	remote.wanted = false
	remote.status, remote.err = lockHostUnavailable, ""
	remote.cancel()
	m.invalidateModalLocked()
}

// The existing sampler's timer visits the exact modal idle deadline. No
// additional always-on timer or goroutine is needed to expire remote demand.
func (m *lockMetricsManager) expireRemotesLocked(now time.Time) {
	for _, remote := range m.remotes {
		if remote.wanted && now.Sub(remote.lastModal) >= lockMetricsIdle {
			m.stopRemoteLocked(remote)
		}
	}
}

func (m *lockMetricsManager) runRemote(profile string, remote *lockMetricsRemote) {
	defer m.remoteWG.Done()
	defer func() {
		remote.cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.remotes, profile)
		// Reopen only after StreamRemoteTelemetry has reaped the old child.
		if !m.closed && remote.wanted && m.clock.now().Sub(remote.lastModal) < lockMetricsIdle {
			m.startRemoteLocked(remote.daemon, profile, remote.streamer, remote.lastModal)
		}
	}()
	backoff := [...]time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}
	for remote.ctx.Err() == nil {
		// The streamer may block on bootstrap, SSH or decoding. None of those
		// operations may own the manager mutex or stall local metrics.
		m.mu.Lock()
		// A resumed machine can make both the retry and idle timer ready at
		// once. Recheck demand here so retry scheduling cannot win that race.
		m.expireRemotesLocked(m.clock.now())
		if m.closed || remote.ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		streamer := remote.streamer
		m.mu.Unlock()
		memo := lockIdentityMemo{}
		err := streamer.StreamRemoteTelemetry(remote.ctx, profile, LockTelemetryCallbacks{
			Hello: func(fingerprint, queueID string, lanes map[string]wslockremote.DeclaredLane) {
				m.mu.Lock()
				stopped := m.closed || remote.ctx.Err() != nil
				m.mu.Unlock()
				if stopped {
					return
				}
				remote.daemon.observeLockTelemetry(profile, wslockremote.TelemetryFrame{
					ProfileFingerprint: fingerprint, QueueID: queueID, DeclaredLanes: lanes,
				}, lockLaneSample{}, &memo)
			},
			Frame: func(frame wslockremote.TelemetryFrame) {
				m.mu.Lock()
				if m.closed || remote.ctx.Err() != nil {
					m.mu.Unlock()
					return
				}
				sample := m.ingestRemoteLocked(LockTelemetryBody{Profile: profile, Frame: frame})
				remote.retry, remote.status, remote.err = 0, lockHostOK, ""
				m.mu.Unlock()
				remote.daemon.observeLockTelemetry(profile, frame, sample, &memo)
			},
		})
		m.mu.Lock()
		if m.closed || remote.ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		remote.status = lockHostError
		remote.err = "remote telemetry stream ended"
		if err != nil {
			remote.err = strings.Join(strings.Fields(err.Error()), " ")
			message := []rune(remote.err)
			remote.err = string(message[:min(len(message), 240)])
		}
		if errors.Is(err, wslockremote.ErrRemoteTelemetryUnsupported) {
			remote.status = lockHostUnavailable
			remote.err = "Remote telemetry unavailable; upgrade the remote ws-mcp binary."
		}
		delay := backoff[remote.retry]
		remote.retry = min(remote.retry+1, len(backoff)-1)
		m.invalidateModalLocked()
		m.mu.Unlock()
		timer := m.clock.timer(delay)
		select {
		case <-remote.ctx.Done():
			timer.Stop()
			return
		case <-timer.C():
			timer.Stop()
		}
	}
}

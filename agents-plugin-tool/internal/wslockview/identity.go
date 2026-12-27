package wslockview

import (
	"reflect"
	"sort"

	"github.com/kang-sw/devenv/internal/wslock"
)

type identityRecord struct {
	Fingerprint string                         `json:"fingerprint"`
	QueueID     string                         `json:"queue_id"`
	Lanes       map[string]wslock.DeclaredLane `json:"declared_lanes,omitempty"`
}

func (p *Projector) acceptIdentity(profile, fingerprint string) bool {
	return !p.closed && profile != "" && fingerprint != "" &&
		p.profileFingerprints[profile] == fingerprint &&
		(p.configuredProfiles == nil || p.configuredProfiles[profile])
}

// SetProfileFingerprints reconciles a complete configuration generation before
// cached evidence is exposed. Fingerprints invalidate evidence; they never merge pools.
func (p *Projector) SetProfileFingerprints(current map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return
	}
	next := make(map[string]string, len(current))
	p.configuredProfiles = map[string]bool{}
	for name, fp := range current {
		if name != "" && fp != "" {
			next[name] = fp
			p.configuredProfiles[name] = true
		}
	}
	for name, fp := range p.profileFingerprints {
		if next[name] != fp {
			p.clearRemoteIdentity(name)
		}
	}
	p.profileFingerprints = next
	for name, record := range p.identityRestore {
		if next[name] == record.Fingerprint && next[name] != "" {
			p.installRemoteIdentity(name, record.QueueID, record.Lanes, false)
		} else if p.identityCache != nil {
			p.identityCache.enqueue(name, nil)
		}
	}
	p.identityRestore = nil
	p.publishRemoteIdentity()
}

// RemoteIdentityLive reads current-generation verification in RAM. Ingest owners
// may skip a repeated stream snapshot only while this remains true.
func (p *Projector) RemoteIdentityLive(profile, fingerprint string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.acceptIdentity(profile, fingerprint) && p.remoteQueueIDs[profile] != "" && p.remoteIdentityLive[profile]
}

// ObserveRemoteIdentity accepts current-generation telemetry without snapshots or
// file I/O. Missing queue identity is legacy telemetry, never evidence of a clear.
func (p *Projector) ObserveRemoteIdentity(profile, fingerprint, queueID string, lanes map[string]wslock.DeclaredLane) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.acceptIdentity(profile, fingerprint) || queueID == "" {
		return false
	}
	if !p.applyRemoteIdentity(profile, fingerprint, queueID, lanes, nil, false) {
		return false
	}
	changed := p.publishRemoteIdentity()
	p.publishHUD()
	return changed
}

// normalizeIdentityLanes is shared by wake, telemetry and cache recovery.
// Sorted names make aliases deterministic, including malformed mixed spellings.
func normalizeIdentityLanes(lanes map[string]wslock.DeclaredLane, known *bool) map[string]wslock.DeclaredLane {
	if lanes == nil {
		return nil
	}
	out := map[string]wslock.DeclaredLane{}
	names := make([]string, 0, len(lanes))
	for name := range lanes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		d := lanes[name]
		norm, err := wslock.NormalizeLane(name)
		if err != nil || d.Capacity <= 0 {
			continue
		}
		if !d.KnownCapacity() || d.CapacityKnown == nil && known != nil && !*known {
			no := false
			d.CapacityKnown = &no
		} else if d.CapacityKnown != nil {
			v := *d.CapacityKnown
			d.CapacityKnown = &v
		}
		d.Capacity = min(d.Capacity, wslock.MaxLaneSlots)
		out[norm] = d
	}
	return out
}

func (p *Projector) installRemoteIdentity(profile, queueID string, lanes map[string]wslock.DeclaredLane, live bool) {
	if p.remoteQueueIDs == nil {
		p.remoteQueueIDs = map[string]string{}
	}
	if p.remoteIdentityLive == nil {
		p.remoteIdentityLive = map[string]bool{}
	}
	if p.declaredLanes == nil {
		p.declaredLanes = map[string]map[string]wslock.DeclaredLane{}
	}
	if p.remoteCapacityKnown == nil {
		p.remoteCapacityKnown = map[string]bool{}
	}
	if queueID == "" {
		delete(p.remoteQueueIDs, profile)
	} else {
		p.remoteQueueIDs[profile] = queueID
	}
	p.remoteIdentityLive[profile] = live && queueID != ""
	if lanes == nil {
		delete(p.declaredLanes, profile)
	} else {
		p.declaredLanes[profile] = lanes
	}
	p.remoteCapacityKnown[profile] = wslock.DeclaredCapacityKnown(lanes)
}

func (p *Projector) clearRemoteIdentity(profile string) {
	delete(p.remoteQueueIDs, profile)
	delete(p.remoteIdentityLive, profile)
	delete(p.remoteHosts, profile)
	delete(p.declaredLanes, profile)
	delete(p.remoteCapacityKnown, profile)
	if p.identityCache != nil {
		p.identityCache.enqueue(profile, nil)
	}
}

// applyRemoteIdentity changes only evidence, leaving all job details intact.
// Only declaration-bearing wakes can clear; absent legacy fields are a no-op.
func (p *Projector) applyRemoteIdentity(profile, fingerprint, queueID string, lanes map[string]wslock.DeclaredLane, known *bool, wake bool) bool {
	if queueID == "" && lanes == nil && (known == nil || *known) {
		return false
	}
	oldQueue := p.remoteQueueIDs[profile]
	nextQueue := queueID
	if queueID == "" && lanes == nil {
		nextQueue = oldQueue
	}
	table := p.declaredLanes[profile]
	if nextQueue != oldQueue {
		table = nil
	}
	if len(lanes) > 0 {
		table = normalizeIdentityLanes(lanes, known)
	} else if known != nil && !*known {
		table = normalizeIdentityLanes(table, known)
	}
	if !wake && queueID == "" {
		return false
	}
	changed := oldQueue != nextQueue || !reflect.DeepEqual(table, p.declaredLanes[profile])
	live := p.remoteIdentityLive[profile]
	if queueID != "" {
		live = true
	} else if lanes != nil {
		live = false
	}
	fresh := live != p.remoteIdentityLive[profile]
	if !changed && !fresh {
		return false
	}
	p.installRemoteIdentity(profile, nextQueue, table, live)
	if changed && p.identityCache != nil {
		if nextQueue == "" {
			p.identityCache.enqueue(profile, nil)
		} else {
			p.identityCache.enqueue(profile, &identityRecord{Fingerprint: fingerprint, QueueID: nextQueue, Lanes: table})
		}
	}
	return true
}

// publishRemoteIdentity projects RAM only; local lane snapshots and all unrelated
// metrics remain untouched. Caller holds p.mu and publishes the HUD on return.
func (p *Projector) publishRemoteIdentity() bool {
	remote := p.remoteState()
	if reflect.DeepEqual(remote, p.state.Remote) {
		return false
	}
	next := p.state
	next.Remote = remote
	next.Revision++
	p.rememberHUDProjection(next)
	p.state = next
	close(p.changed)
	p.changed = make(chan struct{})
	return true
}

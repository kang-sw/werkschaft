package wsdashboard

import (
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
)

// SetCompanionRemoteBindings attaches the existing mailbox sidecar before
// Companion startup. All reads below use its memory projection.
func (d *Daemon) SetCompanionRemoteBindings(s *wsremote.Store) {
	d.companionRemoteBindings.Store(s)
}

// CompanionRemoteEligible is the narrow exception to Unlisted filtering.
// The callback used by Runner reads live config on every admission.
func (d *Daemon) CompanionRemoteEligible(id string) bool {
	if d == nil || id == "" || id != d.CompanionBrainReplyID() || !d.CompanionConfig().MessengerActive() {
		return false
	}
	host, ok := d.agents.(AgentMetadataHost)
	if !ok {
		return false
	}
	rec, found := host.AgentRecord(id)
	return found && rec.Lead && rec.Parent == nil && rec.CompanionRole == "companion-work" && rec.ClosedAt == "" && rec.HandedOffAt == ""
}

func (d *Daemon) remoteCompanionRole(id string) string {
	if host, ok := d.agents.(AgentMetadataHost); ok {
		if rec, found := host.AgentRecord(id); found {
			return rec.CompanionRole
		}
	}
	return ""
}

// BeginCompanionBrainRemoteHandoff prepares the index and durable binding
// before publication. The caller releases the returned fence only after
// updating runtime identity and SetCompanionBrainReplyID. HTTP OFF writes use
// the same fence, then resolve any retired ID to the published replacement.
func (d *Daemon) BeginCompanionBrainRemoteHandoff(prior, next string) (func(), error) {
	d.companionRemoteMu.Lock()
	if d.index != nil {
		d.index.RefreshSession(next)
	}
	if s := d.companionRemoteBindings.Load(); s != nil {
		if prior == "" {
			// Explicit close clears runtime identity. Find its durable opt-in using
			// the runner's startup-loaded closed summaries rather than another file.
			bindings, err := s.ListBindings()
			if err != nil {
				d.companionRemoteMu.Unlock()
				return nil, err
			}
			var newest time.Time
			if host, ok := d.agents.(AgentMetadataHost); ok {
				for _, row := range bindings {
					rec, found := host.AgentRecord(row.SessionReplyID)
					closed, parseErr := time.Parse(time.RFC3339Nano, rec.ClosedAt)
					if found && parseErr == nil && rec.CompanionRole == "companion-work" && row.Mode == wsremote.RemoteBound &&
						(closed.After(newest) || closed.Equal(newest) && row.SessionReplyID > prior) {
						prior, newest = row.SessionReplyID, closed
					}
				}
			}
		}
		if prior != "" && prior != next {
			if err := s.TransferRemoteBinding(prior, next); err != nil {
				d.companionRemoteMu.Unlock()
				return nil, err
			}
		}
	}
	return d.companionRemoteMu.Unlock, nil
}

func (d *Daemon) remoteBindingTarget(id string, mode wsremote.BindingMode) string {
	if mode == wsremote.Unbound {
		if s := d.companionRemoteBindings.Load(); s != nil {
			return s.BindingTarget(id)
		}
	}
	return id
}

func (d *Daemon) notifyRemoteDirectory() {
	if b := d.remoteBridge.Load(); b != nil {
		b.NotifyDirectoryChanged()
	}
}

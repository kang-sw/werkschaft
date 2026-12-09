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

// CompanionRemoteInit is the passive, RAM-only initial Companion Remote state
// embedded in the local shell page so reload hydrates an active remote_bound
// Brain (or pending post-reset carry-over) without launching Brain.
type CompanionRemoteInit struct {
	ReplyID string `json:"replyId"`
	Enabled bool   `json:"enabled"`
}

// CompanionRemoteInit returns the current in-memory Companion Brain identity
// and remote-bound state without starting a Brain or reading disk.
func (d *Daemon) CompanionRemoteInit() *CompanionRemoteInit {
	if d == nil || d.remoteBridge.Load() == nil {
		return nil
	}
	s := d.companionRemoteBindings.Load()
	if s == nil {
		return nil
	}
	rid := d.CompanionBrainReplyID()
	enabled := false
	if rid != "" {
		mode, err := s.GetBinding(rid)
		enabled = err == nil && mode == wsremote.RemoteBound
	} else {
		source, err := d.companionRemoteCarryOverSource(s)
		enabled = err == nil && source != ""
	}
	return &CompanionRemoteInit{ReplyID: rid, Enabled: enabled}
}

func (d *Daemon) companionRemoteCarryOverSource(s *wsremote.Store) (string, error) {
	// Explicit close clears runtime identity. Find its durable opt-in using
	// the runner's startup-loaded closed summaries rather than another file.
	bindings, err := s.ListBindings()
	if err != nil {
		return "", err
	}
	var prior string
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
	return prior, nil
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
			var err error
			prior, err = d.companionRemoteCarryOverSource(s)
			if err != nil {
				d.companionRemoteMu.Unlock()
				return nil, err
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

// remoteClosedBrainOff permits revoking a retained Reset carry-over without
// making the closed Brain visible or eligible for inbound mail. Caller holds
// companionRemoteMu through this check and the binding write.
func (d *Daemon) remoteClosedBrainOff(id string, mode wsremote.BindingMode) bool {
	if mode != wsremote.Unbound {
		return false
	}
	host, ok := d.agents.(AgentMetadataHost)
	if !ok {
		return false
	}
	rec, found := host.AgentRecord(id)
	if !found || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "companion-work" || rec.ClosedAt == "" {
		return false
	}
	s := d.companionRemoteBindings.Load()
	if s == nil {
		return false
	}
	binding, err := s.GetBinding(id)
	return err == nil && binding == wsremote.RemoteBound
}

// RemoteSessionWakeable is the idle-timeout exception shared by directory
// rendering and ingress. All state is read from existing memory projections.
func (d *Daemon) RemoteSessionWakeable(id string) bool {
	if d == nil || d.index == nil {
		return false
	}
	host, ok := d.agents.(AgentMetadataHost)
	if !ok {
		return false
	}
	rec, found := host.AgentRecord(id)
	if !found || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" || rec.HandedOffAt != "" {
		return false
	}
	if rec.CompanionRole != "" && !d.CompanionRemoteEligible(id) {
		return false
	}
	s, ok := d.index.PeekSession(id)
	if !ok || !s.Hosted || !s.HostStopped || s.HostExitReason != "idle_timeout" || s.EndedAt != "" || s.Lifecycle == SessionArchived || s.Lifecycle == SessionPendingDeletion || s.Hidden {
		return false
	}
	bindings := d.companionRemoteBindings.Load()
	if bindings == nil {
		return false
	}
	mode, err := bindings.GetBinding(id)
	return err == nil && mode == wsremote.RemoteBound
}

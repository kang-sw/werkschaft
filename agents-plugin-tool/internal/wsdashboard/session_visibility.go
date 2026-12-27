package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SessionVisibilityFile is dashboard-owned state, outside both typed rewrite
// domains (agent.json and registration.json). It shares the session's existing
// directory/prune lifetime; old runtimes may display the row normally.
const SessionVisibilityFile = "visibility.json"

// SessionLifecycle is the dashboard's non-visual lifecycle projection. It is
// distinct from registration heartbeat liveness and introduces no new timer.
type SessionLifecycle string

const (
	SessionActiveOn        SessionLifecycle = "active_on"
	SessionAsleep          SessionLifecycle = "asleep"
	SessionArchived        SessionLifecycle = "archived"
	SessionStopped         SessionLifecycle = "stopped"
	SessionPendingDeletion SessionLifecycle = "pending_deletion"
	// SessionChildWaiting is a spawned child agent asleep with no turn: mail
	// wakes it, and it is deleted after agent.child_waiting_days without
	// activity (internal/wsagent agent_tools.go). The runner's State
	// projects it; registrations never derive it.
	SessionChildWaiting SessionLifecycle = "child_waiting"
)

// registrationClosedAt projects authoritative runner closure onto a value copy.
// Heartbeat and visibility cannot reopen a closed record. This projection uses
// already-loaded metadata only; it never reads or repairs registration.json.
func registrationClosedAt(reg Registration, closedAt string) Registration {
	if closedAt != "" {
		reg.EndedAt = closedAt
		reg.HostPID = 0
		reg.SharedHolderID = ""
		reg.HostStopped = true
	}
	return reg
}

func agentClosedAt(agents AgentHost, replyID string) string {
	if host, ok := agents.(AgentClosedAtHost); ok {
		closedAt, _ := host.AgentClosedAt(replyID)
		return closedAt
	}
	if host, ok := agents.(AgentMetadataHost); ok {
		if rec, found := host.AgentRecord(replyID); found {
			return rec.ClosedAt
		}
	}
	return ""
}

// sessionIsChild combines already-loaded ownership projections. A missing
// projection cannot clear child ownership recorded by another source.
func sessionIsChild(s Session, cardBound func(string) bool, agents AgentHost) bool {
	if s.ParentReplyID != "" || (cardBound != nil && cardBound(s.ReplyID)) {
		return true
	}
	if host, ok := agents.(AgentSessionMetaHost); ok {
		if meta, found := host.SessionMeta(s.ReplyID); found && meta.IsChild {
			return true
		}
	}
	if host, ok := agents.(AgentMetadataHost); ok {
		if record, found := host.AgentRecord(s.ReplyID); found && record.Parent != nil {
			return true
		}
	}
	return false
}

// DeriveSessionLifecycle uses runner state for hosted leads: their heartbeat
// can age while the machine sleeps and their holders keep running. EndedAt on
// a hosted lead records its conversation close. Terminal handoff clears Hosted,
// and an external MCP shutdown or worker retirement can also set EndedAt.
func DeriveSessionLifecycle(reg Registration, hidden bool, now time.Time) SessionLifecycle {
	live := false
	if !reg.Hosted {
		live = reg.Live(now)
	}
	return deriveSessionLifecycleWithLive(reg, hidden, live)
}

// deriveSessionLifecycleWithLive is DeriveSessionLifecycle for a caller that
// already evaluated reg.Live. live is read only when reg is not hosted.
func deriveSessionLifecycleWithLive(reg Registration, hidden, live bool) SessionLifecycle {
	if !reg.Hosted {
		if !live {
			return SessionPendingDeletion
		}
		return SessionActiveOn
	}
	if reg.EndedAt != "" {
		// A rolled-back hire also closes its uncommitted lead. Fold that
		// cancelled creation with manually deleted leads.
		return SessionPendingDeletion
	}
	if hidden {
		return SessionArchived
	}
	if !reg.HostStopped {
		return SessionActiveOn
	}
	switch reg.HostExitReason {
	case "stop", "killed", "idle_timeout":
		return SessionAsleep
	case "":
		// A hosted lead can have no process before its first launch.
		if reg.HostStoppedAt == "" && reg.HostExitCode == nil && reg.HostExitSignal == nil {
			return SessionAsleep
		}
	}
	return SessionStopped
}

// ReadSessionHidden restores archived visibility. Absence preserves legacy
// visibility; callers must not turn a read error into permission to launch.
func ReadSessionHidden(dir, replyID string) (bool, error) {
	if !ValidReplyID(replyID) {
		return false, fmt.Errorf("invalid reply-id %q", replyID)
	}
	raw, err := os.ReadFile(filepath.Join(SessionDir(dir, replyID), SessionVisibilityFile))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var state struct {
		Hidden bool `json:"hidden"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return false, err
	}
	return state.Hidden, nil
}

// WriteSessionHidden atomically replaces only the dashboard's sidecar. A
// failed temporary write leaves the last good visibility untouched.
func WriteSessionHidden(dir, replyID string, hidden bool) error {
	if !ValidReplyID(replyID) {
		return fmt.Errorf("invalid reply-id %q", replyID)
	}
	sessionDir := SessionDir(dir, replyID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(struct {
		Hidden bool `json:"hidden"`
	}{hidden})
	if err != nil {
		return err
	}
	return writePrivateFile(sessionDir, SessionVisibilityFile, append(raw, '\n'))
}

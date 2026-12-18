package wsagent

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsext"
)

// SharedHolderID identifies this lead's virtual child, including its
// generation. A dedicated holder has no shared process identity.
func (rec *Record) SharedHolderID() string {
	if rec.Lead && strings.HasPrefix(rec.HolderID, "gs-") {
		return rec.HolderID
	}
	return ""
}

// registration is the conversation's session-registry entry.
func registration(rec Record, now time.Time) wsdashboard.Registration {
	reg := wsdashboard.Registration{
		ReplyID:      rec.ReplyID,
		Project:      rec.Root,
		Harness:      rec.Backend,
		RegisteredAt: rec.CreatedAt,
		HeartbeatAt:  now.UTC().Format(time.RFC3339),
		Agent:        true,
		Unlisted:     !rec.Listed,
	}
	if rec.Lead {
		// A lead session is an ordinary dashboard session: it has a session
		// record (its board, mail, and contacts are read as any lead's) and
		// is listed unless it carries a daemon-managed CompanionRole marker.
		reg.Agent, reg.Unlisted = false, rec.CompanionRole != ""
		reg.Hosted, reg.HostPID = true, rec.HostPID
		reg.SharedHolderID = rec.SharedHolderID()
	}
	if rec.Parent != nil {
		reg.ParentReplyID = rec.Parent.ReplyID
	}
	if rec.ClosedAt != "" {
		reg.EndedAt = rec.ClosedAt
	}
	if rec.RetiredNonRecoverable {
		reg.RetiredNonRecoverable = true
		reg.RedirectTo = rec.RedirectTo
	}
	return reg
}

func (rec Record) heldWorker() bool {
	return wsdashboard.HeldAgentWorker(rec.Lead, rec.HolderID, rec.HandedOffAt)
}

func (rec Record) handedOff() bool {
	return rec.HandedOffAt != "" && !rec.heldWorker()
}

// normalizeExtChatAccess owns its result; empty grants have one omitted wire shape.
func normalizeExtChatAccess(ids []string) ([]string, error) {
	for _, id := range ids {
		if err := wsext.ValidatePluginID(id); err != nil {
			return nil, &requestError{status: http.StatusBadRequest, msg: "invalid ext_chat_access plugin ID"}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (rec Record) nativeDiscardedForClose() bool {
	if rec.NativeDiscardedAt == "" {
		return false
	}
	if rec.ClosedAt != "" {
		closedAt, ce := time.Parse(time.RFC3339, rec.ClosedAt)
		discardAt, de := time.Parse(time.RFC3339, rec.NativeDiscardedAt)
		if ce == nil && de == nil && discardAt.Before(closedAt) {
			return false
		}
	}
	return true
}

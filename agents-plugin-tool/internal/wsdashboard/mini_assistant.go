package wsdashboard

import (
	"context"
	"encoding/json"

	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const miniAssistantRole = "mini-assistant"

// MiniChatSelection is the explicit or resolved composer selection.
type MiniChatSelection struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

type MiniChatUnavailable struct {
	Code    string `json:"code"`
	Harness string `json:"harness"`
	Message string `json:"message"`
}

func (e *MiniChatUnavailable) Error() string { return e.Message }

type MiniChatState struct {
	LeadReplyID        string               `json:"lead_reply_id"`
	MiniReplyID        string               `json:"mini_reply_id"`
	IframeURL          string               `json:"iframe_url"`
	Active             bool                 `json:"active"`
	Running            bool                 `json:"running"`
	Explicit           MiniChatSelection    `json:"explicit"`
	Resolved           MiniChatSelection    `json:"resolved"`
	AvailableHarnesses []string             `json:"available_harnesses"`
	Unavailable        *MiniChatUnavailable `json:"unavailable,omitempty"`
}

// MiniAssistant keeps the dashboard independent of the hosted runner package.
type MiniAssistant interface {
	State(context.Context, string) (MiniChatState, error)
	Ensure(context.Context, string) (MiniChatState, error)
	Send(context.Context, string, string) (MiniChatState, error)
	Stop(context.Context, string) error
	SetHarness(context.Context, string, string, string, string, string) (MiniChatState, error)
	CloseForLead(context.Context, string) error
	IsMiniSession(string) bool
	MiniOwnerOf(string) (string, bool)
	VerifyMiniOwnership(string, string) error
	AvailableHarnesses() []string
}

// SetMiniAssistant runs during startup, before handlers accept requests. The
// delivery callback owns the recipient; it must return only after enqueue.
func (d *Daemon) SetMiniAssistant(mini MiniAssistant, digest func(context.Context, string, string) (string, error)) {
	d.mini, d.miniDigest = mini, digest
}

// Seed from the resident startup snapshot even when no hosted runner is enabled.
// These privacy markers outlive a closed record until its index is pruned.
func (d *Daemon) seedMiniPrivacy(snap *wsmeta.Snapshot) {
	if snap == nil {
		return
	}
	for _, rec := range snap.MiniAssistants {
		if rec.MiniReplyID != "" {
			d.miniPrivate.Store(rec.MiniReplyID, true)
		}
	}
	for id, raw := range snap.Records {
		var rec struct {
			CompanionRole    string `json:"companion_role"`
			MiniOwnerReplyID string `json:"mini_owner_reply_id"`
		}
		if json.Unmarshal(raw.JSON, &rec) == nil && (rec.CompanionRole == miniAssistantRole || rec.MiniOwnerReplyID != "") {
			d.miniPrivate.Store(id, true)
		}
	}
}

func (d *Daemon) isMiniSession(id string) bool {
	if d == nil || id == "" {
		return false
	}
	if _, private := d.miniPrivate.Load(id); private {
		return true
	}
	mini := d.mini != nil && d.mini.IsMiniSession(id)
	if !mini {
		if rec, ok := d.agentRecord(id); ok {
			mini = rec.CompanionRole == miniAssistantRole || rec.MiniOwnerReplyID != ""
		}
	}
	if mini {
		d.miniPrivate.Store(id, true)
	}
	return mini
}

// Only Go code can supply this capability, and even that must prove ownership.
// MCP argument decoding never populates AllowMiniOwner.
func (d *Daemon) miniReadRefusal(id, owner string) error {
	if !d.isMiniSession(id) {
		return nil
	}
	if owner != "" && d.mini != nil && d.mini.VerifyMiniOwnership(owner, id) == nil {
		return nil
	}
	return fmt.Errorf("session %q not found", id)
}

func (d *Daemon) closeMiniBeforePrune(id string) bool {
	if d.mini == nil {
		return true
	}
	rec, ok := d.agentRecord(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return true
	}
	if err := d.mini.CloseForLead(context.Background(), id); err != nil {
		if d.log != nil {
			fmt.Fprintf(d.log, "dashboard: defer owner prune %s: %v\n", id, err)
		}
		return false
	}
	return true
}

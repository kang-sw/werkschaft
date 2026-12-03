package wsdashboard

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

// ExtChatPluginInfo contains public runtime metadata for an allowed plugin.
// Capabilities and limits belong to the plugin, never to conversation rows.
type ExtChatPluginInfo struct {
	PluginID     string              `json:"plugin_id"`
	DisplayName  string              `json:"display_name"`
	Status       string              `json:"status"`
	Capabilities wschat.Capabilities `json:"capabilities,omitempty"`
	Limits       wsext.AdapterLimits `json:"limits,omitempty"`
}

func (d *Daemon) ExtChatService() *wschat.Service { return d.ExtChat() }

// ExtChatAccess reads desired grants from the runner's memory only.
func (d *Daemon) ExtChatAccess(replyID string) []string {
	if d == nil || !ValidReplyID(replyID) {
		return nil
	}
	if host, ok := d.agents.(AgentExtChatHost); ok {
		return slices.Clone(host.ExtChatAccess(replyID))
	}
	if snap, ok := d.agentRecord(replyID); ok && snap.Lead && snap.Parent == nil {
		return slices.Clone(snap.ExtChatAccess)
	}
	return nil
}

// ExtChatSessionLabel uses the bound identity, never a caller-supplied label.
func (d *Daemon) ExtChatSessionLabel(replyID string) string {
	if snap, ok := d.agentRecord(replyID); ok && snap.Label != "" {
		return snap.Label
	}
	return replyID
}

// ExtChatPlugins is an allowlist-scoped RAM projection. It never opens the
// extension cache or re-reads installed manifests.
func (d *Daemon) ExtChatPlugins(allowlist []string) []ExtChatPluginInfo {
	result := []ExtChatPluginInfo{}
	if d == nil || d.extChat == nil {
		return result
	}
	ids := slices.Clone(allowlist)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	d.extChatNamesMu.RLock()
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		if name, ok := d.extChatNames[id]; ok {
			names[id] = name
		}
	}
	d.extChatNamesMu.RUnlock()
	for _, id := range ids {
		name, installed := names[id]
		if !installed {
			continue
		}
		snap, _ := d.extChat.RuntimeSnapshot(id)
		caps, limits := extChatKnownMetadata(snap)
		limits.SupportedReactions = slices.Clone(limits.SupportedReactions)
		capabilities, _ := wschat.ParseCapabilities(caps, limits)
		status := snap.Status
		if !snap.Running {
			status = "stopped"
		}
		result = append(result, ExtChatPluginInfo{PluginID: id, DisplayName: name, Status: status, Capabilities: capabilities, Limits: limits})
	}
	return result
}

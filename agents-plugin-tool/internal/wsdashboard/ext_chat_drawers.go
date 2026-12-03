package wsdashboard

import (
	"context"
	"database/sql"
	"sort"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"net/http"
)

func extChatCapabilitiesKnown(s wsext.PluginSnapshot) bool {
	return s.Enabled && s.Running && s.Capabilities != nil
}
func extChatKnownMetadata(s wsext.PluginSnapshot) ([]string, wsext.AdapterLimits) {
	caps := []string{}
	if !extChatCapabilitiesKnown(s) {
		return caps, wsext.AdapterLimits{}
	}
	caps = append(caps, s.Capabilities...)
	return caps, s.Limits
}

type extChatAvailablePlugin struct {
	PluginID          string              `json:"plugin_id"`
	Name              string              `json:"name"`
	Domains           []string            `json:"domains"`
	Capabilities      []string            `json:"capabilities"`
	CapabilitiesKnown bool                `json:"capabilities_known"`
	Limits            wsext.AdapterLimits `json:"limits"`
	Status            string              `json:"status"`
	Enabled           bool                `json:"enabled"`
}

// Verified manifests enter this small RAM index at startup/install and leave
// on uninstall. Listing drawers never reopens manifests or credential files.
func (d *Daemon) rememberExtChatPlugin(id, name string) {
	d.extChatNamesMu.Lock()
	defer d.extChatNamesMu.Unlock()
	if d.extChatNames == nil {
		d.extChatNames = map[string]string{}
	}
	d.extChatNames[id] = name
}
func (d *Daemon) forgetExtChatPlugin(id string) {
	d.extChatNamesMu.Lock()
	defer d.extChatNamesMu.Unlock()
	delete(d.extChatNames, id)
}
func (d *Daemon) extChatAvailable() []extChatAvailablePlugin {
	d.extChatNamesMu.RLock()
	names := make(map[string]string, len(d.extChatNames))
	for id, name := range d.extChatNames {
		names[id] = name
	}
	d.extChatNamesMu.RUnlock()
	result := []extChatAvailablePlugin{}
	for id, name := range names {
		snap, _ := d.extChat.RuntimeSnapshot(id)
		caps, limits := extChatKnownMetadata(snap)
		domains := []string{}
		for _, cap := range caps {
			if cap == "chat" || cap == "mail" {
				domains = append(domains, cap)
			}
		}
		known := extChatCapabilitiesKnown(snap)
		if known && len(domains) == 0 {
			continue
		}
		status := snap.Status
		if !snap.Running {
			status = "stopped"
		}
		result = append(result, extChatAvailablePlugin{PluginID: id, Name: name, Domains: domains, Capabilities: caps, CapabilitiesKnown: known, Limits: limits, Status: status, Enabled: snap.Enabled})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PluginID < result[j].PluginID })
	return result
}
func (d *Daemon) extChatDrawerView(ctx context.Context, drawer wschat.Drawer) (wschat.DrawerView, error) {
	view, err := d.extChat.DrawerView(ctx, drawer)
	snap, _ := d.extChat.RuntimeSnapshot(drawer.PluginID)
	view.PluginStatus, view.AuthState = snap.Status, snap.AuthState
	if !snap.Running {
		view.PluginStatus = "stopped"
	}
	return view, err
}
func (d *Daemon) extChatFindDrawer(ctx context.Context, id string) (wschat.Drawer, error) {
	drawers, err := d.extChat.Drawers(ctx)
	if err != nil {
		return wschat.Drawer{}, err
	}
	for _, drawer := range drawers {
		if drawer.DrawerID == id {
			return drawer, nil
		}
	}
	return wschat.Drawer{}, sql.ErrNoRows
}
func (d *Daemon) handleExtChatDrawers(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var req struct {
			PluginID       string `json:"plugin_id"`
			Domain         string `json:"domain"`
			WorkspaceExtID string `json:"workspace_ext_id"`
			Label          string `json:"label"`
			Accent         string `json:"accent"`
		}
		if !extChatDecode(w, r, &req) {
			return
		}
		d.extChatNamesMu.RLock()
		_, installed := d.extChatNames[req.PluginID]
		d.extChatNamesMu.RUnlock()
		if !installed {
			extChatError(w, sql.ErrNoRows)
			return
		}
		drawer, err := d.extChat.CreateDrawer(r.Context(), wschat.Drawer{PluginID: req.PluginID, Domain: req.Domain, WorkspaceExtID: req.WorkspaceExtID, Label: req.Label, Accent: req.Accent})
		if err != nil {
			extChatError(w, err)
			return
		}
		view, err := d.extChatDrawerView(r.Context(), drawer)
		if err != nil {
			extChatError(w, err)
			return
		}
		writeJSON(w, 201, map[string]any{"drawer": view})
		return
	}
	drawers, err := d.extChat.Drawers(r.Context())
	if err != nil {
		extChatError(w, err)
		return
	}
	views := make([]wschat.DrawerView, 0, len(drawers))
	for _, drawer := range drawers {
		view, err := d.extChatDrawerView(r.Context(), drawer)
		if err != nil {
			extChatError(w, err)
			return
		}
		views = append(views, view)
	}
	writeJSON(w, 200, map[string]any{"drawers": views, "available_plugins": d.extChatAvailable()})
}
func (d *Daemon) handleExtChatDrawer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("drawer_id")
	if r.Method == "DELETE" {
		if err := d.extChat.DeleteDrawer(r.Context(), id); err != nil {
			extChatError(w, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	var req wschat.DrawerPatch
	if !extChatDecode(w, r, &req) {
		return
	}
	if err := d.extChat.UpdateDrawer(r.Context(), id, req); err != nil {
		extChatError(w, err)
		return
	}
	drawer, err := d.extChatFindDrawer(r.Context(), id)
	if err != nil {
		extChatError(w, err)
		return
	}
	view, err := d.extChatDrawerView(r.Context(), drawer)
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"drawer": view})
}

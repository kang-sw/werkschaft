package wsdashboard

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Private turn material: intentionally outside resource and command catalogs.
//
//go:embed assets/companion/state-machine/optimize-prompt.md
var companionOptimizeProcedure string

// companionOptimizeCommand expands an authorized request into ordinary text.
// A zero status continues through messageWrite's normal send path, never sendCommand.
func (d *Daemon) companionOptimizeCommand(replyID string, req *messageRequest, local bool) (int, any) {
	const command = "optimize-avatar-animation"
	goal := req.Text
	tail, leading := strings.CutPrefix(req.Text, "/"+command)
	if leading && tail != "" {
		r, _ := utf8.DecodeRuneInString(tail)
		leading = unicode.IsSpace(r)
	}
	if req.Command != command && !leading {
		return 0, nil
	}
	if !local {
		return http.StatusForbidden, "avatar optimization runs only from a browser on this machine"
	}
	state := &d.companionStudio
	state.mu.Lock()
	binding := state.byReply[replyID]
	var session CompanionStudioSession
	if binding != nil {
		session = binding.session
	}
	state.mu.Unlock()
	snapshot := d.companionPacks.active.Load()
	var pack *companionPack
	if snapshot != nil {
		pack = snapshot.byID[session.PackID]
	}
	if binding == nil || companionStudioAuthorable(pack) != nil {
		return http.StatusConflict, "open Rig Studio on a local fork of this pack, then submit avatar optimization in its co-author session"
	}
	if leading {
		goal = strings.TrimSpace(tail)
	} else if req.Args != "" {
		goal = req.Args
	}
	// The published manifest includes the pack's clip, expression and gesture catalogs.
	var catalog map[string]json.RawMessage
	_ = json.Unmarshal(pack.manifest, &catalog)
	catalogJSON, _ := json.Marshal(catalog)
	text, ok := companionOptimizeText(companionOptimizeProcedure, session.Cwd, catalogJSON, goal, inboxBodyLimit)
	if !ok {
		return http.StatusBadRequest, "request body too large"
	}
	req.Command, req.Args, req.Text = "", "", text
	return 0, nil
}

// companionOptimizeText builds the expanded turn text within limit bytes. A
// catalog too large to inline is replaced by a pointer to pack.json; false
// means even that text exceeds limit.
func companionOptimizeText(procedure, dir string, catalog []byte, goal string, limit int) (string, bool) {
	const format = "Optimize this avatar's animation behavior.\n\n%s\nPack directory: %s\nActive pack clip/expression/gesture catalog (pack.json):\n%s\n\nUser goal:\n%s"
	text := fmt.Sprintf(format, procedure, dir, catalog, goal)
	if len(text) <= limit {
		return text, true
	}
	note := fmt.Sprintf("(omitted: pack.json is %d bytes, too large to inline; read pack.json in the pack directory)", len(catalog))
	text = fmt.Sprintf(format, procedure, dir, note, goal)
	return text, len(text) <= limit
}

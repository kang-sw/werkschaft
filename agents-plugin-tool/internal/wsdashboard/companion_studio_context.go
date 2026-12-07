package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type companionStudioTweak struct {
	Path   string  `json:"path"`
	Before float64 `json:"before"`
	After  float64 `json:"after"`
	At     string  `json:"at"`
}

// companionStudioVRM is the browser-reported model summary. Lists are bounded
// so the ambient block and inspect payload stay small.
type companionStudioVRM struct {
	Name        string   `json:"name"`
	SpecVersion string   `json:"spec_version"`
	Bones       []string `json:"bones"`
	Expressions []string `json:"expressions"`
}

const (
	companionStudioBonesMax       = 96
	companionStudioExpressionsMax = 128
	companionStudioErrorsMax      = 8
	companionStudioAmbientNames   = 12
)

type companionStudioContext struct {
	companionStudioAwareness
	PackID           string                 `json:"pack_id"`
	SelectionState   string                 `json:"selection_state"`
	ClipKey          string                 `json:"clip_key"`
	ClipPath         string                 `json:"clip_path"`
	SourceKind       string                 `json:"source_kind"`
	Playhead         float64                `json:"playhead_s"`
	Playing          bool                   `json:"playing"`
	Duration         float64                `json:"duration_s"`
	SelectedAt       float64                `json:"selected_at_s"`
	SelectedCue      int                    `json:"selected_cue_index"`
	SelectedTarget   string                 `json:"selected_target"`
	Tweaks           []companionStudioTweak `json:"recent_user_tweaks"`
	ValidationErrors []string               `json:"validation_errors"`
	VRM              *companionStudioVRM    `json:"vrm"`
	PreviewAck       string                 `json:"preview_ack"`
	// Server-assigned; a browser value is ignored.
	Revision  int64     `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func companionStudioText(s string, limit int) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
	return html.EscapeString(string(runes[:min(len(runes), limit)]))
}

func companionStudioNames(names []string, max, size int) bool {
	if len(names) > max {
		return false
	}
	for _, name := range names {
		if len(name) > size {
			return false
		}
	}
	return true
}

// normalizeCompanionStudioContext validates a browser report and derives the
// selection state. A report without a clip is an explicit "none" selection.
func normalizeCompanionStudioContext(ctx *companionStudioContext) string {
	if !ctx.companionStudioAwareness.validate() || !companionPackID.MatchString(ctx.PackID) ||
		!companionFinite(ctx.Playhead) || ctx.Playhead < 0 || ctx.Playhead > clipV2MaxTime ||
		!companionFinite(ctx.Duration) || ctx.Duration < 0 || ctx.Duration > clipV2MaxTime ||
		!companionFinite(ctx.SelectedAt) || ctx.SelectedAt < 0 || ctx.SelectedAt > clipV2MaxTime ||
		ctx.SelectedCue < -1 || ctx.SelectedCue > companionClipFileCap || len(ctx.Tweaks) > 16 ||
		!companionStudioNames(ctx.ValidationErrors, companionStudioErrorsMax, 512) || len(ctx.PreviewAck) > 64 {
		return "invalid Studio context"
	}
	if v := ctx.VRM; v != nil && (len(v.Name) > 128 || len(v.SpecVersion) > 16 ||
		!companionStudioNames(v.Bones, companionStudioBonesMax, 64) || !companionStudioNames(v.Expressions, companionStudioExpressionsMax, 64)) {
		return "invalid vrm metadata"
	}
	if ctx.ClipKey != "" && !validCompanionClipKey(ctx.ClipKey) {
		return "invalid clip key"
	}
	switch ctx.SourceKind {
	case "", "pack":
		if ctx.ClipKey != "" {
			ctx.ClipPath = companionClipV2File(ctx.ClipKey)
		} else {
			ctx.ClipPath = ""
		}
	case "std":
		if !clipV2StdRef.MatchString(ctx.ClipPath) {
			return "invalid std clip path"
		}
	default:
		return "invalid source_kind"
	}
	for _, tweak := range ctx.Tweaks {
		if !companionFinite(tweak.Before) || !companionFinite(tweak.After) || len(tweak.Path) > 256 || len(tweak.At) > 64 {
			return "invalid recent_user_tweaks"
		}
	}
	derived := "none"
	if ctx.SourceKind == "std" {
		derived = "std"
	} else if ctx.ClipKey != "" {
		derived = "pack"
	}
	switch ctx.SelectionState {
	case "", derived:
	case "none":
		// An explicit deselection wins over any stale clip fields.
		derived = "none"
	default:
		return "invalid selection_state"
	}
	ctx.SelectionState = derived
	if derived == "none" {
		ctx.ClipKey, ctx.ClipPath, ctx.SourceKind = "", "", ""
		ctx.SelectedCue, ctx.SelectedTarget, ctx.Playing, ctx.Duration = -1, "", false, 0
	}
	return ""
}

func (d *Daemon) handleCompanionStudioContext(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	body, ok := companionReadBody(w, r, 32<<10)
	if !ok {
		return
	}
	var ctx companionStudioContext
	if json.Unmarshal(body, &ctx) != nil {
		companionWriteError(w, 400, "invalid Studio context")
		return
	}
	if msg := normalizeCompanionStudioContext(&ctx); msg != "" {
		companionWriteError(w, 400, msg)
		return
	}
	state := &d.companionStudio
	state.mu.Lock()
	binding := state.byPack[ctx.PackID]
	if binding != nil {
		ctx.Revision, ctx.UpdatedAt = binding.context.Revision+1, time.Now()
		binding.context = ctx
		if ack := binding.previewWaiters[ctx.PreviewAck]; ack != nil {
			close(ack)
			delete(binding.previewWaiters, ctx.PreviewAck)
		}
	}
	state.mu.Unlock()
	if binding == nil {
		companionWriteError(w, 404, "Studio session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func companionStudioNameSummary(names []string) string {
	if len(names) == 0 {
		return "(none reported)"
	}
	shown := names[:min(len(names), companionStudioAmbientNames)]
	text := fmt.Sprintf("%d: %s", len(names), strings.Join(shown, ", "))
	if len(names) > len(shown) {
		text += ", …"
	}
	return text
}

// companionStudioLocalClips lists the in-memory clips-v2 file keys of a pack.
func companionStudioLocalClips(pack *companionPack) []string {
	if pack == nil || pack.catalog == nil {
		return nil
	}
	var keys []string
	for _, name := range sortedCompanionKeys(pack.catalog.v2.files) {
		if key, ok := strings.CutSuffix(name, companionClipV2Ext); ok {
			keys = append(keys, key)
		}
	}
	return keys
}

// CompanionStudioContext returns model-only ambient data for a session bound
// by the session endpoint. It performs no filesystem access, including cold calls.
func (d *Daemon) CompanionStudioContext(replyID string) string {
	if d == nil {
		return ""
	}
	state := &d.companionStudio
	state.mu.Lock()
	defer state.mu.Unlock()
	b := state.byReply[replyID]
	if b == nil {
		return ""
	}
	c := b.context
	selection := c.SelectionState
	if selection == "" {
		selection = "none"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<ws-studio-context>\npack_id: %s\npack_dir: %s\nrevision: %d\nselection: %s\n",
		companionStudioText(b.session.PackID, 64), companionStudioText(b.session.Cwd, 4096), c.Revision, selection)
	if selection != "none" {
		fmt.Fprintf(&out, "clip_key: %s\nclip_path: %s\nsource_kind: %s\nplaying: %t\nduration_s: %g\nselected_at_s: %g\nselected_cue_index: %d\nselected_target: %s\n",
			companionStudioText(c.ClipKey, 32), companionStudioText(c.ClipPath, 256), companionStudioText(c.SourceKind, 8),
			c.Playing, c.Duration, c.SelectedAt, c.SelectedCue, companionStudioText(c.SelectedTarget, 128))
	}
	fmt.Fprintf(&out, "playhead_s: %g\n", c.Playhead)
	c.companionStudioAwareness.render(&out)
	if b.lastCapture != nil {
		data, _ := json.Marshal(b.lastCapture)
		fmt.Fprintf(&out, "last_capture: %s\n", data)
	}
	var pack *companionPack
	if snapshot := d.companionPacks.active.Load(); snapshot != nil {
		pack = snapshot.byID[b.session.PackID]
	}
	if clips := companionStudioLocalClips(pack); len(clips) > 0 {
		fmt.Fprintf(&out, "local_clips_v2: %s\n", companionStudioText(strings.Join(clips, ", "), 2048))
	} else {
		out.WriteString("local_clips_v2: (none locally owned; inspect inherited_clips_v2 before creating assets)\n")
	}
	fmt.Fprintf(&out, "inherited_clips_v2: %s\nstate_machine_source: %s\n", companionStudioText(strings.Join(companionStudioInheritedClips(pack), ", "), 2048), companionStudioStateMachineSource(pack))
	out.WriteString("Use studio.materialize for an inherited clip or state machine before editing its local file. Inherited assets need no local file for playback.\n")
	if v := c.VRM; v != nil {
		fmt.Fprintf(&out, "vrm: %s (spec %s)\nvrm_bones %s\nvrm_expressions %s\n(full lists: studio.inspect)\n",
			companionStudioText(v.Name, 128), companionStudioText(v.SpecVersion, 16),
			companionStudioText(companionStudioNameSummary(v.Bones), 1024), companionStudioText(companionStudioNameSummary(v.Expressions), 1024))
	} else {
		out.WriteString("vrm: (not loaded)\n")
	}
	out.WriteString("recent_user_tweaks:\n")
	for _, tweak := range c.Tweaks {
		fmt.Fprintf(&out, "- %s: %g -> %g\n", companionStudioText(tweak.Path, 256), tweak.Before, tweak.After)
	}
	if len(c.ValidationErrors) > 0 {
		fmt.Fprintf(&out, "preview_validation_errors: %s\n", companionStudioText(strings.Join(c.ValidationErrors, "; "), 1024))
	}
	var validation []string
	for _, path := range sortedCompanionKeys(b.validation) {
		validation = append(validation, path+": "+b.validation[path])
	}
	errText := strings.Join(validation, "; ")
	if errText == "" {
		errText = "(none)"
	}
	fmt.Fprintf(&out, "last_validation_error: %s\n</ws-studio-context>", companionStudioText(errText, 1024))
	return out.String()
}

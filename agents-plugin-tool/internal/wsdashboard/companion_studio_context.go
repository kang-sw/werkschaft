package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"unicode"
)

type companionStudioTweak struct {
	Path   string  `json:"path"`
	Before float64 `json:"before"`
	After  float64 `json:"after"`
	At     string  `json:"at"`
}

type companionStudioContext struct {
	PackID         string                 `json:"pack_id"`
	ClipKey        string                 `json:"clip_key"`
	ClipPath       string                 `json:"clip_path"`
	SourceKind     string                 `json:"source_kind"`
	Playhead       float64                `json:"playhead_s"`
	SelectedAt     float64                `json:"selected_at_s"`
	SelectedCue    int                    `json:"selected_cue_index"`
	SelectedTarget string                 `json:"selected_target"`
	Tweaks         []companionStudioTweak `json:"recent_user_tweaks"`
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

func (d *Daemon) handleCompanionStudioContext(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	body, ok := companionReadBody(w, r, 32<<10)
	if !ok {
		return
	}
	var ctx companionStudioContext
	if json.Unmarshal(body, &ctx) != nil || !companionPackID.MatchString(ctx.PackID) ||
		!companionFinite(ctx.Playhead) || ctx.Playhead < 0 || ctx.Playhead > clipV2MaxTime ||
		!companionFinite(ctx.SelectedAt) || ctx.SelectedAt < 0 || ctx.SelectedAt > clipV2MaxTime ||
		ctx.SelectedCue < -1 || ctx.SelectedCue > companionClipFileCap || len(ctx.Tweaks) > 16 {
		companionWriteError(w, 400, "invalid Studio context")
		return
	}
	if ctx.ClipKey != "" && !validCompanionClipKey(ctx.ClipKey) {
		companionWriteError(w, 400, "invalid clip key")
		return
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
			companionWriteError(w, 400, "invalid std clip path")
			return
		}
	default:
		companionWriteError(w, 400, "invalid source_kind")
		return
	}
	for _, tweak := range ctx.Tweaks {
		if !companionFinite(tweak.Before) || !companionFinite(tweak.After) || len(tweak.Path) > 256 || len(tweak.At) > 64 {
			companionWriteError(w, 400, "invalid recent_user_tweaks")
			return
		}
	}
	state := &d.companionStudio
	state.mu.Lock()
	binding := state.byPack[ctx.PackID]
	if binding != nil {
		binding.context = ctx
	}
	state.mu.Unlock()
	if binding == nil {
		companionWriteError(w, 404, "Studio session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
	var out strings.Builder
	fmt.Fprintf(&out, "<ws-studio-context>\npack_id: %s\npack_dir: %s\nclip_key: %s\nclip_path: %s\nsource_kind: %s\nplayhead_s: %g\nselected_at_s: %g\nselected_cue_index: %d\nselected_target: %s\nrecent_user_tweaks:\n",
		companionStudioText(b.session.PackID, 64), companionStudioText(b.session.Cwd, 4096), companionStudioText(c.ClipKey, 32),
		companionStudioText(c.ClipPath, 256), companionStudioText(c.SourceKind, 8), c.Playhead, c.SelectedAt, c.SelectedCue, companionStudioText(c.SelectedTarget, 128))
	for _, tweak := range c.Tweaks {
		fmt.Fprintf(&out, "- %s: %g -> %g\n", companionStudioText(tweak.Path, 256), tweak.Before, tweak.After)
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

package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Compact text renderings for the studio.* tools. JSON stays available through
// the explicit format:"json" opt-in (ws-mcp.md Tool Output Convention).

func studioStdListText(clips []wsdashboard.CompanionStudioStdClip) string {
	if len(clips) == 0 {
		return "no std clips"
	}
	var b strings.Builder
	for _, c := range clips {
		fmt.Fprintf(&b, "%s key=%s %.2fs loop=%t steps=%d", c.Ref, c.Key, c.Duration, c.Loop, c.Steps)
		if c.Mask != "" {
			fmt.Fprintf(&b, " mask=%s", c.Mask)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func studioUnpackText(r wsdashboard.CompanionStudioUnpackResult) string {
	verb := "unpacked"
	if r.Overwritten {
		verb = "unpacked (overwrote existing)"
	}
	text := fmt.Sprintf("%s %s -> %s (key %s, pack_rev %s)", verb, r.Ref, r.Path, r.Key, r.PackRev)
	if len(r.Warnings) > 0 {
		text += "\nwarnings: " + strings.Join(r.Warnings, "; ")
	}
	return text
}

func studioMaterializeText(r wsdashboard.CompanionStudioMaterializeResult) string {
	status := "materialized"
	if r.AlreadyLocal {
		status = "already local"
	}
	target := r.Kind
	if r.Key != "" {
		target += " " + r.Key
	}
	if r.Slot != "" {
		target += " slot=" + r.Slot
	}
	return fmt.Sprintf("%s %s -> %s (pack_rev %s)", status, strings.TrimSpace(target), r.Path, r.PackRev)
}

func studioSelectionText(s wsdashboard.CompanionStudioSelection) string {
	text := fmt.Sprintf("selection=%s clip=%q playhead=%.2fs/%.2fs playing=%t", s.SelectionState, s.ClipKey, s.Playhead, s.Duration, s.Playing)
	if len(s.ValidationErrors) > 0 {
		text += "\nvalidation_errors: " + strings.Join(s.ValidationErrors, "; ")
	}
	return text
}

func studioInspectText(v wsdashboard.CompanionStudioInspect) string {
	lines := []string{
		fmt.Sprintf("pack %s rev=%s browser_connected=%t", v.PackID, v.PackRev, v.BrowserConnected),
		"local_clips_v2: " + strings.Join(v.LocalClips, ", "),
		"inherited_clips_v2: " + strings.Join(v.InheritedClips, ", "),
		"catalog_v2_actions: " + strings.Join(v.CatalogActions, ", "),
		"state_machine_source: " + v.StateMachineSource,
		studioSelectionText(v.Selection),
	}
	// These values have already passed the dashboard packet bounds. Keep the
	// complete lock and draft summaries available in the default tool output.
	awareness, _ := json.Marshal(map[string]any{
		"selected_at_s":    v.Selection.SelectedAt,
		"selected_bone":    v.Selection.SelectedBone,
		"selected_prop":    v.Selection.SelectedProp,
		"selected_key_id":  v.Selection.SelectedKeyID,
		"camera":           v.Selection.Camera,
		"locked_keyframes": v.Selection.LockedKeyframes,
		"draft_pose":       v.Selection.DraftPose,
		"last_capture":     v.LastCapture,
	})
	lines = append(lines, "awareness: "+string(awareness))
	if v.VRM != nil {
		lines = append(lines, "vrm: use format:\"json\" for bones and expressions")
	}
	if len(v.Warnings) > 0 {
		lines = append(lines, "warnings: "+strings.Join(v.Warnings, "; "))
	}
	if len(v.FileErrors) > 0 {
		lines = append(lines, "file_validation_errors: "+strings.Join(v.FileErrors, "; "))
	}
	return strings.Join(lines, "\n")
}

func studioPreviewText(r wsdashboard.CompanionStudioPreviewResult) string {
	text := fmt.Sprintf("connected=%t acked=%t", r.Connected, r.Acked)
	if r.Note != "" {
		text += " note: " + r.Note
	}
	if r.Selection != nil {
		text += "\n" + studioSelectionText(*r.Selection)
	}
	return text
}

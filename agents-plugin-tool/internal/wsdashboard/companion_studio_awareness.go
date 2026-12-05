package wsdashboard

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The awareness packet is browser-reported authoring metadata, never clip data.
type companionStudioAwareness struct {
	SelectedBone    string                     `json:"selected_bone,omitempty"`
	SelectedProp    string                     `json:"selected_prop,omitempty"`
	SelectedKeyID   string                     `json:"selected_key_id,omitempty"`
	Camera          *companionStudioCamera     `json:"camera,omitempty"`
	LockedKeyframes []companionStudioLockedKey `json:"locked_keyframes,omitempty"`
	DraftPose       *companionStudioDraftPose  `json:"draft_pose,omitempty"`
}

type companionStudioCamera struct {
	Preset   string    `json:"preset"`
	Position []float64 `json:"position"`
	Target   []float64 `json:"target"`
}

type companionStudioLockedKey struct {
	KeyID string   `json:"key_id"`
	Time  *float64 `json:"t_s,omitempty"`
	At    *float64 `json:"at_s,omitempty"`
	Bones []string `json:"bones,omitempty"`
	Label string   `json:"label,omitempty"`
}

type companionStudioDraftDelta struct {
	Path   string `json:"path"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

type companionStudioDraftPose struct {
	Dirty   bool                        `json:"dirty"`
	AutoKey bool                        `json:"auto_key"`
	DraftAt *float64                    `json:"draft_at_s"`
	Deltas  []companionStudioDraftDelta `json:"deltas"`
}

func companionStudioSummaryTime(value *float64) bool {
	return value == nil || (companionFinite(*value) && *value >= 0 && *value <= clipV2MaxTime)
}

func companionStudioSummaryScalar(value any) bool {
	switch v := value.(type) {
	case nil, bool:
		return true
	case string:
		return len(v) <= 128
	case float64:
		return companionFinite(v)
	default:
		return false
	}
}

func (a companionStudioAwareness) validate() bool {
	if len(a.SelectedBone) > 64 || len(a.SelectedProp) > 64 || len(a.SelectedKeyID) > 128 || len(a.LockedKeyframes) > 32 {
		return false
	}
	if c := a.Camera; c != nil {
		if len(c.Preset) > 64 || len(c.Position) != 3 || len(c.Target) != 3 {
			return false
		}
		for _, vec := range [][]float64{c.Position, c.Target} {
			for _, value := range vec {
				if !companionFinite(value) || value < -1e6 || value > 1e6 {
					return false
				}
			}
		}
	}
	for _, key := range a.LockedKeyframes {
		if key.KeyID == "" || len(key.KeyID) > 128 || !companionStudioSummaryTime(key.Time) || !companionStudioSummaryTime(key.At) ||
			len(key.Label) > 128 || !companionStudioNames(key.Bones, 16, 64) {
			return false
		}
	}
	if draft := a.DraftPose; draft != nil {
		if !companionStudioSummaryTime(draft.DraftAt) || len(draft.Deltas) > 64 {
			return false
		}
		for _, delta := range draft.Deltas {
			if len(delta.Path) > 256 || !companionStudioSummaryScalar(delta.Before) || !companionStudioSummaryScalar(delta.After) {
				return false
			}
		}
	}
	return true
}

// JSON's HTML escaping keeps browser strings from closing the ambient envelope.
// Show bounded excerpts here; inspect carries the entire validated packet.
func (a companionStudioAwareness) render(out *strings.Builder) {
	for _, item := range []struct{ name, value string }{
		{"selected_bone", a.SelectedBone}, {"selected_prop", a.SelectedProp}, {"selected_key_id", a.SelectedKeyID},
	} {
		if item.value != "" {
			fmt.Fprintf(out, "%s: %s\n", item.name, companionStudioText(item.value, 128))
		}
	}
	emit := func(name string, value any) {
		data, _ := json.Marshal(value)
		fmt.Fprintf(out, "%s: %s\n", name, data)
	}
	if a.Camera != nil {
		emit("camera", a.Camera)
	}
	if len(a.LockedKeyframes) > 0 {
		emit("locked_keyframes", a.LockedKeyframes[:min(len(a.LockedKeyframes), 12)])
		fmt.Fprintf(out, "locked_keyframes_total: %d (full summary: studio.inspect)\n", len(a.LockedKeyframes))
	}
	if a.DraftPose != nil {
		draft := *a.DraftPose
		draft.Deltas = draft.Deltas[:min(len(draft.Deltas), 12)]
		emit("draft_pose", draft)
		fmt.Fprintf(out, "draft_deltas_total: %d (full summary: studio.inspect)\n", len(a.DraftPose.Deltas))
	}
}

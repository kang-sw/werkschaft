package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
)

func (d *Daemon) handleCompanionClipV2ConvertV1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rev, ok := companionAuthorGate(w, r)
	if !ok {
		return
	}
	id, key := r.PathValue("id"), r.PathValue("name")
	if !validCompanionClipKey(key) {
		companionWriteError(w, http.StatusBadRequest, "invalid clip key")
		return
	}
	body, ok := companionReadBody(w, r, companionClipBodyOverhead)
	if !ok {
		return
	}
	if len(bytes.TrimSpace(body)) != 0 {
		obj, err := parseCompanionOrderedObject(body)
		if err != nil || len(obj.keys) != 0 {
			companionWriteError(w, http.StatusBadRequest, "the body must be empty or {}")
			return
		}
	}
	warnings := []string{}
	converted := false
	result, err := d.companionPacks.editPack(d.companionOptions(), id, rev, func(pack *companionPack) (*companionClipChange, error) {
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		legacy := companionClipV1Declared(obj, key)
		v2, err := companionClipV2Object(obj)
		if err != nil {
			return nil, err
		}
		v2raw, err := companionExistingEntry(v2, key)
		if err != nil {
			return nil, err
		}
		switch {
		case legacy && (v2raw != nil || pack.catalog.v2.declared[key]):
			return nil, companionClipRefuse(http.StatusConflict, "clip key %s exists in both catalogs", key)
		case legacy && pack.catalog.v2.owns(key):
			// A v2 blend dependency can be loaded without its own catalog
			// entry. It still reserves the destination; never overwrite it.
			return nil, companionClipRefuse(http.StatusConflict, "uncatalogued v2 clip file %s already exists on disk", companionClipV2File(key))
		case !legacy && v2raw == nil && !pack.catalog.v2.declared[key]:
			return nil, companionClipRefuse(http.StatusNotFound, "clip key not found")
		case !legacy:
			loaded := false
			if entry, ok := pack.catalog.v2.sentinels[key]; ok {
				loaded = entry.loaded
			}
			for _, entry := range pack.catalog.v2.actions {
				if entry.Key == key {
					loaded = entry.loaded
				}
			}
			if !loaded || !pack.hasClip(companionClipV2File(key)) {
				return nil, companionClipRefuse(http.StatusConflict, "the v2 clip is not loaded; repair it before converting")
			}
			// No disk access and no event for an already migrated, loaded clip.
			return &companionClipChange{}, nil
		}
		entry, found := companionCatalogEntry(pack, key)
		if found && entry.Kind == companionClipKindVRMA {
			return nil, companionClipRefuse(http.StatusBadRequest, "vrma conversion is not supported")
		}
		if !found || !entry.loaded {
			return nil, companionClipRefuse(http.StatusConflict, "the legacy clip is not loaded; repair it before converting")
		}
		rawClip, err := pack.fileBytes(entry.File, false)
		if err != nil {
			return nil, companionClipRefuse(http.StatusConflict, "%s", err)
		}
		data, notes, err := convertCompanionClipV1(rawClip, key)
		if err != nil {
			return nil, companionClipRefuse(http.StatusConflict, "cannot convert legacy clip: %s", err)
		}
		raw, err := companionExistingEntry(obj, key)
		if err != nil {
			return nil, err
		}
		fields, err := parseCompanionOrderedObject(raw)
		if err != nil {
			return nil, companionClipRefuse(http.StatusConflict, "invalid legacy catalog entry")
		}
		fields.set("kind", nil)
		fields.set("file", nil) // v2 derives its path from the catalog key.
		if expose, has := fields.values["expose_to_agent"]; has {
			fields.set("expose", expose)
			fields.set("expose_to_agent", nil)
		}
		sentinel := ""
		isSentinel, err := companionEntrySentinel(obj, key)
		if err != nil {
			return nil, err
		}
		if isSentinel {
			sentinel = key
		}
		if _, err := parseCompanionClipV2Entry(fields.encode(""), sentinel); err != nil {
			return nil, companionClipRefuse(http.StatusConflict, "cannot migrate catalog entry: %s", err)
		}
		if _, err := companionSetEntryAs(v2, key, fields.encode(""), isSentinel); err != nil {
			return nil, err
		}
		if err := companionDropClipEntry(obj, key); err != nil {
			return nil, err
		}
		obj.set(companionClipV2Field, v2.encode("  "))
		warnings, converted = notes, true
		return &companionClipChange{
			manifest: companionEncodeManifest(obj), write: companionClipV2File(key), data: data,
			v2: &companionClipV2Mutation{key: key, convertV1: true},
		}, nil
	})
	if err != nil {
		companionClipFail(w, err)
		return
	}
	if converted {
		d.companionStudioSaved(id, key, "convert-v1")
	}
	writeJSON(w, http.StatusOK, struct {
		Pack     companionPackInfo `json:"pack"`
		Warnings []string          `json:"warnings"`
	}{result.Pack, warnings})
}

// These structs describe only channels the v1 evaluator consumes. Validation
// precedes decoding; unknown source fields remain safely in the disk backup.
type companionConvertV1Frame struct {
	T      float64 `json:"t"`
	Label  string  `json:"label"`
	Easing string  `json:"easing"`
	Ease   string  `json:"ease"`
	Head   *struct {
		Yaw   float64 `json:"yaw_deg"`
		Pitch float64 `json:"pitch_deg"`
		Roll  float64 `json:"roll_deg"`
		Lean  float64 `json:"lean_deg"`
		Turn  float64 `json:"turn_deg"`
	} `json:"head"`
	Expression map[string]float64 `json:"expression"`
	Hands      map[string]struct {
		IK      []float64                  `json:"ik"`
		Pole    []float64                  `json:"pole"`
		Fingers map[string]json.RawMessage `json:"fingers"`
	} `json:"hands"`
	Attach map[string]struct {
		Space  string    `json:"space"`
		Offset []float64 `json:"offset"`
		Weight *float64  `json:"weight"`
	} `json:"target_attach"`
	Handoff json.RawMessage `json:"socket_handoff"`
}

type companionConvertV1 struct {
	Duration float64                   `json:"duration_s"`
	Loop     bool                      `json:"loop"`
	Easing   string                    `json:"easing"`
	Ease     string                    `json:"ease"`
	Frames   []companionConvertV1Frame `json:"keyframes"`
	Prop     *struct {
		ID     string    `json:"id"`
		Offset []float64 `json:"offset"`
		Tilt   *float64  `json:"tilt_deg"`
	} `json:"prop"`
}

func companionConvertMillis(seconds float64) int {
	return int(math.Max(0, math.Min(clipV2MaxTime*1000, math.Round(seconds*1000))))
}

func companionConvertEase(raw, where string, warnings *[]string) string {
	ease := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "-", "_")
	switch ease {
	case "":
		return "ease_in_out"
	case "linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step":
		return ease
	default:
		*warnings = append(*warnings, fmt.Sprintf("%s: unknown easing %q replaced with ease_in_out", where, raw))
		return "ease_in_out"
	}
}

// convertCompanionClipV1 emits sorted JSON map keys and stable cue/warning order.
// V1 keyframes are destinations, while v2 cues begin transitions: seed at zero,
// then place each destination at the preceding frame with the segment duration.
func convertCompanionClipV1(data []byte, key string) ([]byte, []string, error) {
	warnings := []string{}
	if _, err := validateCompanionClip(data, key); err != nil {
		return nil, warnings, err
	}
	var clip companionConvertV1
	if err := json.Unmarshal(data, &clip); err != nil {
		return nil, warnings, err
	}
	duration := companionConvertMillis(clip.Duration)
	times := make([]int, len(clip.Frames))
	for i, frame := range clip.Frames {
		times[i] = companionConvertMillis(frame.T)
		// Reserve a millisecond for the initial seed and each later transition.
		floor := 0
		if i > 0 {
			floor = times[i-1] + 1
		}
		ceiling := duration - (len(times) - 1 - i)
		adjusted := min(max(times[i], floor), ceiling)
		if adjusted != times[i] {
			warnings = append(warnings, fmt.Sprintf("keyframes[%d].t: sub-ms timestamps collide; adjusted to %d ms", i, adjusted))
		}
		times[i] = adjusted
	}
	globalEase := clip.Easing
	if globalEase == "" {
		globalEase = clip.Ease
	}
	globalEase = companionConvertEase(globalEase, "clip.easing", &warnings)
	easings := make([]string, len(times))
	head := false
	expressions := map[string]bool{}
	for i, frame := range clip.Frames {
		raw := frame.Easing
		if raw == "" {
			raw = frame.Ease
		}
		easings[i] = globalEase
		if raw != "" {
			easings[i] = companionConvertEase(raw, fmt.Sprintf("keyframes[%d].easing", i), &warnings)
		}
		head = head || frame.Head != nil
		for name := range frame.Expression {
			expressions[name] = true
		}
	}
	// The v2 validator forbids two writes to the same bone at one cue time.
	// Leave the seed alone at zero and start its first transition at 1 ms.
	if len(times) > 1 && times[0] == 0 {
		for i := 1; i < len(times); i++ {
			if times[i] <= i {
				times[i] = i + 1
			}
		}
		warnings = append(warnings, "keyframes[0].t: initial transition starts at 1 ms to preserve the initial pose")
	}
	steps := []any{}
	addFrame := func(index, at, span int, ease string) {
		steps = append(steps, []any{"at", float64(at) / 1000})
		opts := map[string]any{"dur": float64(span) / 1000, "ease": ease}
		steps = append(steps, companionConvertFrame(clip.Frames[index], index, head, expressions, opts, &warnings)...)
	}
	addFrame(0, 0, 0, easings[0])
	for i := 1; i < len(times); i++ {
		start := times[i-1]
		if start == 0 {
			start = 1
		}
		addFrame(i, start, times[i]-start, easings[i-1])
	}
	if clip.Loop && len(times) > 1 && times[len(times)-1] < duration {
		last := len(times) - 1
		addFrame(0, times[last], duration-times[last], easings[last])
	}
	// Clip-level prop placement has no v1 socket identity; choose the same
	// built-in prop role and make that approximation explicit.
	if prop := clip.Prop; prop != nil {
		socket := "desk#spot"
		switch prop.ID {
		case "phone", "smartphone":
			socket = "palm_l"
		case "coffee":
			socket = "palm_r"
		}
		if socket == "palm_l" || socket == "palm_r" {
			effector := "hand_" + strings.TrimPrefix(socket, "palm_")
			for _, frame := range clip.Frames {
				if strings.HasPrefix(frame.Attach[effector].Space, "prop:"+prop.ID+"#") {
					socket = "desk#spot"
					warnings = append(warnings, "prop: used desk socket to avoid a cyclic hand/prop attachment")
					break
				}
			}
		}
		options := map[string]any{"show": true}
		if len(prop.Offset) == 3 {
			options["offset"] = prop.Offset
		}
		if prop.Tilt != nil {
			options["rot"] = []float64{*prop.Tilt, 0, 0}
			warnings = append(warnings, "prop.tilt_deg: approximated as local X rotation")
		}
		warnings = append(warnings, "prop: approximated legacy placement with socket "+socket)
		// Prepend so all subsequent cues keep their non-decreasing timeline.
		steps = append([]any{[]any{"prop", prop.ID, []any{"attach", socket}, options}}, steps...)
	}
	// Merge labels at their destination times, retaining cue order on ties.
	type timedStep struct {
		at   int
		step any
	}
	ordered := []timedStep{}
	at := 0
	for _, raw := range steps {
		step := raw.([]any)
		if step[0] == "at" {
			at = companionConvertMillis(step[1].(float64))
			continue
		}
		ordered = append(ordered, timedStep{at, raw})
	}
	for i, frame := range clip.Frames {
		if frame.Label != "" {
			ordered = append(ordered, timedStep{times[i], []any{"mark", frame.Label}})
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].at < ordered[j].at })
	steps = []any{}
	at = -1
	for _, item := range ordered {
		if item.at != at {
			steps = append(steps, []any{"at", float64(item.at) / 1000})
			at = item.at
		}
		steps = append(steps, item.step)
	}
	out := map[string]any{"schema": companionClipV2Schema, "key": key, "dur": float64(duration) / 1000, "loop": clip.Loop, "steps": steps}
	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, warnings, err
	}
	encoded = append(encoded, '\n')
	if _, err := validateCompanionClipV2(encoded, key); err != nil {
		return nil, warnings, err
	}
	return encoded, warnings, nil
}

func companionConvertRel(anchor string, xyz []float64) []any {
	if len(xyz) != 3 {
		xyz = []float64{0, 0, 0}
	}
	return []any{"rel", anchor, xyz[0], xyz[1], xyz[2]}
}

func companionConvertFrame(frame companionConvertV1Frame, index int, head bool, expressions map[string]bool, opts map[string]any, warnings *[]string) []any {
	steps := []any{}
	warn := func(channel, reason string) {
		*warnings = append(*warnings, fmt.Sprintf("keyframes[%d].%s: %s", index, channel, reason))
	}
	if head {
		var pitch, yaw, roll, lean, turn float64
		if h := frame.Head; h != nil {
			pitch, yaw, roll, lean, turn = h.Pitch, h.Yaw, h.Roll, h.Lean, h.Turn
		}
		// Exact axes and chain weights from vrmClip.applySampleToTargets.
		steps = append(steps, []any{"pose", map[string]any{
			"spine": []float64{lean * .45, turn * .4, 0}, "chest": []float64{lean * .35, turn * .35, 0},
			"upperChest": []float64{lean * .2, turn * .25, 0}, "neck": []float64{pitch * .38, yaw * .36, roll * .35},
			"head": []float64{pitch * .62, yaw * .64, roll * .65},
		}, opts})
	}
	for _, name := range sortedCompanionKeys(expressions) {
		steps = append(steps, []any{"expr", name, frame.Expression[name], opts})
	}
	for _, pair := range [][2]string{{"left", "hand_l"}, {"right", "hand_r"}} {
		side, effector := pair[0], pair[1]
		hand := frame.Hands[side]
		channel := "hands." + side
		for _, field := range sortedCompanionKeys(hand.Fingers) {
			warn(channel+".fingers."+field, "omitted; refine the finger pose in clip/v2")
		}
		anchor := "shoulder_" + strings.TrimPrefix(effector, "hand_")
		var target any
		options := map[string]any{}
		for k, v := range opts {
			options[k] = v
		}
		if len(hand.IK) == 3 {
			target = companionConvertRel(anchor, hand.IK)
			warn(channel+".ik", "approximated chest-relative arm-length target with shoulder-relative IK")
		}
		attach, attached := frame.Attach[effector]
		if attached && attach.Space != "free" {
			point := companionConvertAttach(attach.Space, attach.Offset)
			if target != nil && attach.Weight != nil {
				target = []any{"lerp", target, point, *attach.Weight}
			} else {
				target = point
			}
			warn("target_attach."+effector, "approximated with world IK; verify attachment weighting")
		} else if attached {
			warn("target_attach."+effector, "omitted free attachment")
		}
		if len(hand.Pole) == 3 {
			options["pole"] = companionConvertRel(anchor, hand.Pole)
			warn(channel+".pole", "approximated Vec3 direction as a shoulder-relative Point")
			if target == nil {
				target = companionConvertRel(anchor, []float64{0, -.5, .4})
				warn(channel+".pole", "standalone pole uses an approximate resting hand target")
			}
		}
		if target != nil {
			steps = append(steps, []any{"ik", effector, target, options})
		}
	}
	for _, slot := range []string{"head", "gaze"} {
		attach, has := frame.Attach[slot]
		if !has {
			continue
		}
		if attach.Space == "free" {
			warn("target_attach."+slot, "omitted free attachment")
			continue
		}
		options := map[string]any{}
		for k, v := range opts {
			options[k] = v
		}
		if attach.Weight != nil {
			options["w"] = *attach.Weight
		}
		target := companionConvertAttach(attach.Space, attach.Offset)
		if slot == "head" {
			steps = append(steps, []any{"ik", "head", target, options})
		} else {
			steps = append(steps, []any{"look", target, options})
		}
		warn("target_attach."+slot, "approximated with clip/v2 "+slot+" targeting")
	}
	if len(frame.Handoff) > 0 {
		warn("socket_handoff", "omitted; author an explicit clip/v2 prop handoff")
	}
	return steps
}

func companionConvertAttach(space string, offset []float64) any {
	anchor := strings.TrimPrefix(strings.TrimPrefix(space, "prop:"), "bone:")
	// Attach offsets are meters in the anchor frame, unlike shoulder rel units.
	if len(offset) != 3 {
		offset = []float64{0, 0, 0}
	}
	return []any{"add", []any{"pos_of", anchor}, []any{"local", anchor, offset[0], offset[1], offset[2]}}
}

package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"unicode/utf8"
)

const (
	companionClipV2Schema = "ws-companion-clip/v2"
	clipV2MaxTime         = 600
)

var clipV2StdRef = regexp.MustCompile(`^std:[a-z][a-z0-9_-]*/[a-z][a-z0-9_-]*$`)

// validateCompanionClipV2 checks the clip without altering its source bytes.
// References are returned in cue order, with one entry per blend instance.
// Pass an empty key when there is no pack file name to match.
func validateCompanionClipV2(data []byte, key string) ([]string, error) {
	if len(data) > companionClipFileCap {
		return nil, errors.New("clip exceeds the 256 KiB limit")
	}
	if !utf8.Valid(data) {
		return nil, errors.New("clip must be UTF-8 JSON")
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	raw, err := readClipV2JSON(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after clip JSON")
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("clip must be a JSON object")
	}

	check := clipV2Check{bonesAtTime: make(map[string]bool)}
	if err := check.header(obj, key); err != nil {
		return nil, err
	}
	steps, ok := obj["steps"].([]any)
	if !ok {
		return nil, errors.New("steps must be an array")
	}
	for i, step := range steps {
		if err := check.step(step); err != nil {
			return nil, fmt.Errorf("steps[%d]: %w", i, err)
		}
	}
	if !check.loops && check.duration == 0 && !check.hasTimedCue &&
		(check.hasWaveform || len(check.refs) > 0) {
		return nil, errors.New("dur is required for zero-duration waveform or blend cues without a loop")
	}
	return check.refs, nil
}

// The v1 ordered-object reader only checks the object's own keys. Read the v2
// grammar in a single pass so duplicate keys fail in nested options and poses
// as well. A valid graph fits within the expression budget plus its containers.
func readClipV2JSON(dec *json.Decoder, depth int) (any, error) {
	if depth > clipV2MaxExprNodes+8 {
		return nil, errors.New("clip JSON nesting exceeds the expression node limit")
	}
	token, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	switch token {
	case json.Delim('{'):
		obj := make(map[string]any)
		for dec.More() {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return nil, errors.New("invalid JSON object key")
			}
			if _, exists := obj[name]; exists {
				return nil, fmt.Errorf("duplicate key %q", name)
			}
			value, err := readClipV2JSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			obj[name] = value
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		return obj, nil
	case json.Delim('['):
		var arr []any
		for dec.More() {
			value, err := readClipV2JSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, value)
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		return arr, nil
	}
	if num, ok := token.(json.Number); ok {
		value, err := num.Float64()
		if err != nil || !companionFinite(value) {
			return nil, errors.New("JSON numbers must be finite")
		}
		return value, nil
	}
	return token, nil
}

type clipV2Check struct {
	duration    int
	loops       bool
	loopIn      int
	loopOut     int
	additive    bool
	time        int
	hasTimedCue bool
	hasWaveform bool
	bonesAtTime map[string]bool
	refs        []string
}

func (c *clipV2Check) header(obj map[string]any, key string) error {
	for _, name := range sortedCompanionKeys(obj) {
		switch name {
		case "schema", "key", "mask", "blend", "dur", "fade", "loop", "steps":
		default:
			return fmt.Errorf("unknown header field %q", name)
		}
	}
	if obj["schema"] != companionClipV2Schema {
		return fmt.Errorf("schema must be %s", companionClipV2Schema)
	}
	headerKey, ok := obj["key"].(string)
	if !ok || !validCompanionClipKey(headerKey) {
		return errors.New("invalid clip key")
	}
	if key != "" && key != headerKey {
		return errors.New("key must match the clip file name")
	}
	if mask, ok := obj["mask"]; ok {
		if err := validateClipV2Mask(mask); err != nil {
			return err
		}
	}
	if blend, ok := obj["blend"]; ok {
		if !clipV2OneOf(blend, "override", "add") {
			return errors.New("blend must be override or add")
		}
		c.additive = blend == "add"
	}
	if value, ok := obj["dur"]; ok {
		duration, err := clipV2Millis(value)
		if err != nil {
			return fmt.Errorf("dur: %w", err)
		}
		if duration == 0 {
			return errors.New("dur must be positive")
		}
		c.duration = duration
	}
	if fade, ok := obj["fade"]; ok {
		arr, ok := fade.([]any)
		if !ok || len(arr) != 2 {
			return errors.New("fade must be a two-element array")
		}
		if _, err := clipV2Millis(arr[0]); err != nil {
			return fmt.Errorf("fade in: %w", err)
		}
		if arr[1] != "hold" {
			if _, err := clipV2Millis(arr[1]); err != nil {
				return fmt.Errorf("fade out: %w", err)
			}
		}
	}
	if loop, ok := obj["loop"]; ok {
		if enabled, ok := loop.(bool); ok {
			if enabled && c.duration == 0 {
				return errors.New("loop true requires a positive dur")
			}
			c.loops, c.loopOut = enabled, c.duration
		} else {
			in, out, err := clipV2LoopBounds(loop)
			if err != nil {
				return err
			}
			c.loops, c.loopIn, c.loopOut = true, in, out
		}
	}
	return nil
}

func clipV2Millis(raw any) (int, error) {
	value, ok := raw.(float64)
	if !ok || !companionFinite(value) || value < 0 || value > clipV2MaxTime {
		return 0, fmt.Errorf("expected a literal time between 0 and %d seconds", clipV2MaxTime)
	}
	ms := float64(value * 1000)
	rounded := math.Round(ms)
	if math.Abs(ms-rounded) > 1e-6 {
		return 0, errors.New("sub-millisecond time is not supported")
	}
	return int(rounded), nil
}

func clipV2LoopBounds(raw any) (int, int, error) {
	bounds, ok := raw.([]any)
	if !ok || len(bounds) != 2 {
		return 0, 0, errors.New("loop must be a boolean or a two-element array")
	}
	in, err := clipV2Millis(bounds[0])
	if err != nil {
		return 0, 0, fmt.Errorf("loop start: %w", err)
	}
	out, err := clipV2Millis(bounds[1])
	if err != nil {
		return 0, 0, fmt.Errorf("loop end: %w", err)
	}
	if in >= out {
		return 0, 0, errors.New("loop start must precede loop end")
	}
	return in, out, nil
}

func validateClipV2Mask(raw any) error {
	if clipV2OneOf(raw, "touched", "full", "upper", "arms", "head", "hands", "face") {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("invalid mask")
	}
	for _, item := range list {
		if !clipV2Bone(item) && !clipV2OneOf(item, "hips", "ik", "prop", "look", "expr", "reflex", "face", "upper", "arms", "hands") {
			return errors.New("unknown mask member")
		}
	}
	return nil
}

func clipV2OneOf(raw any, values ...string) bool {
	value, ok := raw.(string)
	return ok && slices.Contains(values, value)
}

func clipV2String(raw any) bool {
	value, ok := raw.(string)
	return ok && value != ""
}

func clipV2Bone(raw any) bool {
	// VRM 1.0 normalized humanoid bone enum.
	return clipV2OneOf(raw,
		"hips", "spine", "chest", "upperChest", "neck", "head", "leftEye", "rightEye", "jaw",
		"leftUpperLeg", "leftLowerLeg", "leftFoot", "leftToes",
		"rightUpperLeg", "rightLowerLeg", "rightFoot", "rightToes",
		"leftShoulder", "leftUpperArm", "leftLowerArm", "leftHand",
		"rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand",
		"leftThumbMetacarpal", "leftThumbProximal", "leftThumbDistal",
		"leftIndexProximal", "leftIndexIntermediate", "leftIndexDistal",
		"leftMiddleProximal", "leftMiddleIntermediate", "leftMiddleDistal",
		"leftRingProximal", "leftRingIntermediate", "leftRingDistal",
		"leftLittleProximal", "leftLittleIntermediate", "leftLittleDistal",
		"rightThumbMetacarpal", "rightThumbProximal", "rightThumbDistal",
		"rightIndexProximal", "rightIndexIntermediate", "rightIndexDistal",
		"rightMiddleProximal", "rightMiddleIntermediate", "rightMiddleDistal",
		"rightRingProximal", "rightRingIntermediate", "rightRingDistal",
		"rightLittleProximal", "rightLittleIntermediate", "rightLittleDistal")
}

type clipV2CueForm struct {
	min, max int
	option   []string
}

var clipV2CueForms = map[string]clipV2CueForm{
	"at":        {1, 1, nil},
	"mark":      {1, 1, nil},
	"bone":      {4, 4, []string{"dur", "ease"}},
	"pose":      {1, 1, []string{"dur", "ease"}},
	"hips":      {1, 2, []string{"dur", "ease", "arc", "via", "offset"}},
	"ik":        {2, 2, []string{"dur", "ease", "w", "rot", "rot_of", "aim", "pole", "split", "tip", "solver", "avoid", "arc", "via", "offset"}},
	"ik_off":    {1, 1, []string{"dur", "ease"}},
	"prop":      {2, 2, []string{"show", "dur", "ease", "pos", "rot", "rot_of", "aim", "offset", "w", "arc", "via"}},
	"look":      {1, 1, []string{"dur", "ease", "w"}},
	"expr":      {2, 2, []string{"dur", "ease"}},
	"reflex":    {2, 2, []string{"w"}},
	"blend":     {1, 1, []string{"id", "mode", "side", "mirror", "w", "speed", "dur", "ease", "loop"}},
	"blend_off": {1, 1, []string{"id", "side", "dur", "ease"}},
}

func (c *clipV2Check) step(raw any) error {
	step, ok := raw.([]any)
	if !ok || len(step) == 0 {
		return errors.New("expected an opcode array")
	}
	op, _ := step[0].(string)
	form, ok := clipV2CueForms[op]
	if !ok {
		return fmt.Errorf("unknown opcode %q", op)
	}
	if c.additive && clipV2OneOf(op, "ik", "prop", "look", "reflex") {
		return fmt.Errorf("%s is forbidden with blend add", op)
	}

	args := step[1:]
	var opts map[string]any
	if len(form.option) > 0 && len(args) > form.min {
		if tail, ok := args[len(args)-1].(map[string]any); ok {
			opts, args = tail, args[:len(args)-1]
		}
	}
	if len(args) < form.min || len(args) > form.max {
		return fmt.Errorf("invalid arity for %s", op)
	}
	if err := c.operands(op, args); err != nil {
		return err
	}
	duration, err := c.options(op, form.option, opts)
	if err != nil {
		return err
	}
	end := c.time + duration
	if end > clipV2MaxTime*1000 {
		return fmt.Errorf("cue end exceeds %d seconds", clipV2MaxTime)
	}
	if c.loops && c.time >= c.loopIn && c.time < c.loopOut && end > c.loopOut {
		return errors.New("cue crosses loop end")
	}
	c.hasTimedCue = c.hasTimedCue || duration > 0
	return nil
}

func (c *clipV2Check) operands(op string, args []any) error {
	switch op {
	case "at":
		at, err := clipV2Millis(args[0])
		if err != nil {
			return fmt.Errorf("at: %w", err)
		}
		if at < c.time {
			return errors.New("at must be non-decreasing")
		}
		if at != c.time {
			clear(c.bonesAtTime)
			c.time = at
		}
	case "mark":
		if !clipV2String(args[0]) {
			return errors.New("mark requires a non-empty name")
		}
	case "bone":
		if err := c.directBone(args[0]); err != nil {
			return err
		}
		return c.angles(args[1:])
	case "pose":
		pose, ok := args[0].(map[string]any)
		if !ok {
			return errors.New("pose requires a bone object")
		}
		for _, bone := range sortedCompanionKeys(pose) {
			if err := c.directBone(bone); err != nil {
				return err
			}
			angles, ok := pose[bone].([]any)
			if !ok || len(angles) != 3 {
				return fmt.Errorf("pose bone %q requires three Scalar angles", bone)
			}
			if err := c.angles(angles); err != nil {
				return fmt.Errorf("pose bone %q: %w", bone, err)
			}
		}
	case "hips":
		if err := c.value(args[0], clipV2Point, clipV2Vec3); err != nil {
			return fmt.Errorf("hips position: %w", err)
		}
		if len(args) == 2 {
			return c.value(args[1], clipV2Vec3)
		}
	case "ik", "ik_off":
		if clipV2OneOf(args[0], "foot_l", "foot_r") {
			return fmt.Errorf("effector %q is reserved", args[0])
		}
		if !clipV2OneOf(args[0], "hand_l", "hand_r", "head") {
			return errors.New("unknown IK effector")
		}
		if op == "ik" {
			if pin, ok := args[1].([]any); ok && len(pin) > 0 && pin[0] == "pin" {
				if len(pin) > 2 {
					return errors.New("invalid arity for pin")
				}
				if len(pin) == 2 && !clipV2String(pin[1]) {
					return errors.New("pin requires a non-empty anchor name")
				}
				return nil
			}
			return c.value(args[1], clipV2Point)
		}
	case "prop":
		if !clipV2String(args[0]) {
			return errors.New("prop requires a non-empty ID")
		}
		return c.placement(args[1])
	case "look":
		if args[0] == "camera" {
			return nil
		}
		if dir, ok := args[0].([]any); ok && len(dir) > 0 && dir[0] == "dir" {
			if len(dir) != 3 {
				return errors.New("invalid arity for dir")
			}
			return c.angles(dir[1:])
		}
		return c.value(args[0], clipV2Point)
	case "expr":
		if !clipV2String(args[0]) {
			return errors.New("expr requires a non-empty name")
		}
		return c.value(args[1], clipV2Scalar)
	case "reflex":
		if !clipV2OneOf(args[0], "blink", "saccade", "lipsync", "spring") {
			return errors.New("unknown reflex channel")
		}
		if !clipV2OneOf(args[1], "auto", "on", "off") {
			return errors.New("unknown reflex state")
		}
	case "blend":
		ref, ok := args[0].(string)
		if !ok || (!validCompanionClipKey(ref) && !clipV2StdRef.MatchString(ref)) {
			return errors.New("invalid blend reference")
		}
		c.refs = append(c.refs, ref)
	case "blend_off":
		if !clipV2String(args[0]) {
			return errors.New("blend_off requires a non-empty handle or reference")
		}
	}
	return nil
}

func (c *clipV2Check) directBone(raw any) error {
	if !clipV2Bone(raw) {
		return errors.New("unknown humanoid bone")
	}
	name := raw.(string)
	if c.bonesAtTime[name] {
		return fmt.Errorf("duplicate bone write %q at the same cue time", name)
	}
	c.bonesAtTime[name] = true
	return nil
}

func (c *clipV2Check) angles(args []any) error {
	for i, angle := range args {
		if err := c.value(angle, clipV2Scalar); err != nil {
			return fmt.Errorf("angle %d: %w", i+1, err)
		}
	}
	return nil
}

func (c *clipV2Check) placement(raw any) error {
	placement, ok := raw.([]any)
	if !ok || len(placement) == 0 {
		return errors.New("invalid prop placement")
	}
	kind, _ := placement[0].(string)
	switch kind {
	case "attach":
		if len(placement) != 2 || !clipV2String(placement[1]) {
			return errors.New("attach requires one literal socket")
		}
	case "world":
		if len(placement) != 2 {
			return errors.New("world requires one Point")
		}
		return c.value(placement[1], clipV2Point)
	case "detach":
		if len(placement) != 1 {
			return errors.New("detach takes no operands")
		}
	default:
		return fmt.Errorf("unknown prop placement %q", kind)
	}
	return nil
}

func (c *clipV2Check) options(op string, allowed []string, opts map[string]any) (int, error) {
	names := sortedCompanionKeys(opts)
	for _, name := range names {
		if !slices.Contains(allowed, name) {
			return 0, fmt.Errorf("unknown option %q for %s", name, op)
		}
	}
	for _, pair := range [][2]string{{"arc", "via"}, {"rot_of", "aim"}} {
		if _, first := opts[pair[0]]; first {
			if _, second := opts[pair[1]]; second {
				return 0, fmt.Errorf("%s and %s are mutually exclusive", pair[0], pair[1])
			}
		}
	}
	if _, side := opts["side"]; side && opts["mirror"] == true {
		return 0, errors.New("side and mirror true are mutually exclusive")
	}
	var duration int
	for _, name := range names {
		raw := opts[name]
		var err error
		if name == "dur" {
			duration, err = clipV2Millis(raw)
		} else {
			err = c.option(name, raw)
		}
		if err != nil {
			return 0, fmt.Errorf("option %s: %w", name, err)
		}
	}
	return duration, nil
}

func (c *clipV2Check) option(name string, raw any) error {
	var literalOK bool
	switch name {
	case "w", "split":
		return c.value(raw, clipV2Scalar)
	case "rot", "arc", "offset", "pos":
		return c.value(raw, clipV2Vec3)
	case "aim", "pole", "via":
		return c.value(raw, clipV2Point)
	case "rot_of", "id":
		literalOK = clipV2String(raw)
	case "ease":
		literalOK = clipV2OneOf(raw, "linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step")
	case "tip":
		literalOK = clipV2OneOf(raw, "wrist", "index")
	case "solver":
		literalOK = clipV2OneOf(raw, "two_bone", "phone_tap", "desk_reach", "desk_lock")
	case "mode":
		literalOK = clipV2OneOf(raw, "override", "add")
	case "side":
		literalOK = clipV2OneOf(raw, "left", "right")
	case "show", "avoid", "mirror":
		_, literalOK = raw.(bool)
	case "speed":
		speed, ok := raw.(float64)
		literalOK = ok && speed > 0
	case "loop":
		if _, ok := raw.(bool); ok {
			return nil
		}
		_, _, err := clipV2LoopBounds(raw)
		return err
	}
	if !literalOK {
		return errors.New("invalid literal value")
	}
	return nil
}

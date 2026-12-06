package wsdashboard

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

// Match JSON.stringify, including literal Unicode separators, rather than
// Go's quoted-string escaping in diagnostics.
func clipV2Quote(value string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString("\\b")
		case '\f':
			out.WriteString("\\f")
		case '\n':
			out.WriteString("\\n")
		case '\r':
			out.WriteString("\\r")
		case '\t':
			out.WriteString("\\t")
		default:
			if r < 0x20 {
				fmt.Fprintf(&out, "\\u%04x", r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

// JavaScript sorts object keys by UTF-16 code units, including unknown names.
func clipV2Keys(obj map[string]any) []string {
	keys := make([]string, 0, len(obj))
	for name := range obj {
		keys = append(keys, name)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	})
	return keys
}

func (c *clipV2Check) mask(raw any) error {
	if name, ok := raw.(string); ok {
		if !clipV2OneOf(name, "touched", "full", "upper", "arms", "head", "hands", "face") {
			c.warnings = append(c.warnings, "unknown mask "+clipV2Quote(name)+"; using an empty mask")
		}
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("invalid mask")
	}
	for _, item := range list {
		name, ok := item.(string)
		if !ok {
			return errors.New("unknown mask member")
		}
		if !clipV2Bone(name) && !clipV2OneOf(name, "hips", "ik", "prop", "look", "expr", "reflex", "face", "upper", "arms", "hands") {
			c.warnings = append(c.warnings, "unknown mask member "+clipV2Quote(name)+"; ignored")
		}
	}
	return nil
}

// Arity has already been checked. Unsupported operand literals skip the whole
// cue before its options, additive guard, or time accounting are interpreted.
func clipV2UnknownOperand(op string, args []any) (string, error) {
	switch op {
	case "ik", "ik_off":
		first, ok := args[0].(string)
		if !ok {
			return "", errors.New("IK effector must be a string")
		}
		if clipV2OneOf(first, "foot_l", "foot_r") {
			return "effector " + clipV2Quote(first) + " is reserved", nil
		}
		if !clipV2OneOf(first, "hand_l", "hand_r", "head") {
			return "unknown IK effector " + clipV2Quote(first), nil
		}
	case "reflex":
		first, ok := args[0].(string)
		if !ok {
			return "", errors.New("reflex channel must be a string")
		}
		if !clipV2OneOf(first, "blink", "saccade", "lipsync", "spring") {
			return "unknown reflex channel " + clipV2Quote(first), nil
		}
		second, ok := args[1].(string)
		if !ok {
			return "", errors.New("reflex state must be a string")
		}
		if !clipV2OneOf(second, "auto", "on", "off") {
			return "unknown reflex state " + clipV2Quote(second), nil
		}
	case "prop":
		placement, ok := args[1].([]any)
		if !ok || len(placement) == 0 {
			return "", errors.New("invalid prop placement")
		}
		kind, ok := placement[0].(string)
		if !ok {
			return "", errors.New("invalid prop placement")
		}
		if !clipV2OneOf(kind, "attach", "world", "detach") {
			return "unknown prop placement " + clipV2Quote(kind), nil
		}
	}
	return "", nil
}

var clipV2LiteralOptions = map[string][]string{
	"ease":   {"linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step"},
	"tip":    {"wrist", "index"},
	"solver": {"two_bone", "phone_tap", "desk_reach", "desk_lock"},
	"mode":   {"override", "add"},
	"side":   {"left", "right"},
}

// Filter a copy so raw clip bytes and decoded nodes retain unknown data.
func (c *clipV2Check) interpretOptions(op string, allowed []string, source map[string]any, context string) map[string]any {
	opts := make(map[string]any)
	for _, name := range clipV2Keys(source) {
		if !slices.Contains(allowed, name) {
			c.warnings = append(c.warnings, context+"unknown option "+clipV2Quote(name)+" for "+op+"; ignored")
			continue
		}
		value := source[name]
		if choices, ok := clipV2LiteralOptions[name]; ok {
			if literal, ok := value.(string); ok && !slices.Contains(choices, literal) {
				c.warnings = append(c.warnings, context+"option "+name+": unknown literal "+clipV2Quote(literal)+"; using default")
				continue
			}
		}
		opts[name] = value
	}
	return opts
}

// Keep this ownership rule aligned with anchorOwner in the TS validator.
func clipV2AnchorOwner(anchor string) string {
	id, _, _ := strings.Cut(anchor, "#")
	for _, side := range []string{"l", "r"} {
		if clipV2OneOf(id, "palm_"+side, "hand_"+side, "shoulder_"+side) {
			return "ik:hand_" + side
		}
	}
	if clipV2Bone(id) {
		for _, side := range []string{"left", "right"} {
			for _, part := range []string{"Shoulder", "UpperArm", "LowerArm", "Hand", "Thumb", "Index", "Middle", "Ring", "Little"} {
				if strings.HasPrefix(id, side+part) {
					if side == "left" {
						return "ik:hand_l"
					}
					return "ik:hand_r"
				}
			}
		}
	}
	if id == "head" || id == "neck" {
		return "ik:head"
	}
	return "prop:" + id
}

func (c *clipV2Check) palm(args []any, opts map[string]any) error {
	_, index := opts["palm_index"]
	_, little := opts["palm_little"]
	if index != little {
		return errors.New("palm_index and palm_little must appear together")
	}
	if !index {
		return nil
	}
	if args[0] == "head" {
		return errors.New("palm options require a hand effector")
	}
	if opts["tip"] == "index" {
		return errors.New("palm options require tip \"wrist\"")
	}
	if solver, ok := opts["solver"]; ok && solver != "two_bone" {
		return errors.New("palm options require solver \"two_bone\"")
	}
	if target, ok := args[1].([]any); ok && len(target) > 0 && target[0] == "pin" {
		return errors.New("palm options cannot use a pin target")
	}
	for _, anchor := range c.palmAnchors {
		if clipV2AnchorOwner(anchor) == "ik:"+args[0].(string) {
			return fmt.Errorf("palm option references its own IK owner: %s", clipV2Quote(anchor))
		}
	}
	return nil
}

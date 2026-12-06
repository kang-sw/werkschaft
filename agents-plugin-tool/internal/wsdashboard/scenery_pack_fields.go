package wsdashboard

import (
	"fmt"
	"math"
)

func (v *sceneryPackValidator) validateParams(params sceneryObject, reserved map[string]bool) {
	for _, name := range sceneryKeys(params) {
		field := "params." + name
		p := v.object(params[name], "params", field)
		if reserved[name] {
			v.bad("signals", field, "parameter collides with the engine or simulation namespace")
		}
		typ := sceneryString(p["type"])
		valid := false
		switch typ {
		case "float", "int":
			valid = sceneryRange(p["default"], -math.MaxFloat64, math.MaxFloat64, typ == "int")
		case "bool":
			_, valid = p["default"].(bool)
		case "vec2", "vec3", "vec4":
			valid = sceneryVector(p["default"], int(typ[3]-'0'), -math.MaxFloat64, math.MaxFloat64, false)
		case "color":
			valid = sceneryVector(p["default"], 3, 0, 1, false)
		default:
			v.bad("params", field+".type", "unknown parameter type")
		}
		if !valid {
			v.bad("params", field+".default", "default does not match parameter type")
		}
		for _, key := range []string{"min", "max", "step"} {
			v.optionalRange(p, key, "params", field, -math.MaxFloat64, math.MaxFloat64, false)
		}
		if label, exists := p["label"]; exists {
			if _, ok := label.(string); !ok {
				v.bad("params", field+".label", "expected a string")
			}
		}
		if typ == "float" || typ == "int" || typ == "bool" {
			v.identifiers[name] = true
		}
	}
}

func (v *sceneryPackValidator) validateCamera(root sceneryObject) {
	raw, exists := root["camera"]
	if !exists {
		return
	}
	camera := v.object(raw, "camera", "camera")
	if raw, exists := camera["companionStage"]; exists {
		field := "camera.companionStage"
		c := v.object(raw, "camera", field)
		v.enum(c, "source", "camera", field, true, "screens", "progress")
		if value, exists := c["clampMax"]; exists {
			if n, ok := sceneryNumber(value); !ok || n <= 0 {
				v.bad("camera", field+".clampMax", "clampMax must be positive")
			}
		}
		v.knots(c["altitudeKnots"], field+".altitudeKnots")
		if knots, exists := c["pitchKnots"]; exists {
			v.knots(knots, field+".pitchKnots")
		}
		v.optionalRange(c, "pointerYawDeg", "camera", field, 0, 30, false)
	}
	if raw, exists := camera["gallery"]; exists {
		field := "camera.gallery"
		c := v.object(raw, "camera", field)
		if eye, exists := c["eye"]; exists && !sceneryVector(eye, 3, -math.MaxFloat64, math.MaxFloat64, false) {
			v.bad("camera", field+".eye", "expected three coordinates")
		}
		for _, key := range []string{"yawDeg", "pitchDeg"} {
			v.optionalRange(c, key, "camera", field, -math.MaxFloat64, math.MaxFloat64, false)
		}
		v.optionalRange(c, "fovYDeg", "camera", field, 10, 120, false)
		v.optionalRange(c, "pointerYawDeg", "camera", field, 0, 30, false)
		v.optionalRange(c, "pointerPitchDeg", "camera", field, 0, 30, false)
		v.optionalRange(c, "idleBobMeters", "camera", field, 0, 1, false)
	}
}

func (v *sceneryPackValidator) knots(value any, field string) {
	knots, ok := value.([]any)
	if !ok || len(knots) < 2 || len(knots) > sceneryPackMaxKnots {
		v.bad("camera", field, "expected 2..16 knots")
		return
	}
	previous := math.Inf(-1)
	for i, knot := range knots {
		if !sceneryVector(knot, 2, -math.MaxFloat64, math.MaxFloat64, false) {
			v.bad("camera", fmt.Sprintf("%s[%d]", field, i), "expected an [x, y] knot")
			continue
		}
		x := knot.([]any)[0].(float64)
		if x <= previous {
			v.bad("camera", fmt.Sprintf("%s[%d]", field, i), "knot x coordinates must strictly increase")
		}
		previous = x
	}
}

func (v *sceneryPackValidator) validateTargets() {
	for _, name := range sceneryKeys(v.targets) {
		field := "targets." + name
		t := v.object(v.targets[name], "targets", field)
		if !sceneryOneOf(sceneryString(t["size"]), "full", "half", "quarter") && !sceneryVector(t["size"], 2, 1, sceneryPackMaxFixedSize, true) {
			v.bad("targets", field+".size", "expected full/half/quarter or fixed integer dimensions 1..4096")
		}
		v.enum(t, "format", "targets", field, false, "rgba8", "rgba16f", "r16f")
		v.enum(t, "filter", "targets", field, false, "linear", "nearest")
		v.enum(t, "wrap", "targets", field, false, "clamp", "repeat")
		v.optionalBool(t, "depth", "targets", field)
		v.optionalBool(t, "pingPong", "targets", field)
		if mipmap, exists := t["mipmap"]; exists {
			if _, ok := mipmap.(bool); !ok {
				v.expression(mipmap, field+".mipmap", false)
			}
		}
		v.budget++
		if t["pingPong"] == true {
			v.budget++
		}
	}
}

func (v *sceneryPackValidator) validateTextures() {
	for _, name := range sceneryKeys(v.textures) {
		field := "textures." + name
		t := v.object(v.textures[name], "textures", field)
		v.fileReference(t["file"], field+".file", ".png", ".webp")
		v.enum(t, "filter", "textures", field, false, "linear", "nearest")
		v.enum(t, "wrap", "textures", field, false, "clamp", "repeat")
		v.optionalBool(t, "mipmap", "textures", field)
	}
}

func (v *sceneryPackValidator) validateSignals(root, params sceneryObject, reserved map[string]bool) {
	raw, exists := root["signals"]
	if !exists {
		return
	}
	signals, ok := raw.([]any)
	if !ok || len(signals) > sceneryPackMaxSignals {
		v.bad("signals", "signals", "expected an ordered array with at most 32 signals")
	}
	for _, raw := range signals {
		s, _ := raw.(sceneryObject)
		name := sceneryString(s["name"])
		v.allSignals[name] = true
		if s["type"] == "edge" {
			v.allSignals[name+"_epoch"] = true
		}
	}
	seen := map[string]bool{}
	for i, raw := range signals {
		field := fmt.Sprintf("signals[%d]", i)
		s := v.object(raw, "signals", field)
		name := sceneryString(s["name"])
		if !sceneryNamePattern.MatchString(name) || seen[name] {
			v.bad("name", field+".name", "invalid or duplicate signal name")
		}
		seen[name] = true
		names := []string{name}
		if s["type"] == "edge" {
			names = append(names, name+"_epoch")
		}
		for _, n := range names {
			_, param := params[n]
			if reserved[n] || param || v.signals[n] {
				v.bad("signals", field+".name", "signal collides with an existing identifier")
			}
		}
		switch s["type"] {
		case "edge":
			v.expression(s["input"], field+".input", true)
			if _, ok := sceneryNumber(s["threshold"]); !ok {
				v.bad("signals", field+".threshold", "expected a number")
			}
			v.enum(s, "direction", "signals", field, false, "rising", "falling", "both")
		case "latch":
			v.expression(s["trigger"], field+".trigger", true)
			if duration, ok := sceneryNumber(s["durationMs"]); !ok || duration <= 0 || duration > 600000 {
				v.bad("signals", field+".durationMs", "duration must be positive and at most 600000 ms")
			}
		case "spring":
			v.expression(s["target"], field+".target", true)
			if n, ok := sceneryNumber(s["frequencyHz"]); !ok || n <= 0 {
				v.bad("signals", field+".frequencyHz", "frequency must be positive")
			}
			v.optionalRange(s, "damping", "signals", field, 0, math.MaxFloat64, false)
		case "expr":
			v.expression(s["expr"], field+".expr", true)
		default:
			v.bad("signals", field+".type", "unknown signal type")
		}
		for _, n := range names {
			v.signals[n], v.identifiers[n] = true, true
		}
	}
}

func (v *sceneryPackValidator) validateCadence(root sceneryObject) {
	raw, exists := root["cadence"]
	if !exists {
		return
	}
	c := v.object(raw, "cadence", "cadence")
	v.expression(c["activeWhen"], "cadence.activeWhen", false)
	if !sceneryRange(c["activeFps"], 1, 60, false) {
		v.bad("cadence", "cadence.activeFps", "active FPS must be 1..60")
	}
	active, _ := sceneryNumber(c["activeFps"])
	if !sceneryRange(c["idleFps"], 1, active, false) {
		v.bad("cadence", "cadence.idleFps", "idle FPS must be 1..activeFps")
	}
}

func (v *sceneryPackValidator) lifecycle(value any, field string) {
	l := v.object(value, "lifecycle", field)
	v.enum(l, "mode", "lifecycle", field, false, "once", "on-change", "always", "interval")
	if l["mode"] == "interval" && !sceneryRange(l["intervalMs"], 16, 600000, false) {
		v.bad("lifecycle", field+".intervalMs", "interval mode requires intervalMs in 16..600000")
	} else {
		v.optionalRange(l, "intervalMs", "lifecycle", field, 16, 600000, false)
	}
	v.optionalRange(l, "cooldownMs", "lifecycle", field, 0, 600000, false)
	if when, exists := l["when"]; exists {
		v.expression(when, field+".when", false)
	}
	watch, watchOK := l["watch"].([]any)
	if _, exists := l["watch"]; exists && !watchOK {
		v.bad("lifecycle", field+".watch", "expected a watch array")
	}
	for i, raw := range watch {
		f := fmt.Sprintf("%s.watch[%d]", field, i)
		w := v.object(raw, "lifecycle", f)
		if !v.identifiers[sceneryString(w["var"])] {
			v.bad("reference", f+".var", "watch variable is not a declared identifier")
		}
		v.optionalRange(w, "epsilon", "lifecycle", f, 0, math.MaxFloat64, false)
	}
	invalidate, invalidateOK := l["invalidateOn"].([]any)
	if _, exists := l["invalidateOn"]; exists && !invalidateOK {
		v.bad("lifecycle", field+".invalidateOn", "expected a signal-name array")
	}
	for i, name := range invalidate {
		if !v.signals[sceneryString(name)] {
			v.bad("reference", fmt.Sprintf("%s.invalidateOn[%d]", field, i), "invalidation requires a declared or simulation signal")
		}
	}
	if l["mode"] == "on-change" && len(watch) == 0 && len(invalidate) == 0 {
		v.bad("lifecycle", field, "on-change mode requires watch or invalidateOn")
	}
}

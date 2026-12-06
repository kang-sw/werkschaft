package wsdashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

func (v *sceneryPackValidator) validatePasses(passes []any, ok bool) {
	if !ok || len(passes) == 0 || len(passes) > sceneryPackMaxPasses {
		v.bad("passes", "passes", "expected 1..8 passes")
	}
	seen := map[string]bool{}
	simCount, skyCount := 0, 0
	writesScreen := false
	for i, raw := range passes {
		field := fmt.Sprintf("passes[%d]", i)
		p := v.object(raw, "passes", field)
		id := sceneryString(p["id"])
		if !sceneryPassIDPattern.MatchString(id) || seen[id] {
			v.bad("passes", field+".id", "invalid or duplicate pass id")
		}
		seen[id] = true
		if lifecycle, exists := p["lifecycle"]; exists {
			v.lifecycle(lifecycle, field+".lifecycle")
		}
		typ := sceneryString(p["type"])
		switch typ {
		case "init", "bake", "tiled", "buffer", "mesh", "composite":
			target := v.drawFields(p, field, typ)
			writesScreen = writesScreen || target == "screen"
			if typ == "tiled" {
				if !sceneryVector(p["tiles"], 2, 1, 16, true) {
					v.bad("passes", field+".tiles", "tiles must be two integers in 1..16")
				}
				v.optionalRange(p, "budgetMs", "passes", field, 0.25, 8, false)
				v.optionalBool(p, "reproject", "passes", field)
				t, _ := v.targets[target].(sceneryObject)
				if t["pingPong"] != true {
					v.bad("reference", field+".target", "tiled passes require a ping-pong target")
				}
			}
			if typ == "mesh" {
				v.mesh(p, field)
			}
		case "sim":
			simCount++
			if simCount > 1 {
				v.bad("passes", field, "only one simulation pass is permitted")
			}
			if _, ok := sceneryPackSimPresets[sceneryString(p["preset"])]; !ok {
				v.bad("sim_preset", field+".preset", "unknown simulation preset")
			}
			if params, exists := p["params"]; exists {
				obj := v.object(params, "passes", field+".params")
				for _, key := range sceneryKeys(obj) {
					if _, ok := sceneryNumber(obj[key]); !ok {
						v.bad("passes", field+".params."+key, "simulation parameters must be numbers")
					}
				}
			}
		case "ws-sky":
			skyCount++
			if skyCount > 1 {
				v.bad("passes", field, "only one sky pass is permitted")
			}
			v.enum(p, "profile", "passes", field, true, "rail-compact", "full")
			v.enum(p, "layers", "passes", field, true, "ground", "cirrus")
			v.optionalBool(p, "draw", "passes", field)
			_, hasTarget := p["target"]
			if p["draw"] == true || hasTarget {
				target := v.passTarget(p, field, true, false)
				writesScreen = writesScreen || p["draw"] == true && target == "screen"
			}
		case "ws-precip":
			if skyCount == 0 {
				v.bad("passes", field, "precipitation requires an earlier sky pass")
			}
			target := v.passTarget(p, field, true, false)
			writesScreen = writesScreen || target == "screen"
			v.optionalBool(p, "depth", "passes", field)
			if p["depth"] == true {
				v.requireDepth(target, field+".depth")
			}
			for _, key := range []string{"camera", "lens"} {
				if raw, exists := p[key]; exists {
					items, ok := raw.([]any)
					if !ok || len(items) != 3 {
						v.bad("passes", field+"."+key, "expected three camera/lens values")
						continue
					}
					for j, value := range items {
						if _, numeric := sceneryNumber(value); numeric {
							continue
						}
						f := fmt.Sprintf("%s.%s[%d]", field, key, j)
						if _, expr := value.(string); expr && (key == "camera" || j == 0) {
							v.expression(value, f, false)
						} else {
							v.bad("passes", f, "expected a number or permitted expression")
						}
					}
				}
			}
		default:
			v.bad("pass_type", field+".type", "unknown pass type")
		}
	}
	if !writesScreen {
		v.bad("passes", "passes", "at least one pass must write screen")
	}
}

func (v *sceneryPackValidator) passTarget(p sceneryObject, field string, required, composite bool) string {
	raw, exists := p["target"]
	if !exists && composite {
		return "screen"
	}
	if !exists {
		if required {
			v.bad("passes", field+".target", "target is required")
		}
		return ""
	}
	target, ok := raw.(string)
	if !ok || target == "" || composite && target != "screen" {
		v.bad("passes", field+".target", "invalid target (composite must write screen)")
		return ""
	}
	if _, exists := v.targets[target]; target != "screen" && !exists {
		v.bad("reference", field+".target", "undeclared target")
	}
	return target
}

func (v *sceneryPackValidator) drawFields(p sceneryObject, field, typ string) string {
	target := v.passTarget(p, field, typ != "composite", typ == "composite")
	for _, key := range []string{"vert", "frag"} {
		raw, exists := p[key]
		if !exists {
			if key == "frag" || typ == "mesh" {
				v.bad("passes", field+"."+key, "shader file is required")
			}
			continue
		}
		v.fileReference(raw, field+"."+key, ".glsl")
	}
	v.enum(p, "depth", "passes", field, false, "off", "always", "less", "lequal")
	v.enum(p, "blend", "passes", field, false, "none", "alpha", "additive", "max")
	v.enum(p, "cull", "passes", field, false, "none", "back", "front")
	v.optionalBool(p, "depthWrite", "passes", field)
	v.optionalBool(p, "colorWrite", "passes", field)
	if depth, exists := p["depth"]; exists && depth != "off" {
		v.requireDepth(target, field+".depth")
	}
	if raw, exists := p["clear"]; exists {
		c := v.object(raw, "passes", field+".clear")
		if color, exists := c["color"]; exists && !sceneryVector(color, 4, -math.MaxFloat64, math.MaxFloat64, false) {
			v.bad("passes", field+".clear.color", "expected four color components")
		}
		v.optionalBool(c, "depth", "passes", field+".clear")
		if c["depth"] == true {
			v.requireDepth(target, field+".clear.depth")
		}
	}
	if raw, exists := p["inputs"]; exists {
		inputs := v.object(raw, "passes", field+".inputs")
		for _, uniform := range sceneryKeys(inputs) {
			f := field + ".inputs." + uniform
			if !sceneryUniformPattern.MatchString(uniform) || strings.HasPrefix(uniform, "uWs") || strings.HasPrefix(uniform, "uParam_") {
				v.bad("passes", f, "invalid or reserved sampler uniform")
			}
			v.inputReference(inputs[uniform], f)
		}
	}
	return target
}

func (v *sceneryPackValidator) requireDepth(target, field string) {
	t, _ := v.targets[target].(sceneryObject)
	if target == "screen" || t["depth"] != true {
		v.bad("reference", field, "depth requires a declared target with depth enabled")
	}
}

func (v *sceneryPackValidator) inputReference(value any, field string) {
	parts := strings.Split(sceneryString(value), ":")
	valid := false
	if len(parts) == 2 || len(parts) == 3 && parts[2] == "prev" {
		switch parts[0] {
		case "target":
			t, exists := v.targets[parts[1]]
			valid = exists
			if len(parts) == 3 {
				obj, _ := t.(sceneryObject)
				valid = valid && obj["pingPong"] == true
			}
		case "texture":
			_, valid = v.textures[parts[1]]
			valid = valid && len(parts) == 2
		case "sim":
			valid = v.simOutputs[parts[1]] && len(parts) == 2
		}
	}
	if !valid {
		v.bad("reference", field, "invalid or undeclared sampler source")
	}
}

func (v *sceneryPackValidator) mesh(p sceneryObject, field string) {
	topology := sceneryString(p["topology"])
	v.enum(p, "topology", "passes", field, true, "grid", "blade", "ribbon", "billboard", "box", "sphere", "cylinder", "points", "indexed")
	params := sceneryObject{}
	if raw, exists := p["topologyParams"]; exists {
		params = v.object(raw, "passes", field+".topologyParams")
	}
	paramField := field + ".topologyParams"
	valid := true
	// The canonical parameter ranges bound their vertices. Only indexed data
	// needs an explicit vertex count; quality-dependent clamps live in the runtime.
	switch topology {
	case "grid":
		valid = sceneryVector(params["cells"], 2, 1, 255, true)
	case "blade", "ribbon":
		v.optionalRange(params, "segments", "passes", paramField, 1, 64, true)
	case "sphere":
		segments, ok := params["segments"].([]any)
		valid = ok && len(segments) == 2 && sceneryRange(segments[0], 3, 128, true) && sceneryRange(segments[1], 2, 64, true)
	case "cylinder":
		valid = sceneryRange(params["segments"], 3, 128, true)
		v.optionalBool(params, "caps", "passes", paramField)
	case "points":
		valid = sceneryRange(params["count"], 1, sceneryPackMaxInstances, true)
	}
	if !valid {
		v.bad("passes", paramField, "missing or out-of-range topology parameters")
	}
	if instances, exists := p["instances"]; exists {
		if n, ok := sceneryNumber(instances); ok && n > sceneryPackMaxInstances {
			v.bad("budget", field+".instances", "instance count exceeds 16384")
		} else if !sceneryRange(instances, 1, sceneryPackMaxInstances, true) {
			v.bad("passes", field+".instances", "instance count must be a positive integer")
		}
	}
	for _, key := range []string{"geometry", "instanceData"} {
		raw, exists := p[key]
		if topology != "indexed" {
			if exists {
				v.bad("passes", field+"."+key, "data files require indexed topology")
			}
			continue
		}
		if !exists {
			if key == "geometry" {
				v.bad("passes", field+".geometry", "indexed topology requires geometry")
			}
			continue
		}
		if name := v.fileReference(raw, field+"."+key, ".json"); name != "" {
			v.meshData(name, key == "geometry")
		}
	}
}

func (v *sceneryPackValidator) meshData(name string, geometry bool) {
	bad := func(field, message string) { v.issue("data_file", field, name, message) }
	var obj sceneryObject
	if err := json.Unmarshal(v.files[name].Data, &obj); err != nil || obj == nil {
		bad("", "mesh data must be a JSON object")
		return
	}
	widths, ok := obj["widths"].([]any)
	if !ok || len(widths) < 1 || len(widths) > 8 {
		bad("widths", "expected 1..8 attribute widths")
		return
	}
	stride := 0
	for _, width := range widths {
		if !sceneryRange(width, 1, 4, true) {
			bad("widths", "attribute widths must be integers in 1..4")
			return
		}
		stride += int(width.(float64))
	}
	data, ok := obj["data"].([]any)
	if !ok || len(data)%stride != 0 {
		bad("data", "data length must be an integral number of records")
		return
	}
	for _, component := range data {
		if _, ok := sceneryNumber(component); !ok {
			bad("data", "attribute data must contain finite numbers")
			break
		}
	}
	count := len(data) / stride
	cap := sceneryPackMaxInstances
	if geometry {
		cap = sceneryPackMaxVertices
	}
	if count > cap {
		v.issue("budget", "data", name, "mesh data exceeds its record budget")
	}
	if !geometry {
		// An instance file supplies the pass's instance count, which is 1..cap.
		if count == 0 {
			bad("data", "instance data must contain at least one record")
		}
		return
	}
	indices, ok := obj["indices"].([]any)
	if !ok || len(indices)%3 != 0 {
		bad("indices", "indices must be a triangle array")
		return
	}
	for _, index := range indices {
		if !sceneryRange(index, 0, min(float64(count-1), 65535), true) {
			bad("indices", "indices must be uint16 values below vertex count")
			break
		}
	}
}

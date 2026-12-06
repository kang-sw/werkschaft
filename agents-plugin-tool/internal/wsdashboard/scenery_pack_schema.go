package wsdashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Source of truth: frontend/src/shader-pack/manifest-types.ts. Keep the
// constants, engine namespace, sim table and conformance corpus in sync.
const (
	sceneryPackManifestName  = "shader-pack.json"
	sceneryPackSchema        = "ws-shader-pack/v1"
	sceneryPackMaxFiles      = 64
	sceneryPackManifestCap   = 64 << 10
	sceneryPackGlslCap       = 64 << 10
	sceneryPackJSONCap       = 256 << 10
	sceneryPackImageCap      = 1 << 20
	sceneryPackSizeCap       = 4 << 20
	sceneryPackMaxInstalled  = 32
	sceneryPackMaxDevFolders = 8
	sceneryPackMaxPasses     = 8
	sceneryPackMaxTargets    = 4
	sceneryPackMaxSignals    = 32
	sceneryPackMaxParams     = 32
	sceneryPackMaxTextures   = 8
	sceneryPackMaxExprLength = 256
	sceneryPackMaxKnots      = 16
	sceneryPackMaxFixedSize  = 4096
	sceneryPackMaxVertices   = 65536
	sceneryPackMaxInstances  = 16384
	sceneryPackMaxFileName   = 64
)

var (
	sceneryPackIDPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
	sceneryPassIDPattern  = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,31}$`)
	sceneryNamePattern    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,31}$`)
	sceneryFilePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*(\.[a-zA-Z0-9_-]+)*$`)
	sceneryUniformPattern = regexp.MustCompile(`^u[A-Z][A-Za-z0-9_]{0,31}$`)
	sceneryEngineNames    = strings.Fields("time dt frame timeOfDay season uAltitude uAltitudeVel scrollProgress scrollScreens scrollVelocity scrollOffsetPx quality skyBusy precipActive reducedMotion dragging rain snow wetness lightning cloudCover fog visibility night width height")
	sceneryPackSimPresets = map[string]sceneryPackSimPreset{
		"lens-water-v3": {
			Signals: strings.Fields("breachActive lensWet emergeEnergy plungeEnergy camTilt"),
			Outputs: strings.Fields("field trail"), Uniforms: strings.Fields("uBreach uBreachT uWater uWaterTex"),
			PersistentTargets: 2,
		},
	}
)

type sceneryPackSimPreset struct {
	Signals, Outputs, Uniforms []string
	PersistentTargets          int
}

type sceneryPackFile struct {
	Name string
	Size int64
	Data []byte // Required for the manifest and every .json data file.
}

type sceneryPackIssue struct {
	Code, Path, File, Message string
}

type sceneryPackInfo struct {
	ID, Name string
	Slots    []string
}

type sceneryObject = map[string]any

type sceneryPackValidator struct {
	issues      []sceneryPackIssue
	files       map[string]sceneryPackFile
	targets     sceneryObject
	textures    sceneryObject
	identifiers map[string]bool
	signals     map[string]bool
	allSignals  map[string]bool
	simOutputs  map[string]bool
	budget      int
}

// validateSceneryPackFiles validates an in-memory flat pack. It performs no
// filesystem operations and never mutates caller-owned bytes or objects.
func validateSceneryPackFiles(files []sceneryPackFile) (sceneryPackInfo, []sceneryPackIssue) {
	v := sceneryPackValidator{
		files: make(map[string]sceneryPackFile), identifiers: make(map[string]bool),
		signals: make(map[string]bool), allSignals: make(map[string]bool), simOutputs: make(map[string]bool),
	}
	v.validateFiles(files)
	manifest, found := v.files[sceneryPackManifestName]
	if !found {
		v.issue("file_missing", "", sceneryPackManifestName, "manifest is missing")
		return sceneryPackInfo{}, v.issues
	}
	var root sceneryObject
	if err := json.Unmarshal(manifest.Data, &root); err != nil || root == nil {
		v.issue("json", "", sceneryPackManifestName, "manifest must be a JSON object")
		return sceneryPackInfo{}, v.issues
	}
	if root["schema"] != sceneryPackSchema {
		v.bad("schema", "schema", "expected ws-shader-pack/v1")
	}
	info := sceneryPackInfo{ID: sceneryString(root["id"]), Name: sceneryString(root["name"])}
	if !sceneryPackIDPattern.MatchString(info.ID) {
		v.bad("id", "id", "invalid pack id")
	} else if sceneryOneOf(info.ID, "auto", "off", "default") {
		v.bad("reserved_id", "id", "pack id is reserved")
	}
	if n := utf8.RuneCountInString(info.Name); n < 1 || n > 64 {
		v.bad("name", "name", "name must have 1..64 characters")
	}
	slots, ok := root["slots"].([]any)
	seenSlots := map[string]bool{}
	if !ok || len(slots) == 0 {
		v.bad("slots", "slots", "expected a nonempty slot array")
	}
	for i, slot := range slots {
		s := sceneryString(slot)
		if !sceneryOneOf(s, "companionStage", "gallery") || seenSlots[s] {
			v.bad("slots", fmt.Sprintf("slots[%d]", i), "unknown or repeated slot")
		}
		seenSlots[s] = true
		info.Slots = append(info.Slots, s)
	}
	for _, name := range sceneryEngineNames {
		v.identifiers[name] = true
	}
	// All preset names are reserved, even if the pack does not declare a sim.
	reserved := map[string]bool{}
	for name := range v.identifiers {
		reserved[name] = true
	}
	for _, preset := range sceneryPackSimPresets {
		for _, name := range preset.Signals {
			reserved[name] = true
		}
	}
	passes, passesOK := root["passes"].([]any)
	for _, raw := range passes {
		pass, _ := raw.(sceneryObject)
		if pass["type"] == "sim" {
			if preset, exists := sceneryPackSimPresets[sceneryString(pass["preset"])]; exists {
				v.budget += preset.PersistentTargets
				for _, name := range preset.Signals {
					v.signals[name], v.identifiers[name] = true, true
				}
				for _, name := range preset.Outputs {
					v.simOutputs[name] = true
				}
			}
		}
	}
	params := v.collection(root, "params", "params", sceneryPackMaxParams)
	v.validateParams(params, reserved)
	v.validateCamera(root)
	v.targets = v.collection(root, "targets", "targets", -1)
	v.textures = v.collection(root, "textures", "textures", sceneryPackMaxTextures)
	v.validateSignals(root, params, reserved)
	v.validateTargets()
	v.validateTextures()
	v.validateCadence(root)
	v.validatePasses(passes, passesOK)
	if v.budget > sceneryPackMaxTargets {
		v.bad("budget", "targets", "persistent target budget exceeds 4 (including ping-pong and simulation targets)")
	}
	return info, v.issues
}

func (v *sceneryPackValidator) issue(code, field, file, message string) {
	v.issues = append(v.issues, sceneryPackIssue{Code: code, Path: field, File: file, Message: message})
}

func (v *sceneryPackValidator) bad(code, field, message string) {
	v.issue(code, field, sceneryPackManifestName, message)
}

func (v *sceneryPackValidator) validateFiles(files []sceneryPackFile) {
	if len(files) > sceneryPackMaxFiles {
		v.bad("file_count", "", "pack contains more than 64 files")
	}
	var total int64
	for _, file := range files {
		if !sceneryFilePattern.MatchString(file.Name) || len(file.Name) > sceneryPackMaxFileName {
			v.issue("file_name", "", file.Name, "invalid flat file name")
		}
		if _, exists := v.files[file.Name]; exists {
			v.issue("file_name", "", file.Name, "duplicate file name")
		}
		v.files[file.Name] = file
		cap := int64(0)
		switch path.Ext(file.Name) {
		case ".glsl":
			cap = sceneryPackGlslCap
		case ".json":
			cap = sceneryPackJSONCap
			if file.Name == sceneryPackManifestName {
				cap = sceneryPackManifestCap
			} else if !json.Valid(file.Data) {
				v.issue("data_file", "", file.Name, "data file must contain JSON")
			}
		case ".png", ".webp":
			cap = sceneryPackImageCap
		default:
			v.issue("file_type", "", file.Name, "unsupported file type or directory")
		}
		size := max(file.Size, int64(len(file.Data)))
		if file.Size < 0 || cap > 0 && size > cap {
			v.issue("file_size", "", file.Name, "file exceeds its byte cap")
		}
		// Saturation keeps malicious int64 metadata from wrapping the sum.
		total += min(max(size, 0), int64(sceneryPackSizeCap)+1)
	}
	if total > sceneryPackSizeCap {
		v.bad("pack_size", "", "pack exceeds 4 MiB")
	}
}

func sceneryString(value any) string { s, _ := value.(string); return s }

func sceneryOneOf(s string, options ...string) bool {
	for _, option := range options {
		if s == option {
			return true
		}
	}
	return false
}

func sceneryKeys(obj sceneryObject) []string {
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sceneryNumber(value any) (float64, bool) {
	n, ok := value.(float64)
	return n, ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}

func sceneryRange(value any, low, high float64, integral bool) bool {
	n, ok := sceneryNumber(value)
	return ok && n >= low && n <= high && (!integral || n == math.Trunc(n))
}

func sceneryVector(value any, length int, low, high float64, integral bool) bool {
	items, ok := value.([]any)
	if !ok || len(items) != length {
		return false
	}
	for _, item := range items {
		if !sceneryRange(item, low, high, integral) {
			return false
		}
	}
	return true
}

func (v *sceneryPackValidator) object(value any, code, field string) sceneryObject {
	obj, ok := value.(sceneryObject)
	if !ok {
		v.bad(code, field, "expected an object")
	}
	return obj
}

func (v *sceneryPackValidator) collection(root sceneryObject, key, code string, cap int) sceneryObject {
	raw, exists := root[key]
	if !exists {
		return nil
	}
	obj := v.object(raw, code, key)
	if cap >= 0 && len(obj) > cap {
		v.bad(code, key, fmt.Sprintf("collection exceeds %d entries", cap))
	}
	for _, name := range sceneryKeys(obj) {
		if !sceneryNamePattern.MatchString(name) {
			v.bad("name", key+"."+name, "invalid member name")
		}
	}
	return obj
}

func (v *sceneryPackValidator) optionalRange(obj sceneryObject, key, code, field string, low, high float64, integral bool) {
	if value, exists := obj[key]; exists && !sceneryRange(value, low, high, integral) {
		v.bad(code, field+"."+key, "number outside permitted range")
	}
}

func (v *sceneryPackValidator) optionalBool(obj sceneryObject, key, code, field string) {
	if value, exists := obj[key]; exists {
		if _, ok := value.(bool); !ok {
			v.bad(code, field+"."+key, "expected a boolean")
		}
	}
}

func (v *sceneryPackValidator) enum(obj sceneryObject, key, code, field string, required bool, options ...string) {
	value, exists := obj[key]
	if !exists && !required {
		return
	}
	if !sceneryOneOf(sceneryString(value), options...) {
		v.bad(code, field+"."+key, "unknown or missing enum value")
	}
}

func (v *sceneryPackValidator) expression(value any, field string, earlierOnly bool) {
	source, ok := value.(string)
	if !ok {
		v.bad("expr", field, "expected an expression string")
		return
	}
	names, err := sceneryPackExprIdentifiers(source)
	if err != nil {
		v.bad("expr", field, err.Error())
		return
	}
	for _, name := range names {
		if !v.identifiers[name] {
			code := "expr"
			if earlierOnly && v.allSignals[name] {
				code = "signals"
			}
			v.bad(code, field, "unknown or unavailable identifier: "+name)
			return
		}
	}
}

func (v *sceneryPackValidator) fileReference(value any, field string, extensions ...string) string {
	name, ok := value.(string)
	if !ok || !sceneryFilePattern.MatchString(name) || len(name) > sceneryPackMaxFileName || !sceneryOneOf(path.Ext(name), extensions...) {
		v.bad("file_name", field, "invalid file name or extension for this role")
		return ""
	}
	if _, exists := v.files[name]; !exists {
		v.issue("file_missing", field, name, "referenced file is missing")
		return ""
	}
	return name
}

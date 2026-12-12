package wsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// HarnessInstructionsPrefix names the global-only structured key family that
// stores instruction entries for one destination harness:
// agent.harness_instructions.<harness>, where <harness> is the exact backend
// registration name. Each value has the shape
//
//	{"text"?: string, "disabled"?: bool,
//	 "models"?: {"<exact resolved model ID>": {"text"?: string, "disabled"?: bool}}}
//
// An absent field means the shipped value (or none); an object left empty
// deletes the key. The value lives in the global file's structured_overrides
// member, which every supported older writer decodes as a raw-JSON map and so
// retains on an unrelated save. Project, repo and session layers never supply
// or override it. Writers edit one field at a time on the raw object
// (ApplyHarnessInstructionEdit), so sibling levels, sibling models and members
// a newer writer added all survive.
const HarnessInstructionsPrefix = "agent.harness_instructions."

// MaxHarnessInstructionText bounds one level's stored text in bytes.
const MaxHarnessInstructionText = 32 << 10

const maxHarnessInstructionModelID = 256

var harnessInstructionsNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// shippedHarnessInstructions holds the packaged harness-level defaults, keyed
// by exact backend registration name. Reset restores these; a harness absent
// here ships no text. The product ships no model-level defaults.
var shippedHarnessInstructions = map[string]string{
	"codex": "wsflow subagents and asynchronous jobs that announce completion deliver their results automatically. " +
		"Do not sleep, set timers or poll to wait for them. Continue independent work if available. " +
		"When progress depends on the result, end the current turn and resume on the completion notification.",
}

// HarnessInstructionsKey returns the exact storage key for harness.
func HarnessInstructionsKey(harness string) string { return HarnessInstructionsPrefix + harness }

// ValidHarnessInstructionsName reports whether harness can name a key of the
// family. It does not check that a backend of that name is registered.
func ValidHarnessInstructionsName(harness string) bool {
	return harnessInstructionsNameRE.MatchString(harness)
}

// ShippedHarnessInstruction returns the packaged harness-level default text
// for harness, or "" when the product ships none.
func ShippedHarnessInstruction(harness string) string { return shippedHarnessInstructions[harness] }

// ShippedHarnessInstructionHarnesses lists the harnesses with a packaged
// default, sorted.
func ShippedHarnessInstructionHarnesses() []string {
	out := make([]string, 0, len(shippedHarnessInstructions))
	for name := range shippedHarnessInstructions {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// HarnessInstructionLevel is one level's stored fields and resolved text.
type HarnessInstructionLevel struct {
	// Effective is the text a launch composes for this level: "" when the
	// level is disabled or holds neither a stored nor a shipped text.
	Effective string `json:"effective"`
	// Shipped is the packaged default ("" for none), the reset target.
	Shipped string `json:"shipped,omitempty"`
	// Text is the stored custom text, meaningful only when HasText.
	Text    string `json:"text,omitempty"`
	HasText bool   `json:"has_text,omitempty"`
	// Disabled is the stored disabled flag; true suppresses the level.
	Disabled bool `json:"disabled,omitempty"`
}

func (l *HarnessInstructionLevel) resolve() {
	switch {
	case l.Disabled:
		l.Effective = ""
	case l.HasText:
		l.Effective = l.Text
	default:
		l.Effective = l.Shipped
	}
}

// HarnessInstructions is one harness's parsed global value with the shipped
// default applied.
type HarnessInstructions struct {
	Harness string                  `json:"harness"`
	Level   HarnessInstructionLevel `json:"level"`
	// Models holds the stored model entries only, keyed by exact model ID.
	Models map[string]HarnessInstructionLevel `json:"models,omitempty"`
}

// Effective returns the harness-level and model-level text a launch composes
// for the exact resolved model ID. An empty model is unknown and resolves the
// harness level alone. Matching is exact: no alias, prefix or case folding.
func (h HarnessInstructions) Effective(model string) (harnessText, modelText string) {
	harnessText = h.Level.Effective
	if model != "" {
		if entry, ok := h.Models[model]; ok {
			modelText = entry.Effective
		}
	}
	return harnessText, modelText
}

// ParseHarnessInstructions validates a stored value for harness and applies
// the shipped default. A nil or JSON null raw value is absent. Unknown members
// are ignored on read (a newer writer's additions), never rejected. On error
// it still returns the shipped-only value, so a launch keeps the packaged
// default while the caller reports the malformed entry.
func ParseHarnessInstructions(harness string, raw json.RawMessage) (HarnessInstructions, error) {
	out, err := parseHarnessInstructions(harness, raw)
	if err != nil {
		return shippedOnlyHarnessInstructions(harness), err
	}
	return out, nil
}

func shippedOnlyHarnessInstructions(harness string) HarnessInstructions {
	out := HarnessInstructions{Harness: harness, Level: HarnessInstructionLevel{Shipped: ShippedHarnessInstruction(harness)}}
	out.Level.resolve()
	return out
}

func parseHarnessInstructions(harness string, raw json.RawMessage) (HarnessInstructions, error) {
	out := HarnessInstructions{Harness: harness, Level: HarnessInstructionLevel{Shipped: ShippedHarnessInstruction(harness)}}
	if !ValidHarnessInstructionsName(harness) {
		return out, fmt.Errorf("harness instructions: invalid harness name %q", harness)
	}
	members, err := harnessInstructionObject(raw)
	if err != nil {
		return out, fmt.Errorf("%s: %w", HarnessInstructionsKey(harness), err)
	}
	if err := parseHarnessInstructionLevel(members, &out.Level); err != nil {
		return out, fmt.Errorf("%s: %w", HarnessInstructionsKey(harness), err)
	}
	out.Level.resolve()
	if rawModels, ok := members["models"]; ok && !isJSONNull(rawModels) {
		models, err := harnessInstructionObject(rawModels)
		if err != nil {
			return out, fmt.Errorf("%s: models: %w", HarnessInstructionsKey(harness), err)
		}
		for id, rawEntry := range models {
			if err := validateHarnessInstructionModelID(id); err != nil {
				return out, fmt.Errorf("%s: models: %w", HarnessInstructionsKey(harness), err)
			}
			entryMembers, err := harnessInstructionObject(rawEntry)
			if err != nil {
				return out, fmt.Errorf("%s: models[%q]: %w", HarnessInstructionsKey(harness), id, err)
			}
			var level HarnessInstructionLevel
			if err := parseHarnessInstructionLevel(entryMembers, &level); err != nil {
				return out, fmt.Errorf("%s: models[%q]: %w", HarnessInstructionsKey(harness), id, err)
			}
			level.resolve()
			if out.Models == nil {
				out.Models = map[string]HarnessInstructionLevel{}
			}
			out.Models[id] = level
		}
	}
	return out, nil
}

// ValidateHarnessInstructionsValue checks a whole stored or imported value
// without resolving it.
func ValidateHarnessInstructionsValue(harness string, raw json.RawMessage) error {
	_, err := ParseHarnessInstructions(harness, raw)
	return err
}

type cachedHarnessInstructions struct {
	value HarnessInstructions
	err   error
}

// GlobalHarnessInstructions reads the global snapshot without repeated parsing.
// The returned value, including its Models map, is shared and immutable.
// Only the global layer is read: no narrower scope can change this family.
func GlobalHarnessInstructions(opts Options, harness string) (HarnessInstructions, error) {
	path, err := GlobalPath(opts)
	if err != nil {
		return shippedOnlyHarnessInstructions(harness), err
	}
	snap, err := configSnapshot(path)
	if err != nil {
		return shippedOnlyHarnessInstructions(harness), fmt.Errorf("read global ws config %s: %w", path, err)
	}
	snap.globalOnce.Do(func() { snap.global = reconcileGlobal(cloneConfig(snap.cfg)) })
	raw, stored := snap.global.StructuredOverrides[HarnessInstructionsKey(harness)]
	// Do not admit arbitrary absent names into the snapshot's bounded cache.
	if _, shipped := shippedHarnessInstructions[harness]; !stored && !shipped {
		return ParseHarnessInstructions(harness, nil)
	}
	snap.harnessMu.Lock()
	defer snap.harnessMu.Unlock()
	if cached, ok := snap.harnessInstructions[harness]; ok {
		return cached.value, cached.err
	}
	value, err := ParseHarnessInstructions(harness, raw)
	if snap.harnessInstructions == nil {
		snap.harnessInstructions = make(map[string]cachedHarnessInstructions)
	}
	snap.harnessInstructions[harness] = cachedHarnessInstructions{value, err}
	return value, err
}

// GlobalHarnessInstructionValues returns every stored value of the family in
// the global file, keyed by harness name. The returned bytes are shared and
// must not be modified.
func GlobalHarnessInstructionValues(opts Options) (map[string]json.RawMessage, error) {
	cfg, err := loadGlobalConfig(opts)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for key, raw := range cfg.StructuredOverrides {
		if harness, ok := strings.CutPrefix(key, HarnessInstructionsPrefix); ok {
			out[harness] = raw
		}
	}
	return out, nil
}

// HarnessInstructionAction is one field-level write.
type HarnessInstructionAction string

const (
	// HarnessInstructionSet stores Text as the level's custom text.
	HarnessInstructionSet HarnessInstructionAction = "set"
	// HarnessInstructionDisable stores disabled=true on the level.
	HarnessInstructionDisable HarnessInstructionAction = "disable"
	// HarnessInstructionEnable removes the level's disabled field.
	HarnessInstructionEnable HarnessInstructionAction = "enable"
	// HarnessInstructionReset removes the level's text and disabled fields,
	// restoring the shipped value or the absence of one. A harness-level reset
	// keeps every model entry.
	HarnessInstructionReset HarnessInstructionAction = "reset"
)

// HarnessInstructionEdit names one field-level write to one level.
type HarnessInstructionEdit struct {
	Harness string
	// Model selects the harness-plus-model level by exact model ID; "" is the
	// harness level.
	Model  string
	Action HarnessInstructionAction
	Text   string
}

// ErrHarnessInstructionEdit reports an invalid edit request.
var ErrHarnessInstructionEdit = errors.New("invalid harness instruction edit")

// ApplyHarnessInstructionEdit applies edit to the stored raw value (nil when
// absent) and returns the new value, or nil when the object is left empty and
// the key must be deleted. Only the addressed fields change; every other
// member, including unknown ones, keeps its bytes.
func ApplyHarnessInstructionEdit(raw json.RawMessage, edit HarnessInstructionEdit) (json.RawMessage, error) {
	if !ValidHarnessInstructionsName(edit.Harness) {
		return nil, fmt.Errorf("%w: harness %q", ErrHarnessInstructionEdit, edit.Harness)
	}
	if edit.Model != "" {
		if err := validateHarnessInstructionModelID(edit.Model); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrHarnessInstructionEdit, err)
		}
	}
	switch edit.Action {
	case HarnessInstructionSet:
		if len(edit.Text) > MaxHarnessInstructionText {
			return nil, fmt.Errorf("%w: text exceeds %d bytes", ErrHarnessInstructionEdit, MaxHarnessInstructionText)
		}
	case HarnessInstructionDisable, HarnessInstructionEnable, HarnessInstructionReset:
		if edit.Text != "" {
			return nil, fmt.Errorf("%w: %s takes no text", ErrHarnessInstructionEdit, edit.Action)
		}
	default:
		return nil, fmt.Errorf("%w: action %q", ErrHarnessInstructionEdit, edit.Action)
	}
	if err := ValidateHarnessInstructionsValue(edit.Harness, raw); err != nil {
		return nil, err
	}
	top, err := harnessInstructionObject(raw)
	if err != nil {
		return nil, err
	}
	if edit.Model == "" {
		if err := editHarnessInstructionLevel(top, edit); err != nil {
			return nil, err
		}
		return encodeHarnessInstructionObject(top)
	}
	models := map[string]json.RawMessage{}
	if rawModels, ok := top["models"]; ok && !isJSONNull(rawModels) {
		if models, err = harnessInstructionObject(rawModels); err != nil {
			return nil, err
		}
	}
	entry, err := harnessInstructionObject(models[edit.Model])
	if err != nil {
		return nil, err
	}
	if err := editHarnessInstructionLevel(entry, edit); err != nil {
		return nil, err
	}
	if len(entry) == 0 {
		delete(models, edit.Model)
	} else if models[edit.Model], err = json.Marshal(entry); err != nil {
		return nil, err
	}
	if len(models) == 0 {
		delete(top, "models")
	} else if top["models"], err = json.Marshal(models); err != nil {
		return nil, err
	}
	return encodeHarnessInstructionObject(top)
}

// MergeHarnessInstructions merges an imported value into the stored one per
// field and per model: a field present in incoming replaces the stored field,
// an absent field keeps the stored one, and model entries merge the same way.
// It never replaces the whole harness value. The result is nil when empty.
func MergeHarnessInstructions(harness string, stored, incoming json.RawMessage) (json.RawMessage, error) {
	if err := ValidateHarnessInstructionsValue(harness, stored); err != nil {
		return nil, err
	}
	if err := ValidateHarnessInstructionsValue(harness, incoming); err != nil {
		return nil, err
	}
	dst, _ := harnessInstructionObject(stored)
	src, _ := harnessInstructionObject(incoming)
	for name, value := range src {
		if name != "models" {
			dst[name] = value
			continue
		}
		if isJSONNull(value) {
			continue
		}
		dstModels := map[string]json.RawMessage{}
		if rawModels, ok := dst["models"]; ok && !isJSONNull(rawModels) {
			dstModels, _ = harnessInstructionObject(rawModels)
		}
		srcModels, _ := harnessInstructionObject(value)
		for id, rawEntry := range srcModels {
			entry, _ := harnessInstructionObject(dstModels[id])
			incomingEntry, _ := harnessInstructionObject(rawEntry)
			for field, fieldValue := range incomingEntry {
				entry[field] = fieldValue
			}
			if len(entry) == 0 {
				continue
			}
			encoded, err := json.Marshal(entry)
			if err != nil {
				return nil, err
			}
			dstModels[id] = encoded
		}
		if len(dstModels) == 0 {
			delete(dst, "models")
			continue
		}
		encoded, err := json.Marshal(dstModels)
		if err != nil {
			return nil, err
		}
		dst["models"] = encoded
	}
	return encodeHarnessInstructionObject(dst)
}

// UpdateGlobalHarnessInstructions applies one field-level edit to the global
// file under its config lock. An edit that changes nothing writes nothing.
func UpdateGlobalHarnessInstructions(opts Options, edit HarnessInstructionEdit) error {
	return updateGlobalHarnessInstructions(opts, edit.Harness, func(raw json.RawMessage) (json.RawMessage, error) {
		return ApplyHarnessInstructionEdit(raw, edit)
	})
}

// MergeGlobalHarnessInstructions merges an imported value into the global
// file under its config lock (MergeHarnessInstructions).
func MergeGlobalHarnessInstructions(opts Options, harness string, incoming json.RawMessage) error {
	return updateGlobalHarnessInstructions(opts, harness, func(raw json.RawMessage) (json.RawMessage, error) {
		return MergeHarnessInstructions(harness, raw, incoming)
	})
}

func updateGlobalHarnessInstructions(opts Options, harness string, next func(json.RawMessage) (json.RawMessage, error)) error {
	if !ValidHarnessInstructionsName(harness) {
		return fmt.Errorf("%w: harness %q", ErrHarnessInstructionEdit, harness)
	}
	path, err := GlobalPath(opts)
	if err != nil {
		return err
	}
	key := HarnessInstructionsKey(harness)
	_, err = updateConfigFile(path, func(cfg *Config) error {
		prior, exists := cfg.StructuredOverrides[key]
		value, err := next(prior)
		if err != nil {
			return err
		}
		if value == nil {
			if !exists {
				return errConfigUnchanged
			}
			delete(cfg.StructuredOverrides, key)
			return nil
		}
		if exists && bytes.Equal(prior, value) {
			return errConfigUnchanged
		}
		if cfg.StructuredOverrides == nil {
			cfg.StructuredOverrides = map[string]json.RawMessage{}
		}
		cfg.StructuredOverrides[key] = value
		return nil
	})
	return err
}

func editHarnessInstructionLevel(members map[string]json.RawMessage, edit HarnessInstructionEdit) error {
	switch edit.Action {
	case HarnessInstructionSet:
		encoded, err := json.Marshal(edit.Text)
		if err != nil {
			return err
		}
		members["text"] = encoded
	case HarnessInstructionDisable:
		members["disabled"] = json.RawMessage("true")
	case HarnessInstructionEnable:
		delete(members, "disabled")
	case HarnessInstructionReset:
		delete(members, "text")
		delete(members, "disabled")
	}
	return nil
}

func parseHarnessInstructionLevel(members map[string]json.RawMessage, level *HarnessInstructionLevel) error {
	if rawText, ok := members["text"]; ok && !isJSONNull(rawText) {
		if err := json.Unmarshal(rawText, &level.Text); err != nil {
			return errors.New("text must be a string")
		}
		if len(level.Text) > MaxHarnessInstructionText {
			return fmt.Errorf("text exceeds %d bytes", MaxHarnessInstructionText)
		}
		level.HasText = true
	}
	if rawDisabled, ok := members["disabled"]; ok && !isJSONNull(rawDisabled) {
		if err := json.Unmarshal(rawDisabled, &level.Disabled); err != nil {
			return errors.New("disabled must be a boolean")
		}
	}
	return nil
}

func validateHarnessInstructionModelID(id string) error {
	if id == "" || id != strings.TrimSpace(id) || len(id) > maxHarnessInstructionModelID || strings.ContainsAny(id, "\r\n\t") {
		return fmt.Errorf("invalid model ID %q", id)
	}
	return nil
}

// harnessInstructionObject decodes raw as a JSON object; nil, empty or null is
// an empty object. The returned map is a fresh copy the caller may edit.
func harnessInstructionObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]json.RawMessage{}, errors.New("value must be a JSON object")
	}
	return out, nil
}

func encodeHarnessInstructionObject(members map[string]json.RawMessage) (json.RawMessage, error) {
	if len(members) == 0 {
		return nil, nil
	}
	return json.Marshal(members)
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

package wsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"strings"
	"unicode/utf8"
)

// HarnessInstructionsPrefix is followed by the exact backend registration name.
// The settings catalog checks registration. Storage has no harness allowlist.
const HarnessInstructionsPrefix = "agent.harness_instructions."

var harnessInstructionDefaults = map[string]string{
	"codex": "wsflow subagents and asynchronous jobs that announce completion deliver their results automatically. Do not sleep, set timers or poll to wait for them. Continue independent work if available. When progress depends on the result, end the current turn and resume on the completion notification.",
}

// InstructionLevel keeps omission distinct from an explicit false or saved text
// on a disabled level.
type InstructionLevel struct {
	Text     *string `json:"text,omitempty"`
	Disabled *bool   `json:"disabled,omitempty"`
}

// HarnessInstructions describes one settings row, with model IDs as literal keys.
type HarnessInstructions struct {
	InstructionLevel
	Models map[string]InstructionLevel `json:"models,omitempty"`
}

// DefaultHarnessInstructions returns a fresh Settings default, never a stored edit.
func DefaultHarnessInstructions(harness string) HarnessInstructions {
	var value HarnessInstructions
	if text, ok := harnessInstructionDefaults[harness]; ok {
		value.Text = &text
	}
	return value
}

// Effective overlays explicit settings on shipped text for display. Disabling
// affects injection only. Treat the shared model map and fields as read-only.
func (h HarnessInstructions) Effective(harness string) HarnessInstructions {
	if h.Text == nil {
		h.Text = DefaultHarnessInstructions(harness).Text
	}
	return h
}

// ParseHarnessInstructions validates a nonempty edit or partial import.
// Decode exact field names at both levels. A struct decoder also accepts
// case variants and silently turns null into a missing pointer.
func ParseHarnessInstructions(raw json.RawMessage) (HarnessInstructions, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return HarnessInstructions{}, errors.New("invalid instruction JSON")
	}
	fields, err := instructionObject(raw)
	if err != nil {
		return HarnessInstructions{}, err
	}
	models := fields["models"]
	delete(fields, "models")
	level, err := parseInstructionLevel(fields)
	if err != nil {
		return HarnessInstructions{}, err
	}
	value := HarnessInstructions{InstructionLevel: level}
	if models == nil {
		return value, nil
	}
	entries, err := instructionObject(models)
	if err != nil {
		return HarnessInstructions{}, fmt.Errorf("models: %w", err)
	}
	value.Models = make(map[string]InstructionLevel, len(entries))
	for model, entry := range entries {
		if !LaunchModelPattern.MatchString(model) {
			return HarnessInstructions{}, errors.New("invalid instruction model ID")
		}
		fields, err := instructionObject(entry)
		if err != nil {
			return HarnessInstructions{}, fmt.Errorf("model instructions: %w", err)
		}
		level, err := parseInstructionLevel(fields)
		if err != nil {
			return HarnessInstructions{}, fmt.Errorf("model instructions: %w", err)
		}
		value.Models[model] = level
	}
	return value, nil
}

// The full document has already passed json.Valid. Reject duplicate members
// before decoding a map could discard a sibling field or model patch.
func instructionObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') || !dec.More() {
		return nil, errors.New("expected a nonempty instruction object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, errors.New("invalid instruction field")
		}
		name := key.(string)
		if _, exists := fields[name]; exists {
			return nil, errors.New("duplicate instruction field")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errors.New("invalid instruction field value")
		}
		fields[name] = value
	}
	return fields, nil
}

func parseInstructionLevel(fields map[string]json.RawMessage) (InstructionLevel, error) {
	var level InstructionLevel
	for key, raw := range fields {
		switch key {
		case "text":
			if json.Unmarshal(raw, &level.Text) != nil || level.Text == nil || strings.TrimSpace(*level.Text) == "" {
				return InstructionLevel{}, errors.New("instruction text must be a non-blank string")
			}
		case "disabled":
			if json.Unmarshal(raw, &level.Disabled) != nil || level.Disabled == nil {
				return InstructionLevel{}, errors.New("instruction disabled must be a boolean")
			}
		default:
			return InstructionLevel{}, errors.New("unknown instruction field")
		}
	}
	return level, nil
}

func (level InstructionLevel) merge(patch InstructionLevel) InstructionLevel {
	if patch.Text != nil {
		level.Text = patch.Text
	}
	if patch.Disabled != nil {
		level.Disabled = patch.Disabled
	}
	return level
}

// ApplyHarnessInstructions merges explicit fields only. A nil patch resets
// the named model, or the harness level when resetModel is empty. A nil
// result removes the key. Callers must supply stored bytes, never Effective.
func ApplyHarnessInstructions(stored, patch json.RawMessage, resetModel string) (json.RawMessage, error) {
	var value HarnessInstructions
	if stored != nil {
		var err error
		value, err = ParseHarnessInstructions(stored)
		if err != nil {
			return nil, fmt.Errorf("stored harness instructions: %w", err)
		}
	}
	switch {
	case patch != nil:
		if resetModel != "" {
			return nil, errors.New("cannot combine instruction edit and reset")
		}
		edit, err := ParseHarnessInstructions(patch)
		if err != nil {
			return nil, err
		}
		value.InstructionLevel = value.InstructionLevel.merge(edit.InstructionLevel)
		if len(edit.Models) > 0 && value.Models == nil {
			value.Models = make(map[string]InstructionLevel)
		}
		for model, fields := range edit.Models {
			value.Models[model] = value.Models[model].merge(fields)
		}
	case resetModel == "":
		value.InstructionLevel = InstructionLevel{}
	case LaunchModelPattern.MatchString(resetModel):
		delete(value.Models, resetModel)
	default:
		return nil, errors.New("invalid instruction model ID")
	}
	if value.InstructionLevel == (InstructionLevel{}) && len(value.Models) == 0 {
		return nil, nil
	}
	return json.Marshal(value)
}

// UnsetModelInstructionsIf clears just one model under the global file lock.
func (r *Resolver) UnsetModelInstructionsIf(itemKey, model string, scope Scope, check StructuredPrecondition) error {
	if model == "" {
		return errors.New("model reset requires a model ID")
	}
	return r.updateHarnessInstructions(itemKey, scope, nil, model, check)
}

func (r *Resolver) updateHarnessInstructions(key string, scope Scope, patch json.RawMessage, resetModel string, check StructuredPrecondition) error {
	if harness, ok := strings.CutPrefix(key, HarnessInstructionsPrefix); !ok || harness == "" {
		return errors.New("invalid harness instruction key")
	}
	if scope != ScopeGlobal {
		return fmt.Errorf("%s is stored in global scope only", key)
	}
	path, err := GlobalPath(r.opts)
	if err != nil {
		return err
	}
	_, err = updateConfigFile(path, func(cfg *Config) error {
		if check != nil {
			if err := check(*cfg); err != nil {
				return err
			}
		}
		prior := cfg.StructuredOverrides[key]
		next, err := ApplyHarnessInstructions(prior, patch, resetModel)
		if err != nil {
			return err
		}
		var compact bytes.Buffer
		if prior != nil {
			if err := json.Compact(&compact, prior); err != nil {
				return err
			}
		}
		if bytes.Equal(compact.Bytes(), next) {
			return errConfigUnchanged
		}
		if next == nil {
			delete(cfg.StructuredOverrides, key)
			return nil
		}
		if cfg.StructuredOverrides == nil {
			cfg.StructuredOverrides = make(map[string]json.RawMessage)
		}
		cfg.StructuredOverrides[key] = next
		return nil
	})
	return err
}

// HarnessInstructionView is immutable and safe for concurrent use. The zero
// value has only shipped defaults. A present nil row denotes malformed data.
type HarnessInstructionView struct {
	rows        map[string]*HarnessInstructions
	unavailable bool
}

// LoadHarnessInstructions parses only this family once per global snapshot.
// On error, Valid distinguishes unavailable rows from unaffected harnesses.
func LoadHarnessInstructions(opts Options) (HarnessInstructionView, error) {
	path, err := GlobalPath(opts)
	if err != nil {
		return HarnessInstructionView{unavailable: true}, err
	}
	snap, err := configSnapshot(path)
	if err != nil {
		return HarnessInstructionView{unavailable: true}, fmt.Errorf("load global instructions: %w", err)
	}
	snap.instructionsOnce.Do(func() {
		rows := make(map[string]*HarnessInstructions)
		var failures []error
		for key, raw := range snap.cfg.StructuredOverrides {
			harness, ok := strings.CutPrefix(key, HarnessInstructionsPrefix)
			if !ok || harness == "" {
				continue
			}
			value, err := ParseHarnessInstructions(raw)
			if err != nil {
				rows[harness] = nil
				failures = append(failures, fmt.Errorf("%s: %w", key, err))
				continue
			}
			effective := value.Effective(harness)
			rows[harness] = &effective
		}
		snap.instructions = HarnessInstructionView{rows: rows}
		snap.instructionsErr = errors.Join(failures...)
	})
	return snap.instructions, snap.instructionsErr
}

// Valid reports whether the effective setting is known for this harness.
func (v HarnessInstructionView) Valid(harness string) bool {
	row, set := v.rows[harness]
	return !v.unavailable && (!set || row != nil)
}

// Models yields exact stored IDs, including disabled levels, for preparing
// per-model fingerprints when the runner reloads its instruction view.
func (v HarnessInstructionView) Models(harness string) iter.Seq[string] {
	var models map[string]InstructionLevel
	if row := v.rows[harness]; row != nil {
		models = row.Models
	}
	return maps.Keys(models)
}

// Resolve returns the two additive injection parts for an exact launch
// destination. An unknown model contributes no text. No I/O or JSON decoding.
func (v HarnessInstructionView) Resolve(harness, model string) (harnessText, modelText string) {
	if !v.Valid(harness) {
		return "", ""
	}
	row := v.rows[harness]
	if row == nil {
		return harnessInstructionDefaults[harness], ""
	}
	return row.injection(), row.Models[model].injection()
}

func (level InstructionLevel) injection() string {
	if level.Text == nil || (level.Disabled != nil && *level.Disabled) {
		return ""
	}
	return strings.TrimSpace(*level.Text)
}

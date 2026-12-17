package wsconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	ItemCompanionBodyTier     = "dashboard.companion_body_tier"
	ItemCompanionWorkTier     = "dashboard.companion_work_tier"
	ItemCompanionWorkBinding  = "dashboard.companion_work_binding"
	companionWorkMarkerPrefix = "companion.d-"
)

func init() {
	RegisterGlobalOnly(ItemCompanionWorkBinding)
}

var companionWorkPairIDPattern = regexp.MustCompile("^[a-z0-9]{14}$")

// CompanionModelChoice is the portable part of a direct Brain selection.
// Provider is an identifier only. An explicitly empty Model retains the harness
// default; runtime admission still enforces that harness's launch requirements.
// Harnesses without effort omit it.
type CompanionModelChoice struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

// companionWorkBinding is local to one global config. Only a matching
// selector activates this record. Export the choice alone across machines.
type companionWorkBinding struct {
	PairID string `json:"pair_id"`
	CompanionModelChoice
}

// IsCompanionWorkMarker identifies the reserved direct-choice namespace,
// including malformed identifiers. Other legacy tokens retain their semantics.
func IsCompanionWorkMarker(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value == "companion.d" || strings.HasPrefix(value, companionWorkMarkerPrefix)
}

// ValidateCompanionModelChoice validates stored shapes without performing
// runtime provider admission, endpoint lookup, or supported-effort checks.
func ValidateCompanionModelChoice(choice CompanionModelChoice) error {
	if choice.Harness == "" || normalizedHarness(choice.Harness) != choice.Harness {
		return fmt.Errorf("companion choice needs a canonical harness")
	}
	if err := ValidateTierProvider(choice.Harness, choice.Provider); err != nil {
		return err
	}
	if choice.Model != "" && (!LaunchModelPattern.MatchString(choice.Model) || strings.Contains(choice.Model, "://")) {
		return fmt.Errorf("companion choice needs a model matching %s, without a URL", LaunchModelPattern)
	}
	if choice.Effort != "" && !LaunchEffortPattern.MatchString(choice.Effort) {
		return fmt.Errorf("companion choice effort must be a lowercase word")
	}
	return nil
}

// ActiveCompanionWorkChoice resolves an exact valid pair from one snapshot.
// Unknown, duplicate, case-variant, null, and non-string members are refused.
func ActiveCompanionWorkChoice(cfg Config) (CompanionModelChoice, bool) {
	marker := cfg.Overrides[ItemCompanionWorkTier]
	if !strings.HasPrefix(marker, companionWorkMarkerPrefix) {
		return CompanionModelChoice{}, false
	}
	id := strings.TrimPrefix(marker, companionWorkMarkerPrefix)
	if !companionWorkPairIDPattern.MatchString(id) {
		return CompanionModelChoice{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(cfg.StructuredOverrides[ItemCompanionWorkBinding]))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return CompanionModelChoice{}, false
	}
	fields := map[string]string{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return CompanionModelChoice{}, false
		}
		key, ok := token.(string)
		if !ok {
			return CompanionModelChoice{}, false
		}
		switch key {
		case "pair_id", "harness", "provider", "model", "effort":
		default:
			return CompanionModelChoice{}, false
		}
		if _, duplicate := fields[key]; duplicate {
			return CompanionModelChoice{}, false
		}
		token, err = dec.Token()
		value, ok := token.(string)
		if err != nil || !ok {
			return CompanionModelChoice{}, false
		}
		fields[key] = value
	}
	if token, err = dec.Token(); err != nil || token != json.Delim('}') {
		return CompanionModelChoice{}, false
	}
	if err := dec.Decode(new(any)); err != io.EOF || fields["pair_id"] != id {
		return CompanionModelChoice{}, false
	}
	model, hasModel := fields["model"]
	if !hasModel {
		return CompanionModelChoice{}, false
	}
	choice := CompanionModelChoice{Harness: fields["harness"], Provider: fields["provider"], Model: model, Effort: fields["effort"]}
	if ValidateCompanionModelChoice(choice) != nil {
		return CompanionModelChoice{}, false
	}
	return choice, true
}

// SetCompanionWorkChoice installs a freshly identified pair in a mutable Config.
// Call within a locked global update, after runtime admission. Failure changes nothing.
func SetCompanionWorkChoice(cfg *Config, choice CompanionModelChoice) error {
	if err := ValidateCompanionModelChoice(choice); err != nil {
		return err
	}
	var entropy [9]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return fmt.Errorf("mint companion pair identifier: %w", err)
	}
	id := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(entropy[:])[:14])
	raw, err := json.Marshal(companionWorkBinding{PairID: id, CompanionModelChoice: choice})
	if err != nil {
		return err
	}
	if cfg.Overrides == nil {
		cfg.Overrides = map[string]string{}
	}
	if cfg.StructuredOverrides == nil {
		cfg.StructuredOverrides = map[string]json.RawMessage{}
	}
	cfg.Overrides[ItemCompanionWorkTier] = companionWorkMarkerPrefix + id
	cfg.StructuredOverrides[ItemCompanionWorkBinding] = raw
	return nil
}

var companionWorkPresetPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_:-]{0,63}(\.[a-z0-9][a-z0-9_-]{0,15})?$`)

// SaveCompanionWorkChoice saves either a direct pair or a preset and clears
// its binding in one global Type 5 file transaction. The caller validates
// preset resolution, provider admission and supported effort at runtime.
func SaveCompanionWorkChoice(opts Options, preset string, choice *CompanionModelChoice) error {
	if choice != nil {
		if preset != "" {
			return fmt.Errorf("choose either a Companion preset or a direct model")
		}
		if err := ValidateCompanionModelChoice(*choice); err != nil {
			return err
		}
	} else if !companionWorkPresetPattern.MatchString(preset) || IsCompanionWorkMarker(preset) {
		return fmt.Errorf("companion choice needs a valid preset")
	}
	path, err := GlobalPath(opts)
	if err != nil {
		return err
	}
	_, err = updateConfigFile(path, func(cfg *Config) error {
		if choice != nil {
			return SetCompanionWorkChoice(cfg, *choice)
		}
		_, hasBinding := cfg.StructuredOverrides[ItemCompanionWorkBinding]
		if cfg.Overrides[ItemCompanionWorkTier] == preset && !hasBinding {
			return errConfigUnchanged
		}
		if cfg.Overrides == nil {
			cfg.Overrides = map[string]string{}
		}
		cfg.Overrides[ItemCompanionWorkTier] = preset
		delete(cfg.StructuredOverrides, ItemCompanionWorkBinding)
		return nil
	})
	return err
}

// CompanionWorkSelection returns the raw selector and active choice from the
// same cached global snapshot. An unset selector is empty; runtime supplies auto.
func CompanionWorkSelection(opts Options) (string, CompanionModelChoice, bool, error) {
	cfg, err := loadGlobalConfig(opts)
	if err != nil {
		return "", CompanionModelChoice{}, false, err
	}
	choice, active := ActiveCompanionWorkChoice(cfg)
	return cfg.Overrides[ItemCompanionWorkTier], choice, active, nil
}

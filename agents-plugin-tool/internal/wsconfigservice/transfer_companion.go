package wsconfigservice

import (
	"encoding/json"
	"errors"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Destination admission failures share a safe, actionable diagnostic. Never echo
// a provider error or imported fields into a preview.
type companionTransferUnavailable struct{}

func (companionTransferUnavailable) Error() string {
	return "Companion choice unavailable: check this device's provider, load the harness's model choices in a model picker, then preview again"
}
func (companionTransferUnavailable) Is(target error) bool { return target == ErrInvalid }

var errCompanionTransferUnavailable error = companionTransferUnavailable{}

// companionTransferChoice accepts the portable shape only, never the stored
// binding. Check exact field spelling and string types before the struct decode
// (encoding/json otherwise accepts case variants and null string members).
// An explicit empty model means harness default; omission is still invalid.
func companionTransferChoice(scope wsconfig.Scope, r TransferRecord) (wsconfig.CompanionModelChoice, error) {
	if scope != wsconfig.ScopeGlobal || r.Scope != wsconfig.ScopeGlobal {
		return wsconfig.CompanionModelChoice{}, ErrScope
	}
	if len(r.Selectors) != 0 || !portableJSON(r.Value) {
		return wsconfig.CompanionModelChoice{}, ErrInvalid
	}
	var fields map[string]json.RawMessage
	if transferDecode(r.Value, &fields) != nil || fields == nil {
		return wsconfig.CompanionModelChoice{}, ErrInvalid
	}
	if _, present := fields["model"]; !present {
		return wsconfig.CompanionModelChoice{}, ErrInvalid
	}
	for key, raw := range fields {
		switch key {
		case "harness", "provider", "model", "effort":
		default:
			return wsconfig.CompanionModelChoice{}, ErrInvalid
		}
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return wsconfig.CompanionModelChoice{}, ErrInvalid
		}
		if _, ok := value.(string); !ok {
			return wsconfig.CompanionModelChoice{}, ErrInvalid
		}
	}
	var choice wsconfig.CompanionModelChoice
	if transferDecode(r.Value, &choice) != nil || wsconfig.ValidateCompanionModelChoice(choice) != nil {
		return wsconfig.CompanionModelChoice{}, ErrInvalid
	}
	return choice, nil
}

func companionTransferCurrent(cfg wsconfig.Config) json.RawMessage {
	choice, active := wsconfig.ActiveCompanionWorkChoice(cfg)
	if !active {
		return nil
	}
	raw, _ := json.Marshal(choice)
	return raw
}

// A selected direct choice and a selected preset are competing writes to the
// same selector, regardless of source order. Unchecked records confer nothing.
func checkCompanionTransferSelection(records []TransferRecord) error {
	direct, preset := false, false
	for _, r := range records {
		direct = direct || r.Key == wsconfig.ItemCompanionWorkBinding
		preset = preset || r.Key == wsconfig.ItemCompanionWorkTier
	}
	if direct && preset {
		return errors.New("conflicting_sources")
	}
	return nil
}

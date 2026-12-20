package wsconfig

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func init() {
	RegisterSetCheck([]string{ItemAgentTiny}, func(values map[string]string) error {
		if value, ok := values[ItemAgentTiny]; ok {
			_, err := parseTiny(value)
			return err
		}
		return nil
	})
}

// NormalizeTiny validates the global JSON text for both config.tune and the
// dashboard. Keep it in scalar overrides so older writers preserve the value.
func NormalizeTiny(value string) (string, error) {
	slot, err := parseTiny(value)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(slot)
	return string(raw), err
}

func parseTiny(value string) (TierSlot, error) {
	// Read exact keys once each. A struct decoder would silently accept
	// duplicate or case-insensitive overrides of the selected harness.
	invalid := fmt.Errorf("%s requires a JSON object with harness, model and effort strings", ItemAgentTiny)
	dec := json.NewDecoder(strings.NewReader(value))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return TierSlot{}, invalid
	}
	var slot TierSlot
	fields := map[string]*string{"harness": &slot.Harness, "model": &slot.Model, "effort": &slot.Effort}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return TierSlot{}, invalid
		}
		if err := dec.Decode(fields[name]); err != nil {
			return TierSlot{}, invalid
		}
		delete(fields, name)
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || len(fields) != 0 {
		return TierSlot{}, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return TierSlot{}, invalid
	}
	if err := normalizeTierSlot(&slot); err != nil {
		return TierSlot{}, fmt.Errorf("%s: %w", ItemAgentTiny, err)
	}
	if normalizedHarness(slot.Harness) == "" || slot.Harness == "pi" {
		return TierSlot{}, fmt.Errorf("%s requires claude, codex, agy, pi-rpc or werk", ItemAgentTiny)
	}
	if slot.Effort == "" || strings.Contains(slot.Model, "://") {
		return TierSlot{}, invalid
	}
	return slot, nil
}

// ResolveTiny selects a global override or the selected harness's decision
// default. Only a missing mapping (false, nil) calls for the caller's existing
// small route, which retains its own routing graph and provider binding.
func ResolveTiny(opts Options, harness string) (AgentTier, bool, error) {
	values, err := GlobalOverrides(opts)
	if err != nil {
		return AgentTier{}, false, err
	}
	if raw, ok := values[ItemAgentTiny]; ok {
		slot, err := parseTiny(raw)
		if err != nil {
			return AgentTier{}, false, err
		}
		return AgentTier{Backend: slot.Harness, Model: slot.Model, Effort: slot.Effort}, true, nil
	}
	tier, found := tinyDefaultTier(harness)
	if !found {
		return AgentTier{}, false, nil
	}
	return tier, true, nil
}

// tinyDefaultTier maps a harness to its lightweight decision default. It is
// the shared default mapping behind ResolveTiny (retained for legacy
// callers until the runtime leaf) and TierGraph.ResolveDecision.
func tinyDefaultTier(harness string) (AgentTier, bool) {
	tier := AgentTier{Backend: normalizedHarness(harness), Effort: "low"}
	switch tier.Backend {
	case "claude":
		tier.Model = "haiku"
	case "codex":
		tier.Model = "gpt-5.6-luna"
	case "agy":
		tier.Model = "gemini-4-hydrogen"
	default:
		return AgentTier{}, false
	}
	return tier, true
}

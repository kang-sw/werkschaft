package wsconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/wsstate"
)

var ErrConfigStale = errors.New("stored settings changed since preview")

func storedScopePath(opts Options, scope Scope) (string, error) {
	switch scope {
	case ScopeGlobal:
		return GlobalPath(opts)
	case ScopeProject:
		return projectConfigFile(opts)
	default:
		return "", fmt.Errorf("settings transfer requires global or project scope")
	}
}

func configBytesRevision(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ReadStoredConfig reads exactly one stored layer, without defaults, legacy
// reconciliation, or tier normalization. The revision covers unknown members too.
func ReadStoredConfig(opts Options, scope Scope) (Config, string, error) {
	path, err := storedScopePath(opts, scope)
	if errors.Is(err, ErrNoProjectAnchor) {
		return Config{}, configBytesRevision(nil), nil
	}
	if err != nil {
		return Config{}, "", err
	}
	raw, err := wsstate.ReadFileOnce(path)
	if os.IsNotExist(err) {
		raw, err = nil, nil
	}
	if err != nil {
		return Config{}, "", err
	}
	var cfg Config
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Config{}, "", err
		}
	}
	return cfg, configBytesRevision(raw), nil
}

// UpdateStoredConfigIf publishes one batch through the existing Type 5 writer.
// Project always holds Global before Project, so graph checks in mutate share
// the same serialization boundary as SetStructuredIf.
func UpdateStoredConfigIf(opts Options, scope Scope, revision string, mutate func(*Config) error) (string, error) {
	return updateStoredConfigIf(opts, scope, revision, mutate, nil)
}

func updateStoredConfigIf(opts Options, scope Scope, revision string, mutate func(*Config) error, beforeReplace func() error) (string, error) {
	path, err := storedScopePath(opts, scope)
	if err != nil {
		return "", err
	}
	if scope == ScopeProject {
		globalPath, err := GlobalPath(opts)
		if err != nil {
			return "", err
		}
		unlock, err := acquireConfigLock(globalPath + ".lock")
		if err != nil {
			return "", err
		}
		defer unlock()
	}
	var nextRevision string
	err = rewriteLocked(path, path+".lock", func(raw []byte, _ bool) ([]byte, error) {
		nextRevision = configBytesRevision(raw)
		if revision == "" || revision != nextRevision {
			return nil, ErrConfigStale
		}
		var cfg Config
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &cfg); err != nil {
				return nil, err
			}
		}
		before, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		priorRouting := bytes.Clone(cfg.StructuredOverrides[ItemAgentTierRouting])
		if err := mutate(&cfg); err != nil {
			return nil, err
		}
		if scope == ScopeGlobal && !bytes.Equal(priorRouting, cfg.StructuredOverrides[ItemAgentTierRouting]) {
			if err := GuardCompanionWorkRouting(&cfg, priorRouting, nil); err != nil {
				return nil, err
			}
		}
		after, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(before, after) {
			return nil, errConfigUnchanged
		}
		cfg.SchemaVersion = schemaVersion
		payload, err := preserveConfigMembers(raw, cfg)
		if err != nil {
			return nil, err
		}
		payload = append(payload, '\n')
		nextRevision = configBytesRevision(payload)
		return payload, nil
	}, beforeReplace)
	if errors.Is(err, errConfigUnchanged) {
		err = nil
	}
	return nextRevision, err
}

// SetStoredOverride keeps compatibility mirrors in the same batch rewrite.
func SetStoredOverride(cfg *Config, key, value string) {
	if cfg.Overrides == nil {
		cfg.Overrides = map[string]string{}
	}
	cfg.Overrides[key] = value
	mirrorOverride(key, cfg.Overrides, false)
}

// ValidateStoredTier validates selectors and the existing slot/provider rules,
// while leaving the stored representation untouched.
func ValidateStoredTier(tier, harness string, value AgentTier) error {
	if normalizedTier(tier) == "" {
		return errors.New("invalid tier selector")
	}
	key, err := aliasTargetKey(harness)
	if err != nil || key != harness {
		return errors.New("invalid harness selector")
	}
	if _, err := resolveSlotBackend(key, value.Backend, value.Model); err != nil {
		return err
	}
	providerHarness := key
	// Legacy tiers and default aliases name their backend in the raw leaf;
	// they are not a harness-local bucket.
	if key == "default" || key == "pi" {
		providerHarness = value.Backend
	}
	return ValidateTierProvider(providerHarness, value.Provider)
}

// CheckStoredOverrides runs registered cross-key checks after the batch has
// installed all values and compatibility mirrors.
func CheckStoredOverrides(cfg Config, keys []string) error {
	for _, key := range keys {
		if err := checkSet(key, cfg.Overrides); err != nil {
			return err
		}
	}
	return nil
}

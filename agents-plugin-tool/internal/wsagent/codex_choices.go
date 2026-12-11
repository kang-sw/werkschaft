package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Only explicit model reloads bypass the persistent model vocabulary.
type bypassCodexDiskCacheKey struct{}

func withBypassCodexDiskCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, bypassCodexDiskCacheKey{}, true)
}

func normalizeCodexHomeKey(home string) string {
	home = strings.TrimSpace(home)
	if home == "" {
		home = wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{Harness: BackendCodex})
	}
	if home == "" {
		return ""
	}
	return filepath.Clean(home)
}

func (b CodexBackend) resolvedCodexHome() string {
	if b.ResolveCodexHome != nil {
		if home := strings.TrimSpace(b.ResolveCodexHome()); home != "" {
			return filepath.Clean(home)
		}
	}
	return normalizeCodexHomeKey("")
}

func (b CodexBackend) sessionChoices() ([]ModelChoice, []string) {
	return b.sessionChoicesForHome(b.resolvedCodexHome())
}

func (CodexBackend) sessionChoicesForHome(home string) ([]ModelChoice, []string) {
	key := normalizeCodexHomeKey(home)
	codexChoices.Lock()
	defer codexChoices.Unlock()
	entry, ok := codexChoices.byHome[key]
	if !ok || time.Since(entry.at) >= choicesTTL {
		return nil, nil
	}
	return slices.Clone(entry.models), slices.Clone(entry.efforts)
}

// clearCodexSessionChoices resets cached session and pre-chat probe choices
// (including negative probe results so a sign-in or rescan can re-probe at once).
// An empty home clears all entries; a non-empty home clears only the
// normalized CODEX_HOME.
func clearCodexSessionChoices(home string) {
	trimmed := strings.TrimSpace(home)
	var key string
	if trimmed != "" {
		key = normalizeCodexHomeKey(trimmed)
	}
	codexChoices.Lock()
	if trimmed == "" {
		clear(codexChoices.byHome)
	} else {
		delete(codexChoices.byHome, key)
	}
	codexChoices.Unlock()
	clearCodexProbeCache(key, trimmed == "")
}

func (b CodexBackend) hostedChoices() ([]ModelChoice, []string, error) {
	return b.hostedChoicesContext(context.Background())
}

func (b CodexBackend) hostedChoicesContext(ctx context.Context) ([]ModelChoice, []string, error) {
	return b.hostedChoicesForHomeContext(ctx, b.resolvedCodexHome())
}

func (b CodexBackend) hostedChoicesForHome(home string) ([]ModelChoice, []string, error) {
	return b.hostedChoicesForHomeContext(context.Background(), home)
}

func (b CodexBackend) hostedChoicesForHomeContext(ctx context.Context, home string) ([]ModelChoice, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	home = normalizeCodexHomeKey(home)
	if models, efforts := b.sessionChoicesForHome(home); len(models) > 0 {
		return models, efforts, nil
	}
	if home == "" {
		return nil, nil, nil
	}
	if bypass, _ := ctx.Value(bypassCodexDiskCacheKey{}).(bool); bypass {
		if models, efforts, probed, err := b.probeCodexChoicesContext(ctx, home); probed && err == nil && len(models) > 0 {
			return models, efforts, nil
		}
		// Offline, unavailable and empty probes retain the working disk list.
	}
	// Support owns the TTL: one read per listing window, no stat/probe on
	// render. Never log raw bytes, paths, parse errors or account metadata.
	raw, err := os.ReadFile(filepath.Join(home, "models_cache.json"))
	missingCache := errors.Is(err, fs.ErrNotExist)
	var models []ModelChoice
	var efforts []string
	if err == nil {
		models, efforts = parseCodexCache(raw)
	}
	if reported, levels := b.sessionChoicesForHome(home); len(reported) > 0 {
		return reported, levels, nil
	}
	if len(models) > 0 {
		return models, efforts, nil
	}
	if probedModels, probedEfforts, probed, probeErr := b.probeCodexChoicesContext(ctx, home); probed {
		if reported, levels := b.sessionChoicesForHome(home); len(reported) > 0 {
			return reported, levels, nil
		}
		if probeErr != nil {
			return nil, probedEfforts, probeErr
		}
		return probedModels, probedEfforts, nil
	}
	if missingCache {
		// A Codex never run on this machine/slot has no cache: an empty list,
		// not a failure.
		return nil, nil, nil
	}
	// An existing file that is unreadable, empty, or names no model is a
	// failure, so it takes the short failure TTL and shows, not a cached
	// empty success.
	return nil, nil, errors.New("codex models_cache.json is unreadable, empty, or names no model")
}

func parseCodexCache(raw []byte) ([]ModelChoice, []string) {
	// Decode only the model vocabulary, not identity, etag or account data.
	var cache struct {
		Models []struct {
			Slug string `json:"slug"`
			// Visibility is Codex's picker visibility: "hide" and "none"
			// keep a model out of its own list.
			Visibility string `json:"visibility"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &cache) != nil {
		return nil, nil
	}
	var models []ModelChoice
	var efforts []string
	for _, model := range cache.Models {
		if !modelPattern.MatchString(model.Slug) || model.Visibility == "hide" || model.Visibility == "none" {
			continue
		}
		if !slices.ContainsFunc(models, func(m ModelChoice) bool { return m.ID == model.Slug }) {
			models = append(models, ModelChoice{ID: model.Slug})
		}
		for _, level := range model.Levels {
			if level.Effort != "" && !slices.Contains(efforts, level.Effort) {
				efforts = append(efforts, level.Effort)
			}
		}
	}
	sortCodexEfforts(efforts)
	return models, efforts
}

func sortCodexEfforts(efforts []string) {
	if len(efforts) < 2 {
		return
	}
	order := []string{"none", "off", "minimal", "low", "medium", "high", "xhigh", "max"}
	slices.SortStableFunc(efforts, func(a, b string) int {
		rank := func(value string) int {
			if i := slices.Index(order, value); i >= 0 {
				return i
			}
			return len(order)
		}
		return rank(a) - rank(b)
	})
}

package wsagent

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This is the entire private host contract for an injected model. Provider
// configuration, credentials and SDK compatibility flags never come from a list.
type piModelMetadata struct {
	Provider      string       `json:"provider"`
	ID            string       `json:"id"`
	Source        string       `json:"source"`
	ContextWindow int64        `json:"contextWindow"`
	MaxTokens     int64        `json:"maxTokens,omitempty"`
	Reasoning     *bool        `json:"reasoning,omitempty"`
	Input         []string     `json:"input,omitempty"`
	Cost          *piModelCost `json:"cost,omitempty"`
	// ThinkingLevelMap mirrors Pi's per-level provider effort names. A nil
	// value disables that level; nil map means the SDK default (xhigh/max
	// unsupported).
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap,omitempty"`
}

// All four rates are USD per million tokens. A nil Cost means unknown.
type piModelCost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

const (
	piMaxTokens         = 100_000_000
	piProvisionalWindow = 128_000
	piProvisionalOutput = 8_192
)

var piThinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func validPiThinkingLevel(level string) bool {
	return slices.Contains(piThinkingLevels, level)
}

func validPiThinkingLevelMap(m map[string]*string) bool {
	if m == nil {
		return false
	}
	for level, mapped := range m {
		if !validPiThinkingLevel(level) {
			return false
		}
		if mapped != nil && !validPiThinkingLevel(*mapped) {
			return false
		}
	}
	return true
}

func clonePiThinkingLevelMap(m map[string]*string) map[string]*string {
	if m == nil {
		return nil
	}
	cloned := make(map[string]*string, len(m))
	for level, mapped := range m {
		if mapped == nil {
			cloned[level] = nil
			continue
		}
		value := *mapped
		cloned[level] = &value
	}
	return cloned
}

// defaultOpenRouterThinkingLevelMap is the synthesized map for a newly
// discovered OpenRouter reasoning family with no bundled Pi base model:
// the standard OpenRouter reasoning.effort range up to xhigh. The host may
// override it on the registered model with a bundled base model's map.
func defaultOpenRouterThinkingLevelMap() map[string]*string {
	m := make(map[string]*string, 5)
	for _, level := range []string{"minimal", "low", "medium", "high", "xhigh"} {
		value := level
		m[level] = &value
	}
	return m
}

func validOpenRouterID(id string) bool {
	if len(id) > 512 || !utf8.ValidString(id) || strings.Count(id, "/") != 1 ||
		strings.HasPrefix(id, "/") || strings.HasSuffix(id, "/") {
		return false
	}
	for _, r := range id {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\ufeff' {
			return false
		}
	}
	return true
}

// Accept a qualified picker ID or an explicitly routed slug. A bare vendor
// name alone gives no reason to contact OpenRouter for another provider.
func openRouterModelID(provider, model string) string {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if provider != "" && provider != "openrouter" {
		return ""
	}
	if provider == "" || strings.Count(model, "/") == 2 {
		var ok bool
		model, ok = strings.CutPrefix(model, "openrouter/")
		if !ok {
			return ""
		}
	}
	if !validOpenRouterID(model) {
		return ""
	}
	return model
}

func validPiModelMetadata(m *piModelMetadata) bool {
	if m == nil || m.Provider != "openrouter" || !validOpenRouterID(m.ID) ||
		m.ContextWindow <= 0 || m.ContextWindow > piMaxTokens || m.MaxTokens < 0 || m.MaxTokens > piMaxTokens {
		return false
	}
	if m.ThinkingLevelMap != nil && !validPiThinkingLevelMap(m.ThinkingLevelMap) {
		return false
	}
	if m.Input != nil && !slices.Equal(m.Input, []string{"text"}) && !slices.Equal(m.Input, []string{"text", "image"}) {
		return false
	}
	switch m.Source {
	case "catalog", "stale":
	case "provisional":
		if m.ContextWindow != piProvisionalWindow || m.MaxTokens != piProvisionalOutput ||
			m.Reasoning != nil || m.Cost != nil || m.ThinkingLevelMap != nil || len(m.Input) > 1 {
			return false
		}
	default:
		return false
	}
	if c := m.Cost; c != nil {
		for _, rate := range [...]float64{c.Input, c.Output, c.CacheRead, c.CacheWrite} {
			if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
				return false
			}
		}
	}
	raw, err := json.Marshal(m)
	return err == nil && len(raw) <= 4096
}

// Discovery and model resolution share one public snapshot. A command
// stand-in stays offline unless its caller supplies an isolated catalog.
func (b PiRPCBackend) openRouterCatalog() *openRouterCatalog {
	if b.catalog != nil || b.Command != "" {
		return b.catalog
	}
	return &sharedOpenRouterCatalog
}

// Both selection and compaction use the original SDK inventory first. On a
// cold inventory the host itself still recognizes and preserves originals.
func (b PiRPCBackend) resolveOpenRouterModel(ctx context.Context, home, id string) (*piModelMetadata, int64) {
	if home == "" {
		home = b.resolvedPiHome()
	}
	if choice, ok := bundledPiRPCModel(home, "openrouter/"+id); ok {
		if choice.contextWindow > 0 && choice.contextWindow <= piMaxTokens {
			return nil, choice.contextWindow
		}
		return nil, 0
	}

	if catalog := b.openRouterCatalog(); catalog != nil {
		snapshot, err := catalog.load(ctx)
		if m, ok := snapshot.metadata[id]; ok {
			if err != nil {
				m.Source = "stale"
			}
			// Callers own the returned DTO, including its optional fields.
			m.Input = slices.Clone(m.Input)
			if m.Cost != nil {
				cost := *m.Cost
				m.Cost = &cost
			}
			if m.Reasoning != nil {
				reasoning := *m.Reasoning
				m.Reasoning = &reasoning
			}
			m.ThinkingLevelMap = clonePiThinkingLevelMap(m.ThinkingLevelMap)
			return &m, m.ContextWindow
		}
	}
	return &piModelMetadata{
		Provider: "openrouter", ID: id, Source: "provisional",
		ContextWindow: piProvisionalWindow, MaxTokens: piProvisionalOutput,
	}, 0
}

func (b PiRPCBackend) modelMetadata(ctx context.Context, home, provider, model string) *piModelMetadata {
	id := openRouterModelID(provider, model)
	if id == "" {
		return nil
	}
	m, _ := b.resolveOpenRouterModel(ctx, home, id)
	return m
}

var _ routerImageInput = PiRPCBackend{}

// ReadsImageInput answers only from the catalog snapshot already published
// for an OpenRouter model (never a load or fetch): declared image input
// reads images, declared text-only input does not. Any other model,
// including an unpublished ID or a provider with no modality metadata, is
// unknown.
func (b PiRPCBackend) ReadsImageInput(provider, model string) (reads, known bool) {
	id := openRouterModelID(provider, model)
	catalog := b.openRouterCatalog()
	if id == "" || catalog == nil {
		return false, false
	}
	catalog.mu.Lock()
	m, ok := catalog.snapshot.metadata[id]
	catalog.mu.Unlock()
	if !ok || m.Input == nil {
		return false, false
	}
	return slices.Contains(m.Input, "image"), true
}

func (b PiRPCBackend) summaryContextWindow(ctx context.Context, provider, model string) int64 {
	id := openRouterModelID(provider, model)
	if id == "" || ctx.Err() != nil {
		return 0
	}
	_, window := b.resolveOpenRouterModel(ctx, "", id)
	return window
}

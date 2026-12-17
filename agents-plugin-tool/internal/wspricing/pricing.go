// Package wspricing estimates API-equivalent USD without file or network I/O.
package wspricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Source labels identify which immutable catalog supplied a rate dimension.
const (
	SourceBuiltin    = "builtin"
	SourceModelsDev  = "models.dev"
	SourceOpenRouter = "openrouter"

	// OpenRouterModelsURL is the unfiltered public model catalog endpoint.
	OpenRouterModelsURL = "https://openrouter.ai/api/v1/models"

	maxRateUSDPerMillion = 1000000
	maxModelsDevModels   = 16384
)

// Tokens uses normalized non-cached Input; cache tokens must not be subtracted again.
type Tokens struct{ Input, Output, CacheRead, CacheWrite int64 }

// Rate distinguishes an explicit free rate from a missing rate.
type Rate struct {
	USDPerMillion float64
	Known         bool
}
type Rates struct{ Input, Output, CacheRead, CacheWrite Rate }

// Metadata remains comparable: all fields are strings. Source/AsOf/URL describe
// the base catalog; the additive OpenRouter fields preserve the overlay
// provenance even when the two catalogs contribute different dimensions.
type Metadata struct {
	Source           string `json:"source"`
	AsOf             string `json:"asOf"`
	URL              string `json:"url"`
	OpenRouterSource string `json:"openRouterSource,omitempty"`
	OpenRouterAsOf   string `json:"openRouterAsOf,omitempty"`
	OpenRouterURL    string `json:"openRouterURL,omitempty"`
}

// Catalog is immutable after construction, safe to share across projections.
type Catalog struct {
	meta     Metadata
	models   map[string]Rates
	orModels map[string]Rates
}

func (c Catalog) Metadata() Metadata { return c.meta }

type Estimate struct {
	PricedUSD                    float64
	PricedTokens, UnpricedTokens int64
	Matched                      bool

	// Per-dimension rate provenance, using Source* labels. Empty means the
	// model was unmatched or that dimension had no known rate in any catalog.
	InputSource      string `json:"inputSource,omitempty"`
	OutputSource     string `json:"outputSource,omitempty"`
	CacheReadSource  string `json:"cacheReadSource,omitempty"`
	CacheWriteSource string `json:"cacheWriteSource,omitempty"`
}

func familyProvider(id string) string {
	switch {
	case strings.HasPrefix(id, "claude-"):
		return "anthropic"
	case strings.HasPrefix(id, "gpt-"), strings.HasPrefix(id, "o1"), strings.HasPrefix(id, "o3"), strings.HasPrefix(id, "o4"):
		return "openai"
	case strings.HasPrefix(id, "gemini-"):
		return "google"
	}
	return ""
}

func isFirstPartyProvider(provider string) bool {
	return provider == "anthropic" || provider == "openai" || provider == "google"
}

func normalizeFirstPartyID(id string) string {
	if strings.HasPrefix(id, "claude-") {
		return strings.ReplaceAll(id, ".", "-")
	}
	return id
}

func normalizeProviderIdentity(id string) string {
	provider, rest, ok := strings.Cut(id, "/")
	if !ok {
		return normalizeFirstPartyID(id)
	}
	return provider + "/" + normalizeFirstPartyID(rest)
}

type dimensionSources struct {
	input, output, cacheRead, cacheWrite string
}

type resolvedRates struct {
	rates   Rates
	sources dimensionSources
	matched bool
}

func mergeRates(dst *resolvedRates, src Rates, source string) {
	dst.matched = true
	if !dst.rates.Input.Known && src.Input.Known {
		dst.rates.Input = src.Input
		dst.sources.input = source
	}
	if !dst.rates.Output.Known && src.Output.Known {
		dst.rates.Output = src.Output
		dst.sources.output = source
	}
	if !dst.rates.CacheRead.Known && src.CacheRead.Known {
		dst.rates.CacheRead = src.CacheRead
		dst.sources.cacheRead = source
	}
	if !dst.rates.CacheWrite.Known && src.CacheWrite.Known {
		dst.rates.CacheWrite = src.CacheWrite
		dst.sources.cacheWrite = source
	}
}

func (c Catalog) mergeKey(dst *resolvedRates, models map[string]Rates, key, source string) {
	if key == "" {
		return
	}
	if rates, ok := models[key]; ok {
		mergeRates(dst, rates, source)
	}
}

func (c Catalog) baseSource() string {
	if c.meta.Source != "" {
		return c.meta.Source
	}
	return SourceBuiltin
}

// lookup merges exact-identity candidates dimension by dimension. OpenRouter
// dimensions win over models.dev (or builtin) dimensions, and a missing or
// dynamic (-1) OpenRouter dimension falls back only to the exact same model
// identity. No map is cloned and no slug is guessed.
func (c Catalog) lookup(model string) resolvedRates {
	var out resolvedRates
	id := strings.ToLower(strings.TrimSpace(model))
	if id == "" {
		return out
	}
	baseSource := c.baseSource()
	if rest, ok := strings.CutPrefix(id, "openrouter/"); ok {
		if rest == "" {
			return out
		}
		c.mergeKey(&out, c.orModels, rest, SourceOpenRouter)
		normalized := normalizeProviderIdentity(rest)
		c.mergeKey(&out, c.models, "openrouter/"+rest, baseSource)
		if normalized != rest {
			c.mergeKey(&out, c.models, "openrouter/"+normalized, baseSource)
		}
		c.mergeKey(&out, c.models, normalized, baseSource)
		if normalized != rest {
			c.mergeKey(&out, c.models, rest, baseSource)
		}
		if provider, slug, ok := strings.Cut(normalized, "/"); ok && familyProvider(slug) == provider {
			c.mergeKey(&out, c.models, normalizeFirstPartyID(slug), baseSource)
		}
		return out
	}
	provider, rest, hasSlash := strings.Cut(id, "/")
	if !hasSlash {
		c.mergeKey(&out, c.models, normalizeFirstPartyID(id), baseSource)
		return out
	}
	if family := familyProvider(rest); family != "" {
		if family != provider {
			return out
		}
		c.mergeKey(&out, c.models, normalizeFirstPartyID(rest), baseSource)
		return out
	}
	if isFirstPartyProvider(provider) {
		return out
	}
	// Exact vendor/slug identity without the explicit OpenRouter prefix:
	// prefer exact OpenRouter rates, then exact provider-scoped models.dev
	// dimensions (first-party vendor entry, then models.dev's openrouter
	// provider entry). Reseller entries are keyed under their own provider and
	// never exposed by a bare slug or another vendor's prefix.
	c.mergeKey(&out, c.orModels, id, SourceOpenRouter)
	normalized := normalizeProviderIdentity(id)
	c.mergeKey(&out, c.models, normalized, baseSource)
	if normalized != id {
		c.mergeKey(&out, c.models, id, baseSource)
	}
	c.mergeKey(&out, c.models, "openrouter/"+id, baseSource)
	return out
}

// Match accepts exact first-party IDs, the harness's dotted Claude version
// spelling, explicit openrouter/vendor/slug identities, and exact
// vendor/slug identities. Effort/codename suffixes and slug-only guesses are
// never accepted.
func (c Catalog) Match(model string) (Rates, bool) {
	r := c.lookup(model)
	return r.rates, r.matched
}

func (c Catalog) Estimate(model string, t Tokens) Estimate {
	r := c.lookup(model)
	e := Estimate{
		Matched:          r.matched,
		InputSource:      r.sources.input,
		OutputSource:     r.sources.output,
		CacheReadSource:  r.sources.cacheRead,
		CacheWriteSource: r.sources.cacheWrite,
	}
	for _, d := range []struct {
		tokens int64
		rate   Rate
	}{{t.Input, r.rates.Input}, {t.Output, r.rates.Output}, {t.CacheRead, r.rates.CacheRead}, {t.CacheWrite, r.rates.CacheWrite}} {
		if d.tokens <= 0 {
			continue
		}
		if r.matched && d.rate.Known {
			e.PricedTokens += d.tokens
			e.PricedUSD += float64(d.tokens) * d.rate.USDPerMillion / 1e6
		} else {
			e.UnpricedTokens += d.tokens
		}
	}
	return e
}
func EstimateBuiltin(model string, t Tokens) Estimate { return Builtin().Estimate(model, t) }

// WithOpenRouter returns a new immutable catalog snapshot that overlays the
// OpenRouter rates on this base catalog. Existing base maps are shared, never
// cloned or mutated.
func (c Catalog) WithOpenRouter(or Catalog) Catalog {
	out := c
	layer := or.orModels
	if layer == nil && or.meta.Source == SourceOpenRouter {
		layer = or.models
	}
	if layer != nil {
		out.orModels = layer
	}
	src := or.meta.OpenRouterSource
	asOf := or.meta.OpenRouterAsOf
	url := or.meta.OpenRouterURL
	if src == "" && or.meta.Source != "" && (or.meta.Source == SourceOpenRouter || or.meta.Source != SourceModelsDev && or.meta.Source != SourceBuiltin) {
		src, asOf, url = or.meta.Source, or.meta.AsOf, or.meta.URL
	}
	if src != "" {
		out.meta.OpenRouterSource = src
		out.meta.OpenRouterAsOf = asOf
		out.meta.OpenRouterURL = url
	}
	if out.meta.Source == "" && len(out.models) == 0 && len(out.orModels) > 0 {
		out.meta.Source = src
		out.meta.AsOf = asOf
		out.meta.URL = url
	}
	return out
}

func validateAsOf(asOf string) error {
	if _, err := time.Parse(time.RFC3339, asOf); err != nil {
		if _, err = time.Parse("2006-01-02", asOf); err != nil {
			return fmt.Errorf("pricing: invalid asOf")
		}
	}
	return nil
}

func parseRateValue(raw json.RawMessage, label string) (Rate, error) {
	v := bytes.TrimSpace(raw)
	if bytes.Equal(v, []byte("null")) {
		return Rate{}, fmt.Errorf("pricing: null rate for %s", label)
	}
	var rate float64
	if err := json.Unmarshal(v, &rate); err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > maxRateUSDPerMillion {
		return Rate{}, fmt.Errorf("pricing: invalid rate for %s", label)
	}
	return Rate{USDPerMillion: rate, Known: true}, nil
}

func parseRates(cost map[string]json.RawMessage, label string) (Rates, error) {
	var r Rates
	for _, dim := range []struct {
		name string
		dst  *Rate
	}{{"input", &r.Input}, {"output", &r.Output}, {"cache_read", &r.CacheRead}, {"cache_write", &r.CacheWrite}} {
		v, present := cost[dim.name]
		if !present {
			continue
		}
		rate, err := parseRateValue(v, label+"/"+dim.name)
		if err != nil {
			return Rates{}, err
		}
		*dim.dst = rate
	}
	return r, nil
}

func ratesKnown(r Rates) bool {
	return r.Input.Known || r.Output.Known || r.CacheRead.Known || r.CacheWrite.Known
}

// ParseModelsDev validates model costs before a caller publishes an overlay.
// models.dev cost units are USD per 1M tokens, already our native unit. It
// accepts first-party models from every provider and keys non-first-party
// entries by exact provider/model identity so reseller rates cannot leak into
// bare first-party or other provider identities. Missing dimensions stay
// unknown; explicit zero is a known free dimension.
func ParseModelsDev(raw []byte, asOf string) (Catalog, error) {
	if err := validateAsOf(asOf); err != nil {
		return Catalog{}, err
	}
	var root map[string]struct {
		Models map[string]struct {
			Cost map[string]json.RawMessage `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return Catalog{}, err
	}
	total := 0
	for _, provider := range root {
		total += len(provider.Models)
	}
	if total > maxModelsDevModels {
		return Catalog{}, fmt.Errorf("pricing: too many models.dev models")
	}
	providers := make([]string, 0, len(root))
	for provider := range root {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	c := Catalog{meta: Metadata{Source: SourceModelsDev, AsOf: asOf, URL: "https://models.dev/api.json"}, models: map[string]Rates{}}
	for _, rawProvider := range providers {
		provider := strings.ToLower(strings.TrimSpace(rawProvider))
		if provider == "" {
			continue
		}
		ids := make([]string, 0, len(root[rawProvider].Models))
		for id := range root[rawProvider].Models {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, rawID := range ids {
			id := strings.ToLower(strings.TrimSpace(rawID))
			if id == "" {
				continue
			}
			firstParty := isFirstPartyProvider(provider)
			if firstParty {
				family := familyProvider(id)
				if family == "" {
					continue // Ignore first-party image, embedding and other unsupported families.
				}
				if family != provider {
					return Catalog{}, fmt.Errorf("pricing: unexpected first-party ID %q", rawID)
				}
			}
			r, err := parseRates(root[rawProvider].Models[rawID].Cost, provider+"/"+id)
			if err != nil {
				return Catalog{}, err
			}
			if !ratesKnown(r) {
				continue
			}
			if firstParty {
				canonical := normalizeFirstPartyID(id)
				c.models[canonical] = r
				c.models[provider+"/"+canonical] = r
				continue
			}
			c.models[provider+"/"+id] = r
		}
	}
	if len(c.models) == 0 {
		return Catalog{}, fmt.Errorf("pricing: no models.dev rates")
	}
	return c, nil
}

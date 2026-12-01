// Package wspricing estimates API-equivalent USD without file or network I/O.
package wspricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Tokens uses normalized non-cached Input; cache tokens must not be subtracted again.
type Tokens struct{ Input, Output, CacheRead, CacheWrite int64 }

// Rate distinguishes an explicit free rate from a missing rate.
type Rate struct {
	USDPerMillion float64
	Known         bool
}
type Rates struct{ Input, Output, CacheRead, CacheWrite Rate }
type Metadata struct {
	Source string `json:"source"`
	AsOf   string `json:"asOf"`
	URL    string `json:"url"`
}

// Catalog is immutable after construction, safe to share across projections.
type Catalog struct {
	meta   Metadata
	models map[string]Rates
}

func (c Catalog) Metadata() Metadata { return c.meta }

type Estimate struct {
	PricedUSD                    float64
	PricedTokens, UnpricedTokens int64
	Matched                      bool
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

// Match accepts only exact first-party IDs and the harness's dotted Claude
// version spelling. In particular, effort/codename suffixes are never guessed.
func (c Catalog) Match(model string) (Rates, bool) {
	id := strings.ToLower(strings.TrimSpace(model))
	if provider, rest, ok := strings.Cut(id, "/"); ok {
		if familyProvider(rest) != provider {
			return Rates{}, false
		}
		id = rest
	}
	if strings.HasPrefix(id, "claude-") {
		id = strings.ReplaceAll(id, ".", "-")
	}
	r, ok := c.models[id]
	return r, ok
}
func (c Catalog) Estimate(model string, t Tokens) Estimate {
	r, ok := c.Match(model)
	e := Estimate{Matched: ok}
	for _, d := range []struct {
		tokens int64
		rate   Rate
	}{{t.Input, r.Input}, {t.Output, r.Output}, {t.CacheRead, r.CacheRead}, {t.CacheWrite, r.CacheWrite}} {
		if d.tokens <= 0 {
			continue
		}
		if ok && d.rate.Known {
			e.PricedTokens += d.tokens
			e.PricedUSD += float64(d.tokens) * d.rate.USDPerMillion / 1e6
		} else {
			e.UnpricedTokens += d.tokens
		}
	}
	return e
}
func EstimateBuiltin(model string, t Tokens) Estimate { return Builtin().Estimate(model, t) }

// ParseModelsDev validates first-party model costs before a caller publishes an
// overlay. models.dev cost units are USD per 1M tokens, already our native unit.
// Missing dimensions stay unknown; explicit zero is a known free dimension.
func ParseModelsDev(raw []byte, asOf string) (Catalog, error) {
	if _, err := time.Parse(time.RFC3339, asOf); err != nil {
		if _, err = time.Parse("2006-01-02", asOf); err != nil {
			return Catalog{}, fmt.Errorf("pricing: invalid asOf")
		}
	}
	var root map[string]struct {
		Models map[string]struct {
			Cost map[string]json.RawMessage `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return Catalog{}, err
	}
	c := Catalog{meta: Metadata{Source: "models.dev", AsOf: asOf, URL: "https://models.dev/api.json"}, models: map[string]Rates{}}
	for _, provider := range []string{"anthropic", "openai", "google"} {
		for id, model := range root[provider].Models {
			if familyProvider(id) == "" {
				continue // Ignore first-party image, embedding and other unsupported families.
			}
			if familyProvider(id) != provider {
				return Catalog{}, fmt.Errorf("pricing: unexpected first-party ID %q", id)
			}
			var r Rates
			for _, dim := range []struct {
				name string
				dst  *Rate
			}{{"input", &r.Input}, {"output", &r.Output}, {"cache_read", &r.CacheRead}, {"cache_write", &r.CacheWrite}} {
				v, present := model.Cost[dim.name]
				if !present {
					continue
				}
				var rate float64
				if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
					return Catalog{}, fmt.Errorf("pricing: null rate")
				}
				if err := json.Unmarshal(v, &rate); err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > 1000000 {
					return Catalog{}, fmt.Errorf("pricing: invalid rate for %s/%s", id, dim.name)
				}
				*dim.dst = Rate{USDPerMillion: rate, Known: true}
			}
			if r.Input.Known || r.Output.Known || r.CacheRead.Known || r.CacheWrite.Known {
				c.models[id] = r
			}
		}
	}
	if len(c.models) == 0 {
		return Catalog{}, fmt.Errorf("pricing: no first-party rates")
	}
	return c, nil
}

package wspricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// maxOpenRouterCatalogModels bounds parsed catalog entries (matching the
// discovery parser's 8192-model cap) so a hostile payload cannot grow an
// unbounded snapshot.
const maxOpenRouterCatalogModels = 8192

// ParseOpenRouter parses the unfiltered GET /api/v1/models payload. Pricing
// values are per-token USD decimal strings and are converted to USD per
// million tokens. Missing dimensions stay unknown; explicit zero is a known
// free dimension; -1 is OpenRouter's dynamic-price sentinel and stays unknown.
// Any other negative or malformed value is invalid and fails the parse.
func ParseOpenRouter(raw []byte, asOf string) (Catalog, error) {
	if err := validateAsOf(asOf); err != nil {
		return Catalog{}, err
	}
	var top struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return Catalog{}, err
	}
	data := bytes.TrimSpace(top.Data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return Catalog{}, fmt.Errorf("pricing: invalid OpenRouter model list")
	}
	rows := json.NewDecoder(bytes.NewReader(data))
	if token, err := rows.Token(); err != nil || token != json.Delim('[') {
		return Catalog{}, fmt.Errorf("pricing: invalid OpenRouter model list")
	}
	models := map[string]Rates{}
	seen := make(map[string]bool)
	for n := 0; rows.More(); n++ {
		if n >= maxOpenRouterCatalogModels {
			return Catalog{}, fmt.Errorf("pricing: too many OpenRouter models")
		}
		var row struct {
			ID      string          `json:"id"`
			Pricing json.RawMessage `json:"pricing"`
		}
		if err := rows.Decode(&row); err != nil {
			return Catalog{}, fmt.Errorf("pricing: invalid OpenRouter model: %w", err)
		}
		id := strings.ToLower(strings.TrimSpace(row.ID))
		vendor, slug, hasSlash := strings.Cut(id, "/")
		if id == "" || !hasSlash || vendor == "" || slug == "" {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		rates, err := parseOpenRouterPricing(row.Pricing, id)
		if err != nil {
			return Catalog{}, err
		}
		if ratesKnown(rates) {
			models[id] = rates
		}
	}
	if _, err := rows.Token(); err != nil {
		return Catalog{}, fmt.Errorf("pricing: invalid OpenRouter model list: %w", err)
	}
	if len(models) == 0 {
		return Catalog{}, fmt.Errorf("pricing: no OpenRouter rates")
	}
	meta := Metadata{
		Source:           SourceOpenRouter,
		AsOf:             asOf,
		URL:              OpenRouterModelsURL,
		OpenRouterSource: SourceOpenRouter,
		OpenRouterAsOf:   asOf,
		OpenRouterURL:    OpenRouterModelsURL,
	}
	return Catalog{meta: meta, orModels: models}, nil
}

func parseOpenRouterPricing(raw json.RawMessage, id string) (Rates, error) {
	var r Rates
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return r, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return r, fmt.Errorf("pricing: invalid OpenRouter pricing for %s", id)
	}
	if trimmed[0] != '{' {
		return r, fmt.Errorf("pricing: invalid OpenRouter pricing for %s", id)
	}
	var pricing struct {
		Prompt     json.RawMessage `json:"prompt"`
		Completion json.RawMessage `json:"completion"`
		CacheRead  json.RawMessage `json:"input_cache_read"`
		CacheWrite json.RawMessage `json:"input_cache_write"`
	}
	if err := json.Unmarshal(trimmed, &pricing); err != nil {
		return r, fmt.Errorf("pricing: invalid OpenRouter pricing for %s", id)
	}
	for _, dim := range []struct {
		name string
		raw  json.RawMessage
		dst  *Rate
	}{
		{"prompt", pricing.Prompt, &r.Input},
		{"completion", pricing.Completion, &r.Output},
		{"input_cache_read", pricing.CacheRead, &r.CacheRead},
		{"input_cache_write", pricing.CacheWrite, &r.CacheWrite},
	} {
		rate, err := parseOpenRouterRate(dim.raw, id+"/"+dim.name)
		if err != nil {
			return Rates{}, err
		}
		*dim.dst = rate
	}
	return r, nil
}

func parseOpenRouterRate(raw json.RawMessage, label string) (Rate, error) {
	if len(raw) == 0 {
		return Rate{}, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err != nil {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	if value == -1 {
		return Rate{}, nil // dynamic pricing: dimension unknown, not free
	}
	if value < 0 {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	perMillion := value * 1e6
	if math.IsInf(perMillion, 0) || perMillion > maxRateUSDPerMillion {
		return Rate{}, fmt.Errorf("pricing: invalid OpenRouter rate for %s", label)
	}
	return Rate{USDPerMillion: perMillion, Known: true}, nil
}

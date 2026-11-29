package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	voiceOpenRouterModelsAction = "openrouter/models"

	// voiceOpenRouterDefaultModel is OpenRouter's STT default when neither
	// dashboard.voice_openrouter_model nor a matching legacy voice_model is set.
	voiceOpenRouterDefaultModel = "openai/gpt-4o-transcribe"

	// The catalog is memory-only: one short upstream GET per TTL, no disk I/O.
	voiceORModelsTTL         = 10 * time.Minute
	voiceORModelsFallbackTTL = 30 * time.Second
	voiceORModelsTimeout     = 6 * time.Second
	voiceORModelsMaxEntries  = 400
)

// voiceOpenRouterDiarizeSlugs are known diarization-capable STT slugs merged
// with whatever the live catalog's own metadata reports.
var voiceOpenRouterDiarizeSlugs = map[string]bool{
	"elevenlabs/scribe-v2":             true,
	"deepgram/nova-3":                  true,
	"openai/gpt-4o-transcribe-diarize": true,
}

// voiceOpenRouterPresets is the curated OpenRouter STT list, default first.
func voiceOpenRouterPresets() []VoiceModelCapability {
	ids := []string{
		voiceOpenRouterDefaultModel,
		"elevenlabs/scribe-v2",
		"deepgram/nova-3",
		"openai/gpt-4o-transcribe-diarize",
		"openai/whisper-large-v3-turbo",
		"openai/whisper-large-v3",
		"openai/whisper-1",
	}
	out := make([]VoiceModelCapability, 0, len(ids))
	for _, id := range ids {
		out = append(out, VoiceModelCapability{
			ID:            id,
			LanguageField: "language",
			Diarize:       voiceOpenRouterDiarizeSlugs[id],
		})
	}
	return out
}

// VoiceOpenRouterModel is one selectable OpenRouter transcription model.
type VoiceOpenRouterModel struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Pricing     string `json:"pricing,omitempty"`
	Diarize     bool   `json:"diarize"`
	Recommended bool   `json:"recommended,omitempty"`
}

type voiceOpenRouterModelsResponse struct {
	Source       string                 `json:"source"` // "live" or "fallback"
	DefaultModel string                 `json:"default_model"`
	Models       []VoiceOpenRouterModel `json:"models"`
}

// voiceORModelCache holds the parsed catalog for one base URL.
type voiceORModelCache struct {
	mu      sync.Mutex
	base    string
	expires time.Time
	resp    voiceOpenRouterModelsResponse
	now     func() time.Time // test hook; nil uses time.Now
}

func (c *voiceORModelCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func voiceOpenRouterFallbackModels() []VoiceOpenRouterModel {
	presets := voiceOpenRouterPresets()
	out := make([]VoiceOpenRouterModel, 0, len(presets))
	for _, p := range presets {
		out = append(out, VoiceOpenRouterModel{ID: p.ID, Diarize: p.Diarize, Recommended: true})
	}
	return out
}

func (d *Daemon) voiceOpenRouterBaseURL() string {
	p, _ := wscred.Lookup(wscred.ProviderOpenRouter)
	base := p.BaseURL
	if override, ok := d.voiceBaseURLs[wscred.ProviderOpenRouter]; ok && override != "" {
		base = override
	}
	return strings.TrimRight(base, "/")
}

// voiceOpenRouterCatalog returns the cached catalog, refreshing it when the
// entry expired or the base URL changed. A failed fetch yields the curated
// fallback, cached briefly so a dead upstream is not hammered.
func (d *Daemon) voiceOpenRouterCatalog(ctx context.Context) voiceOpenRouterModelsResponse {
	c := &d.voiceORModels
	base := d.voiceOpenRouterBaseURL()
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if c.base == base && now.Before(c.expires) {
		return c.resp
	}
	resp := voiceOpenRouterModelsResponse{
		Source:       "fallback",
		DefaultModel: voiceOpenRouterDefaultModel,
		Models:       voiceOpenRouterFallbackModels(),
	}
	ttl := voiceORModelsFallbackTTL
	client := d.voiceHTTPClient
	if client == nil {
		client = &http.Client{}
	}
	live, err := fetchVoiceOpenRouterModels(ctx, client, base)
	if err == nil && len(live) > 0 {
		resp.Source = "live"
		resp.Models = mergeVoiceOpenRouterModels(live)
		ttl = voiceORModelsTTL
	} else if ctx.Err() != nil {
		// The caller went away, which says nothing about upstream health:
		// answer with the fallback but leave the shared cache untouched.
		return resp
	}
	c.base, c.resp, c.expires = base, resp, now.Add(ttl)
	return resp
}

func (d *Daemon) handleVoiceOpenRouterModels(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.voiceOpenRouterCatalog(r.Context()))
}

var errVoiceORModelsStatus = errors.New("openrouter models: unexpected status")

func fetchVoiceOpenRouterModels(ctx context.Context, client *http.Client, base string) ([]VoiceOpenRouterModel, error) {
	ctx, cancel := context.WithTimeout(ctx, voiceORModelsTimeout)
	defer cancel()
	endpoint := base + "/models?" + url.Values{"output_modalities": {"transcription"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: %d", errVoiceORModelsStatus, resp.StatusCode)
	}
	raw, err := readBounded(resp.Body, maxVoiceResponse)
	if err != nil {
		return nil, err
	}
	return parseVoiceOpenRouterModels(raw)
}

// parseVoiceOpenRouterModels extracts id, name, a pricing summary and the
// diarize badge from an OpenRouter /models payload. It does not cap the list:
// mergeVoiceOpenRouterModels does, after the curated presets are placed.
func parseVoiceOpenRouterModels(raw []byte) ([]VoiceOpenRouterModel, error) {
	var payload struct {
		Data []struct {
			ID                  string         `json:"id"`
			Name                string         `json:"name"`
			Description         string         `json:"description"`
			Pricing             map[string]any `json:"pricing"`
			SupportedParameters []string       `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	out := make([]VoiceOpenRouterModel, 0, len(payload.Data))
	seen := map[string]bool{}
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] || !voiceOpenRouterIDPattern(id) {
			continue
		}
		seen[id] = true
		// The live catalog leaves supported_parameters empty and states
		// diarization support only in the description text.
		diarize := voiceOpenRouterDiarizeSlugs[id] || strings.Contains(strings.ToLower(id+" "+m.Description), "diariz")
		for _, p := range m.SupportedParameters {
			if strings.Contains(strings.ToLower(p), "diariz") {
				diarize = true
			}
		}
		out = append(out, VoiceOpenRouterModel{
			ID:      id,
			Name:    strings.TrimSpace(m.Name),
			Pricing: summarizeVoiceOpenRouterPricing(m.Pricing),
			Diarize: diarize,
		})
	}
	return out, nil
}

// voiceOpenRouterIDPattern mirrors dashboard.voice_openrouter_model's pattern
// so every listed ID can be saved as-is.
func voiceOpenRouterIDPattern(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if i == 0 && !alnum {
			return false
		}
		if !alnum && !strings.ContainsRune("._:/-", rune(c)) {
			return false
		}
	}
	return true
}

// formatVoiceUSD renders a USD amount compactly: up to two decimals from $1
// up, three significant digits below, trailing zeros always trimmed.
func formatVoiceUSD(v float64) string {
	s := fmt.Sprintf("%.3g", v)
	if v >= 1 {
		s = fmt.Sprintf("%.2f", v)
	}
	if strings.ContainsAny(s, "e") {
		s = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", v), "0"), ".")
	} else if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return "$" + s
}

// voicePriceFloat parses a pricing value (string or number). Anything that is
// not a positive finite number (invalid, zero, negative, NaN, Inf) is 0.
func voicePriceFloat(v any) float64 {
	var f float64
	switch x := v.(type) {
	case string:
		p, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0
		}
		f = p
	case float64:
		f = x
	}
	if f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// summarizeVoiceOpenRouterPricing renders up to three positive price entries
// in a stable order.
//
// Observed live (/models?output_modalities=transcription): STT-only models
// carry just prompt+completion, completion "0": whisper-1 prompt 0.0001,
// elevenlabs/scribe-v2 0.0000611111111111, deepgram/nova-3 0.0000716666666667.
// Those match the vendors' per-audio-second rates (0.0001/s = $0.36/hr), so a
// map whose only positive key is "prompt" is shown per hour. Token-priced
// models (openai/gpt-4o-transcribe prompt 0.0000025, completion 0.00001) are
// USD per token and shown per 1M tokens. Real entries also carry zero keys
// (request, image, ...), which are ignored. "audio" was not seen on any
// transcription model; if present it is assumed per token like the others.
func summarizeVoiceOpenRouterPricing(pricing map[string]any) string {
	positive := map[string]float64{}
	keys := make([]string, 0, len(pricing))
	for k, raw := range pricing {
		if v := voicePriceFloat(raw); v > 0 {
			positive[k] = v
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	if p, ok := positive["prompt"]; ok && len(keys) == 1 {
		return formatVoiceUSD(p*3600) + "/hr"
	}
	rank := func(k string) int {
		switch k {
		case "prompt":
			return 0
		case "completion":
			return 1
		}
		return 2
	}
	sort.Slice(keys, func(i, j int) bool {
		if ri, rj := rank(keys[i]), rank(keys[j]); ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, 3)
	perMillion, perRequest := 0, 0
	for _, k := range keys {
		v := positive[k]
		switch k {
		case "prompt":
			parts = append(parts, "in "+formatVoiceUSD(v*1e6))
			perMillion++
		case "completion":
			parts = append(parts, "out "+formatVoiceUSD(v*1e6))
			perMillion++
		case "request":
			parts = append(parts, formatVoiceUSD(v)+"/req")
			perRequest++
		default:
			parts = append(parts, k+" "+formatVoiceUSD(v*1e6))
			perMillion++
		}
		if len(parts) == 3 {
			break
		}
	}
	if perMillion > 0 && perRequest > 0 {
		// Mixed units: each part names its own, so "/1M" never reads as
		// covering the per-request price.
		for i, p := range parts {
			if !strings.HasSuffix(p, "/req") {
				parts[i] = p + "/1M"
			}
		}
		return strings.Join(parts, " · ")
	}
	out := strings.Join(parts, " · ")
	if perMillion > 0 {
		out += " /1M"
	}
	return out
}

// mergeVoiceOpenRouterModels puts curated presets first (enriched with live
// name and pricing when present), then the remaining live models by ID.
func mergeVoiceOpenRouterModels(live []VoiceOpenRouterModel) []VoiceOpenRouterModel {
	byID := make(map[string]VoiceOpenRouterModel, len(live))
	for _, m := range live {
		byID[m.ID] = m
	}
	out := make([]VoiceOpenRouterModel, 0, len(live)+len(voiceOpenRouterPresets()))
	used := map[string]bool{}
	for _, p := range voiceOpenRouterPresets() {
		m, ok := byID[p.ID]
		if !ok {
			// A preset the live catalog no longer lists is dropped so the
			// selector never offers a slug OpenRouter does not serve; the
			// saved/default model stays selectable through the custom field.
			continue
		}
		m.Recommended = true
		m.Diarize = m.Diarize || p.Diarize
		out = append(out, m)
		used[p.ID] = true
	}
	rest := make([]VoiceOpenRouterModel, 0, len(live))
	for _, m := range live {
		if !used[m.ID] {
			rest = append(rest, m)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].ID < rest[j].ID })
	// Cap only the non-preset tail so a huge upstream list never evicts a preset.
	if room := voiceORModelsMaxEntries - len(out); room < len(rest) {
		rest = rest[:max(room, 0)]
	}
	return append(out, rest...)
}

package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// The public endpoint is identical for every account. Only its immutable
// snapshot is shared. Custom transports and URLs use an isolated catalog.
var sharedOpenRouterCatalog openRouterCatalog

const maxOpenRouterModels = 8192

type openRouterSnapshot struct {
	choices  []ModelChoice
	metadata map[string]piModelMetadata
	// piChoices holds only entries that explicitly declare tool support.
	// Werk keeps the permissive choices list above.
	piChoices []ModelChoice
}

type openRouterFlight struct {
	done       chan struct{}
	generation uint64
}

type openRouterCatalog struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu         sync.Mutex
	snapshot   openRouterSnapshot
	refreshAt  time.Time
	err        error
	generation uint64
	pending    *openRouterFlight
}

// invalidate expires the cached snapshot and supersedes an in-flight fetch so
// its late result cannot overwrite newer state. Manual refresh calls it once
// per distinct catalog before fanning out, so concurrent harness loads share
// one fresh fetch instead of bypassing each other's published snapshot.
func (c *openRouterCatalog) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.pending = nil
	c.refreshAt = time.Time{}
}

func (c *openRouterCatalog) load(ctx context.Context) (openRouterSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := c.now
	if now == nil {
		now = time.Now
	}
	for {
		c.mu.Lock()
		if ctx.Err() != nil {
			snap := c.snapshot
			c.mu.Unlock()
			return snap, ctx.Err()
		}
		if pending := c.pending; pending != nil {
			c.mu.Unlock()
			select {
			case <-pending.done:
			case <-ctx.Done():
			}
			continue
		}
		if now().Before(c.refreshAt) {
			snap, err := c.snapshot, c.err
			c.mu.Unlock()
			return snap, err
		}
		flight := &openRouterFlight{done: make(chan struct{}), generation: c.generation}
		c.pending = flight
		previous := c.snapshot
		c.mu.Unlock()

		next, err := c.fetch(ctx)
		callerCanceled := err != nil && ctx.Err() != nil
		if err == nil {
			// A partial refresh can omit a formerly known ID. Keep its last
			// trusted limits for typed use only, within the same hard cap.
			for id, m := range previous.metadata {
				if len(next.metadata) >= maxOpenRouterModels {
					break
				}
				if _, ok := next.metadata[id]; !ok {
					m.Source = "stale"
					next.metadata[id] = m
				}
			}
		}
		c.mu.Lock()
		published := c.generation == flight.generation && c.pending == flight
		if published {
			if callerCanceled {
				// The caller's own cancellation is not an upstream failure.
				// Release the flight without a failure TTL so live waiters
				// can elect a fresh owner, and keep the last good snapshot.
				c.pending = nil
			} else {
				c.err = err
				if err == nil {
					c.snapshot = next
					c.refreshAt = now().Add(choicesTTL)
				} else {
					c.refreshAt = now().Add(choicesFailTTL)
				}
				c.pending = nil
			}
		}
		close(flight.done)
		if callerCanceled {
			snap := c.snapshot
			c.mu.Unlock()
			return snap, err
		}
		if published {
			snap, snapErr := c.snapshot, c.err
			c.mu.Unlock()
			return snap, snapErr
		}
		if c.pending != nil {
			c.mu.Unlock()
			continue
		}
		snap, snapErr := c.snapshot, c.err
		c.mu.Unlock()
		return snap, snapErr
	}
}

func (c *openRouterCatalog) fetch(ctx context.Context) (openRouterSnapshot, error) {
	url := c.url
	if url == "" {
		provider, ok := wscred.Lookup(wscred.ProviderOpenRouter)
		if !ok {
			return openRouterSnapshot{}, errors.New("the provider registry has no openrouter entry")
		}
		url = strings.TrimRight(provider.BaseURL, "/") + "/models"
	}
	ctx, cancel := context.WithTimeout(ctx, werkModelsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return openRouterSnapshot{}, err
	}
	req.Header.Set("Accept", "application/json")
	client := c.client
	if client == nil {
		client = http.DefaultClient
	}
	public := *client
	public.Jar = nil
	public.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := public.Do(req)
	if err != nil {
		return openRouterSnapshot{}, fmt.Errorf("list OpenRouter models: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return openRouterSnapshot{}, fmt.Errorf("list OpenRouter models: the endpoint answered %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModelList+1))
	if err != nil {
		return openRouterSnapshot{}, fmt.Errorf("list OpenRouter models: %w", err)
	}
	if len(raw) > maxModelList {
		return openRouterSnapshot{}, errors.New("the OpenRouter model list is too large")
	}
	return parseOpenRouterCatalog(raw)
}

type openRouterModel struct {
	ID                  string   `json:"id"`
	ContextWindow       int64    `json:"context_length"`
	SupportedParameters []string `json:"supported_parameters"`
	TopProvider         struct {
		MaxTokens int64 `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Architecture struct {
		Input []string `json:"input_modalities"`
	} `json:"architecture"`
	Pricing json.RawMessage `json:"pricing"`
}

func parseOpenRouterCatalog(raw []byte) (openRouterSnapshot, error) {
	var list struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return openRouterSnapshot{}, fmt.Errorf("the OpenRouter model list is not readable: %w", err)
	}
	// Check the entry bound while decoding, before allocating a slice
	// proportional to the number of elements in an untrusted response.
	rows := json.NewDecoder(bytes.NewReader(list.Data))
	if token, err := rows.Token(); err != nil || token != json.Delim('[') {
		return openRouterSnapshot{}, errors.New("invalid OpenRouter model list")
	}
	out := openRouterSnapshot{metadata: make(map[string]piModelMetadata)}
	seen := make(map[string]bool)
	for n := 0; rows.More(); n++ {
		if n >= maxOpenRouterModels {
			return openRouterSnapshot{}, errors.New("too many OpenRouter models")
		}
		var m openRouterModel
		if err := rows.Decode(&m); err != nil {
			continue
		}
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		choice := ModelChoice{ID: id, contextWindow: max(m.ContextWindow, 0)}
		if len(m.SupportedParameters) != 0 {
			thinking := slices.Contains(m.SupportedParameters, "reasoning") || slices.Contains(m.SupportedParameters, "include_reasoning")
			choice.Thinking = &thinking
		}
		// A direct ID may be used even if picker admission requires tools.
		if validOpenRouterID(m.ID) {
			meta := piModelMetadata{
				ID: id, Provider: "openrouter", Source: "catalog", ContextWindow: m.ContextWindow,
				MaxTokens: m.TopProvider.MaxTokens, Reasoning: choice.Thinking, Cost: openRouterCost(m.Pricing),
			}
			if choice.Thinking != nil && *choice.Thinking {
				meta.ThinkingLevelMap = defaultOpenRouterThinkingLevelMap()
			}
			if slices.Contains(m.Architecture.Input, "text") {
				meta.Input = []string{"text"}
				if slices.Contains(m.Architecture.Input, "image") {
					meta.Input = append(meta.Input, "image")
				}
			}
			if validPiModelMetadata(&meta) {
				out.metadata[id] = meta
			}
		}
		tools := slices.Contains(m.SupportedParameters, "tools")
		if len(m.SupportedParameters) > 0 && !tools {
			continue
		}
		seen[id] = true
		out.choices = append(out.choices, choice)
		if tools && validOpenRouterID(id) {
			out.piChoices = append(out.piChoices, choice)
		}
	}
	slices.SortFunc(out.choices, func(a, b ModelChoice) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(out.piChoices, func(a, b ModelChoice) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// OpenRouter quotes per-token USD as decimal strings. No cache-read discount
// means the regular prompt price. Unsupported writes have no separate charge.
func openRouterCost(raw json.RawMessage) *piModelCost {
	var rates struct {
		Input      json.RawMessage `json:"prompt"`
		Output     json.RawMessage `json:"completion"`
		CacheRead  json.RawMessage `json:"input_cache_read"`
		CacheWrite json.RawMessage `json:"input_cache_write"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &rates) != nil {
		return nil
	}
	if rates.CacheRead == nil {
		rates.CacheRead = rates.Input
	}
	if rates.CacheWrite == nil {
		rates.CacheWrite = json.RawMessage("0")
	}
	input, inputOK := openRouterRate(rates.Input)
	output, outputOK := openRouterRate(rates.Output)
	read, readOK := openRouterRate(rates.CacheRead)
	write, writeOK := openRouterRate(rates.CacheWrite)
	if !inputOK || !outputOK || !readOK || !writeOK {
		return nil
	}
	return &piModelCost{Input: input, Output: output, CacheRead: read, CacheWrite: write}
}

func openRouterRate(raw json.RawMessage) (float64, bool) {
	var rate json.Number
	if json.Unmarshal(raw, &rate) != nil {
		return 0, false
	}
	value, err := rate.Float64()
	value *= 1e6
	return value, err == nil && value >= 0 && !math.IsInf(value, 0)
}

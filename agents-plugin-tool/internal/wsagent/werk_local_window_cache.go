package wsagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	werkLocalProbeTimeout   = 4 * time.Second
	werkLocalProbeTTL       = 10 * time.Minute
	werkLocalProvisionalTTL = time.Minute
)

type localWindowState uint8

const (
	localWindowNegative localWindowState = iota
	localWindowProvisional
	localWindowAuthoritative
)

type localWindowKey struct {
	provider wscred.ProviderID
	baseURL  string
	model    string
}

func localKey(provider wscred.Provider, model string) localWindowKey {
	return localWindowKey{provider.ID, provider.BaseURL, model}
}

type localWindowEntry struct {
	window   int64
	state    localWindowState
	rank     int // Larger ranks win; provisional and negative are below every runtime source.
	resolved time.Time
}

func (e localWindowEntry) stale(now time.Time) bool {
	ttl := werkLocalProbeTTL
	if e.state == localWindowProvisional {
		ttl = werkLocalProvisionalTTL
	}
	return e.resolved.IsZero() || now.Sub(e.resolved) >= ttl
}

type localWindowRound struct {
	done    chan struct{}
	probing bool
}

// Pointer state is shared by the backend's value copies. No disk state or
// network operation is touched while holding mu.
type localWindowCache struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool
	entries map[localWindowKey]localWindowEntry
	rounds  map[localWindowKey]localWindowRound
}

func newLocalWindowCache() *localWindowCache {
	ctx, cancel := context.WithCancel(context.Background())
	return &localWindowCache{
		ctx: ctx, cancel: cancel,
		entries: make(map[localWindowKey]localWindowEntry),
		rounds:  make(map[localWindowKey]localWindowRound),
	}
}

func (c *localWindowCache) lookup(key localWindowKey, now time.Time) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if !c.closed && entry.stale(now) && !c.rounds[key].probing {
		c.rounds[key] = localWindowRound{done: make(chan struct{}), probing: true}
		return entry.window, true
	}
	return entry.window, false
}

// close permanently fences new rounds and joins publication by admitted probes.
func (c *localWindowCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	c.cancel()
	var pending []<-chan struct{}
	for _, round := range c.rounds {
		if round.probing {
			pending = append(pending, round.done)
		}
	}
	c.mu.Unlock()
	for _, done := range pending {
		<-done
	}
}

func (c *localWindowCache) publish(key localWindowKey, entry localWindowEntry) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.entries[key]
	if old.stale(entry.resolved) || entry.rank >= old.rank {
		c.entries[key] = entry
	}
}

// completion returns the publication boundary of the latest round.
func (c *localWindowCache) completion(key localWindowKey) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rounds[key].done
}

func (c *localWindowCache) finish(key localWindowKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	round := c.rounds[key]
	round.probing = false
	c.rounds[key] = round
	close(round.done)
}

func (b WerkBackend) localContextWindow(id, model string) int64 {
	if b.localWindows == nil {
		return 0
	}
	for _, provider := range b.localProviders() {
		if string(provider.ID) == id {
			return b.startLocalWindow(b.localWindows.ctx, provider, model)
		}
	}
	return 0
}

// resolveLocalWindow joins the same round as the asynchronous live path.
// A joining caller can stop waiting without cancelling another owner's work.
func (b WerkBackend) resolveLocalWindow(ctx context.Context, id, model string) int64 {
	cache := b.localWindows
	if cache == nil {
		return 0
	}
	for _, provider := range b.localProviders() {
		if string(provider.ID) != id {
			continue
		}
		key := localKey(provider, model)
		b.startLocalWindow(ctx, provider, model)
		if done := cache.completion(key); done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return 0
			}
		}
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if ctx.Err() != nil || cache.closed {
			return 0
		}
		return cache.entries[key].window
	}
	return 0
}

func (b WerkBackend) startLocalWindow(owner context.Context, provider wscred.Provider, model string) int64 {
	cache := b.localWindows
	key := localKey(provider, model)
	window, start := cache.lookup(key, time.Now())
	if start {
		go func() {
			defer cache.finish(key)
			ctx, cancel := context.WithTimeout(owner, werkLocalProbeTimeout)
			defer cancel()
			stop := context.AfterFunc(cache.ctx, cancel)
			defer stop()
			entry := b.probeLocalWindow(ctx, provider, model)
			if owner.Err() == nil {
				entry.resolved = time.Now()
				cache.publish(key, entry)
			}
		}()
	}
	return window
}

type localModelWindow struct {
	ID                        string          `json:"id"`
	MaxModelLen               json.RawMessage `json:"max_model_len"`
	ContextLength             json.RawMessage `json:"context_length"`
	ContextWindow             json.RawMessage `json:"context_window"`
	MaxContextLength          json.RawMessage `json:"max_context_length"`
	LoadedContextLength       json.RawMessage `json:"loaded_context_length"`
	Meta                      json.RawMessage `json:"meta"`
	ReasoningEfforts          json.RawMessage `json:"reasoning_efforts"`
	SupportedReasoningEfforts json.RawMessage `json:"supported_reasoning_efforts"`
	Reasoning                 json.RawMessage `json:"reasoning"`
	Capabilities              json.RawMessage `json:"capabilities"`
}

type localModelList struct {
	Data []localModelWindow `json:"data"`
}

// Optional metadata must not make an otherwise valid picker listing fail.
func localPositiveWindow(raw json.RawMessage) int64 {
	var value int64
	if json.Unmarshal(raw, &value) == nil && value > 0 {
		return value
	}
	return 0
}

func (m localModelWindow) window() int64 {
	for _, raw := range []json.RawMessage{m.MaxModelLen, m.ContextLength, m.ContextWindow, m.MaxContextLength, m.LoadedContextLength} {
		if value := localPositiveWindow(raw); value > 0 {
			return value
		}
	}
	return 0
}

func (m localModelWindow) trainingWindow() int64 {
	var meta struct {
		NCtxTrain json.RawMessage `json:"n_ctx_train"`
	}
	if json.Unmarshal(m.Meta, &meta) != nil {
		return 0
	}
	return localPositiveWindow(meta.NCtxTrain)
}

func localWindowRank(kind, source string) int {
	order := []string{"models", "props", "ps", "show"}
	if kind == "ollama" {
		order = []string{"ps", "show", "models", "props"}
	}
	for i, name := range order {
		if source == name {
			return len(order) - i
		}
	}
	return 0
}

func authoritativeLocalWindow(kind, source string, window int64) localWindowEntry {
	return localWindowEntry{window: window, state: localWindowAuthoritative, rank: localWindowRank(kind, source)}
}

// localProbeJSON shares one deadline across credential acquisition and the
// entire chain. Redirects are refused even for a client supplied by a caller.
func (b WerkBackend) localProbeJSON(ctx context.Context, token, method, url, body string, out any) bool {
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := b.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copy.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModelList+1))
	return err == nil && len(raw) <= maxModelList && json.Unmarshal(raw, out) == nil
}

func (b WerkBackend) probeLocalWindow(ctx context.Context, provider wscred.Provider, model string) localWindowEntry {
	negative := localWindowEntry{state: localWindowNegative, rank: -1}
	token, err := b.providerToken(ctx, provider, false)
	if err != nil {
		return negative
	}
	root := strings.TrimSuffix(provider.BaseURL, "/v1")
	order := []string{"models", "props", "ps", "show"}
	if provider.Dialect == "ollama" {
		order = []string{"ps", "show", "models", "props"}
	}
	var provisional int64
	var list localModelList
	for _, source := range order {
		var window int64
		switch source {
		case "models":
			if b.localProbeJSON(ctx, token, http.MethodGet, provider.BaseURL+"/models", "", &list) {
				for _, item := range list.Data {
					if item.ID == model {
						window = item.window()
						if provisional == 0 {
							provisional = item.trainingWindow()
						}
						break
					}
				}
			}
		case "props":
			var props struct {
				ModelAlias string `json:"model_alias"`
				ModelPath  string `json:"model_path"`
				Settings   struct {
					NCtx int64 `json:"n_ctx"`
				} `json:"default_generation_settings"`
			}
			if b.localProbeJSON(ctx, token, http.MethodGet, root+"/props", "", &props) {
				named := props.ModelAlias == model || (props.ModelPath != "" && (props.ModelPath == model || path.Base(strings.ReplaceAll(props.ModelPath, "\\", "/")) == model))
				if named || (len(list.Data) == 1 && list.Data[0].ID == model) {
					window = props.Settings.NCtx
				}
			}
		case "ps":
			var ps struct {
				Models []struct {
					Name          string `json:"name"`
					Model         string `json:"model"`
					ContextLength int64  `json:"context_length"`
				} `json:"models"`
			}
			if b.localProbeJSON(ctx, token, http.MethodGet, root+"/api/ps", "", &ps) {
				for _, item := range ps.Models {
					if item.Name == model || item.Model == model {
						window = item.ContextLength
						break
					}
				}
			}
		case "show":
			var show struct {
				Parameters string                     `json:"parameters"`
				ModelInfo  map[string]json.RawMessage `json:"model_info"`
			}
			body, _ := json.Marshal(struct {
				Model string `json:"model"`
			}{model})
			if b.localProbeJSON(ctx, token, http.MethodPost, root+"/api/show", string(body), &show) {
				for _, line := range strings.Split(show.Parameters, "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && fields[0] == "num_ctx" {
						value, _ := strconv.ParseInt(fields[1], 10, 64)
						if value > 0 {
							window = value
							break
						}
					}
				}
				if provisional == 0 {
					var arch string
					_ = json.Unmarshal(show.ModelInfo["general.architecture"], &arch)
					if arch != "" {
						_ = json.Unmarshal(show.ModelInfo[arch+".context_length"], &provisional)
					}
				}
			}
		}
		if window > 0 {
			return authoritativeLocalWindow(provider.Dialect, source, window)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if provisional > 0 {
		return localWindowEntry{window: provisional, state: localWindowProvisional}
	}
	return negative
}

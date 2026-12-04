package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// werkEffortCache is Type 2 state: reads and publication are memory only.
// Changed entries drain to the daemon's held SQLite handle off the request path.
// Backend value copies share this pointer, including model listing and inference.
type werkEffortCache struct {
	mu      sync.Mutex
	entries map[wsmeta.WerkEffortKey][]string
	pending map[wsmeta.WerkEffortKey][]string
	save    func(wsmeta.WerkEffortKey, []string) error
	logf    func(string, ...any)
	done    chan struct{}
	closed  bool
}

func newWerkEffortCache() *werkEffortCache {
	return &werkEffortCache{entries: make(map[wsmeta.WerkEffortKey][]string), pending: make(map[wsmeta.WerkEffortKey][]string)}
}

func (c *werkEffortCache) lookup(key wsmeta.WerkEffortKey) ([]string, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	efforts, known := c.entries[key]
	return slices.Clone(efforts), known
}

func canonicalWerkEfforts(efforts []string) []string {
	var out []string
	for _, effort := range efforts {
		effort = strings.ToLower(strings.TrimSpace(effort))
		if effort == "none" {
			continue
		}
		if effort != "" && effortPattern.MatchString(effort) && !slices.Contains(out, effort) {
			out = append(out, effort)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		rank := func(s string) int {
			i := slices.Index(werkEfforts, s)
			if i < 0 {
				return len(werkEfforts)
			}
			return i
		}
		if delta := rank(a) - rank(b); delta != 0 {
			return delta
		}
		return strings.Compare(a, b)
	})
	return out
}

func (c *werkEffortCache) learn(key wsmeta.WerkEffortKey, efforts []string) {
	if c == nil {
		return
	}
	efforts = canonicalWerkEfforts(efforts)
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, known := c.entries[key]; known && slices.Equal(old, efforts) {
		return
	}
	c.entries[key] = efforts
	if c.save == nil || c.closed {
		return
	}
	c.pending[key] = efforts
	if c.done == nil {
		c.done = make(chan struct{})
		go c.drain()
	}
}

func (c *werkEffortCache) drain() {
	for {
		c.mu.Lock()
		if len(c.pending) == 0 {
			close(c.done)
			c.done = nil
			c.mu.Unlock()
			return
		}
		batch := c.pending
		c.pending = make(map[wsmeta.WerkEffortKey][]string)
		c.mu.Unlock()
		for key, efforts := range batch {
			if err := c.save(key, efforts); err != nil && c.logf != nil {
				c.logf("werk: persist learned reasoning efforts: %v", err)
			}
		}
	}
}

func (c *werkEffortCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	done := c.done
	c.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (b WerkBackend) effortKey(provider, model string) (wsmeta.WerkEffortKey, bool) {
	p, err := b.werkProvider(provider)
	if err != nil {
		return wsmeta.WerkEffortKey{}, false
	}
	return providerEffortKey(p, model), true
}

func (b WerkBackend) normalizeEffort(provider, model, effort string) string {
	key, ok := b.effortKey(provider, model)
	if !ok {
		return effort
	}
	normalized, _ := b.efforts.normalize(key, effort)
	return normalized
}

func providerEffortKey(p wscred.Provider, model string) wsmeta.WerkEffortKey {
	return wsmeta.WerkEffortKey{Provider: string(p.ID), Endpoint: p.BaseURL, Model: model}
}

func (c *werkEffortCache) normalize(key wsmeta.WerkEffortKey, effort string) (string, bool) {
	supported, known := c.lookup(key)
	// Inherited effort keeps OpenAI encrypted reasoning replay unless this model
	// explicitly rejected reasoning; an explicit incompatible effort omits both.
	if effort == "" || strings.EqualFold(effort, "none") {
		return "", known && len(supported) == 0
	}
	if known && !slices.Contains(supported, effort) {
		fallback, _ := werk.SelectFallbackEffort(effort, supported)
		return fallback, fallback == ""
	}
	return effort, false
}

func (b WerkBackend) learnEfforts(provider, model string, efforts []string) {
	if key, ok := b.effortKey(provider, model); ok {
		b.efforts.learn(key, efforts)
	}
}

// refreshModelEfforts overlays the latest capabilities onto a cached listing.
// It performs no file or network operations and never mutates the shared snapshot.
func (b WerkBackend) refreshModelEfforts(models []ModelChoice) []ModelChoice {
	out := slices.Clone(models)
	for i := range out {
		key, ok := b.effortKey(out[i].Provider, out[i].ID)
		if !ok {
			continue
		}
		if efforts, known := b.efforts.lookup(key); known {
			out[i].Efforts = efforts
			if len(efforts) == 0 { // A nonempty off list gives the picker its omit-reasoning choice.
				out[i].Efforts = []string{"off"}
			}
		}
	}
	return out
}

func (r *Runner) bindWerkEfforts(store *wsmeta.Store, snap *wsmeta.Snapshot) {
	for _, reg := range r.opts.Backends {
		b, ok := reg.Backend.(WerkBackend)
		if !ok || b.efforts == nil {
			continue
		}
		c := b.efforts
		c.mu.Lock()
		for key, efforts := range snap.WerkEfforts {
			c.entries[key] = canonicalWerkEfforts(efforts)
		}
		c.save = func(key wsmeta.WerkEffortKey, efforts []string) error {
			return store.PutWerkEfforts(context.Background(), key, efforts)
		}
		c.logf = func(format string, args ...any) { fmt.Fprintln(r.opts.Log, fmt.Sprintf(format, args...)) }
		c.mu.Unlock()
	}
}

// Optional model metadata is consumed from the existing /models response only.
// Malformed or absent optional fields retain the unlearned harness catalog.
func (m localModelWindow) reasoningEfforts() ([]string, bool) {
	candidates := []json.RawMessage{m.ReasoningEfforts, m.SupportedReasoningEfforts}
	for _, raw := range []json.RawMessage{m.Reasoning, m.Capabilities} {
		var object struct {
			Efforts          json.RawMessage `json:"efforts"`
			ReasoningEfforts json.RawMessage `json:"reasoning_efforts"`
		}
		if json.Unmarshal(raw, &object) == nil {
			candidates = append(candidates, object.Efforts, object.ReasoningEfforts)
		}
	}
	for _, raw := range candidates {
		var efforts []string
		if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &efforts) == nil {
			return efforts, true
		}
	}
	return nil, false
}

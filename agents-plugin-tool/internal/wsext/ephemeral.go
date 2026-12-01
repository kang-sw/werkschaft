package wsext

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// EphemeralEvent is one live in-memory ephemeral event (typing, presence, or
// read_cursor_live) held strictly in RAM with a clamped TTL.
type EphemeralEvent struct {
	PluginID    string         `json:"plugin_id"`
	Kind        string         `json:"kind"`
	WorkspaceID string         `json:"workspace_id,omitempty"`
	ConvID      string         `json:"conv_id,omitempty"`
	ExtUserID   string         `json:"ext_user_id,omitempty"`
	Data        map[string]any `json:"data,omitempty"`
	TTLMs       int64          `json:"ttl_ms"`
	ReceivedAt  time.Time      `json:"received_at"`
	ExpiresAt   time.Time      `json:"expires_at"`
}

type ephemeralKey struct {
	pluginID    string
	kind        string
	workspaceID string
	convID      string
	extUserID   string
}

// EphemeralBus routes event/ephemeral notifications strictly in memory with
// per-entry TTL expiry and never writes to SQLite or disk.
type EphemeralBus struct {
	mu          sync.Mutex
	now         func() time.Time
	entries     map[ephemeralKey]EphemeralEvent
	nextSubID   uint64
	subscribers map[uint64]func(EphemeralEvent)
}

// NewEphemeralBus creates a strictly in-memory ephemeral event bus.
func NewEphemeralBus(now func() time.Time) *EphemeralBus {
	if now == nil {
		now = time.Now
	}
	return &EphemeralBus{
		now:         now,
		entries:     map[ephemeralKey]EphemeralEvent{},
		subscribers: map[uint64]func(EphemeralEvent){},
	}
}

// IsValidEphemeralKind reports whether kind is one of the canonical ws-ext/v1
// ephemeral event kinds.
func IsValidEphemeralKind(kind string) bool {
	switch kind {
	case EphemeralKindTyping, EphemeralKindPresence, EphemeralKindReadCursorLive:
		return true
	default:
		return false
	}
}

// Publish records an ephemeral event in memory with its clamped TTL and fans it
// out to live subscribers. Never touches disk or SQLite.
func (b *EphemeralBus) Publish(pluginID string, params EphemeralEventParams) (EphemeralEvent, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return EphemeralEvent{}, err
	}
	if !IsValidEphemeralKind(params.Kind) {
		return EphemeralEvent{}, fmt.Errorf("unsupported event/ephemeral kind %q", params.Kind)
	}
	ttl := ClampEphemeralTTL(params.TTLMs)
	now := b.now()
	ev := EphemeralEvent{
		PluginID:    pluginID,
		Kind:        params.Kind,
		WorkspaceID: params.WorkspaceID,
		ConvID:      params.ConvID,
		ExtUserID:   params.ExtUserID,
		Data:        cloneAnyMap(params.Data),
		TTLMs:       ttl.Milliseconds(),
		ReceivedAt:  now,
		ExpiresAt:   now.Add(ttl),
	}
	key := ephemeralKey{
		pluginID:    pluginID,
		kind:        params.Kind,
		workspaceID: params.WorkspaceID,
		convID:      params.ConvID,
		extUserID:   params.ExtUserID,
	}

	b.mu.Lock()
	b.pruneLocked(now)
	b.entries[key] = ev
	subs := make([]func(EphemeralEvent), 0, len(b.subscribers))
	for _, fn := range b.subscribers {
		subs = append(subs, fn)
	}
	b.mu.Unlock()

	for _, fn := range subs {
		fn(ev)
	}
	return ev, nil
}

// Active returns all non-expired ephemeral events (optionally filtered to
// pluginID when non-empty), pruning expired entries on read.
func (b *EphemeralBus) Active(pluginID string) []EphemeralEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.pruneLocked(now)
	out := make([]EphemeralEvent, 0, len(b.entries))
	for _, ev := range b.entries {
		if pluginID != "" && ev.PluginID != pluginID {
			continue
		}
		cp := ev
		cp.Data = cloneAnyMap(ev.Data)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].ConvID != out[j].ConvID {
			return out[i].ConvID < out[j].ConvID
		}
		return out[i].ExtUserID < out[j].ExtUserID
	})
	return out
}

// Subscribe registers a live observer for ephemeral events and returns an
// unsubscribe function.
func (b *EphemeralBus) Subscribe(fn func(EphemeralEvent)) func() {
	if fn == nil {
		return func() {}
	}
	b.mu.Lock()
	b.nextSubID++
	id := b.nextSubID
	b.subscribers[id] = fn
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		delete(b.subscribers, id)
		b.mu.Unlock()
	}
}

// ClearPlugin drops all in-memory ephemeral entries for pluginID.
func (b *EphemeralBus) ClearPlugin(pluginID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k := range b.entries {
		if k.pluginID == pluginID {
			delete(b.entries, k)
		}
	}
}

func (b *EphemeralBus) pruneLocked(now time.Time) {
	for k, ev := range b.entries {
		if !now.Before(ev.ExpiresAt) {
			delete(b.entries, k)
		}
	}
}

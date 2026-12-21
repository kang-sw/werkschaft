package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

type extChatEvent struct {
	PluginID string `json:"plugin_id"`
	Payload  any    `json:"payload"`
}
type extChatFrame struct {
	kind string
	data []byte
}
type extChatSubscriber struct {
	plugin string
	frames chan extChatFrame
}

// The hub holds only bounded RAM queues. A slow viewer is disconnected and
// refetches its projections on reconnect; it never blocks committed writes.
type extChatEventBus struct {
	mu      sync.Mutex
	clients map[*extChatSubscriber]struct{}
	closed  bool
}

func (b *extChatEventBus) subscribe(plugin string) (*extChatSubscriber, func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.clients) >= 128 {
		return nil, nil, false
	}
	if b.clients == nil {
		b.clients = make(map[*extChatSubscriber]struct{})
	}
	sub := &extChatSubscriber{plugin: plugin, frames: make(chan extChatFrame, 64)}
	b.clients[sub] = struct{}{}
	return sub, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.clients[sub]; ok {
			delete(b.clients, sub)
			close(sub.frames)
		}
	}, true
}

// projectExtMailDraftEventPayload reduces any mail.draft.* payload to
// the metadata-only wire shape (wschat.MailDraftEvent fields). An
// unparseable payload degrades to the generic refetch marker instead of
// leaking unknown fields to viewers.
func projectExtMailDraftEventPayload(payload any) any {
	var ev wschat.MailDraftEvent
	switch p := payload.(type) {
	case wschat.MailDraftEvent:
		ev = p
	case *wschat.MailDraftEvent:
		if p == nil {
			return map[string]bool{"refetch": true}
		}
		ev = *p
	default:
		raw, err := json.Marshal(payload)
		if err != nil || json.Unmarshal(raw, &ev) != nil {
			return map[string]bool{"refetch": true}
		}
	}
	out := map[string]any{
		"draft_id": ev.DraftID, "plugin_id": ev.PluginID, "workspace_ext_id": ev.WorkspaceExtID,
		"revision": ev.Revision, "origin": ev.Origin, "tab_open": ev.TabOpen, "has_notice_dot": ev.HasNoticeDot,
	}
	if ev.FocusMode == wschat.MailDraftFocusRequested || ev.FocusMode == wschat.MailDraftFocusBackground {
		out["focus_mode"] = ev.FocusMode
	}
	if ev.HasPendingAI {
		out["has_pending_ai"] = true
	}
	if ev.RecipientChanged {
		out["recipient_changed"] = true
	}
	if ev.UpdatedAt != "" {
		out["updated_at"] = ev.UpdatedAt
	}
	return out
}

func (b *extChatEventBus) publish(plugin string, events []wsext.ProjectionEvent) {
	for _, event := range events {
		switch event.Kind {
		case "message.upsert", "message.reconciled", "message.deleted", "conversation.updated", "workspace.updated", "ephemeral", "plugin.status", "proposal.created", "proposal.updated", "drawer.changed", "mail.draft.created", "mail.draft.updated", "mail.draft.deleted":
		default:
			continue
		}
		payload := event.Payload
		if strings.HasPrefix(event.Kind, "mail.draft.") {
			// Draft lifecycle events are metadata-only by contract: project
			// the payload down to draft identity, revision, tab/notice
			// state and a validated focus_mode. Body content, recipients,
			// attachment references, session keys and server paths never
			// cross this bus even if a publisher supplies them.
			payload = projectExtMailDraftEventPayload(payload)
		}
		data, err := json.Marshal(extChatEvent{PluginID: plugin, Payload: payload})
		if err != nil {
			continue
		}
		// Large proposals still invalidate their view without retaining their
		// entire payload in every viewer queue.
		if len(data) > 1<<20 {
			data, _ = json.Marshal(extChatEvent{PluginID: plugin, Payload: map[string]bool{"refetch": true}})
		}
		frame := extChatFrame{kind: event.Kind, data: data}
		b.mu.Lock()
		for sub := range b.clients {
			if sub.plugin != "" && sub.plugin != plugin {
				continue
			}
			select {
			case sub.frames <- frame:
			default:
				delete(b.clients, sub)
				close(sub.frames)
			}
		}
		b.mu.Unlock()
	}
}
func (b *extChatEventBus) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for sub := range b.clients {
		delete(b.clients, sub)
		close(sub.frames)
	}
}
func (d *Daemon) handleExtChatEvents(w http.ResponseWriter, r *http.Request) {
	plugin := r.URL.Query().Get("plugin_id")
	if plugin != "" && wsext.ValidatePluginID(plugin) != nil {
		extChatError(w, extChatInvalid("invalid plugin_id"))
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		extChatError(w, fmt.Errorf("stream unavailable"))
		return
	}
	sub, unsubscribe, ok := d.extChatEvents.subscribe(plugin)
	if !ok {
		extChatError(w, fmt.Errorf("stream capacity reached"))
		return
	}
	defer unsubscribe()
	// EphemeralBus invokes observers outside its lock. Subscription teardown
	// releases every callback on request cancellation, without a bridge goroutine.
	service := d.extChat
	if d.extEphemeral != nil {
		stop := d.extEphemeral.Subscribe(func(event wsext.EphemeralEvent) {
			if plugin != "" && event.PluginID != plugin {
				return
			}
			snap, found := service.RuntimeSnapshot(event.PluginID)
			if !found || !extChatCapabilitiesKnown(snap) {
				return
			}
			caps, err := wschat.ParseCapabilities(snap.Capabilities, snap.Limits)
			if err != nil || !caps.AllowsEphemeral(event.Kind) {
				return
			}
			data, err := json.Marshal(extChatEvent{PluginID: event.PluginID, Payload: event})
			if err != nil || len(data) > 1<<20 {
				return
			}
			// Deliver to this subscriber only: each SSE connection observes the bus.
			d.extChatEvents.mu.Lock()
			defer d.extChatEvents.mu.Unlock()
			if _, live := d.extChatEvents.clients[sub]; !live {
				return
			}
			select {
			case sub.frames <- extChatFrame{kind: "ephemeral", data: data}:
			default:
				delete(d.extChatEvents.clients, sub)
				close(sub.frames)
			}
		})
		defer stop()
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	write := func(kind string, data []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data); err != nil {
			return err
		}
		return rc.Flush()
	}
	_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	defer rc.SetWriteDeadline(time.Time{})
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, live := <-sub.frames:
			if !live {
				return
			}
			if err := write(frame.kind, frame.data); err != nil {
				return
			}
		case <-ticker.C:
			_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

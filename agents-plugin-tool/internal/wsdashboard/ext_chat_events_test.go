package wsdashboard

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type extChatFailProjector struct {
	wsext.RecordProjector
	fail atomic.Bool
}

func (p *extChatFailProjector) OnUpsert(ctx context.Context, tx *sql.Tx, id string, record wsext.ProjectedRecord) ([]wsext.ProjectionEvent, error) {
	if p.fail.Load() {
		return nil, errors.New("deliberate rollback after chat projection")
	}
	return nil, nil
}
func TestExtChatEventsAfterCommitRollbackAndBoundedQueues(t *testing.T) {
	d, _, _ := extChatAPIFixture(t)
	sub, stop, ok := d.extChatEvents.subscribe("chat-test")
	if !ok {
		t.Fatal("subscribe")
	}
	defer stop()
	projector := &extChatFailProjector{RecordProjector: wschat.NewProjector(nil, nil, nil)}
	if err := d.extCache.RegisterProjector(context.Background(), projector); err != nil {
		t.Fatal(err)
	}
	projector.fail.Store(true)
	rec := wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "committed-event"}, Data: map[string]any{"ts_ms": 9, "text_md": "atomic"}}
	result, err := d.extCache.Upsert(context.Background(), "chat-test", wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{rec}})
	if err == nil {
		t.Fatalf("rollback succeeded: %+v", result)
	}
	// Upsert returned from a known rolled-back attempt; no timer is needed.
	select {
	case frame := <-sub.frames:
		t.Fatalf("uncommitted frame %s", frame.data)
	default:
	}
	if _, ok, err := d.extChat.Message(context.Background(), "chat-test", "w", "c", "committed-event"); err != nil || ok {
		t.Fatalf("rollback visible %t %v", ok, err)
	}
	projector.fail.Store(false)
	extChatSeed(t, d, "chat-test", rec)
	frame := extChatQueuedFrame(t, sub.frames)
	if frame.kind != "message.upsert" {
		t.Fatalf("%+v", frame)
	}
	var event extChatEvent
	if err := json.Unmarshal(frame.data, &event); err != nil || event.PluginID != "chat-test" {
		t.Fatalf("%s %v", frame.data, err)
	}
	if _, ok, err := d.extChat.Message(context.Background(), "chat-test", "w", "c", "committed-event"); err != nil || !ok {
		t.Fatalf("event preceded commit %t %v", ok, err)
	}
	d.extChatEvents.publish("another-plugin", []wsext.ProjectionEvent{{Kind: "message.upsert"}})
	select {
	case <-sub.frames:
		t.Fatal("plugin filter failed")
	default:
	}
	for i := 0; i < 65; i++ {
		d.extChatEvents.publish("chat-test", []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: map[string]any{"n": i}}})
	}
	d.extChatEvents.mu.Lock()
	_, live := d.extChatEvents.clients[sub]
	d.extChatEvents.mu.Unlock()
	if live {
		t.Fatal("slow consumer retained beyond bounded queue")
	}
	for range sub.frames {
	}
	var stops []func()
	for i := 0; i < 128; i++ {
		_, stop, ok := d.extChatEvents.subscribe("")
		if !ok {
			t.Fatalf("capacity %d", i)
		}
		stops = append(stops, stop)
	}
	if _, _, ok := d.extChatEvents.subscribe(""); ok {
		t.Fatal("unbounded subscriber count")
	}
	for _, stop := range stops {
		stop()
	}
	d.extChatEvents.close()
	if _, _, ok := d.extChatEvents.subscribe(""); ok {
		t.Fatal("closed hub accepted subscriber")
	}
}

type extChatSSELine struct {
	kind  string
	event extChatEvent
	err   error
}

func extChatOpenStream(t *testing.T, server *httptest.Server, path string) (<-chan extChatSSELine, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "private, no-store" {
		cancel()
		_ = resp.Body.Close()
		t.Fatalf("SSE %d %v", resp.StatusCode, resp.Header)
	}
	lines := make(chan extChatSSELine, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(lines)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 4096), 2<<20)
		kind := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				kind = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "data: ") {
				var event extChatEvent
				err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event)
				select {
				case lines <- extChatSSELine{kind: kind, event: event, err: err}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	stop := func() { cancel(); _ = resp.Body.Close(); wstestutil.WaitSignal(t, "SSE reader stopped", done) }
	return lines, stop
}
func extChatNextEvent(t *testing.T, lines <-chan extChatSSELine, want string) extChatEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream ended")
			}
			if line.err != nil {
				t.Fatal(line.err)
			}
			if line.kind != want {
				t.Fatalf("event=%s want=%s", line.kind, want)
			}
			return line.event
		case <-timer.C:
			t.Fatalf("waiting for %s", want)
		}
	}
}
func TestExtChatEventsLiveCapabilityFiltersAndCancellation(t *testing.T) {
	d, mux, runtime := extChatAPIFixture(t)
	snap, _ := runtime.Snapshot("chat-test")
	snap.Capabilities = []string{"chat", "send", "typing"}
	runtime.set("chat-test", snap)
	server := httptest.NewServer(mux)
	defer server.Close()
	lines, stop := extChatOpenStream(t, server, "/api/ext/chat/events?plugin_id=chat-test")
	defer stop()
	// The initial HTTP flush establishes that the handler subscribed.
	wstestutil.Wait(t, "SSE subscription", func() (bool, string) {
		d.extChatEvents.mu.Lock()
		defer d.extChatEvents.mu.Unlock()
		return len(d.extChatEvents.clients) == 1, fmt.Sprint(len(d.extChatEvents.clients))
	})
	for _, kind := range []string{"presence", "read_cursor_live"} {
		if _, err := d.extEphemeral.Publish("chat-test", wsext.EphemeralEventParams{Kind: kind, WorkspaceID: "w", ConvID: "c", ExtUserID: "u1"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.extEphemeral.Publish("other-plugin", wsext.EphemeralEventParams{Kind: "typing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.extEphemeral.Publish("chat-test", wsext.EphemeralEventParams{Kind: "typing", WorkspaceID: "w", ConvID: "c", ExtUserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	event := extChatNextEvent(t, lines, "ephemeral")
	raw, _ := json.Marshal(event.Payload)
	if event.PluginID != "chat-test" || !strings.Contains(string(raw), `"kind":"typing"`) {
		t.Fatalf("%s", raw)
	}
	snap.Capabilities = append(snap.Capabilities, "presence", "read_receipts")
	runtime.set("chat-test", snap)
	for _, kind := range []string{"presence", "read_cursor_live"} {
		if _, err := d.extEphemeral.Publish("chat-test", wsext.EphemeralEventParams{Kind: kind}); err != nil {
			t.Fatal(err)
		}
		event := extChatNextEvent(t, lines, "ephemeral")
		raw, _ := json.Marshal(event.Payload)
		if !strings.Contains(string(raw), fmt.Sprintf(`"kind":%q`, kind)) {
			t.Fatalf("%s", raw)
		}
	}
	// A forbidden kind precedes this sentinel in the synchronous producer.
	snap.Running = false
	runtime.set("chat-test", snap)
	_, _ = d.extEphemeral.Publish("chat-test", wsext.EphemeralEventParams{Kind: "typing"})
	d.extChatEvents.publish("chat-test", []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: snap}})
	extChatNextEvent(t, lines, "plugin.status")
	snap.Running = true
	runtime.set("chat-test", snap)
	extChatSeed(t, d, "chat-test", wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "sse"}, Data: map[string]any{"ts_ms": 5, "text_md": "committed"}})
	extChatNextEvent(t, lines, "message.upsert")
	stop()
	wstestutil.Wait(t, "SSE request unsubscribed", func() (bool, string) {
		d.extChatEvents.mu.Lock()
		defer d.extChatEvents.mu.Unlock()
		return len(d.extChatEvents.clients) == 0, fmt.Sprint(len(d.extChatEvents.clients))
	})
	// Late bus activity after cancellation safely sees no subscriber.
	_, _ = d.extEphemeral.Publish("chat-test", wsext.EphemeralEventParams{Kind: "typing"})
	d.extChatEvents.publish("chat-test", []wsext.ProjectionEvent{{Kind: "drawer.changed"}})
}

func TestExtChatEventsHostLifecycleAndNoSecrets(t *testing.T) {
	d, mux, _ := extChatAPIFixture(t)
	sub, stop, ok := d.extChatEvents.subscribe("")
	if !ok {
		t.Fatal("subscribe")
	}
	defer stop()
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"chat-test","domain":"chat","label":"new"}`), 201)
	if frame := extChatQueuedFrame(t, sub.frames); frame.kind != "drawer.changed" {
		t.Fatal(frame.kind)
	}
	p, err := d.extChat.CreateProposal(context.Background(), wschat.CreateProposalInput{PluginID: "chat-test", WorkspaceID: "w", ConversationExtID: "c", Kind: "message", Payload: json.RawMessage(`{"text_md":"draft"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if frame := extChatQueuedFrame(t, sub.frames); frame.kind != "proposal.created" {
		t.Fatal(frame.kind)
	}
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+p.ProposalID+"/dismiss", ""), 200)
	if frame := extChatQueuedFrame(t, sub.frames); frame.kind != "proposal.updated" {
		t.Fatal(frame.kind)
	}
	for _, path := range []string{"/api/ext/chat/drawers", "/api/ext/chat/plugins/chat-test/workspaces", "/api/ext/chat/proposals"} {
		w := extChatAPIRequest(mux, "GET", path, "")
		if strings.Contains(w.Body.String(), "config_secrets") || strings.Contains(w.Body.String(), "runtime_session") {
			t.Fatal(w.Body.String())
		}
	}
}

func extChatQueuedFrame(t *testing.T, frames <-chan extChatFrame) extChatFrame {
	t.Helper()
	select {
	case frame, live := <-frames:
		if !live {
			t.Fatal("event subscription closed")
		}
		return frame
	default:
		t.Fatal("synchronous committed operation published no event")
	}
	return extChatFrame{}
}

func TestExtChatEventsLargeProposalStillInvalidates(t *testing.T) {
	var bus extChatEventBus
	sub, stop, ok := bus.subscribe("chat-test")
	if !ok {
		t.Fatal("subscribe")
	}
	defer stop()
	bus.publish("chat-test", []wsext.ProjectionEvent{{Kind: "proposal.updated", Payload: map[string]string{"payload": strings.Repeat("x", 1<<20)}}})
	frame := extChatQueuedFrame(t, sub.frames)
	if frame.kind != "proposal.updated" || len(frame.data) > 1024 || !strings.Contains(string(frame.data), `"refetch":true`) {
		t.Fatalf("%s %d", frame.kind, len(frame.data))
	}
}

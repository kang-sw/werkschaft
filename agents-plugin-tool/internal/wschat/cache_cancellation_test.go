package wschat

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

// Cancel just after sampling the admission check. SQL that captures this
// caller instead of the transaction context will see a closed Done channel.
type chatAdmissionContext struct {
	context.Context
	cancel context.CancelFunc
}

func (c *chatAdmissionContext) Err() error {
	err := c.Context.Err()
	c.cancel()
	return err
}

func cancelAtChatAdmission(t *testing.T) *chatAdmissionContext {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &chatAdmissionContext{Context: ctx, cancel: cancel}
}

func TestServiceSendCancellationAfterAdmission(t *testing.T) {
	s, runtime := serviceFixture(t)
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "cancel", TextMD: "pending"}
	var events []wsext.ProjectionEvent
	s.opts.Publish = func(plugin string, batch []wsext.ProjectionEvent) {
		if plugin != "test-chat" {
			t.Fatalf("unexpected plugin %q", plugin)
		}
		events = append(events, batch...)
	}
	result, err := s.Send(cancelAtChatAdmission(t), "test-chat", p)
	if !errors.Is(err, context.Canceled) || result.ClientMsgID != p.ClientMsgID || len(runtime.calls) != 0 {
		t.Fatalf("send = %+v, error = %v, calls = %v", result, err, runtime.calls)
	}
	msg, ok, err := s.Message(context.Background(), "test-chat", "w", "c", "pending:cancel")
	if err != nil || !ok || msg.DeliveryState != "failed" || msg.DeliveryError != context.Canceled.Error() || msg.TextMD != p.TextMD {
		t.Fatalf("unsent message = %+v, found = %t, error = %v", msg, ok, err)
	}
	want := []wsext.ProjectionEvent{
		{Kind: "message.upsert", Payload: map[string]any{"client_msg_id": p.ClientMsgID, "delivery_state": "sending"}},
		{Kind: "message.upsert", Payload: map[string]any{"client_msg_id": p.ClientMsgID, "delivery_state": "failed", "delivery_error": context.Canceled.Error()}},
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %+v, want %+v", events, want)
	}
}

func TestServiceSendCancellationPreservesCommittedEcho(t *testing.T) {
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "retry", TextMD: "retry"}
	var events []wsext.ProjectionEvent
	recordEvents := func(_ string, batch []wsext.ProjectionEvent) {
		events = append(events, batch...)
	}
	cache := chatTestCache(t, NewProjector(nil, nil, recordEvents))
	runtime := &serviceRuntime{snap: wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: CapabilityNames()}}
	s := NewService(cache, runtime, nil, Options{Publish: func(plugin string, batch []wsext.ProjectionEvent) {
		recordEvents(plugin, batch)
		// An earlier attempt's echo arrives between the pending commit and dispatch.
		if len(events) == 1 {
			chatUpsert(t, cache, plugin, chatRecord("chat.message", "server", map[string]any{"client_msg_id": p.ClientMsgID, "ts_ms": 9, "text_md": "echo"}))
		}
	}})
	result, err := s.Send(cancelAtChatAdmission(t), "test-chat", p)
	if err != nil || result.ExtMsgID != "server" || result.ClientMsgID != p.ClientMsgID || len(runtime.calls) != 0 {
		t.Fatalf("send = %+v, error = %v, calls = %v", result, err, runtime.calls)
	}
	msg, ok, err := s.Message(context.Background(), "test-chat", "w", "c", "server")
	if err != nil || !ok || msg.DeliveryState != "committed" || msg.DeliveryError != "" || msg.TextMD != "echo" || testCount(t, cache, "chat_messages", "test-chat") != 1 {
		t.Fatalf("echo = %+v, found = %t, error = %v", msg, ok, err)
	}
	if len(events) != 2 || events[0].Kind != "message.upsert" || events[1].Kind != "message.reconciled" {
		t.Fatalf("events = %+v", events)
	}
}

type cancelledChatRuntime struct {
	Runtime
	cancel context.CancelFunc
	calls  []string
	err    error
}

func (r *cancelledChatRuntime) Call(ctx context.Context, _ string, method string, _, _ any) error {
	r.calls = append(r.calls, method)
	r.cancel()
	r.err = ctx.Err()
	return r.err
}

func TestServiceSendCancellationAfterDispatch(t *testing.T) {
	s, runtime := serviceFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	adapter := &cancelledChatRuntime{Runtime: runtime, cancel: cancel}
	s.runtime = adapter
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "dispatched", TextMD: "pending"}
	_, err := s.Send(ctx, "test-chat", p)
	if !errors.Is(err, context.Canceled) || len(adapter.calls) != 1 || adapter.calls[0] != MethodMsgSend || adapter.err != context.Canceled {
		t.Fatalf("send error = %v, calls = %v, adapter error = %v", err, adapter.calls, adapter.err)
	}
	// Delivery is ambiguous once dispatched. Leave reconciliation to the echo.
	msg, ok, err := s.Message(context.Background(), "test-chat", "w", "c", "pending:dispatched")
	if err != nil || !ok || msg.DeliveryState != "sending" || msg.DeliveryError != "" {
		t.Fatalf("pending message = %+v, found = %t, error = %v", msg, ok, err)
	}
}

func TestMarkReadCancellationAfterAdmissionSkipsColdStart(t *testing.T) {
	s, _ := serviceFixture(t)
	starts := 0
	sup, err := wsext.NewSupervisor(wsext.SupervisorOptions{
		StateStore: wsext.NewStateStore(filepath.Join(s.cache.Dir(), wsext.StateFileName)),
		Cache:      s.cache,
		BeforeStart: func(spec wsext.PluginSpec) (wsext.PluginSpec, error) {
			starts++
			return spec, errors.New("unexpected adapter startup")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sup.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if _, err := sup.Register(wsext.PluginSpec{ID: "test-chat", RunMode: wsext.RunModeOnDemand}, true); err != nil {
		t.Fatal(err)
	}
	s.runtime = sup
	target := ConversationTarget{"w", "c"}
	published := 0
	s.opts.Publish = func(plugin string, events []wsext.ProjectionEvent) {
		published++
		if plugin != "test-chat" || len(events) != 1 || events[0].Kind != "conversation.updated" || events[0].Payload != target {
			t.Fatalf("publication = %q %+v", plugin, events)
		}
		prefs, err := s.Prefs(context.Background(), plugin, target)
		if err != nil || prefs.LocalLastReadExtMsgID != "m" || prefs.LocalLastReadTSMS != 10 {
			t.Fatalf("published cursor = %+v, error = %v", prefs, err)
		}
	}
	ctx := cancelAtChatAdmission(t)
	got, err := s.MarkRead(ctx, "test-chat", MarkReadParams{target, "m", 10})
	if err != nil || got.LastReadExtMsgID != "m" || got.LastReadTsMs != 10 || ctx.Context.Err() != context.Canceled || published != 1 || starts != 0 {
		t.Fatalf("cursor = %+v, error = %v, caller = %v, publications = %d, starts = %d", got, err, ctx.Context.Err(), published, starts)
	}
}

func TestChatEditAndReadCancellationAfterAdmission(t *testing.T) {
	s, runtime := serviceFixture(t)
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"ts_ms": 1, "text_md": "before"}))
	runtime.handle = func(_ string, _, out any) error {
		return reply(out, EditResult{ExtMsgID: "m", EditedTsMs: 2})
	}
	// Edit uses UpsertIf to check the live source row and project the change.
	edit := cancelAtChatAdmission(t)
	p := EditParams{MessageTarget: MessageTarget{ConversationTarget{"w", "c"}, "m"}, TextMD: "after"}
	if _, err := s.Edit(edit, "test-chat", p); err != nil || edit.Context.Err() != context.Canceled {
		t.Fatalf("edit error = %v, caller = %v", err, edit.Context.Err())
	}
	read := cancelAtChatAdmission(t)
	msg, ok, err := s.Message(read, "test-chat", "w", "c", "m")
	if err != nil || !ok || msg.TextMD != p.TextMD || read.Context.Err() != context.Canceled {
		t.Fatalf("message = %+v, found = %t, error = %v, caller = %v", msg, ok, err, read.Context.Err())
	}
}

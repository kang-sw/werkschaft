package wschat

import (
	"context"
	"errors"
	"testing"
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

type cancelledChatRuntime struct {
	Runtime
	method string
	err    error
}

func (r *cancelledChatRuntime) Call(ctx context.Context, _ string, method string, _, _ any) error {
	r.method, r.err = method, ctx.Err()
	return r.err
}

func TestServiceSendCancellationAfterAdmission(t *testing.T) {
	s, runtime := serviceFixture(t)
	adapter := &cancelledChatRuntime{Runtime: runtime}
	s.runtime = adapter
	ctx := cancelAtChatAdmission(t)
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "cancel", TextMD: "pending"}
	_, err := s.Send(ctx, "test-chat", p)
	if !errors.Is(err, context.Canceled) || adapter.method != MethodMsgSend || adapter.err != context.Canceled {
		t.Fatalf("send error = %v, adapter call = %q with %v", err, adapter.method, adapter.err)
	}
	// The admitted INSERT committed. The cancelled caller cannot admit a
	// follow-up transaction to change the pending message to failed.
	msg, ok, err := s.Message(context.Background(), "test-chat", "w", "c", "pending:cancel")
	if err != nil || !ok || msg.DeliveryState != "sending" || msg.TextMD != p.TextMD {
		t.Fatalf("pending message = %+v, found = %t, error = %v", msg, ok, err)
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

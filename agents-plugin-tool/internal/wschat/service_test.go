package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
)

type serviceRuntime struct {
	snap   wsext.PluginSnapshot
	calls  []string
	handle func(string, any, any) error
}

func (r *serviceRuntime) Snapshot(string) (wsext.PluginSnapshot, bool) { return r.snap, true }
func (r *serviceRuntime) Call(_ context.Context, _ string, method string, p, out any) error {
	r.calls = append(r.calls, method)
	if r.handle != nil {
		return r.handle(method, p, out)
	}
	return nil
}
func (r *serviceRuntime) SyncNow(ctx context.Context, id, conv string, workspace ...string) error {
	return r.Call(ctx, id, wsext.MethodSyncNow, wsext.SyncNowParams{WorkspaceID: workspace[0], ConversationExtID: conv}, nil)
}
func (r *serviceRuntime) HistoryFetch(ctx context.Context, id string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	var out wsext.HistoryFetchResult
	err := r.Call(ctx, id, wsext.MethodHistoryFetch, p, &out)
	return out, err
}
func (r *serviceRuntime) BlobFetch(ctx context.Context, id, ref, purpose string) (wsext.BlobFetchResult, error) {
	var out wsext.BlobFetchResult
	err := r.Call(ctx, id, wsext.MethodBlobFetch, wsext.BlobFetchParams{ExtRef: ref, Purpose: purpose}, &out)
	return out, err
}
func reply(out, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func serviceFixture(t *testing.T) (*Service, *serviceRuntime) {
	t.Helper()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	blobs, err := wsext.NewBlobStore(cache.Dir(), wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	r := &serviceRuntime{snap: wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: CapabilityNames()}}
	s := NewService(cache, r, blobs, Options{Now: func() time.Time { return time.UnixMilli(100) }})
	return s, r
}
func TestServiceSendsBothEchoOrderingsAndRetry(t *testing.T) {
	for _, echoFirst := range []bool{false, true} {
		t.Run(map[bool]string{true: "echo-first", false: "rpc-first"}[echoFirst], func(t *testing.T) {
			s, r := serviceFixture(t)
			ctx := context.Background()
			blob, err := s.blobs.StageDirect(ctx, "test-chat", "", "text/plain", "report.txt", wsext.BlobPurposeFull, []byte("data"))
			if err != nil {
				t.Fatal(err)
			}
			p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "cmsg_fixed", TextMD: "original", Attachments: []OutboundAttachment{{BlobID: blob.BlobID, Path: "untrusted", SizeBytes: -1}}}
			r.handle = func(method string, in, out any) error {
				request := in.(SendParams)
				if request.Attachments[0].Path == "untrusted" || request.Attachments[0].SizeBytes != 4 {
					t.Fatalf("uncanonical attachment: %+v", request.Attachments)
				}
				if echoFirst {
					chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "server", map[string]any{"ts_ms": 12, "client_msg_id": p.ClientMsgID, "text_md": "authoritative echo", "sort_key": "echo-order"}))
				}
				return reply(out, SendResult{ExtMsgID: "server", TsMs: 11, ClientMsgID: p.ClientMsgID})
			}
			if _, err := s.Send(ctx, "test-chat", p); err != nil {
				t.Fatal(err)
			}
			if testCount(t, s.cache, "chat_messages", "test-chat") != 1 || testCount(t, s.cache, "ext_records", "test-chat") != 1 {
				t.Fatal("duplicate or missing committed record")
			}
			msg, ok, err := s.Message(ctx, "test-chat", "w", "c", "server")
			if err != nil || !ok {
				t.Fatalf("message=%+v %t %v", msg, ok, err)
			}
			if echoFirst {
				if msg.TextMD != "authoritative echo" || msg.SortKey != "echo-order" {
					t.Fatalf("echo overwritten: %+v", msg)
				}
			} else {
				if len(msg.Attachments) != 1 || msg.Attachments[0].ExtRef != "blob:"+blob.BlobID {
					t.Fatalf("RPC attachment invalid: %+v", msg)
				}
			}
			calls := len(r.calls)
			if _, err := s.Send(ctx, "test-chat", p); err != nil {
				t.Fatal(err)
			}
			if len(r.calls) != calls {
				t.Fatal("committed retry sent duplicate RPC")
			}
		})
	}
	s, r := serviceFixture(t)
	ctx := context.Background()
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "retry", TextMD: "retry me"}
	r.handle = func(string, any, any) error { return errors.New("offline") }
	if _, err := s.Send(ctx, "test-chat", p); err == nil {
		t.Fatal("want failure")
	}
	msg, ok, err := s.Message(ctx, "test-chat", "w", "c", "pending:retry")
	if err != nil || !ok || msg.DeliveryState != "failed" {
		t.Fatalf("failed=%+v %v", msg, err)
	}
	r.handle = func(_ string, in, out any) error {
		if in.(SendParams).ClientMsgID != "retry" {
			t.Fatal("retry changed ID")
		}
		return reply(out, SendResult{ExtMsgID: "sent", TsMs: 2})
	}
	if _, err := s.Send(ctx, "test-chat", p); err != nil {
		t.Fatal(err)
	}
	if testCount(t, s.cache, "chat_messages", "test-chat") != 1 {
		t.Fatal("retry left duplicate")
	}
}
func TestServiceCommittedMutationsSurviveAdapterDeltas(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	target := MessageTarget{ConversationTarget{"w", "c"}, "m"}
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"ts_ms": 1, "text_md": "original"}))
	r.handle = func(method string, in, out any) error {
		switch method {
		case MethodMsgEdit:
			return reply(out, EditResult{ExtMsgID: "m", EditedTsMs: 2})
		case MethodMsgDelete:
			return reply(out, DeleteResult{ExtMsgID: "m", DeletedAtMs: 3})
		case MethodMsgReact:
			return reply(out, ReactResult{ExtMsgID: "m", Reactions: []Reaction{{Emoji: "ok", Count: 1}}})
		}
		return nil
	}
	if _, err := s.Edit(ctx, "test-chat", EditParams{MessageTarget: target, TextMD: "editedword"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.React(ctx, "test-chat", ReactParams{MessageTarget: target, Emoji: "ok", Action: "add"}); err != nil {
		t.Fatal(err)
	}
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"reactions": []Reaction{}}))
	msg, _, err := s.Message(ctx, "test-chat", "w", "c", "m")
	if err != nil || msg.TextMD != "editedword" {
		t.Fatalf("edit reverted=%+v %v", msg, err)
	}
	if _, err := s.Delete(ctx, "test-chat", target); err != nil {
		t.Fatal(err)
	}
	chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "m", map[string]any{"reactions": []Reaction{}}))
	msg, _, err = s.Message(ctx, "test-chat", "w", "c", "m")
	if err != nil || msg.DeletedAtMS != 3 || msg.TextMD != "" {
		t.Fatalf("delete reverted=%+v %v", msg, err)
	}
	hits, err := s.Search(ctx, SearchQuery{Query: "editedword"})
	if err != nil || len(hits.Hits) != 0 {
		t.Fatalf("deleted FTS=%+v %v", hits, err)
	}
}

func TestServiceEchoWithLostRPCResponseAndPendingMetadata(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, ClientMsgID: "echo-lost", TextMD: "outbound", ThreadRootID: "root", ThreadBroadcast: true, ReplyToExtMsgID: "quoted", MailMeta: &MailMeta{Subject: "subject"}}
	var states []string
	s.opts.Publish = func(_ string, events []wsext.ProjectionEvent) {
		for _, event := range events {
			if payload, ok := event.Payload.(map[string]any); ok {
				if state, ok := payload["delivery_state"].(string); ok {
					states = append(states, state)
				}
			}
		}
	}
	r.handle = func(_ string, in, out any) error {
		pending, ok, err := s.Message(ctx, "test-chat", "w", "c", "pending:echo-lost")
		if err != nil || !ok || pending.ThreadRootID != "root" || !pending.ThreadBroadcast || pending.ReplyToExtMsgID != "quoted" || pending.MailMeta.Subject != "subject" {
			t.Fatalf("pending metadata=%+v %v", pending, err)
		}
		chatUpsert(t, s.cache, "test-chat", chatRecord("chat.message", "server", map[string]any{"ts_ms": 9, "client_msg_id": "echo-lost", "text_md": "echo"}))
		return errors.New("response lost")
	}
	result, err := s.Send(ctx, "test-chat", p)
	if err != nil || result.ExtMsgID != "server" {
		t.Fatalf("echo result=%+v %v", result, err)
	}
	for _, state := range states {
		if state == "failed" {
			t.Fatal("echo marked failed")
		}
	}
}

func TestServiceUncachedAndTombstonedMutations(t *testing.T) {
	for _, state := range []string{"uncached", "tombstoned"} {
		for _, method := range []string{MethodMsgEdit, MethodMsgDelete, MethodMsgReact} {
			t.Run(state+"/"+method, func(t *testing.T) {
				s, runtime := serviceFixture(t)
				ctx := context.Background()
				target := MessageTarget{ConversationTarget{"w", "c"}, "m"}
				if state == "tombstoned" {
					tomb := chatRecord("chat.message", "m", nil)
					tomb.Tombstone = true
					chatUpsert(t, s.cache, "test-chat", tomb)
				}
				runtime.handle = func(method string, in, out any) error {
					switch method {
					case MethodMsgEdit:
						return reply(out, EditResult{ExtMsgID: "m", EditedTsMs: 2})
					case MethodMsgDelete:
						return reply(out, DeleteResult{ExtMsgID: "m", DeletedAtMs: 3})
					default:
						return reply(out, ReactResult{ExtMsgID: "m", Reactions: []Reaction{{Emoji: "ok", Count: 1}}})
					}
				}
				var err error
				switch method {
				case MethodMsgEdit:
					_, err = s.Edit(ctx, "test-chat", EditParams{MessageTarget: target, TextMD: "edited"})
				case MethodMsgDelete:
					_, err = s.Delete(ctx, "test-chat", target)
				case MethodMsgReact:
					_, err = s.React(ctx, "test-chat", ReactParams{MessageTarget: target, Emoji: "ok", Action: "add"})
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(runtime.calls) != 1 || runtime.calls[0] != method {
					t.Fatalf("calls=%v", runtime.calls)
				}
				msg, ok, err := s.Message(ctx, "test-chat", "w", "c", "m")
				if err != nil || ok {
					t.Fatalf("message=%+v found=%t err=%v", msg, ok, err)
				}
				rec, found, err := s.cache.GetRecord(ctx, "test-chat", "chat.message", targetKey(target))
				if err != nil || found != (state == "tombstoned") || found && !rec.Tombstone {
					t.Fatalf("source=%+v found=%t err=%v", rec, found, err)
				}

			})
		}
	}
}

func TestServiceEditRejectsInvalidMentionsBeforeRPC(t *testing.T) {
	negative := -1
	for _, mention := range []Mention{{ExtUserID: ""}, {ExtUserID: "u", Offset: &negative}} {
		s, runtime := serviceFixture(t)
		_, err := s.Edit(context.Background(), "test-chat", EditParams{MessageTarget: MessageTarget{ConversationTarget{"w", "c"}, "m"}, TextMD: "edit", Mentions: []Mention{mention}})
		if err == nil || len(runtime.calls) != 0 {
			t.Fatalf("mention=%+v calls=%v err=%v", mention, runtime.calls, err)
		}
	}
}

package wschat

import (
	"context"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func TestDashboardDrawerSummaryAndComposeTarget(t *testing.T) {
	s, _ := serviceFixture(t)
	ctx := context.Background()
	seed := func(kind string, key, data map[string]any, tombstone bool) {
		t.Helper()
		result, err := s.cache.Upsert(ctx, "test-chat", wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: []wsext.CacheUpsertRecord{{Type: kind, Key: key, Data: data, Tombstone: tombstone}}})
		if err != nil || len(result.Rejected) > 0 {
			t.Fatalf("%+v %v", result, err)
		}
	}
	seed("chat.workspace", map[string]any{"workspace_id": "w"}, map[string]any{"display_name": "Work"}, false)
	for _, conv := range []struct {
		id, kind, role string
		unread         int64
	}{
		{"chat", "dm", "", 2}, {"z-sent", "mail_folder", "sent", 3}, {"a-sent", "mail_folder", "sent", 4}, {"inbox", "mail_folder", "inbox", 5},
	} {
		seed("chat.conversation", map[string]any{"workspace_id": "w", "conv_id": conv.id}, map[string]any{"kind": conv.kind, "display_name": conv.id, "folder_role": conv.role, "unread_count": conv.unread}, false)
	}
	for _, tt := range []struct {
		domain string
		want   int64
	}{{"chat", 2}, {"mail", 12}} {
		view, err := s.DrawerView(ctx, Drawer{PluginID: "test-chat", Domain: tt.domain})
		if err != nil || view.UnreadCount != tt.want || view.WorkspaceRemoved {
			t.Fatalf("%+v %v", view, err)
		}
	}
	selected := ConversationTarget{WorkspaceID: "w", ConversationExtID: "inbox"}
	target, err := s.ComposeTarget(ctx, "test-chat", selected)
	if err != nil || target.ConversationExtID != "a-sent" {
		t.Fatalf("%+v %v", target, err)
	}
	seed("chat.conversation", map[string]any{"workspace_id": "w", "conv_id": "a-sent"}, map[string]any{"is_archived": true}, false)
	target, err = s.ComposeTarget(ctx, "test-chat", selected)
	if err != nil || target.ConversationExtID != "z-sent" {
		t.Fatalf("%+v %v", target, err)
	}
	seed("chat.conversation", map[string]any{"workspace_id": "w", "conv_id": "z-sent"}, nil, true)
	target, err = s.ComposeTarget(ctx, "test-chat", selected)
	if err != nil || target != selected {
		t.Fatalf("%+v %v", target, err)
	}
	seed("chat.workspace", map[string]any{"workspace_id": "w"}, nil, true)
	view, err := s.DrawerView(ctx, Drawer{PluginID: "test-chat", WorkspaceExtID: "w", Domain: "mail"})
	if err != nil || !view.WorkspaceRemoved || view.UnreadCount != 0 {
		t.Fatalf("%+v %v", view, err)
	}
	removed, err := s.WorkspaceRemoved(ctx, "test-chat", "absent")
	if err != nil || removed {
		t.Fatalf("missing metadata: %t %v", removed, err)
	}
}
func TestDashboardRuntimeAndSendPreflight(t *testing.T) {
	s, runtime := serviceFixture(t)
	snap, ok := s.RuntimeSnapshot("test-chat")
	if !ok || !snap.Running {
		t.Fatal(snap)
	}
	p := SendParams{ConversationTarget: ConversationTarget{"w", "c"}, TextMD: "ready"}
	if err := s.ValidateSend(context.Background(), "test-chat", p); err != nil {
		t.Fatal(err)
	}
	if len(runtime.calls) != 0 {
		t.Fatal("pure preflight called adapter")
	}
	p.ThreadBroadcast = true
	if err := s.ValidateSend(context.Background(), "test-chat", p); err == nil {
		t.Fatal("invalid thread accepted")
	}
	runtime.snap.Running = false
	runtime.snap.Capabilities = []string{"chat"} // stale handshake is unknown for drawers
	if _, err := s.CreateDrawer(context.Background(), Drawer{PluginID: "test-chat", Domain: "mail", Label: "Unknown"}); err != nil {
		t.Fatal(err)
	}
	runtime.snap.Running = true
	if _, err := s.CreateDrawer(context.Background(), Drawer{PluginID: "test-chat", Domain: "mail", Label: "Known"}); err == nil {
		t.Fatal("known unsupported domain accepted")
	}
}

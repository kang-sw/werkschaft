package wsconfig

import "testing"

func TestConfigWhiteboardLogEmojiScope(t *testing.T) {
	if ItemWorkflowWhiteboardLogEmoji != "workflow.whiteboard_log_emoji" {
		t.Fatal("wrong key")
	}
	if DefaultScope(ItemWorkflowWhiteboardLogEmoji) != ScopeGlobal || GlobalOnly(ItemWorkflowWhiteboardLogEmoji) {
		t.Fatal("expected global default with scope overrides")
	}
}

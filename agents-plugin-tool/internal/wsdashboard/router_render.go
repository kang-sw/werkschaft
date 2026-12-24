package wsdashboard

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// RouterViewKey is the stable reply-view key of a router card. Its frames
// are keyed "router:<card id>:<n>", disjoint from the main chat's "reply:".
func RouterViewKey(cardID string) string { return "router:" + cardID }

// RenderRouterAnswer renders a settled router answer once, exactly as the
// main chat renders a finished Lead reply: the reply sanitizer under the
// Lead's served link rule, with each <ws:view> expanded server-side into
// its own sandboxed frame. The caller owns caching; never call it per poll
// or under a history lock. It returns "" for an empty answer or card ID.
func RenderRouterAnswer(root, replyID, cardID, answer string) string {
	if cardID == "" || strings.TrimSpace(answer) == "" {
		return ""
	}
	t := servedTargets(root, replyID)
	t.Mermaid, t.HTML = true, true
	key := RouterViewKey(cardID)
	t.Salt, t.ViewKey = key, key
	return string(wswhiteboard.RenderTextFor(wsdevassets.Current(), answer, t))
}

package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestConfigTuneLegacyPreRouterWarnsAndPersists(t *testing.T) {
	t.Parallel()
	server, _, lead := newParallelManifestServer(t)

	resp := keyedCall(t, server, 960001, lead, "config.tune", map[string]any{
		"key":   wsconfig.ItemAgentUserMessagePreRouter,
		"value": "true",
	})
	if toolIsError(t, resp) {
		t.Fatalf("legacy pre-router config.tune: %s", toolText(t, resp))
	}
	responseText := toolText(t, resp)
	for _, want := range []string{
		"deprecated",
		wsconfig.ItemAgentUserMessagePreRouter,
		"per-session pre-router",
		"no runtime effect",
	} {
		if !strings.Contains(responseText, want) {
			t.Fatalf("config.tune response missing %q: %s", want, responseText)
		}
	}

	got := configGetJSON(t, server, 960002, map[string]any{
		"session_key": lead,
		"key":         wsconfig.ItemAgentUserMessagePreRouter,
	})
	if got.Value != "true" || got.Scope != string(wsconfig.ScopeGlobal) {
		t.Fatalf("legacy pre-router config.get = %+v, want true at global scope", got)
	}
}

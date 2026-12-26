package main

import (
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestCardOpenUsesLiveDaemon(t *testing.T) {
	hello := cliHello(t)
	d, _, wiring := startMiniWiringFixtureWithOptions(t, t.TempDir(), func(_ *wsagent.Runner, w *miniChatWiring) {
		w.host.logw = io.Discard
	})
	if got := wiring.host.mcpOptions(hello).CardOpen; got != mcp.CardOpenHost(d) {
		t.Fatalf("CardOpen = %v, want the live daemon", got)
	}
}

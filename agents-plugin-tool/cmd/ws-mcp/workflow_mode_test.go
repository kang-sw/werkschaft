package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeProxyHelloWireCannotPin: the trusted pin field is
// daemon-only (json:"-"), so a launcher hello can never set it on the
// wire; only in-daemon token resolution populates it.
func TestWorkflowModeProxyHelloWireCannotPin(t *testing.T) {
	t.Parallel()
	var hello wsdashboard.ProxyHello
	raw := []byte(`{"protocol":1,"mode":"mcp","workflow_mode":"vanilla","workflowMode":"vanilla"}`)
	if err := json.Unmarshal(raw, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.WorkflowMode != "" {
		t.Fatalf("wire-decoded WorkflowMode = %q, want empty", hello.WorkflowMode)
	}
}

// TestWorkflowModeMCPOptionsCarriesTrustedPin: mcpOptions threads the
// token-resolved hello pin into the connection's ServerOptions, and an
// empty pin stays unpinned.
func TestWorkflowModeMCPOptionsCarriesTrustedPin(t *testing.T) {
	t.Parallel()
	host := &proxyHost{logw: io.Discard}
	root := t.TempDir()
	hello := wsdashboard.ProxyHello{
		Mode: wsdashboard.ProxyModeMCP, Cwd: root, ProjectRoot: root,
		Env: map[string]string{}, WorkflowMode: wsflowmode.ModeVanilla,
	}
	if got := host.mcpOptions(hello).WorkflowMode; got != wsflowmode.ModeVanilla {
		t.Fatalf("mcpOptions WorkflowMode = %q, want vanilla", got)
	}
	hello.WorkflowMode = ""
	if got := host.mcpOptions(hello).WorkflowMode; got != "" {
		t.Fatalf("unpinned mcpOptions WorkflowMode = %q, want empty", got)
	}
}

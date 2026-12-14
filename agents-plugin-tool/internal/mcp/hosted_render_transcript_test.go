package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// catalogListsTranscript reports whether a rendered catalog advertises both
// transcript tools, under either the dotted or the sanitized tool name.
func catalogListsTranscript(text string) bool {
	has := func(tool string) bool {
		return strings.Contains(text, "ws."+tool) || strings.Contains(text, "ws."+strings.ReplaceAll(tool, ".", "_"))
	}
	return has("transcript.search") && has("transcript.read")
}

// TestHostedRenderTranscriptCatalogParity: the daemon's launch and restore
// renders list transcript.* exactly when the hosted connection does, so the
// installed catalog hash matches the live connection's.
func TestHostedRenderTranscriptCatalogParity(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	defer s.Close()
	ordinaryToolInventory(t, s)
	// The daemon render lists hosted-lead command cards; bind them so the
	// live connection's surface differs only by what this test varies.
	bindUserCommandsLead(s)
	enableCatalogMode(t, s, f.hosted)
	host := newFakeTranscriptHost()
	s.transcript = host

	entry, found := s.lookupSession(f.hosted)
	if !found {
		t.Fatal("hosted session record not found")
	}
	liveBlock, liveHash, _ := s.codeModeCatalog(f.hosted, entry, found)
	if !catalogListsTranscript(liveBlock) {
		t.Fatalf("live hosted catalog omits transcript tools:\n%s", liveBlock)
	}

	reg := descriptorRegistrations()[wsagent.BackendClaude]
	base := HostedRender{Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands, ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools}

	t.Cleanup(func() { drainMCPBackground(t) })
	unwired, err := RenderLeadManual(os.Environ(), f.root, base, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	if catalogListsTranscript(unwired) {
		t.Fatal("render without a transcript host listed transcript tools")
	}

	render := base
	render.Conversation = wsmailbox.ReplyID(f.hosted)
	render.Transcript = host
	t.Cleanup(func() { drainMCPBackground(t) })
	manual, err := RenderLeadManual(os.Environ(), f.root, render, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	if !catalogListsTranscript(manual) {
		t.Fatalf("lead manual omits transcript tools:\n%s", manual)
	}
	installed := wscompact.ExtractToolCatalogHash(manual)
	if installed != liveHash {
		t.Fatalf("launch catalog hash %q != live connection hash %q", installed, liveHash)
	}
	if unwiredHash := wscompact.ExtractToolCatalogHash(unwired); unwiredHash == installed {
		t.Fatal("transcript listing did not change the catalog hash")
	}

	t.Cleanup(func() { drainMCPBackground(t) })
	restart, err := RenderHostedRestoreBundle(os.Environ(), f.root, render, f.hosted, "restart", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !catalogListsTranscript(restart) || wscompact.ExtractToolCatalogHash(restart) != liveHash {
		t.Fatalf("restart restore catalog diverged from the live connection:\n%s", restart)
	}
	render.InstalledCatalogHash = installed
	t.Cleanup(func() { drainMCPBackground(t) })
	compaction, err := RenderHostedRestoreBundle(os.Environ(), f.root, render, f.hosted, "compaction", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(compaction, `status="current"`) {
		t.Fatalf("compaction restore did not recognize the installed catalog:\n%s", compaction)
	}
}

// TestHostedRenderWorkerTranscriptCatalog: a worker's launch catalog and its
// restore bundle list transcript.* when the render carries the worker's
// conversation and the daemon's transcript host.
func TestHostedRenderWorkerTranscriptCatalog(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	s := newCallTestServer(root)
	defer s.Close()
	ordinaryToolInventory(t, s)
	enableCatalogMode(t, s, key)
	env := append(os.Environ(),
		wsagent.EnvAgentSessionKey+"="+key,
		wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionReadOnly),
		envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
	)
	base := HostedRender{Harness: "claude"}
	t.Cleanup(func() { drainMCPBackground(t) })
	unwired, err := RenderWorkerToolCatalog(env, root, base, key)
	if err != nil {
		t.Fatal(err)
	}
	if catalogListsTranscript(unwired) {
		t.Fatal("worker render without a transcript host listed transcript tools")
	}

	render := base
	render.Worker = true
	render.Conversation = wsmailbox.ReplyID(key)
	render.Transcript = newFakeTranscriptHost()
	t.Cleanup(func() { drainMCPBackground(t) })
	block, err := RenderWorkerToolCatalog(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	if !catalogListsTranscript(block) {
		t.Fatalf("worker catalog omits transcript tools:\n%s", block)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	restore, err := RenderHostedRestoreBundle(env, root, render, key, "restart", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !catalogListsTranscript(restore) {
		t.Fatalf("worker restore omits transcript tools:\n%s", restore)
	}
	if got, want := wscompact.ExtractToolCatalogHash(restore), wscompact.ExtractToolCatalogHash(block); got != want {
		t.Fatalf("worker restore hash %q != launch hash %q", got, want)
	}
}

// TestCodeCatalogKeySeparatesTranscriptListing: the catalog cache keys the
// transcript listing, so a connection that gains a transcript host renders a
// fresh catalog instead of reusing one rendered without it.
func TestCodeCatalogKeySeparatesTranscriptListing(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	defer s.Close()
	ordinaryToolInventory(t, s)
	enableCatalogMode(t, s, f.hosted)
	entry, found := s.lookupSession(f.hosted)
	if !found {
		t.Fatal("hosted session record not found")
	}
	offKey, _ := s.codeModeCapabilityKeys(f.hosted, entry, found)
	offBlock, offHash, _ := s.codeModeCatalog(f.hosted, entry, found)
	if offKey.TranscriptListed || catalogListsTranscript(offBlock) {
		t.Fatal("connection without a transcript host listed transcript tools")
	}
	s.transcript = newFakeTranscriptHost()
	onKey, _ := s.codeModeCapabilityKeys(f.hosted, entry, found)
	if !onKey.TranscriptListed || onKey == offKey {
		t.Fatalf("cache key did not separate transcript listing: off=%+v on=%+v", offKey, onKey)
	}
	onBlock, onHash, _ := s.codeModeCatalog(f.hosted, entry, found)
	if !catalogListsTranscript(onBlock) || onHash == offHash {
		t.Fatal("cached catalog without transcript tools was reused")
	}
}

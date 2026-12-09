package mcp

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type catalogRecordReader struct {
	AgentRecordReader
	replyID string
	hash    string
	known   bool
}

func (r *catalogRecordReader) InstalledCatalogHash(replyID string) (string, bool) {
	if replyID != r.replyID {
		return "", false
	}
	return r.hash, r.known
}

func TestHostedWorkflowStateInstalledCatalog(t *testing.T) {
	for _, mode := range []string{"matching", "different", "attach", "unknown", "absent"} {
		t.Run(mode, func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
			defer s.Close()
			enableCatalogMode(t, s, f.hosted)
			entry, _ := s.lookupSession(f.hosted)
			full, hash, surface := s.codeModeCatalog(f.hosted, entry, true)
			reader := &catalogRecordReader{AgentRecordReader: f.records, replyID: wsmailbox.ReplyID(f.hosted), hash: hash, known: true}
			switch mode {
			case "different":
				reader.hash = "older-catalog"
			case "attach":
				reader.hash = ""
			case "unknown":
				reader.known = false
			}
			if mode != "absent" {
				s.recordReader = reader
			}
			s.setLastSurfaceHash(f.hosted, "stale")
			got := catalogResponseText(t, s.handleWorkflowState(nil, map[string]any{"session_key": f.hosted}))
			stub := fmt.Sprintf("<tool-catalog hash=%q status=\"current\"/>", hash)
			if mode == "matching" {
				if !strings.Contains(got, stub) || strings.Contains(got, "declare namespace ws {") || strings.Contains(got, "</tool-catalog>") {
					t.Fatalf("matching catalog was not replaced with exact stub:\n%s", got)
				}
			} else if !strings.Contains(got, full) || strings.Contains(got, stub) {
				t.Fatalf("%s must retain full catalog:\n%s", mode, got)
			}
			if s.lastSurfaceHash[f.hosted] != surface {
				t.Fatalf("surface = %q, want %q", s.lastSurfaceHash[f.hosted], surface)
			}
			const notes = "(Notes delivered at session start and restore; use note.query if fresh notes are needed.)"
			if !strings.HasSuffix(got, "\n"+notes+"\n") || strings.Contains(got, "# Notes") {
				t.Fatalf("hosted notes pointer:\n%s", got)
			}
		})
	}
}

func TestHostedWorkflowStateCatalogChangeAndPiggyback(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	defer s.Close()
	enableCatalogMode(t, s, f.hosted)
	entry, _ := s.lookupSession(f.hosted)
	_, installed, originalSurface := s.codeModeCatalog(f.hosted, entry, true)
	s.recordReader = &catalogRecordReader{AgentRecordReader: f.records, replyID: wsmailbox.ReplyID(f.hosted), hash: installed, known: true}
	state := func() string {
		return catalogResponseText(t, s.handleWorkflowState(nil, map[string]any{"session_key": f.hosted}))
	}
	if got := state(); !strings.Contains(got, "status=\"current\"") {
		t.Fatal(got)
	}
	// Losing the daemon's agent host changes the visible catalog mid-session.
	// The permanent launch prompt still contains the original agent surface.
	agents := s.agents
	s.agents = nil
	full, current, surface := s.codeModeCatalog(f.hosted, entry, true)
	if current == installed || surface == originalSurface {
		t.Fatal("fixture did not change catalog and surface hashes")
	}
	reply := func() string {
		return catalogResponseText(t, s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "runtime.read", f.hosted, entry, true, false))
	}
	if got := reply(); !strings.Contains(got, "refresh with ws/doc or ws/workflow_state") {
		t.Fatalf("missing refresh notice: %s", got)
	}
	// Force a stale surface independently of the piggyback acknowledgement:
	// workflow_state must record it even when returning the full catalog.
	s.setLastSurfaceHash(f.hosted, originalSurface)
	for i := 0; i < 2; i++ {
		if got := state(); !strings.Contains(got, full) || strings.Contains(got, "status=\"current\"") {
			t.Fatalf("refresh %d lost full changed catalog:\n%s", i, got)
		}
		if s.lastSurfaceHash[f.hosted] != surface || reply() != "ok" {
			t.Fatal("workflow_state did not acknowledge the current surface")
		}
	}
	// A transient refresh never replaces what the permanent prompt installed.
	s.agents = agents
	if got := reply(); !strings.Contains(got, "tool surface ") {
		t.Fatalf("subsequent surface change lost piggyback: %s", got)
	}
	if got := state(); !strings.Contains(got, fmt.Sprintf("<tool-catalog hash=%q status=\"current\"/>", installed)) {
		t.Fatal(got)
	}
}

func TestWorkflowStateCatalogStandaloneKeepsFullBlock(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	// Freeze a non-hosted connection even when the test process has hosted env.
	env := append(os.Environ(), envHostedSession+"=", envHostedSessionKey+"=")
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: wsagent.BackendClaude, Env: env})
	defer s.Close()
	enableCatalogMode(t, s, key)
	if !s.codeModeEnabledForKey(key) {
		t.Fatal("fixture did not enable standalone code mode")
	}
	entry, _ := s.lookupSession(key)
	full, hash, _ := s.codeModeCatalog(key, entry, true)
	s.recordReader = &catalogRecordReader{AgentRecordReader: newTestRecordReader(), replyID: wsmailbox.ReplyID(key), hash: hash, known: true}
	got := catalogResponseText(t, s.handleWorkflowState(nil, map[string]any{"session_key": key}))
	if !strings.Contains(got, full) || strings.Contains(got, "status=\"current\"") {
		t.Fatalf("standalone catalog changed:\n%s", got)
	}
}

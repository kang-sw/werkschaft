package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdoc"
)

// whiteboardReadHostCapBytes sits below the ~10 KB host tool-result
// truncation documented at server_tickets.go (tickets.query's 7,680 B cap).
// Never raise it to make a test pass: trim the served content instead.
const whiteboardReadHostCapBytes = 9600

func trimmedViewConventions(t *testing.T) (views, recipes string) {
	t.Helper()
	v, err := wsdoc.ReadConvention("ws-view")
	if err != nil {
		t.Fatal(err)
	}
	r, err := wsdoc.ReadConvention("ws-view-recipes")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(v), strings.TrimSpace(r)
}

// assertViewsSplit checks the board-sidecar split: the whiteboard read keeps
// command syntax without any ws-view / recipes text, and the whiteboard-views
// read carries the full trimmed ws-view followed by ws-view-recipes.
func assertViewsSplit(t *testing.T, label, whiteboardBody, viewsBody string) {
	t.Helper()
	views, recipes := trimmedViewConventions(t)
	if !strings.Contains(whiteboardBody, "## Command syntax") {
		t.Errorf("%s whiteboard read lost command syntax", label)
	}
	for name, text := range map[string]string{"ws-view": views, "ws-view-recipes": recipes} {
		if strings.Contains(whiteboardBody, text) {
			t.Errorf("%s whiteboard read still inlines %s", label, name)
		}
	}
	viewsAt, recipesAt := strings.Index(viewsBody, views), strings.Index(viewsBody, recipes)
	if viewsAt < 0 || recipesAt < 0 || recipesAt < viewsAt+len(views) {
		t.Errorf("%s whiteboard-views read lacks full ws-view then recipes (view@%d recipes@%d)", label, viewsAt, recipesAt)
	}
}

// assertSidecarReadsUnderHostCap bounds both on-wire reads (text plus the
// handler's trailing newline) and logs the measured sizes.
func assertSidecarReadsUnderHostCap(t *testing.T, label, whiteboardBody string, viewsRes response) {
	t.Helper()
	viewsBody := mcpResearchText(t, viewsRes, false)
	for name, text := range map[string]string{"whiteboard": whiteboardBody, "whiteboard-views": viewsBody} {
		wire := len(text)
		if !strings.HasSuffix(text, "\n") {
			wire++
		}
		t.Logf("%s %s read: %d bytes on wire", label, name, wire)
		if wire > whiteboardReadHostCapBytes {
			t.Errorf("%s %s read is %d bytes, over the %d B host-truncation guard; trim or move executor-irrelevant text in whiteboard.md behind <!-- lead-only -->, or trim ws-view.md / ws-view-recipes.md / the shared command-syntax part; never raise the cap", label, name, wire, whiteboardReadHostCapBytes)
		}
	}
}

// The live bound executor gets the split reads, both under the host cap with
// prefer_diagram and log-emoji additions enabled.
func TestWhiteboardViewsReadExecutorSplitUnderHostCap(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	// Same knob wiring as TestWhiteboardSidecarPreferDiagramUsesParent:
	// diagram inherits from the parent lead, emoji is the caller's own.
	for _, set := range []struct{ key, item string }{{f.key, wsconfig.ItemWorkflowPreferDiagram}, {w.key, wsconfig.ItemWorkflowWhiteboardLogEmoji}} {
		res := f.server.sessionResolver(set.key, builtinConfigDefaults())
		if err := res.Set(set.item, "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: set.key}); err != nil {
			t.Fatalf("set %s: %v", set.item, err)
		}
	}
	body := mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": "whiteboard"}), false)
	if !strings.Contains(body, preferDiagramRule) || !strings.Contains(body, whiteboardLogEmojiRule) {
		t.Fatal("size guard must run with prefer_diagram and log-emoji additions enabled")
	}
	viewsRes := w.rpc("playbook.read", map[string]any{"name": whiteboardViewsPlaybookName})
	viewsBody := mcpResearchText(t, viewsRes, false)
	assertViewsSplit(t, "executor", body, viewsBody)
	assertSidecarReadsUnderHostCap(t, "executor", body, viewsRes)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
}

// Lead callers are refused the executor-only views read, with both
// convention.read pointers and none of the recipes text.
func TestWhiteboardViewsReadRefusedForLeads(t *testing.T) {
	_, recipes := trimmedViewConventions(t)
	check := func(label, text string) {
		t.Helper()
		for _, want := range []string{"served only to live board-sidecar", `convention.read(name: "ws-view")`, `convention.read(name: "ws-view-recipes")`} {
			if !strings.Contains(text, want) {
				t.Errorf("%s refusal lacks %q: %s", label, want, text)
			}
		}
		if strings.Contains(text, recipes) {
			t.Errorf("%s refusal leaked recipes text", label)
		}
	}
	t.Run("ordinary lead", func(t *testing.T) {
		f := newWhiteboardFixture(t)
		check("ordinary lead", toolText(t, f.call(t, "playbook.read", map[string]any{"name": whiteboardViewsPlaybookName})))
	})
	t.Run("sidecar-mode lead", func(t *testing.T) {
		f := newExecuteFixture(t)
		res := executeRPC(context.Background(), f.server, "playbook.read", map[string]any{"name": whiteboardViewsPlaybookName, "session_key": f.key})
		check("sidecar-mode lead", mcpResearchText(t, res, true))
	})
}

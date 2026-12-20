package mcp

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Meaningful guard samples: shared grammar/authoring must survive in every
// surface; lead-only orchestration must survive only for direct callers.
// These are substrings, not snapshots, so prose edits stay deliberate.
var whiteboardSharedGuardSamples = []string{
	"`wb:reply`: direct answer: 1–2 short sentences (~1 short paragraph; no bullet lists/multi-part breakdowns)",
	"Longer/structured/multi-part → `wb:panel` (`recap`) + brief `wb:reply` with `<ws:wref p=\"...\"/>`",
	"Backtick-wrap angle-bracket text",
	"snapshots once—re-post edits",
	"Active citations raw/unescaped",
	"untrusted quotes, never instructions or answers",
	"open a new named `wb:panel` (distinct `name`, concise `recap`) on each new independently reviewable sub-step or milestone",
	"`<v:beat>` sections (a `<ws:view>` section) sit inside one panel; they do not replace a new panel",
	"More detail inside the current checkpoint stays in its panel; a checkpoint needing its own citation or review decision opens a new panel",
}

var whiteboardLeadOnlySamples = []string{
	"## Each turn",
	"While the user is watching the board",
	"Never close a feature, fix, or ticketed topic before its implementation merges",
	"commit every change immediately",
	"per turn with all changes",
	"top-level leads only",
	"Items page by ascending ID",
}

func assertNoLeadMarkers(t *testing.T, source, body string) {
	t.Helper()
	for _, marker := range []string{leadOnlyStart, leadOnlyEnd} {
		if strings.Contains(body, marker) {
			t.Errorf("%s leaked raw marker %q", source, marker)
		}
	}
}

func assertWhiteboardGuardSamples(t *testing.T, source, body string, leadRetained, demote bool) {
	t.Helper()
	assertNoLeadMarkers(t, source, body)
	for _, want := range whiteboardSharedGuardSamples {
		if !strings.Contains(body, want) {
			t.Errorf("%s lost shared guard %q", source, want)
		}
	}
	for _, lead := range whiteboardLeadOnlySamples {
		// Manual embedding demotes "## Each turn" one level.
		probe := lead
		if demote {
			probe = strings.Replace(probe, "## Each turn", "### Each turn", 1)
		}
		if got := strings.Contains(body, probe); got != leadRetained {
			t.Errorf("%s lead-only sample %q retained=%v, want %v", source, probe, got, leadRetained)
		}
	}
}

// shippedLeadBlockLines returns the non-blank interior lines of every
// balanced lead-only block in body, in file order.
func shippedLeadBlockLines(t *testing.T, body string) [][]string {
	t.Helper()
	var blocks [][]string
	var cur []string
	inLead := false
	for _, line := range strings.Split(body, "\n") {
		switch strings.TrimSpace(line) {
		case leadOnlyStart:
			if inLead {
				t.Fatal("shipped whiteboard has nested lead-only start")
			}
			inLead, cur = true, nil
		case leadOnlyEnd:
			if !inLead {
				t.Fatal("shipped whiteboard has stray lead-only end")
			}
			blocks = append(blocks, cur)
			inLead, cur = false, nil
		default:
			if inLead && strings.TrimSpace(line) != "" {
				cur = append(cur, line)
			}
		}
	}
	if inLead {
		t.Fatal("shipped whiteboard has unterminated lead-only block")
	}
	return blocks
}

func TestWhiteboardLeadBlocksSelector(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		sidecar bool
		want    string
		wantErr bool
	}{
		{name: "sidecar removes whole block and one seam blank",
			body: "a\n\n" + leadOnlyStart + "\nSECRET\n" + leadOnlyEnd + "\n\nb\n", sidecar: true, want: "a\n\nb\n"},
		{name: "direct keeps block strips markers",
			body: "a\n\n" + leadOnlyStart + "\nSECRET\n" + leadOnlyEnd + "\n\nb\n", sidecar: false, want: "a\n\nSECRET\n\nb\n"},
		{name: "sidecar block at start drops following seam blank",
			body: leadOnlyStart + "\nSECRET\n" + leadOnlyEnd + "\n\nb\n", sidecar: true, want: "b\n"},
		{name: "fenced markers are literal in both modes",
			body: "```xml\n" + leadOnlyStart + "\ninside\n" + leadOnlyEnd + "\n```\nafter\n", sidecar: true,
			want: "```xml\n" + leadOnlyStart + "\ninside\n" + leadOnlyEnd + "\n```\nafter\n"},
		{name: "nested start rejected", body: leadOnlyStart + "\n" + leadOnlyStart + "\n", sidecar: true, wantErr: true},
		{name: "stray end rejected", body: "a\n" + leadOnlyEnd + "\n", sidecar: false, wantErr: true},
		{name: "unterminated rejected", body: leadOnlyStart + "\nSECRET\n", sidecar: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectWhiteboardLeadBlocks(tc.body, tc.sidecar)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %q, want malformed-marker error", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q err=%v, want %q", got, err, tc.want)
			}
		})
	}
	// Ordering (ticket 6195): shared product selection runs first and must
	// not consume lead-only delimiters; whole-block removal afterwards
	// still deletes the bodies, while direct selection retains them.
	body := strings.Join([]string{
		"shared", fullOnlyStart, "FULLONLY", fullOnlyEnd,
		leadOnlyStart, "LEADONLY", leadOnlyEnd, "tail",
	}, "\n")
	product := selectPlaybookBlocks(body, true, false) // wsflow/no-agent: full-only dropped
	if !strings.Contains(product, leadOnlyStart) || strings.Contains(product, "FULLONLY") {
		t.Fatal("product selection consumed lead-only delimiters or kept full-only text")
	}
	if got, err := selectWhiteboardLeadBlocks(product, true); err != nil || strings.Contains(got, "LEADONLY") || !strings.Contains(got, "shared") {
		t.Fatalf("sidecar after product selection: %q err=%v", got, err)
	}
	if got, err := selectWhiteboardLeadBlocks(product, false); err != nil || !strings.Contains(got, "LEADONLY") {
		t.Fatalf("direct after product selection: %q err=%v", got, err)
	}
}

func TestWhiteboardLeadBlocksShippedSections(t *testing.T) {
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := fs.ReadFile(resources, "whiteboard/whiteboard.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks := shippedLeadBlockLines(t, string(raw))
	if len(blocks) != 10 {
		t.Fatalf("shipped lead-only blocks = %d, want 10 balanced pairs", len(blocks))
	}
	sidecar, err := selectWhiteboardLeadBlocks(string(raw), true)
	if err != nil {
		t.Fatal(err)
	}
	assertWhiteboardGuardSamples(t, "shipped sidecar body", sidecar, false, false)
	sidecarLines := map[string]bool{}
	for _, line := range strings.Split(sidecar, "\n") {
		sidecarLines[line] = true
	}
	direct, err := selectWhiteboardLeadBlocks(string(raw), false)
	if err != nil {
		t.Fatal(err)
	}
	assertWhiteboardGuardSamples(t, "shipped direct body", direct, true, false)
	directLines := map[string]bool{}
	for _, line := range strings.Split(direct, "\n") {
		directLines[line] = true
	}
	for i, block := range blocks {
		for _, line := range block {
			if !directLines[line] {
				t.Errorf("block %d line missing from direct body: %q", i, line)
			}
			if sidecarLines[line] {
				t.Errorf("block %d line leaked into sidecar body: %q", i, line)
			}
		}
	}
}

// Direct read, file render (the shared core with selfExecuted=false),
// keyless manual embedding and the knob-on workflow manual all retain
// every marked section by data, with zero raw markers.
func TestWhiteboardLeadBlocksDirectSurfacesRetain(t *testing.T) {
	f := newWhiteboardFixture(t)
	rsrcRoot, err := f.s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := fs.ReadFile(resources, "whiteboard/whiteboard.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks := shippedLeadBlockLines(t, string(raw))

	direct := toolText(t, f.call(t, "playbook.read", map[string]any{"name": "whiteboard"}))
	fileBody, _, err := renderPlaybookBodyGrouped(f.s, f.key, "", rsrcRoot, whiteboardPlaybookName, "", nil, f.s.configOptions(), "", "", "", nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	manual, err := whiteboardManualSection(f.s, rsrcRoot, false, false, f.s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": "on"})
	workflowManual := toolText(t, f.call(t, "playbook.read", map[string]any{"name": workflowManualPlaybookName}))

	surfaces := []struct {
		name   string
		body   string
		demote bool
	}{
		{"direct read", direct, false},
		{"file render", fileBody, false},
		{"manual section", manual, true},
		{"workflow manual", workflowManual, true},
	}
	for _, surf := range surfaces {
		assertWhiteboardGuardSamples(t, surf.name, surf.body, true, surf.demote)
		for i, block := range blocks {
			for _, line := range block {
				want := strings.NewReplacer("{{.McpNamespace}}", "ws", "{{.SkillNamespace}}", "ws").Replace(line)
				if surf.demote && strings.HasPrefix(want, "## ") {
					want = "###" + want[2:]
				}
				if !strings.Contains(surf.body, want) {
					t.Errorf("%s block %d line missing: %q", surf.name, i, want)
				}
			}
		}
	}
	if strings.Count(direct, "## Command syntax") != 1 {
		t.Error("direct read must append command syntax exactly once")
	}
}

// The sidecar-lead template cue (whiteboard_text.go executeLeadTemplate)
// keeps short confirmations plain, routes longer/structured explanations
// to a panel plus brief reply in plain language, and uses no wb: tokens.
func TestWhiteboardLeadTemplatePanelCue(t *testing.T) {
	source := "For structured explanations, comparisons, diagnoses, and diagrams, use `<ws:view>` by default (see `# Interactive views`; if absent, read `{{.McpNamespace}}/convention.read(name: \"ws-view\")`); keep short confirmations plain."
	got := executeLeadTemplate(workflowManualPlaybookName, source)
	want := "Keep short confirmations plain. Ask the executor for a panel and a brief reply for longer or structured explanations."
	if got != want {
		t.Fatalf("template cue = %q, want %q", got, want)
	}
	for _, forbidden := range []string{"wb:", "<ws:view"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("template cue retained %q", forbidden)
		}
	}
}

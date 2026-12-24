package wsdoc

import (
	"strings"
	"testing"
)

func TestReadConventionWsView(t *testing.T) {
	for _, name := range []string{"ws-view", "ws-view.md"} {
		body, err := ReadConvention(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"ws:view", "v:mermaid", "v:node", "v:scene", "v:beat",
			"v:article", "v:lead", "v:steps", "v:step", "v:compare",
			"v:em", "v:term", "v:deep", "v:figure", "v:metric",
			"v:split", "v:grid", "v:stack", "v:row", "v:tabs", "v:tab",
			"v:card", "v:callout", "v:badge", "v:kv", "v:trigger",
			"v:when", "v:popover", "v:drawer", "ws:wref",
			"danger", "accent", "ok", "warn",
			"formula", "HTML fragments", "blank line",
			"stateDiagram-v2", "classDiagram", "erDiagram", "sequenceDiagram", "gantt",
			"not-empty", "ws-set", "ws-toggle", "presence flags", "Never invent",
			"auto-sized 3-tier inline cards", "body stacks below key",
			"omit `w`/`h`", "initial node", "no popover",
			"popovers/side-sheets", "overview + beats",
			"single-escaped entities", "editorial",
			"flowchart TD", "360–720px", "440–720px", `height="auto"`,
			"v:chart", `height?="auto|360"`, "Vega-Lite JSON", "data.values", "data.url", "literal body like `v:mermaid`",
			"whiteboard.update", `<v:chart src="`, `<v:chart data-src="`, "empty body",
			"Workspace", "leased worktree", "session scratchpad", ".json", "no symlinks",
			"Write-time", "inlines JSON", "256 KiB", "10,000", "mutually exclusive",
			"sequence", "graticule", "sphere", "data.name", "source_<n>",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
		if strings.Contains(body, `height="430"`) || strings.Contains(body, "    flowchart LR") {
			t.Errorf("%s still uses fixed-height horizontal default example", name)
		}
		if strings.Contains(body, "depth-lock") {
			t.Errorf("%s still documents retired depth-lock", name)
		}
	}
	_, err := ReadConvention("unknown")
	if err == nil || !strings.Contains(err.Error(), "ws-view") {
		t.Fatalf("accepted convention names missing ws-view: %v", err)
	}
}

func TestReadConventionWsViewRecipes(t *testing.T) {
	canonical, err := ReadConvention("ws-view-recipes")
	if err != nil {
		t.Fatal(err)
	}
	withExt, err := ReadConvention("ws-view-recipes.md")
	if err != nil || withExt != canonical {
		t.Fatalf("ws-view-recipes.md resolves differently: %v", err)
	}
	for _, want := range []string{"# View recipes", "xml recipe", "<v:chart", `"$schema"`, `"values"`, "v:metric", "v:deep"} {
		if !strings.Contains(canonical, want) {
			t.Errorf("recipes missing %q", want)
		}
	}
	for _, bad := range []string{`height="430"`, "    flowchart LR", "depth-lock", "data.url", `"url"`, "state?=", "cols?="} {
		if strings.Contains(canonical, bad) {
			t.Errorf("recipes contain forbidden %q", bad)
		}
	}
}

func TestWsViewDocumentsTriggerVariantAndExcludesRecipes(t *testing.T) {
	body, err := ReadConvention("ws-view")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "variant") || !strings.Contains(body, "v:trigger") {
		t.Error("ws-view.md does not document v:trigger variant")
	}
	for _, bad := range []string{"xml recipe", "ws-view-recipes"} {
		if strings.Contains(body, bad) {
			t.Errorf("ws-view.md contains %q", bad)
		}
	}
}

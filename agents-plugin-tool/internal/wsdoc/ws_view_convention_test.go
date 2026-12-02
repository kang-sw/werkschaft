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
			"depth-lock", "formula", "HTML fragments", "blank line",
			"stateDiagram-v2", "classDiagram", "erDiagram", "sequenceDiagram", "gantt",
			"not-empty", "ws-set", "ws-toggle", "100%", "Fit",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
	}
	_, err := ReadConvention("unknown")
	if err == nil || !strings.Contains(err.Error(), "ws-view") {
		t.Fatalf("accepted convention names missing ws-view: %v", err)
	}
}

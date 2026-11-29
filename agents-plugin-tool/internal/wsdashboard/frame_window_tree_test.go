package wsdashboard

import (
	"html/template"
	"strings"
	"testing"
)

// TestLazyTree pins the agents region's first-paint stub: the .ag-source
// element alone, byte for byte, marked data-lazy-tree, data-perm while a
// row of the left-out list waits on a permission, and carrying the own
// rows' telemetry as .ag-own-data; markup that does not open with a closed
// .ag-source is served whole.
func TestLazyTree(t *testing.T) {
	src := `<div class="ag-source" hidden data-sub="1" data-subdeep="0"><script type="application/json" class="ag-hud-data">{"roots":[]}</script><div class="agent compact"><div class="dot"></div>a</div></div>`
	list := `<div class="thead">Agents</div><div class="tree"><ul><li class="brow live">b</li></ul></div>`
	perm := `<div class="thead">Agents</div><div class="tree"><ul><li class="brow live perm">p</li></ul></div>`
	root := `<div class="thead">Agents</div><div class="tree"><div class="agent root permission">r</div></div>`
	open := `<div class="ag-source" hidden data-sub="1" data-subdeep="0"`
	inner := src[len(open)+1:]
	for _, tc := range []struct {
		name, html, own, want string
	}{
		{"plain", src + list, "", open + ` data-lazy-tree="1">` + inner},
		{"perm row", src + perm, "", open + ` data-lazy-tree="1" data-perm="1">` + inner},
		{"perm lead", src + root, "", open + ` data-lazy-tree="1" data-perm="1">` + inner},
		{"own", src + list, `{"own":{"n1":{"done":2}}}`, open + ` data-lazy-tree="1"><script type="application/json" class="ag-own-data">{"own":{"n1":{"done":2}}}</script>` + inner},
	} {
		got, ok := lazyTree(renderedRegion{HTML: template.HTML(tc.html), Hash: "h"}, tc.own)
		if !ok || got != tc.want {
			t.Errorf("%s: ok %v\n got %s\nwant %s", tc.name, ok, got, tc.want)
		}
	}
	for _, bad := range []string{list, `<div class="ag-source"><div>`, ""} {
		if _, ok := lazyTree(renderedRegion{HTML: template.HTML(bad)}, ""); ok {
			t.Errorf("%q made a stub", bad)
		}
	}
}

// TestLazyTreeRendered pins the stub against a real agents region: its
// .ag-source is the canonical region's opening, marks aside, and leaves the
// list out.
func TestLazyTreeRendered(t *testing.T) {
	f := frameWindowFixture(t)
	pr := sharedRender(t, f, "livesession")
	tree := string(pr.regions[regionTree].HTML)
	got, ok := lazyTree(pr.regions[regionTree], "")
	if !ok {
		t.Fatalf("no stub for %.200s", tree)
	}
	plain := strings.Replace(got, ` data-lazy-tree="1"`, "", 1)
	if !strings.HasPrefix(tree, plain) || !strings.HasPrefix(tree[len(plain):], `<div class="thead"`) {
		t.Errorf("stub is not the region's .ag-source:\n%.300s", got)
	}
	if strings.Contains(got, `class="tree"`) {
		t.Error("the stub carries the agents list")
	}
}

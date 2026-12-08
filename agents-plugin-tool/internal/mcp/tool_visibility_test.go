package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestDevBuildVersions(t *testing.T) {
	for _, v := range []string{"", "dev", "0.55.4-dev", "0.55.5-dev"} {
		if !isDevBuild(v) {
			t.Errorf("%q must be dev", v)
		}
	}
	for _, v := range []string{"0.55.4", "0.55.5", "test"} {
		if isDevBuild(v) {
			t.Errorf("%q must be release", v)
		}
	}
}

func TestDevOnlyDiscovery(t *testing.T) {
	for _, version := range []string{"dev", "0.55.4-dev", "0.55.4"} {
		t.Run(version, func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
			defer s.Close()
			ordinaryToolInventory(t, s)
			s.version = version
			s.execCutover = wsagent.BackendAgy
			hosted := &execjob.Hosted{}
			s.exec = func() *execjob.Hosted { return hosted }
			want := isDevBuild(version)
			for _, schema := range listedToolSizes(t, s) {
				if schema.size > toolSchemaByteCap {
					t.Errorf("%s schema %s exceeds %d B: %d", version, schema.name, toolSchemaByteCap, schema.size)
				}
			}
			alias := s.connectionDescriptor().aliases.advertised("exec.locked")
			if got := slices.Contains(listedNames(s), alias); got != want {
				t.Fatalf("tools/list visible=%v want %v", got, want)
			}
			assertDocVisibility(t, s, f.hosted, "exec.locked", want)
			index := toolText(t, callToolOnce(t, s, 1, "call", map[string]any{}))
			if strings.Contains(index, alias) != want {
				t.Fatalf("call index: %s", index)
			}
			tools := generatedToolDefsByNames("exec.locked")
			catalog := RenderBriefCatalog(tools, BriefCatalogOptions{Version: version, Tiers: []ToolTier{ToolTierDirect}})
			if strings.Contains(catalog, "function locked") != want {
				t.Fatalf("catalog: %s", catalog)
			}
		})
	}
}

func TestDevOnlyCoreCatalog(t *testing.T) {
	for _, tier := range []ToolTier{ToolTierDirect, ToolTierCore, ToolTierOnDemand} {
		for _, version := range []string{"0.55.4-dev", "0.55.4"} {
			// This filter is shared by inventory and the brief catalog renderer.
			synthetic := ToolCatalogEntry{Name: "synthetic", Tier: tier, DevOnly: true}
			if toolSchemaVisible(synthetic, version) != isDevBuild(version) {
				t.Fatalf("tier=%d version=%s", tier, version)
			}
			synthetic.DevOnly = false
			if !toolSchemaVisible(synthetic, version) {
				t.Fatal("graduated tool hidden")
			}
		}
	}
}

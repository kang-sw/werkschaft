package mcp

import (
	"slices"
	"testing"
)

// TestSessionKeyPostprocessorCatalogParity verifies that every tool selected by
// toolSchemaRequiresSessionKey (including configKeyEntryForTool lead-authority
// entries) declares session_key in toolsot/*.d.ts with matching presence, string
// type, and required-ness between ToolCatalogMetadata and the postprocessed wire
// inputSchema. Descriptions are intentionally not compared because
// withSessionKeyToolSchemas rewrites wire prose to sessionKeyPropertyDescription.
func TestSessionKeyPostprocessorCatalogParity(t *testing.T) {
	t.Parallel()

	matched := 0
	playbookRenderChecked := false
	for _, tool := range tools() {
		name, _ := tool["name"].(string)
		if !toolSchemaRequiresSessionKey(name) {
			continue
		}
		matched++
		meta, ok := ToolCatalogMetadata(name)
		if !ok {
			t.Fatalf("%s: missing ToolCatalogMetadata", name)
		}
		param, ok := catalogStaticParam(meta.Params, "session_key")
		if !ok {
			t.Errorf("%s: ToolCatalogMetadata missing session_key param", name)
			continue
		}
		if param.TSType != "string" {
			t.Errorf("%s: catalog session_key TSType = %q, want %q", name, param.TSType, "string")
		}
		schema := catalogSchemaMap(tool["inputSchema"])
		props := catalogSchemaMap(schema["properties"])
		wireProp := catalogSchemaMap(props["session_key"])
		if wireProp == nil {
			t.Errorf("%s: postprocessed wire inputSchema missing session_key property", name)
			continue
		}
		if gotType := catalogSchemaType(wireProp); gotType != "string" {
			t.Errorf("%s: postprocessed wire session_key type = %q, want %q", name, gotType, "string")
		}
		wireRequired := slices.Contains(schemaStringList(schema["required"]), "session_key")
		catalogRequired := !param.Optional
		if catalogRequired != wireRequired {
			t.Errorf("%s: session_key required mismatch: catalog=%v wire=%v", name, catalogRequired, wireRequired)
		}
		if name == "playbook.render" {
			playbookRenderChecked = true
			if wireRequired || !param.Optional {
				t.Errorf("playbook.render: session_key must stay optional (catalog Optional=%v, wire required=%v)", param.Optional, wireRequired)
			}
		}
	}
	if matched == 0 {
		t.Fatal("toolSchemaRequiresSessionKey matched no tools")
	}
	if !playbookRenderChecked {
		t.Fatal("playbook.render was not checked")
	}
	for _, entry := range configRegistry {
		for _, toolName := range []string{entry.WriterTool, entry.ResetTool} {
			if toolName == "" {
				continue
			}
			regEntry, ok := configKeyEntryForTool(toolName)
			if !ok || !regEntry.RequiresLeadAuthority {
				continue
			}
			if !toolSchemaRequiresSessionKey(toolName) {
				t.Errorf("%s: configKeyEntryForTool RequiresLeadAuthority=true but toolSchemaRequiresSessionKey=false", toolName)
			}
			if _, ok := ToolCatalogMetadata(toolName); !ok {
				t.Errorf("%s: configKeyEntryForTool lead-authority tool missing ToolCatalogMetadata", toolName)
			}
		}
	}
}

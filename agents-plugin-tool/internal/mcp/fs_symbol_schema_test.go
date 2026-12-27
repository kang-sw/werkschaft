package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// fsSymbolAllKinds is every code.symbols kind value in declaration order: Group A
// definitions, then Group B usage and Group C lexical zone kinds.
var fsSymbolAllKinds = []string{
	"def", "fn", "method", "type", "const", "var", "macro", "test",
	wscodeindex.KindPossibleCall, wscodeindex.KindImport, wscodeindex.KindTypeRef, wscodeindex.KindRef,
	wscodeindex.KindCode, wscodeindex.KindComment, wscodeindex.KindString,
}

func toolDefinitionNamed(t *testing.T, name string) map[string]any {
	t.Helper()
	for _, tool := range tools() {
		if tool["name"] == name {
			return tool
		}
	}
	t.Fatalf("tools() has no %s", name)
	return nil
}

// TestFSGrepSchemaHasNoSymbolParams: fs.grep is a pure text grep. Its wire
// schema declares neither kind nor match_in and its return shape is
// TextGrep only; code.symbols (Tier 1) owns SymbolGrep and both params.
func TestFSGrepSchemaHasNoSymbolParams(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, shape  string
		symbolParams bool
		tier         ToolTier
	}{
		{"fs.grep", "TextGrep", false, ToolTierOnDemand},
		{"code.symbols", "SymbolGrep", true, ToolTierCore},
	} {
		schema, _ := toolDefinitionNamed(t, tc.name)["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		for _, param := range []string{"kind", "match_in"} {
			if _, ok := properties[param]; ok != tc.symbolParams {
				t.Errorf("%s schema declares %s = %v, want %v", tc.name, param, ok, tc.symbolParams)
			}
		}
		meta, ok := ToolCatalogMetadata(tc.name)
		if !ok || meta.Tier != tc.tier || !strings.HasPrefix(meta.ReturnShape, tc.shape+";") {
			t.Errorf("%s catalog: ok=%v tier=%d shape=%.40q, want tier %d %s", tc.name, ok, meta.Tier, meta.ReturnShape, tc.tier, tc.shape)
		}
		if tc.name == "fs.grep" && strings.Contains(meta.ReturnShape, "SymbolGrep") {
			t.Errorf("fs.grep still advertises SymbolGrep: %s", meta.ReturnShape)
		}
	}
}

// TestCodeSymbolsSchemaKindUnionFitsCap: the code.symbols wire schema lists
// all 15 kinds on the single-string branch, keeps the array branch a plain
// string list (validated server-side), and stays within toolSchemaByteCap on
// the ws and wsflow surfaces.
func TestCodeSymbolsSchemaKindUnionFitsCap(t *testing.T) {
	t.Parallel()
	tool := toolDefinitionNamed(t, "code.symbols")
	for _, v := range []struct {
		label string
		def   map[string]any
	}{
		{"ws", tool},
		{"wsflow", publicToolDefinition(tool, "", "wsflow")},
	} {
		name, _ := v.def["name"].(string)
		desc, _ := v.def["description"].(string)
		size, err := marshalToolDefinitionSize(name, desc, v.def["inputSchema"])
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s code.symbols: %d B", v.label, size)
		if size > toolSchemaByteCap {
			t.Errorf("%s code.symbols schema %d B over the %d B cap", v.label, size, toolSchemaByteCap)
		}
	}
	if desc, _ := tool["description"].(string); strings.HasSuffix(desc, "See ws/doc.") {
		t.Errorf("code.symbols wire description still points to ws/doc: %s", desc)
	}
	data, err := json.Marshal(tool["inputSchema"])
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
			AnyOf       []struct {
				Type  string   `json:"type"`
				Enum  []string `json:"enum"`
				Items *struct {
					Type string   `json:"type"`
					Enum []string `json:"enum"`
				} `json:"items"`
			} `json:"anyOf"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	kind := schema.Properties["kind"]
	if len(kind.AnyOf) != 2 || kind.Description == "" || schema.Properties["match_in"].Description == "" {
		t.Fatalf("kind wire schema: %s", data)
	}
	single, list := kind.AnyOf[0], kind.AnyOf[1]
	if single.Type != "string" || !slices.Equal(single.Enum, fsSymbolAllKinds) {
		t.Fatalf("kind string branch: %+v", single)
	}
	if list.Type != "array" || list.Items == nil || list.Items.Type != "string" || list.Items.Enum != nil {
		t.Fatalf("kind array branch: %+v", list)
	}
}

// TestCodeSymbolsDocKeepsFullKindUnion: ws/doc shows every one of the 15 kind
// literals and the Array<...> form for kind. (ws/doc derives parameter
// types from the wire schema, whose array branch is a plain string list
// validated server-side, so the array renders as Array<string>.)
func TestCodeSymbolsDocKeepsFullKindUnion(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	s := newWSFlowDocServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "lead", "codex"
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	key, err := s.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Signature  string `json:"signature"`
		Parameters []struct {
			Name        string `json:"name"`
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"parameters"`
	}
	isKind := func(p struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		Description string `json:"description"`
	}) bool {
		return p.Name == "kind" || p.Name == "match_in"
	}
	docJSON(t, s, key, map[string]any{"tool": "fs.grep"}, &detail)
	if slices.ContainsFunc(detail.Parameters, isKind) || strings.Contains(detail.Signature, "kind") {
		t.Fatalf("ws/doc fs.grep still has a symbol param: %+v", detail)
	}
	detail.Parameters, detail.Signature = nil, ""
	docJSON(t, s, key, map[string]any{"tool": "code.symbols"}, &detail)
	i := slices.IndexFunc(detail.Parameters, func(p struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		Description string `json:"description"`
	}) bool {
		return p.Name == "kind"
	})
	if i < 0 {
		t.Fatalf("ws/doc code.symbols has no kind param: %+v", detail)
	}
	kind := detail.Parameters[i]
	for _, k := range fsSymbolAllKinds {
		if !strings.Contains(kind.Type, `"`+k+`"`) {
			t.Fatalf("ws/doc kind type lacks %q: %s", k, kind.Type)
		}
	}
	if !strings.Contains(kind.Type, "Array<") || !strings.Contains(detail.Signature, "Array<") {
		t.Fatalf("ws/doc drops Array<...>: %s / %s", kind.Type, detail.Signature)
	}
	// The full prose survives @wireDesc in ws/doc.
	for _, want := range []string{"possible_call > import > type_ref > ref", "200 candidate files", "[syntactic-call]"} {
		if !strings.Contains(kind.Description, want) {
			t.Fatalf("ws/doc kind prose lacks %q: %s", want, kind.Description)
		}
	}
}

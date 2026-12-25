package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// fsSymbolAllKinds is every fs.grep kind value in declaration order: Group A
// definitions, then Group B usage and Group C lexical zone kinds.
var fsSymbolAllKinds = []string{
	"def", "fn", "method", "type", "const", "var", "macro", "test",
	wscodeindex.KindPossibleCall, wscodeindex.KindImport, wscodeindex.KindTypeRef, wscodeindex.KindRef,
	wscodeindex.KindCode, wscodeindex.KindComment, wscodeindex.KindString,
}

func fsGrepToolDefinition(t *testing.T) map[string]any {
	t.Helper()
	for _, tool := range tools() {
		if tool["name"] == "fs.grep" {
			return tool
		}
	}
	t.Fatal("tools() has no fs.grep")
	return nil
}

// TestFSGrepSchemaKindUnionFitsCap: the fs.grep wire schema lists all 15
// kinds on the single-string branch, keeps the array branch a plain string
// list (validated server-side), and stays within toolSchemaByteCap on the
// ws and wsflow surfaces.
func TestFSGrepSchemaKindUnionFitsCap(t *testing.T) {
	t.Parallel()
	tool := fsGrepToolDefinition(t)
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
		t.Logf("%s fs.grep: %d B", v.label, size)
		if size > toolSchemaByteCap {
			t.Errorf("%s fs.grep schema %d B over the %d B cap", v.label, size, toolSchemaByteCap)
		}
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
	if len(kind.AnyOf) != 2 || kind.Description != "" {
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

// TestFSGrepDocKeepsFullKindUnion: ws/doc shows every one of the 15 kind
// literals and the Array<...> form for kind. (ws/doc derives parameter
// types from the wire schema, whose array branch is a plain string list
// validated server-side, so the array renders as Array<string>.)
func TestFSGrepDocKeepsFullKindUnion(t *testing.T) {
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
	docJSON(t, s, key, map[string]any{"tool": "fs.grep"}, &detail)
	i := slices.IndexFunc(detail.Parameters, func(p struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		Description string `json:"description"`
	}) bool {
		return p.Name == "kind"
	})
	if i < 0 {
		t.Fatalf("ws/doc fs.grep has no kind param: %+v", detail)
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
	// The full prose survives @wireOmit in ws/doc.
	for _, want := range []string{"possible_call > import > type_ref > ref", "200 candidate files", "[syntactic-call]"} {
		if !strings.Contains(kind.Description, want) {
			t.Fatalf("ws/doc kind prose lacks %q: %s", want, kind.Description)
		}
	}
}

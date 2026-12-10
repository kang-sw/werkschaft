package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Captured from the exact implementation base before ReturnShape was added.
// The do entry and brief hash include its later optional trace argument.
// The daemon.ui hashes also include its additive scenery settings section.
// The fs.read hashes also include its additive local-image metadata documentation.
// Filesystem hashes include explicit JSON documentation for direct MCP and ws/do.
// Hashes pin every byte without duplicating the complete catalog and doc output.
type returnDocBaseline struct {
	Brief   string            `json:"brief_sha256"`
	JSON    map[string]string `json:"detail_json_sha256"`
	Text    map[string]string `json:"detail_text_sha256"`
	Returns map[string]string `json:"return_types"`
}

func TestDocReturnShapePreservesExistingSurfaces(t *testing.T) {
	data, err := os.ReadFile("testdata/return-shapes/baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline returnDocBaseline
	if err := json.Unmarshal(data, &baseline); err != nil {
		t.Fatal(err)
	}
	hash := func(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
	if got := hash(RenderBriefCatalog(tools(), BriefCatalogOptions{})); got != baseline.Brief {
		t.Errorf("brief catalog differs from the pre-shape baseline: got %s, want %s", got, baseline.Brief)
	}
	if len(baseline.Returns) != len(toolCatalog) {
		t.Fatal("baseline tool inventory changed")
	}
	shaped := 0
	for _, tool := range tools() {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok {
			t.Fatal(tool["name"])
		}
		if detail.ReturnType != baseline.Returns[detail.Name] {
			t.Errorf("%s ReturnType changed", detail.Name)
		}
		if detail.Name == "mailbox.send" {
			// Attachments later added T0 guidance after the pinned description;
			// check that exact addition while retaining the original byte checks.
			const attachmentDoc = ` Remote sends attach local files with <ws:attach path="..." name="..."/>; held transfers return optional transfer_id and transfer_status fields.`
			var added bool
			detail.Description, added = strings.CutSuffix(detail.Description, attachmentDoc)
			if !added {
				t.Fatal("mailbox.send attachment guidance changed")
			}
		}
		payload := docDetailPayload(detail)
		if detail.ReturnShape == "" {
			if _, present := payload["returns"]; present {
				t.Errorf("%s unexpectedly includes returns", detail.Name)
			}
		} else {
			shaped++
			if payload["returns"] != detail.ReturnShape {
				t.Errorf("%s missing JSON shape", detail.Name)
			}
			delete(payload, "returns")
		}
		if got := hash(catalogLiteral(payload)); got != baseline.JSON[detail.Name] {
			t.Errorf("%s pre-existing JSON fields changed: got %s, want %s", detail.Name, got, baseline.JSON[detail.Name])
		}
		text := formatDocDetail(detail)
		before, section, has := strings.Cut(text, "\n\nReturns")
		if detail.ReturnShape != "" {
			heading := ":\n"
			for _, param := range detail.Parameters {
				if param.Name == "format" {
					heading = " (format: \"json\"):\n"
				}
			}
			if !has || section != heading+detail.ReturnShape {
				t.Errorf("%s wrong Returns section: %q", detail.Name, section)
			}
		} else if has {
			t.Errorf("%s unexpected Returns section", detail.Name)
		}
		if got := hash(before); got != baseline.Text[detail.Name] {
			t.Errorf("%s pre-existing text changed: got %s, want %s", detail.Name, got, baseline.Text[detail.Name])
		}
		// This is the same predicate ws/do uses; ReturnShape must never decide it.
		meta, _ := ToolCatalogMetadata(detail.CanonicalName)
		want := meta.HasFormatParam && baseline.Returns[detail.Name] != "" && baseline.Returns[detail.Name] != "string" && formatSchemaAcceptsJSON(toolInputSchema(detail.CanonicalName))
		if got := shouldAutoInjectJSONFormat(detail.CanonicalName); got != want {
			t.Errorf("%s JSON auto-injection changed", detail.Name)
		}
	}
	if shaped != 89 {
		t.Fatalf("shaped tools=%d want 89", shaped)
	}
}

func TestDocReturnShapeBindings(t *testing.T) {
	files, err := filepath.Glob("toolsot/*.d.ts")
	if err != nil {
		t.Fatal(err)
	}
	goTags, explicitTags := 0, 0
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		goTags += strings.Count(string(b), "@returnsGo ")
		explicitTags += strings.Count(string(b), "@returnShape ")
	}
	if goTags != 63 || explicitTags != 26 {
		t.Fatalf("bindings Go=%d explicit=%d want 63/26", goTags, explicitTags)
	}
	generic := []string{"Record<string, unknown>", "Record<string, unknown>[]", "Record<string, unknown>[] | Record<string, unknown>"}
	for _, entry := range toolCatalog {
		if got, want := entry.ReturnShape != "", slices.Contains(generic, entry.ReturnType); got != want {
			t.Errorf("%s shape coverage=%v want %v", entry.Name, got, want)
		}
	}
}

func TestDocBoardReturnShapeFlattening(t *testing.T) {
	tool, _ := generatedToolDefByName("conv.board")
	detail, _ := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
	for _, field := range []string{"open_ask_ids?", "session_id", "label?", "status", "has_board?"} {
		if !strings.Contains(detail.ReturnShape, field) {
			t.Errorf("board shape missing %s:\n%s", field, detail.ReturnShape)
		}
	}
	base, err := os.ReadFile("testdata/return-shapes/conv-board.txt")
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := strings.Cut(formatDocDetail(detail), "\n\nReturns")
	if before != strings.TrimSpace(string(base)) {
		t.Fatal("board compacted detail changed")
	}
}

func TestDocReturnShapeJSONThroughHandler(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	s := newCallTestServer(t.TempDir())
	defer s.Close()
	for _, name := range []string{"git.status", "doc"} {
		var got map[string]any
		docJSON(t, s, "", map[string]any{"tool": name}, &got)
		meta, _ := ToolCatalogMetadata(name)
		if shape, present := got["returns"]; present != (meta.ReturnShape != "") || present && shape != meta.ReturnShape {
			t.Fatalf("%s returns mismatch: %v", name, shape)
		}
	}
	overview := docList(t, s, "", nil)
	raw, err := json.Marshal(overview)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !reflect.DeepEqual(keys, []string{"count", "filters", "tools"}) {
		t.Fatal(keys)
	}
	for _, entry := range payload["tools"].([]any) {
		if len(entry.(map[string]any)) != 5 {
			t.Fatal("overview field set changed")
		}
	}
}

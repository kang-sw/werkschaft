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

// envRegenReturnShapeBaseline rewrites the return-shape baseline from the
// current catalog and doc surfaces.
const envRegenReturnShapeBaseline = "WS_REGEN_RETURN_SHAPE_BASELINE"

const returnShapeBaselineFixture = "testdata/return-shapes/baseline.json"

const convBoardFixture = "testdata/return-shapes/conv-board.txt"

// regenReturnShapeBaselineHint is the exact regeneration command appended to
// baseline mismatch failures. The baseline pins historical surfaces, so only
// regenerate after verifying the schema/doc diff is intentional; the failure
// messages carry that caution as prose outside the command.
const regenReturnShapeBaselineHint = envRegenReturnShapeBaseline + "=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'"

// regenConvBoardHint is the exact regeneration command appended to the board
// detail mismatch failure; the intentional-review caution stays in the message
// prose, keeping the constant a copy-pasteable shell command.
const regenConvBoardHint = envRegenReturnShapeBaseline + "=1 go test ./internal/mcp -run '^TestDocBoardReturnShapeFlattening$'"

// mailboxSendAttachmentDoc is the T0 guidance that attachments later added
// after mailbox.send's pinned description.
const mailboxSendAttachmentDoc = ` Remote sends attach local files (from the worktree, session inbox, review/report/prompt artifact folders, or an existing outbox/ folder in the session scratchpad) with <ws:attach path="..." name="..."/>; held transfers return optional transfer_id and transfer_status fields.`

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
	t.Parallel()

	hash := func(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
	if os.Getenv(envRegenReturnShapeBaseline) == "1" {
		raw, err := json.MarshalIndent(liveReturnDocBaseline(t, hash), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(returnShapeBaselineFixture, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("regenerated %s from the live catalog and doc surfaces", returnShapeBaselineFixture)
		return
	}
	data, err := os.ReadFile(returnShapeBaselineFixture)
	if err != nil {
		t.Fatalf("%v (regenerate with %s after verifying the schema/doc diff is intentional)", err, regenReturnShapeBaselineHint)
	}
	var baseline returnDocBaseline
	if err := json.Unmarshal(data, &baseline); err != nil {
		t.Fatal(err)
	}
	if got := hash(RenderBriefCatalog(tools(), BriefCatalogOptions{})); got != baseline.Brief {
		t.Errorf("brief catalog differs from the pre-shape baseline: got %s, want %s\nregenerate with %s after verifying the schema/doc diff is intentional", got, baseline.Brief, regenReturnShapeBaselineHint)
	}
	if len(baseline.Returns) != len(toolCatalog) {
		t.Fatalf("baseline tool inventory changed\nregenerate with %s after verifying the schema/doc diff is intentional", regenReturnShapeBaselineHint)
	}
	shaped := 0
	for _, tool := range tools() {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok {
			t.Fatal(tool["name"])
		}
		if detail.ReturnType != baseline.Returns[detail.Name] {
			t.Errorf("%s ReturnType changed\nregenerate with %s after verifying the schema/doc diff is intentional", detail.Name, regenReturnShapeBaselineHint)
		}
		if detail.Name == "mailbox.send" {
			// Attachments later added T0 guidance after the pinned description;
			// check that exact addition while retaining the original byte checks.
			var added bool
			detail.Description, added = strings.CutSuffix(detail.Description, mailboxSendAttachmentDoc)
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
			t.Errorf("%s pre-existing JSON fields changed: got %s, want %s\nregenerate with %s after verifying the schema/doc diff is intentional", detail.Name, got, baseline.JSON[detail.Name], regenReturnShapeBaselineHint)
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
			t.Errorf("%s pre-existing text changed: got %s, want %s\nregenerate with %s after verifying the schema/doc diff is intentional", detail.Name, got, baseline.Text[detail.Name], regenReturnShapeBaselineHint)
		}
		// This is the same predicate ws/do uses; ReturnShape must never decide it.
		meta, _ := ToolCatalogMetadata(detail.CanonicalName)
		objectReturn := baseline.Returns[detail.Name] != "" && baseline.Returns[detail.Name] != "string"
		want := meta.HasFormatParam && objectReturn && formatSchemaAcceptsJSON(toolInputSchema(detail.CanonicalName))
		if detail.CanonicalName == "compact" {
			// compact hides format (zero-arg lever) but keeps it as a T0 alias.
			want = objectReturn
		}
		if got := shouldAutoInjectJSONFormat(detail.CanonicalName); got != want {
			t.Errorf("%s JSON auto-injection changed", detail.Name)
		}
	}
	if shaped != 107 {
		t.Fatalf("shaped tools=%d want 107", shaped)
	}
}

// liveReturnDocBaseline rebuilds the pinned baseline from the current catalog
// and doc surfaces, using the same helpers the parity test compares with.
func liveReturnDocBaseline(t *testing.T, hash func(string) string) returnDocBaseline {
	t.Helper()
	baseline := returnDocBaseline{
		Brief:   hash(RenderBriefCatalog(tools(), BriefCatalogOptions{})),
		JSON:    map[string]string{},
		Text:    map[string]string{},
		Returns: map[string]string{},
	}
	for _, tool := range tools() {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok {
			t.Fatal(tool["name"])
		}
		baseline.Returns[detail.Name] = detail.ReturnType
		if detail.Name == "mailbox.send" {
			// The baseline predates the attachment guidance; cut the exact
			// addition so the rebuilt hashes keep the original byte checks.
			var added bool
			detail.Description, added = strings.CutSuffix(detail.Description, mailboxSendAttachmentDoc)
			if !added {
				t.Fatal("mailbox.send attachment guidance changed")
			}
		}
		payload := docDetailPayload(detail)
		if detail.ReturnShape != "" {
			delete(payload, "returns")
		}
		baseline.JSON[detail.Name] = hash(catalogLiteral(payload))
		before, _, _ := strings.Cut(formatDocDetail(detail), "\n\nReturns")
		baseline.Text[detail.Name] = hash(before)
	}
	return baseline
}

func returnShapeCoveragePolicy(entry ToolCatalogEntry) (allowed, required bool) {
	generic := []string{"Record<string, unknown>", "Record<string, unknown>[]", "Record<string, unknown>[] | Record<string, unknown>"}
	if slices.Contains(generic, entry.ReturnType) {
		return true, true
	}
	if entry.ReturnType == "string" && entry.HasFormatParam {
		return true, false
	}
	return false, false
}

func TestDocReturnShapeBindings(t *testing.T) {
	t.Parallel()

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
	if goTags != 67 || explicitTags != 40 {
		t.Fatalf("bindings Go=%d explicit=%d want 67/40", goTags, explicitTags)
	}
	for _, entry := range toolCatalog {
		allowed, required := returnShapeCoveragePolicy(entry)
		hasShape := entry.ReturnShape != ""
		if required && !hasShape {
			t.Errorf("%s generic return %q is missing ReturnShape", entry.Name, entry.ReturnType)
		}
		if !allowed && hasShape {
			t.Errorf("%s return %q (HasFormatParam=%v) unexpectedly carries ReturnShape", entry.Name, entry.ReturnType, entry.HasFormatParam)
		}
		if entry.ReturnType == "string" && entry.HasFormatParam && shouldAutoInjectJSONFormat(entry.Name) {
			t.Errorf("%s string-return tool with format param must not auto-inject JSON format", entry.Name)
		}
	}
	// Verify the relaxed policy directly for synthetic entries: string + format
	// may carry a ReturnShape, while string without format or concrete objects may not.
	for _, tc := range []struct {
		name         string
		entry        ToolCatalogEntry
		wantAllowed  bool
		wantRequired bool
	}{
		{"generic", ToolCatalogEntry{ReturnType: "Record<string, unknown>"}, true, true},
		{"string-with-format", ToolCatalogEntry{ReturnType: "string", HasFormatParam: true}, true, false},
		{"string-without-format", ToolCatalogEntry{ReturnType: "string", HasFormatParam: false}, false, false},
		{"concrete-object", ToolCatalogEntry{ReturnType: "{ ok: boolean }", HasFormatParam: true}, false, false},
	} {
		allowed, required := returnShapeCoveragePolicy(tc.entry)
		if allowed != tc.wantAllowed || required != tc.wantRequired {
			t.Errorf("%s: got allowed=%v required=%v, want %v/%v", tc.name, allowed, required, tc.wantAllowed, tc.wantRequired)
		}
	}
}

func TestDocBoardReturnShapeFlattening(t *testing.T) {
	t.Parallel()

	tool, _ := generatedToolDefByName("conv.board")
	detail, _ := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
	before, _, _ := strings.Cut(formatDocDetail(detail), "\n\nReturns")
	if os.Getenv(envRegenReturnShapeBaseline) == "1" {
		if err := os.WriteFile(convBoardFixture, []byte(before+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("regenerated %s from the live conv.board doc detail", convBoardFixture)
		return
	}
	for _, field := range []string{"open_ask_ids?", "session_id", "label?", "status", "has_board?"} {
		if !strings.Contains(detail.ReturnShape, field) {
			t.Errorf("board shape missing %s:\n%s", field, detail.ReturnShape)
		}
	}
	base, err := os.ReadFile(convBoardFixture)
	if err != nil {
		t.Fatal(err)
	}
	if before != strings.TrimSpace(string(base)) {
		t.Fatalf("board compacted detail changed\nregenerate with %s after verifying the diff is intentional", regenConvBoardHint)
	}
}

func TestDocReturnShapeJSONThroughHandler(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	s := newWSFlowDocServer(t.TempDir())
	defer s.Close()
	for _, name := range []string{"git.status", "doc", "do"} {
		var got map[string]any
		docJSON(t, s, "", map[string]any{"tool": name}, &got)
		meta, _ := ToolCatalogMetadata(name)
		if shape, present := got["returns"]; present != (meta.ReturnShape != "") || present && shape != meta.ReturnShape {
			t.Fatalf("%s returns mismatch: %v", name, shape)
		}
	}
	meta, _ := ToolCatalogMetadata("doc")
	for _, fragment := range []string{"count: number", "tools: {", "parameters: {", "returns?: string", "| { description: string }"} {
		if !strings.Contains(meta.ReturnShape, fragment) {
			t.Errorf("doc JSON union missing %q", fragment)
		}
	}
	var payload map[string]any
	docJSON(t, s, "", nil, &payload)
	if len(payload["tools"].([]any)) == 0 {
		t.Fatal("empty overview")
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

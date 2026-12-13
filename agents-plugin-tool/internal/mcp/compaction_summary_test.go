package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestCompactionSummaryStageLoadsSchemaAndRouting(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	var baseline wsagent.SupervisorStage
	for _, name := range []string{"ws", "wsflow"} {
		root, err := wsrsrc.PackageResources(name)
		if err != nil {
			t.Fatal(err)
		}
		st, err := supervisorStageFrom(root, wsagent.CompactionSummaryRole)
		if err != nil {
			t.Fatal(err)
		}
		if st.Role != wsagent.CompactionSummaryRole || st.Size != "medium" || strings.HasPrefix(st.SystemPrompt, "---") {
			t.Fatalf("stage = %+v", st)
		}
		if !strings.Contains(st.SystemPrompt, "Write the summary in English regardless of the transcript language.") {
			t.Fatal("loaded off-loop prompt must require English summaries even for non-English transcripts")
		}
		if name == "ws" {
			baseline = st
		} else if !reflect.DeepEqual(st, baseline) {
			t.Fatal("package summary stages differ")
		}
		pb, err := wsrsrc.LoadFS(root, wsagent.CompactionSummaryRole, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if pb.Meta.Kind != wsrsrc.KindInternal || pb.Meta.TierParent != "" || pb.Meta.Delegates {
			t.Fatalf("meta = %+v", pb.Meta)
		}
		var schema struct {
			Type       string   `json:"type"`
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type     string `json:"type"`
				MaxItems int    `json:"maxItems"`
				Items    struct {
					Type string `json:"type"`
				} `json:"items"`
			} `json:"properties"`
			AdditionalProperties bool `json:"additionalProperties"`
		}
		if err := json.Unmarshal(st.Schema, &schema); err != nil {
			t.Fatal(err)
		}
		fields := wscompact.ProseFields()
		if schema.Type != "object" || len(schema.Required) != 0 || len(schema.Properties) != len(fields)+1 || schema.AdditionalProperties {
			t.Fatalf("schema = %+v", schema)
		}
		for _, f := range fields {
			if schema.Properties[f.Key].Type != "string" {
				t.Fatalf("missing prose field %s", f.Key)
			}
		}
		if p := schema.Properties["reread"]; p.Type != "array" || p.MaxItems != 12 || p.Items.Type != "string" {
			t.Fatal(p)
		}
		roles, err := wsrsrc.TierRoles(root)
		if err != nil {
			t.Fatal(err)
		}
		var role wsconfig.TierRole
		for _, r := range roles {
			if r.Role == wsagent.CompactionSummaryRole {
				role = wsconfig.TierRole{Name: r.Role, Size: r.Size, Parent: r.Parent}
			}
		}
		graph := wsconfig.NewTierGraph([]wsconfig.TierRole{role}, wsconfig.TierRouting{}, nil, []string{"codex"})
		route, err := graph.Resolve("compaction-summary:medium", "codex")
		if err != nil || route.Size != "medium" || route.Harness != "codex" {
			t.Fatalf("default route = %+v %v", route, err)
		}
		graph = wsconfig.NewTierGraph([]wsconfig.TierRole{role}, wsconfig.TierRouting{Nodes: map[string]map[string]string{"compaction-summary": {"*": "codex.small"}}}, nil, []string{"codex"})
		route, err = graph.Resolve("compaction-summary:medium", "codex")
		if err != nil || route.Size != "small" {
			t.Fatalf("override route = %+v %v", route, err)
		}
	}
	got, err := PackagedCompactionSummaryStage()
	if err != nil || !reflect.DeepEqual(got, baseline) {
		t.Fatalf("packaged = %+v %v", got, err)
	}
	// Source copy is part of the same generated manifest contract (agents-plugin/ retired on track/0.55).
	for _, dir := range []string{"agents-plugin-wsflow"} {
		st, err := supervisorStageFrom(os.DirFS(filepath.Join("..", "..", "..", dir, "rsrc")), wsagent.CompactionSummaryRole)
		if err != nil || !reflect.DeepEqual(st, baseline) {
			t.Fatalf("%s source = %+v %v", dir, st, err)
		}
	}
}

func TestCompactionSummaryResourceIsInternal(t *testing.T) {
	useLeadProfile(t)
	t.Setenv(envNamespace, "ws")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	s := newTestServerWithHarness(t, "codex")
	for i, tool := range []string{"playbook.read", "playbook.render"} {
		resp := callToolOnce(t, s, i+1, tool, map[string]any{"name": wsagent.CompactionSummaryRole})
		if !strings.Contains(resp, `"isError":true`) || strings.Contains(resp, "additionalProperties") {
			t.Fatalf("internal role served by %s: %s", tool, resp)
		}
	}
}

func TestCompactionSummaryAndManualPromptsDetailedContinuity(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	root, err := wsrsrc.PackageResources("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	st, err := supervisorStageFrom(root, wsagent.CompactionSummaryRole)
	if err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "compaction-summary", "compaction-summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		label, text string
	}{
		{"packaged compaction-summary", st.SystemPrompt},
		{"source compaction-summary.md", string(srcBytes)},
	} {
		normalized := strings.Join(strings.Fields(sample.text), " ")
		lower := strings.ToLower(normalized)
		for _, banned := range []string{"2,048", "2048", "32,768", "32768", "briefly"} {
			if strings.Contains(lower, banned) {
				t.Fatalf("%s contains banned brevity/cap token %q:\n%s", sample.label, banned, sample.text)
			}
		}
		for _, want := range []string{
			"detailed, thorough continuity prose",
			"exact file paths",
			"symbol anchors",
			"commit hashes",
			"ticket stems",
			"agent IDs",
			"settled decisions with their rationale",
			"verification status",
			"Write the summary in English regardless of the transcript language.",
			"Omit a prose field when there is no new evidence for it",
			"do not call tools",
		} {
			if !strings.Contains(normalized, want) {
				t.Fatalf("%s missing %q:\n%s", sample.label, want, sample.text)
			}
		}
	}

	manualBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "lead-workflow-manual", "lead-workflow-manual.md"))
	if err != nil {
		t.Fatal(err)
	}
	var agendaLine string
	for _, line := range strings.Split(string(manualBytes), "\n") {
		if strings.HasPrefix(line, "- **Agenda (`agenda.set`):**") {
			agendaLine = line
			break
		}
	}
	if agendaLine == "" {
		t.Fatal("lead-workflow-manual.md missing Agenda bullet")
	}
	for _, banned := range []string{"briefly", "compact live"} {
		if strings.Contains(strings.ToLower(agendaLine), banned) {
			t.Fatalf("Agenda bullet still has brevity framing %q: %s", banned, agendaLine)
		}
	}
	if !strings.Contains(agendaLine, "agenda.clear") || !strings.Contains(agendaLine, "detail") {
		t.Fatalf("Agenda bullet missing detail/clear guidance: %s", agendaLine)
	}
}

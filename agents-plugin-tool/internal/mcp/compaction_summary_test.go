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

package wsagent

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompanionWorkBrainLeadInstructionsAndCompaction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workRec := Record{
		WSKey:                 "brain-ws-key",
		Backend:               BackendClaude,
		Lead:                  true,
		CompanionRole:         companionRoleWork,
		CompanionSystemPrompt: "## Companion Brain Role\nPersona voice: Aria.",
	}
	path, err := composeLeadInstructions(dir, workRec, "# Full Lead Workflow Manual\nFollow tickets.", "Use ws/agent.spawn.", true)
	if err != nil {
		t.Fatalf("composeLeadInstructions: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read instructions.md: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		"brain-ws-key",
		"Use ws/agent.spawn.",
		"# Full Lead Workflow Manual",
		"## Companion Brain Role",
		"Persona voice: Aria.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("companion-work instructions.md missing %q:\n%s", want, text)
		}
	}

	combined := combineLeadManualAndAddendum("# Full Lead Workflow Manual", "## Companion Brain Role")
	if !strings.Contains(combined, "# Full Lead Workflow Manual") || !strings.Contains(combined, "## Companion Brain Role") {
		t.Fatalf("combineLeadManualAndAddendum = %q", combined)
	}
	if got := combineLeadManualAndAddendum("", "addendum only"); got != "addendum only" {
		t.Fatalf("combineLeadManualAndAddendum empty manual = %q", got)
	}
	if got := combineLeadManualAndAddendum("manual only", ""); got != "manual only" {
		t.Fatalf("combineLeadManualAndAddendum empty addendum = %q", got)
	}

	// companion-work receives normal Full Lead compaction nudges and state instructions
	// (unlike companion-body, which has no ws/compact tool).
	root := t.TempDir()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: root}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.lead_advisory", "110k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{
		Config:   cfg,
		Keys:     compactionRootKeys{root: root},
		Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}},
	})
	c := &conv{r: r, rec: Record{Root: root, WSKey: "brain-key", Backend: BackendClaude, Lead: true, CompanionRole: companionRoleWork}}
	c.loadCompaction()
	v := int64(150_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &v, Window: 1_000_000}})
	c.compactIdle()
	if c.compactNudge.text == "" {
		t.Fatalf("companion-work Brain unexpectedly suppressed ws/compact advisory")
	}
	if got := c.compactionStateInstruction(); got == "" {
		t.Fatalf("companion-work Brain compactionStateInstruction = empty, want lead guidance")
	}
}

func TestLeadViewSyntaxInstructions(t *testing.T) {
	t.Parallel()
	convention, err := wsdoc.ReadConvention("ws-view")
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		for _, whiteboard := range []bool{false, true} {
			for _, role := range []string{"", companionRoleWork, "companion-body"} {
				t.Run(backend+"/"+role+fmt.Sprint(whiteboard), func(t *testing.T) {
					rec := Record{WSKey: "key", Lead: true, Backend: backend, WhiteboardOnly: whiteboard, CompanionRole: role}
					path, err := composeLeadInstructions(t.TempDir(), rec, "# Manual", "", backend == BackendAgy)
					if err != nil {
						t.Fatal(err)
					}
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					text := string(raw)
					full := strings.Count(text, strings.TrimSpace(convention))
					wantFull := 0
					if whiteboard && role == "" {
						wantFull = 1
					}
					if strings.Contains(text, "xml recipe") || strings.Contains(text, "# View recipes") {
						t.Fatal("lead instructions leaked ws-view-recipes text")
					}
					if full != wantFull {
						t.Fatalf("full convention count = %d, want %d", full, wantFull)
					}
					compact := strings.Contains(text, "only for advanced tags or state expressions")
					if compact != (!whiteboard && role != companionRoleWork) {
						t.Fatalf("compact guide presence = %v", compact)
					}
					if compact {
						for _, want := range []string{"column 0", "<wb:raw>", "<v:article>", "<v:beat num=", "<v:lead>", "<v:compare>", "<v:deep>", "<v:mermaid>", `<v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart>`, "data.values", "Markdown is enabled"} {
							if !strings.Contains(text, want) {
								t.Fatalf("missing syntax %q", want)
							}
						}
					}
					if strings.Contains(text, "before authoring one") {
						t.Fatal("mandatory convention read gate remains")
					}
				})
			}
		}
	}
}

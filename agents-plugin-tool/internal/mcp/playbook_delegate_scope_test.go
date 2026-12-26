package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestSelectDelegateScopeBlocks(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{
		"intro",
		leafOnlyStart, "leaf line", leafOnlyEnd,
		"  " + delegateScopeStart, "scope line", "", delegateScopeEnd,
		"outro",
	}, "\n")
	for _, tc := range []struct {
		delegating bool
		want       string
	}{
		{false, "intro\nleaf line\noutro"},
		{true, "intro\nscope line\n\noutro"},
	} {
		got, err := selectDelegateScopeBlocks(body, tc.delegating)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("delegating=%v = %q, want %q", tc.delegating, got, tc.want)
		}
	}
	if got, err := selectDelegateScopeBlocks("plain\n", true); err != nil || got != "plain\n" {
		t.Errorf("unmarked body = %q, %v", got, err)
	}
	for name, bad := range map[string]string{
		"nested":       delegateScopeStart + "\n" + leafOnlyStart + "\n" + leafOnlyEnd + "\n" + delegateScopeEnd,
		"stray-end":    "x\n" + delegateScopeEnd,
		"crossed-end":  leafOnlyStart + "\n" + delegateScopeEnd,
		"unterminated": delegateScopeStart + "\nx",
	} {
		if _, err := selectDelegateScopeBlocks(bad, false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Every deterministic leaf condition in delegateScopeMarker renders without
// the scoped marker; only a lead-spawned, daemon-delegated medium+ render
// of the declaring playbook carries it.
func TestExploreDelegateScopeMarkerConditions(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	s := f.server
	meta := wsrsrc.PlaybookMeta{DelegateScope: &wsrsrc.DelegateScope{MinTier: "medium", Target: wsagent.ExploreDelegateTarget}}
	lead := []*inlinePlaybookRender{{}}
	if got := s.delegateScopeMarker(meta, "explore", "medium", "", false, true, lead); got != wsagent.PlaybookExploreDelegateScopeMarker {
		t.Fatalf("lead medium render marker = %q", got)
	}
	if got := s.delegateScopeMarker(meta, "explore", "xlarge", "", false, true, []*inlinePlaybookRender{{callerPlaybook: "implement"}}); got == "" {
		t.Fatal("non-explore holder caller lost the scope")
	}
	delegates := meta
	delegates.Delegates = true
	other := meta
	other.DelegateScope = &wsrsrc.DelegateScope{MinTier: "medium", Target: "explore:medium"}
	for name, got := range map[string]string{
		"no-scope":       s.delegateScopeMarker(wsrsrc.PlaybookMeta{}, "explore", "large", "", false, true, lead),
		"delegates-true": s.delegateScopeMarker(delegates, "explore", "large", "", false, true, lead),
		"small":          s.delegateScopeMarker(meta, "explore", "small", "", false, true, lead),
		"unknown-size":   s.delegateScopeMarker(meta, "explore", "", "", false, true, lead),
		"self-executed":  s.delegateScopeMarker(meta, "explore", "large", "", true, true, lead),
		"no-daemon":      s.delegateScopeMarker(meta, "explore", "large", "", false, false, lead),
		"other-stem":     s.delegateScopeMarker(meta, "implement", "large", "", false, true, lead),
		"other-target":   s.delegateScopeMarker(other, "explore", "large", "", false, true, lead),
		"explore-caller": s.delegateScopeMarker(meta, "explore", "large", "", false, true, []*inlinePlaybookRender{{callerPlaybook: "explore"}}),
	} {
		if got != "" {
			t.Errorf("%s: marker = %q", name, got)
		}
	}
}

// legacyRunnerWSTools is the no-delegates strip of runners that predate the
// scoped marker: the legacy line alone removes all three spawn tools.
func legacyRunnerWSTools(tools []string, system string) []string {
	if !slices.Contains(strings.Split(system, "\n"), wsagent.PlaybookNoDelegatesMarker) {
		return tools
	}
	return slices.DeleteFunc(append([]string{"agent.spawn", wsagent.AgentSpawnPlaybookTool, wsagent.AgentSpawnBatchTool}, tools...), func(name string) bool {
		return name == "agent.spawn" || name == wsagent.AgentSpawnPlaybookTool || name == "agent.spawn_batch"
	})
}

func TestExploreDelegateScopeInlineRender(t *testing.T) {
	useResourceFixture(t, shippedRsrcRootForTest())
	for _, tc := range []struct {
		spec       string
		delegating bool
	}{
		{"explore", false},
		{"explore:small", false},
		{"explore:medium", true},
		{"explore:large", true},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) { opts.Keys = NewAgentKeyStore() })
			address := spawnMailboxChild(t, f, spawnPlaybookTool, map[string]any{"playbook": tc.spec, "authority": "read-only"})
			spec, _, body := mailboxChildStart(t, f, address, "explore")
			lines := strings.Split(body, "\n")
			legacy := slices.Index(lines, wsagent.PlaybookNoDelegatesMarker)
			scoped := slices.Index(lines, wsagent.PlaybookExploreDelegateScopeMarker)
			if legacy < 0 {
				t.Fatal("render lost the legacy no-delegates marker")
			}
			if (scoped >= 0) != tc.delegating || tc.delegating && scoped != legacy+1 {
				t.Fatalf("scoped marker at %d (legacy at %d), delegating=%v", scoped, legacy, tc.delegating)
			}
			for text, want := range map[string]bool{
				"## Helper delegation":          tc.delegating,
				"`waiting:`":                    tc.delegating,
				"or delegate work.":             !tc.delegating,
				`playbook: "explore:small"`:     tc.delegating,
				"Complete the task in one turn": !tc.delegating,
				"<!-- ws:delegate-scope":        false,
				"<!-- ws:leaf-only":             false,
			} {
				if strings.Contains(body, text) != want {
					t.Errorf("body contains %q = %v, want %v", text, !want, want)
				}
			}
			// Downgrade: the pre-scope runner's predicate, applied verbatim to
			// this saved prompt, strips every spawn tool.
			if old := legacyRunnerWSTools(spec.Profile.WSTools, body); slices.Contains(old, "agent.spawn") ||
				slices.Contains(old, wsagent.AgentSpawnPlaybookTool) || slices.Contains(old, wsagent.AgentSpawnBatchTool) {
				t.Errorf("legacy-only matching kept a spawn tool: %v", old)
			}
			allowed := strings.Split(spec.WSMCP.Env[wsagent.EnvAllowedTools], ",")
			for _, tools := range [][]string{spec.Profile.WSTools, allowed} {
				if slices.Contains(tools, "agent.spawn") || slices.Contains(tools, wsagent.AgentSpawnBatchTool) {
					t.Errorf("explore kept agent.spawn or agent.spawn_batch: %v", tools)
				}
				if slices.Contains(tools, wsagent.AgentSpawnPlaybookTool) != tc.delegating {
					t.Errorf("%s present = %v, want %v", wsagent.AgentSpawnPlaybookTool, !tc.delegating, tc.delegating)
				}
			}
		})
	}
}

package mcp

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// prepareChainOptions is a config with distinct small and medium slots on two
// harnesses.
func prepareChainOptions(t *testing.T) wsconfig.Options {
	t.Helper()
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	setPrepareSlots(t, opts)
	return opts
}

func setPrepareSlots(t *testing.T, opts wsconfig.Options) {
	t.Helper()
	for _, harness := range []string{"claude", "codex"} {
		for _, size := range []string{"small", "medium"} {
			value := wsconfig.AgentTier{Backend: harness, Model: harness + "-" + size, Effort: "low"}
			if _, err := wsconfig.SetAgentTierValue(opts, true, size, harness, value); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func resolvePrepareChainFor(t *testing.T, opts wsconfig.Options, ctx wsconfig.TierContext, self *PrepareCandidate) PrepareChainResult {
	t.Helper()
	got, err := ResolvePrepareChain(opts, nil, "", wsagent.TierRolesFromPlaybooks(nil), nil, ctx, self)
	if err != nil {
		t.Fatalf("ResolvePrepareChain: %v (warnings %q)", err, got.Warnings)
	}
	return got
}

// chainSteps renders each candidate as "step backend/model/effort".
func chainSteps(result PrepareChainResult) []string {
	var out []string
	for _, c := range result.Candidates {
		out = append(out, c.Step+" "+c.Backend+"/"+c.Model+"/"+c.Effort)
	}
	return out
}

func expectChain(t *testing.T, got PrepareChainResult, want ...string) {
	t.Helper()
	if steps := chainSteps(got); !slices.Equal(steps, want) {
		t.Fatalf("chain =\n%s\nwant\n%s\nwarnings %q", strings.Join(steps, "\n"), strings.Join(want, "\n"), got.Warnings)
	}
}

func expectWarnings(t *testing.T, got []string, prefixes ...string) {
	t.Helper()
	if len(got) != len(prefixes) {
		t.Fatalf("warnings = %q, want prefixes %q", got, prefixes)
	}
	for i, prefix := range prefixes {
		if !strings.HasPrefix(got[i], prefix) {
			t.Fatalf("warning %d = %q, want prefix %q", i, got[i], prefix)
		}
	}
}

func TestResolvePrepareChainUnsetDeduplicates(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	small, medium := "prepare:small claude/claude-small/low", "prepare:medium claude/claude-medium/low"
	for _, tc := range []struct {
		name string
		self *PrepareCandidate
		want []string
	}{
		{"distinct caller", &PrepareCandidate{Backend: "claude", Model: "claude-big", Effort: "high"}, []string{small, medium, "caller_self claude/claude-big/high"}},
		{"other effort is distinct", &PrepareCandidate{Backend: "claude", Model: "claude-small", Effort: "high"}, []string{small, medium, "caller_self claude/claude-small/high"}},
		{"caller on small", &PrepareCandidate{Backend: "claude", Model: "claude-small", Effort: "low"}, []string{small, medium}},
		{"caller on medium", &PrepareCandidate{Backend: "claude", Model: "claude-medium", Effort: "low"}, []string{small, medium}},
		{"no caller binding", nil, []string{small, medium}},
	} {
		got := resolvePrepareChainFor(t, opts, wsconfig.TierContext{CallerHarness: "claude"}, tc.self)
		t.Log(tc.name)
		expectChain(t, got, tc.want...)
		expectWarnings(t, got.Warnings)
	}
}

// An external client without a detected harness gets the default bucket's
// bindings, as config.resolve_agent does.
func TestResolvePrepareChainUnknownCallerHarness(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	var want []string
	for _, size := range []string{"small", "medium"} {
		backend, model, effort, _, err := wsconfig.ResolveAgentTierForHarness(opts, size, "")
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, "prepare:"+size+" "+backend+"/"+model+"/"+effort)
	}
	got := resolvePrepareChainFor(t, opts, wsconfig.TierContext{}, nil)
	expectChain(t, got, want...)
	expectWarnings(t, got.Warnings)
}

// A project bare route moves the unset prepare slots, and a launch bundle
// moves @caller, so neither pair is a duplicate of the other.
func TestResolvePrepareChainDistinctBareRouteAndLaunchBundle(t *testing.T) {
	t.Parallel()
	bare := prepareChainOptions(t)
	setTierRoutingStored(t, bare, wsconfig.ScopeProject, `{"bare":{"small":"codex.small","medium":"codex.medium"}}`)
	expectChain(t, resolvePrepareChainFor(t, bare, wsconfig.TierContext{CallerHarness: "claude"}, nil),
		"prepare:small codex/codex-small/low", "prepare:medium codex/codex-medium/low",
		"@caller.small claude/claude-small/low", "@caller.medium claude/claude-medium/low")

	bundled := prepareChainOptions(t)
	setTierRoutingStored(t, bundled, wsconfig.ScopeGlobal, `{"bundles":{"fast":{"harness":"codex","model":"codex-fast","effort":"high"}}}`)
	got := resolvePrepareChainFor(t, bundled, wsconfig.TierContext{CallerHarness: "claude", CallerBundle: "fast"}, nil)
	expectChain(t, got, "prepare:small claude/claude-small/low", "prepare:medium claude/claude-medium/low",
		"@caller.small codex/codex-fast/high")
	if c := got.Candidates[2]; c.Bundle != "fast" || !strings.Contains(c.Trace, "fast [@caller]") {
		t.Fatalf("bundle candidate = %+v", c)
	}
}

func TestResolvePrepareChainMultiSlotFullChain(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"nodes":{"prepare":{"small":"codex.small","medium":"quick"}},"bundles":{"quick":{"harness":"agy","model":"agy-quick"}}}`)
	got := resolvePrepareChainFor(t, opts, wsconfig.TierContext{CallerHarness: "claude"}, &PrepareCandidate{Backend: "claude", Model: "claude-big"})
	expectChain(t, got, "prepare:small codex/codex-small/low", "prepare:medium agy/agy-quick/",
		"@caller.small claude/claude-small/low", "@caller.medium claude/claude-medium/low", "caller_self claude/claude-big/")
	expectWarnings(t, got.Warnings)
}

func TestResolvePrepareChainSingleBundleTarget(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"nodes":{"prepare":{"*":"quick"}},"bundles":{"quick":{"harness":"codex","model":"codex-quick"}}}`)
	got := resolvePrepareChainFor(t, opts, wsconfig.TierContext{CallerHarness: "claude"}, &PrepareCandidate{Backend: "claude", Model: "claude-big"})
	expectChain(t, got, "prepare:small codex/codex-quick/", "@caller.small claude/claude-small/low",
		"@caller.medium claude/claude-medium/low", "caller_self claude/claude-big/")
}

func TestResolvePrepareChainSkipsUnusableSteps(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"nodes":{"prepare":{"small":"codex.small"}}}`)
	disabledHarnessMiniSetPolicy(t, opts, "codex")
	ctx := wsconfig.TierContext{CallerHarness: "claude"}
	got := resolvePrepareChainFor(t, opts, ctx, &PrepareCandidate{Backend: "codex", Model: "codex-big"})
	expectChain(t, got, "prepare:medium claude/claude-medium/low", "@caller.small claude/claude-small/low")
	expectWarnings(t, got.Warnings, "prepare.candidate_skipped step=prepare:small reason=disabled_harness:",
		"prepare.candidate_skipped step=caller_self reason=disabled_harness:")

	for _, self := range []PrepareCandidate{{Backend: "nope", Model: "m"}, {Backend: "claude"}} {
		got = resolvePrepareChainFor(t, opts, ctx, &self)
		if len(got.Candidates) != 2 {
			t.Fatalf("invalid caller %+v joined the chain: %q", self, chainSteps(got))
		}
		expectWarnings(t, got.Warnings, "prepare.candidate_skipped step=prepare:small", "prepare.candidate_skipped step=caller_self reason=unresolved:")
	}

	disabledHarnessMiniSetPolicy(t, opts, "codex,claude")
	none, err := ResolvePrepareChain(opts, nil, "", wsagent.TierRolesFromPlaybooks(nil), nil, ctx, nil)
	if !errors.Is(err, ErrNoPrepareCandidate) || len(none.Candidates) != 0 || len(none.Warnings) != 4 {
		t.Fatalf("all disabled = %+v, %v", none, err)
	}
}

// prepareSessionValues is a session store holding values past the write check.
type prepareSessionValues map[string]string

func (v prepareSessionValues) GetOverride(_, key string) (string, bool) {
	value, ok := v[key]
	return value, ok
}

func TestResolvePrepareForbiddenScopeWarnings(t *testing.T) {
	t.Parallel()
	opts := prepareChainOptions(t)
	mustWrite(t, opts.RepoRoot, ".ws-workflow/config.json", `{"schema_version":1,"overrides":{"prepare.mode":"enforce","prepare.timeout_sec":"300"}}`)
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), prepareSessionValues{wsconfig.ItemPrepareTimeoutSec: "400"}, nil)
	if mode, err := resolver.Get("s1", wsconfig.ItemPrepareMode); err != nil || mode.Value != "off" {
		t.Fatalf("prepare.mode = %+v, %v; want the builtin", mode, err)
	}
	timeoutWarnings := []string{"prepare.forbidden_scope key=prepare.timeout_sec scope=session:", "prepare.forbidden_scope key=prepare.timeout_sec scope=repo:"}
	got, err := ResolvePrepareChain(opts, &resolver, "s1", wsagent.TierRolesFromPlaybooks(nil), nil, wsconfig.TierContext{CallerHarness: "claude"}, nil)
	if err != nil || len(got.Candidates) != 2 {
		t.Fatalf("chain = %+v, %v", got, err)
	}
	expectWarnings(t, got.Warnings, append([]string{"prepare.forbidden_scope key=prepare.mode scope=repo:"}, timeoutWarnings...)...)

	timeout, warnings, err := ResolvePrepareTimeout(&resolver, "s1")
	if err != nil || timeout != DefaultPrepareTimeout {
		t.Fatalf("timeout = %s, %v; want the default", timeout, err)
	}
	expectWarnings(t, warnings, timeoutWarnings...)
}

func TestResolvePrepareTimeoutValues(t *testing.T) {
	t.Parallel()
	if *prepareTimeoutSecKey.Minimum != int64(MinPrepareTimeout/time.Second) || *prepareTimeoutSecKey.Maximum != int64(MaxPrepareTimeout/time.Second) ||
		prepareTimeoutSecKey.DefaultValue != int64(DefaultPrepareTimeout/time.Second) {
		t.Fatal("the prepare.timeout_sec setting and the prepare timeout constants disagree")
	}
	if got, warnings, err := ResolvePrepareTimeout(nil, ""); got != DefaultPrepareTimeout || warnings != nil || err != nil {
		t.Fatalf("no resolver = %s, %q, %v", got, warnings, err)
	}
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	for _, defaults := range []map[string]string{nil, builtinConfigDefaults()} {
		resolver := wsconfig.NewResolver(opts, defaults, nil, nil)
		if got, warnings, err := ResolvePrepareTimeout(&resolver, ""); got != DefaultPrepareTimeout || warnings != nil || err != nil {
			t.Fatalf("unset = %s, %q, %v", got, warnings, err)
		}
	}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	for value, want := range map[string]time.Duration{"30": MinPrepareTimeout, "240": 240 * time.Second, "600": MaxPrepareTimeout,
		"29": 0, "601": 0, "abc": 0, "": 0, "3m": 0} {
		if err := resolver.Set(wsconfig.ItemPrepareTimeoutSec, value, wsconfig.SetOptions{}); err != nil {
			t.Fatal(err)
		}
		got, warnings, err := ResolvePrepareTimeout(&resolver, "")
		if err != nil {
			t.Fatal(err)
		}
		if want != 0 {
			if got != want || warnings != nil {
				t.Errorf("%q = %s, %q; want %s", value, got, warnings, want)
			}
			continue
		}
		if got != DefaultPrepareTimeout {
			t.Errorf("%q = %s, want the default", value, got)
		}
		expectWarnings(t, warnings, "prepare.invalid_override key=prepare.timeout_sec scope=global:")
	}
}

type prepareRefusingCaller struct{ refused string }

func (prepareRefusingCaller) CallerBackend(string, string) string { return "" }
func (r prepareRefusingCaller) CallerRefusal(_, harness string) string {
	if harness == r.refused {
		return "refused here"
	}
	return ""
}

// The server form reads its own playbook roles and layered config, and drops a
// harness that refuses the caller even when the walk fell through to it.
func TestPrepareServerResolveChain(t *testing.T) {
	t.Parallel()
	s, root, lead := newParallelManifestServer(t)
	setPrepareSlots(t, s.sessionConfigOptions(lead))
	setRouting(t, s, `{"nodes":{"prepare":{"medium":"codex.medium"}}}`)
	mustWrite(t, root, ".ws-workflow/config.json", `{"schema_version":1,"overrides":{"prepare.timeout_sec":"300"}}`)
	ctx := wsconfig.TierContext{CallerHarness: "claude"}
	const repoWarning = "prepare.forbidden_scope key=prepare.timeout_sec scope=repo:"

	got, err := s.ResolvePrepareChain(lead, ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	expectChain(t, got, "prepare:small claude/claude-small/low", "prepare:medium codex/codex-medium/low", "@caller.medium claude/claude-medium/low")
	expectWarnings(t, got.Warnings, repoWarning)

	s.callerBinding = prepareRefusingCaller{refused: "claude"}
	got, err = s.ResolvePrepareChain(lead, ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	expectChain(t, got, "prepare:medium codex/codex-medium/low")
	expectWarnings(t, got.Warnings, "prepare.candidate_skipped step=prepare:small", "prepare.candidate_skipped step=@caller.small",
		"prepare.candidate_skipped step=@caller.medium", repoWarning)
}

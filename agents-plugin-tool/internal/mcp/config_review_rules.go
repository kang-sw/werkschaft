package mcp

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const emptyReviewRulesFallback = "(no active review.rules.* slots; all slots hidden)"

// builtinReviewRuleDefaults seeds the five balanced, risk-gated, downstream-first
// review routing rule slots consumed by review-router.
func builtinReviewRuleDefaults() map[string]string {
	return map[string]string{
		wsconfig.ReviewRulePrefix + "default_posture": "Trivial/local edits (docs, comments, CSS/layout, test-only, 1-2-file mechanical with tests) -> skip; ordinary multi-file logic/UI -> lite (skip perf unless I/O, loops, cache/state, or hot-paths); high-risk -> direct :large.",
		wsconfig.ReviewRulePrefix + "high_risk":       "Concurrency, locks, lifecycle, timeouts/retries; durable storage, migrations, cross-version compatibility; auth, credentials, ACLs, sandbox/write confinement; public API/wire/protocol contracts; destructive ops, installers, process control.",
		wsconfig.ReviewRulePrefix + "lenses":          "Targeted deep review/escalation: 2 :large lenses (correctness, performance). 4-lens full (+fit, test) only for new modules/architecture, public wire/protocol contracts, or Mandatory full: yes.",
		wsconfig.ReviewRulePrefix + "sage":            "ready/ promotion: bounded bugfix/chore with grounded facts -> completeness (trivial 1-phase mechanical -> skip); epics, multi-phase, new contracts/persistence/compat, or high-risk -> design + completeness.",
		wsconfig.ReviewRulePrefix + "sweep":           "Range sweep: receipted clean-forward Pre-Review: full|lite -> skip LLM. Triage Pre-Review: skip, concurrent merges, and unreceipted/fallback vs full-suite: (suite-only only if declared full-suite: covers risk-free diff; disallowed on unreceipted/fallback if none/absent); integration for shared-code concurrent merges; selective/full for unreviewed high-risk; honor Mandatory full: yes.",
	}
}

func reviewRuleKnobEntry(key string) configKeyEntry {
	return configKeyEntry{
		Key:        key,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in project scope.",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Review routing rule text; an empty string hides this slot. Omit when reset is true.",
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	}
}

// formatReviewRulesVar formats active non-empty review.rules.* slots with their
// slot name and winning scope in ListScalars order, falling back to a non-empty
// marker when all slots are tombstoned/empty.
func formatReviewRulesVar(slots []wsconfig.ScalarValue) string {
	var lines []string
	for _, slot := range slots {
		if !wsconfig.ValidReviewRuleKey(slot.Key) || slot.Value == "" {
			continue
		}
		name := strings.TrimPrefix(slot.Key, wsconfig.ReviewRulePrefix)
		lines = append(lines, fmt.Sprintf("- %s [scope:%s]: %s", name, slot.Scope, slot.Value))
	}
	if len(lines) == 0 {
		return emptyReviewRulesFallback
	}
	return strings.Join(lines, "\n")
}

// resolveReviewRulesVar reads review.rules.* through the session-anchored
// resolver and fails closed on config-load errors.
func (s *Server) resolveReviewRulesVar(callerKey string, configOpts wsconfig.Options) (string, error) {
	adapter := sessionConfigAdapter{s: s.sessions}
	resolver := wsconfig.NewResolver(configOpts, builtinConfigDefaults(), adapter, adapter)
	slots, err := resolver.ListScalars(callerKey, wsconfig.ReviewRulePrefix)
	if err != nil {
		return "", err
	}
	return formatReviewRulesVar(slots), nil
}

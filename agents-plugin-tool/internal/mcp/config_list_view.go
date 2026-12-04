package mcp

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func formatConfigView(view wsconfig.View) string {
	var b strings.Builder
	fmt.Fprintf(&b, "path: %s\n", view.Path)
	if view.Paths != nil {
		project := view.Paths.Project
		if project == "" {
			project = "none (no session root anchors it)"
		}
		fmt.Fprintf(&b, "paths:\n  project: %s\n", project)
		if view.Paths.Repo != "" {
			fmt.Fprintf(&b, "  repo: %s\n", view.Paths.Repo)
		}
		fmt.Fprintf(&b, "  global: %s\n", view.Paths.Global)
	}
	aliases := []string{"small", "medium", "large", "xlarge"}
	b.WriteString("model_aliases:\n")
	for _, alias := range aliases {
		byHarness := view.Config.Agents.ModelAliases[alias]
		keys := sortedAgentTierKeys(byHarness)
		if len(keys) == 0 {
			continue
		}
		fmt.Fprintf(&b, "  %s:\n", alias)
		for _, key := range keys {
			tier := byHarness[key]
			fmt.Fprintf(&b, "    %s: %s/%s", key, displayOrDash(tier.Backend), displayOrDash(tier.Model))
			if tier.Effort != "" {
				fmt.Fprintf(&b, " effort=%s", formatEffortForText(tier.Effort))
			}
			b.WriteString("\n")
		}
	}
	if view.RepoScope != nil {
		b.WriteString("repo_scope:\n")
		if view.RepoScope.Path == "" {
			b.WriteString("  path: none (no session root anchors it; pass session_key)\n")
		} else {
			fmt.Fprintf(&b, "  path: %s\n", view.RepoScope.Path)
			fmt.Fprintf(&b, "  exists: %t\n", view.RepoScope.Exists)
		}
		fmt.Fprintf(&b, "  shape: %s\n", view.RepoScope.Shape)
	}
	// Scope-resolved overrides are present when config.show is invoked with a
	// session key (ScopedShow path). Print each resolved item with its source
	// scope and whether the committed repo scope can set it.
	if len(view.ResolvedOverrides) > 0 {
		b.WriteString("overrides:\n")
		for _, item := range view.ResolvedOverrides {
			fmt.Fprintf(&b, "  %s: %s  [scope:%s] [repo_scope:%s]\n", item.Key, item.Value, item.Scope, yesNo(item.RepoScope))
		}
	}
	return b.String()
}

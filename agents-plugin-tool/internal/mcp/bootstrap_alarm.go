package mcp

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsbootstrap"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// bootstrapStalenessWarning computes the session-bootstrap staleness/skew
// banner, or "" when no warning should be surfaced. This function is a
// detector only: it never modifies AGENTS.md/the version tag, and the
// warnings it returns must say so — enforcement of the above-head/unknown-tag
// refuse is a lead-bootstrap skill instruction, not code. Silent cases (by
// design, not a bug):
//   - ItemBootstrapAlarm resolves to "off".
//   - The downstream root has no AGENTS.md, or it has no Template Version
//     marker at all (an untagged project never opted into the ws bootstrap
//     contract).
//   - The shipped template's own tag is unreadable/malformed (fail-safe: never
//     warn off of an unreadable "latest").
//   - The installed version equals the latest known version (current).
//
// Firing cases, compared against the running package's own template head:
//   - installed < latest: existing "stale" warning (upgrade path, text
//     unchanged).
//   - installed > latest: new "above-head" warning.
//   - Template Version marker present but its value does not parse as
//     `vNNNN`: new "unrecognized tag" warning.
func bootstrapStalenessWarning(root string, skillsRoot fs.FS, resolver *wsconfig.Resolver, sessionKey string) string {
	rv, err := resolver.Get(sessionKey, wsconfig.ItemBootstrapAlarm)
	if err == nil && rv.Value == "off" {
		return ""
	}

	installed, parsed, markerPresent := wsbootstrap.ReadInstalledVersionState(filepath.Join(root, "AGENTS.md"))
	if !markerPresent {
		return ""
	}

	latest, ok := wsbootstrap.LatestKnownTemplateVersion(skillsRoot)
	if !ok {
		return ""
	}

	if !parsed {
		return fmt.Sprintf(
			"> **Bootstrap template tag is unrecognized.** This project's AGENTS.md has a Template Version marker whose value does not parse as `vNNNN`; this package's shipped lead-bootstrap template head is %s. Do not reconcile or restamp — this check is a code-level detector only, not a mechanical block; lead-bootstrap must stop and report rather than auto-fix. Leave the artifact and tag unchanged, or run `config.tune(key: \"bootstrap_alarm\", value: \"off\")` to silence this permanently.",
			wsbootstrap.FormatVersion(latest),
		)
	}

	if installed > latest {
		return fmt.Sprintf(
			"> **Bootstrap template tag is ahead of this package's own template head.** This project's AGENTS.md is at %s; this package's shipped lead-bootstrap template head is %s. Do not reconcile or restamp — this check is a code-level detector only, not a mechanical block; lead-bootstrap must stop and report rather than auto-fix. Leave the artifact and tag unchanged, or run `config.tune(key: \"bootstrap_alarm\", value: \"off\")` to silence this permanently.",
			wsbootstrap.FormatVersion(installed), wsbootstrap.FormatVersion(latest),
		)
	}

	if installed == latest {
		return ""
	}

	return fmt.Sprintf(
		"> **Bootstrap template is stale.** This project's AGENTS.md is at %s; the shipped lead-bootstrap template is at %s. Re-run lead-bootstrap to pick up the latest workflow template, or run `config.tune(key: \"bootstrap_alarm\", value: \"off\")` to silence this permanently.",
		wsbootstrap.FormatVersion(installed), wsbootstrap.FormatVersion(latest),
	)
}

// injectBootstrapStalenessWarning prepends warning to body, followed by a
// blank line separator. It is a no-op passthrough when warning is empty,
// mirroring injectSkepticalPosture's shape in workflow_manual.go.
func injectBootstrapStalenessWarning(body, warning string) string {
	if warning == "" {
		return body
	}
	return warning + "\n\n" + body
}

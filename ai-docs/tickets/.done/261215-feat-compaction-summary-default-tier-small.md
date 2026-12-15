---
title: "압축 요약기 기본 티어 small 전환 (1단계)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ca4b132753a7dbae
sage-review-completeness-reviewed: ca4b132753a7dbae
completed: 2026-12-15
---

# Lower the Packaged Compaction-Summary Default Tier to Small (Stage 1)

## Background

The packaged compaction-summary resource currently defaults to `medium`, and the empty stage-size fallback in the pooled runtime also returns `medium`. This urgent pre-v0.55.9 cut patch reduces the default token burn by changing only that packaged default and its empty-size fallback to `small`, while preserving explicit routing, the dashboard Tier Routing role card, the existing five-pass overflow ladder, and deterministic fallback behavior.

## Decisions

- `(4649)=a`: Deliver this as Stage 1 of the two-stage compaction-summary token-burn rollout and hold the release/0.55.9 cut for this pure-T0 patch. Change the packaged frontmatter default from `tier: medium` to `tier: small`; keep `tier-role: compaction-summary` and the empty `tier-parent` value. Keep `agent.tier_routing`, including the dashboard Tier Routing UI role card, and the existing five-pass ladder unchanged, including `large` escalation on passes 4–5 and deterministic fallback.
- `(4649)=a`: Stage 2 is a separate post-v0.55.9 follow-up and is out of scope here: small-only top-down balanced sequential folding windows using a UTF-8-bytes/2.5 estimator, Markov single-chain `prior_summary`, oversized single-event head/tail clipping, model context-window cache/defaults, dynamic split fallback, and a hint on the final window only.
- (4704) Technical clarification: Retain the shared `installPooledSummary` medium fixture and its existing cached-route/medium-cap expectations; add a focused `summaryStageSize` table covering empty and invalid sizes -> small and explicit small/medium/large/xlarge preservation. Rejected: changing the shared helper to small, because that would require unrelated cap-fixture rewrites and could mask medium-cap regressions. The existing `TestPooledSummaryCachedRoutes` tierless row uses a medium stage and does not exercise empty `Stage.Size` (`pooled_compaction_test.go:141-156`, `ws_managed_compaction_test.go:1664-1666`).
- (4705) Announced clarification: Update the packaged role default in `internal/wsrsrc/tier_roles_test.go:121`, the packaged-stage default expectation, and the default/override graph lookup inputs in `internal/mcp/compaction_summary_test.go:29,82-87` to `small` / `compaction-summary:small`, keeping the explicit routing override assertion. This follows confirmed (4649)=a: the packaged default becomes small while explicit routing is preserved; retaining a medium default lookup would no longer verify the shipped default.
- (4706) Technical clarification: Keep the small override fixture and add `!route.CallerFallthrough` to its assertion in `internal/mcp/compaction_summary_test.go`; rejected relying only on the resolved size, because the new small default would let an ignored override pass the same assertion.
- (4707) Announced clarification: Preserve exact-size, wildcard, and caller-fallthrough precedence; document that changing the default request from medium to small naturally changes which size-specific pointer is selected. This follows (4649)=a and existing `tier_routing.go:869-899`; do not add medium-pointer migration or special fallback, which would change the routing contract.
- (4708) Technical clarification: Include an invalid-size -> small row alongside empty size in the focused fallback table; rejected testing only empty size because `NormalizedTier` returns empty for invalid input too (`wsconfig/config.go:986-998`).
- Compatibility verdict: pure T0 (transparent, patch-allowed). The source-backed change is limited to `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:2-6` (`tier: medium` and the role metadata), `agents-plugin-tool/internal/wsagent/pooled_compaction.go:29-34` (empty `summaryStageSize` fallback), and the generated resource/package assets governed by `agents-plugin-tool/scripts/generate-package-assets.py:17,97-165,227-244` and `agents-plugin-wsflow/rsrc/manifest.json:10`. There is no MCP tool or argument, config key, schema, or persisted-format change; explicit `agent.tier_routing` configuration remains readable and its selector precedence remains unchanged. The new default request is `compaction-summary:small`, so a medium-only pointer is no longer selected for that primary request; existing small or wildcard pointers apply under the same algorithm (`pooled_compaction.go:848`, `tier_routing.go:869-899`). No stored routing is rewritten. `agents-plugin-tool/internal/mcp/compaction_summary_test.go:44` verifies the packaged role's empty `tier-parent` metadata.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Apply the matching manuals for this ticket's implementation surfaces: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md`.
- Keep Phase 1 bounded and surgical. The intended production edits are the packaged resource frontmatter, the generated `agents-plugin-wsflow/rsrc/manifest.json` hash and embedded package assets, and the empty-size fallback in `pooled_compaction.go`; update only tests whose expectations pin the packaged default or its empty fallback.
- Do not add `tier-parent`; preserve its current empty parsed value. Do not change the prompt body, `tier-role`, `delegates`, schema, role-card labels, routing graph, `primarySummaryCeiling` medium cap, `summaryTierCeiling` behavior, or the five-pass ladder. The ladder contract is anchored by `agents-plugin-tool/internal/wsagent/compaction_overflow.go:83-92,116-121,155-162` and `agents-plugin-tool/internal/wsagent/pooled_compaction.go:44-47,126-130,826-855`.
- Regenerate and check assets with the exact repository script. From the repository root, use `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, then `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`; the latter is the required byte-for-byte drift guard. The script's `PACKAGES` map is the `wsflow` package source at `generate-package-assets.py:17`, and its embedded output defaults to `agents-plugin-tool/internal/wspackage/generated` at line 244.
- The complete `compaction-summary` grep across `agents-plugin-tool/internal/` found no i18n wording that describes a medium default. The only i18n matches are the role description at line 5512 in `internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`; leave those descriptions unchanged.
- Preserve all explicit routing and ladder test coverage. The current test pins found by the targeted grep are (medium fixture pins remain unchanged unless explicitly identified as packaged-default expectations below):
  - `internal/wsrsrc/tier_roles_test.go:121` — packaged role table expects an empty parent and `medium` default.
  - `internal/mcp/compaction_test.go:782` — explicit `compaction-summary` routing to `claude.small`.
  - `internal/mcp/compaction_summary_test.go:29,44,82,86-87,129,136-137` — packaged/source stage size, empty parent, default graph route, explicit small override, and source/package prompt parity.
  - `internal/wsconfig/compaction_summary_compat_test.go:35,63,93-94` — stored routing compatibility and explicit medium graph fixture.
  - `internal/wsdashboard/config_summary_settings_test.go:53,59-60` — dashboard role-card and settings-key wiring.
  - `internal/wsagent/claude_import_test.go:539,543,546,558,561,571` — imported role, seeded medium fixture, explicit medium routing, and historical stage fixtures.
  - `internal/wsagent/harness_switch_test.go:1412` — explicit large routing.
  - `internal/mcp/tier_groups_packaged_test.go:55` — packaged role inventory.
  - `internal/wsagent/pooled_compaction_test.go:143-151,158,179` — empty session-tier with a medium stage fixture (not empty Stage.Size), invalid/small/explicit routes, medium caps for large sessions, all-size route setup, and uncapped large tuple.
  - `internal/wsagent/retired_summary_restart_test.go:76,85,101` — historical medium stage and explicit medium/large routing.
  - `internal/wsagent/root_lead_harness_test.go:258` — explicit `@lead.medium` routing.
  - `internal/wsagent/werk_compaction_summary_test.go:34,36` — historical medium stage fixture.
  - `internal/wsagent/ws_managed_compaction_test.go:1664,1666` — historical medium stage fixture.
- When editing Go tests, use the unified wait criteria from `rule.unified-test-wait-criteria`: positive waits use `wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline` with the shared budget; do not add sleeps, raw timers, deadline loops, or non-browser context timeouts. Keep tests independently runnable.
- Verification must remain host-neutral. Inspect `ws/config.get(key: "exec.lock_profiles")` before any heavy command; use the local `ws/exec.locked` profile only when the host provides one, and omit `profile` when none is configured. Never put a machine-specific profile name in this ticket or its commands.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`, `agents-plugin-wsflow/rsrc/manifest.json`, `agents-plugin-tool/internal/wsagent/pooled_compaction.go`, `agents-plugin-tool/internal/wspackage/generated`, and `internal/{wsrsrc,mcp,wsagent}/*_test.go` |
| scope.surface | internal | Unexported `summaryStageSize` at `pooled_compaction.go:29-34` and `kind: internal` resource `compaction-summary.md:3` (blocked from `playbook.read`/`playbook.render` per `compaction_summary_test.go:105-117`) |
| scope.new_public_symbol | no | None |
| scope.new_type_contract | no | None |
| scope.test_surface | existing | `agents-plugin-tool/internal/mcp/compaction_summary_test.go`, `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`, `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go`, and `agents-plugin-wsflow/tests/` |
| complexity.reuse_points | confirmed | Reuses `summaryStageSize`, `primarySummaryCeiling`, `summaryTierCeiling`, `runSummaryLadder`, and `agents-plugin-tool/scripts/generate-package-assets.py` |
| complexity.side_effect_risk | moderate | Changes default compaction-summary model tier from medium to small for unoverridden sessions and alters packaged role metadata consumed by runtime and tests |
| risk.correctness | moderate | Stage 1 default shift to small must preserve explicit `agent.tier_routing`, `primarySummaryCeiling` cap, five-pass ladder, and deterministic fallback |
| risk.fit | low | Pure T0 patch preserving `tier-role`, empty `tier-parent`, prompt body, JSON schema, dashboard role card, and i18n strings (`compaction-summary.md:1-59`, `compaction_summary_test.go:17-103`, `config_summary_settings_test.go:14-63`) |
| risk.test | moderate | `installPooledSummary` in `ws_managed_compaction_test.go:1664,1666` hardcodes `Size: "medium"` and no existing test exercises empty `Stage.Size` fallback in `summaryStageSize` |
| risk.security_or_contract | low | Internal resource with `delegates: false`, `additionalProperties: false`, and no MCP tool, wire, or config schema changes (`compaction_summary_test.go:44-70,105-117`) |

## Phases

### Phase 1: Switch the packaged default and empty fallback before the v0.55.9 cut

Change `tier: medium` to `tier: small` in `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` without changing `tier-role: compaction-summary` or the empty parent semantics. Change only the empty-size return in `summaryStageSize` from `medium` to `small`. Regenerate the resource manifest and embedded `wsflow` package assets (also serving the `ws` alias via `wspackage.canonicalName`) with the exact script commands above, then update the packaged-default assertions in `internal/wsrsrc/tier_roles_test.go:121` and `internal/mcp/compaction_summary_test.go:29`, plus the graph lookup inputs, to small as specified in (4705). Strengthen the explicit override assertion with `!route.CallerFallthrough` per (4706), and retain selector precedence and the documented size-specific consequence per (4707). Keep `installPooledSummary` and its medium-stage cached-route expectations unchanged and add the empty-size/explicit-size table specified in (4704) and (4708), while retaining explicit routing, medium-cap, large-pass, dashboard, compatibility, and deterministic-fallback assertions.

Run the focused resource/package and runtime tests covering `internal/mcp/compaction_summary_test.go`, `internal/wsrsrc/tier_roles_test.go`, `internal/wsagent/pooled_compaction_test.go`, and the directly affected `internal/wsagent` compaction suites, plus the required asset `--check`. Run the applicable wsflow Python tests and targeted Go tests under the shared wait criteria. Record any omitted broader suites honestly; no unfiltered browser sweep is required for this non-UI behavior-preserving default patch.

### Result (3291852b24) - 2026-12-15

- `458ef95c5a` set the packaged tier and the empty or invalid stage fallback to `small`. The primary request now selects an exact `small` pointer, then a wildcard, then normal fallthrough. A medium-only pointer no longer matches this request. Stored routing, the medium ceiling, passes 4–5 on `large`, and deterministic fallback are unchanged. The change remains T0. Stage 2 stays separate.
- `3291852b24` updated packaged role and graph assertions and verified that the explicit wildcard override bypasses caller fallthrough. The new table covers empty, whitespace, invalid, and all four explicit sizes. The shared medium fixture remains intact.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, normal generation, `--check`, and inventory comparison passed. The embedded resource matches the source byte for byte. Only the tier line changed in that resource. The generated package tree remains ignored by Git.
- Go 1.23.0 with embedded packages passed 108 focused top-level tests across wsagent, wsrsrc, mcp, wspackage, wsconfig, wsi18n and wstestutil, including the ladder, restart, routing, compatibility, wait ratchet and Windows guards. All three changed tests also passed in isolation. The only warning was an empty wsdashboard selection without the browser tag. `go test -v -tags browser -count=1 ./internal/wsdashboard -run '^TestCompactionSummarySettingsTranslationsAndRoleTitle$'` then passed for all 11 locales with zero warnings. No Go skips or baseline changes.
- `python3 -m unittest discover agents-plugin-wsflow/tests` passed 246 of 251 with four Windows-only skips and one remote-only skip, zero warnings. `git diff --check` passed. The full race and browser sweeps were outside this focused patch.
- Independent correctness and performance reviews of `0d8df74e27..3291852b24` were clean. No unresolved findings.

---
title: "리뷰 워터마크 기본 라인 임계값 5000→30000 상향 (v0.55.9)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d706146a297e4893
sage-review-completeness-reviewed: d706146a297e4893
completed: 2026-12-15
---

# Raise shipped review.watermark_lines builtin default from 5000 to 30000

## Background

During active `develop` integration waves, routine merges repeatedly triggered immediate review sweeps at 5,000 net changed lines before reaching 10 eligible merges. On 2026-12-15 at 21:18 KST, the Owner directed Office Main to raise the shipped line threshold to 30,000 for v0.55.9 and keep the merge threshold at 10.

## Decisions

- **Builtin default values (Owner directive 2026-12-15 21:18 KST):** Change the shipped builtin default for `review.watermark_lines` from `5000` to `30000`, and keep `review.watermark_merges` at `10`. This supersedes only the shipped line default in `261123-feat-review-sweep-advisory-cadence` (1441)=b and `261201-feat-review-watermark-require-gate` (1941). Existing project overrides and the review mode stay unchanged.
  - *Rejected:* Changing `review.watermark_merges` away from `10` or shipping a broader review-scope / merge-conflict-only sweep redesign inside v0.55.9 — explicitly deferred to post-v0.55.9 by the Owner.
- **Compatibility tier: T0 (transparent).** No config schema, key name, value type (`integer`, `>= 1`), manifest field, or wire format changes:
  - In metric mode with no line override, `wsconfig.Resolver.Get` returns `ScopeBuiltin` (`agents-plugin-tool/internal/wsconfig/resolver.go:93-135`). `wsreview.ConfigPolicyLookup` treats that scope as unconfigured, so `ResolveCheckpointPolicy` retains the file parser’s default (`agents-plugin-tool/internal/wsreview/policy.go:28-46,61-71`, `config.go:16-21,75-89,96-99`). Older binaries use `5000` and v0.55.9 uses `30000`. Neither persists the fallback. Reopening v0.55.9 restores its default without migration.
  - Both versions store explicit config values in the same `Config.Overrides` map (`agents-plugin-tool/internal/wsconfig/config.go:47`, `resolver.go:359-381`). Both honor a valid configured threshold before `lines: <N>` in `ai-docs/_review.local.md` (`agents-plugin-tool/internal/wsreview/config.go:75-82,121-129`, `policy.go:28-46`). Existing explicit `5000` values remain effective across upgrades and downgrades.
- **Test scope:** Update only tests and fixtures that assert or depend on the shipped builtin default (`5000 -> 30000`), preserving their boundary semantics (e.g., threshold crossing and off-by-one checks). Leave tests that write an explicit `lines: 5000` override into `ai-docs/_review.local.md` untouched so override precedence coverage remains intact.

## Constraints

- **No unnecessary surface churn:** `agents-plugin-wsflow/*config-manifest.json`, `dashboard-settings-catalog.json`, `agents-plugin-tool/internal/wsi18n/tables/*.json`, and `agents-plugin-tool/internal/wsdashboard/generated_assets.go` do not embed the numeric default `5000` and must not be modified unless asset generation detects real drift.
- **No repo-local config mutation:** Do not modify `.ws-workflow/config.json` or machine-local `<CacheRoot>/proj/*/config.json` as part of this commit.
- **Go & test discipline:** Maintain Go 1.23.0 module compatibility and obey `ai-docs/manuals/testing.md` unified wait criteria (no new raw sleeps/timeouts or wait-ratchet baseline rows).
- **Out of scope (post-v0.55.9):** Broader review architecture redesign (worker-to-lead `skip/lite/full` review-scope query protocol and narrowing immediate sweeps to merge-conflict / semantic-overlap audits).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- `261123-feat-review-sweep-advisory-cadence` (1441)=b set the shipped defaults to 10 eligible merges or 5,000 net lines. The v0.55.9 directive supersedes the line value only. The separate 25-merge / 20,000-line local opt-in remains outside this change.
- `261201-feat-review-watermark-require-gate` (1941) placed both thresholds in the built-in registry with `wsreview` constants and a local file fallback. This placement and precedence still apply.
- 047d4466d2 (2026-12-12, commit): "Default review watermark policy to nudge, emit pinned post-landing sweep/divergence advisories, and recheck committed track debt in review.marker text output." — bearing: constrains
- 0bbb609fbe (2026-12-12, commit): "Kept all shipped text downstream-neutral and host-neutral (no repo-specific paths, branch names, ticket stems, or suite numbers)" — bearing: constrains
- a4316d83ea (2026-12-03, commit): "Expanded the Home onboarding card into the 7-chapter Home Tutorial Hub across Basic ... and Advanced (Playbook Tier Routing, Compaction & Context, Worktree Management, Review Gates)" — bearing: constrains
- fa3d31e7d6 (2026-12-15, commit): "Triggered by git.merge review_watermark_sweep after landing 261214-feat-rationale-query-bound-and-sqlite-cache (b85cf4821642031f6a183ac4f1d93757c15c8fda, 5000 net lines)." — bearing: supports
- 295ae5eb3b (2026-12-15, commit): "ws/git.merge signaled review_watermark_sweep (3 merges, 6570 lines past 0fee220753d4)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsreview/config.go`, `dashboard-onboarding-advanced.js`, `review-config.md`, `manifest.json`, and 5 test files |
| scope.surface | public-interface | `wsreview.DefaultLinesThreshold` (`internal/wsreview/config.go#L19`), `review.watermark_lines` builtin default (`internal/mcp/review_watermark_config.go#L29-L37`), UI fallback, and `review-config.md` |
| scope.new_public_symbol | no | none (`DefaultLinesThreshold` already exists at `internal/wsreview/config.go#L19`) |
| scope.new_type_contract | no | none (integer >= 1 schema and T0 config behavior unchanged) |
| scope.test_surface | existing | `internal/wsreview/checkpoint_test.go`, `policy_test.go`, `internal/wsdashboard/reviewledger_test.go`, `onboarding.test.cjs`, `internal/mcp/review_watermark_checkpoint_test.go` |
| complexity.reuse_points | confirmed | `wsreview.DefaultLinesThreshold` reused by `reviewWatermarkLinesKey` (`internal/mcp/review_watermark_config.go#L35-L36`) and `builtinConfigDefaults` (`internal/mcp/server_config.go#L47`) |
| complexity.side_effect_risk | low | changes only numeric builtin default `5000` to `30000` and UI/template/test expectations; explicit overrides remain honored |
| risk.correctness | moderate | numeric default must stay aligned across Go constant, onboarding JS fallback, `rsrc` template/manifest, embedded `wspackage` assets, and test seeds |
| risk.fit | low | updates existing threshold declarations, onboarding row fallback, template text, and tests without adding new layers |
| risk.test | moderate | Five test files depend on or mirror the old default; `reviewNudgeSeedStaleMarker` and `checkpoint_test.go` must generate 30,000-line git fixtures |
| risk.security_or_contract | moderate | preserves T0 compatibility, downstream neutrality of `review-config.md`, and `rsrc/manifest.json` + `wspackage` asset consistency |

## Phases

### Phase 1: Raise shipped review.watermark_lines builtin default from 5000 to 30000

Update every shipped builtin default declaration, onboarding UI fallback, shipped resource template/documentation, regenerated resource manifest/package assets, and default-asserting test from `5000` to `30000`, keeping `review.watermark_merges` at `10`:

1. **Core Go threshold constant (`wsreview`):**
   - Update `DefaultLinesThreshold` (and its doc comment) in `agents-plugin-tool/internal/wsreview/config.go` from `5000` to `30000`, keeping `DefaultMergesThreshold = 10`.
   - Confirm downstream dynamic consumers (`reviewWatermarkLinesKey` in `internal/mcp/review_watermark_config.go`, `builtinConfigDefaults` in `internal/mcp/server_config.go`, `config_registry_lookup.go`, and `config_tuning_catalog.go`) automatically resolve `30000` without hardcoding duplicates.
2. **Dashboard onboarding UI fallback:**
   - Update the `review.watermark_lines` `fallback` value in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-advanced.js` from `5000` to `30000` (keep `review.watermark_merges` `fallback: 10`).
3. **Shipped resource template & manifest regeneration (`agents-plugin-wsflow`):**
   - Update `agents-plugin-wsflow/rsrc/review-config/review-config.md` (`## Checkpoint Nudge` template `lines:` value and prose citing built-in defaults) from `5000` to `30000`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded package assets via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` and `python3 agents-plugin-tool/scripts/generate-package-assets.py`.
4. **Tests asserting the shipped default:**
   - Update default assertions and threshold-crossing seed data in:
     - `agents-plugin-tool/internal/wsreview/checkpoint_test.go` (below-threshold and at-threshold line counts, comments, and expected nudge text for `30000`)
     - `agents-plugin-tool/internal/wsreview/policy_test.go` (`"builtin"` and `"legacy preserved"` cases expecting `30000`)
     - `agents-plugin-tool/internal/wsdashboard/reviewledger_test.go` (shipped `10 / 30000` default assertion)
     - `agents-plugin-tool/internal/mcp/review_watermark_checkpoint_test.go` (`reviewNudgeSeedStaleMarker` line count crossing the shipped `30000` default)
     - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding.test.cjs` (align mock `/api/config/snapshot` fixture for `review.watermark_lines` to `30000`)
   - Verify no other shipped code, resource, or test silently hardcodes `5000` as the builtin `review.watermark_lines` default.

**Verification:**
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
- `python3 -m unittest discover agents-plugin-wsflow/tests`
- `GOTOOLCHAIN=go1.23.0 go -C agents-plugin-tool test -race ./internal/wsreview/... ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/wsdashboard/...`
- `GOTOOLCHAIN=go1.23.0 go -C agents-plugin-tool test -race ./internal/mcp -run 'ReviewWatermark|ReviewNudge|ReviewMarker|Settings|Manifest|Config'` (plus full affected package test checks required by `testing.md`)
- `node --test agents-plugin-tool/internal/wsdashboard/testdata/onboarding.test.cjs`
- `GOTOOLCHAIN=go1.23.0 go -C agents-plugin-tool vet ./...`

### Result (31cae73911) - 2026-12-15

The built-in review watermark now triggers at 30,000 net lines or 10 eligible merges. The shared Go constant supplies the registry and policy fallback. The onboarding fallback, template, resource digest and generated package agree. An added onboarding assertion checks the missing-snapshot case. The MCP fixture derives its seed size from the shared constant. Explicit 5,000-line overrides, the review mode and local configuration remain unchanged (T0).

- Independent code-review-lite and performance reviews cleared `fd5d27756d..31cae73911` without findings.
- Regenerated the resource manifest and embedded assets. Both generator checks passed and the 96-entry inventory matched byte for byte. Python discovery ran 251 tests with 5 skips and no failures.
- The frontend build succeeded with one existing size warning for remote-chat.mjs. Frontend verification passed (4,200 passed, 3 skipped), including typechecking and source contracts. All 26 onboarding tests passed.
- Go 1.23.0 vet, wait and Windows static guards, focused tests, full race tests for wsreview, wsrsrc, wsi18n and wspackage, and the planned MCP race filter passed. The checkpoint test verified silence at 29,999 eligible lines and a nudge at 30,000.
- The full dashboard race run failed only in `TestDaemonBridgeCompanionPauseEchoAndDeniedMapping` at daemon_bridge_test.go:466 and emitted five invalid-cookie log warnings. In three targeted race runs both watermark route and policy tests passed every time. The companion test failed once. The lead confirmed this unrelated 500 ms expiry flake on a separate branch and assigned it to separate triage. No companion code changed.

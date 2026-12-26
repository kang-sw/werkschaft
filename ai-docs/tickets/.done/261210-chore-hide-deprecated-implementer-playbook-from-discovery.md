---
title: "Deprecated implementer 플레이북 발견·티어 UI 비노출화 (리다이렉트 포인터 유지)"
related:
  261117-refactor-playbook-compression: related
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0e365979a0e79fec
sage-review-completeness-reviewed: 0e365979a0e79fec
promoted: 2026-12-26
completed: 2026-12-26
---

# Hide Deprecated implementer Playbook From Discovery While Retaining Redirect Pointer

## Background

During the 2026-12-09/10 playbook overhaul, `agents-plugin-wsflow/rsrc/implementer/implementer.md` was kept as a deprecated redirect pointing callers to `delegate-implementer`. The owner chose to keep `implementer.md` indefinitely as a non-exposed redirect pointer (rather than a T3 deletion in 0.56).

Source inspection (re-grounded 2026-12-26 on develop) shows it is currently NOT hidden: `agents-plugin-wsflow/rsrc/implementer/implementer.md:5-8` still declares `role: implementer`, `tier: medium`, `tier-role: implementer`, `tier-parent: implement:*`. `wsrsrc.TierRoles` (`agents-plugin-tool/internal/wsrsrc/tier_roles.go:29-64`) loads it, `packagedTierRoles`/`tierRolesFromDeclarations` (`agents-plugin-tool/internal/mcp/tier_routing.go:17-53`) turn it into a packaged role node, and it surfaces on these discovery/listing paths:

- Dashboard tier-routing view: `agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:233-240` (declared roles + descriptions) and `:395-399` (`graph.Nodes()`).
- `agent.tiers` listing: `agents-plugin-tool/internal/wsagent/agent_tools_tiers.go:359-372` (`graph.Nodes()` + `graph.RouteTokens()` → `Routes`); the graph itself is built by `Runner.tierGraph` (`agents-plugin-tool/internal/wsagent/agent_tools.go:323-334`).
- `config` tier-routing views: `agents-plugin-tool/internal/mcp/config_tier_routing.go:229-232` (`tierListedTokens` via `graph.RouteTokens()`) and `:312` (`Nodes: graph.Nodes()`).
- Localized role descriptions: `js.tiers.playbook.implementer.description` at `agents-plugin-tool/internal/wsi18n/tables/*.json:5854` (11 tables).

Render-time routing depends on the role: `roleRecommendedTier` (`agents-plugin-tool/internal/mcp/tier_routing.go:323-333`) returns `implementer:medium` for daemon-delegating callers because the playbook declares `tier-role`, and bare `medium` otherwise. Stored `agent.tier_routing` values may name `implementer` either as a node key (an overlay on the built-in node; `wsconfig.TierRouting` doc, `agents-plugin-tool/internal/wsconfig/tier_routing.go:87-91`) or as a pointer target (`implementer:*`); a pointer to an absent node fails graph validation with `unknown node or bundle` (`agents-plugin-tool/internal/wsconfig/tier_routing_test.go:318`).

## Decisions

- Compatibility tier: **T0** (direct `playbook.read` / `playbook.render` of `implementer` continues to work via the redirect pointer; only discovery/tier-UI exposure is removed).
- Rejected: T3 full deletion of `implementer.md` on `track/0.56` (unnecessary breaking boundary when a hidden redirect pointer suffices).
- Preserve credential role `implementer` in `agents-plugin-tool/internal/mcp/playbook_vars.go:381-399` (`case "implementer", "reviewer", "delegate"` → `roleDelegate`; still used by `delegate-implementer` and `prose-writer`).
- (8640) Hide by listing filter, not by removing the role: `implementer` stays a packaged role node in the tier graph (same parent `implement:*`, size `medium`), and only listing surfaces omit it. Rejected: deleting `tier-role`/`tier-parent` from `implementer.md` - it would change daemon-caller render routing (`implementer:medium` → bare `medium`, bypassing `implement:*` overrides) and make stored `implementer:*` pointers fail validation with `unknown node or bundle`, breaking T0. Precedent: the `agent.tiers` mode filter already hides role offers while "the graph itself keeps every node" (`agents-plugin-tool/internal/wsagent/agent_tools_tiers.go:351-356`), and `0275e991` hid deprecated config keys from discovery while keeping direct access.
- (8641) The hide signal is the playbook frontmatter boolean `tier-hidden: true`, parsed into `wsrsrc.PlaybookMeta`, carried on `wsrsrc.PlaybookTierRole` → `wsconfig.TierRole` → the graph node and exposed on `wsconfig.TierNodeInfo`, mirroring the in-memory-only `Modes` carrier (never serialized into `agent.tier_routing`). Rejected: a hard-coded `"implementer"` name filter in each consumer (scatters a special case across every listing site).
- (8646) The `TierNodeInfo` hidden field is tagged `json:"-"` so serialized `config` and `agent.tiers` payloads stay byte-identical for non-hidden nodes. Rejected: a wire-visible field - hidden nodes are filtered out of every listing, so it would never carry a value.
- (8642) Hidden roles are omitted from discovery listings even when stored user values overlay or point at them; stored values are preserved verbatim on load/save and keep resolving. Rationale: the owner's "non-exposed redirect pointer" choice (Background) rules out showing the node conditionally.
- (8644) Dashboard edges whose target is a hidden role (e.g. a user node pointing at `implementer:*`) render as a non-error raw-target label instead of an edge to a missing card: the backend keeps `knownNodes` (so `Dangling` stays false) and marks such edges with an additive `hidden_target` flag (`json:"hidden_target,omitempty"`) on `dashboardTierEdge` (`dashboard_tier_routing.go:114`). The settings graph keeps the raw-target label that `directTargetText` already prints for node edges (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph-layout.js:333-344`), without error styling, and wire placement through `edgeTargetId` (`dashboard-settings-tiers-model-reach.js:179`, `:252`) skips the missing card instead of drawing a wire to it. Project bare-size rows (`dashboardTierBare`, `dashboard_tier_routing.go:152`) need no flag: they already render their target as text (`dashboard-settings-tiers-graph.js:146`). Rejected: frontend-side node filtering via a `hidden` node flag (the `agents-plugin-tool/frontend/src/lib/tier-mode-filter.ts` precedent) - it needs the same edge handling plus wider wire and frontend changes. Saving already round-trips unknown-name overlays (`dashboard-settings-tiers-model.js:188`).
- (8645) The post-write trace (`tierWriteTraceLines`, `agents-plugin-tool/internal/mcp/config_tier_routing.go:184-190`) keeps echoing stored node keys, including a stored `implementer` overlay: an echo of the user's own write is not discovery. Only `tierListedTokens`/listing output filters hidden roles.
- (8643) Keep the `js.tiers.playbook.implementer.description` keys in all 11 `wsi18n` tables. Rejected: deleting them - `implementer` still appears in `wsrsrc.TierRoles`, which `TestPlaybookDescriptions` (`agents-plugin-tool/internal/wsi18n/playbook_test.go:11-36`, expects 35 roles) and the key sweep (`agents-plugin-tool/internal/wsi18n/keys_test.go:168-175`) treat as the required key set.

## Constraints

- Existing direct `playbook.read(name: "implementer")` / `playbook.render(name: "implementer")` calls must continue returning the redirect pointer without error, with the unchanged recommended tier (`medium` for native callers, `implementer:medium` for daemon-delegating callers).
- Explicit `agent.spawn` / `agent.spawn_playbook` tiers naming `implementer:<size>` keep resolving through the graph.
- Stored user tier-routing configs that still reference `implementer` (node overlay key or `implementer:*` pointer) must degrade gracefully without breaking settings load/save, resolution, or graph validation.
- Read `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/config-settings-ui.md`, and `ai-docs/manuals/testing.md` before editing.
- Editing `implementer.md` changes its hash in `agents-plugin-wsflow/rsrc/manifest.json:24`; refresh it per `ai-docs/manuals/wsflow-mirroring.md`.
- Do not run unfiltered full-package `go test -race` on `internal/mcp` or `internal/wsagent`; use anchored `-run '^(...)$'` on touched tests.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Do not launch windowed/headful browsers on the Home Mac; dashboard browser checks run headless only.

## Prior Decisions

- 0275e991 (2026-12-20, commit): "feat(mcp): hide deprecated tiny/classifier from discovery, keep legacy direct access (6187)" — bearing: supports
- c245f9d123 (2026-12-22, commit): "TierRoles carries effective (defaulted) modes, and the tier graph clones ef[fective modes]" — bearing: supports
- 261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker (2026-12-22, Result (2a78a476a6)): "Added validated block-list mode metadata with the legacy `wsflow` [default]" — bearing: supports
- 261224-feat-bundle-caller-and-lead-tier-routing (2026-12-24, commit 161e99bb38): "stored pointer sizes are already canonical, so dashboard output is unchanged." — bearing: constrains
- f85762968e (2026-12-10, commit): "docs(tickets): add 4 wave1 follow-up idea tickets from Playbook lead" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | implementer.md; manifest.json; wsrsrc/wsrsrc.go + tier_roles.go; wsconfig/tier_routing.go + tier_routing_listing.go; mcp/tier_routing.go, dashboard_tier_routing.go, config_tier_routing.go; wsagent/agent_tools_tiers.go; wsdashboard/assets/dashboard-settings-tiers-graph-layout.js + dashboard-settings-tiers-model-reach.js; tests |
| scope.surface | cross-module | wsrsrc, wsconfig, mcp, wsagent, wsdashboard assets, agents-plugin-wsflow/rsrc |
| scope.new_public_symbol | yes | hidden flag field on wsrsrc.PlaybookMeta / PlaybookTierRole / wsconfig.TierRole / TierNodeInfo per (8641) |
| scope.new_type_contract | yes | new shipped playbook frontmatter boolean key per (8641) |
| scope.test_surface | existing | wsrsrc/tier_roles_test.go; mcp/tier_groups_packaged_test.go; mcp/playbook_render_test.go:398-466; wsconfig tier_routing tests; wsi18n/playbook_test.go |
| complexity.reuse_points | confirmed | Modes carrier tier_routing.go:298-307 + tier_routing_listing.go:16-18; agent.tiers filter agent_tools_tiers.go:351-372 |
| complexity.side_effect_risk | moderate | listing filters shared by agent.tiers, dashboard, config views for every user |
| risk.correctness | moderate | must hide in listings while keeping resolution, validation, render tier and stored round-trip intact |
| risk.fit | moderate | new frontmatter key on a shipped resource schema; follows Modes precedent |
| risk.test | moderate | packaged-inventory tests pin role counts and group membership; stored-config regression test is new |
| risk.security_or_contract | moderate | T0 contract for agent.tiers output, playbook.render tier and stored agent.tier_routing values |

## Phases

### Phase 1: Hide deprecated implementer stem from tier routing and dashboard discovery

Per (8640)-(8646):

- Add the hide boolean to `implementer.md` frontmatter only (keep `role`, `tier`, `tier-role`, `tier-parent`, body and variables unchanged) and refresh its `manifest.json` hash.
- Parse it in `wsrsrc` (`PlaybookMeta`, `metaFromFrontmatter`), carry it on `PlaybookTierRole` (`tier_roles.go`), `tierRolesFromDeclarations` (`mcp/tier_routing.go`), `wsconfig.TierRole` and the graph node, and expose it on `TierNodeInfo`.
- Omit hidden roles from listing surfaces only: dashboard tier view nodes/descriptions (`dashboard_tier_routing.go`), `agent.tiers` `Routes` (`agent_tools_tiers.go`), and config tier-routing listed tokens/nodes (`config_tier_routing.go`). Graph construction, validation (`validateTarget`, `walkFailures`), resolution, `roleRecommendedTier`, the dashboard's `knownNodes` validation set, and the post-write trace (8645) keep the node.
- Mark dashboard edges into a hidden role and render them as a raw-target label in the settings graph (8644).
- Keep the redirect file, manifest entry, credential `role: implementer`, i18n keys, and `shippedTierRoleInventory` / `packagedTierGroupMapping` rows; assert the hidden flag in packaged-role tests.

Verification:

- Unit: `wsrsrc` parses `tier-hidden: true` into `PlaybookMeta` and `PlaybookTierRole` (absent → false), and a `wsconfig` graph built from a hidden `TierRole` reports it on `TierNodeInfo` while `json.Marshal` output omits the field.
- Packaged-role tests: `TestShippedPlaybooksDeclareTierRoles` still lists `implementer` and asserts only it is hidden; `TestPlaybookDescriptions` stays at 35 roles.
- Render: existing `playbook_render_test.go` implementer tests still return tier `medium` and the `delegate-implementer` redirect.
- Listing: `agent.tiers`, dashboard tier view, and config tier-routing listing omit `implementer` / `implementer:medium`, while an explicit `implementer:medium` tier still resolves.
- Stored-config regression (new): an `agent.tier_routing` value with `{"nodes":{"implementer":{"*":"<harness>.<size>"}}}` and another node pointing at `implementer:*` loads without graph error, resolves through the overlay, round-trips verbatim through dashboard/config save, and the node stays absent from listings.
- Dashboard: a Go view test asserts a user node pointing at `implementer:*` yields a non-dangling edge with `hidden_target: true` and no `implementer` node; a headless settings-graph test asserts that edge renders as a raw-target label.
- Run touched packages with anchored `-run` (`wsrsrc`, `wsconfig`, `wsi18n` whole-package; `internal/mcp` and `internal/wsagent` targeted only).

### Result (db3c1cd9d7) - 2026-12-26

Landed on `impl/develop/oink-rover-uncut` (`6f52372caf..db3c1cd9d7`):

- `08cf841411` backend: `implementer.md` frontmatter `tier-hidden: true` (only file so marked; body, `tier`, `tier-role`, `tier-parent` unchanged; manifest regenerated). The flag travels `PlaybookMeta.TierHidden` -> `PlaybookTierRole.Hidden` -> `wsconfig.TierRole.Hidden` -> `tierNode.hidden` -> `TierNodeInfo.Hidden` (`json:"-"`). `TierGraph.ListedNodes()` (Nodes minus hidden) feeds `RouteTokens()`/`agent.tiers`, the `config` tier knob nodes and traces, and dashboard cards. `Nodes()` and graph validation/resolution still see every role, so `playbook.read/render(implementer)` redirects, explicit `implementer:<size>` spawns, and stored pointers/overlays keep resolving. Dashboard `knownNodes` uses full `Nodes()`; edges into a hidden role get additive `hidden_target` (`omitempty`) and stay non-dangling. Hidden role descriptions are skipped in the dashboard view; i18n `js.tiers.playbook.implementer.description` keys are kept in all tables.
- `3c71144cfd` frontend: `edgeTargetId` maps `hidden_target` edges to `hidden:<to>` (no wire, raw-target label, no dangling mark); headless node test added.
- `1701713cdd` docs: release-compatibility Row 100 (T0); next row number 101. (Branch `impl/develop/aqua-hefty-fox` also claims rows 100-102; Main routes the renumber for whichever lands second.)
- `8b23eb161c`, `db3c1cd9d7` review repairs: wsagent shipped-role harnesses carry `Hidden`; `TestFileEditorShippedDashboardModesFullGraph` now pins 35 roles / 43 nodes with implementer absent and `delegate-implementer` present; explicit negative `hidden_target` JSON check; prefix-agnostic wire check.

Verification: `go test -count=1 ./internal/wsrsrc ./internal/wsconfig ./internal/wsi18n` ok (whole packages); `go test -count=1 ./internal/mcp -run '^(TestFileEditor.*|TestHiddenImplementer.*|Test.*Tier.*|Test.*Shipped.*|Test.*Playbook.*|TestDashboard.*|TestConfig.*)$'` ok; `go test ./internal/wsagent` anchored over the shipped-routing harness tests, `TestAgentTiers.*`, `TestAgentTierRouting.*`, `TestAgentTiersOmitsHiddenRoleButResolvesIt` ok; `go build ./...` ok; `node --test testdata/tier-routing-*.test.cjs` 268/268. No `-race` (no concurrency changes). Stored-config round-trip is pinned at the graph level (`TestTierGraphStoredValuesReferencingHiddenRole`) and through the dashboard view and config knob (`TestHiddenImplementerOmittedFromDashboardAndConfigListings`).

Review: FULL (correctness, fit, test, performance at large) over `6f52372caf..1701713cdd`; Round 2 (test lens) over the repair range `1701713cdd..db3c1cd9d7`, clean. Deferred Minor: no write-trace test for the post-write trace keeping a stored implementer overlay while group writes no longer trace `implementer:medium` (`mcp/config_tier_routing.go:184-190`).

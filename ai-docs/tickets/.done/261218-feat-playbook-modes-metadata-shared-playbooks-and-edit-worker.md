---
title: 플레이북 modes 메타데이터 · 공용 플레이북 일반화 · 범용 파일 편집 워커 및 티어 API 노출
parent: 261218-epic-workflow-mode-vanilla-and-registry
blocked-by:
  - 261218-feat-workflow-mode-registry-and-scoped-config
related:
  261210-chore-hide-deprecated-implementer-playbook-from-discovery: context - shares tier_roles.go / dashboard_tier_routing.go discovery pipeline and graceful degradation for stored configs
  261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context: context - independent sibling after Child 1; Child 3 publishes the file-editor recommendation in Spawning helpers alongside its worker implementation per epic decision (5555)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 57802fbbb9524405
sage-review-completeness-reviewed: 57802fbbb9524405
completed: 2026-12-22
---

# Playbook `modes:` Frontmatter Metadata, Shared Playbook Generalization, Lightweight File-Edit Worker, and Tier Routing API Exposure

## Background

Werkschaft currently ships 34 tier-declared role playbooks: 29 group-mapped across 8 tier groups (`agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go:14-23`), 1 direct `@lead.medium` role (`whiteboard-executor`), and 4 parentless roles (`compaction-summary`, `worker-supervisor-alert`, `worker-supervisor-triage`, `playbook-web-research`) (`agents-plugin-tool/internal/wsrsrc/tier_roles_test.go:88-124`). At least 22 of these are exclusively software-engineering workflow roles (`ticket-*`, `code-review-*`, `review-handler`, `ship-handler`, `implementer`, `delegate-implementer`, etc.). In `vanilla` mode, exposing all 34 roles overwhelms non-SW users in Tier Routing, shared playbooks (`ops-runner`, `explore`, etc.) still assume Git/code-build tools, and there is no lightweight general-purpose file-edit worker (only code-heavy `delegate-implementer` or prose-only `prose-writer`).

This ticket adds T0-compatible block-list YAML frontmatter `modes:` metadata to bundled playbooks, generalizes shared playbooks for `vanilla`, introduces a new lightweight general file-edit worker playbook (`file-editor`), and exposes additive `modes` metadata on the Tier Routing API (`dashboardTierNode`) so Child 5 can render mode filter chips.

## Decisions

- **(5548) Block-list YAML frontmatter `modes:` on bundled playbooks (T0):**
  - Tag bundled playbooks at `agents-plugin-wsflow/rsrc/<name>/<name>.md` using YAML **block-list** syntax only:
    ```yaml
    modes:
      - vanilla
      - wsflow
    ```
  - NEVER use flow sequence syntax (`modes: [vanilla, wsflow]`) — `parseFrontmatter` (`agents-plugin-tool/internal/wsrsrc/frontmatter.go:20-86`) supports scalars, block lists (`- item`), and sub-maps only.
  - Parse `modes` into a typed `Modes []string` field on `PlaybookMeta` (`wsrsrc/wsrsrc.go:18-54`) and `wsrsrc.PlaybookTierRole` (`agents-plugin-tool/internal/wsrsrc/tier_roles.go#L14-L20`; no `wsrsrc.TierRole` type exists). Any playbook omitting `modes:` defaults to `["wsflow"]` (so SW-only playbooks stay clean and untagged third-party/legacy playbooks remain `wsflow`-only by default). Validate declared mode IDs against `wsflowmode.IsValid` at load/validation time (pending 261218-feat-workflow-mode-registry-and-scoped-config).
  - NEVER add `modes` to the strict 2-field HTML `<!-- ws:playbook-meta -->` comment line or to `agent.tier_routing` JSON config (`wsconfig/tier_routing.go:127-139` uses `DisallowUnknownFields`).
  - *Rejected:* Storing mode visibility inside `agent.tier_routing` JSON (T3 breakage on older daemons) or duplicating a hardcoded role-to-mode map in Go/JS.
- **(5548) Exact shared playbooks tagged with block-list `modes:` for `vanilla` and `wsflow` & generalization:**
  - Tag the general/shared playbooks with `modes:\n  - vanilla\n  - wsflow`:
    - User-facing roles (9 roles in `vanilla`, down from 34): `explore` (`playbook-explore`), `wsflow-guide`, `whiteboard-explore`, `whiteboard-executor`, `web-research` (`playbook-web-research`), `ops-runner`, `prose-writer`, `mockup-writer`, and new `file-editor`.
    - Internal runtime playbooks needed in both modes (3 internal): `compaction-summary`, `worker-supervisor-alert`, `worker-supervisor-triage`.
  - All remaining SW-specific playbooks (`ticket-*`, `code-review-*`, `reviewer`, `review-handler`, `ship-handler`, `implementer`, `delegate-implementer`, `reference-discovery`, `fresh-reader-audit`, `fresh-read-doc-auditor`, etc.) stay `wsflow`-only (omitting `modes:` or explicitly `modes:\n  - wsflow`).
  - De-SW shared playbooks without breaking `wsflow`:
    - `explore`: avoid mandatory reliance on hidden SW tools (`git.search`, `rationale.query`) when running in `vanilla` (use `fs.grep`/`fs.glob`/`fs.read` primarily, mentioning Git/rationale search only when available).
    - `ops-runner`: broaden wording beyond code build/test/git commands to cover general shell/file/script/automation tasks, deferring edits to `file-editor` or `delegate-implementer` depending on active mode.
    - `wsflow-guide`: ensure mode-aware guidance covers `vanilla` vs `wsflow` cleanly without leaking SW jargon when answering `vanilla` questions.
- **(5548) New lightweight general file-edit worker playbook (`file-editor`):**
  - Path: `agents-plugin-wsflow/rsrc/file-editor/file-editor.md`.
  - Frontmatter:
    ```yaml
    ---
    description: Lightweight bounded file-edit worker for non-SW documents, spreadsheets, configs, and workspace files.
    kind: render
    delegates: false
    tier: small
    tier-role: file-editor
    tier-parent: implement:*
    includes:
      - delegate-report
    modes:
      - vanilla
      - wsflow
    ---
    ```
  - Body follows `prose-writer.md`'s bounded-floor discipline + `delegate-report` return contract: edits only the files named in the assignment, verifies changes cleanly, makes zero Git/commit/ticket/build assumptions, and reports structured `status`/`result`/`omitted`.
  - Placing `file-editor` under `implement:*` reuses the existing 8 fixed `wsconfig.TierGroups` cleanly (satisfying `tier_roles_test.go:138-173` and updating the pinned inventory/count tests in `tier_roles_test.go:88-124` and `tier_groups_packaged_test.go:14-23,50-52` from 29 group-mapped / 34 total to 30 group-mapped / 35 total).
  - **(5555) Publish `file-editor` recommendation alongside its implementation:** Add the `file-editor` recommendation in the shared `Spawning helpers` section, locating its current home by search: it is still an entry in `lead-workflow-manual.md` (`### Spawning helpers`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:76`) or Child 2's extracted shared part — the finalized Child 2 shared assembly allows either landing order, as the initial coherence explicitly described both. Retained in both `vanilla` and `wsflow`, preserving independent sibling landing after Child 1 regardless of whether Child 2 or Child 3 merges first.
  - **(5566) Join the existing stored-value compatibility path for the new role name:** Add `file-editor` to `tierRolesAfterBundles` (`agents-plugin-tool/internal/wsconfig/tier_routing_compat.go:26-31`) so a pre-existing custom bundle named `file-editor` keeps loading beside the new packaged role and stored user nodes keep partial-node caller fallthrough (`tierBuiltinCollisionKind`/`validateBundleName`, `tier_routing_compat.go:47-61`; pattern test `TestLegacyBundleNamedAfterNewRole`, `tier_routing_compat_test.go:239-296`) — never treat the name as newly reserved and never let stored pointers silently inherit `implement:*`. Guard newly saved `file-editor` references an older reader cannot resolve using the `whiteboard-executor` precedent: dangling Project pointers stay dangling instead of being silently redirected (`missingExecutorTarget`/`missingExecutorTargetError`, `tier_routing_compat.go:139-148`; strict save-time validation `tier_routing_compat.go:209-228`; stranded-reference guard in `CheckProjectTierRoutingWrite`, `tier_routing.go:1082-1088`; pattern tests `TestWhiteboardExecutorPreservesStoredRoutes`, `tier_routing_compat_test.go:300-335`, and `TestWhiteboardExecutorProjectPointers`, `tier_routing_compat_test.go:337-378`). Stored schema unchanged; T0 read/write/reopen preserved; no new T3 boundary.
  - *Rejected:* Schema-only compatibility — the claim that leaving the stored schema untouched (or relying on frontmatter/config tolerance) alone makes the new role name safe. It is not: without joining `tierRolesAfterBundles`, a valid pre-existing stored bundle named `file-editor` would be rejected as a built-in-name collision on load, and without the dangling-reference guard, newly saved `file-editor` references would be silently redirected or break older readers.
  - **(5569) Generalize the executor-only dangling-reference guard to a map-driven after-bundle-role guard:** The generalized metadata-driven mechanism replaces the hardcoded `executorTierRole` branch (`missingExecutorTarget`, `tier_routing_compat.go:139-148`; stranded-reference check in `CheckProjectTierRoutingWrite`, `tier_routing.go:1082-1088`) with one guard keyed by the after-bundle compatibility metadata, so the shared existing compatibility policy does not diverge; preserve executor behavior exactly.
    - *Rejected:* A duplicate file-editor special case — the same compatibility policy would live in two shapes that can drift.
  - **(5570) Parameterize the existing compatibility pattern tests over executor and file-editor:** Shared pattern tests over copied per-role tests — verifies parity with less duplicated setup; add distinct file-editor cases only for unique behavior. `TestLegacyBundleNamedAfterNewRole` (`tier_routing_compat_test.go:239-296`) already loops role names; parameterize `TestWhiteboardExecutorPreservesStoredRoutes` (`:300-335`) and `TestWhiteboardExecutorProjectPointers` (`:337-378`) over both names.
    - *Rejected:* Copied per-role tests — duplicated setup drifts from the executor baseline.
  - **(5571) Dangling file-editor guidance recommends the existing implement:small route as explicit user-selected fallback:** Existing implement:small guidance over executor-specific `@lead.medium` or silent rewrite — matches file-editor's `tier: small` / `tier-parent: implement:*` without relying on the unavailable new role; never rewrites stored refs. Group-route syntax is `<node-or-bundle>:<size|*>` (`tier_routing.go:269-273`); dot syntax denotes a harness (`:275-279`). Executor precedent error text: "store a whiteboard-executor node before referencing it or use @lead.medium directly" (`tier_routing_compat.go:146-148`).
    - *Rejected:* Executor-specific `@lead.medium` guidance (does not match file-editor's tier/parent) and silent rewriting of dangling references (contradicts (5566)'s dangling-preserving path).
- **Additive `modes` exposure on Tier Routing API (`mcp/dashboard_tier_routing.go`):**
  - Add `Modes []string \`json:"modes,omitempty"\`` to `dashboardTierNode` (`agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:77-93`), populated from `wsrsrc.PlaybookTierRole.Modes` (defaulting to `["wsflow"]` for untagged roles; user-defined custom groups carry no mode restriction so Child 5 keeps them visible across all mode filters).
  - Also pass `modes` through `agent.tiers` discovery output when mode-filtered, while preserving graceful degradation if stored `agent.tier_routing` configs reference hidden/other-mode roles (aligning with `261210-chore-hide-deprecated-implementer-playbook-from-discovery`).
  - **(5558) Carry mode metadata through the existing internal packaged-role conversion:** Extend `wsrsrc.PlaybookTierRole` -> `mcp.tierRolesFromDeclarations` -> `wsconfig.TierRole` -> `wsagent.Options.TierRoles` -> `wsagent` routing/discovery output with additive in-memory metadata fields as needed. Prefer extending the existing internal carrier over a second role lookup/map, and never serialize modes into the persisted `agent.tier_routing` schema. This decision is confined to Child 3.
- **Compatibility tier — T0 (transparent), patch-safe on `develop`:**
  - Old binaries parse `modes:` block-list YAML frontmatter into `PlaybookMeta.Extra["modes"]` with zero error (`wsrsrc/loader.go:311-367`, `wsrsrc/wsrsrc.go:52-53`, `wsrsrc/frontmatter.go:67-72`).
  - `agents-plugin-wsflow/rsrc/manifest.json` stays `schema_version: 1` (`wsrsrc/manifest.go:22-38`) with regenerated SHA-256 hashes for modified/new playbooks, so old binaries pass manifest validation cleanly.
  - `dashboardTierNode.Modes` is an additive JSON response field ignored by older clients; `agent.tier_routing` stored config schema (`wsconfig/tier_routing.go:127-139`) is completely untouched.
  - The new `file-editor` role joins the role inventory through the existing stored-value compatibility path (`tierRolesAfterBundles` plus the `whiteboard-executor` dangling-reference guard), keeping stored `agent.tier_routing` values T0-transparent in both directions: a pre-existing bundle named `file-editor` keeps loading on the new binary, and newly saved `file-editor` references stay safe on older readers (decision (5566)).

## Constraints

- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — new and edited playbooks must be strictly downstream-first.
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`) — regenerate `rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`) and run asset/bundle parity tests.
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`).
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`).
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`).
- Preserve `wsrsrc/tier_roles_test.go` naming rule (`tier-role` equals playbook name or `"playbook-" + name`; `description` required; `tier` requires `tier-role`).

## Prior Decisions

- `fc330ecb4b` (2026-12-18, commit): "T0 remains prose and emitted instruction changes only; resource manifest field shape, wire interfaces, stores, and protocols are unchanged." — bearing: constrains
- `9f4226d8c5` (2026-12-18, commit): "T0 transparent, 100% downstream-neutral, no wire/store/schema/manifest-field changes." — bearing: constrains
- `261218-epic-workflow-mode-vanilla-and-registry` (2026-12-18, Cross-Child Decisions): "**(5548) General rules, shared playbooks, `modes:` YAML frontmatter & Tier Routing filter:** Codify non-SW general workflow rules in the vanilla lead manual" — bearing: supports
- `d6e7b2b549` (2026-12-17, commit): "Removed mailbox: false so Mailbox defaults to enabled while preserving delegates: false, tier metadata, read-only authority" — bearing: constrains
- `261210-chore-hide-deprecated-implementer-playbook-from-discovery` (2026-12-10, Decisions): "Stored user tier-routing configs that still reference implementer must degrade gracefully without breaking settings load/save." — bearing: constrains
- `f35540b49c` (2026-12-06, commit): "Implement both phases of 261206-feat-prose-writer-playbook-and-design-group-expansion with the owner-approved Binding Prose Contract copied verbatim; ship-handler remains unchanged." — bearing: supports
- `bef91e62c4` (2026-12-02, commit): "Implement the unchanged 2026-12/02-1003-delegate plan with optional metadata and API description (T0); preserve routing data and existing classic JavaScript modules." — bearing: supports
- `4a49ba572e` (2026-12-02, commit): "Implements T0 playbook frontmatter mailbox:false opt-out per owner decision (168)=a so explore subagents hide mailbox.* tool schemas and injected mailbox hints" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig, agents-plugin-tool/internal/wsrsrc, agents-plugin-tool/internal/mcp, agents-plugin-tool/internal/wsagent, agents-plugin-wsflow/rsrc, agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md |
| scope.surface | cross-module | wsrsrc frontmatter, mcp Tier Routing API, wsagent agent.tiers, and shipped rsrc playbooks change together |
| scope.new_public_symbol | yes | dashboardTierNode.Modes additive JSON field and wsrsrc PlaybookMeta.Modes / PlaybookTierRole.Modes |
| scope.new_type_contract | yes | Modes []string plus additive modes JSON metadata on dashboardTierNode and agent.tiers |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/tier_routing_compat_test.go, agents-plugin-tool/internal/wsrsrc/tier_roles_test.go, agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go, agents-plugin-tool/internal/mcp/dashboard_tier_routing_test.go |
| complexity.reuse_points | confirmed | parseFrontmatter, TierRoles, dashboardTierNode builder, delegate-report, and prose-writer patterns |
| complexity.side_effect_risk | moderate | regenerated rsrc manifest and embedded assets accompany API and playbook discovery changes |
| risk.correctness | moderate | role counts, naming, mode defaults, and additive JSON must agree across parsers and pinned tests |
| risk.fit | moderate | existing frontmatter, tier-role, dashboard, and report contracts provide direct seams |
| risk.test | moderate | Go, Python bundle, manifest, golden, and JSON assertions must stay synchronized |
| risk.security_or_contract | moderate | T0 frontmatter, manifest schema, strict tier-routing config, and stored references must remain compatible |

## Phases

### Phase 1: Add `modes:` frontmatter support, generalize shared playbooks, add `file-editor`, and expose `modes` on Tier Routing API

1. **Extend `wsrsrc` frontmatter & `TierRoles` (`agents-plugin-tool/internal/wsrsrc/`):**
   - Add `Modes []string` to `PlaybookMeta` (`agents-plugin-tool/internal/wsrsrc/wsrsrc.go#L19-L54`) and `wsrsrc.PlaybookTierRole` (`agents-plugin-tool/internal/wsrsrc/tier_roles.go#L14-L20`).
   - Parse block-list `modes:` in `metaFromFrontmatter` (`loader.go:311-367`), validate entries against `wsflowmode.IsValid` (pending 261218-feat-workflow-mode-registry-and-scoped-config), and provide helper `EffectiveModes() []string` returning `["wsflow"]` when empty.
   - Add tests verifying block-list parsing, default `["wsflow"]` fallback, invalid-mode rejection, and old-binary `Extra` T0 round-trip behavior.
2. **Tag shared playbooks, generalize wording, and create `file-editor` (`agents-plugin-wsflow/rsrc/`):**
   - Add `modes:\n  - vanilla\n  - wsflow` to the 12 shared/internal playbooks (`explore`, `wsflow-guide`, `whiteboard-explore`, `whiteboard-executor`, `web-research`, `ops-runner`, `prose-writer`, `mockup-writer`, `file-editor`, `compaction-summary`, `worker-supervisor-alert`, `worker-supervisor-triage`).
   - Generalize `explore`, `ops-runner`, and `wsflow-guide` so they work cleanly in `vanilla` without assuming hidden SW tools or Git repos, while keeping full `wsflow` behavior intact.
   - Author `agents-plugin-wsflow/rsrc/file-editor/file-editor.md` following `prose-writer.md` + `delegate-report` contract, and publish the `file-editor` recommendation in the shared `Spawning helpers` section per epic decision (5555), locating its current home by search (still an entry in `lead-workflow-manual.md:76` or Child 2's extracted shared part; both landing orders were described in the initial coherence) — retained in both modes so Child 3 and Child 2 remain independent siblings.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`schema_version: 1`) and embedded package assets via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`.
3. **Expose `modes` on Tier Routing API & update inventory tests (`internal/mcp/`, `internal/wsagent/`, `internal/wsrsrc/`):**
   - Carry `Modes` through `mcp.tierRolesFromDeclarations` into additive in-memory `wsconfig.TierRole`/graph-node metadata, then through `wsagent.Options.TierRoles` into routing/discovery output. Populate `dashboardTierNode.Modes` in `dashboardTierRoutingScopedViewForLead` (`agents-plugin-tool/internal/mcp/dashboard_tier_routing.go#L184-L197`) and include `modes` metadata on `agent.tiers` discovery responses (`agents-plugin-tool/internal/wsagent/agent_tools.go`). Prefer extending the existing internal carrier over a second role lookup/map; never serialize modes into `agent.tier_routing`.
   - Ensure `agent.spawn_playbook` and `ws/playbook.read` / `render` continue working for stored references and respect mode visibility cleanly without breaking `agent.tier_routing` strict decoding.
   - Update `shippedTierRoleInventory` (`wsrsrc/tier_roles_test.go:88-124`) and `packagedTierGroupMapping` (`mcp/tier_groups_packaged_test.go:14-23,50-52`) for `file-editor` (30 group-mapped roles across 8 groups + 1 direct `@lead.medium` + 4 parentless = 35 total shipped roles) and add assertions verifying the exact `vanilla`-tagged role count and `dashboardTierNode.Modes` JSON output.
4. **Join the stored-value compatibility path for `file-editor` (`internal/wsconfig/`, per decisions (5566), (5569), (5570), (5571)):**
   - Add `file-editor` to `tierRolesAfterBundles` (`agents-plugin-tool/internal/wsconfig/tier_routing_compat.go:26-31`) and replace the retired executor-only dangling-reference branch (`missingExecutorTarget`'s hardcoded `executorTierRole` check, `tier_routing_compat.go:139-148`; `CheckProjectTierRoutingWrite` stranded-reference guard, `tier_routing.go:1082-1088`) with the shared map-driven after-bundle-role guard keyed by the same compatibility metadata (`tier_routing_compat.go:209-228`), preserving executor behavior exactly. Stored schema stays unchanged; no new T3 boundary.
   - Parameterize the shared compatibility pattern tests over executor and file-editor — `TestLegacyBundleNamedAfterNewRole` (`tier_routing_compat_test.go:239-296`), `TestWhiteboardExecutorPreservesStoredRoutes` (`:300-335`), `TestWhiteboardExecutorProjectPointers` (`:337-378`) — preserving every pre-existing executor case and adding distinct `file-editor` cases only for unique behavior, covering legacy load (a pre-existing custom bundle named `file-editor` keeps loading beside the packaged role), unrelated save (an unrelated save never breaks the preserved bundle), and old-reader-safe refs (newly saved `file-editor` references an older reader cannot resolve are guarded with the explicit `implement:small` fallback guidance, never silently redirected).

**Verification boundary:**
- `go -C agents-plugin-tool test ./internal/wsrsrc ./internal/wsconfig ./internal/mcp ./internal/wsagent ./internal/wsdashboard ./internal/wstestutil` (including `TestShippedManifestUpToDate`, `TestTierRoles*`, `TestPackagedTierGroup*`, `TestLegacyBundleNamedAfterNewRole`, `TestWhiteboardExecutorPreservesStoredRoutes`, `TestWhiteboardExecutorProjectPointers`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
- Run `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` and verify `git diff` confirms `rsrc/manifest.json` stays `schema_version: 1`, zero `<!-- ws:playbook-meta -->` or `agent.tier_routing` schema changes occurred, and the parameterized compatibility tests keep every pre-existing executor case passing ((5570)).

### Result (2a78a476a6) - 2026-12-22

Implemented the complete phase in seven commits (`62edfe952a696d676bf7c772d9eb9507673b0694..2a78a476a619f0e4a5f6c978f528a978ea3a35da`). Added validated block-list mode metadata with the legacy `wsflow` default, defensive copies through the existing role/graph carriers, additive dashboard/agent discovery metadata, and caller-mode filtering of packaged role offers. Full graphs and explicit/stored route resolution remain available across mode changes; persisted routing schema is unchanged. Tagged the 12 shared/internal playbooks, generalized shared reader/operations guidance, and shipped the bounded `file-editor` delegate with after-bundle compatibility, guarded old-reader references, manifest entries, goldens, and generated metadata.

Decisions:
- The existing shared after-bundle missing-target guard was already refactored on the base; registered `file-editor` there rather than recreating the retired executor-only helper. Inventory counts include the MCP-only synthetic `decision` role (35 resource roles; 36 MCP roles).
- The lead explicitly approved `file-editor` as `role: delegate`, using the same bounded permission/profile path as prose-writer; it remains unable to delegate. Safety tests cover both modes, live toggles, default/read-only, workdir-write, inherited full, parent ceilings, credential/tool scope, and independent file-write permission observations. The latter compose the real FileWriteSession permission fixture with actual spawn/profile checks because the fake hosted runner lacks a live daemon conversation binding.
- Compatibility is T0; scenario Row 72 records old/new readers and writers. Manifest schema stays 1, strict identity markers stay unchanged, and mode metadata is not persisted in `agent.tier_routing`. The shared Spawning helpers seam remains order-independent with Child 2.

Verification (all listed passing checks exited 0; 0 warnings):
- `go generate ./...`, `go vet ./...`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- `python3 -m unittest discover agents-plugin-wsflow/tests`: 272 tests, 5 existing platform/fixture-gated skips; 8 expected negative-fixture launcher diagnostics, no warnings.
- MCP catalog/golden/return-shape/Code Mode parity checks: pass; full-lead brief catalog **31,972 / 32,000 bytes**, 28 bytes spare.
- Focused short `-race` checks across `wsrsrc`, `wsconfig`, `wsagent`, `mcp`, and `wsdashboard` covering modes, live caller mode, file-editor authority, inventory, packaged groups, and preserved legacy references.
- Unfiltered `-short` suites for `wsrsrc`, `wsconfig`, `wsagent`, `wstestutil`, and `wsdashboard`: pass, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- MCP unfiltered `-short` run `exec_virtuous-cheddar-headsman`: package-wide 10-minute timeout while tests continued progressing (active test only 2 seconds); no assertion failure before timeout. Retry `exec_sprint-stark-superhero` with `-parallel=8 -timeout=20m` completed in 936 seconds with the sole known pre-existing failure `TestCodeModeCatalogVisibilityParityAndMemoryCache`: process-global counter observed 3 unrelated file operations. The same test passed isolated `-count=3` (`exec_stunt-limit-venomous`). Lead supplied untouched-base reproduction (3/20 on `494c762a55`, dogfood batch #292/id270), and a fresh read-only source audit confirmed no new I/O on the warmed catalog-cache path (`code_mode_catalog.go:279-352`). Lead directed no unrelated cache edit or third broad retry. These failures remain explicit verification limitations.
- `git diff --check`: pass. No UI/browser surface changed.

Review: lead selected **full**. Fresh same-daemon read-only `code-review-correctness:large`, `code-review-fit:large`, `code-review-test:large`, and `code-review-performance:large` independently reviewed the exact seven-commit range above; all four verdicts clean with no findings. All four clean receipts were recorded (correctness 13:04:56Z, fit 12:57:51Z, test 12:51:36Z, performance 12:53:47Z). Every findings artifact was inspected; no reviewer emitted an escalation signal. No second round or repair was needed.

Omitted: a third unfiltered MCP retry and unrelated cache changes per the lead's verified pre-existing-flake disposition; unfiltered broad race/browser suites do not match this bounded surface. Reviewers used supplied test evidence and did not duplicate suites. No unresolved implementation or review findings.

Dogfood observations relayed to the lead: the known global-counter test flake; child ws/do call-shape mistakes recovered with `code` and direct ws returns; large read/grep output spooled to scratch and was read in narrowed slices; a bounded reviewer explorer failed to converge (15 minutes/186 calls), recovered through mailbox stop-and-synthesize because reviewer interruption was unavailable. The call-shape/output-budget observations did not establish a runtime defect or leave a coverage gap.

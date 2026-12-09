---
title: "우상단 에이전트 배지 HUD 호버 카드 리워크 및 플레이북·역할·권한 T0 노출"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: c5c314a54cd1e346
sage-review-design-reviewed: c5c314a54cd1e346
completed: 2026-12-09
---

# Rework Top-Right Agent Badge HUD Hover Card and Expose Playbook, Role, and Authority (T0)

## Background

The top-right agent badge HUD hover card (`#hud-tooltip`) currently duplicates opaque tier metadata (e.g., `"medium small · agy.small"`), repeats long titles, and displays noisy `/s/slug` paths while hiding the structured context an operator needs when scanning active agents: which playbook spawned the agent, its role (`worker`, `lead`, etc.), and its authority level (e.g., `workdir-write`). Furthermore, `wsagent.Record` already persists playbook credential scope/lineage and native permission mode (`agents-plugin-tool/internal/wsagent/record.go#L55-L55`, `agents-plugin-tool/internal/wsagent/record.go#L140-L141`, `agents-plugin-tool/internal/wsagent/agent_playbook.go#L52-L58`), while effective authority lives in the canonical permission selection store and runtime state, leaving `wsagent.Record` lacking only the proposed `playbook` and `role` display fields for both `agent.spawn_playbook` and `playbook.render` -> `agent.spawn` flows.

This ticket reworks `#hud-tooltip` to match the approved **Option A (layered structure card)** visual reference (`ai-docs/assets/mockups/261209/agent-hud-hover-rework/index.html`, with sibling `styles.css` and `app.js`, landed on `impl/develop/mockup-agent-hud-hover-rework` `7ee18db8f`) and adds T0-transparent playbook/role persistence on `wsagent.Record` plus zero-I/O playbook/role/authority propagation through `AgentRecordSnapshot` to `HUDNode`.

## Decisions

- **(3130)=a, amended by (3145)=a — T0 additive `playbook`/`role` persistence on `wsagent.Record` and RAM-only canonical `authority` projection for both `agent.spawn_playbook` and `playbook.render` -> `agent.spawn`:**
  Persist ONLY T0 additive `omitempty` fields (`playbook`, `role`) on `wsagent.Record` — do NOT add `authority` to persistent `wsagent.Record` (preserving the no-permission-field-on-Record invariant of `261115-feat-ws-permission-profile` Decision 8 and `261209-feat-werkschaft-native-auto-permission-mode`):
  1. `agent.spawn_playbook`: populate `playbook` (bare stem from `ref.Stem`) and `role` directly from the in-memory `ref` and `Role`.
  2. `playbook.render` -> `agent.spawn`: auto-inject a dedicated standalone metadata comment line (distinct from `PlaybookNoMailboxMarker` `<!-- ws:playbook mailbox=false -->` so exact whole-line matching in `agent_playbook.go#L70-L73` is preserved, e.g. `<!-- ws:playbook-meta stem=<stem> role=<role> -->`) at the top of the rendered prompt body (following the existing web-research and mailbox prompt-comment markers; sublead instead writes a key-directory marker file: `agents-plugin-tool/internal/wsagent/web_research.go#L15-L15`, `agents-plugin-tool/internal/wsagent/agent_playbook.go#L68-L70`, `agents-plugin-tool/internal/mcp/playbook_render.go#L250-L259`), parsed by `agent.spawn` from the resolved `system` prompt (`system_prompt` / `system_prompt_path`, `agent_spawn.go#L142-L153`) with zero opaque filename parsing.
  Cleanly omit `playbook` and `role` on `wsagent.Record` for legacy or non-playbook sessions (see `(3140)` for display precedence). Project `authority` strictly from authoritative RAM/existing state (already-loaded `permissionSelection` slot / `appliedLevel()`, never triggering `cachedPermissionSelection`/`loadLocked`, fallback: `State.PermissionLevel` -> `Record.MCPEnv[EnvPermissionLevel]` -> mapped `Record.PermissionMode` -> omitted when unknown).
  - *Rejected:* Opaque filename parsing (`<runID>-NN-<stem>.md`), recording only on `agent.spawn_playbook`, or Option (b) keeping a persistent `Record.Authority` field on `wsagent.Record` (breaks `261115`/`261209` invariants and goes stale on settings/`agent.grant` changes).

- **(3131)=a — Structured chip exposure retiring duplicated tier strings and `/s/slug` noise:**
  Expose playbook name + role + authority chips (e.g., `ticket-worker-elevated` · `worker` · `workdir-write`; non-playbook agents show role/authority only; leads show `lead`), retiring opaque `"medium small · agy.small"` duplication, repeated long titles, and `/s/slug` noise.

- **(3138)=a — Option A 2-zone semantic layered card:**
  Adopt **Option A — 2-zone semantic layered structure card** (`ai-docs/assets/mockups/261209/agent-hud-hover-rework/index.html`, commit `7ee18db8f`): header with title clamped to max 2 lines and state pill; Zone 1 identity chip row (`.v-ident`) for playbook, role, and authority; Zone 2 runtime card (`.v-run`) with 3-column labelled spec grid (`model`, `effort`, `tierSource`) and activity stats (`elapsed`, `done`, `failed`, `tps`); context bar with inline compaction; footer with parent lineage crumb, open hint, and worktree + branch chip.
  - *Rejected:* Option B (compact 2-row density hiding branch in a nested tooltip) and Option C (2x2 fixed meta grid).

- **(3139) [auto-confirmed: announced/technical] — Effective `authority` source and live grant-update semantics (aligned with `(3145)=a`):**
  Derive projected `authority` strictly from canonical permission state — never from playbook `ref` or `Role` (per `261130-feat-ws-agent-spawn-inline-playbook`, playbooks declare a credential role and model tier with no enforced process authority in frontmatter) and never from a duplicated `Record.Authority` field (per `(3145)=a`, `261115`, `261209`). At HUD projection time, read ONLY an already-loaded RAM `permissionSelection` slot (`capabilityGrants.appliedLevel()`, `agents-plugin-tool/internal/wsagent/capability_grant.go#L68-L76`, `permission_store.go#L19-L52`, never calling `cachedPermissionSelection`/`loadLocked`) so applied `agent.grant` elevations/revocations and settings changes appear immediately with zero extra file I/O, falling back in order to `State.PermissionLevel` (`runner_state.go#L116-L117`) -> `Record.MCPEnv[EnvPermissionLevel]` (`agent_tools.go#L44`) -> mapped `Record.PermissionMode`.
  - *Rejected:* Deriving `authority` from playbook `ref`/`Role` (not in playbook schema), calling `cachedPermissionSelection` on HUD render (violates zero extra file I/O), or showing stale spawn-time-only authority after settings/`agent.grant` changes.

- **(3140) [auto-confirmed: announced/technical] — Persistence omission vs HUD display precedence for non-playbook, lead, and legacy/native sessions:**
  Reconciling `(3130)=a`/`(3145)=a`, `(3131)=a`, `(3138)=a`, and Option A mockup `SCENARIOS[3]` (`no-playbook`: `playbook: null, role: "lead", authority: "full"`):
  - Persistence (`wsagent.Record`): omit `playbook` and `role` (`omitempty`) for legacy and non-playbook sessions; persist no `authority` field on `wsagent.Record`.
  - Projection (`HUDNode`): `playbook` projects solely from `Record.Playbook` as the bare playbook stem (matching all 5 approved Option A mockup scenarios; tier/size lives in Zone 2's `tierSource`; chip omitted when empty); `role` precedence is (1) `Record.Role` if non-empty, (2) `"lead"` when `Record.Lead` is true, (3) `"worker"` for non-lead hosted workers without a playbook role, (4) empty (chip omitted) when unknown; `authority` precedence is (1) already-loaded RAM `permissionSelection` slot (`capabilityGrants.appliedLevel()`, never invoking `cachedPermissionSelection`/`loadLocked`), (2) `State.PermissionLevel`, (3) `Record.MCPEnv[EnvPermissionLevel]`, (4) mapped `Record.PermissionMode`, (5) empty (chip omitted) when unknown (including harness-native subagents with no `wsagent.Record`). Preserve separate tooltip behavior for native-agent and exec badges.
  - *Rejected:* Omitting `role`/`authority` chips for non-playbook agents or leads (contradicts `(3131)=a` and the approved mockup), rendering `stem:group:size` in the playbook chip, or rendering placeholder/broken chips when fields are empty.

## Constraints

- **Compatibility Tier — T0 transparent (patch-safe; T2 recovery on ephemeral `wslive` snapshot rewrite):**
  - `wsagent.Record` (`agents-plugin-tool/internal/wsagent/record.go#L321-L379`, legacy preservation fixture `testdata/permission-legacy/wsagent-record.go.txt#L134-L169`): additive top-level `omitempty` fields (`playbook`, `role`) are ignored by older readers and preserved verbatim in `rec.unknown` on rewrite; reopening with a newer binary retains them intact. Older writers omit them and newer readers decode empty strings and fall back cleanly (T0). No `authority` field is added to `wsagent.Record`.
  - Rendered prompt marker `<!-- ws:playbook-meta ... -->`: standalone Markdown comment line distinct from `PlaybookNoMailboxMarker` (`agents-plugin-tool/internal/wsagent/agent_playbook.go#L67-L73`), ignored by older runners (T0).
  - `AgentRecordSnapshot` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go#L228-L260`) and `HUDNode` (`agents-plugin-tool/internal/wsdashboard/pageview_hud.go#L32-L95`): RAM / rendered-HTML projections only, never persisted on disk (T0).
  - `wslive.Agent` (`agents-plugin-tool/internal/wslive/snapshot.go#L394,L560`, `ring_store.go#L480,L528,L1028`): decoded via plain `json.Unmarshal` without `DisallowUnknownFields`, so older readers ignore unknown fields; if an older daemon rewrites an ephemeral snapshot file, reopening with the new daemon re-projects `playbook`/`role`/`authority` from the durable `wsagent.Record` and `permissionSelection` (patch-safe).
- **Visual Style (`ai-docs/manuals/dashboard-style.md`):** Borderless Material tonal surfaces, canonical CSS tokens, and WCAG AA contrast across both dark and light themes.
- **Performance (`ai-docs/manuals/performance.md`):** Zero extra per-node file I/O on HUD render; project all new fields from the in-memory `AgentRecordSnapshot` / `wslive.Agent` state.
- **i18n Lockstep:** All 11 `internal/wsi18n/tables/*.json` locale tables must be updated in lockstep (`TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`).
- **Applicable Manuals:** `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/live-ui-workflow.md`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 5abb0cb3 (2026-12-09, commit): "hudReconcile places lead-owned groups first in .hud-roots and offsets agent indices so agents are not marked moved (ring phases survive)" — bearing: constrains
- e35da01e (2026-12-06, commit): "Approved Option D geometry is copied from the mockup, with scoped classes and existing theme/idle behavior" — bearing: constrains
- 261130-feat-ws-agent-spawn-inline-playbook (2026-11-30, Decisions): "Playbooks declare a credential role and model tier, with no enforced process authority in frontmatter" — bearing: constrains
- 261115-feat-ws-permission-profile (2026-11-15, Decision 8): "Explicit permission selection lives only in the permission selection store (`permission.json` / SQLite `wsmeta.PutPermission`); no field is added to Record, Profile, registration or key records" — bearing: constrains
- 261209-feat-werkschaft-native-auto-permission-mode (2026-12-09, Strategy storage): "Reaffirms that permission fields are not added to `wsagent.Record`" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/playbook_render.go, agents-plugin-tool/internal/wsdashboard/pageview_hud.go, assets/dashboard-hud.js, assets/dashboard-composer.css, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | wsagent.Record → AgentRecordSnapshot → wslive.Agent → HUDNode; rendered prompt metadata crosses render/spawn |
| scope.new_public_symbol | yes | exported Playbook, Role fields on Record; Playbook, Role, Authority fields on AgentRecordSnapshot, Agent and HUDNode |
| scope.new_type_contract | yes | additive JSON fields and machine-readable ws:playbook prompt comment |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/playbook_render_test.go, internal/wsdashboard/pageview_hud_test.go, internal/wsdashboard/testdata/hud.browser.cjs, internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | AgentMetadataHost RAM lookup in agents-plugin-tool/internal/wsdashboard/agent_sessions.go; prompt markers in internal/wsagent/agent_playbook.go and web_research.go; hudShowTooltip in assets/dashboard-hud.js |
| complexity.side_effect_risk | moderate | shared render and spawn paths feed multiple harnesses and credential scopes |
| risk.correctness | moderate | metadata must survive both spawn flows and cold persistence without confusing credential scope and process authority |
| risk.fit | moderate | hover rework shares rendering with native agents and exec badge tooltips; preserve their separate behavior |
| risk.test | moderate | existing browser tests assert tooltip selectors and content; theme and five-scenario acceptance needs new assertions |
| risk.security_or_contract | moderate | authority display must reflect effective process permissions without changing credential admission; additive record and prompt contracts require compatibility verification |

## Phases

### Phase 1: Playbook/Role/Authority T0 Metadata Propagation and Option A HUD Hover Card Rework

Implement end-to-end metadata capture, zero-I/O HUD projection, Option A hover card UI, 11-locale i18n updates, and automated + visual verification:

1. **Backend metadata capture & projection:**
   - Add `omitempty` `playbook` and `role` fields ONLY to `wsagent.Record` (do NOT add `authority` to persistent `wsagent.Record` per `(3145)=a`, `261115-feat-ws-permission-profile` Decision 8, and `261209-feat-werkschaft-native-auto-permission-mode`), and add `playbook`, `role`, and `authority` to `AgentRecordSnapshot`, `wslive.Agent` (where live agent rows carry them), and `HUDNode` (`agents-plugin-tool/internal/wsdashboard/pageview_hud.go`).
   - Populate `playbook` (bare stem) and `role` in `agent.spawn_playbook` from the in-memory playbook ref (`ref.Stem`) and `Role`.
   - In `playbook.render` (`agents-plugin-tool/internal/mcp/playbook_render.go`), auto-inject a dedicated standalone metadata comment line (distinct from `PlaybookNoMailboxMarker` `<!-- ws:playbook mailbox=false -->` so exact whole-line matching in `agent_playbook.go#L70-L73` is preserved, e.g. `<!-- ws:playbook-meta stem=<stem> role=<role> -->`) at the top of the rendered prompt body; parse it in `agent.spawn` from the resolved `system` prompt (`system_prompt` / `system_prompt_path`, `agent_spawn.go#L142-L153`) with zero filename parsing, leaving `playbook`/`role` omitted on `Record` for legacy/non-playbook sessions. Treat this prompt-comment marker strictly as display-only metadata (never grants credentials or authority; authority never derives from it).
   - Project `playbook` (bare stem), `role`, `authority`, and existing `tierSource` into `HUDNode` strictly from in-memory snapshots and authoritative RAM permission state — reading ONLY an already-loaded `permissionSelection` slot (`capabilityGrants.appliedLevel()`, never calling `cachedPermissionSelection`/`loadLocked`), falling back in order to `State.PermissionLevel` -> `Record.MCPEnv[EnvPermissionLevel]` -> mapped `Record.PermissionMode` -> omitted when unknown — following `(3139)`/`(3140)`/`(3145)=a` (zero extra per-node file I/O).

2. **Frontend `#hud-tooltip` Option A rework & i18n:**
   - Rework `#hud-tooltip` rendering in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js`, styling in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (or dedicated HUD CSS if split), and markup in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` / `pageview_hud.go` to match Option A (`ai-docs/assets/mockups/261209/agent-hud-hover-rework/index.html`, commit `7ee18db8f`):
     - Header with harness emblem, title clamped to max 2 lines, and state pill.
     - Zone 1 identity chip row (`.v-ident`) for `playbook`, `role`, and `authority` (omitting absent chips cleanly; non-playbook agents show role/authority only; leads show `lead`; preserving separate behavior for native-agent and exec badge tooltips).
     - Zone 2 runtime card (`.v-run`) with 3-column labelled spec grid (`model`, `effort`, `tierSource` — retiring `"medium small · agy.small"` duplication) and activity stats (`elapsed`, `done`, `failed`, `tps`).
     - Context bar with inline compaction, and footer with parent lineage crumb (retiring repeated self-title and `/s/slug` noise), open hint, and worktree + branch chip.
   - Update all 11 `internal/wsi18n/tables/*.json` locale files in lockstep for any new or changed UI strings.

3. **Verification:**
   - Go unit tests covering `wsagent.Record` T0 serialization/omission and unknown-member preservation, `playbook.render` standalone metadata marker injection (confirming coexistence with exact whole-line `PlaybookNoMailboxMarker`) & `agent.spawn` extraction from `system_prompt`/`system_prompt_path` (including display-only trust test confirming marker never influences authority or credentials), `agent.spawn_playbook` bare-stem recording, live `agent.grant` effective-authority projection without loading unloaded slots, `(3140)` precedence for lead/non-playbook/legacy/native rows, `HUDNode` zero-I/O projection, and `internal/wsi18n` key tests (`TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`).
   - Chromium Playwright browser tests (`hud.browser.cjs` / new HUD hover tests) verifying dark and light themes, chip combinations (playbook worker, non-playbook agent, lead, native/exec tooltip preservation), 2-line title clamping, and lineage/worktree footer.
   - Side-by-side visual capture comparison against the approved Option A mockup (`ai-docs/assets/mockups/261209/agent-hud-hover-rework/index.html`) across both dark and light themes and all 5 scenarios.

### Result (0c2ef33a0) - 2026-12-09

Landed on `impl/develop/crave-polio-duly` (`1fadf6813..0c2ef33a0`):

- **Spine (`81a47b5b7`)**: `wsagent.Record` gained `omitempty` `playbook`/`role` and no `authority` field. Unknown-member preservation is unchanged. `AgentRecordSnapshot`, `HUDNode`, and `wslive.Agent` each gained `Playbook`/`Role`/`Authority`. `PlaybookMetaMarker`/`ParsePlaybookMeta` live in `wsagent/agent_playbook.go`.
- **Capture (`ccaa481b0`)**: `playbook.render` injects a standalone `<!-- ws:playbook-meta stem=<stem> role=<role> -->` line. It is separate from the whole-line `PlaybookNoMailboxMarker`, which keeps matching. `agent.spawn` parses the marker from the resolved `system_prompt`/`system_prompt_path`, never from filenames. `agent.spawn_playbook` records the bare `ref.Stem` and role through `SpawnSpec`. The marker is display-only, and a trust test pins that it never affects authority or credentials. Six harness-wording golden files were refreshed for the new line.
- **Projection (`1a902f206`, `0c2ef33a0`)**: `Runner.AgentRecord` mirrors playbook/role and projects authority only from RAM. It reads an already-loaded permission slot (applied grants; BaseLevel makes `appliedLevel` authoritative after revocation), then falls back to resident `State.PermissionLevel`, `MCPEnv[EnvPermissionLevel]`, the existing `PermissionPolicy.legacyLevel(PermissionMode)`, and finally omits the chip. It never creates or loads a slot. `projectHUDIdentity` (`wsdashboard/pageview_hud_identity.go`, called from `page_reader.readSessionWith`) applies (3140): a bare-stem playbook, role = record role, else `lead`, else `worker`, and a native bypass. Tests assert zero file I/O. After performance review, the slot read uses `TryLock` with a `displayAuthority` atomic cache, so a HUD read never waits on a permission write that is persisting to disk or SQLite.
- **UI (`406598e2b`)**: the new `frontend/src/hud-card.ts` builds into `hud-card-classic.mjs` (`window.WsHudCard`), styled by a dedicated `assets/dashboard-hud-card.css`. Agent rows in `dashboard-hud.js` render the Option A card:
  - header: emblem, 2-line clamped title, and state pill;
  - `.v-ident` chips for playbook, role, and authority;
  - `.v-run` spec grid for model, effort, and tier source, plus stats;
  - context bar with inline compaction;
  - footer: lineage crumb, open hint, worktree/branch chip.

  Exec-badge and folded tooltips are unchanged. Native rows use the card and keep their native badge and lifecycle line. Eight new `js.hud.{auth,card}.*` keys were added to all 11 locale tables.

Verification (local Mac, `WS_*` stripped):

- **Frontend:** `node build.mjs` built 51 bundles; `npm run verify` 2851 pass / 0 fail.
- **Build and vet:** `go build ./...`, `go vet ./...`, and `GOOS=windows GOARCH=amd64 go vet` on wsagent/mcp/wsdashboard/wslive all OK. `TestTestwaitRatchet` OK.
- **Race tests:** `-race` passes for wsi18n and wslive, and for the focused wsagent, mcp, and wsdashboard sets (identity, authority, permission store, grants, playbook meta/render, harness-wording goldens, HUD, assets).
- **Leaf full-suite runs:** full wsagent `-race` (minus the pre-existing hang `TestDeadBindingCheckoutDeleteWhileReleasePublishesEndedRow`) PASS; full wslive `-race` PASS.
- **Browser tests:** Chromium Playwright `TestHUDCardBrowser` plus the updated `hud.browser.cjs`, native-roster, and exec-badge suites pass.
- **Visual comparison:** all 5 scenarios × dark/light compared against the mockup; all 10 match after a worktree-chip clipping fix. Captures are in the session report-paths cache (`hud-card-visual-shots/compare-*.png`).
- **Failures present on the base branch before this change:**
  - mcp: `TestExecAsyncTurnEndContract`, `TestLeadDelegateReadContract`, `TestDevOnlyDiscovery`, `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence` (reproduced at `1fadf6813`).
  - wsdashboard: `TestCSSInfiniteAnimationBudget`, `TestFrontendHistoryBoundedContracts`, `TestFreshSessionLoadClient`, `TestFrontendSettingsNav`.
  - Browser: `TestExecHUDReviewBrowser` fails on base. `TestExecHUDBrowser` depends on test order after `TestHUDOrgChartBrowser` (passes alone, same on base).

Decisions:

- The runner does not populate identity on `wslive.Agent` rows; HUD fields copied from them are fallback only.
- Cold closed summaries may drop playbook/role.
- The marker grammar is strict: malformed lines are skipped and the first valid marker wins.
- The lead crumb always shows the lead.
- The state pill uses the existing ring colors.
- Review: lite review clean. The performance review raised one Important finding (HUD authority projection waited on persistence locks), fixed in `0c2ef33a0`.

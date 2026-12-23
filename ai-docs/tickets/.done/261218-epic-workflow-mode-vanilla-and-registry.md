---
title: 워크플로우 모드(Vanilla/wsflow) 도입 및 확장형 모드 레지스트리 에픽
sage-review-design: completed
sage-review-design-reviewed: 5746254a0a1204c7
completed: 2026-12-23
---

# Workflow Modes (`vanilla` / `wsflow`) and Extensible Mode Registry

## Scope

Introduce first-class workflow modes in Werkschaft / `ws-mcp` so non-software teams (such as mechanical/CAD design teams working in plain folders on Git-less Windows PCs) can use Werkschaft in a clean, jargon-free **`vanilla`** mode while software engineering teams retain the full **`wsflow`** workflow without regressions.

This epic delivers Phase 1 of the mode architecture:

1. **Extensible 7-slot mode registry & 4-tier scoped config (`workflow.mode`)** — zero-internal-dep leaf package `internal/wsflowmode`, built-in `wsflow` and `vanilla` mode specs, 4-tier scoped `workflow.mode` (`session > project > repo > global > builtin=wsflow`), Git-less Windows plain-folder / project-scope resolution fix, and automatic plain-folder fallback to `vanilla` with fallback metadata.
2. **Vanilla tool hiding, slim lead manual & clean initial context** — hide and block all 30 SW-workflow MCP tools in `vanilla` across all four discovery/dispatch surfaces, cut the rendered lead workflow manual from its measured 61,456-byte baseline (`agents-plugin-tool/internal/mcp/hosted_render_test.go:136-158`) to a ~12 KB target in `vanilla` while codifying general working rules (manualizing recurring user instructions, minimizing direct exploration / appropriate delegation), and strip SW-only initial-context warnings while keeping `# Manuals` and `# Notes`.
3. **Playbook `modes:` frontmatter metadata, shared playbook generalization & lightweight file-edit worker** — T0-compatible block-list YAML frontmatter `modes:` on bundled playbooks (with regenerated `rsrc/manifest.json`), de-SW wording for shared playbooks, one new lightweight general file-edit worker playbook (`file-editor`), and additive `modes` exposure on the Tier Routing API (`dashboardTierNode`).
4. **Session launch-mode pinning & forced-rotation compaction apply banner** — pin effective launch mode on live sessions (`Record` additive T0 field), push event-driven launch-vs-effective mode mismatch state over existing SSE/WebSocket streams (zero polling), render a chat-bottom inline banner before `#qcbox`, and trigger forced-rotation compaction (`compactRequest{rotate: true, forceRotate: true}` + `restartProcess`) via a dedicated AgentHost action endpoint so both `instructions.md` and `<tool-catalog>` refresh across Claude, Codex, AgY, Pi, and Werk regardless of `compaction.lead_mode`.
5. **Home Page 0 mode selector, Vanilla Tutorial Hub, Settings scope UI & Tier Routing mode filter chips** — implement the approved interactive Home Page 0 global mode selector (`ai-docs/assets/mockups/261217/workflow-mode-page0/index.html`), adapt the Tutorial Hub for `vanilla` (hiding SW-only Advanced chapters and using non-SW wording), surface the non-git fallback badge, add 4-tier `workflow.mode` Settings controls, and add mode filter chips to the shared `WsSettingsTierRouting` graph editor (with all 11 `wsi18n` locale tables updated).

## Non-Scope

- User-authored or marketplace-installed custom workflow mode plugins (Phase 1 establishes the internal `wsflowmode` registry seam only; external/custom mode packs are deferred to a future epic).
- Replacing or migrating `workflow.profile` (`direct`/`orchestrate`) or per-role manual modularization (`261117-feat-role-scoped-workflow-context`); `workflow.mode` is an independent axis.
- Removing or breaking standalone `WS_MCP_NO_AGENT=1` (`wsflow-cli`) behavior.
- Adding a new polling timer/channel in the dashboard UI for mode drift detection.
- Touching `agent.tier_routing` JSON schema (which uses strict `DisallowUnknownFields`) or the 2-field HTML `<!-- ws:playbook-meta -->` comment parser.

## Child Tickets

| Child | Status | Dependencies | Outcome |
|---|---|---|---|
| `261218-feat-workflow-mode-registry-and-scoped-config` | `done` | none | Leaf `internal/wsflowmode` 7-slot registry, 4-tier `workflow.mode` key, Git-less plain-folder/project-scope fix, non-git auto-fallback |
| `261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context` | `ready` | `261218-feat-workflow-mode-registry-and-scoped-config` | Hide/block 30 SW tools across all 4 surfaces, ~12 KB slim vanilla lead manual with codified general rules, clean initial context |
| `261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker` | `ready` | `261218-feat-workflow-mode-registry-and-scoped-config` | Block-list YAML `modes:` frontmatter (T0, manifest regen), generalized shared playbooks, new `file-editor` playbook, additive `modes` on Tier Routing API |
| `261218-feat-session-launch-mode-pin-and-forced-rotation-banner` | `ready` | `261218-feat-workflow-mode-registry-and-scoped-config`, `261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context` | Pin launch mode per live session (T0 `Record` field), event-driven mismatch banner before `#qcbox`, dedicated forced-rotation compaction apply endpoint across all 4 harnesses + Werk |
| `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui` | `ready` | `261218-feat-workflow-mode-registry-and-scoped-config`, `261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker`, `261218-feat-session-launch-mode-pin-and-forced-rotation-banner` | Approved Home Page 0 selector, Vanilla Tutorial Hub, non-git fallback badge, Settings `workflow.mode` 4-tier UI, shared Tier Routing mode filter chips + 11-locale i18n |

## Cross-Child Decisions

- **(5540) Scoped `workflow.mode` + Home Page 0 global selector:** Introduce a new independent config key `workflow.mode` supporting all four scopes (`session > project > repo > global > builtin=wsflow`), with big-card global mode selection on Home Page 0 and per-scope overrides in Settings.
  - *Rejected:* Reusing deprecated `workflow.profile` (`agents-plugin-tool/internal/mcp/config_registry.go:30-33`) or global-only `hosted.plugin_package` — both collide with existing semantics and lack the required 4-tier workspace/session scoping.
- **(5541) Plain non-git folder auto-fallback:** When the configured mode requires Git (`wsflow`) and the workspace is a plain non-git folder (including Windows PCs without `git` installed), mode resolution automatically falls back to `vanilla` and surfaces a fallback indicator/badge so users understand why `vanilla` is active.
  - *Rejected:* Hard-failing on plain folders or silently switching without a badge.
- **(5542) First-run entry & existing-user preservation:** Builtin default of `workflow.mode` remains `wsflow`, so existing users experience zero behavior change. Fresh installs (where `dashboard.onboarding_completed` is `false` and global `workflow.mode` is unset / resolved from `builtin`) open Home Page 0 first, then transition into the mode-adapted Tutorial Hub; all users can reopen Page 0 anytime.
  - *Rejected:* Forcing existing users through Page 0 or changing the builtin default to `vanilla`.
- **(5543) Extensible internal 7-slot registry seam (Phase 1):** Ship built-in `wsflow` and `vanilla` backed by a declarative 7-slot `ModeSpec` registry in a zero-internal-dependency leaf package (`agents-plugin-tool/internal/wsflowmode`) so future modes plug into the same slots without scattered `if mode == "vanilla"` checks.
  - *Rejected:* Hardcoded boolean flags (`vanilla_mode: bool`) scattered across packages, or building an external user-plugin loader in Phase 1.
- **(5544) Approved interactive UI mockup:** Home Page 0, mode cards, adapted Tutorial Hub, fallback badge, and 4-tier scope UX follow the approved mockup at `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html` (sibling `styles.css`, `app.js`, `mock-api.js`, committed at `6409d4914b` from `impl/develop/mockup-workflow-mode-page0` `9ed86a3f35`).
- **(5545) Vanilla Tutorial Hub chapter adaptation:** Hide SW-only Advanced chapters (`Worktree Management`, `Review & Quality Gates`) in `vanilla`; keep Basic chapters (`Harnesses`, `Workflow & Whiteboard`, `Companion & Tour`) and general Advanced chapters (`Playbook Tier Routing`, `Compaction`) with non-SW-friendly wording.
- **(5547) Hide and block all 30 SW tools in `vanilla`:** In `vanilla`, hide from discovery (`tools/list`, `callDiscoveryTools`, `codeModeVisibleTools`, `<tool-catalog>`, `ws/doc`) and refuse on dispatch (`callToolInternal`, `ws/do` preflight/runtime, `ChildSafeWSTools`) all 30 SW tools: `git.*` (10), `worktree.*` (4), `tickets.*` (12), `review.*` (2), `rationale.query` (1), and `route.resolve_implement` (1).
  - *Rejected:* Keeping `git.status`/`git.log` exposed in `vanilla` (they couple to ticket-index and commit-provenance internals and confuse non-SW users).
- **(5548) General rules, shared playbooks, `modes:` YAML frontmatter & Tier Routing filter:** Codify non-SW general workflow rules in the vanilla lead manual (manualizing recurring user instructions/procedures into `# Manuals`; minimizing direct exploration / appropriate delegation); generalize shared playbooks and add one lightweight general file-edit worker (`file-editor`); tag bundled playbooks with block-list YAML frontmatter `modes:` (T0 via `PlaybookMeta.Extra`, regenerating `rsrc/manifest.json` at `schema_version: 1`); expose additive `modes` on `dashboardTierNode`; add Tier Routing UI mode filter chips (defaulting to active mode, options `vanilla` / `wsflow` / `all`, user-defined custom groups always visible, untagged playbooks defaulting to `["wsflow"]`).
  - *Rejected:* Adding `modes` to the strict 2-field HTML `<!-- ws:playbook-meta -->` marker or strict `DisallowUnknownFields` `agent.tier_routing` JSON (T3 breakage).
- **(5549) Keep `# Manuals` and `# Notes` in `vanilla`:** Preserve `ai-docs/manuals/` (`# Manuals`, de-SW'd framing) and `# Notes` auto-injection in `vanilla` while disabling SW-only initial-context banners (bootstrap staleness warning, occupied-root warning, review watermark nudge, review track nudge, parallel worktree directive).
- **(5551) Launch-mode pinning & forced-rotation compaction banner:** Pin each live session's effective launch mode so mid-session config edits never silently desynchronize prompt vs toolset; detect launch-vs-effective mode mismatch via event-driven push (zero polling); render a chat-bottom inline banner before `#qcbox` offering immediate forced-rotation compaction (`compactRequest{rotate: true, forceRotate: true}` + `restartProcess`) that refreshes both `instructions.md` and `<tool-catalog>` across Claude, Codex, AgY, Pi, and Werk regardless of `compaction.lead_mode` (`ws` or `native`).
  - *Rejected:* Live-mutating tools mid-session while leaving stale `instructions.md` in system prompt, or relying on `native` compaction (which keeps the existing process and stale `instructions.md`).
- **Compatibility tier — T0 (transparent) across all 5 child tickets (patch-safe on `develop`):**
  - `workflow.mode` stored as a string inside `config.json` `overrides` (`wsconfig/config.go:44-47`, preserved across read-modify-write by `wsconfig/preserve.go:14-46` and `wsconfig/repo.go:81-141`); builtin default remains `wsflow`.
  - Bundled playbook `modes:` block-list YAML frontmatter lands in `PlaybookMeta.Extra` (`wsrsrc/loader.go:311-367`) with `rsrc/manifest.json` staying `schema_version: 1` (`wsrsrc/manifest.go:22-38`).
  - Session launch-mode metadata is an additive top-level `Record` member; `agent.json` preserves unknown members verbatim via `Record.unknown` (`wsagent/record.go:377-472`, `wsagent/account_slot_phase1_test.go:13-46`), while `wsmeta` SQLite stores whole JSON snapshots and top-level deltas opaquely (`wsmeta/records.go:72-106`); `wslive` snapshot fields follow the package’s additive-field contract (`wslive/snapshot.go:19-33`).
  - Tier Routing `modes` is an additive field on `dashboardTierNode` API responses only, never inside `agent.tier_routing` JSON (`wsconfig/tier_routing.go:127-139`).

## Decisions

- **(5553) Separate fallback and effective-mode rotation acceptance (technical, auto-confirmed from design review):** Use a Git-less plain-folder scenario for automatic fallback, badge, clean context, and absence of spurious rotation; use a Git-backed workspace for both `wsflow → vanilla` and `vanilla → wsflow` transitions and forced-rotation verification. Both configured values resolve to effective `vanilla` in a plain folder, so it cannot produce the required mismatch. Rejected: requiring a configured-value-only change in a plain folder to trigger rotation.
- **(5554) One captured launch target across prompt, tools, and applied stamp (technical, auto-confirmed from design review):** Child 2's rendering/dispatch hook and Child 4's launch integration must share one captured launch target before MCP attachment, used for manual rendering, tool discovery/dispatch, child-tool policy, and the applied stamp. Publish the new applied stamp only after successful launch; retain the previous applied state on failure. Concurrent configuration changes remain a new mismatch against that captured target rather than changing an in-flight launch. Legacy live sessions must preserve their existing prompt mode until refresh instead of independently resolving live mode on every call. The pinning integration is required before exposing live mode changes. Rejected: independent mode resolution per surface or an unstamped live session switching tools under an unchanged prompt. These rules operationalize decision (5551).
- **(5555) Publish the file-editor recommendation with its implementation (technical, auto-confirmed from design review):** Child 3 owns publishing the vanilla manual's `file-editor` recommendation alongside delivery of that worker, as already anticipated in its phase. Child 2 can introduce the general delegation rule without naming an unavailable sibling worker. Rejected: advertising `file-editor` before Child 3 lands. This preserves independent sibling landing after Child 1.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — shipped vanilla/wsflow manual prose, playbooks, and UI copy must remain strictly downstream-first and never reference this repo's tickets, hashes, or internal layout.
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — all cross-version surfaces remain T0; no `schema_version` bumps, no unknown-field rejections on old binaries.
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`) — keep `agents-plugin-wsflow/` canonical and regenerate `rsrc/manifest.json` / embedded package assets in sync.
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`) — follow current-generation model authoring rules for all edited/added playbooks and manual sections.
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for config registry, manifests, settings routes/assets) — keep registry, manifests, settings catalog, and 11-locale i18n tables in parity.
- Convention: `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md` — apply to respective child ticket paths.
- Corporate AV / Windows environment: keep hot paths free of redundant file I/O, zero browser polling timers, and support Windows hosts where `git.exe` is not installed.

## Prior Decisions

- `261203-feat-home-tutorial-hub-and-compaction-ux` (2026-12-03, Decisions): "Expand .wob into a 7-chapter interactive Tutorial Hub with 100% single-source WsSettingsTierRouting reuse (T0)." — bearing: constrains; Child 5 extends this exact hub and shared editor.
- `261210-chore-hide-deprecated-implementer-playbook-from-discovery` (2026-12-10, Decisions): "Compatibility tier: T0 (direct playbook.read / playbook.render of implementer continues to work via the redirect pointer; only discovery/tier-UI exposure is removed)." — bearing: constrains; Child 3 and Child 5 share this pipeline and must not break stored references.
- `261218-feat-session-inplace-clone-and-llm-compaction` (2026-12-18, Decisions): "Must use a non-destructive read-only snapshot variant of the pooled summarizer ladder that NEVER retires or mutates the running source session/holder." — bearing: constrains; Child 4's forced-rotation mode-apply compaction must stay strictly orthogonal to clone/move snapshots and honor PendingCompaction note reuse.
- `261116-feat-orchestration-profile-foundation` (2026-11-16, Decisions): "workflow.profile builtin default direct sits in builtinConfigDefaults, shared by ws and wsflow." — bearing: supports; confirms workflow.mode must be an independent key rather than overloading workflow.profile.
- `6409d4914b` (2026-12-17, commit): "Explores Vanilla vs wsflow execution modes via an extensible mode registry." — bearing: supports
- `bef91e62c4` (2026-12-02, commit): "Implement the unchanged 2026-12/02-1003-delegate plan with optional metadata and API description (T0); preserve routing data and existing classic JavaScript modules." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp, agents-plugin-tool/internal/wsagent, agents-plugin-tool/internal/wsconfig, agents-plugin-tool/internal/wsrsrc, agents-plugin-tool/internal/wsdashboard, agents-plugin-wsflow/rsrc |
| scope.surface | cross-module | Config, tool discovery and dispatch, session records, compaction, dashboard UI, playbooks, and locales change together |
| scope.new_public_symbol | yes | ModeSpec, ResolvedMode, WorkflowModeApplied, dashboardTierNode.Modes, and workflow.mode |
| scope.new_type_contract | yes | ModeSpec, ResolvedMode, Record.WorkflowModeApplied, dashboardTierNode.Modes, and apply-workflow-mode request and response |
| scope.test_surface | new-files | New wsflowmode tests, frontend controller tests, and file-editor checks plus existing config, dispatch, dashboard, live-session, and locale suites |
| complexity.reuse_points | confirmed | Config resolver, Record unknown-member preservation, SSE, compaction rotation, WsSettingsTierRouting, and the approved mockup |
| complexity.side_effect_risk | high | Live session prompts, tool dispatch, persistence, and process rotation change together |
| risk.correctness | high | Thirty gated tools span four discovery and dispatch surfaces plus config, prompts, sessions, UI, and eleven locales |
| risk.fit | moderate | The approved mockup and existing tutorial, tier-routing, configuration, and compaction seams provide a direct integration path |
| risk.test | high | Coverage spans discovery and dispatch, browser behavior, SQLite, SSE, rotation, compatibility, and locale parity |
| risk.security_or_contract | high | Tool hiding must hold at dispatch and the new session action and T0 field and frontmatter contracts must remain compatible |

## Completion Criteria

- **Done:** All 5 child tickets land on `develop` with passing Go/FE verification suites, zero T0 compatibility regressions, verified side-by-side visual capture against `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html`, a Git-less plain-folder acceptance scenario verifying fallback to `vanilla`, its badge and clean context with no spurious rotation, and a separate Git-backed acceptance scenario verifying both effective-mode transitions and forced rotation across Claude, Codex, AgY, Pi, and Werk. Rotation verification includes a concurrent config edit, launch failure retaining the previous applied mode, and legacy-session refresh without prompt/tool drift. Live mode-change exposure is gated on the shared launch-pinning integration (5554), and the `file-editor` recommendation is published with Child 3 (5555).
- **Dropped:** Owner cancels workflow-mode separation before implementation completes.
- **Deferred:** External/user-authored custom mode plugins, marketplace distribution of mode packs, and per-role manual modularization (`261117-feat-role-scoped-workflow-context`).


## Resolution (2026-12-23)

All 5 child tickets completed and merged to develop (Child 5 landed at 094ac4a2f2ef). Live Workflow Mode UI verified on both Home Mac Canary #62/#63 (0 errors, 0 raw i18n keys) and Office PC Canary #97 + native-Windows self-verify at 6789f0e30dc2 (Go 158P/0F, FE 5090P/0F, TestWorkflowModeUIBrowser PASS 21.69s, 0 errors), and Owner confirmed final UI check (6761)=ok authorizing epic closure per (6682)=a.

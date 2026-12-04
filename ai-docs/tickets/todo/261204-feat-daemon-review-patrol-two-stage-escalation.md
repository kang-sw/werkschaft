---
title: "데몬 네이티브 2단 승격 자동 순찰 리뷰어(Review Patrol) 및 대시보드 인박스"
---

# Daemon-Native Two-Stage Review Patrol and Dashboard Inbox

## Compatibility

- **Expected tier: T0 (transparent).** All additions are opt-in `review.patrol.*` config keys (`ScopeProject`, `enabled: false` by default), new daemon-local SQLite tables in the daemon cache database, and an internal non-blocking post-merge hook inside `ws/git.merge`.
- Old binaries ignore unknown `review.patrol.*` config keys and never touch the new daemon-local SQLite tables. No breaking change is introduced to `/mcp` hello, existing MCP tool arguments, `ai-docs/.review-ledger.md`, release watermark gates, or wire schemas.

## Background

An empirical H200 `qwen4-35b-a3b-fp8` benchmark against Rig Studio commit `a5a05ccea` demonstrated **100% precision** (7/7 true positives, 0 false positives), catching an `Important` issue (`Q1`) that the frontier review sweep missed, while showing low recall (0/5 on known `F1`–`F5`). A free local model therefore makes an ideal **asynchronous auxiliary patrol** — never replacing official `/lead-review` or release watermark gates — whereas running a shadow bonus reviewer on the merge/review hot path introduces latency, distorts `read-only` / mailbox contracts, and wastes cloud tokens when commits are clean.

Building on that finding, the daemon needs an opt-in, **Two-Stage Escalation** Review Patrol symmetric with Supervisor Stage 1 -> Stage 2:

1. **Stage 1 (Free/Local Patrol):** After `ws/git.merge` lands on the project's `review-track`, a daemon-owned read-only `wsagent` runs `code-review-lite` over the coalesced `last_patrolled_oid..current_tip` range. `Clean` or `Minor`-only results are recorded in daemon SQLite and stay **100% silent** (0 cloud tokens).
2. **Stage 2 (Frontier Cross-Verification):** Fires **only** when Stage 1 flags `Critical` or `Important`. The daemon spawns a lightweight frontier read-only verifier to cross-check the cited code against the current `review-track` tip, filter false positives or already-fixed issues, and assemble an action-ready evidence packet. Dismissed/FP findings are recorded in daemon SQLite with 0 lead interruption.
3. **Confirmed Real Bugs Only:** Stage-2-confirmed `Important+` issues are persisted to daemon SQLite (powering the Phase 2 Dashboard Patrol Inbox UI) and delivered to the originating merge lead (`wake` / `passive` / `inbox`) so the top-level lead makes command decisions only (delegate hotfix / file ticket / notify owner) without reading code directly, preserving Maximum Delegation.

## Grounded Codebase Surface

*(Verified at `develop @ f9a2f82d88`; re-verify and expand line coordinates at `ready/` fact-population.)*

- **Merge hook & `review-track` resolution:**
  - `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:132-177` — `(*Server).handleGitMerge`, with caller `session_key` at `:158`.
  - `agents-plugin-tool/internal/mcp/git_merge.go:78-457` — `mergeImplBranch` (target `mergeRoot` at `:105-121`, pre-merge `result.TargetOID` at `:197`, `mergeWatermarkStatus` at `:336`, post-merge `result.Commit` at `:406`).
  - `agents-plugin-tool/internal/mcp/git_merge_watermark.go:23-34`, `agents-plugin-tool/internal/wsreview/track.go:27-56`, `agents-plugin-tool/internal/wsreview/agents_config.go:29-30` (`wsreview.ResolveTrackWith`).
- **Daemon runner (why `EphemeralPool` is unsuitable):**
  - `agents-plugin-tool/internal/wsagent/ephemeral_pool.go:495-720, 1018-1038, 1170, 1225-1257` — `EphemeralPool` runs strictly single-turn text/JSON inside an empty `ScratchRoot` with no tool loop, so it cannot execute `code-review-lite`.
  - `agents-plugin-tool/internal/wsagent/spawn.go:93-95, 166-212`, `agents-plugin-tool/internal/wsagent/agent_tools.go:19-23` — `(*Runner).Spawn` supports `Parent == nil` or `ParentLead`, whereas `agent-worker-*` profiles reject `Parent == nil` at `spawn.go:185-189`, requiring a dedicated daemon patrol read-only profile or an extension of `Runner.Spawn`.
- **Delivery seams & multi-lead routing:**
  - `agents-plugin-tool/internal/wsagent/runner_conv_input.go:23-103, 153-171, 465-485` — `wsmailbox` always calls `c.kick()` on idle sessions.
  - `agents-plugin-tool/internal/wsagent/passive_input.go:1-100`, `agents-plugin-tool/internal/wsagent/ambient.go:92-113` — existing `passiveInput` one-shot no-wake piggyback queue.
  - `agents-plugin-tool/internal/wsdashboard/session_peers.go:50-135`, `registry.go:82-140` — daemon has no Main/Discussion/Extension lead distinction; routing to the originating `ws/git.merge` caller lead avoids multi-lead ambiguity, falling back to Patrol Inbox if the caller lead is gone or closed.
- **Existing review config, ledger & Git dock UI:**
  - `agents-plugin-tool/internal/wsconfig/scope.go:113, 245-247, 408-410`, `agents-plugin-tool/internal/mcp/review_watermark_config.go:11-40`, `agents-plugin-tool/internal/mcp/config_registry.go:805-820`.
  - `agents-plugin-tool/internal/wsreview/ledger.go:71-85` — `ai-docs/.review-ledger.md` (must remain completely untouched by Patrol).
  - `agents-plugin-tool/internal/wsdashboard/page_routes.go:329-330`, `reviewledger.go:17-32`, `assets/dashboard-gitpage.js:188-193` — existing Git dock `review-ledger` strip (non-lead UI precedent).

## Decisions

- **(2248)=a (2026-12-04) — Daemon-native async Review Patrol over hot-path shadow bonus reviewer.**
  - Rationale: Avoids hot-path merge/review latency, avoids distorting `read-only` and mailbox contracts, and spends zero cloud tokens on Clean commits. Grounded in the H200 `qwen4-35b-a3b-fp8` benchmark (`a5a05ccea`: 7/7 TP, 0 FP, caught `Important` `Q1` missed by frontier sweep, 0/5 recall on `F1`–`F5`), making it an asynchronous auxiliary patrol that never replaces official `/lead-review`.
  - Rejected: Spawning a shadow bonus reviewer synchronously on the merge or `/lead-review` hot path.
- **(2260)=a (2026-12-04) — Two-Stage Escalation Architecture (symmetric with Supervisor Stage 1 -> Stage 2):**
  - **Stage 1 (Free/Local Patrol):** Daemon-owned read-only `wsagent` runs `code-review-lite` over coalesced `review-track` merge ranges. `Clean` or `Minor`-only outcomes are persisted to the daemon Patrol SQLite store and remain **100% silent** (0 cloud tokens).
  - **Stage 2 (Frontier Cross-Verification):** Fires **only** when Stage 1 flags `Critical` or `Important`. Daemon automatically spawns a lightweight frontier read-only verifier to cross-check the cited code against the current `review-track` tip, filter false positives or already-fixed issues, and assemble an action-ready evidence packet. Dismissed/FP findings are recorded in the Patrol SQLite store with 0 lead interruption.
  - **Confirmed Real Bugs Only:** Stored in the Patrol SQLite store (for the Patrol Inbox UI) **and** delivered to the originating merge lead so the top-level lead makes command decisions only (delegate hotfix / file ticket / notify owner) without reading code directly, preserving Maximum Delegation.
- **(2261)=a (2026-12-04) — v1 Trigger Scope & Coalescing:**
  - Trigger via a non-blocking post-merge hook inside `ws/git.merge` when landing on the project's `review-track`, with automatic coalescing of rapid consecutive merges into a single `last_patrolled_oid..current_tip` sweep (max 1 concurrent patrol per repo; zero background `.git` file polling to honor V3 corporate PC file-I/O discipline).
  - External `git merge` / `git pull` ref polling is explicitly out of v1 scope.
- **(2262)=a (2026-12-04) — Lead Delivery Mode (`review.patrol.delivery`):**
  - Configurable `review.patrol.delivery = "wake" | "passive" | "inbox"`, default `"wake"`.
  - Applies **only** to Stage-2-confirmed `Important+` real bugs (`Clean`, `Minor`-only, and Stage-2-dismissed findings are always silent).
  - `"wake"` uses `wsmailbox` to wake the originating `ws/git.merge` caller lead; `"passive"` uses existing `passiveInput` (`passive_input.go:1-100`) to piggyback on the next turn without waking; `"inbox"` stores in Patrol SQLite for UI pull only. If the originating caller lead is gone or closed, delivery falls back cleanly to Patrol Inbox.
- **(2263)=b (2026-12-04) — Unified `todo/` Design Ticket (Backend + Patrol Inbox UI):**
  - Capture the full 2-phase design (Phase 1 backend engine + Phase 2 Dashboard Patrol Inbox UI) in one `todo/` ticket now; after the weekend, run `/lead-mockup` for Phase 2 Patrol Inbox UI and promote to `ready/` with Sage review.
- **Opt-in by default (`announced`):**
  - `review.patrol.enabled = false` by default so downstream projects without a free local model never burn paid API tokens automatically on merge.
- **Explicit tier configuration (`technical`):**
  - `review.patrol.tier` (`ScopeProject`): required when enabled (e.g., `local-qwen-4-a3b:medium`); never silently falls back to a paid frontier tier.
  - `review.patrol.verify_tier` (`ScopeProject`): optional Stage 2 verifier tier (default: caller harness's `code-review-lite` / `medium` route; supports `"off"` to explicitly opt into 1-stage mode).
  - `review.patrol.delivery` (`ScopeProject`): `"wake" | "passive" | "inbox"`, default `"wake"`.
- **Strict Review Ledger Isolation (`announced`):**
  - Patrol cursor (`last_patrolled_oid`), runs, and findings live **only** in daemon-cache SQLite tables and never touch `ai-docs/.review-ledger.md` or release watermark gates.
- **Compatibility Tier (`T0`):**
  - Transparent additive change: opt-in `review.patrol.*` config keys, daemon-local SQLite tables in daemon cache, and an internal non-blocking hook after `ws/git.merge`, with zero wire/ledger/hello breakage.

## Constraints

- **No silent paid fallback:** When `review.patrol.enabled` is `true`, `review.patrol.tier` must be configured explicitly; missing or invalid Stage 1 tier configuration fails closed (records an error/disabled state or skips cleanly) rather than falling back to a paid frontier tier.
- **Do not use `EphemeralPool`:** Patrol agents require tool access (`code-review-lite` read-only inspection) in the repo/worktree context; use a dedicated daemon-owned read-only `wsagent` profile via `(*Runner).Spawn` rather than `EphemeralPool`.
- **Strict ledger & watermark isolation:** Never read or mutate `ai-docs/.review-ledger.md` or `review_watermark` state from Patrol runs; Patrol has no authority over `lead-ship` release gates.
- **Zero `.git` background polling (V3 I/O discipline):** v1 Patrol runs exclusively from the post-`ws/git.merge` hook and per-repo coalesced queue; never introduce periodic `.git/refs` filesystem polling.
- **Maximum Delegation & noise suppression:** Never interrupt a lead for `Clean`, `Minor`-only, or Stage-2-dismissed findings, and never duplicate identical findings across coalesced or repeated sweeps (fingerprint suppression).
- **Phase 2 visual & promotion gate:** Run `/lead-mockup` for Phase 2 Patrol Inbox UI and settle `## Open Decision Queue` items `(2264)`–`(2265)` (plus `## Route Facts` population and Sage review) before `ready/` promotion.
- **Settings & i18n parity:** Expose `review.patrol.*` config keys across `config_registry.go` / `dashboard-settings-catalog.json` / transfer portability / 11 `internal/wsi18n/tables/*.json` locales per `config-settings-ui.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` — if any prompt or playbook template is touched)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Phases

*(Tentative — Phase 2 UI awaits `/lead-mockup`, and `## Open Decision Queue` items `(2264)`–`(2265)` plus `## Route Facts` / Sage review must be resolved before `ready/` promotion.)*

### Phase 1: Daemon Two-Stage Review Patrol Engine, Config, SQLite Store & Lead Delivery

**Goal:** Implement the non-visual backend for opt-in, daemon-native Two-Stage Review Patrol triggered asynchronously after `ws/git.merge` on `review-track`, persisting runs and findings in daemon SQLite and delivering confirmed `Important+` issues to the originating merge lead.

**Scope:**
1. **Configuration & Settings Metadata:** Add `ScopeProject` config keys `review.patrol.enabled` (bool, default `false`), `review.patrol.tier` (string, required when enabled; no paid fallback), `review.patrol.verify_tier` (string, optional; defaults to caller harness `code-review-lite` / `medium` route, supports `"off"`), and `review.patrol.delivery` (`"wake" | "passive" | "inbox"`, default `"wake"`), plus any idle-guard key settled under `(2265)`. Register catalog rows, Settings UI metadata, portability classification, and 11-locale i18n keys per `ai-docs/manuals/config-settings-ui.md`.
2. **Daemon SQLite Patrol Store:** Add daemon-cache SQLite tables (`patrol_cursors`, `patrol_runs`, `patrol_findings`) keyed by repo identity to track `last_patrolled_oid`, run lifecycle/stage outcomes, structured findings, fingerprint hashes for duplicate suppression, and delivery/inbox status — strictly isolated from `ai-docs/.review-ledger.md`.
3. **Post-Merge Hook & Coalesced Queue:** Hook `ws/git.merge` (`mergeImplBranch` / `handleGitMerge`) non-blockingly after landing on `wsreview.ResolveTrackWith` `review-track`. Coalesce rapid consecutive merges into a single `last_patrolled_oid..current_tip` sweep with at most 1 concurrent patrol per repo and zero background `.git` polling.
4. **Daemon-Owned Read-Only `wsagent` Patrol Profile (Stage 1 -> Stage 2):** Add a dedicated daemon-owned read-only patrol profile in `wsagent` (`(*Runner).Spawn` supporting `Parent == nil` without `agent-worker-*` rejection). Stage 1 executes `code-review-lite` on `review.patrol.tier`; `Clean` / `Minor`-only records to SQLite silently. On Stage 1 `Critical` / `Important` (unless `verify_tier == "off"`), Stage 2 spawns a lightweight frontier read-only verifier to cross-check cited locations against current `review-track` tip, drop false positives/already-fixed items, and produce an action-ready evidence packet.
5. **Lead Delivery & Duplicate Suppression:** Deliver only Stage-2-confirmed `Important+` real bugs (with fingerprint dedup) to the originating `ws/git.merge` caller lead via `wake` (`wsmailbox`), `passive` (`passiveInput`), or `inbox` (SQLite only), falling back cleanly to Patrol Inbox if the originating caller lead is gone or closed.

**Verification:**
- Go unit and integration tests covering: config defaults and fail-closed validation (never falling back from `review.patrol.tier` to a paid tier); SQLite schema, cursor advancement, and duplicate-finding fingerprint suppression; post-`ws/git.merge` coalescing (`last_patrolled_oid..current_tip`) and max-1-per-repo concurrency; Stage 1 `Clean`/`Minor` silence vs Stage 1 `Important+` -> Stage 2 confirmation/dismissal (and `verify_tier = "off"` 1-stage mode); `wake`, `passive`, `inbox`, and closed-caller-lead fallback delivery; and untouched `ai-docs/.review-ledger.md`.
- Run Go test suites on remote `w5090` via `D:/sys_lock.sh remote w5090 parallel-run ...` per workspace testing policy and `ai-docs/manuals/testing.md`.

### Phase 2: Dashboard Patrol Inbox UI (Git Dock Badge, Findings Drawer & One-Click Forward-to-Lead)

**Goal:** Surface daemon-persisted Patrol runs and confirmed findings in the Dashboard UI with clear triage actions (inspect evidence packet, dismiss/acknowledge, and one-click forward to an active lead), aligned with an approved `/lead-mockup` design.

**Dependencies:** Builds on Phase 1's daemon SQLite Patrol store and delivery primitives; requires `/lead-mockup` visual approval and settlement of `(2264)` before `ready/` promotion.

**Tentative Scope:**
1. **HTTP Read & Triage Endpoints:** Add daemon HTTP endpoints under `wsdashboard` serving `patrol_runs` and `patrol_findings` from SQLite plus triage actions (`dismiss`, `acknowledge`, and `forward-to-lead` via `wsmailbox`).
2. **Patrol Inbox UI Surface:** Implement the `/lead-mockup`-approved entry point (`(2264)` — e.g., Git dock companion badge/drawer adjacent to the existing `review-ledger` strip or topbar/rail badge + overlay), displaying Stage 1/Stage 2 status, confirmed vs dismissed findings, evidence packets, and one-click Forward-to-Lead.
3. **Styling & Localization:** Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, Dark and Light themes) and localize all UI strings across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.

**Verification:**
- Go HTTP handler and i18n key-parity tests (`wsi18n`).
- Node/Playwright dashboard tests (on `w5090`) verifying Patrol Inbox rendering in both Dark and Light themes, badge counts, findings drawer inspection, dismiss state persistence, and one-click Forward-to-Lead wiring.

## Open Decision Queue

Last ID: (2265)

- (2264) [open] [policy] Phase 2 Patrol Inbox UI entry point and triage workflow (to be finalized with `/lead-mockup`).
  - a) **(Recommended)** Place a compact Patrol badge and expandable Findings Drawer directly alongside the existing Git dock `review-ledger` strip (`dashboard-gitpage.js:188-193`), keeping all git/review telemetry consolidated with one-click Forward-to-Lead to the active session lead.
  - b) Add a global topbar/rail notification badge opening a dedicated Patrol Inbox overlay across any workspace view.
  - c) Show the Git dock strip for run history plus a conditional topbar/rail alert badge only when unacknowledged Stage-2-confirmed `Important+` findings exist.
- (2265) [open] [policy] Stage 1 local-provider contention guard when local GPU/provider slots are busy.
  - a) **(Recommended)** Add an idle-gated option (`review.patrol.idle_only`, default `true`) that defers Stage 1 patrol launch while the configured local provider has active user/worker turns in flight, draining the coalesced queue once idle.
  - b) Always launch up to 1 patrol per repo immediately after merge, assuming dedicated local capacity (e.g., H200 / remote GPU endpoint).
  - c) Require an explicit concurrency/slot cap on the local provider config rather than a patrol-specific idle flag.

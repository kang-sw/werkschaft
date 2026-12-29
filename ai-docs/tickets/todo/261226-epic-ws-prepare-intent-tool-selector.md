---
title: 의도 기반 도구·규범 준비 에이전트(ws/prepare) · 2-툴 정적 표면 · 서버 주도 단계적 해금 에픽
related:
  261204-research-werk-cost-efficient-multitier-memory-architecture: narrowed-overlap (ws/prepare absorbs Phase 1 read-time # Notes and rationale selection; continuous Medium-agent curation, write hygiene, and cross-session synthesis stay in bg-memory-agent research)
  260909-research-ws-refoundation-evidence-audit: binding-anchor (document-layer retirement, stop conditions, qualitative before/after evidence gate)
  260702-bug-lead-manual-sections-thin: regression-guard (preserve workflow_manual lead-gating and non-empty default sections)
  260708-research-lead-revive-low-salience: regression-guard (preserve structurally enforced post-compaction restore)
sage-review-design: required
---

# Intent-Based Tool & Rule Preparation Agent (ws/prepare), 2-Tool Static Surface, and Server-Enforced Progressive Unlock Epic

## Scope

Replace the static ~70 KB ambient workflow manual, ~70+ tool catalog dump, and bulk `# Notes` injection with an intent-driven preparation architecture anchored on `ws/prepare` and `ws/do`:

- **Minimal Static Core & Event-Time Injection:** Shrink the always-present prompt to a 500–800 word proactive-invariant and query-trigger index; deliver event-driven rules (compaction restore, review watermark, mail wakeups, error/refusal hints) from the daemon only when those events occur; move procedural flows and the full tool catalog behind `ws/prepare`.
- **2-Tool Static MCP Surface (Zero Prompt-Cache Churn):** Keep `tools/list` and the system-prompt `<tool-catalog>` static across the entire session (no mid-session mutations). Expose authority-based role-scoped Tier-0 tools only (Lead: `ws/prepare` + `ws/do`; Non-lead Write Worker & Write Sublead: `ws/prepare` + `ws/do` + basic file tools `fs_read`/`fs_edit`/`fs_write`/`fs_grep`/`fs_list`/`fs_glob`/`code_symbols`; Non-lead Read-Only Worker & Read-Only Sublead: `ws/prepare` + `ws/do` + read-only file tools `fs_read`/`fs_grep`/`fs_list`/`fs_glob`/`code_symbols`), gating all workflow, spawn, exec, Git, ticket, and whiteboard tools behind `ws/prepare`.
- **Model-Agnostic Selector + Go Verbatim Injector (Mode-Scoped Palette):** Run a dedicated session-keyed stateful small-model agent strictly as a structured JSON Selector whose visible rule/tool palette is dynamically scoped to the calling session's workflow mode, role, authority, and enabled modules (`(86)=a`), while Go resolves post-pipeline rendered manual/playbook part texts and verbatim TypeScript tool schema deltas from a server-owned `sessions.db` ledger—guaranteeing 0% normative distortion across small models (`agy.small`, `deepseek:small`, `claude.small`, `codex.small`) and deterministic `BLOCK`/`REDIRECT` early-unlock prevention.
- **Server-Enforced Progressive Unlock:** Enforce unlock checks pre-handler in Go (`callToolInternal`) across direct dispatch, `ws/do` runtime/preflight, and `ws/call`, returning zero-side-effect refusals with an actionable `ws/prepare` hint (with opt-in rollout and optional non-blocking migration grace evaluated in Ticket 3 & Ticket 4).
- **Read-Time Memory Absorption (Phase 1 Read-Only):** Route relevant `# Notes` (honoring `visible` and worker `expose_to_workers` filters) and bounded `ws/rationale.query` history through `ws/prepare`, while keeping existing manual `ws/note.write` unchanged.
- **Harness Timeout Verification & T0 Opt-In Rollout:** Empirically verify >180s blocking waits across Claude Code, Codex, and Pi-RPC, while accepting AGY 1.6.4's documented hardcoded 180.0s ACP cap and clamping it server-side to `<= 170s` via adapter capability metadata (`Home Discuss (9731)=a`, Option A1); ship Tickets 1–3 T0 patch-safe behind an opt-in feature flag (`prepare.mode = "off"` default), promoting default-on only in Ticket 4 after Binding Anchor before/after evidence and explicit Owner approval.

## Non-Scope

- **Automated memory write paths and background curation:** Automated session-end note-candidate extraction, continuous background Medium-agent project-context curation, write hygiene/staleness pruning, cross-session synthesis, 4-layer blackboard stores, and Idle Dreaming are explicitly excluded from this Epic (`(78)=a`, `(82)=a`; residual memory gaps remain tracked in `261204-research-werk-cost-efficient-multitier-memory-architecture` and whiteboard topic `bg-memory-agent` per Owner's `(83)` voice reversal).
- **Lead-surface command renames:** Unrelated `run`/`delegate`/`discuss` surface renames remain deferred per Binding Anchor `260909-research-ws-refoundation-evidence-audit`.
- **Breaking v0.56.2 wire/manifest/DB compatibility:** Removing existing tools without aliases, adding unknown JSON fields to `config-manifest.json` (`DisallowUnknownFields`), adding unknown fields to `agent.tier_routing`, storing non-string override values in `Config.Overrides`, or bumping `sessionDBSchemaVersion` are out of scope unless explicitly elevated to a T3 `track/<minor>` boundary with Owner approval.
- **Dynamic `tools/list` or `<tool-catalog>` mutation:** Mid-session MCP `tools/list` or system-prompt catalog changes that invalidate prefix prompt caches are explicitly excluded.

## Child Tickets

Adopted 4-ticket phased consolidation (`(90)=a`, superseding the 6-ticket count in `(89)=a`):

1. **`261226-feat-ws-prepare-timeout-and-config-foundation`** *(1 phase, prerequisites: none, compat: **T0**)* — **Harness 180s Timeout Verification & `prepare.*` Config / Role-Tier Foundation**
   - Empirically verify and wire MCP tool-call timeouts for up to 180s blocking calls across external and ws-spawned harnesses (including wiring `tool_timeout_sec` into ws-spawned Codex thread config, verifying Claude Code inline `--mcp-config`/`MCP_TOOL_TIMEOUT`, AGY model-silence watchdog suppression during in-flight MCP calls, Pi-RPC `builtin:ws-bridge`, and `hostedCallLinger >= 195s` reload drain alignment). Record AGY 1.6.4's documented hardcoded `180.0s` ACP limit and verify `agy_watchdog` stays quiet through `170s` under Child Ticket 1 per `Home Discuss (9731)=a` (Option A1).
   - Add harness-neutral `prepare.mode` and `prepare.timeout_sec` core-registry configuration keys (string-serialized `Config.Overrides`, reusable per-key `AllowedScopes` forbidding `repo`, T0 old-writer preservation tests, `config-settings-ui.md` + `config_transfer_audit_test.go` parity), multi-slot `prepare` role-tier routing in `agent.tier_routing` (`prepare:small`, `prepare:medium`), and the fixed 5-step evaluation-time-deduplicated fallback chain resolver/executor (`prepare:small → prepare:medium → @caller.small → @caller.medium → caller self`, per `(113)=a`; no `prepare.fallback_tiers` key).
2. **`261227-feat-ws-prepare-engine-and-read-time-memory`** *(2 sequential phases, prerequisites: `261226-feat-ws-prepare-timeout-and-config-foundation`, compat: **T0**)* — **Core `ws/prepare` Engine, Mode-Scoped Palette, Verbatim Injector, Ledger, Shadow Mode & Read-Time Memory**
   - *Phase 1 (Core Engine & Shadow Mode):* Register direct Tier-0 `ws/prepare` tool (capability-gated out of `tools/list` when `off`; un-hides `prepare.mode`/`prepare.timeout_sec` per `(108)=a`), build dynamic **session-mode-scoped palette filtering** (`(86)=a`, `(111)=ok`), capture post-pipeline rendered manual/playbook part texts per include stem, implement Go Verbatim Injector (delta rules + verbatim TS schema deltas strictly inside `ws/prepare` responses), deterministic high-risk keyword pre-tagger, `sessions.db` T0 nullable `prepare_state` column (no `sessionDBSchemaVersion` bump; omitted on clone; atomic RMW + `v0.56.2` backward-compat writer test + multi-hook compaction reset per `(110)=ok`), dedicated `(session_key, compaction_epoch)` stateful runner consuming Ticket 1's 5-step chain + dual deterministic fallback (`(109)=a`, `(113)=a`), server-side `<= 170s` `wsagent.LifecyclePolicy.MaxMCPToolTimeout` clamp with Go-appended `situational_note` notice for AGY 1.6.4 per `Home Discuss (9731)=a` (Option A1; falling back to `ConnectionPolicy.ToolCallCap` only if Ticket 1 merges without an equivalent cap field), opt-in `shadow` mode (`off` default), and automated V2 Selector fidelity gate.
   - *Phase 2 (Read-Time `# Notes` & `ws/rationale.query` Absorption):* Integrate `wsnote` read-time selection (`Visible`/`ExposeToWorkers`, mtime freshness, `6,144 B` / `4,096 B` caps; zero mutations to persisted `wsnote` records; manual `ws/note.write` unchanged per `(82)=a`) and bounded `wsrationale.Query` delegation (reusing `Server`'s `CorpusCache`, Selector-triggered only, `<= 2` queries/turn, `8s` sub-deadline, `<= 4,096 B` output per `(111)=ok`).
3. **`261227-feat-ws-prepare-progressive-unlock-and-proactive-core`** *(2 sequential phases, prerequisites: `261227-feat-ws-prepare-engine-and-read-time-memory`, compat: **T0 opt-in**, **unfrozen and promoted to `ready/` per `(132)=a`** superseding `(131)=b`; default `prepare.mode = "off"`, sequentially gated by `blocked-by: Ticket 2`)* — **Opt-In Active Runtime — Unified Eligibility Projection, Server Progressive Unlock, Role Tier-0 Surface & Proactive Core Prompt**
   - *Phase 1 (Unified Eligibility Projection, Progressive Unlock Gate & Role Tier-0):* Introduce canonical `sessionToolEligibility` (`E`, `D`, `innerAllowed`) replacing 5 drifting surface filters under `enforce` (`(133)=a`, `(134)=ok`), projecting static `L = E ∩ (B ∪ D)`, live `ws/prepare` palette `P = E \ B` (routing all optional/dynamic feature tools — whiteboard executor vs raw board, `computer_use`, `companion`, `tracker`/`wiki`, `cron`, `hire` — purely into `P` with zero per-feature `enforce` branches or auto-seeding, and including `native-auto` `exec.*` `D \ B` to prevent unlock deadlock), and live dispatch `E ∩ (B ∪ U)`; add pre-handler progressive-unlock gate in `callToolInternal` after `sessionToolAccess` (pre-strip `callerKey`, keyless fail-closed, `code_mode == off` auto-degrade per `(128)=ok`); add 4th `"warn"` mode + automatic pre-compaction legacy grace (`(122)=a`) and advertise `off|shadow|warn|enforce`; implement role Tier-0 split (`Lead`, `WriteWorker`, `ReadOnlyWorker`, and exempt internal/sidecar profiles per `(123)=a`, `(124)=a`, `(129)=ok`) across all three surfaces without narrowing `WS_MCP_ALLOWED_TOOLS`.
   - *Phase 2 (500–800w Proactive Core, Core-Mode Knob Branch, Event-Time Injection & Active `# Notes`):* Activate the 500–800 word Lead proactive core (`LoadPartsFS` alternate include list) in `enforce` mode only (`(125)=a`, `(130)=ok`), add a core-mode knob branch for `applyKnobVariants`/`alerts-and-peers.md` so all-knobs-ON stays within 500–800w (`(134)=ok`), keep worker playbooks intact with a compact `ws/prepare` trigger (`(127)=a`), retain only `machine`-layer ambient `# Notes` under active mode (`(126)=a`), emit self-contained `review_watermark_sweep` triggers (`(130)=ok`), and preserve `off`/`shadow`/`warn` byte parity plus `260702`/`260708` regression guards.
4. **Planned — Ticket 4: Dogfood Evidence Gate & Owner-Gated Default-On Promotion** (`chore`, 1 phase, prerequisites: Ticket 3, compat: **Owner-gated rollout**)
   - Execute qualitative before/after git-history, latency, token-footprint, and regression evaluation (Binding Anchor evidence gate + `release-compatibility.md` common-default migration assessment, including pre-compaction `warn`/nudge grace evaluation per `(85)=a`).
   - Flip default `prepare.mode` from `off` and retire redundant ambient prose **only** after explicit Owner approval.

## Cross-Child Decisions

All items below are explicitly confirmed by the Owner (`(75)`–`(82)`, `(84)`–`(96)`, `(107)`–`(113)`, `(121)`–`(130)`, `(132)`–`(134)`).

### Confirmed Product & Architecture Decisions

1. **Proactive-Invariant Core + Event-Time Injection + On-Demand Flows — `(75)=a` (confirmed 2026-12-26):**
   - Always-present prompt is bounded to a 500–800 word proactive-invariant and query-trigger index (prohibitions and lookup triggers that cannot be remembered retroactively).
   - Event-driven rules (compaction restore, watermark sweeps, mail wakeups, error/refusal guidance) are injected by the daemon only when the triggering event fires.
   - Procedural workflows and the ~70+ tool catalog move behind `ws/prepare`.
2. **2-Tool Static MCP Surface & Zero Prompt-Cache Churn — `(76)=a` [assumed, confirmed via `(79)=a`, `(80)=a`, `(81)=a`, `(87)=ok`]:**
   - `tools/list` and the system-prompt `<tool-catalog>` stay static for the entire session; dynamic tool-list or catalog mutations are rejected because they invalidate prefix prompt caches.
   - Newly unlocked tool signatures and verbatim rules are returned strictly as deltas inside `ws/prepare` responses.
3. **Role-Scoped Tier-0 Always-Exposed Tools — `(77)=a` [assumed] & `(80)=a` (confirmed 2026-12-26):**
   - **Lead Tier 0:** strictly 2 tools (`ws/prepare` + `ws/do`; no direct file inspection/editing tools exposed to Lead).
   - **Medium+ Worker Tier 0:** `ws/prepare` + `ws/do` + basic file tools (`fs_read`, `fs_edit`, `fs_write`, `fs_grep`, `fs_list`, `fs_glob`, `code_symbols`).
   - All remaining ~70+ workflow/orchestration/exec/Git/ticket/spawn/whiteboard tools and playbooks are gated behind `ws/prepare`.
4. **Read-Time Memory Absorption & Phase 1 Manual-Write Boundary — `(78)=a` & `(82)=a` (confirmed 2026-12-26):**
   - `ws/prepare` absorbs read-time selection of relevant `# Notes` (honoring `visible` and worker `expose_to_workers`) and `ws/rationale.query` history.
   - Phase 1 keeps manual `ws/note.write` unchanged and implements read-time selection only.
   - **Rejected:** Building a parallel 4-layer blackboard + Idle Dreaming pipeline in Phase 1 (`(78)=a`); adding an automated session-end/compaction note-candidate extractor to Phase 1 (`(82)=a`).
5. **Server-Side Progressive Unlock Enforcement — `(79)=a` (confirmed 2026-12-26):**
   - Server enforces progressive unlock in Go inside the unified dispatch gate (`callToolInternal` in `agents-plugin-tool/internal/mcp/server_dispatch.go`), covering direct dispatch, `ws/do` runtime/preflight, and `ws/call`.
   - Un-prepared tool calls in `enforce` mode fail closed pre-handler with zero side effects and an actionable hint to call `ws/prepare`.
   - **Rejected:** Prompt-only compliance without server gating; enforcing via script-writable `ws.local` state.
6. **Stateful Epoch History, Step-Delta Delivery & 180s Blocking Timeout — Owner Design Requirements & `(81)=a` (confirmed 2026-12-26):**
   - `ws/prepare` runs a stateful small-model session retaining its own input/output history across turns within a compaction epoch, resetting cleanly on compaction.
   - Multi-step workflows receive a 2–4 line overview plus detailed rules for the **current step only**; subsequent calls in the same epoch deliver **only the next step's delta** (zero duplicate schemas/rules).
   - Up to **180 seconds** blocking wait per `ws/prepare` call is accepted (overriding `EphemeralPool`'s 30s default inference timeout; external harness timeouts must be empirically verified in Ticket 1). Home Discuss `(9731)=a` (Option A1, 2026-12-27) keeps the global default at `180s` (`[30, 600]`) while AGY 1.6.4's hardcoded `180.0s` ACP cap is accepted as a documented limit and clamped server-side in Ticket 2 to `min(prepare.timeout_sec, cap - 10s)` (`<= 170s`) via `wsagent.LifecyclePolicy.MaxMCPToolTimeout` (falling back to `ConnectionPolicy.ToolCallCap` only if Ticket 1 merges without an equivalent cap field) plus `situational_note`.
7. **Model-Agnostic Selector + Go Verbatim Injector + Server Ledger + High-Risk Keyword Hints + `prepare` Role Tier — `(81)=a` (confirmed 2026-12-26, grounded in V1 4-model 32-turn benchmark `bench-scorecard-v1.json`; fallback chain refined by `(113)=a`):**
   - Empirical baseline (78 KB real knowledge pack): `agy.small` 40/40 (100%, avg 9.0s, warm 8.2s), `deepseek:small` 38/40 (95%, avg 12.7s), `claude.small` 33/40 (82.5%, avg 20.1s), `codex.small` 31/40 (77.5%, avg 31.2s). Failure taxonomy across all 18 errors: 12/18 (67%) caused by free-prose rule rewriting and model-tracked ledger drift; 3/18 (17%) caused by mixed-intent `BLOCK`/`REDIRECT` early tool unlocks; 3/18 (17%, all `codex.small`) genuine recall/judgment floor.
   - **Small model = Selector only:** emits structured JSON selection, never rewrites normative playbook prose from memory.
   - **Go Verbatim Injector:** resolves selected `rule_ids` against **post-pipeline rendered** manual/playbook part texts (preserving `{{vars}}`, harness variants, knob replacements, and user overrides) and emits verbatim TypeScript signatures only for tools not yet marked delivered in the server ledger.
   - **Deterministic Server Gates:** when `intent_status` is `BLOCK` or `REDIRECT`, Go overrides `unlock_tools = []` before updating the ledger and applies step-scoped unlock bundles on `ALLOW`.
   - **Deterministic High-Risk Keyword Hints:** Go pre-tags high-risk operational keywords in the caller's intent and supplies candidate rule/note IDs to the Selector input to lift recall floor across weaker small models.
   - **Configurable `prepare` Role Tier:** dedicated configurable multi-slot `prepare` role tier in `agent.tier_routing` with the fixed 5-step evaluation-time-deduplicated fallback chain (`(113)=a`; never hardcoding one vendor).
   - **Rejected:** Free-prose rule summarization by the small model; model-self-tracked unlock/delivery ledgers; single-vendor model hardcoding.
8. **Session-Mode-Scoped Prepare Palette — `(86)=a` Owner Directive (confirmed 2026-12-26):**
   - The selectable rule parts, step bundles, and unlockable tool palette exposed to the `prepare` agent MUST vary dynamically with the calling session's mode, role, authority, and enabled modules (e.g., `vanilla` vs full workflow mode, hosted vs standalone, whiteboard active vs chat-only, Lead vs Worker, read-only vs workdir-write vs full, enabled optional modules), derived from the server's authoritative visibility/access predicates.
   - Ensures `prepare` never recommends rules or tools unavailable to the caller's session mode and shrinks the Selector's knowledge pack for lower latency and higher accuracy.
9. **Epic Placement & 4-Ticket Phased Consolidation — `(84)=ok`, `(89)=a`, superseded by `(90)=a` (confirmed 2026-12-26):**
   - Board-level Epic lives at `ai-docs/tickets/todo/261226-epic-ws-prepare-intent-tool-selector.md` (landed to `develop` via Home Main on `docs/261226-epic-ws-prepare-intent-tool-selector`).
   - Adopt the 4-ticket balanced consolidation (Ticket 1: 1p timeout+config foundation -> Ticket 2: 2p non-blocking prepare engine + read-time memory -> Ticket 3: 2p opt-in active enforcement + proactive core prompt -> Ticket 4: 1p Owner-gated default-on promotion).
   - **Rejected:** Keeping 6 fine-grained tickets (`(89)` original count, superseded by `(90)=a`); merging frontend config UI / timeout verification with the Go core engine and SQLite ledger into a single 3-ticket Ticket 1 (`(90)` option `b`).
10. **Opt-In Feature Flag Rollout & Migration Grace Consideration — `(85)=a` (confirmed 2026-12-26):**
    - Tickets 1–3 ship behind an opt-in feature flag (`prepare.mode = "off"` default -> `"shadow"` -> `"enforce"`), keeping the `v0.56.2`-compatible path untouched by default; default-on flip occurs only in Ticket 4 after Binding Anchor before/after evidence and explicit Owner approval.
    - **Migration-transition design note (Owner opinion under `85=a^`, to be settled explicitly in Ticket 3 / Ticket 4):** For existing pre-compaction sessions migrating across a default flip, evaluate a non-blocking `warn`/nudge transition mode (or automatic pre-compaction grace that tightens once compaction shrinks the restored surface to `ws/do` + `ws/prepare`) so mid-session compatibility breaks are avoided, while retaining strict `enforce` (`(79)=a`) for fresh/post-compaction sessions unless explicitly revised.
    - **Rejected:** Immediate default-on activation on `develop` before timeout/compaction verification and migration assessment.
11. **Core-Registry `prepare.*` Config & Project/Session Opt-In Scope — `(86)=a`, `(92)=a`, `(113)=a` (confirmed 2026-12-26/27):**
    - Place harness-neutral `prepare.mode` and `prepare.timeout_sec` keys in the core registry (`config_registry.go` + `config_registry_tail.go`) using string-serialized values in `Config.Overrides` (T0 against `v0.56.2`, verified by old-writer preservation tests; zero new manifest JSON schema fields or `agent.tier_routing` structural fields).
    - Enforce reusable per-key `AllowedScopes` forbidding `repo` scope on all `prepare.*` keys (`prepare.mode`: `global|project|session`, default `project`; `prepare.timeout_sec`: `global|project`, default `global`).
    - **Rejected:** Adding a new JSON field to `config-manifest.json` (T3) or a 4th manifest file; restricting `prepare.mode` to global-only; keeping a separate `prepare.fallback_tiers` key outside Tier Routing (`(113)=a`).
12. **Direct Tier-0 `ws/prepare`, Dedicated Session-Keyed Runner & Static `<tool-catalog>` — `(87)=ok` (confirmed 2026-12-26):**
    - Expose `ws/prepare` as a direct Tier-0 MCP tool called prior to `ws/do` (two-call separation avoids `internal/wsdo/types.go:46` 120s script budget and `internal/mcp/do_tool.go:414-440` upfront preflight collision).
    - Run `ws/prepare` via a dedicated `(session_key, compaction_epoch)` stateful runner with an explicit standalone no-pool fallback (never sharing `EphemeralPool` `BoundedRotation` slots across sessions).
    - Keep `<tool-catalog>` static and deliver newly unlocked TS schemas strictly inside `ws/prepare` responses.
    - **Rejected:** Calling `prepare` inside the same `ws/do` script as newly unlocked calls; sharing `EphemeralPool` `BoundedRotation` across sessions; dynamic `codeCatalogKey` catalog mutation.
13. **`sessions.db` T0 Nullable Column Ledger, Multi-Hook Compaction Reset & Non-Mutating Keyword Hints — `(88)=ok`, `(110)=ok`, `(116)`, `(120)` (confirmed 2026-12-26/27):**
    - Store `PrepareLedger` in a nullable `ADD COLUMN prepare_state` on `sessions` in `sessions.db` **without bumping `sessionDBSchemaVersion`** (T0 against `v0.56.2`; omitted on `PublishCloneStores`; atomic `BeginTx` RMW under `db.mu`; auto-cleans on row GC; includes T0-additive `DeliveredNotes`, `PendingRuleIDs`, and `PendingTools` fields per `(116)` and `(120)`).
    - Wire compaction resets across `RenderHostedRestoreBundle` (gated on `cause == "compaction"` with retry deduplication), external `lead-revive` (`workflow_manual` + `workflow_state`), and `handleCompact` (resolved target session key on `queued`/`pending`). Explicit `ws/prepare(force_redeliver: true)` clears `DeliveredSections`/`DeliveredSchemas`/`DeliveredNotes` and pending queues without bumping `Epoch`, clearing `UnlockedTools`, or resetting runner history (`(120)`).
    - Enforce an `8,192 B` JSON-encoded `ws/prepare` reply cap (`<= 5,120 B` recursive verbatim `.1`/`.2` chunking + parent-ID expansion, reserving room for `>= 1` rule chunk, 1:1 tool+schema deferral via `deferred_tools`/`PendingTools` without draining `PendingTools` on `BLOCK`/`REDIRECT`, and `deferred_rule_ids`/`truncated`/`PendingRuleIDs` per `(116)`).
    - Derive high-risk keyword hints from a read-only rule/key-derived metadata index (`prepare_catalog.go`, downstream-neutral per `(119)`) without adding persisted fields to `wsnote` records.
    - **Rejected:** Storing ledger in script-writable `ws.local` (insecure), in-memory map (lost on reload), or a separate SQLite table (orphaned rows on old-binary GC); copying `prepare_state` across cloned sessions; mutating persisted `wsnote` record schemas; conflating `force_redeliver` with compaction epoch reset.
14. **Drop `prepare.fallback_tiers`, Multi-Slot `prepare` Role Node & Fixed 5-Step Evaluation-Time-Deduplicated Fallback Chain — `(109)=a`, `(113)=a` + Owner voice refinement (confirmed 2026-12-27; supersedes `prepare.fallback_tiers` & single-slot `prepare` in `(93)=ok`):**
    - Drop `prepare.fallback_tiers` completely because a separate text override cannot be represented in the Tier Routing graph UI.
    - Register `PrepareTierRole = "prepare"` as a **multi-slot** packaged role node in `agent.tier_routing` (allowing `*`, `small`, and `medium` selectors directly in the Tier Routing graph UI, without `SingleSlotNominalTier` restrictions; retaining T0 legacy-bundle & downgrade guards).
    - Evaluate a fixed 5-step ordered LLM fallback chain: `prepare:small` → `prepare:medium` → `@caller.small` → `@caller.medium` → `caller self` (calling session's own `(backend, provider, model, effort)`, omitted gracefully when absent/unknown), deduplicating identical `(backend, provider, model, effort)` candidates at evaluation time (preserving first occurrence), followed by Go deterministic keyword/rule fallback (`(109)=a`) on standalone no-pool (`deterministic-no-pool`) or exhausted LLM chain (`deterministic-exhausted`).
    - **Rejected:** Keeping `prepare.fallback_tiers` outside Tier Routing (`(113)` option b); restricting `prepare` to single-slot `*`-only; stopping auto-fallback at `@caller.small` (`(113)` option c); failing closed without deterministic fallback (`(109)` options b/c).
15. **Unified Single-Projection Eligibility (`E`/`B`/`D`/`U`), Pure-Palette Dynamic Toggle Unification & Ticket 3 Runtime Settlement — `(122)`–`(130)`, `(132)=a`, `(133)=a`, `(134)=ok` (confirmed 2026-12-27; supersedes `(131)=b` freeze):**
    - Replace five drifting tool-visibility filters under `enforce` with one canonical `sessionToolEligibility(snapshot)` (`{eligible, directOnly, innerAllowed, reason}`), projecting static `L = E ∩ (B(role) ∪ D)`, live `ws/prepare` palette `P = E \ B(role)` (including `D \ B(role)` so `native-auto` direct `exec.*` stays unlockable), and live dispatch `E ∩ (B(role) ∪ U)`.
    - Route all optional/dynamic feature tools (`BoardSidecarEnabled` executor vs raw `whiteboard.*`, `computer_use`, `companion.*`, `tracker.*`, `wiki.*`, `conv.*`, `ext.chat.*`, `daemon.*`, `session.*`, `cron`) purely through live `E` into `P` with zero per-feature `enforce` branches or daemon auto-seeding (`(133)=a`), so mid-session toggles take effect on the next `ws/prepare` without `tools/list_changed`, prompt-cache churn, or session restart.
    - Adopt 4-value `prepare.mode` (`off | shadow | warn | enforce`) with automatic pre-compaction legacy grace (`(122)=a`), Lead Tier-0 `ws/prepare`+`ws/do` (+ `native-auto` `exec.*` `D`, `(123)=a`), `small`/`read-only`/`explore` read-only file Tier 0 + internal/sidecar exemptions (`(124)=a`), `enforce`-only Lead proactive core with core-mode knob branch (`(125)=a`, `(134)=ok`), `machine`-layer-only active ambient `# Notes` (`(126)=a`), and intact worker playbooks + compact `ws/prepare` trigger (`(127)=a`).
    - Unfreeze Ticket 3 (`(132)=a`, superseding `(131)=b`) and promote it to `ready/` (`blocked-by: Ticket 2`, compat T0 opt-in, default `off`).
    - **Rejected:** Per-feature `enforce` exception lists; `WhiteboardOnly` auto-seeding (`(133)` option b); keeping Ticket 3 frozen in `todo/` (`(131)=b`, `(132)` option b).
16. **Settled Lead Core & Shared Worker Skeleton Prose, Authority-Based Tier-0 Mapping & Pre-Implementation Code-Audit Guards — `(194)=a`, `(195)=a` (confirmed 2026-12-28):**
    - Keep `(127)=a` intact (preserve worker playbook bodies until shadow recall validation) and adopt the verbatim `p72` ~239w shared Worker `ws/prepare` Skeleton Block (with explicit `{{.Authority}}`, injected in both `runner_instructions.go` and non-hosted `playbook.render` without double-injection) alongside the verbatim `p72` Lead Proactive Core Prompt (~547w default / ~672w all knobs ON, within 500–800w).
    - Adopt all four verified code-audit guards into Ticket 3: (1) keep `renderManualBody` canonical and mode-blind so `prepare_palette.go` never loses canonical manual parts under `enforce`, (2) close `prepare_catalog.go` bundle coverage gaps (`file-access`, `command-execution`, tool-only bundle survival, explicit Selector-only allowlist), (3) key `B(role)` strictly on top-level-lead vs non-lead + authority (dropping tier; mapping `ops-runner` and write `sublead` `ship-handler` to `B(WriteWorker)`), and (4) enrich `01_core.d.ts` `prepare` description (`ws/do` two-call + `truncated`/`deferred_*` drain) while suppressing `exec.locked` guidance on `read-only` workers.
    - Rebase Ticket 3's compatibility baseline to `v0.57.0` on `main` / pre-change `develop` (Tickets 1 & 2 landed `.done/` at `7b245edb6e` & `44dcd0963328`).
    - **Rejected:** Reopening `(127)=a` to trim worker playbook procedural bulk inside Ticket 3 (`(194)` option b); deferring `p72` prose and audit-guard reconciliation out of Ticket 3 (`(195)` option c).

### Release Compatibility Classification (Baseline: `v0.56.2` on `main`)

| Surface | Tier | Compatibility Contract & Verification Requirement |
|---|---|---|
| `ws/prepare` MCP tool & schema | **T0** *(unreleased as of `v0.56.2`)* | Additive tool (capability-gated out of `tools/list` while `off` per `(108)=a`); callers targeting older servers must capability-gate and fall back cleanly before side effects. |
| `sessions.db` `prepare_state` column | **T0** | Nullable `ADD COLUMN` **without** bumping `sessionDBSchemaVersion`; v0.56.2 uses explicit column lists (`session_db_parts.go:315,441-466`) and preserves unknown columns. Must include `v0.56.2` backward-compat writer preservation test and clone-omission wiring (`session_migration_clone.go`). |
| `prepare.mode`, `prepare.timeout_sec` core-registry config keys & multi-slot `prepare` role node | **T0** | String-serialized values in `Config.Overrides` (`map[string]string`, preserved via `preserveConfigMembers` in v0.56.2 `wsconfig/config.go`). Zero new manifest JSON schema fields (`DisallowUnknownFields` = T3) and zero new `agent.tier_routing` struct fields (strictly decoded = T3; no `prepare.fallback_tiers` key per `(113)=a`). Must include old-writer preservation, `compaction_summary_compat_test`-style role downgrade & legacy bundle named `prepare`, `config-settings-ui.md`, and `config_transfer_audit_test.go` tests. |
| `ws/do` progressive unlock & thinned ambient prompt | **T0 opt-in** (`off` default in Tickets 1–3) | Legacy `off` path stays byte-for-byte unchanged against `v0.56.2`. Default-on flip (Ticket 4) is explicitly Owner-gated with Binding Anchor before/after evidence and `release-compatibility.md` migration assessment. |
| High-risk keyword hints | **T0** | Read-only rule/key-derived index; zero mutations to persisted `wsnote` record format. |

### Agreed Wire & State Contracts (Literal Sketches)

```json
// Selector structured JSON output (internal small-model -> Go Verbatim Injector)
{
  "intent_status": "ALLOW | BLOCK | REDIRECT",
  "flow_overview": "optional 2-4 line overview on first step of a multi-step flow",
  "current_step": "optional step identifier",
  "rule_ids": ["include-stem-or-part-id"],
  "step_bundle_ids": ["optional-step-bundle-id"],
  "unlock_tools": ["git.merge", "review.marker"],
  "note_keys": ["pref.local-daemon-prompt-reload"],
  "rationale_queries": [{ "query": "...", "paths": ["..."] }],
  "situational_note": "1-3 line intent-specific guidance or block/redirect reason"
}
```

```ts
// Caller-facing ws/prepare MCP tool input/output contract (Tier 0)
declare namespace ws {
  function prepare(args: {
    intent: string;
    step?: string;
    force_redeliver?: boolean;
  }): {
    intent_status: "ALLOW" | "BLOCK" | "REDIRECT";
    unlocked_tools: string[];          // newly unlocked in this turn (empty on BLOCK/REDIRECT)
    active_unlocked_tools: string[];   // cumulative unlocked set in current epoch
    flow_overview?: string;
    situational_note: string;
    rules_verbatim: Array<{ id: string; text: string }>;      // post-pipeline rendered delta only (bounded by 8,192 B reply cap)
    schemas_verbatim: Array<{ tool: string; dts: string }>;   // newly unlocked TS signatures delta only (1:1 with unlocked_tools)
    deferred_rule_ids?: string[];                             // selected part/chunk IDs deferred by response byte budget (not marked delivered)
    deferred_tools?: string[];                                // selected tools whose unlock+schema were deferred by response byte budget
    truncated?: boolean;                                      // true when deferred_rule_ids or deferred_tools is non-empty
    notes: Array<{ key: string; layer: string; value: string }>; // empty [] in Ticket 2 Phase 1; populated in Ticket 2 Phase 2
    rationale?: Array<{ commit: string; summary: string }>;
    epoch: number;
    fallback_mode?: "none" | "deterministic-no-pool" | "deterministic-exhausted";
  };
}
```

```go
// Server-owned per-session ledger shape (authoritative in Go; never script-writable)
type PrepareLedger struct {
    Epoch             int64             `json:"epoch"`
    UpdatedAt         string            `json:"updated_at"`
    UnlockedTools     []string          `json:"unlocked_tools"`
    DeliveredSections map[string]string `json:"delivered_sections"` // part_id -> content_hash
    DeliveredSchemas  map[string]string `json:"delivered_schemas"`  // tool_name -> schema_hash
    DeliveredNotes    map[string]string `json:"delivered_notes,omitempty"`  // "<layer>:<key>" -> content_hash (T0 additive)
    PendingRuleIDs    []string          `json:"pending_rule_ids,omitempty"` // deferred rule/chunk IDs queued for next turn (T0 additive)
    PendingTools      []string          `json:"pending_tools,omitempty"`    // deferred tool unlocks+schemas queued for next turn (T0 additive)
}
```

## Constraints

### Governing Manuals & Anchor
- `ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md` (Binding Anchor: document-layer retirement, stop conditions, qualitative before/after git-history evidence gate, no pre-digested stale intermediaries)
- `ai-docs/manuals/release-compatibility.md` (baseline: `v0.56.2` on `main`; T0–T4 classification, 8 LLM-refusal guardrails, common-default tightening requires Owner approval + migration assessment)
- `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first shipped text; no repo-only rules in shipped playbooks/prompts)
- `ai-docs/manuals/skill-authoring.md` (authoring standards for playbooks, conventions, and prompt parts)
- `ai-docs/manuals/wsflow-mirroring.md` (canonical `agents-plugin-wsflow/` packaging, manifests, hooks, runtime contracts)
- `ai-docs/manuals/config-settings-ui.md` (keep `config_registry*.go`, manifests, dashboard settings catalog, i18n, and generated assets in sync; also update `config_transfer_audit_test.go`)
- `ai-docs/manuals/performance.md` (bounded caches, process budget of 3 resident `ws-mcp`, storage/I/O rules)
- `ai-docs/manuals/testing.md` (unified waits, no prose pins, Windows parity, `wsl-build` offload for heavy Linux Go tests)

### Verified Codebase Seams & Hard Traps (Source Audit 2026-12-26/27)
1. **`ws/do` 120s script budget & upfront preflight:** `internal/wsdo/types.go:46` enforces a 110s soft / 120s hard script budget (`PauseTimer` hook exists at `wsdo/run.go:676`), and `internal/mcp/do_tool.go:468-512` preflights every literal call through `preDispatchCheckWithGuard` before execution—enforcing the two-call separation (`ws/prepare` direct -> `ws/do`) settled in `(87)=ok`.
2. **`EphemeralPool` lacks session isolation & is dashboard-only:** `internal/wsagent/ephemeral_pool.go:180-206` keys slots without `session_key` (`BoundedRotation` shares conversation history across sessions), defaults per-turn timeout to 30s (`:31-42`), and is constructed only in the dashboard daemon (`cmd/ws-mcp/dashboard.go:359-396`). Enforces the dedicated `(session_key, compaction_epoch)` runner + no-pool fallback settled in `(87)=ok` and `(109)=a`.
3. **Three distinct tool-visibility surfaces:** Do not conflate Lead code-mode Tier 0 (`internal/mcp/code_mode.go:76-119` + `isDirectTool` `server_exec_cutover.go:42`), Worker `AgentWSTools` (`internal/wsagent/builtin.go:67-173`, mapped to `WS_MCP_ALLOWED_TOOLS` which gates inner calls too — narrow listing only, never allowlist), and backend `DirectTools` (e.g. `internal/wsagent/agy.go:73-82`).
4. **Unified dispatch & fail-open key trap:** `callToolInternal` (`internal/mcp/server_dispatch.go:150-515`) centralizes direct, `ws/do`, and `ws/call` dispatch. Place progressive unlock immediately after `sessionToolAccess` (`:432`), keyed on the original `callerKey` (before sublead rewrite and before `do_tool.go:751-757` strips `session_key` from `fs.write`/`fs.edit`). Unknown/absent keys skip keyed gates (`:493`)—explicitly verify fail-closed posture for opted-in sessions. Host-native subagents reusing a lead key share that key's ledger.
5. **Post-pipeline verbatim part capture & mode-scoped palette:** `lead-workflow-manual` has 17 includes + separately appended `command-syntax` (18 files total, manifest-hash-verified via `internal/wsrsrc/loader.go:109-187`), transformed by `{{vars}}`, harness variants (`.claude`/`.codex`), `vanilla-*` alternates (`workflow_manual_mode.go:32-190`), exact-line knob replacements (`whiteboard_text.go:149+`), and user overrides (`playbook_overrides.go:194,277`). The injector MUST capture post-pipeline rendered text per part ID (never raw `.md` files) and expose only the parts/tools valid for the caller's session mode (`(86)=a`, `(111)=ok`).
6. **Multi-hook compaction reset & throwaway render server:** `RenderHostedRestoreBundle` (`internal/mcp/hosted_render.go:228-290`) runs on a throwaway render server and serves both `compaction` and `restart` plus send retries (gate on `cause == "compaction"` + retry dedupe, writing to shared `sessions.db`); `handleCompact` (`compaction.go:272-354`) returns `unsupported` for external leads and can target a descendant key (reset resolved `target` on `queued`/`pending`); external Claude auto-compaction reaches the daemon via `lead-revive` -> `workflow_manual` (`workflow_manual.go:631`, as well as `workflow_state` `:576-623`).
7. **External & ws-spawned harness timeouts & daemon drain:** ws-spawned Codex children omit `tool_timeout_sec` (`internal/wsagent/codex.go:446-539`, falling back to ~60s default); Claude Code spawned children use inline `--mcp-config` (`claude.go:591-597`) without `tool_timeout_sec` or `MCP_TOOL_TIMEOUT`; Ticket 1's empirical probes passed live 185s waits on Codex (`0.180.0`, `tool_timeout_sec: 600`), Claude Code (`2.1.358`, `MCP_TOOL_TIMEOUT=600000`), and Pi-RPC (`1.5.2`, `pirpc_bridge.mjs` `timeout: 600` plus undici `headersTimeout`/`bodyTimeout: 605_000`); arm64 disassembly proved AGY `1.6.4` has an unconfigurable hardcoded `180.0s` ACP `callToolMCP` cap, accepted under Home Discuss `(9731)=a` (Option A1); `hostedCallLinger` is `2m` (`cmd/ws-mcp/proxy.go:43`, shorter than 180s during daemon reload/cutover).
8. **Regression guards:** Preserve `260702` (`workflow_manual` lead-gating and non-empty default sections) and `260708` (structurally enforced compaction/revive preference restoration) on both legacy and opt-in paths.
9. **Closed Stop Conditions (Binding Anchor):** Child workers stop only on: (a) compatibility tier elevation above T0 (any T2/T3 boundary), (b) unverified external harness timeout blocking 180s operation — AGY 1.6.4's accepted Option A1 carve-out (`Home Discuss (9731)=a`) is exempt from Stop (b), (c) V2 Selector fidelity failure (any prose distortion, >0 early unlocks on `BLOCK`/`REDIRECT`, mode-palette leak, or regression below V1 baseline), (d) non-convergence after 1 retry total across failure stops, or (e) explicit Owner policy/migration gate (Ticket 4 default-on flip).

## Completion & Drop Criteria

- **Done:** All 4 adopted Child Tickets (Tickets 1–4) are in `.done/` on `develop`, V2 Selector fidelity and T0 compatibility preservation tests pass, Binding Anchor qualitative before/after evidence confirms net value with zero `260702`/`260708` regressions, and Owner approves closing the Epic after final verification.
- **Dropped:** Owner explicitly abandons the `ws/prepare` architecture (e.g., if external harness timeouts cannot support blocking preparation or dogfood evidence shows net regression over the legacy ambient path); remaining unstarted children are moved to `.dropped/` and the `off` legacy path remains authoritative.
- **Deferred:** Automated memory write paths (note-candidate extraction, continuous Medium-agent curation, write hygiene, cross-session synthesis) remain intentionally deferred to `261204-research-werk-cost-efficient-multitier-memory-architecture` / `bg-memory-agent`; default-on flip (Ticket 4) remains explicitly deferred behind Owner evidence approval.

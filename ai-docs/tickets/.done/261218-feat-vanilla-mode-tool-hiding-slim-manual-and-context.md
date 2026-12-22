---
title: Vanilla 모드 SW 툴 30개 비노출 · 슬림 리드 매뉴얼 · 초기 컨텍스트 정리
parent: 261218-epic-workflow-mode-vanilla-and-registry
blocked-by:
  - 261218-feat-workflow-mode-registry-and-scoped-config
related:
  261117-feat-role-scoped-workflow-context: context - future per-role manual modularization stays orthogonal to mode-based filtering
  261218-feat-ws-mcp-tickets-close-review-evidence-gate: ordering - future review.receipt must be covered by the namespace gating predicate; test both landing orders
  261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker: ordering - shared Spawning helper extraction is order-independent across Child2/Child3
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4a6a7fbfeee7ff99
sage-review-design-reviewed: 4a6a7fbfeee7ff99
completed: 2026-12-22
---

# Vanilla Mode: Hide 30 SW Tools, Slim Lead Manual, and Clean Initial Context

## Background

Today, every lead session receives the full 61,456-byte rendered software-engineering workflow manual (`agents-plugin-tool/internal/mcp/hosted_render_test.go:136-158`) covering Git, Worktree, Ticket, Run, Risk Rubric, Review, and the SW Delegate gate, the 30 SW-workflow MCP tool definitions verified in `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` (176 tools total; 29 are currently visible in the hosted lead catalog because `git.search` is allowlist-hidden outside tracker support; against the current 18,778-byte `<tool-catalog>` baseline, excluding the set removes 7,427 B — 6,839 B exec declarations plus 588 B brief index; `agents-plugin-tool/internal/mcp/hosted_render_test.go#L136-L158`, `agents-plugin-tool/internal/mcp/code_mode_catalog.go#L193-L265`, `agents-plugin-tool/internal/mcp/code_mode_catalog.go#L418-L448`), and SW-specific initial-context warnings (bootstrap staleness, occupied `impl/*` root, review watermark/track nudges, parallel worktree directive). For non-SW users running in `vanilla` mode, this wastes context budget, exposes irrelevant tools, and causes the agent to talk about tickets, branches, and PR reviews in plain work folders.

Building on Child 1's `internal/wsflowmode` registry and resolved effective mode (pending 261218-feat-workflow-mode-registry-and-scoped-config), this ticket gates the 30 SW tools across every discovery and dispatch surface, renders a slim (~12 KB) `vanilla` lead manual with codified general working rules, and cleans initial-context banners while keeping `# Manuals` and `# Notes`.

## Decisions

- **(5547) Hide and block all 30 SW workflow tools in `vanilla`:** When the effective mode spec has `HideSWWorkflowTools == true` (`vanilla`), exclude from discovery and reject at dispatch all 30 verified tools (`internal/mcp/testdata/tools_golden.json`):
  - `git.*` (10): `git.status`, `git.diff`, `git.log`, `git.followups`, `git.search`, `git.merge_base`, `git.merge_plan`, `git.merge`, `git.commit`, `git.resolve_impl_branch`
  - `worktree.*` (4): `worktree.acquire`, `worktree.release`, `worktree.remove`, `worktree.list`
  - `tickets.*` (12): `tickets.query`, `tickets.close`, `tickets.move`, `tickets.create_empty`, `tickets.template`, `tickets.checklist`, `tickets.sage_gate`, `tickets.sage_stamp`, `tickets.acquire`, `tickets.release`, `tickets.index_init`, `tickets.verify`
  - `review.*` (2): `review.marker`, `review.stamp`
  - `rationale.query` (1)
  - `route.resolve_implement` (1)
  - Per (5565): the predicate is defined as full-namespace coverage (`git.*`, `worktree.*`, `tickets.*`, `review.*` plus `rationale.query` + `route.resolve_implement`); the 30-tool enumeration above is the verified baseline on the current golden (10+4+12+2+1+1; `review.receipt` not yet present). Do not freeze an unconditional count-30 — tools later added to these namespaces (e.g. `review.receipt` from the ready `261218-feat-ws-mcp-tickets-close-review-evidence-gate`) are gated automatically, and both landing orders are tested.
  Hook ALL gating surfaces cleanly (mirroring the `noAgent` / whiteboard / tracker gating pattern):
  1. `tools/list` → `filteredToolsFor` / `toolAllowed` (`mcp/server_inventory.go:354-473,671-687`)
  2. Keyed discovery → `callDiscoveryTools` / `sessionToolAccess` (`mcp/server_inventory.go:479-515,528-615`)
  3. Code mode / `<tool-catalog>` / `ws/doc` → `codeModeVisibleTools` (`mcp/code_mode_catalog.go:193-265`) and `handleDoc` (`mcp/doc_tool.go:33-181`, which projects the two gated discovery paths)
  4. Dispatch & `ws/do` preflight/runtime → `callToolInternal` (`mcp/server_dispatch.go:31-39,180-193,262-273`), plus child-tool allowlist filtering across BOTH `ChildSafeWSTools` (`internal/wsagent/builtin.go:83+`) AND concrete `runner_process` worker profile allowlists when spawning subagents under `vanilla`.
  - *Rejected:* Hiding tools only in `<tool-catalog>` while leaving `ws/do` or direct calls executable, filtering only `ChildSafeWSTools` while leaving worker profile allowlists unfiltered, or keeping `git.status`/`git.log` visible in `vanilla`.
- **(5554) Single captured pre-MCP launch target contract:** Accept one captured workflow mode target per session (passed into MCP attachment/context by Child 4 once pinning lands; defaulting to resolved workspace mode when unpinned in unit/non-hosted paths) and share that single captured mode across manual rendering, tool discovery, dispatch enforcement, and child-tool allowlists — never resolving independent modes per surface (pending 261218-feat-session-launch-mode-pin-and-forced-rotation-banner). Coherence per (5565): before Child 4's hosted pinning lands, hosted manual/tools stay existing wsflow even after direct config edits; the unpinned resolved-workspace-mode fallback applies only to standalone/test paths; Child 4 later provides the single captured target to all caches, dispatch, and child allowlists.
- **(5565) Child2 batch-design scoping (auto-confirmed):** (1) canonical gating predicate = full SW namespaces `git.*`, `worktree.*`, `tickets.*`, `review.*` plus `rationale.query`/`route.resolve_implement`; retain the 30-tool verified baseline and derive current gated-inventory coverage including future `review.receipt` from the ready `261218-feat-ws-mcp-tickets-close-review-evidence-gate` — do not freeze an unconditional count-30; test both landing orders. (2) Availability is relative to the same product/role/authority `wsflow` baseline and never overrides the agentless `exec.shell` denial; add an actual manual byte regression assertion, current measurement only logs. (3) Backward-compatible single-source assembly: keep the `lead-workflow-manual.md` legacy `LoadFS` entry and default includes containing ONLY preexisting wsflow/shared text, extract contiguous shared parts preserving order/whitespace, put Vanilla-only prose in separate manifest-verified parts unreachable by legacy includes; the new mode-aware assembly helper reuses `resolveIncludes`/manifest validation, vars, product markers, and overrides — no whole-manual fork and no profile/harness suffix overload; no unknown workflow markers or Vanilla additions enter the legacy default path. (4) Before Child 4 hosted pinning, hosted manual/tools stay existing wsflow even after direct config edits; unpinned resolved fallback is standalone/test only. (5) Shared Spawning helper extraction remains order-independent with Child 3.
- **(5548, 5555) Slim `vanilla` lead manual (61,456 B baseline → ~12 KB target) with codified general rules:**
  - Strip SW-only sections in `vanilla`: Git, Worktree, Ticket (`/lead-ticket`), Run (`/lead-run`), Risk Rubric, Review (`/lead-review`), and SW-specific Delegate gate / ticket escalation rules.
  - Keep and de-SW core general sections: core evidence/response discipline, Asking the user & Discussion (plain non-SW phrasing), Explanations & Interactive views (`<ws:view>`), Spawning helpers & Choosing a tier, Notes & Agenda, User alerts & alarms, Peer leads / Hiring hosted peers, User commands, and optional Whiteboard (de-SW'd wording — no ticket/merge/review references) & Tracker when enabled.
  - **Codify two standing general rules explicitly in `vanilla` manual prose** (non-SW phrasing, honoring `workflow.prefer_subagent` when set):
    1. *Manualizing recurring user instructions:* When the user states a repeatable procedure, convention, or domain workflow they want followed across sessions, offer/record it as a concise markdown manual under `ai-docs/manuals/` (with one-line `summary:` frontmatter) rather than repeating it in chat.
    2. *Minimizing direct exploration & appropriate delegation:* Prefer delegating multi-file searches, repetitive file/data inspections, or bulk operations to lightweight subagents (`explore`, `ops-runner`, `prose-writer`) to keep the lead's context clean, reserving direct inspection for small targeted lookups. Per epic decision (5555), do NOT name `file-editor` here — Child 3 publishes the `file-editor` recommendation alongside its worker implementation so Child 2 and Child 3 remain independent siblings after Child 1.
  - Separate workflow-mode conditional markers cleanly from existing product-mode markers (`ws:full-only`, `ws:wsflow-only`, `ws:hosted-only`, `ws:native-only` in `mcp/playbook_render.go:20-74`) using explicit mode markers (e.g. `<!-- ws:mode=wsflow -->...<!-- /ws:mode -->` and `<!-- ws:mode=vanilla -->...<!-- /ws:mode -->`) so `WS_MCP_NO_AGENT=1` standalone behavior is completely orthogonal and untouched. Per (5565), mode markers are consumed by the new mode-aware assembly (Phase 1 step 2) where needed; no unknown workflow markers and no Vanilla-only additions enter the legacy default include path.
  - *Rejected:* Forking a completely separate copy-pasted lead manual file that drifts on shared sections (Whiteboard, `<ws:view>`, Notes/Agenda, Alerts, Peer Leads), or overloading `ws:full-only` / `ws:wsflow-only` (which control `noAgent`, not workflow mode); per (5565), also rejected is encoding the workflow mode as a profile/harness suffix variant of the loader.
- **(5549) Clean initial context in `vanilla`, preserving `# Manuals` and `# Notes`:**
  - In `renderManualContext` (`mcp/workflow_manual_render.go:258-301`) and the profile/parallel-worktree injection block of `renderWorkflowManualParts` (`mcp/workflow_manual_render.go:180-199`; the function begins at line 42):
    - When `spec.IncludeSWBanners == false` (`vanilla`): suppress `bootstrapStalenessWarning` (276), `occupiedRootAnnouncement` (279), `reviewWatermarkNudge` (289), `reviewTrackNudge` (290-297), worktree profiles block (182-187), and `injectParallelWorktreeDirective` (197-199).
    - Keep `Session State` (agenda/checklist), `mailboxAddressAnnouncement`, `notesCleanupWarning`, `# Manuals` (`computeManualsFor`, with non-SW-friendly header copy when in `vanilla` — e.g. "Shared team procedures and guides" instead of "build, deploy, env setup"), `# Notes`, `workflow.lang`, compaction `<ws-restore>`, and emit a concise `workflow_mode: vanilla` state line.
    - Leave harness-native `AGENTS.md` / `CLAUDE.md` loading completely untouched.
- **Compatibility tier — T0 (transparent), patch-safe on `develop`:**
  - Default mode remains `wsflow` (`HideSWWorkflowTools == false`, `IncludeSWBanners == true`): existing `wsflow` tool inventory, golden catalogs, manual text, and initial context are unchanged.
  - In `vanilla`, pre-dispatch refusal of SW tools follows the T0 role/mode refusal pattern (`ai-docs/manuals/release-compatibility.md:88`, `server_dispatch.go:180-193`); no tool is removed from `wsflow`.
  - Updated `lead-workflow-manual` resources regenerate `agents-plugin-wsflow/rsrc/manifest.json` keeping `schema_version: 1` (`wsrsrc/manifest.go:22-38`).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — zero repo-specific ticket stems, hashes, or devenv-only references in any manual/context text.
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`) — keep vanilla manual concise, crisp, and verifiable.
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`) — regenerate `rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`) and preserve `WS_MCP_NO_AGENT=1` standalone contracts and `<ws-preload playbook="…">` markers.
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Preserve existing `wsflow` golden byte budgets and snapshots (`tools_golden.json`, lead catalog caps, `wsflow` manual goldens) with zero regressions.

## Prior Decisions

- a0749d0378 (2026-12-18, commit): "fix(wsflow): remove retired lead-review template tokens in escalation prose" — bearing: constrains
- `261214-epic-mcp-schema-diet-and-gap-audit` (`8370cf7b2d43`, `.done/`): Establishes strict lead catalog byte ceilings (standard lead ≤24,000 B, full lead ≤32,000 B, Tier 1 lead ≤13,800 B) and `tools_golden.json` (176 tools) — bearing: constrains (`wsflow` goldens must stay unchanged while `vanilla` measurably shrinks both catalog and manual bytes).
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Phase 3 of 261216-feat-user-message-ephemeral-pre-router shares execution admission with public dispatch and setting changes so the same board has one writer through settlement." — bearing: constrains
- e83b0a7f61 (2026-12-17, commit): "Phase 1 requires silent children to lose every authority on teardown, including after downgrade." — bearing: constrains
- d7d2ad33d8 (2026-12-13, commit): "agenda.list implements the already-committed key?/full? contract: no args stays byte-identical" — bearing: constrains
- b040ae211a (2026-12-10, commit): "Place the bounded package drain after Daemon.Close has joined the agent runner and host.wait has joined proxy callers, so unrelated live requests never wait on shared render or sweep work." — bearing: constrains
- 261130-feat-ws-agent-spawn-inline-playbook (2026-12-01, commit): "The independent lite review found synthetic worker renders could advertise unavailable delegation tools." — bearing: constrains
- 171a9ee132 (2026-11-21, commit): "Pure move refactor: terminology and caller detection moved to playbook_terminology.go; tier, namespace, and variable resolution to playbook_vars.go." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp, agents-plugin-tool/internal/wsagent, agents-plugin-wsflow/rsrc |
| scope.surface | cross-module | Tool discovery, dispatch, workflow manual rendering, and child worker allowlists change together |
| scope.new_public_symbol | no | None named; the new predicate and mode selector are internal to existing packages |
| scope.new_type_contract | no | None named; the work consumes the pending wsflowmode ModeSpec contract |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/hosted_render_test.go, agents-plugin-tool/internal/mcp/tool_catalog_test.go, agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py |
| complexity.reuse_points | confirmed | filteredToolsFor, callDiscoveryTools, codeModeVisibleTools, callToolInternal, selectPlaybookBlocks, renderManualContext, ChildSafeWSTools, wsrsrc.resolveIncludes/LoadPartFS/loadAndVerify |
| complexity.side_effect_risk | high | Hiding 30 tools across discovery, dispatch, and child allowlists can change the live toolset |
| risk.correctness | high | The namespace predicate (30-tool baseline), four gating surfaces, single-source byte-identity fixture, and catalog/manual budget assertions must all agree |
| risk.fit | moderate | Existing product-mode and discovery gates provide a direct seam, but the mode foundation is pending |
| risk.test | high | Coverage spans tools/list, ws/doc, ws/do, direct dispatch, worker profiles, goldens, and Python bundle tests |
| risk.security_or_contract | high | Tool hiding is an authority boundary and the change is recorded as T0 |

## Phases

### Phase 1: Gate 30 SW tools, render slim `vanilla` lead manual, and clean initial context

1. **Tool visibility & dispatch gating (`internal/mcp/`, `internal/wsagent/`):**
   - Define the canonical SW workflow tool gating predicate as full-namespace coverage — `git.*`, `worktree.*`, `tickets.*`, `review.*` plus `rationale.query` and `route.resolve_implement` — sourced from `wsflowmode` policy / `internal/mcp` helper, cross-checked by a unit test against `tools_golden.json`: the verified 30-tool set (10 `git.*` + 4 `worktree.*` + 12 `tickets.*` + 2 `review.*` + 2 named) is the current baseline and the count is derived from the golden inventory, not frozen unconditionally, so namespace tools added by later tickets (e.g. `review.receipt` from the ready `261218-feat-ws-mcp-tickets-close-review-evidence-gate`) are gated automatically. Test both landing orders (this ticket before and after the evidence-gate ticket).
   - Availability stays strictly subtractive relative to the same product/role/authority `wsflow` baseline (per (5565)): `vanilla` exposes only what that baseline already allows minus the gated set, and never overrides an existing denial — in particular it must not re-enable the agentless `exec.shell` denial.
   - Accept one captured pre-MCP workflow mode target (per epic decision (5554), wired by Child 4 at session launch; per (5565) the resolved-workspace-mode fallback applies only to standalone/test paths and hosted manual/tools stay existing wsflow even after direct config edits until Child 4 pinning lands; pending 261218-feat-session-launch-mode-pin-and-forced-rotation-banner) and use it consistently across manual rendering, tool discovery, dispatch gating, and child-tool allowlists.
   - Gate all 4 surfaces when `spec.HideSWWorkflowTools` is true: `filteredToolsFor`/`toolAllowed`, `callDiscoveryTools`/`sessionToolAccess`, `codeModeVisibleTools` (`<tool-catalog>` + `ws/doc`), and `callToolInternal` (direct + `ws/do` preflight/runtime) with a clear actionable refusal message naming the active `vanilla` mode.
   - Filter BOTH `ChildSafeWSTools` (`wsagent/builtin.go`) AND concrete `runner_process` worker profile allowlists for subagents spawned under a `vanilla` session so read-only `git.*`/`tickets.*`/`review.*`/`rationale.query` tools are never exposed to vanilla workers.
2. **Mode-conditional manual rendering & `vanilla` content (`agents-plugin-wsflow/rsrc/lead-workflow-manual/`, the included `agents-plugin-wsflow/rsrc/ticket-section.md`, `delegate-section.md`, `run-section.md`, `risk-rubric.md`, and `review-section.md` fragments, `internal/mcp/`):**
   - Add a mode-aware manual assembly helper in `mcp/` running alongside (orthogonal to) `selectPlaybookBlocks` (`noAgent`/`hosted`) that composes the manual from manifest-verified parts per workflow mode: extract the contiguous shared parts from `lead-workflow-manual.md` and its `includes:` fragments preserving order and whitespace, keep the legacy `LoadFS` entry and default includes containing ONLY preexisting wsflow/shared text, and put Vanilla-only prose in separate parts unreachable by the legacy includes (the `LoadPartFS` pattern already used for `command-syntax` via `mcp/command_syntax.go:29` and `whiteboard-execute` via `mcp/whiteboard_text.go:73`). The helper reuses `resolveIncludes` (`internal/wsrsrc/loader.go:379`), manifest hash validation (`loadAndVerify`), variable substitution (`substituteVars`), product markers (`mcp/playbook_render.go:20-74`), and `ws:override` blocks — no whole-manual fork and no encoding of the mode as a profile/harness suffix variant (`resolvePlaybookPath`, `internal/wsrsrc/loader.go:182-187`). Keep the `<!-- ws:mode=wsflow -->` / `<!-- ws:mode=vanilla -->` marker policy for region selection inside the new assembly where needed, handling nested/paired regions cleanly.
   - This part-level assembly replaces the single-body assembly path — body-level mode filtering over the assembled `fullBody` (a `selectWorkflowModeBlocks(body, mode)`-shaped filter) — only in the new mode path; the legacy single-body path (`wsrsrc.LoadFS` body+includes assembly at `internal/wsrsrc/loader.go:165-171` followed by `selectPlaybookBlocks` filtering at `mcp/playbook_render.go:351`) is preserved unchanged as the default `wsflow` path, and no unknown workflow markers or Vanilla additions enter it.
   - Annotate `lead-workflow-manual.md` (and its included fragments / whiteboard text variants in `mcp/whiteboard_text.go`) so `wsflow` renders verbatim to existing behavior while `vanilla` drops Git, Worktree, Ticket, Run, Risk Rubric, Review, and SW Delegate sections, de-SWs Discussion/Whiteboard wording, and includes the codified general rules (manualizing recurring user instructions into `ai-docs/manuals/` + minimizing direct exploration / appropriate delegation).
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`schema_version: 1`) and embedded package assets.
   - Shared Spawning helper extraction remains order-independent with Child 3 (`261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker`) per (5565): if Child 3 lands first, reuse its extraction verbatim; if this ticket lands first, Child 3 locates the extracted shared part via search instead of forking.
3. **Initial-context cleanup (`mcp/workflow_manual_render.go`, `mcp/manuals_announcement.go`):**
   - Gate `bootstrapStalenessWarning`, `occupiedRootAnnouncement`, `reviewWatermarkNudge`, `reviewTrackNudge`, worktree profiles block, and `injectParallelWorktreeDirective` behind `spec.IncludeSWBanners`.
   - Keep `Session State`, `mailboxAddressAnnouncement`, `notesCleanupWarning`, `# Manuals` (with mode-appropriate non-SW framing in `vanilla`), `# Notes`, `workflow.lang`, and emit `workflow_mode: vanilla` context marker when in `vanilla`.
4. **Tests & byte-size assertions:**
   - Assert every tool matched by the canonical namespace predicate (full `git.*`, `worktree.*`, `tickets.*`, `review.*` plus `rationale.query` + `route.resolve_implement`; current golden baseline = the verified 30-tool set, count derived not frozen, future `review.receipt` covered automatically) is hidden from `tools/list`, `ws/doc`, `<tool-catalog>`, and refused by `callToolInternal` + `ws/do` in `vanilla` under both landing orders (with and without the evidence-gate tool), while non-SW tools retain exactly the availability and refusals of the corresponding product/role/authority wsflow baseline (including `fs.*`, `exec.*`, `agent.*`, `mailbox.*`, `note.*`, `agenda.*`, `todo.*`, `config.*`, `whiteboard.*`, `tracker.*`, `wiki.*`, `companion.*`, `conv.*`, `cron`, `compact`, `workflow_manual`, `workflow_state`); never re-enable tools denied by that baseline, including agentless `exec.shell`.
   - Assert `wsflow` manual and catalog goldens are byte-identical / within existing caps (baseline reference 61,456 B, `hosted_render_test.go:136-158`), and assert the actual manual byte regression gates required by (5565)(2): `vanilla` rendered lead manual within the ≤16 KB budget (target ~12 KB per (5548)/(5555)) and `<tool-catalog>` shrinks by ≥6 KB. Current measured byte counts (wsflow baseline size, vanilla rendered size, catalog reduction) are logged in test output, not asserted as frozen constants.
   - Assert `vanilla` initial context omits bootstrap/occupied-root/watermark/track/parallel-worktree banners while retaining `# Manuals` and `# Notes`.
   - Backward-compatibility fixture test: the legacy loader (`wsrsrc.LoadFS` with the legacy `includes:` list) against the new checkout resources renders `wsflow` bytes identical to the pre-extraction fixture after normalization; the only permitted difference is the separately authorized Child 3 shared-Spawning-helper extraction (per (5565)(3)).
   - Run `TestShippedManifestUpToDate`, shipped-surface boundary checks, and `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`.

**Verification boundary:**
- `go -C agents-plugin-tool test ./internal/mcp ./internal/wsrsrc ./internal/wsagent ./internal/wsflowmode ./internal/wstestutil` (including golden, manifest, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`; pending 261218-feat-workflow-mode-registry-and-scoped-config for `./internal/wsflowmode`).
- `pytest agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` (or repo's standard Python test runner for `agents-plugin-wsflow/tests/`).

### Result (a958578784) - 2026-12-22

- The live inventory contains 180 tools. Vanilla subtracts all 31 software-workflow tools, including `review.receipt`, across discovery, both Code Mode cache keys, direct calls, `ws/call`, and `ws/do` preflight and runtime. The predicate covers future namespace members. Agentless execution restrictions remain in force.
- Hosted sessions keep wsflow until Child 4 supplies a trusted launch pin. Unpinned standalone connections read scoped configuration once without installing watchers. Worker launches filter the final profile before projecting catalogs, environment, and approvals. The additive, deny-only `parent_workflow_mode` record field preserves the restriction across rejoin and nested spawns (compatibility Row 71, T0).
- The manifest stays at schema 1. The legacy default, Codex, and Claude `LoadFS` byte digests matched their pre-extraction fixtures. Shared helper text lives in `spawning-helpers.md`. With optional sections enabled, Vanilla static prose measured about 12.9 KB and the paired catalog shrank by 7,480 B. The full wsflow lead catalog remained 31,990 B. Context checks covered retained manuals, notes, and session state alongside omitted software-specific banners.
- Normal and race runs covered mcp, wsagent, wsrsrc, wsflowmode, wsconfig, wstestutil, and wspackage, including both static guards and the manifest check. Split runs and focused retries covered every outstanding case after process timeouts, Git subprocess crashes under ThreadSanitizer, and intermittent watcher, inbox, and holder timing failures. The combined runs were not uniformly green. Top-level inventories reconciled to 3,212 passes and 13 skips for MCP and 3,603 passes and 6 skips for workers. No Go data race was reported. Worker fixtures emitted 33 expected compaction and rotation warnings per complete suite.
- Go vet and Windows amd64 test compilation passed for all seven packages. Package asset verification, the Python bundle and shipped-boundary checks passed. Python discovery ran 271 tests with five skips.
- Temporary Go overlays exercised 31 gated names with a shared stress allowlist and again using the seven nonempty registered worker and support allowlists individually. All seven retained exactly the harmless tools their baseline exposed. The five lead registrations have empty worker lists. The committed suite retains the registry filter table and the independent four-surface tests.
- Child 4 must carry the hosted launch pin into daemon-originated router and board launches in `wsagent/router_silent.go` when hosted leads can first select Vanilla.
- Full independent review of `16a6121d89ba..a958578784` found no Critical or Important items. Minor notes covered Whiteboard heading depth, fixture duplication and spelling, and retaining the combined profile matrix as a future regression test.

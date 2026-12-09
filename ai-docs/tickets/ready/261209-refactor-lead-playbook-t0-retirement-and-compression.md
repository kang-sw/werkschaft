---
title: "리드 플레이북 Stage 3 (T0): lead-use-mailbox·lead-check-blockers T0 은퇴, tracker·온디맨드 5종 압축 및 매뉴얼 모순 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cc34ff23bfb822e7
sage-review-completeness-reviewed: cc34ff23bfb822e7
---

# Lead Playbooks Stage 3 (T0): T0 Retirement, Tracker & On-Demand Compression, and Manual Contradiction Cleanup

## Background

Following Stage 1 (`lead-ticket`/`lead-delegate`/`lead-run`/`lead-review` + `risk-rubric` embedded into `lead-workflow-manual`) and Stage 2 (`a56f3c5d94`, compressing 8 core manual files from ~82.2 KB to 42.6 KB / 457 lines and `ws-view` by -51.2%), a full audit of all 15 `agents-plugin-wsflow/skills/lead-*` skills, 13 `rsrc/lead-*` playbook directories (counted with `find agents-plugin-wsflow/rsrc -maxdepth 1 -type d -name 'lead-*'` in the full checkout), conditional manuals (`tracker.md`), and Go runtime wiring (`develop @ 86a630736`) identified three high-ROI T0-safe cleanups ahead of the Daemon-Only (T3) transition:

1. **Obsolete lead playbooks (`lead-use-mailbox`, `lead-check-blockers`):**
   - `lead-use-mailbox` (`129L / 6,929B` including `arm-the-wait.md` + `skills/lead-use-mailbox/SKILL.md` `14L / 894B`) has zero references from `lead-workflow-manual.md`, mostly duplicates `toolsot/09_mailbox.d.ts` (`mailbox.send`/`recv`/`lookup_peers`), teaches standalone CLI env-vars (`WS_MAILBOX*`) disabled in hosted sessions (`runner_lead_start.go:196-198`), omits `mailbox.workspace_peers` and `conv.sessions`, and contributes ~2–3 unique behavioral lines (peer-lead equal workflow authority + `mailbox.workspace_peers`/`conv.sessions` discovery) plus its `arm-the-wait.md` / `arm-the-wait.claude.md` includes, the only shipped instructions for waking an idle standalone lead on mail (background `{{.MailboxWaitCommand}}` launch, harness push/watch precedence, the Codex `Stop`-hook registered-address rule); that guidance is retired without a fold per `(3003)`.
   - `lead-check-blockers` (`8L / 518B` + `skills/lead-check-blockers/SKILL.md` `12L / 441B`) is an 8-line mid-discussion checkpoint that belongs as a single bullet inside `lead-workflow-manual.md` `### Discussion`.
2. **Uncompressed conditional & on-demand playbooks:**
   - `agents-plugin-wsflow/rsrc/tracker/tracker.md` (`168L / 8,330B`) is conditionally embedded into every tracker-enabled `workflow_manual` call (`whiteboard_text.go:103-109`, `tracker_query.go:249-272`) and was missed by Stage 2 compression (unlike `whiteboard.md`, which shrunk 294L -> 74L).
   - Five on-demand lead playbooks carry duplicated `### Spawning helpers` boilerplate, repeated config/index procedures, or high prose density: `lead-tune` (`118L / 8,453B`), `lead-bootstrap` (`194L / 10,148B`), `lead-mockup` (`97L / 4,428B`), `lead-ship` (`128L / 6,436B`), and `lead-audit-doc` (`34L / 1,312B`). (`lead-coauthor-paged-document`, `tracker-assign`, `tracker-admin`, `tracker-hooks`, `review-config`, `ship-config`, `whiteboard` stay unchanged.)
3. **Manual contradictions uncovered during audit:**
   - `lead-workflow-manual.md:17-19` unconditionally instructs leads to invoke `{{.SkillNamespace}}:lead-revive` after compaction, even though `/lead-revive` is omitted from `HostedPlaybookCommands` (`preload_commands_test.go:34`), forcing `runner_instructions.go:115-116` to patch around the contradiction.
   - `whiteboard_text.go:30-43` (`whiteboardManualMandate`) overlaps `whiteboard.md:64-66` (`## Each turn`) and `TicketQueueWhiteboard` (`ticket-section.md:25-43`).
   - *(Verified non-issue: `# Interactive views` references in `lead-workflow-manual.md:64` and `whiteboard.md:58` are intentionally conditional because `runner_instructions.go:132-143` injects `# Interactive views` when `rec.WhiteboardOnly && rec.CompanionRole == ""` and falls back to `convention.read(name: "ws-view")` otherwise.)*

## Decisions

- **(2990)=a (Owner, 2026-12-09):** Execute a two-stage plan: land Stage 3 (T0-safe lead playbook cleanup, `lead-use-mailbox` & `lead-check-blockers` T0 redirect retirement, `tracker.md` & 5 on-demand playbooks compression, and manual contradiction fixes) first, then proceed immediately to Stage 4 (Daemon-Only architecture transition, T3).
  - *Rejected:* Bundling T0 playbook cleanup into a single T3 Daemon-Only rewrite (delays immediate token/surface savings and mixes T0 and T3 risk) or stopping at quick wins without Stage 4 design.
- **(2994)=ok (Owner, 2026-12-09):** Retire `lead-use-mailbox` and `lead-check-blockers` by removing `skills/lead-use-mailbox/`, `rsrc/lead-use-mailbox/`, `skills/lead-check-blockers/`, and `rsrc/lead-check-blockers/` and intercepting both stems in `agents-plugin-tool/internal/mcp/playbook_tools.go` (`readPlaybook`, matching the `lead-discuss` early T0 redirect pattern), while retaining `mailboxWaitCommandVar` interpolation in the `lead-use-mailbox` T0 redirect so older installed plugins and legacy `WS_MCP_CLI_NAME=ws-cli` tests (`TestEmbeddedResourcesAcceptOlderSkillShims`, `TestLegacyLauncherRendersMailboxCLIFromRetainedPackage`) remain 100% T0-compatible until Stage 4 (Daemon-Only T3).
  - *Rejected:* Keeping live `skills/*/SKILL.md` shims in `HostedPlaybookCommands` (leaves dead `/lead-use-mailbox` and `/lead-check-blockers` dashboard commands exposed).
- **(2995)=ok (Owner, 2026-12-09):** Execute as a single Phase 1 `refactor`, preserving `ws:hosted-only` discovery guards in `lead-ship`/`lead-mockup`/`lead-audit-doc` (`test_skill_dispatch_contracts.py:200,213-219`) and leaving `# Interactive views` references unchanged (`runner_instructions.go:132-143` conditional injection).
  - *Rejected:* Splitting into 2 phases (double `wspackage` regeneration and double `w5090` test runs) or deleting `ws:hosted-only` markers early (couples Stage 3 T0 to Stage 4 Daemon-Only marker demolition).
- **(2996)=ok (Owner, 2026-12-09):** Compatibility Tier **T0 transparent** (`AGENTS.md` `### Compatibility Tiers`, `ai-docs/manuals/release-compatibility.md:85-87`). Adding `readPlaybook` T0 redirects preserves old plugin callers (`ErrPlaybookNotFound` avoided), `LeadSectionHashes` (`wsrsrc/lead_sections.go:35-54`) hashes manual sections dynamically at launch, and no MCP tool/argument, `/mcp` hello, or on-disk store schema changes. All matching `AGENTS.md` `### Implementation Conventions` manuals are binding.
- **(3001)=a (Owner, 2026-12-09):** Worker-drafted, meaning-preserving compression is authorized **for this ticket only**, bounded by each file's preserve list in Phase 1 step 2. A sentence whose removal or rewording would change behavior is a mandatory worker `blocked` stop raised to the owner, and the owner's pre-merge review takes the form of a concise per-file reduction summary posted to the whiteboard topic: before/after lines and bytes plus what was cut or folded and where (owner clarification, 2026-12-09: that summary suffices; no full-diff walkthrough is required). This is a scoped exception to `261116-epic-lead-orchestration-profile` "Authoring" (09) and `261117-refactor-playbook-compression` "Method" (78), (80); `(3004)` extends it to Phase 1 steps 1 and 3, and that lead+owner authoring rule stays in force outside this ticket.
  - *Rejected:* (b) the lead drafts each compressed file with the owner while the worker does only the redirects, contradiction fixes, regeneration, and tests; (c) dropping step 2 from this ticket and moving these files into `261117-refactor-playbook-compression`'s scope.
- **(3003)=c (Owner, 2026-12-09):** Retiring `lead-use-mailbox` drops the standalone-lead wake-on-mail guidance (`rsrc/lead-use-mailbox/arm-the-wait.md`, `arm-the-wait.claude.md`: background `{{.MailboxWaitCommand}}` launch, harness push/watch precedence, Codex `Stop`-hook rule) until Stage 4; do not fold arm-the-wait lines into `lead-workflow-manual.md`. Owner reason: zero real-world standalone-lead usage. The `(2994)` `mailboxWaitCommandVar` interpolation in the T0 redirect is unaffected.
  - *Rejected:* (a) folding a short arm-the-wait rule into the manual for sessions without hosted mail push; (b) keeping the procedure only in the T0 redirect body.
- **(3004)=a (Owner, 2026-12-09):** `(3001)`'s terms extend to Phase 1 steps 1 and 3: the worker drafts the new or reworded lead-facing prose there too (the `### Discussion` checkpoint line, the peer-lead lines, the rewritten `lead-workflow-manual.md:17-19` session invariant, the tightened `whiteboardManualMandate`, and the T0 redirect bodies). The behavior-change `blocked` stop applies across steps 1-3 (the arm-the-wait removal is pre-authorized by `(3003)`), and every new or reworded line is quoted verbatim alongside the per-file reduction summary in `### Result` for the lead's whiteboard post.
  - *Rejected:* (b) the lead drafting the exact text with the owner before promotion; (c) the worker stopping `blocked` at each new-prose site for mid-run text.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Shipped-surface boundary:** All playbook/manual edits under `agents-plugin-wsflow/` and Go strings under `agents-plugin-tool/internal/mcp/` must stay strictly downstream-first (zero devenv-specific paths, branches, or conventions).
- **Contract-pinned anchors to preserve (unless intentionally retired with test updates):**
  - `lead-workflow-manual.md`: preserve `## <Title> ({{.SkillNamespace}}:lead-<name>)` headings hashed by `LeadSectionHashes` (`internal/wsrsrc/lead_sections.go:35-54`).
  - `lead-ship.md`: preserve literal phrases asserted by `test_skill_dispatch_contracts.py:171-183` (`Resolves: <follow-up ids> | none. Lead steps: <step names> | none.`, ``there, run `prose-writer` in the release checkout (`authority: "workdir-write"`)``, `and return the result to resume the handler.`) and ensure no `[design-review:` appears (`:301-303`).
  - `lead-audit-doc`: preserve `skills/lead-audit-doc/SKILL.md` without `allow_implicit_invocation: false` and keep `lead-add-rule` absent (`test_skill_dispatch_contracts.py:91-96`).
  - `lead-coauthor-paged-document.md`, `tracker-assign.md`, `tracker-admin.md`, `tracker-hooks.md`, `review-config.md`, `ship-config.md`, `whiteboard.md`: out of scope (do not modify).
- **Regeneration & verification environment:**
  - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded `agents-plugin-tool/internal/wspackage/generated/wsflow/` per `ai-docs/manuals/wsflow-mirroring.md` (first run `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest` from `agents-plugin-tool/` on w5090, then `python3 agents-plugin-tool/scripts/generate-package-assets.py` + `--check` from the repository root; ai-docs/manuals/wsflow-mirroring.md#L70-L98) whenever `rsrc/` or `skills/` changes.
  - Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` (never run routine `go test` locally under Windows V3).

## Prior Art

- `agents-plugin-tool/internal/mcp/playbook_tools.go:203-213` — `lead-discuss` early T0 redirect inside `readPlaybook` (plus `TestRetiredLeadDiscussRead` at `playbook_golden_test.go:421-448` and `TestEmbeddedResourcesAcceptOlderSkillShims` at `embedded_resources_test.go:14-35`).
- Commit `a56f3c5d94` (Stage 1 + Stage 2 manual embedding & compression style, e.g. `whiteboard.md` 294L -> 74L) and `7fd0c3b61f` (sweep #93 contract assertion fixes).

## Prior Decisions

- a56f3c5d94 (2026-12-09, commit): "Owner-approved Stage 1+2 workflow-manual lead embed + (2650)=b micro-restorations + ws-view.md 51.2% cheatsheet compression" — bearing: supports
- c965791468 (2026-12-09, commit): "keep agenda working-memory guidance brief" — bearing: constrains
- ae3caab2d0 (2026-12-09, commit): "restored compact 2-sentence whiteboard.query flat-parameter specification in ## Query" — bearing: constrains
- 38a3e3c40 (2026-12-09, commit): "Editorial standard (owner directive (2646)=a): replaced all telegraphic slash-soup" — bearing: constrains
- 6f34fd972e (2026-12-02, commit): "readPlaybook handles lead-discuss before resource lookup" — bearing: supports
- 261117-refactor-playbook-compression (2026-11-17, Decisions): "The lead drafts the text with the owner (epic (09)); no worker drafts or cuts." — bearing: contradiction-candidate

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/mcp/playbook_tools.go, generated package assets |
| scope.surface | cross-module | Shipped skill discovery and playbook text, MCP rendering, and hosted lead instructions |
| scope.new_public_symbol | no | No new tool or exported symbol is requested; existing readPlaybook branches are extended |
| scope.new_type_contract | no | No type or signature change requested |
| scope.test_surface | existing | agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py; agents-plugin-tool/internal/mcp/playbook_golden_test.go, package_compat_test.go, embedded_resources_test.go; internal/wsagent/hosted_prompt_test.go |
| complexity.reuse_points | confirmed | readPlaybook early redirect at agents-plugin-tool/internal/mcp/playbook_tools.go#L203-L213; mailboxWaitCommandVar at agents-plugin-tool/internal/mcp/playbook_vars.go#L164-L208 |
| complexity.side_effect_risk | moderate | Retirement changes command discovery and recovery guidance delivered to installed callers |
| risk.correctness | high | Compression spans tracker grammar, release gates, bootstrap migration, and session recovery obligations |
| risk.fit | moderate | Must preserve downstream conventions and meaning across multiple lead flows |
| risk.test | high | Literal assertions and goldens require updates without losing behavioral coverage or legacy CLI interpolation |
| risk.security_or_contract | high | Legacy launcher compatibility, peer authority guidance, bootstrap privacy consent, and publish approval must survive |

## Phases

### Phase 1: T0 Retirement of `lead-use-mailbox` & `lead-check-blockers`, Conditional/On-Demand Compression, and Manual Contradiction Fixes

Steps 1-3 run under `(3001)` and `(3004)`: the worker drafts all prose; stop as `blocked` and raise to the owner before removing or rewording any sentence whose change would alter behavior (the arm-the-wait removal is pre-authorized by `(3003)`). Record in `### Result` a concise per-file reduction summary (before/after lines and bytes, what was cut or folded and where it now lives) for every file compressed, folded, or rewritten in steps 1-3, quoting every new or reworded line verbatim; the lead posts it to the whiteboard topic as the owner's pre-merge review.

1. **Retire `lead-use-mailbox` and `lead-check-blockers` (T0 redirect + concise manual fold):**
   - Fold into `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`:
     - Under `### Discussion` (`:52-59`): 1-line mid-discussion checkpoint separating user-blocking design questions from autonomous cleanup/ticket-capture gaps using active conversation + loaded context.
     - Under `### Lookups and artifacts` (`:107-115`) or adjacent to `### User alerts and alarms` (`:122-125`): 2–3 lines covering peer-lead `[{{.McpNamespace}} note: from a peer lead session ...]` equal workflow authority (delegate outcome requests as a peer, not a worker) and peer session discovery via `mailbox.workspace_peers` / `conv.sessions` (`id:<reply-id>`) or `mailbox.lookup_peers`.
   - Do not fold the `arm-the-wait` guidance anywhere (`(3003)`).
   - Add early T0 redirects in `agents-plugin-tool/internal/mcp/playbook_tools.go` (`readPlaybook`, following `lead-discuss` at `:203-213`) for `"lead-use-mailbox"` and `"lead-check-blockers"`, and update impacted Go/Python tests, `rsrc/manifest.json`, and `wspackage` generated assets per settled `(2994)`.
   - Retirement fallout to update or retire alongside the named tests (each pins the deleted stems or files):
     - `agents-plugin-tool/internal/mcp/mailbox_tools_test.go:1153-1357`: its `render_path_resolves_variable` case goes through `playbook.render`, which the `readPlaybook` intercept does not cover, so it returns not-found once the rsrc files are gone; retarget or retire it. `TestLeadUseMailboxNamesRuntimeProductInPeerLeadNote` (`:1546`) needs the `[ws `/`[wsflow ` note prefix to survive in the redirect body or the manual fold.
     - `agents-plugin-tool/internal/wsrsrc/lead_use_mailbox_arm_wait_test.go`; `playbook_golden_test.go:229-245` (lead-check-blockers); `embedded_resources_test.go:28`.
     - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py:25,28,265-286` (if both stems join `RETIRED_SKILL_NAMES`, the manual fold must not name them, `:288-298`) and `test_wsflow_skill_bundle.py:19,29`.
     - Claude-mod Node tests `agents-plugin-wsflow/hooks/claude-mod/preload.test.ts:110` and `manual-engine.test.ts:428-1098`, plus the `preload.ts` comment that cites `lead-use-mailbox`.
     - Remove what the early redirect makes unreachable: `mailboxWaitPlaybookName` (`playbook_overrides.go:113`) and the stem check at `playbook_tools.go:224`.
2. **Compress `tracker.md` and 5 on-demand lead playbooks (meaning-preserving, Stage-2 style):**
   - `agents-plugin-wsflow/rsrc/tracker/tracker.md` (`168L / 8,330B` -> target `~85–95L / ~4.3KB`): drop `toolsot/08_board_tracker.d.ts` duplicates (`wiki.query`/`wiki.update` base loop, store list, `format: "json"`), tighten `## Query` and `Items`/`Edits` prose while preserving `origin="agent-auto"`, the full `tracker.query` `scope`/`q` grammar, and all `tk:*` XML command schemas/merge-base rules verbatim.
   - `agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md` (`118L / 8,453B` -> target `~60–65L / ~4.0KB`): unify repeated 4-step write handlers (`scalar knob`, `prompt override`, `model tier`) into one flow + compact table, keep model-tier writes on `agents.tier` and point to `agent.tier_routing` only for the cross-harness backend/model case that `SetAgentsTierForHarness` refuses with that pointer (`wsconfig/config_test.go:324,401`), and preserve `adapter_setting`, `(pointId, harness)` replacement/append semantics, `proactive-propose`, and both confirmation templates.
   - `agents-plugin-wsflow/rsrc/lead-bootstrap/lead-bootstrap.md` (`194L / 10,148B` -> target `~105–120L / ~5.5KB`): deduplicate the `## On: index health check` / `## On: user approves index cleanup` `_index.md` prose (`lead-bootstrap.md:110-147`) against the sibling `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` `## Index Health` (`:119-168`) and condense `On: refuse` while preserving all 5 modes (`fresh`/`upgrade`/`refuse`/`adopt`/`claude-migrate`), `project_mode: plain`, `tickets.index_init(check: true)` privacy consent, and merge/migration rubrics.
   - `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md` (`97L / 4,428B` -> target `~55–60L / ~2.6KB`): trim duplicated `### Spawning helpers` / `whiteboard.md` overlaps while preserving `visual` vs `interactive-mock` (`mock-api.js`), `Base: existing` vs `greenfield`, `mockup-writer` task block, `wb:panel src` + `wb:change` refusal, no HTML body passing, immediate explicit-path commits, and required `ws:hosted-only` anchors per `(2995)`.
   - `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` (`128L / 6,436B` -> target `~80–85L / ~4.0KB`): tighten `Release gate` steps 4–5 and spawn boilerplate while preserving `.local.md` precedence, `## Release Branch` cut-point semantics, `git.followups` `resolves`, `review.marker` `found` check, prior `concern` eligibility, `eligible cut SHA` pinning/override separation, gate never calling `review.stamp`, pre-publish SHA re-check, and all `test_skill_dispatch_contracts.py` literal assertions.
   - `agents-plugin-wsflow/rsrc/lead-audit-doc/lead-audit-doc.md` (`34L / 1,312B` -> target `~20L / ~800B`): collapse spawn boilerplate while preserving the 3-item compression lens, document-structure preservation, `fresh-read-doc-auditor` `TargetFiles` context variable, meaning-preserving vs escalation boundary, and required `ws:hosted-only` anchors per `(2995)`.
3. **Fix remaining manual contradictions:**
   - Reconcile `lead-workflow-manual.md:17-19` (`{{.SkillNamespace}}:lead-revive`) with hosted `PlaybookCommands` sessions (`agents-plugin-tool/internal/wsagent/runner_instructions.go:113-116`, `hosted_prompt_test.go:223`) without breaking standalone `lead-revive` recovery (`workflow_manual.go:539,618`):
     - Gate the invariant on the same signal `runner_instructions.go:113` uses (the `commands` / playbook-commands flag), not on `ws:native-only` / `ws:hosted-only`: those key off `daemonAgents` (`playbook_render.go:64,149-157`), which is also true for `ClientDaemonAgents` sessions that may still carry the `lead-revive` skill.
     - Remove the "or where the manual says to invoke `/lead-revive`" clause (`runner_instructions.go:116`, `hosted_prompt_test.go:223`) in the same change.
     - Keep `playbook_golden_test.go:279` and the standalone `testdata/harness-wording/*-workflow-manual.golden` asserting the standalone instruction.
   - Tighten `whiteboardManualMandate` (`agents-plugin-tool/internal/mcp/whiteboard_text.go:30-43`) so it cleanly complements `whiteboard.md` (`## Each turn`) and `TicketQueueWhiteboard` without redundant restatement, while preserving every `wb:reply` / `wb:panel` / `state`-panel distinction present in `develop` HEAD at execution time (today: the `state` panel vs other panels, and `wb:reply` as an answer with no durable artifact per `whiteboard.md:52`; plus the brief-`wb:reply` vs long-form-`wb:panel` wording from the parallel `impl/develop/wb-reply-brevity-manual` branch, owner `(3000)=a`, once it has merged) and the mandate/`## Each turn` agreement sentence pinned by `whiteboard_tools_test.go:885-890`. Stage 3 adds no limit or distinction of its own; when that branch has landed on `develop`, start from its `whiteboard_text.go` / `whiteboard.md` text rather than the coordinates above. If it has not landed when this phase runs, note in `### Result` that the brevity branch must re-apply its wording onto the tightened mandate when it merges second.
4. **Regenerate assets & verify:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded `wspackage` assets per `ai-docs/manuals/wsflow-mirroring.md` (first run `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest` from `agents-plugin-tool/` on w5090, then `python3 agents-plugin-tool/scripts/generate-package-assets.py` + `--check` from the repository root; ai-docs/manuals/wsflow-mirroring.md#L70-L98).
   - Run `python3 -m unittest discover agents-plugin-wsflow/tests` and targeted Go suites on `w5090`: `go test -count=1 ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsagent/...` (including golden, harness-wording, embedded-resources, mailbox, whiteboard, and hosted-prompt tests), plus the Claude-mod Node tests touched in step 1 (`preload.test.ts`, `manual-engine.test.ts`) on `w5090` under Node 24.

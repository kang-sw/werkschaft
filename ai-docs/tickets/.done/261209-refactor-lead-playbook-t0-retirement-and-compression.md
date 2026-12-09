---
title: "리드 플레이북 Stage 3 (T0): lead-use-mailbox·lead-check-blockers T0 은퇴, tracker·온디맨드 5종 압축 및 매뉴얼 모순 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cc34ff23bfb822e7
sage-review-completeness-reviewed: cc34ff23bfb822e7
completed: 2026-12-09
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

### Result (afd6ec091) - 2026-12-09

Landed on `impl/develop/yodel-drier-cycle`, 693e80526..afd6ec091:
- `22cb5ee55`: tracker and lead-audit-doc.
- `85932161b`: lead-tune and lead-mockup.
- `2890fbc3e`: lead-bootstrap and lead-ship.
- `afd6ec091`: the retirement, T0 redirects, session invariant, runner sentence, mandate, CHANGELOG, tests and manifest (32 files).

No behavior-changing cut was made, so the `(3001)`/`(3004)` stop never triggered. The arm-the-wait removal was pre-authorized by `(3003)`.

**Per-file reduction summary**

| File | Before | After | Ticket target |
|---|---|---|---|
| `rsrc/tracker/tracker.md` | 168L / 8,330B | 158L / 7,596B | ~85–95L / ~4.3KB (missed) |
| `rsrc/lead-tune/lead-tune.md` | 118L / 8,453B | 107L / 7,958B | ~60–65L / ~4.0KB (missed) |
| `rsrc/lead-bootstrap/lead-bootstrap.md` | 194L / 10,148B | 147L / 8,795B | ~105–120L / ~5.5KB (missed) |
| `rsrc/lead-mockup/lead-mockup.md` | 97L / 4,428B | 86L / 4,086B | ~55–60L / ~2.6KB (missed) |
| `rsrc/lead-ship/lead-ship.md` | 128L / 6,436B | 123L / 6,155B | ~80–85L / ~4.0KB (missed) |
| `rsrc/lead-audit-doc/lead-audit-doc.md` | 34L / 1,312B | 29L / 1,239B | ~20L / ~800B (missed) |
| `rsrc/lead-workflow-manual/lead-workflow-manual.md` | 142L / 11,235B | 146L / 12,204B | fold destination (grows) |
| `whiteboardManualMandate` (rendered const, `whiteboard_text.go`) | 17L / 1,006B | 18L / 956B | — |
| `rsrc/lead-use-mailbox/` (`lead-use-mailbox.md` 108L/5,626B, `arm-the-wait.md` 21L/1,303B, `arm-the-wait.claude.md` 18L/1,019B) + `skills/lead-use-mailbox/SKILL.md` | 147L/7,948B + 14L/894B | deleted | retire |
| `rsrc/lead-check-blockers/lead-check-blockers.md` + `skills/lead-check-blockers/SKILL.md` | 8L/518B + 12L/441B | deleted | retire |

Why every size target was missed: the step-2 preserve lists and test-pinned literals make up most of each remaining file. Those are the `tracker.query` `scope`/`q` grammar, the `tk:*` command tables and merge-base rules, the `lead-ship` `test_skill_dispatch_contracts.py` literals, and the `lead-tune` table semantics. Every leaf cut down to the point where the next sentence carried unique behavior; cutting further would have hit the `(3001)` stop.

**What was cut or folded, and where it now lives**
- **tracker.md**
  - Dropped lines that duplicate `toolsot/08_board_tracker.d.ts`:
    - the access line naming only a top-level lead and the support conversation;
    - the support store's own-store write limit;
    - the `tracker.query(...)` "changes nothing" signature line;
    - the `tracker.update` per-position event-ID line;
    - the `wiki.query`/`wiki.update` read-before-save base loop;
    - `format: "json"`;
    - the "store checks each command against role and state" preamble.
  - The `No store →` result moved into `## Query`.
  - The `kind`/`project`/`text` bullets merged into one.
  - Kept verbatim: `origin="agent-auto"`, the full `scope`/`q` grammar, every `tk:*` schema, and the merge-base rules.
- **lead-audit-doc.md**
  - The two opening paragraphs were merged ("keeps its own structure and style" folded into the first sentence).
  - "For hosted delegation when" became "When".
  - Kept: the three-item compression lens, `fresh-read-doc-auditor` with `TargetFiles`, the escalation boundary, and the `ws:hosted-only` anchors.
- **lead-tune.md**
  - The three write handlers (`tune scalar knob`, `tune prompt override`, `tune model tier`) became one 5-step flow plus a `Kind` table.
  - The `Storage` invariant group folded away:
    - the all-harness default for prompt overrides moved to the table's Selectors column;
    - global-only authority moved to the `Scope` invariant.
  - The prompt-point validity invariant moved to the table's prompt-override row.
  - The `config.list` load explanation in `On: invoke` step 1 was dropped; the `Surface` invariant states it.
  - Kept: `adapter_setting`, `(pointId, harness)` replacement/append, `proactive-propose`, and both templates.
  - Added the `agent.tier_routing` pointer the ticket asks for.
- **lead-bootstrap.md**
  - Invariants: "read both before any action" moved to `On: invoke` step 1. The two index-health invariants moved into the index-health section's intro. The refuse-mode invariant was dropped because it duplicates `On: refuse` step 3.
  - Steps condensed:
    - `On: invoke` 7→5 steps;
    - `fresh` 10→9;
    - `upgrade` 9→7;
    - `On: refuse` 7→3;
    - index health check 7→3;
    - cleanup 7→4.
  - The Finding/Route table merged into `judge: index-scope-drift`'s new `Route` column; the three non-candidate routes stay as prose in step 3.
  - `## Templates` (the `@AGENTS.md` shim, already stated three times) and `## Doctrine` were removed; the tie-breaker moved onto the idempotency invariant.
  - All 5 modes, `project_mode: plain`, the `tickets.index_init(check: true)` consent and the rubrics are unchanged.
  - The sibling `skills/lead-bootstrap/WORKFLOW.md` was left unchanged.
- **lead-mockup.md**
  - Dropped:
    - the "Classify the request before delegating:" lead-in;
    - the native "`Read <rendered-path> as your system prompt.`" line (the workflow manual's `### Spawning helpers` owns it);
    - the "never bundled into a panel or shared ask" sentence (`whiteboard.md` owns item granularity);
    - the duplicated folder path in `## Output` (step 5 states it).
  - Steps 3–5 sub-bullets were flattened into prose.
  - Kept: `visual`/`interactive-mock`, `Base:`, the `mockup-writer` task block, the `wb:panel src`/`wb:change` refusal, no HTML body passing, immediate explicit-path commits, and the `ws:hosted-only` anchors.
- **lead-ship.md**
  - Release gate steps 4–5 were tightened.
  - The spawn boilerplate's native-prompt sentence was replaced by a pointer to the workflow manual's `### Spawning helpers`.
  - The `Task block:` label folded into step 1.
  - The Approval line's "which also covers the tag push" clause was dropped.
  - Every listed invariant and `test_skill_dispatch_contracts.py` literal still holds.
- **lead-workflow-manual.md**
  - Gained the `**Blocker check:**` bullet under `### Discussion` and a new `### Peer leads` section (text C/D below).
  - The session invariant reflowed to one line (A). The hosted variant (B) is applied in code.
  - The arm-the-wait guidance was not folded anywhere.

**New or reworded lines, verbatim**

tracker.md:
```text
repository. Workers report progress to their lead instead of calling the
tracker tools. A support conversation
writes only what the user asks in its chat; it never sends `<tk:sync/>` or a
store command (`tk:register`, `tk:unregister`, `tk:relabel`, `tk:hide`,
`tk:unhide`).
- `[text](wiki:<name>/<path>)` in an item, comment, or page names page
  `<path>` (no `.md`) of wiki `<name>` in the same store: call
  `{{.McpNamespace}}/wiki.query` or `{{.McpNamespace}}/wiki.update` with that
  store, `wiki: "<name>"`, and `path: "<path>"`.
- No `store` → the registered stores with the user's open work, and the
  saved profiles.
- `kind` and `project` narrow the rows; `text` matches part of the title,
  body, project, or ID.
- A refusal writes nothing and names the reason: fix the batch and resend,
  or tell the user when their role does not allow it.
```

lead-audit-doc.md:
```text
Draft or revise the requested project document under its existing instructions,
keeping its meaning, structure, and style. Remove repeated exclusions that a
positive owner or default can state once, qualifications that change no reader
action, scope, or stop, and rationale written to defend the author rather than
guide the reader.
After writing, unless the user already requested an independent audit, ask
whether to spawn one. Give the auditor only the target paths or excerpts.
When current discovery advertises the tool, call
session_key: <your key>, authority: "read-only", prompt: <paths or excerpts>)`;
on a capability miss use the workflow manual's bundled launch fallback.
`context: {TargetFiles: <paths or excerpts>}` and spawn with the returned bindings.
Apply meaning-preserving findings; return any that would change policy or intent
to the user. Report the changed path and whether the independent audit ran.
```

lead-tune.md:
```text
- Tuning tools are lead-only and require the lead `session_key`; a delegate or leaf key cannot tune. For global-only workflow preferences, use the writer's lead `session_key` only as authority.
- Treat `config.list` as the source of knob ids, the `config.tune` write contract, field options, current values and scopes, what each knob's values do and cost (its description), `repo_scope`, `repo_key`, and the repo-scope file's path and shape.
1. Call `{{.McpNamespace}}/config.list(session_key: <lead key>)`.
The prompt override and model tier routes run this flow too; the table gives each kind's knob, value, selectors, and report.
1. Map the request to the kind's knob and value.
2. Choose its selectors, using `n/a` for any the catalog does not expose. For a scalar knob or prompt override, a repo-scope choice goes to `On: commit repo-scope setting` with that value.
3. Confirm the Tuning Proposal with the selected fields.
4. Call `config.tune` with the knob's id as `key`, `session_key`, each selector the catalog exposes as chosen, and the value.
5. Report per the table.
| Kind | Knob and value | Selectors | Report |
|---|---|---|---|
| scalar | The knob, and the value the user chose from its catalog `value` field. | The scope the user named, otherwise one suggested by `On: explain knobs` and confirmed; the harness the user named when the catalog exposes a harness selector (omitted, the write applies to this session's harness only). | The stored value and scope. |
| prompt override | A `prompt.<pointId>` knob listed in `config.list`; no other point id is valid, so if none matches, show prompt knobs and ask. The value is override text drafted or restated for user approval, proposing concise text when the user's desired wording is clear. State the model: a stored override replaces that point's seed block for the matching `(pointId, harness)`; a point shipped with an empty seed contributes new text at that point rather than replacing shipped guidance. | Every exposed selector field, including `harness` or `scope` when present; for harness, the option that applies across all harnesses unless the user names one. | The stored knob, harness, and scope; it applies at the next playbook render, not retroactively. |
| model tier | `agents.tier`, with a `value` object of the required `tier` plus optional `backend`, `model`, and `effort`. An empty or `none` effort clears only effort and does not reset the alias. | Optional `harness` and scope from the catalog metadata. | Any warnings the write or reset returns; the tier and, when returned by the writer/catalog, its resolved backend/model. |
- Model-tier reset: when the user wants a selected project or global scope to inherit its mapping again, offer reset; it removes only that scope's selected `(tier, harness)` alias. After confirmation, call `{{.McpNamespace}}/config.tune` with `reset: true` and `value` containing only `tier`, retaining the selected `harness` and `scope`.
- The writer refuses a `backend` that names another harness in a harness's own slot and points to `agent.tier_routing`; tune that cross-harness case there.
State that the request is not a supported tuning knob today.
```

lead-mockup.md (the reworded step 1–5 text and `## Output`, with unchanged continuation lines omitted):
```text
  exploration; interactive code stays minimal (option tabs or simple view
1. **Clarify scope and mode.** State the mode, target folder
   board is not active), and confirm open policy choices before spawning. If
2. **Spawn `mockup-writer`**, choosing a size override only when complexity
   warrants stepping up or down from `medium`.
   session_key: <your key>, authority: "workdir-write", prompt: <task block>)`,
   appending `:<size>` for an override. On a capability miss use the workflow
   session_key: <your key>)` and use its path and tier through {{.SpawnIdiom}}.
3. **Mount and review.** When `mockup-writer` returns its entry path and design
   decisions, mount the mockup in the topic with
   `<wb:panel name="..." recap="..." src="ai-docs/assets/mockups/YYMMDD/<topic>/index.html"/>`
   and post its open design decisions as items.
4. **Iterate.** On user feedback, send follow-up instructions to the same
   `mockup-writer` worker, or spawn a fresh one citing the existing folder and
   feedback if its handle is lost.
   After every edit, re-post `<wb:panel src="..."/>`: `wb:panel src` snapshots
   the folder at post time and `wb:change` is refused on mockup panels.
5. **Track and hand off.** Text mockups under
   `ai-docs/assets/mockups/YYMMDD/<topic>/` are tracked: commit them
   immediately after each `mockup-writer` return and each revision,
   exploratory drafts included, never deferred until settled. Commit
   explicitly by path, never `git add -A`, when the root checkout is kept
   clean or on a shared branch. Keep raster captures gitignored unless the
   project directs otherwise. When the user moves from mockup approval to
   implementation or ticket capture, hand off to
   `{{.SkillNamespace}}:lead-ticket` or `{{.SkillNamespace}}:lead-delegate`.
Mounted whiteboard mockup panel(s), decision items, and tracked mockup files.
```

lead-bootstrap.md:
```text
- Template sources are `AGENTS.template.md` and `WORKFLOW.md` in this skill directory.
- Canonical downstream workflow context is `AGENTS.md`; `CLAUDE.md` is a compatibility shim whose body is `@AGENTS.md`.
- Every migration item is idempotent; re-running on an already-migrated project produces no changes. When ambiguous, preserve idempotency and downstream content.
1. Read both template sources before any action, then downstream `AGENTS.md` and `CLAUDE.md` if they exist.
2. Detect mode:
   - **refuse** - `AGENTS.md` has a `Template Version` marker whose value is above that head, or one that does not parse as `vNNNN` at all.
3. Execute the matching handler.
4. Run the index health check when `ai-docs/_index.md` exists.
5. Unless the mode was refuse, run the ticket ownership index check.
1. Copy template to `AGENTS.md`, stripping template-internal migration blocks and leaving placeholder markers in project-specific sections.
2. Create `ai-docs/` structure per the template setup block.
3. Copy `WORKFLOW.md` to `ai-docs/WORKFLOW.md`.
4. Add `ai-docs/**/*.local.md` and `ai-docs/.deps/` to `.gitignore` if absent.
5. Create `ai-docs/.old/` as a tracked project archive when project archive material exists.
6. Set `<!-- Template Version: vNNNN -->` to the latest version from the template.
7. Write `CLAUDE.md` with body `@AGENTS.md`.
8. Commit scaffolding.
9. Suggest declaring `### Implementation Conventions` when the project has path-scoped rules, and creating the first ticket through `{{.SkillNamespace}}:lead-ticket`.
1. Parse current version from `AGENTS.md`; walk migration checklist items where version > current, in order, applying each only when its condition is met.
2. Update `AGENTS.md` template-managed sections from `AGENTS.template.md`.
3. Ensure `ai-docs/WORKFLOW.md` exists from `WORKFLOW.md`; if a project-local guide already exists, preserve project additions and only merge missing bootstrap semantics.
4. Preserve or merge project-specific sections.
5. Ensure `CLAUDE.md` body is `@AGENTS.md`.
6. Update the template version tag.
7. Commit.
1. Stop before making any change: do not update `AGENTS.md`, `WORKFLOW.md`, `CLAUDE.md`, or the version tag, and do not commit.
2. Report the mismatch to the user: the on-disk `AGENTS.md` tag versus this package's own `AGENTS.template.md` head, and whether the tag was above-head or unparseable.
3. Ask the user how to proceed, restating that this refusal is an agent-followed instruction backed by the code-level staleness warning, not a mechanical hard-block on reconcile/restamp.
`ai-docs/_index.md` is a legacy all-in-one memory file that current projects
no longer keep; this advisory check runs only while one exists. The first pass
reads `_index.md` only and moves no semantic content into manuals, tickets, or
refs.
1. Apply **judge: index-scope-drift** to `ai-docs/_index.md`.
2. When candidates exist, emit a concise health note and ask whether to clean up `_index.md` now, defer cleanup, or route semantic follow-up.
3. Route user-approved second passes by the judge's Route column. Other findings: procedure or how-to content (has a one-line applicability description) → `ai-docs/manuals/` with a `summary:` frontmatter line equal to that description; focus or ticket ordering → the lead-ticket procedure; ambiguous project direction → the workflow manual's `### Discussion` posture.
Cleanup writes only `ai-docs/_index.md`; semantic migration routes through owning workflow skills, so do not author or semantically update manuals, tickets, or refs.
2. Keep the memory-policy comment, summary, stack, workspace, build/test commands, read-before-edit pointers, active inventory, compact notes, unique project direction, active priorities, and unresolved operational caveats.
3. Compact deep sections into links only when a clear owning document already exists.
4. Report each compacted section with its replacement path or retained-note reason.
| Candidate | Signal | Route |
|-----------|--------|-------|
| Source-derived detail | Deep source tree, file-by-file roles, type listings, or implementation inventory | Compact to source pointers; discuss unclear meaning using the workflow manual's `### Discussion` posture |
| Behavior inventory | Long "what works" lists, player-visible behavior descriptions, or feature semantics | Compact to the tests and source that already state the behavior |
| Modification knowledge | Data flows, lifecycle narratives, extension recipes, common mistakes, audit/logging rules | Prescriptive convention to `ai-docs/manuals/`; site-specific trap to a code comment at the site |
| Static reference material | Dependency API notes, archived design excerpts, or long external-reference summaries | Compact to `ai-docs/ref/` or API-doc pointers |
| Project reading map | Stable task/topic -> docs routing maps mixed into `_index.md`; feature or status claims remain behavior inventory | `AGENTS.md`'s `## Project Orientation` section; discuss material mixed with status claims using the workflow manual's `### Discussion` posture |
| Work history | Done/dropped tickets, completed milestones, or stale session chronology | Compact to Git history, ticket archives, or roadmap pointers |
| Duplicated doc map | Long manual, module, or ticket indexes beyond start-here pointers | Compact to start-here pointers |
```

lead-ship.md:
```text
4. Before relying on an existing `concern` in the proposed release, including
   one preceding a later clearing stamp, check its recorded dispositions and
   known findings and ask once about any unclear release disposition; commits
   with unresolved findings stay ineligible even past the ledger frontier.
   With a usable frontier, review any remaining range from the frontier head to
   the candidate SHA in release-gate mode. An empty range makes the frontier the
   eligible cut; if review finds no later cut, the frontier stays an earlier
   option.
5. Pin the eligible cut SHA from the terminal review result; a full cut clears
   the candidate. A cut-point release's cut must advance the release target; an
   earlier eligible cut requires the configured cut-point flow. At a blocked
   stop, present the eligible earlier cut if any, a revised repair scope for
   explicit approval, or a hold. An explicit gate override, including a step-3
   bootstrap, stays separate from the verdict and pins the review-track tip at
   override time.
1. Spawn a ship handler with the task block below.
   When current discovery advertises the tool, call
   <your key>)` and launch per the workflow manual's `### Spawning helpers`.
   It runs the config's steps in order and returns version, tag, and each
   command's full output. `blocked` on a step that needs a
The release-gate decision; the publish confirmation; any other push of a tag
or branch.
```

Step 1/3 shipped text (A–I):
- A, the standalone `lead-workflow-manual.md` invariant (it replaces the multi-line `lead-revive` invariant):
  ```text
  > **Session invariant:** keep `session_key` verbatim across compaction. After compaction or continuation, before any other workflow action, invoke `{{.SkillNamespace}}:lead-revive` once with that key.
  ```
- B, the hosted variant, substituted in `playbook_render.go` when `descriptor.playbookCommands` is set:
  ```text
  > **Session invariant:** keep `session_key` verbatim across compaction. After compaction or continuation, resume from the `## Session State` the host delivers; no recovery command is needed.
  ```
- C, the `### Discussion` bullet:
  ```text
  - **Blocker check:** when the user asks whether the discussion is blocked, separate user-blocking design questions from autonomous work (code hygiene, implementation-detail cleanup) and ticket-capture gaps using only the conversation and already-loaded context; report the blocking questions, the autonomous work, any capture gaps, and the best next workflow step without editing files or starting new investigation.
  ```
- D, the new manual section:
  ```text
  ### Peer leads

  - Mail opening with `[{{.McpNamespace}} note: from a peer lead session ...]` comes from a lead with your workflow authority that answers to its own user: ask it for outcomes as a fellow lead (it chooses the route, may push back, and owns the work it runs) and answer its requests the same way, never as its worker.
  - Find peer sessions via `{{.McpNamespace}}/mailbox.workspace_peers` or `{{.McpNamespace}}/conv.sessions` (`id:<reply-id>` addresses), or `{{.McpNamespace}}/mailbox.lookup_peers` for named inboxes (`{{.McpNamespace}}/doc`).
  ```
- E, the `lead-check-blockers` T0 redirect (`playbook_tools.go`). The `%s` placeholders are the skill reference and the runtime namespace:
  ```text
  # Check Blockers (Retired)

  `%s` has been retired into the workflow manual's
  `### Discussion` section. Apply its **Blocker check** bullet from the manual
  already in your lead instructions (or load it via `%s/workflow_manual` if
  absent); no separate playbook read is needed.
  ```
- F, the `lead-use-mailbox` T0 redirect. The `%s` placeholders are the skill reference, the namespace, the namespace again, and the resolved mailbox wait command:
  ```text
  # Use Mailbox (Retired)

  `%s` has been retired into the workflow manual's
  `### Peer leads` section. Apply it from the manual already in your lead
  instructions (or load it via `%s/workflow_manual` if absent); mailbox tool
  parameters come from `%s/doc`. The blocking `mailbox wait` CLI command for
  this session is `%s`.
  ```
- G, the `runner_instructions.go` sentence; the "or where the manual says to invoke `/lead-revive`" clause was removed:
  ```text
  Call the ws `workflow_state` tool with this key only for mid-session refreshes or if a restore bundle reports a render error.
  ```
- H, `whiteboardManualMandate`:
  ```text
  ### Whiteboard

  The whiteboard is your primary channel for what you ask the user. Every
  discussion and Open Decision Queue item you ask goes on it through
  `{{ns}}/whiteboard.update`. Use `wb:reply` for short direct answers (~1 paragraph),
  a topic's `state` panel for durable current state, and other `wb:panel` entries
  for longer explanations or substantial discussion. While the user is watching the board (the
  playbook's Each turn rule says when), progress and explanations go on it
  too and the chat does not repeat what the board holds; otherwise the chat
  carries them as usual.

  - Asks a skill or the project reserves for the user (the next-step handoff
    of `{{ns}}:lead-review`, the publish confirmation of `{{ns}}:lead-ship`,
    Approval Protocol asks) remain asks, shown on the whiteboard.
  - Fixed-format output lines a playbook mandates (for example `Ticket: <path>`)
    stay in the terminal.

  The rest of this section is the `whiteboard` playbook.
  ```
- I, the `CHANGELOG.md` entries (Removed, then Fixed):
  ```text
  - **The `lead-use-mailbox` and `lead-check-blockers` skills.** The blocker check is now a bullet in the workflow manual's `### Discussion` section and peer-lead mail guidance its `### Peer leads` section; the standalone wake-on-mail procedure is dropped. Older installed shims that still read either playbook get a short retirement redirect (Compatibility: T0).
  - **Hosted lead recovery guidance.** Leads without ws skills are no longer told
    to invoke `/lead-revive` after compaction; their workflow manual points at the
    session state delivered by the host.
  ```
- The `preload.ts` comment now names no retired stem ("Every occurrence of the key in a rendered body is replaced with `KEY_PLACEHOLDER` before it is").

The brevity branch (`impl/develop/wb-reply-brevity-manual`) had already landed on `develop` at execution: `whiteboard_text.go` already carried `(~1 paragraph)`. The mandate was tightened from that text, so no re-apply note is needed.

**Verification**

w5090 Go and Python ran in one `exec.locked` batch, with assets regenerated inside it:
- `generate-package-assets.py`, then `--check`: OK. The manifest was regenerated via `WSRSRC_REGEN=1 ... TestGenerateRealManifest`.
- `go test -count=1 -v ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsagent/...`:
  - `wsrsrc`, `wspackage`, `wsagent` and `mcp/toolgen`: ok.
  - `mcp`: fails only these 6 tests, each of which fails identically on base 693e80526 (a base copy built by reverse-applying the branch patch on w5090):
    - `TestDocReturnShapePreservesExistingSurfaces`
    - `TestExecAsyncTurnEndContract`
    - `TestLeadDelegateReadContract`
    - `TestSkillAuthoringRelocatedOutOfRsrc` (`ai-docs` is not synced)
    - `TestDevOnlyDiscovery`
    - `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence`
  - 19 SKIPs, all env-gated; none is a target test.
  - Target tests PASS with 0 FAIL / 0 SKIP:
    - `TestWorkflowManualSessionInvariant`
    - `TestWorkflowManualDaemonAgentsKeepStandaloneRecovery`
    - `TestWorkflowManualNamesRuntimeProductInPeerLeadNote`
    - `TestRetiredLeadUtilityReads`
    - `TestMailboxWaitCommandRenderVariable`
    - `TestHarnessWordingGolden`
    - `TestWhiteboardWorkflowTextFollowsKnob`
    - `TestLegacyLauncherRendersMailboxCLIFromRetainedPackage`
    - `TestHostedLeadPlaybookCommands`
- `WS_TEST_EMBEDDED_PACKAGES=1 go test -run TestEmbeddedResourcesAcceptOlderSkillShims`: PASS.
- `GOOS=windows GOARCH=amd64 go vet ./...`: exit 0.
- `gofmt -l`: clean on all 14 changed Go files.
- `python3 -m unittest discover agents-plugin-wsflow/tests` (202 tests):
  - 1 failure, `test_the_default_start_wait_matches_the_go_constant` (45 vs 90). It also fails on base, so it is pre-existing.
  - 1 `setUpClass` error from the shipped-surfaces suite, because the synced tree has no git metadata. Run locally, `test_shipped_surfaces_downstream_neutral` gives 7/7 OK.
- Claude-mod tests:
  - Local `claude plugin test agents-plugin-wsflow` on HEAD: 789 pass / 61 fail.
  - Base (`git archive 693e80526`): the identical 789 / 61, with the same failing set. The only difference is the two retargeted `manual-engine` tests, which also fail on base under their old names. These are pre-existing Windows path-fixture failures.
  - `preload.test.ts`: 9/9 pass.

Lite review: fresh `code-review-lite` and `code-review-performance:medium` reviewers over 693e80526..afd6ec091 found nothing (0 Critical / 0 Important / 0 Minor in each).
- The correctness reviewer confirmed that the removed tracker support-store prose is still enforced by `supportPinProblems`.
- The same reviewer confirmed that legacy mailbox interpolation keeps its keyed, keyless, ownership, namespace and CLI-name coverage.

**Decisions**
- **Hosted invariant gate.** The hosted variant (B) is selected on `descriptor.playbookCommands` in `playbook_render.go`, before the `{{.SkillNamespace}}:` rewrite. This is the same signal `runner_instructions.go` uses, not `daemonAgents`. `ClientDaemonAgents` sessions without commands keep standalone `lead-revive` recovery. `workflow_manual`, playbook read/render, the runner manual and inline spawn rendering share `renderPlaybookBodyGrouped`, so every delivery path gets the same variant.
- **T0 redirects and the wait-command variable.** The T0 redirects run in `readPlaybook` before resource lookup. `mailboxWaitPlaybookName` and the old stem check were removed. `mailboxWaitCommandVar` is kept for the F redirect. `MailboxWaitCommand` was removed from `wsrsrc.ImplicitVariableNames`: no retained resource uses it, and every reader iterates the list generically.
- **Test retargeting.** `render_path_resolves_variable` and `TestLeadUseMailboxNamesRuntimeProductInPeerLeadNote` were retargeted onto the redirect and manual (`TestWorkflowManualNamesRuntimeProductInPeerLeadNote`). `lead_use_mailbox_arm_wait_test.go` was deleted. The claude-mod `manual-engine.test.ts` and `preload.test.ts` cases were retargeted from `lead-use-mailbox` to `lead-tune`. The new `workflow_invariant_test.go` covers drift, all four delivery surfaces, and `ClientDaemonAgents` without commands. `embedded_resources_test.go` needed no change.
- **Generated assets.** `agents-plugin-tool/internal/wspackage/generated/` is gitignored (only `PLACEHOLDER` is tracked), so only `rsrc/manifest.json` is committed. The assets are regenerated and `--check`ed in the verification batch.
- **Claude-mod runner.** These tests import `claude-code/testing`, so they run with `claude plugin test` from the plugin root, not Node 24. w5090 has no `claude` binary, so they ran locally with the lead's agreement. All `go test` runs stayed on w5090.

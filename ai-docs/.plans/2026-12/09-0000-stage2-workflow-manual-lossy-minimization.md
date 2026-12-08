# Stage 2 Plan: Aggressive Frontier-Lead Minimization & Zero-Drift Conditioning of Workflow Manual (T0)

## Scope & Context
- **Worktree:** `/Users/kang-sw/.ws-worktrees/devenv/bountiful-dress-energy`
- **Branch:** `impl/develop/workflow-manual-lead-embed-stage1` (current HEAD: `b669bfce3447d8ec272f0ca26c14c8beb6a152cd`; base: `a4bdc88c3b1d405470b4597028b043df101fc638`)
- **Commit policy:** Create a **new commit** on top of `b669bfce3` (do NOT amend `b669bfce3`). Keep unrelated files untouched. Include `## AI Context` and commit this immutable plan file along with the changes.
- **Compatibility tier:** Strictly **T0** (internal Go renderer/anchor/test updates and resource markdown minimization only; zero wire-protocol or old-binary incompatibilities).

## Mandatory Pre-Edit Manuals (Read Before Editing)
1. `ai-docs/manuals/shipped-surface-boundary.md` (CRITICAL: zero repository-specific leaks in shipped text)
2. `ai-docs/manuals/skill-authoring.md`
3. `ai-docs/manuals/wsflow-mirroring.md`
4. `ai-docs/manuals/release-compatibility.md`
5. `ai-docs/manuals/ws-mcp.md`
6. `ai-docs/manuals/testing.md`

## Settled Owner Directives (`(2641)`–`(2644)` = `a` + Inline Refinements)
1. **Zero new on-demand `playbook.read` triggers** (avoid compaction-boundary drift). Shrink the 7-file hosted manual from **1,290L / 68.5 KB** down to **~420–490L / ~22–26 KB (~62–66% reduction)** using three zero-drift mechanisms:
   - **M1. Go flag / event / tool-error conditionalization** (`WorktreeModeActive`, `WhiteboardMode` ODQ override, `project_mode: plain`, existing `review_watermark` refusal diagnostic, existing `<ws:alarm-check>`/`<ws:ucmd-add>` envelopes + `ws/doc`, hosted/native `<!-- ws:hosted-only -->` blocks).
   - **M2. Chore-owner relocation** (mockup bundle 20-ext/256-files/8MiB/15-min-TTL already in `mockup-writer.md` & `wswhiteboard/mockup.go`; `<tool-catalog>` owns tool arg tours; `# Interactive views` owns `<ws:view>` syntax).
   - **M3. Frontier-lead high-density prose compression** (dense tables/bullets instead of verbose prose/tutorials while preserving ALL 9 Load-Bearing Anti-Drift Guards below).
2. **T0 Go renderer & test-pin cleanup is explicitly authorized** (`(2643)=a`).

## Target Budget & File-by-File Blueprint

### 1. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (294L / 15.8 KB -> target ~70–85L / ~3.6–4.5 KB)
- **Preserve Go anchors:** Keep exact `## Rules` heading (`internal/mcp/whiteboard_text.go:220`) and `## Each turn` watching rule (check `internal/mcp/whiteboard_tools_test.go`).
- **Keep core rules:** 1 topic = 1 subject (route side reports/hotfixes to matching or new stem), every ask is a `wb:add` item (never bundled), 1 `wb:update` per turn, follow-up ask before idle/close, never `wb:close` blocked/waiting topics (use `<wb:state value="waiting" on="..."/>`), mockup path convention (`ai-docs/assets/mockups/YYMMDD/<topic>/`, commit text mockups, gitignore rasters, `/lead-mockup`, `wb:panel src="..."`), user-approved deliverable -> build without re-asking.
- **Compress `## Commands` (144L -> ~20L):** Compact command table (`wb:topic`, `wb:panel`, `wb:change`, `wb:log`, `wb:add`, `wb:answer`, `wb:patch`, `wb:state`, `wb:eta`, `wb:close`, `wb:relate`, `wb:unrelate`, `wb:floor`) + concise essential syntax (`<wb:raw>`, `wb:patch` at root, `wb:add` classes/options/recommend, `<ws:wref>` bare-markup canonical forms `q`/`p`/`topic`/`e`/`topic+panel`).
- **Cut completely:**
  - Duplicated 18L mockup bundle spec (20 extensions, 256 files, 8 MiB, 15-min TTL) — already owned by `mockup-writer.md` and `wswhiteboard/mockup.go` errors.
  - Verbose `## Query` parameter tour (already in `<tool-catalog>`): keep only 2 lines (check `whiteboard.query` before adding asks; `[open] [held]` items are explicit deferrals — do not nag).
  - Duplicated `<ws:view>` tag listing: replace with 1-line pointer to `# Interactive views` (or `ws/convention.read(name: "ws-view")` when absent) + `<wb:raw>` column-0 rule.
  - Verbose zip handoff section: 1-line note (`whiteboard.load` for user-supplied zip path).
- **Keep `<wb:answers>` decoding (~12L):** `<ws:user>` vs `<ws:exec>`, `44..46` ranges, `^<note>` (`a, <note>` / empty value on policy note -> re-ask), `[<topic>]^<note>`, `assumed="true"`, untrusted `wb:mention`/`wb:pick`/`wb:console` vs trusted `wb:selection`/`wb:comment`, `<wb:close-request>`.

### 2. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (422L / 23.3 KB -> target ~135–165L / ~7.2–8.8 KB)
- **Preserve Go anchors (or update in lockstep):** `**Session invariant:**` (`workflow_manual.go:482`), `### Spawning helpers` (`playbook_tools.go:52` for `prefer_subagent` injection), `### Git` (`workflow_manual.go:423`), `### Worktree-based work mode` (`workflow_manual.go:434`), and sync `playbook_terminology.go` + `whiteboard_text.go` exact anchors cleanly so all variants/tests pass.
- **`## On: invoke` (~6L):** Load manual and continue invoking flow; core 4 flows (`/lead-ticket`, `/lead-delegate`, `/lead-run`, `/lead-review`) are embedded below (no `ws/playbook.read`); **Delegation-routing guard** ("Delegation preferences route work through these flows and their designated handlers or workers—never around them"); **Chained-turn caller rule** ("Section-local stops/outputs govern their own flow; when flows chain in one turn—e.g. `Run -> Ticket(revise) -> Run`—the outermost caller's terminal output rule ends the turn").
- **Owner-confirmed Behavioral Anti-Drift Guards (MUST KEEP verbatim/strong, ~4L):**
  1. Read any truncated or file-saved tool result **in full** before acting.
  2. In open discussion: **stress-test premises and trade-offs before endorsing** (evaluate claims alone, raise a risk once with reasoning, then follow the user's call — prevents false consensus).
  3. **Never infer unstated intent, invent requirements, or assume ambiguous preferences are settled** — ask explicitly.
- **`### Asking the user` (41L -> ~12L):** Crisp 4-class definitions (`announced`, `technical`, `policy`, `check`); yes/no and reversals = `policy`; reserved skill/Approval Protocol asks stay asks; `(nn)` zero-padded IDs, monotonic counter (keep or update `whiteboard_text.go:20,125` anchor cleanly), ticket collision renumbering.
- **`### Discussion` (25L -> ~8L):** Behavioral guards #2/#3 above + own the codebase (structural fixes, retire obsolete code) + resolve doc/code conflicts via explore/`ws/rationale.query`/`git log`/`AGENTS.md` `### Binding Anchor` + **chat vs ticket ODQ ack boundary** (`announced`/`technical` need no ack in chat; persisting them into a ticket still requires `## Ticket`'s ODQ ack) + `/lead-mockup` for UI + no file/ticket edits while open + propose follow-up once settled.
- **`### Explanations and writing` (26L -> 2L):** Default to `<ws:view>` for structured explanations, comparisons, diagnoses, and diagrams (syntax in `# Interactive views`); keep 1–2 line confirmations plain.
- **`### Spawning helpers` (65L -> ~20L):**
  - Keep exact heading `### Spawning helpers` (`playbook_tools.go:52`).
  - Helper routing: `ops-runner[:<size>]` and `prose-writer[:<size>]` (`authority: "workdir-write"`), `explore[:<size>]` (`authority: "read-only"`).
  - Use `<!-- ws:hosted-only:start/end -->` and `<!-- ws:native-only:start/end -->` blocks cleanly.
  - Hosted block: prefer `ws/agent.spawn_playbook(playbook: "<stem>[:<group>][:<size>]", ...)` and `ws/agent.spawn_batch` when advertised (`worktree:` for acquired checkout, `authority:` when writing). Fall back to `ws/playbook.render` -> `ws/agent.spawn` **only** when omitted from discovery, `unknown tool: agent.spawn_playbook|agent.spawn_batch`, or `unsupported operation on the current daemon` (pass `root_override:` + `worktree:` on acquired checkouts). **Surface all other launch errors without retrying through plain spawn** (does not forbid fixing malformed inputs on bundled launch).
  - Explicit render path for excluded playbooks (like `delegate-implementer`) or native delegation: `ws/playbook.render` with lead `session_key` -> `ws/agent.spawn` with returned tier & `system_prompt_path`.
  - Update `playbook_terminology.go:161,217` rewrite anchors in lockstep if touched.
- **`### Choosing a tier` (26L -> ~12L):**
  - Keep **Run precedence** right at the top: "For `## Run` ticket workers, `### Risk Rubric` and `## Run`'s tier/scale table replace the general tiers below."
  - Role tiers passed as returned (never put a harness prefix before a role tier); call `ws/config.resolve_agent(tier)` only when a spawn call needs a resolved model or harness rather than a tier (omit tier on bundled launch).
  - Crisp 4-tier scale (`small` / `medium` / `large` / `xlarge`), unsure among `small`/`medium`/`large` -> higher; `xlarge` only when warranted.
- **`### Lookups and artifacts` + `### Notes and agenda` (33L -> ~10L):** Cut `<tool-catalog>` restatements; keep only judgment rules: `ws/tickets.query` when ticket unknown; `ws/runtime.read` only when needed; agenda = session state vs note = non-obvious persistent fact; narrowest layer (`worktree` < `clone` < `machine`); `expose_to_workers: true` injects binding rule into workers and resets to `false` if omitted on overwrite; workers write no notes.
- **`### User alerts and alarms` + `### User commands` (38L -> ~4L):** `ws/session.call_user(urgency: "normal"|"alarm")` (optional one-shot `command` on open hosted leads; pass `alarm_id` only when verifying `<ws:alarm-check>`). Repeated worktree buttons (`<ws:ucmd-add>`) -> `ws/session.register_user_command` / `unregister_user_command`. Full details live in envelopes & `ws/doc`.
- **`### Git` (56L -> ~16L):**
  - **Delete static `project_mode: plain` bullet** from `lead-workflow-manual.md` (0B in Git repos!). Update `projectModePlainLine` in `internal/mcp/plain_mode.go:22` to also note `/lead-review` and `/lead-ship` require Git (`git init` enables them). Check `plain_mode_test.go`.
  - **Delete 20L `review_watermark` 3-route essay** (already verbatim in `internal/mcp/git_merge_watermark.go:36`!). Keep 2 lines: lead owns branch integration via `ws/git.merge` with release gates; on `review_watermark` refusal, follow one of the 3 routes returned in the diagnostic (never replan around it).
  - Keep: `ws/git.*` primitives first, native Git for unsupported ops or read-only diagnosis (flow-owned Git calls stay with lead); occupied-root housekeeping (`ws/worktree.acquire(base: <parent>, profile: "housekeeping")` -> `release` before merge); all checkouts via `ws/worktree.acquire` (`full` for workers, never raw `git worktree add`, relay `nudge` entries, release child's unreleased worktrees by path).
- **`### Worktree-based work mode` + Go `injectParallelWorktreeDirective` (60L -> 2L static / ~14L injected when active):**
  - Static markdown under `### Worktree-based work mode` (exact heading preserved for `workflow_manual.go:434`): 2-line opt-in stub (`Only when requested or active: resolve branch via ws/git.resolve_impl_branch, acquire pooled worktree via ws/worktree.acquire (keys stay bound to their worktree), and release before merge or when ending unmerged.`).
  - In `internal/mcp/workflow_manual.go` (`injectParallelWorktreeDirective`), when `ParallelWorktreeModeFresh(root)` is TRUE (and `!plain`), inject `> **Active:** ` + `wsagent.ParallelWorktreeDirective` followed by a **compact ~12-line inline `#### Parallel mode` block**:
    - Order units only by strict dependency (`blocked-by:`, prerequisite `related:`/`parent:`, body need-first); overlapping files never defer a unit.
    - 2+ finished branches on same target: `ws/git.merge_plan(format: "json")` (batch <=32 in dep order), land clean wave serially via `ws/git.merge` (inspect target interactions/overlaps after prior merges; stop wave on `review_watermark` and resolve via diagnostic routes), replan remaining until clean wave is empty.
    - Delegate conflict clusters via `/lead-delegate` (parallel only when mutually in `parallel_safe_with`) using pooled `full` worktrees and bound keys, serial inside each cluster; delegate verifies clean wave against assigned target OID + passing tests, reports tips, releases checkout; lead replans and lands via `ws/git.merge`.
    - Single finished branch (or no planner) after target moved: inspect `git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch>` and delegate conflicts/interactions.
  - Update `internal/mcp/parallel_worktree_workflow_manual_test.go` to pin OFF (no parallel merge-wave block), ON (active directive + compact parallel merge-wave block), and `plain` (neither).

### 3. `agents-plugin-wsflow/rsrc/ticket-section.md` (226L / 11.2 KB -> target ~65–80L / ~3.5–4.4 KB)
- **Opening:** Sharpen boundary: lead drafts tickets and settles decisions with the user; `ticket-handler` runs `promote`, `epic-review`, and broken-`ready/` `revise`.
- **`### Inputs` (~6L):** Once/session `ws/convention.read(name: "ticket-conventions")`; `ws/tickets.template(type)`; `ws/tickets.checklist(type, phase: "content" | "intent")` — satisfy **both** phases against written text.
- **`### Write` (~12L):** `ws/tickets.create_empty`; Trace before writing; frontmatter `title:` uses `workflow.lang` (rest + H1 English, ASCII stem); **never put an unconfirmed decision into `## Decisions`, even as working state**; record rejected alternatives under `Rejected:`.
- **`### Open Decision Queue` (~10L always-inline + `TicketQueueWhiteboard` conditional override block!):**
  - Always inline (~10L): Every unconfirmed decision goes through ODQ first; `announced`/`technical` decisions skipped ack in chat still require explicit user ack before `## Decisions`; create target ticket first; compact line syntax `(nn) [open] [policy|technical|announced] ...` + `Last ID: (nn)`; settle point = remove `## Open Decision Queue` completely before `promote`.
  - Wrap the standalone chat-prose `#### Response format` + `# Open Decision Queue` template (~20L compact seed) inside the `TicketQueueWhiteboard` override block!
  - In `internal/mcp/playbook_overrides.go` (`lineTicketQueueBoard`), when `s.whiteboardEnabled == true`, resolve `TicketQueueWhiteboard` to a compact 2-line whiteboard sync rule ("In whiteboard mode, mirror open ticket items on the board with `wb:add` and `wb:floor`; omit the standalone chat ODQ response block.") — **suppressing the standalone chat ODQ template completely in hosted whiteboard mode**, while standalone CLI keeps the seed!
  - Verify `internal/mcp/lead_sections_test.go` (`TestCorePlaybookReadRequiresInstalledSection`) passes with matching SHA256 hashes when whiteboard is ON and OFF!
  - Check `internal/mcp/ticket_review_text.go` (`applyLegacyLeadTicketAutoAck`) and `ticket_review_text_test.go` and update cleanly if affected.
- **`### Promote, review an epic, or revise` (~18L):** Settle ODQ first; bundled launch `ticket-handler` (`authority: "workdir-write"`, prompt task block); `revise` uses **stopped worker's worktree + one tier above worker (`ticket-handler:<size>`, `xlarge` stays `xlarge`) + `proposed_resolution:` verbatim + worker tier**; on `awaiting-confirmation`: read ticket in full, send corrections back, **never edit the ticket yourself because the handler's promotion stamp digests the body**, no corrections -> send `confirm` (lead's check, no fresh user round); continue same handler across rounds; `blocked` -> ask user.
- **`### Drop, close, stops, output` (~10L):** `ws/tickets.close`; root occupied (`HEAD` on `impl/*`) uses housekeeping worktree — **exception: `revise` writes on stopped worker's impl branch**; commit lead writes with `ws/git.commit(expected_branch)`; when this flow ends the turn, end with `Ticket: ai-docs/tickets/<status>/<stem>.md`.

### 4. `agents-plugin-wsflow/rsrc/delegate-section.md` (82L / 4.4 KB -> target ~35–42L / ~1.9–2.3 KB)
- **`### Gate` (~10L):** Delegate when outcome settled & files nameable; route to `/lead-ticket` on open decisions, new structure/boundaries, multi-phase/outliving session, or unnameable scope.
- **`### Assignment` (~18L):**
  - Code/test/mechanical-doc/config edits -> explicitly render `ws/playbook.render(name: "delegate-implementer:<size>", context: {plan_stem: <short kebab-case>})` with `session_key` (UI/visual/interactive primary deliverable -> `delegate-implementer:design:<size>`); launch via `### Spawning helpers` explicit render path with **`authority: "workdir-write"`** (fixing stress-test friction #2!).
  - **`plan-path:` immutability:** Write brief to `plan-path:` **before** spawning; never edit after (later instructions go in messages); delete if no executor commits it (not spawned, stopped, failed).
  - Commands/builds/tests/linters/multi-step git inspection -> bundled launch `ops-runner[:<size>]` (`authority: "workdir-write"`; inline `ws/git.*` primitives stay with lead).
  - Reader-facing prose -> bundled launch `prose-writer[:<size>]` (`authority: "workdir-write"`).
  - Read-only investigation -> `explore[:<size>]` (`authority: "read-only"`).
- **`### Continuity & Return` (~8L):** Follow-up on same executor via `mailbox.send`; commit/report concisely; no edits in plain mode skip commits (handled by plain mode injection).

### 5. `agents-plugin-wsflow/rsrc/run-section.md` + `risk-rubric.md` (179L / 9.6 KB -> target ~72–88L / ~3.9–4.7 KB)
- **`### Select` (~5L):** Pick requested ticket or next unblocked `ready/` ticket (respect `blocked-by:`); skip claimed/leased tickets.
- **`### Spawn` (~25L):** Crisp 5 steps: (1) `ws/tickets.query(ticket_stem, format: "json")` + fact populator if missing facts; (2) classify risk & scale (`### Risk Rubric` if holding context, else `ticket-classifier` read-only); (3) `ws/tickets.acquire(ticket_stem)` on base branch; (4) check worktree posture; (5) bundled launch row's worker (`authority: "workdir-write"`, `:design:` group for UI/visual leaf, `Prompt: Ticket: <path> (stem <stem>). Branch: <branch>.`). Preserve the **Tier/Scale -> Worker -> Retry table** verbatim in semantics (`xlarge` -> `ticket-worker-elevated:xlarge`, retry: `none (goes to user)`).
- **`### Handle the report` (~18L):** Crisp status routing (`done` -> verify/close/merge/release; `blocked` + `next: retry` -> table's retry once, second retry or failed `xlarge` goes to user; `revise` -> chain `/lead-ticket` `revise` in worker's worktree at `worker_tier + 1`, then resume worker; `needs-decision` -> ask user; release/clean worktrees on terminal stop).
- **`### Parallel route (opt-in)` (~6L):** Fix BOTH stress-test frictions:
  - User approval once per run (worktree/parallel instruction counts; batch = cap); `ticket-batch-selector` (`read-only`).
  - Per ticket: run **`### Spawn` 1–3** -> provision worktree (`ws/git.resolve_impl_branch` + `ws/worktree.acquire(profile: "full")`) -> launch row's worker in that worktree (`worktree:` on bundled launch, or `root_override:` on explicit fallback; acquired branch on `Branch:`).
  - Explicitly name **`ws/route.resolve_implement`**: follow any verdict other than `continue` as reported.
- **`### End the turn` (~7L):** Keep exact 3 verdict lines (`Active ticket <stem> has phases remaining on its retained impl branch — next cycle: /lead-run continues it.`, `Next ready ticket...`, `Queue is clear...`), keep `finished`, `complete`, and `done` out of a continuing turn (clarify: do not declare the ticket finished/complete/done; when waiting asynchronously on a newly spawned or resumed worker, end turn for its completion notification without a premature completion verdict).
- **`risk-rubric.md` (34L -> ~12L):** Crisp 5-axis table (Blast radius, Ambiguity, Security/contract, Cross-cutting coupling, Verification difficulty) + tier mapping (`small`, `medium`, `large`, `xlarge` = multiple High axes OR **one High on a costly/irreversible contract or security boundary**, picked proactively without waiting for retry) + scale (`bounded` vs `wide`).

### 6. `agents-plugin-wsflow/rsrc/review-section.md` (87L / 4.1 KB -> target ~34–42L / ~1.7–2.1 KB)
- **`### Target` (~6L):** Infer branch/range/commits or ask if ambiguous; determine `Scenario` (`branch` / `range` / `commit` / `sweep`) and `Release gate` (`yes` only when invoked by `/lead-ship` release gate, else `no`).
- **`### Review` (~12L):** Bundled launch `code-reviewer` (`authority: "read-only"`) with compact task block (`Scenario`, `Release gate`, target/range, prior findings artifact & prior reviewed SHA on re-review); relay outcome and findings in the user's language.
- **`### Outcome` (~14L):**
  - `clean` / `comment` -> report and ask next step (merge / post / close).
  - `fix` -> ask: fix locally, or post to contributor. **Locally -> `/lead-delegate` with findings path and reviewed target as a bounded repair** (do NOT auto-create a ticket; only if `/lead-delegate` Gate routes to `/lead-ticket`, carry those inputs then `/lead-run`). After repair, re-review with prior findings artifact and prior reviewed SHA (keeping original range base).
  - `discuss` -> open discussion or `/lead-ticket`.
  - **Release gate (`Release gate: yes` ONLY):** Return one terminal gate result to `/lead-ship` (reviewed SHA, eligible cut SHA or none, open finding IDs).
- **`### Stops & Output` (~4L):** Review artifacts in English; stop if target ambiguous or reviewer blocked.

## Verification & Acceptance Gates
1. Measure exact line & byte counts of all 7 files + rendered hosted manual (Whiteboard ON + Parallel ON and Parallel OFF) and report the exact Before (1,290L / 68,500B) vs After numbers! Target: **~420–490L / ~22–26 KB** (at least **-60% reduction**).
2. Regenerate wsflow manifests/packages (`--check` and `--inventory` PASS).
3. Update soft Go anchors, harness goldens (`TestHarnessWordingGolden`), and unit tests cleanly; add/verify explicit tests for:
   - `WhiteboardMode` ON vs OFF ODQ conditionalization + `TestCorePlaybookReadRequiresInstalledSection` SHA256 match
   - `ParallelWorktreeMode` OFF vs ON vs `plain` injection
   - `project_mode: plain` Git (0B) vs plain folder
4. Run targeted `-race` suites across `internal/wsrsrc`, `internal/wspackage`, `internal/wswhiteboard`, `internal/mcp` (affected tests — avoid 20m unrelated slow tests), `internal/wsagent` (affected tests), plus `GOOS=windows GOARCH=amd64 go vet ./...`, plus Python `agents-plugin-wsflow` test suite.
5. Commit cleanly via `ws/git.commit` on `impl/develop/workflow-manual-lead-embed-stage1` with `## AI Context` and report commit SHA, exact size table, files changed, and test results.

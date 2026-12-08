# Delegate Plan — Stage 1: Native Workflow Manual Embedding & Safe Mechanical Deduplication (T0)

## Goal & Boundaries
Implement **Stage 1** of natively embedding the 4 high-frequency lead playbooks (`lead-ticket`, `lead-delegate`, `lead-run` + `risk-rubric`, `lead-review`) into `lead-workflow-manual`:
- **Branch:** `impl/develop/workflow-manual-lead-embed-stage1` in `/Users/kang-sw/.ws-worktrees/devenv/bountiful-dress-energy` (base `develop @ a4bdc88c3b1d405470b4597028b043df101fc638`).
- **CRITICAL SCOPE CONSTRAINT (Stage 1 ONLY):** Perform **structural native integration + safe mechanical deduplication ONLY**. Preserve 100% of all rules, checklists, tables, override markers, task blocks, report transitions, stop conditions, and exact output/verdict lines. **Do NOT perform semantic compression or rewrite domain rules** — content compression is Stage 2, to be co-authored separately with the owner after Stage 1 lands.
- **Required manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/skill-authoring.md`

## 1. Resource Layout (Flat Shared Includes — SSoT + T0)
Use existing `loader.go` EOF `includes:` resolution (no custom Go composition framework, no new `.orchestrate.md` files):

1. Create 4 flat shared include files under `agents-plugin-wsflow/rsrc/`:
   - `agents-plugin-wsflow/rsrc/ticket-section.md` — opens with `## Ticket ({{.SkillNamespace}}:lead-ticket)`
   - `agents-plugin-wsflow/rsrc/delegate-section.md` — opens with `## Delegate ({{.SkillNamespace}}:lead-delegate)`
   - `agents-plugin-wsflow/rsrc/run-section.md` — opens with `## Run ({{.SkillNamespace}}:lead-run)`
   - `agents-plugin-wsflow/rsrc/review-section.md` — opens with `## Review ({{.SkillNamespace}}:lead-review)`
2. Update `agents-plugin-wsflow/rsrc/risk-rubric.md`:
   - Demote `# Risk Rubric` to `### Risk Rubric` (so it nests cleanly under `## Run ({{.SkillNamespace}}:lead-run)` in both the manual and `lead-run`). Keep 100% of its body text verbatim.
3. Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`:
   - Frontmatter `includes:`:
     ```yaml
     includes:
       - native-spawn-binding
       - ticket-section
       - delegate-section
       - run-section
       - risk-rubric
       - review-section
     ```
   - Under `## On: invoke`, add:
     ```markdown
     Core flows (`{{.SkillNamespace}}:lead-ticket`,
     `{{.SkillNamespace}}:lead-delegate`, `{{.SkillNamespace}}:lead-run`,
     `{{.SkillNamespace}}:lead-review`) are embedded below; their commands trigger
     the matching section directly without calling `{{.McpNamespace}}/playbook.read`.
     Delegation preferences route work through these flows and their designated
     handlers or workers—never around them.
     ```
   - Under `### Spawning helpers`, add the opening `Bundled launch` definition and tighten the `ops-runner`, `prose-writer`, `agent.spawn_playbook`, and `Explicit render` bullets as follows (preserving every exact Go rewrite anchor byte-for-byte):
     - Opening paragraph:
       ```markdown
       When a flow below specifies **Bundled launch** `<stem>[:<group>][:<size>]`
       (with its `authority`, and optional `worktree`), dispatch it via the hosted
       bundled launch or native explicit render path below:
       ```
     - Update `ops-runner[:<size>]` and `prose-writer[:<size>]` bullets to reference `**Bundled launch**` cleanly while keeping write authority requirements explicit.
     - In the hosted `agent.spawn_playbook` bullet, update `"<stem>[:<size>]"` to `"<stem>[:<group>][:<size>]"` and state: `Pass authority explicitly when write access is required, and pass worktree for an acquired checkout.`
     - In the final `Explicit render` bullet, keep the exact anchor bytes verbatim and append: `Native prompts start with \`Read <rendered-path> as your system prompt.\` (and use the host's write-capable permissions when the flow specifies \`workdir-write\`).`
   - **MUST PRESERVE BYTE-EXACT Go Anchors:**
     1. `playbook_terminology.go:161`: `{{.ExploreAgent}} at the tier the question needs (\`### Choosing a tier\`).`
     2. `playbook_terminology.go:163,223`: `give the subagent the returned path and spawn it with the\n  tier and bindings the render returns.`
     3. `playbook_terminology.go:165,225`: `- A rendered playbook → the tier its render recommends, passed as returned;\n  a role tier such as \`ticket-worker:large\` is valid there.\n`
     4. `whiteboard_text.go:20,55,125`: `- Discussion keeps no counter. After compaction, continue from the highest ID\n  the summary shows; a collision with an ID the summary dropped is accepted.`
     5. `UserPreferenceSection` opening/closing markers and seed (`lead-workflow-manual.md:36-38`).
     6. `### Discussion` heading (preserves `lead-discuss` redirect).
     7. Exact empty `<!-- ws:override:TicketQueueWhiteboard -->` / `<!-- ws:/override:TicketQueueWhiteboard -->` marker pair moved verbatim into `ticket-section.md`.
4. Convert the 4 existing playbook entries into thin include wrappers (SSoT + T0 compatibility):
   - `agents-plugin-wsflow/rsrc/lead-ticket/lead-ticket.md` → `kind: print`, `includes: [ticket-section]`
   - `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md` → `kind: print`, `includes: [delegate-section]`
   - `agents-plugin-wsflow/rsrc/lead-run/lead-run.md` → `kind: print`, `includes: [run-section, risk-rubric]`
   - `agents-plugin-wsflow/rsrc/lead-review/lead-review.md` → `kind: print`, `includes: [review-section]`
   - Verify `internal/wsrsrc/loader.go` cleanly handles an empty primary body with `includes:` (no leading blank lines / no errors; fix `loader.go` cleanly if trimming an empty primary body leaves leading `"\n\n"`!). Only declare `variables:` in wrappers if the included section actually references them (check `playbook_vars.go`).
5. **Keep all 4 `agents-plugin-wsflow/skills/lead-{ticket,delegate,run,review}/SKILL.md` files** with their `<ws-preload playbook="lead-...">` markers intact so `HostedPlaybookCommands` dashboard discovery remains unchanged.

## 2. Permitted Mechanical Deduplications (ONLY These)
1. **Heading demotion** inside `{ticket,delegate,run,review}-section.md`: top heading is `## <Name> ({{.SkillNamespace}}:lead-<name>)`, internal `##` → `###`, internal `###` → `####`.
2. **Collapse 8 repeated launch boilerplate blocks** into single-line `**Bundled launch**` instructions referencing `### Spawning helpers`:
   - `ticket-section.md`: `ticket-handler` (`authority: "workdir-write"`; for `revise`, append `:<size>` and pass `worktree: <worktree>`). Keep task block and capability-limited-host fallback verbatim.
   - `delegate-section.md`: `ops-runner[:<size>]` (`authority: "workdir-write"`), `prose-writer[:<size>]` (`authority: "workdir-write"`), `delegate-report:<size>` (`authority: <assignment authority>`). Keep the explicit `delegate-implementer:<size>` (and `:design:<size>`) `playbook.render(..., context: {plan_stem})` + `plan-path:` block intact!
   - `run-section.md`: `ticket-selector` (`authority: "read-only"`), `ticket-fact-populator` (`authority: "workdir-write"`), `ticket-classifier` (`authority: "read-only"`), `<row's playbook key>` (`authority: "workdir-write"`; explicitly preserve the `:design:` group rule for dominant UI in BOTH hosted and native launch forms!), `ticket-batch-selector` (`authority: "read-only"`).
   - `review-section.md`: `review-handler` (`authority: "workdir-write"`). Keep task block and higher-tier reviewer fallback verbatim.
3. **`review_watermark` 3-route duplication (`run-section.md`)**: replace the repeated 10-line recovery routes with a 1-line cross-reference to `### Git`'s `review_watermark` recovery routes (preserving the `review_watermark` keyword and all merge/conflict/epic-close rules).
4. **Occupied-root housekeeping (`ticket-section.md`)**: shorten the repeated housekeeping mechanics to a concise cross-reference to `### Git` while keeping the `revise` exception verbatim.
5. **`project_mode: plain` (`delegate-section.md`)**: keep only the delegate-specific rule referencing `### Git` (state plain mode in the assignment so the executor skips branching/committing, and offer no review afterwards).
6. **Trivial 1–2 file shortcut (`delegate-section.md` & `run-section.md`)**: keep the full rule in `delegate-section.md` (`### Gate`) and replace the duplicate paragraph in `run-section.md` with a 1-line cross-reference to `## Delegate`'s trivial-ticket exception.
7. **Every other sentence, rule, checklist (`tickets.checklist(content|intent)`), ODQ format, task block, tier/scale/retry table, stop protocol, release-gate retry limit, and terminal output/verdict line MUST remain verbatim.**

## 3. Go Trigger Pointers & T0 Compatibility Plumbing
1. **Positively establish installed-section coverage (never equate bare `isHosted` with embedded manual):**
   - `runner_instructions.go:188` can fall back to key-only when manual rendering fails or has no renderer, and custom profiles/overrides could omit sections.
   - Inspect `internal/wsagent/runner_lead_start.go`, `runner_instructions.go`, `hosted_prompt.go`, `internal/mcp/hosted_render.go`, and `internal/mcp/playbook_tools.go` to determine the cleanest, low-complexity way to verify/track whether a hosted lead session's active manual embeds each of the 4 core flows (`lead-ticket`, `lead-delegate`, `lead-run`, `lead-review`).
   - Exact 1-line pointer wording (matching our section headings, namespace-aware for hosted `/lead-*`):
     - `lead-ticket` → ``Apply `## Ticket (/lead-ticket)` in your workflow manual to this request.``
     - `lead-delegate` → ``Apply `## Delegate (/lead-delegate)` in your workflow manual to this request.``
     - `lead-run` → ``Apply `## Run (/lead-run)` in your workflow manual to this request.``
     - `lead-review` → ``Apply `## Review (/lead-review)` in your workflow manual to this request.``
2. **Hosted dashboard command fast path (`internal/wsagent/hosted_prompt.go`):**
   - When handling `/lead-ticket`, `/lead-delegate`, `/lead-run`, or `/lead-review` for a session whose installed manual positively embeds that section (and no custom override replaces the playbook), return the 1-line trigger pointer (retaining any user command arguments!) instead of `<playbook name="...">FULL BODY</playbook>`.
   - If the installed manual does NOT positively embed that section, fall back to the existing full-body expansion cleanly.
3. **Conditional `playbook.read` redirect (`internal/mcp/playbook_tools.go`):**
   - When `playbook.read` is called for one of the 4 names by a hosted lead session whose active manual positively embeds that section (and no custom playbook override replaces it), return the matching 1-line pointer plus `"If the workflow manual is not in your context, load it with workflow_manual first."` (matching `lead-discuss` style).
   - For standalone, keyless, old-plugin shim, unconfirmed-manual, or custom-override callers, keep returning the full rendered section from the thin wrapper `lead-*/lead-*.md` (T0 compatibility!).
4. **Preserve `applyLegacyLeadTicketAutoAck` in `internal/mcp/ticket_review_text.go:81`** scoped strictly to `name == "lead-ticket"`.

## 4. Regeneration, Verification & Commit
1. Regenerate all required manifests and generated package inventories per `ai-docs/manuals/wsflow-mirroring.md` (including `agents-plugin-wsflow/rsrc/manifest.json` and `agents-plugin-tool/internal/wspackage/generated/inventory.json`).
2. Update existing tests/goldens and add targeted tests covering:
   - Unified `workflow_manual` contains all 4 sections + `### Risk Rubric`, preserves all 3 `playbook_terminology.go` rewrites, `whiteboard_text.go` counter replacement, `UserPreferenceSection`, and `TicketQueueWhiteboard`.
   - Thin wrappers `lead-{ticket,delegate,run,review}` render cleanly without leading blank lines, `lead-run` includes `### Risk Rubric`, and `applyLegacyLeadTicketAutoAck` still triggers on `lead-ticket`.
   - Hosted dashboard command fast path delivers the 1-line pointer (with args preserved) when manual embeds the section, and falls back to full body when manual render failed / section absent.
   - `playbook.read` returns the conditional pointer for hosted sessions with embedded manual, and returns full body for standalone, keyless, and unconfirmed-manual callers.
   - `HostedPlaybookCommands` still advertises `/lead-ticket`, `/lead-delegate`, `/lead-run`, `/lead-review` (and excludes `lead-discuss` and `lead-workflow-manual`).
3. Verification commands to run in the worktree:
   - `go test -race ./internal/wsrsrc/... ./internal/mcp/... ./internal/wsagent/... ./internal/wspackage/...`
   - `go test -race -run 'Test.*Command|Test.*Slash|Test.*Inbox' ./internal/wsdashboard/...`
   - `GOOS=windows go vet ./...` in `agents-plugin-tool/`
   - Required `wsflow-mirroring.md` check/contract tests (e.g. Python contract tests & inventory check).
4. Commit cleanly on `impl/develop/workflow-manual-lead-embed-stage1` via `ws/git.commit` with `## AI Context` (explicit modified/added paths only; never stage unrelated untracked files).
5. Return a concise `delegate-report` including:
   - Exact commit SHA and changed file list
   - Measured before vs after line & byte counts (raw 6 source files vs deduplicated raw files, plus rendered hosted `workflow_manual` size)
   - Summary of all executed tests and exact PASS results
   - Any non-obvious findings or follow-ups for Stage 2 prose compression.

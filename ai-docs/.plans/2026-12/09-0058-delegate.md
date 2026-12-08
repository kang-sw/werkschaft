# Stage 2 Editorial Polish & Tier-2 Trigger Restoration (`agy.xlarge`)

- **Branch:** `impl/develop/workflow-manual-lead-embed-stage1`
- **Base commit (Stage 2 structural/Go-hook pass):** `ce59e1526af92ea6f8fb5a831da096adaddfdbf6`
- **Original Stage 1 reference commit (for semantic comparison):** `b669bfce3447d8ec272f0ca26c14c8beb6a152cd`
- **Compatibility tier:** T0 (prose polish + manifest/golden regen; no protocol or schema breaking changes)

## Objective

Rewrite the compressed Stage 2 workflow-manual prose (7 resource files + `parallelWorktreeProcedure` string in `workflow_manual.go`) from telegraphic slash-soup into crisp, natural, human-scannable English while keeping Stage 2's structural wins (Go conditional Parallel/Plain/Whiteboard overrides and removed tool-schema duplication).

## Files in Scope

1. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`
2. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`
3. `agents-plugin-wsflow/rsrc/ticket-section.md`
4. `agents-plugin-wsflow/rsrc/delegate-section.md`
5. `agents-plugin-wsflow/rsrc/run-section.md`
6. `agents-plugin-wsflow/rsrc/risk-rubric.md`
7. `agents-plugin-wsflow/rsrc/review-section.md`
8. `agents-plugin-tool/internal/mcp/workflow_manual.go` (`parallelWorktreeProcedure` prose constant ONLY — do NOT alter Go logic)
9. Generated outputs: `agents-plugin-wsflow/rsrc/manifest.json`, package assets, harness goldens, and only directly affected stale substring pins in Go/Python tests if needed.

## Mandatory Editorial Standards (Owner Directive `(2646)=a`)

1. **Zero telegraphic slash-soup:** Eliminate compressed slash chains (`Read/verify`, `scope/preference/trade-off/reversal`, `ask/decide/defer`, `Key=one track/...`, `Agenda=session state; note=...`). Every bullet and paragraph must read as natural, grammatical, effortlessly scannable English for both human reviewers and medium-tier models.
2. **Target size budget:** Aim for **~30–34 KB aggregate across the 7 resource files** (still **-50% to -55%** vs Stage 1's 68.5 KB). Never sacrifice clarity or behavioral precision to chase 26 KB. Keep Stage 2's structural cuts (no re-expanding XML tag tables, `whiteboard.query` parameter dumps, legacy daemon fallback prose, or repeated `Stops`/`Output`/`Continuity`/`Return` boilerplate).
3. **ODQ & `### Asking the user` clarity (explicit owner requirement):**
   - Clearly explain all four classes (`announced`, `technical`, `policy`, `check`) with plain criteria so an agent never confuses them.
   - Explicitly preserve the core spirit: **when a choice is subtle, ambiguous, or depends on the user's preferences, priorities, scope, cost/risk tolerance, or product trade-offs, ask explicitly rather than guessing or treating it as settled.**
   - State clearly that yes/no or "which one?" questions and agent-proposed reversals of prior decisions are always `policy`, while a reversal the user states is their answer; reserved Review/Ship/Approval Protocol asks remain asks.
   - Preserve exact ID rules, collision renumbering, and the exact 3-line `Discussion keeps no counter` anchor required by `whiteboard_text.go`.
4. **Tier-2 lazy-loaded tool triggers (explicit owner catch):**
   - Tier-2 tools are NOT shown in `<tool-catalog>` unless queried via `ws/doc`. Do NOT copy parameter schemas, **but DO restore crisp 1-sentence "when to use it + inspect via `{{.McpNamespace}}/doc`" triggers** for:
     - `{{.McpNamespace}}/session.call_user` — summon the user when attention is needed while work continues or reaches a meaningful outcome (`urgency: "normal"` for ordinary attention, `"alarm"` for urgent conditions; attach an optional one-shot `command` only from an open hosted lead when the next step is a single shell command; pass `alarm_id` only when responding to a verified `<ws:alarm-check>`).
     - `{{.McpNamespace}}/session.register_user_command` / `unregister_user_command` — register or withdraw a reusable dashboard command card on `<ws:ucmd-add>` or when the user wants a repeatable one-click shell command.
     - `{{.McpNamespace}}/path.generate` — generate a worktree-scoped writable path for large workflow artifacts and relay the path with a brief summary.
     - `{{.McpNamespace}}/api.list` — look up local cached API documentation domains under `ai-docs/.deps`.
     - `{{.McpNamespace}}/rationale.query` — trace commit rationale and past ticket decisions when code/docs disagree or intent is unclear.
     - `{{.McpNamespace}}/runtime.read` — inspect runtime/harness capabilities only when a step depends on an optional capability.
     - `{{.McpNamespace}}/whiteboard.load` (in `whiteboard.md`) — when the user supplies a board zip path, load it with `{{.McpNamespace}}/whiteboard.load` (the previous board is kept as a backup).
5. **Realistic frontier-model posture & Load-Bearing Guards (must ALL remain intact):**
   - Read truncated or file-saved results in full before acting.
   - Stress-test premises and trade-offs before endorsing; evaluate claims independently, raise a risk once with reasoning, then follow the user's call.
   - Never infer unstated intent, invent requirements, or assume ambiguous preferences are settled — ask explicitly.
   - Flow-routing anti-bypass guardrail: delegation preferences route work through these embedded flows and their designated handlers or workers — never around them (so standing "Maximum delegation" never bypasses `/lead-ticket` + `ticket-handler`).
   - Preserve `review-handler` (with write authority), `clear`/`fix`/`judgment` outcomes, and branch/range contract in `review-section.md`.
   - Preserve ALL Go anchors (`playbook_terminology.go` exact lines, `whiteboard_text.go` 3-line `Discussion keeps no counter` anchor, `UserPreferenceSection` & `TicketQueueWhiteboard` override markers, `## Ticket` / `## Delegate` / `## Run` / `## Review` headings, `### Command syntax` / `### Whiteboard` boundaries).
   - Maintain strict shipped-surface neutrality (`ai-docs/manuals/shipped-surface-boundary.md` — zero `devenv`-specific references).

## Verification & Commit

1. Regenerate manifest, package assets (`--check --inventory`), and harness goldens.
2. Run targeted Go `-race` tests (`wsrsrc`, `wspackage`, affected `wswhiteboard`, affected `mcp`, affected `wsagent`) using lock lane `stage2`, plus `GOOS=windows GOARCH=amd64 go vet ./...`, `git diff --check`, and Python dispatch/neutrality tests (`tests/test_skill_dispatch_contracts.py` and shipped-text neutrality — note pre-existing unchanged `wsdashboard/dev_swap.go:38` scanner failure and untouched `wswhiteboard` dev-asset watcher tests remain out of scope).
3. Commit as a NEW commit on top of `ce59e1526af92ea6f8fb5a831da096adaddfdbf6` via `ws/git.commit` (do NOT amend) with full `## AI Context`.
4. Report exact per-file line/byte table (`b669bfce3` -> `ce59e1526` -> `HEAD`) and verification results.

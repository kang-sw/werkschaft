# Branch 1 Pilot: Worker & Execution Core Playbook Diet, mockup-writer Split & Go Runtime Dedup

- **Branch:** `impl/develop/playbook-diet-workers-core` (base `develop` @ `79ddebb3e98d1f34df751de9f1f369df375a8dcc`)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial`
- **Compatibility Tier:** `T0` (prompt/instruction prose & internal resource include cleanup only; zero MCP tool schema, wire, store, or `/mcp` hello changes).

## Mandatory Pre-Edit Reading (per AGENTS.md Implementation Conventions)
Read before editing:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/skill-authoring.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`

## Settled Owner Decisions Governing This Branch
- **(04)=a:** Switch `mockup-writer` from `includes: worker-stop-protocol` to `includes: delegate-report`, aligning `lead-mockup/lead-mockup.md` ONLY where it references `mockup-writer`'s terminal report format or protocol contract (do NOT diet the rest of `lead-mockup.md`; `lead-*` is Wave 2). Keep `worker-stop-protocol.md` strictly for ticket workers (`ticket-worker`, `ticket-worker-elevated`).
- **(05)=a:** Remove numeric file-count delegation thresholds ("more than one or two known files", "3+ locations/cases", multi-file count defaults) across workers and implementers. Retain the obligation to inspect affected callers/contracts; leave direct read vs delegation to model judgment based on scope/cost.
- **(06)=a:** Unify on evidence-based verification: drop `impl-playbook`'s mandatory "Tests first" ordering, blanket rollback mandate (replace with diagnosis & scoped recovery), and full-suite default (default to affected verification, broaden when justified, honor project strategy precedence & unchanged-input reuse). Replace `worker-stop-protocol:39-40` blanket "behavior change with no test change" rule with real verification evidence (existing tests may already cover changed behavior).
- **(07)=a:** Unify Round 2 re-review scope across `worker-stop-protocol.md` and `internal/mcp/session_state.go`: regressions or Critical defects introduced by the repair CAN block in Round 2; unrelated new findings on pre-existing code remain disallowed.
- **(09)=a:** Compress `executor-wrapup.md`, `subagent-rules.md`, and `ai-docs/_index.md` fallback wording without retiring files or breaking backward compatibility.

## Exact Scope of Edits

### 1. Playbooks & Fragments (`agents-plugin-wsflow/rsrc/`)
1. **`worker-stop-protocol.md`** (ticket-worker-only: `ticket-worker`, `ticket-worker-elevated`):
   - Track 1 cuts: remove redundant credential/read-order narration, generic code/test/git-log reading tutorial, duplicate `claim pass` line, generic harness-repair advice, verbose tool-argument tutorials, and the duplicated review-allocation/rounds/artifact block (`:100-130`) already emitted dynamically by `internal/mcp/session_state.go:518-547` (keep one authoritative owner so the same worker does not read the same rules twice).
   - Track 2 cuts: apply (05)=a, (06)=a, (07)=a.
   - Preserve all genuine contracts: lead addressee, retained branch, parent-merge procedure, project-declared manual hook, reviewer independence, linked visual-reference acceptance, ticket-history protection, managed worktree lifecycle, no self-vouch, nonblocking acquire, closed stop-list & terminal report contract.
2. **`mockup-writer/mockup-writer.md`** + minimal alignment in **`lead-mockup/lead-mockup.md`**:
   - Switch frontmatter `includes:` from `worker-stop-protocol` to `delegate-report`.
   - Remove the ticket-lifecycle workaround (`:18-23`) and eliminate the commit/completion contradictions cleanly.
   - Track 1 cuts: compress frontend architecture tutorial (`:29-37`), delete option-tabs UI coaching (`:62-64`), compress extraction checklist (`:86-90`) & `node --check` example (`:101-103`), deduplicate report fields with `delegate-report` while preserving mockup-specific entry-path/verification output fields.
   - Preserve ALL real contracts: project style-guide hook, faithful existing-base extraction, assigned directory & `index.html`, snapshot/bundle/allowlist/caps/opaque-origin/network/storage/TTL rules, uncommitted return handoff (lead commits).
   - Check `lead-mockup/lead-mockup.md` ONLY for report-format or protocol-reference alignment with `mockup-writer`; leave all other `lead-mockup` prose untouched for Wave 2.
3. **`impl-playbook.md`**:
   - Track 1 cuts: delete opening duplicates (`:5-7`), generic diagnosis taxonomy (`:24-31`), regex-vs-Read-Edit method table (`:61-64`), defensive "whichever interpretation catches more errors" doctrine (`:68-74`), verbose warning rationale tail (`:44`), duplicate deviation table. Compress `_index.md` migration phrasing cleanly per (09)=a.
   - Track 2 cuts: apply (05)=a (remove 3+ simple cases / 3+ locations thresholds) and (06)=a (remove Tests first, blanket rollback, full-suite default).
   - Preserve: project strategy precedence, evidence before pass, unchanged-input reuse, introduced-warning scope, subagent caller-directed escalation.
4. **`ticket-worker/ticket-worker.md`**:
   - Track 1 cuts: trim repeated credential/read-order/lifecycle/survey-doctrine prose; preserve earliest-unfinished-phase ownership and `prose-writer` role boundary.
5. **`ticket-worker-elevated/ticket-worker-elevated.md`**:
   - Track 1 cuts: trim credential/lifecycle repetition, planning-algorithm tutorial (`:36-41`), and returned routing-field enumeration (`:51-63`).
   - Track 2: apply (05)=a to multi-file count phrasing while preserving coordinator role boundary, serial leaf constraint, UI vs default role-group routing, and integrated verification.
6. **`implementer/implementer.md`**:
   - Track 1 cuts: remove opening filler, repeated output/commit/ticket-wins doctrine (`:80-88`), generic search/regex & harness-stub tutorials (`:50-54`).
   - Track 2: apply (05)=a (drop file-count threshold).
   - Preserve: rendered variables (`PlanPath`, `VerificationHint`, `ResultExpectations`, `CommitRangeHint`), ticket precedence, selected-phase boundary, durable per-finding dispositions, `Won't-fix` prohibition.
7. **`delegate-implementer/delegate-implementer.md`**:
   - Track 1 cuts: trim defensive opening, redundant plan-edit/diff narration, diagnostic & caller-audit tutorials, verbose fallback prose.
   - Track 2: apply (05)=a (drop "more than one or two known files" delegation threshold).
   - Preserve: write-once plan provenance, managed worktree lifecycle, conditional review (`code-reviewer` not delegated), branch commit ownership, non-Git exception, `delegate-report` include.
8. **`explore/explore.md`**:
   - Track 1 cuts: compress repeated read-only boundary, generic search coaching (`:27-29`), and redundant heading descriptions.
   - Preserve: mutation stop, read-only/no-child authority, single-turn completion, history/rationale fallback, exact ordered headings (`Answer`, `Evidence`, `Assumptions / Gaps`, `Omitted / Deferred`, `Follow-ups`).
9. **`worker-supervisor-alert/worker-supervisor-alert.md`** & **`worker-supervisor-triage/worker-supervisor-triage.md`**:
   - Track 1 cuts ONLY: compress snapshot field inventory and verbose telemetry prose.
   - **CRITICAL INVARIANT**: Keep both fenced JSON schemas (`:46-58` and `:43-55`) **100% verbatim** — `supervisor_alert.go:67-84` extracts them as executable `Stage.Schema`. Preserve all 4 signal classes, benign exceptions, stage boundaries, and conservative OK defaults.
10. **`executor-wrapup.md`** & **`subagent-rules.md`** ((09)=a):
   - Track 1 compression ONLY: remove shell tutorial, defensive doctrine, search tutorial, and `agent.spawn` field restatement while keeping both files intact and backward-compatible (keep `_index.md` behavior concisely compressed).

### 2. Go Dynamic Prompt Assembly (`agents-plugin-tool/internal/`)
- **`internal/mcp/session_state.go`**: Align Round 2 re-review wording in `deriveImplementTodosFromVerdict` (`:518-547`) with (07)=a, and compress verbose repeated todo wording while preserving artifact ownership, round budgets, reviewer selection, lite behavior, and `impl-playbook` reference.
- **`internal/mcp/playbook_vars.go`**: Compress Continuity tip (`:322`) and repeated spawn-idiom prose while preserving same-agent follow-up, durable ID recording, tier/binding, authority ceiling, discovery check, and fallback invariants.
- **`internal/wsagent/runner_instructions.go`**, **`builtin.go`**, **`hosted_prompt.go`**: Trim duplicated key/spawn/mailbox coaching where layers co-reside on the same hosted worker; preserve exact auth/root-binding, parent reply address, native-tool prohibition, and exec-cutover invariants.
- Do NOT touch Branch 2 (`code-reviewer*`, `review-*`), Branch 3 (`ticket-reviewer*`, `ticket-handler*`, `ticket-conventions`), or Branch 4 (`whiteboard`, `tracker*`, `ws-view`, `ws-companion-anim-clip`) files.

### 3. Regeneration, Tests & Verification
- Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and generated package assets (`python agents-plugin-tool/scripts/generate-package-assets.py` + `--check`, plus Go manifest generation if used by `internal/wsrsrc`).
- Refactor brittle exact-sentence pins in affected Go & Python contract tests (`internal/mcp/playbook_golden_test.go`, `playbook_render_*_test.go`, `implement_todos_test.go`, `playbook_audit_rules_test.go`, `supervisor_alert_test.go`, `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`, `test_wsflow_skill_bundle.py`, `test_shipped_surfaces_downstream_neutral.py`) so they verify real structural, routing, authority, and downstream-neutrality invariants rather than deleted spoon-feeding prose.
- **Verification policy (STRICT):**
  - NEVER run `go test` or heavy Go builds locally on Windows (AhnLab V3 rule).
  - Run tiny local Python tests directly (1–3s): `test_skill_dispatch_contracts.py`, `test_wsflow_skill_bundle.py`, `test_shipped_surfaces_downstream_neutral.py`, and `generate-package-assets.py --check`.
  - Run ALL Go verification on `w5090`:
    `bash D:/sys_lock.sh remote w5090 parallel-run pb-diet-b1 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/client-error-colonial' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsagent/...'`
  - Distinguish any pre-existing baseline failure on `develop` (e.g. `TestEnterImplementSkippedDocsOmitsDocTodos` / `TestValidateRealTree` noted in `9073e1378`) from new regressions; ZERO new failures allowed.

### 4. Commit & Return Boundary
- Commit cleanly on `impl/develop/playbook-diet-workers-core` with `## AI Context` citing Track 1 + owner decisions `(04)=a`, `(05)=a`, `(06)=a`, `(07)=a`, `(09)=a` and `T0` compatibility. Non-Claude workers must omit `Co-Authored-By`.
- Do NOT push, do NOT merge into `develop`, and do NOT release the worktree.
- Return exact before/after line & byte counts per changed file (plus before/after assembled hosted bytes for `mockup-writer`, `ticket-worker`, `ticket-worker-elevated`, `delegate-implementer`, `explore`), commit SHA(s), contract-test adjustments, and full verification output.

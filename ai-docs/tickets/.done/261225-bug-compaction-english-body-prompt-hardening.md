---
title: "컴팩션 요약 에이전트 본문 영어 강제 및 사용자 원문 인용 예외 지침 강화"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c8c280ee867a046d
sage-review-completeness-reviewed: c8c280ee867a046d
completed: 2026-12-25
---

# Enforce Mandatory English Body with Verbatim User-Input Exception Across Compaction Summarizer Prompts

## Background

The Owner observed (2026-12-25 09:19 KST, whiteboard topic `compaction-english-body-prompt`) that compaction checkpoint bodies are occasionally written in Korean and requested adding an explicit directive to the compaction summarizer system prompt: unless referencing the user's verbatim input, the summary body must strictly be written in English.

Read-only audits (`id:siltastutecatchingsixfold`, `id:fanciedgagjulyagreeing`) traced all compaction summarizer prompt surfaces in the repository:

- **Pooled summarizer system prompt (`agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:1-17`):** Canonical `kind: internal` / `tier: small` / `tier-role: compaction-summary` prompt loaded by `agents-plugin-tool/internal/mcp/compaction_summary.go:10-15` -> `supervisor_alert.go:66-84` -> `wsagent/pooled_compaction.go:594-601,895` and shared across all hosted harnesses (Claude, Codex, AGY/ACP, Pi-RPC, and Werk pooled passes). Line 17 currently carries only a soft single line (`"Write the summary in English regardless of the transcript language."`) without an explicit mandatory requirement covering every body field or an explicit carve-out for quoting the user's verbatim input, allowing `small`-tier models to drift into Korean when summarizing Korean-heavy `<transcript>` deltas.
- **Pooled summarizer closing user-prompt tail (`agents-plugin-tool/internal/wscompact/summary_input.go:55-76`, line 68):** The closing sandwich anchor placed immediately after `<transcript>` states `"Write lossless continuity prose in English regardless of transcript language, keeping exact paths..."`, also lacking the explicit mandatory rule and verbatim-user-input exception at the high-salience tail position.
- **Werk-harness compaction prompt (`agents-plugin-tool/internal/werk/compaction.go:320-340`, `proseInstructions(lead bool)`):** Separate summarizer prompt for the Werk harness (with lead and worker variants) that contains **no English or language instruction at all**, directly permitting Korean checkpoint bodies on Korean sessions.
- **Manifest and test guards:** Modifying `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` updates its shipped SHA-256 in `agents-plugin-wsflow/rsrc/manifest.json:12` (guarded by `TestShippedManifestUpToDate` at `agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go:25` and regenerated via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`). Existing tests pin the old English sentence at `agents-plugin-tool/internal/mcp/compaction_summary_test.go:32,155`, check the closing anchor at `agents-plugin-tool/internal/mcp/compaction_summary_sandwich_test.go:12-64`, and validate Werk prompt substrings at `agents-plugin-tool/internal/werk/compaction_lossless_test.go:133-161`.

## Decisions

- `(7820)` **[owner-requested, confirmed]** Strengthen `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:17` from a soft sentence to an explicit mandatory English-body rule with a clear verbatim user-input exception — keeping wording repo-neutral and downstream-first (e.g., `"Write every summary field strictly in English regardless of the transcript language; preserve non-English text only when quoting the user's verbatim input (such as an exact user directive, quote, or literal phrase being referenced)."`).
- `(7821)` **[technical, auto-confirmed]** Mirror the same mandatory English-body rule and verbatim user-input exception in the closing user-prompt anchor at `agents-plugin-tool/internal/wscompact/summary_input.go:68` so the post-transcript tail reinforces the system prompt immediately after non-English `<transcript>` text.
  - `Rejected:` editing only `compaction-summary.md` and leaving `summary_input.go:68` weaker — `small`-tier summarizers strongly weight the closing sandwich anchor after long non-English transcripts, and diverging language rules across the two halves invite drift.
- `(7822)` **[technical, auto-confirmed]** Add the same mandatory English-body rule and verbatim user-input exception to `proseInstructions(lead bool)` in `agents-plugin-tool/internal/werk/compaction.go:320-340`, closing the complete omission of a language directive on the Werk compaction path.
  - `Rejected:` leaving `werk/compaction.go` untouched — it currently has zero language instruction and can produce fully Korean compaction bodies.
- `(7823)` **[technical, auto-confirmed]** Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`) and update/extend tests across `agents-plugin-tool/internal/mcp/compaction_summary_test.go:32,155`, `agents-plugin-tool/internal/mcp/compaction_summary_sandwich_test.go` (or `internal/wscompact/` tests), and `agents-plugin-tool/internal/werk/compaction_lossless_test.go:133-161` to verify the strengthened English-body + verbatim-user-input rule across both pooled and Werk compaction paths.
- `(7824)` **[announced, auto-confirmed]** Compatibility tier is **T0** (internal prompt prose `kind: internal` and resource manifest checksum only; no MCP tool/argument, wire protocol, config key, or persisted checkpoint JSON schema changes — consistent with `261215-feat-compaction-balanced-sequential-folding`; no Compatibility Scenario Sheet row required).
- `(7826)` **[technical, auto-confirmed]** Bound the verbatim user-input exception on every surface to short exact quotes or literal phrases embedded in otherwise-English prose, so prose fields that legitimately carry user quotes (`user_preferences`, `unrecorded_decisions`) cannot be read as permission to keep whole non-English passages.
  - `Rejected:` an unbounded "non-English only when quoting the user's verbatim input" clause - a `small`-tier summarizer can over-read it and retain whole non-English passages as "verbatim" (design review finding).
- `(7825)` **[announced, auto-confirmed]** Ticket placement: `261225-bug-compaction-english-body-prompt-hardening` promoted to `ready/` on `ticket/develop/261225-bug-compaction-english-body-prompt-hardening` for `linear_docs` landing onto `develop` and `/lead-run` implementation via `ticket-worker-elevated` (6 tracked files exceed the 1–2 file surgical delegate gate).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- **Downstream-first & language-agnostic phrasing:** Keep all shipped prompt wording strictly downstream-first and language-general ("regardless of transcript language" / "non-English text only when quoting the user's verbatim input" — do not hardcode Korean or devenv-specific terms in shipped prompts).
- **Prompt conciseness & byte budgets:** Keep the strengthened rule concise (~1–2 crisp sentences per surface) so fold-window byte-budget math (`wscompact/summary_input.go:10-30`, `wsagent/compaction_fold_driver_test.go:48-52`) stays well within budget and `werk/compaction_lossless_test.go:133-161` banned-token checks remain satisfied.
- **Manifest & mirror parity:** `TestShippedManifestUpToDate`, `ws` vs `wsflow` identical-stage assertion (`compaction_summary_test.go:37`), `wsrsrc` playbook/tier-role tests, and `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` must pass without dirtying untracked build artifacts.
- **Verify ephemeral ambient isolation (check only):** During implementation, quickly verify whether any harness ephemeral spawner (Claude, Codex, AGY/ACP, Pi-RPC) injects `<ws-ambient>` or `workflow.lang` into `PureOneShot` compaction summarizer sessions; record the finding in `### Result` (do not widen this ticket into harness spawner refactors unless a trivial compaction-only leak is found).

## Prior Decisions

- c8ef689aec (2026-12-09, commit): "Independent literal assertions pin the actual Stage 1 prompt, captured dispatch following Korean input, and packaged off-loop SystemPrompt; comparing prompts only with their own builders cannot catch" — bearing: supports
- c4269691e4 (2026-12-13, commit): "align prompts with the lossless prose pipeline so models write thorough continuity prose" — bearing: constrains
- 8be16f3ea5 (2026-12-14, commit): "Invariant: summaryClosingAnchor never contains the literal transcript close tag (keeps strings.Count(prompt, "</transcript>")==1) and ends with \n so compaction_overflow.go repair suffix stays the las" — bearing: constrains
- 8be16f3ea5 (2026-12-14, commit): "Anchor key list is derived from ProseFields() (unexported helper per 2951)" — bearing: constrains
- a76ed298d3 (2026-12-16, commit): "Keep the existing final task frame and one held-mail projection across retries." — bearing: constrains
- 261221-feat-compaction-json-safe-escape-repair-and-diagnostics (2026-12-21, Decisions): "(6439)=a: keep the closed seven-field JSON contract" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md, agents-plugin-wsflow/rsrc/manifest.json, agents-plugin-tool/internal/wscompact/summary_input.go, agents-plugin-tool/internal/werk/compaction.go, plus three existing test files |
| scope.surface | internal | kind internal prompt resource; summaryClosingAnchor and proseInstructions are unexported string builders |
| scope.new_public_symbol | no | none; only string literals and test assertions change |
| scope.new_type_contract | no | none; closed seven-field JSON schema in compaction-summary.md:59-75 unchanged |
| scope.test_surface | existing | internal/mcp/compaction_summary_test.go:32,155, internal/mcp/compaction_summary_sandwich_test.go:12, internal/werk/compaction_lossless_test.go:131-163 |
| complexity.reuse_points | confirmed | existing want-list assertion loops in compaction_summary_test.go:146-162 and compaction_lossless_test.go:141-156 extend directly |
| complexity.side_effect_risk | low | prompt prose growth only; fold budget measures len(SystemPrompt) and the rendered prompt dynamically at wsagent/compaction_fold_driver_test.go:48-50 |
| risk.correctness | low | string-literal edits; closing anchor must keep its trailing newline and avoid the transcript close tag per 8be16f3ea5 |
| risk.fit | low | mirrors the existing English sentence at compaction-summary.md:17 and summary_input.go:68 with downstream-neutral wording |
| risk.test | moderate | exact old sentence pinned in both packaged and source samples at compaction_summary_test.go:32,155; manifest SHA guard TestShippedManifestUpToDate must be regenerated together |
| risk.security_or_contract | low | T0 per (7824); no MCP tool, argument, config key, or checkpoint schema change |

## Phases

### Phase 1: Strengthen English-body and verbatim-user-input rules across pooled and Werk compaction prompts

**Implementation:**
1. Update `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:17` so the system prompt explicitly requires every summary body field to be written strictly in English regardless of transcript language, permitting non-English text only for short exact quotes of the user's verbatim input per `(7826)`.
2. Update the closing user-prompt tail in `agents-plugin-tool/internal/wscompact/summary_input.go:68` to mirror the same mandatory English-body rule and verbatim user-input exception, keeping the anchor invariants from 8be16f3ea5 (no transcript close tag, trailing newline, key list from `ProseFields()`), confirmed by `TestCompactionSummarySandwichAnchorMatchesSchemaKeys`.
3. Update `proseInstructions(lead bool)` in `agents-plugin-tool/internal/werk/compaction.go:320-340` to include the same mandatory English-body rule and verbatim user-input exception, placed next to the "Write detailed, thorough continuity prose..." sentence and free of the `werk/compaction_lossless_test.go` banned tokens (`briefly`, `2,048`, `2048`, `32,768`, `32768`).
4. Regenerate the shipped resource manifest and embedded package assets from the repo root:
   ```bash
   python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest
   ```
   Verify `agents-plugin-wsflow/rsrc/manifest.json` updates cleanly and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exits 0.
5. Update and extend regression tests:
   - `agents-plugin-tool/internal/mcp/compaction_summary_test.go:32,155`: assert the strengthened English-body and verbatim-user-input exception wording on both `ws` and `wsflow` loaded `SystemPrompt`s.
   - `agents-plugin-tool/internal/mcp/compaction_summary_sandwich_test.go` (and/or `agents-plugin-tool/internal/wscompact/` tests): assert `wscompact.SummaryInput` closing anchor includes the mandatory English-body and verbatim-user-input wording.
   - `agents-plugin-tool/internal/werk/compaction_lossless_test.go:133-161`: assert `proseInstructions(true)` and `proseInstructions(false)` include the mandatory English-body and verbatim-user-input wording.
6. Quickly inspect the `PureOneShot` ephemeral launch paths for Claude/Codex/AGY/Pi-RPC to confirm no `workflow.lang` / `<ws-ambient>` reminder is injected into compaction summarizer turns, and record the evidence in `### Result`.

**Verification:**
- Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- Run `go test -race ./internal/wsrsrc/... ./internal/wscompact/... ./internal/werk/...` and targeted `go test -race ./internal/mcp -run 'TestCompactionSummary'` plus `./internal/wsagent -run 'TestSummaryFold|TestFoldPool|TestExternalSummaryPrompt|TestWerkSummaryHint'` via `exec.locked` in `agents-plugin-tool/` (the earlier `TestCompactionFold|TestWorkflowModeShipped` filter matched no test in `internal/wsagent`).
- Run `pytest agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` (or repo Python test runner) to verify bundle contract parity.
- Confirm `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` passes cleanly (both guards live in `agents-plugin-tool/internal/wstestutil/`).

### Result (1e4ef75b37) - 2026-12-25

**Landed** (`4d954f2fcc..1e4ef75b37`):
- `42f40e1e38`: added the mandatory English-body rule, with an exception limited to short exact quotes of the user's verbatim input embedded in otherwise-English prose ((7826)), to `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:17-21` (the pooled system prompt, in a slightly longer form that also says to render longer non-English passages in English), to `summaryClosingAnchor` in `agents-plugin-tool/internal/wscompact/summary_input.go:68`, and to `proseInstructions` in `agents-plugin-tool/internal/werk/compaction.go:336`. The anchor invariants from 8be16f3ea5 still hold: no transcript close tag, a trailing newline, and keys taken from `ProseFields()`. `agents-plugin-wsflow/rsrc/manifest.json` was regenerated with `--regen-manifest`.
- `1e4ef75b37`: the tests now check fixed strings for the new rule on the loaded `ws`/`wsflow` SystemPrompts and the packaged/source md (`internal/mcp/compaction_summary_test.go`, whitespace-normalized fragments), on the closing anchor in both hint modes (`internal/mcp/compaction_summary_sandwich_test.go`, full sentence), and on lead and worker `proseInstructions` (`internal/werk/compaction_lossless_test.go`).

**Werk path correction:** the review found that `proseInstructions` has no production caller; its only caller is `TestProseInstructionsDetailedContinuity`. Live Werk compaction goes through `werk.Config.SummarizeCompaction` -> `wsagent/werk_loop.go:280` -> `conv.werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:65`) -> `runSummaryFold`, which uses the pooled `compaction-summary.md` stage and `wscompact.SummaryInput`. The Werk path therefore gets the rule from the two pooled surfaces. The Background claim that Werk had no language instruction at runtime does not hold: the `proseInstructions` edit keeps the dead builder consistent but does not change runtime behavior. Possible follow-up: delete `proseInstructions` or wire it into the Werk path.

**Ambient isolation check (step 6):** no leak found. `EphemeralPool.startSlot` (`wsagent/ephemeral_pool_start.go:215-222`) builds a `StartSpec` with `Ephemeral: true`, read-only permission, a scratch cwd, and no session key. `<ws-ambient>`/`workflow.lang` text is added only to hosted conversation turns, through `conv.appendAmbient` (`account_slots_conversations.go:528`, `unanswered_continuation.go:58`). Each ephemeral launcher also cuts off ws MCP and hooks. Claude runs with `--setting-sources "" --strict-mcp-config --tools ""` (`claude.go:360-379`). Codex disables the ws/wsflow MCP servers, apps, and plugins (`codex.go:175,434-440`). ACP sends `mcpServers: []` (`acp_process.go:197`). Pi-RPC sends no MCP frame or bridge (`pirpc_process.go:116,136`).

**Known limitation:** sticky fields that the reply omits keep their `prior_summary` value, so Korean text already stored in existing checkpoints stays until a later window rewrites those fields.

**Verification:** `go test -race -count=1 ./internal/wsrsrc/... ./internal/wscompact/... ./internal/werk/...` ok; `go test -race ./internal/mcp -run TestCompactionSummary` ok; `go test -race ./internal/wsagent -run 'TestSummaryFold|TestFoldPool|TestExternalSummaryPrompt|TestWerkSummaryHint'` ok; `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` ok (0 warnings); `generate-package-assets.py --check` rc=0; `python3 -m unittest` `test_wsflow_skill_bundle` (14 OK) and `test_shipped_surfaces_downstream_neutral` (11 OK).

**Review:** full scope (lead-selected), 4 `:large` lenses (correctness, fit, test, performance) over `4d954f2fcc..1e4ef75b37`, all clean with no Critical/Important findings; Minor findings were recorded above or deferred.

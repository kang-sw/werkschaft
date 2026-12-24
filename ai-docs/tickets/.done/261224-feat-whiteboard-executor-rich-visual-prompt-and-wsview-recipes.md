---
title: 화이트보드 전담 실행기 리치 시각화 프롬프트·ws:view 레시피 보강 및 다이제스트 동기화
related:
  261216-feat-whiteboard-sidecar-agent: extends executor presentation contract and prompt digest
  261220-bug-wb-sidecar-compact-tool-and-lead-parity-compaction: preserves sidecar compaction and tool-surface parity

sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 53b99b4892af940f
sage-review-completeness-reviewed: 53b99b4892af940f
completed: 2026-12-25
---

# Whiteboard Executor Rich Visual Presentation Prompt, `ws-view` Recipes, and Prompt Digest Sync

## Background

Dogfooding on the persistent live `state` panel exposed two coupled presentation failures:

1. **Unbounded live-state panel bloat and unreadable prose:** Live `state` panels accumulated across repeated incremental updates into multi-kilobyte bullet walls filled with stacked parentheticals, raw commit hashes, internal ticket stems, and already-completed history. Neither `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` nor `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` states a human-scannability rule, a live-state snapshot rewrite/pruning rule, or guidance to fold deep provenance into `<v:deep>` (only `<wb:reply>` is capped at 1–2 short sentences at `whiteboard-executor.md:30` and `whiteboard.md:62-64`).
2. **Severe under-use of shipped `<ws:view>` layouts and Vega-Lite charts:** Even though `agents-plugin-tool/frontend/src/ws-view/compiler-tags.ts` and `agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go` already ship 25 `v:*` components including `v:article`, `v:beat`, `v:metric`, `v:compare`, `v:steps`, `v:tabs`, `v:deep`, `v:mermaid`, and full Vega-Lite `v:chart`, the executor rarely uses them because (per (7530), new recipes land in a separate sidecar-only `ws-view-recipes.md`, not `ws-view.md`):
   - `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (54 lines, 4,499 B) is only a terse tag schema with **zero** concrete Vega-Lite chart JSON examples (only generic `{Vega-Lite JSON}`/`data.values` wording at `ws-view.md:46-47`) and zero layout recipes, and omits `v:trigger`'s supported `variant` attribute (`ws_view_lint.go:31,327-330`).
   - `whiteboard-executor.md:45` carries only defensive sparse-data wording (`Sparse data: brief prose/table, no invented values/forced diagrams`) with no visual-first selection policy mapping data/content shapes to `<ws:view>` components.
   - `agents-plugin-tool/internal/mcp/whiteboard_prompt_digest.go:16-17` hashes only `whiteboard-executor/whiteboard-executor.md` and `whiteboard/whiteboard.md` — omitting `ws-view.md` — so updating visual conventions or recipes does not trigger running sidecar executor refresh.

Because `whiteboard-executor` is a dedicated persistent presentation sidecar (zero lead-context token overhead, 23,388 B total raw prompt stack today: `whiteboard-executor.md` 6,765 B + `whiteboard.md` 12,124 B + `ws-view.md` 4,499 B), it can carry rich visual-editorial guidance and concrete `<ws:view>` / Vega-Lite recipes while lead-facing and shared playbooks stay strictly minimal and telegraphic. Exception: `ws-view.md` itself is not executor-only — `agents-plugin-tool/internal/wsagent/runner_instructions.go:193-198` appends its full text to hosted lead `instructions.md` when `!rec.BoardSidecarEnabled && rec.WhiteboardOnly && rec.CompanionRole == ""` (pinned by `companion_lead_instructions_test.go:102-108`, `wantFull = 1`), so recipe growth in that file would reach whiteboard-only non-sidecar lead system prompts; (7530) therefore places recipes in a separate sidecar-only convention.

## Decisions

- **(7492) [confirmed, Owner]:** Fix live-state panel readability and pruning through shipped prompt contract updates and prompt tests, keeping prose additions to lead-side (`agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`) and shared compressed playbooks (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`) strictly minimal and faithful to their existing telegraphic compressed style.
  - *Rejected:* Adding runtime prose-density lint advisories inside `whiteboard.update`; relying on lead authoring habits without updating shipped prompts.
- **(7494) [confirmed, Owner]:** Upgrade `whiteboard-executor` as a dedicated presentation specialist by enriching `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (visual-first editorial policy, human-scannability and anti-clutter discipline, live-state snapshot rewrite/pruning, `<v:deep>` evidence folding) and expanding `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` with real Vega-Lite chart and `<ws:view>` layout recipes (an explicit specialist-sidecar exception to `ai-docs/manuals/skill-authoring.md:91`'s single-example cap, incurring zero lead-context tokens). Include `ws-view.md` in `whiteboard_prompt_digest.go` so running executors refresh when recipes change, and document `v:trigger`'s existing `variant` attribute in `ws-view.md`. Keep lead-side `whiteboard-execute.md` and shared `whiteboard.md` edits to 1–2 minimal telegraphic clauses.
  - *Rejected:* Restricting the specialist executor and `ws-view` convention to a single example; adding server-side `whiteboard.update` prose-density warnings.
- **(7495) [confirmed, Owner]:** Adopt an active data- and structure-driven visualization posture with strict real-data integrity:
  - Numeric trends, before/after benchmarks, canary metrics, and quantitative comparisons default to `v:chart` (Vega-Lite JSON with inline `data.values`) paired with `v:metric` tiles.
  - Architectures, lifecycles, state transitions, and sequences default to `v:mermaid`.
  - Trade-offs and option matrices use `v:compare` or `v:tabs`; ordered procedures use `v:steps`/`v:step`.
  - Deep provenance (raw commit hashes, internal ticket stems, long `path:line` citation lists, extended rationale) folds into `<v:deep>` so primary panels stay clean, scannable prose free of stacked parentheticals and omnibus bullet walls.
  - Real-data invariant: never fabricate values, placeholder metrics, or force charts/diagrams onto plain non-numeric text; plain prose/compact tables remain the honest fallback when data is genuinely sparse.
  - *Rejected:* Forcing full `v:article`+`v:beat` wrappers onto every panel including tiny notes; limiting chart/diagram guidance exclusively to canary/benchmark/architecture panels.
- **(7530) [confirmed, policy, lead under standing settlement autonomy]:** Put the new `<ws:view>` / Vega-Lite recipes in a separate recipes-only embedded convention `agents-plugin-tool/internal/wsdoc/conventions/ws-view-recipes.md` (auto-embedded by `//go:embed conventions/*.md`, `conventions.go:11-12`; add `"ws-view-recipes"` to `conventionCanonicalNames`, `conventions.go:14-18`). `ws-view.md` keeps the tag schema plus the (7533) `variant` doc, with zero duplicated recipe text and no recipe pointer, so whiteboard-only non-sidecar lead `instructions.md` (`runner_instructions.go:193-198`) gains nothing beyond (7533). `playbook_tools.go:313-320` appends `ws-view-recipes` after `ws-view` only when `sidecarLive`; non-sidecar leads may still read it on demand via `convention.read(name: "ws-view-recipes")`. The `skill-authoring.md:91` specialist exception applies to `ws-view-recipes.md` only. This refines only where (7494)'s recipes live (its "expanding `ws-view.md` with ... recipes" and digest clauses are delivered by `ws-view-recipes.md` plus (7531)) to preserve (7494)'s zero-lead-token premise; (7494) is not reopened, and no recipe text goes into `ws-view.md`.
  - *Rejected:* (a) recipes in `ws-view.md`, which grows whiteboard-only non-sidecar lead system prompts every turn and breaks the zero-lead-token premise of (7494); (b) an executor-only marked section of `ws-view.md` stripped by `runner_instructions.go`, which needs a strip parser in `wsagent`; a duplicated executor-only copy of the schema (two-copy drift).
- **(7531) [confirmed, technical, auto-confirmed; knock-on of (7530) per lead digest]:** Add both embedded conventions, `ws-view.md` then `ws-view-recipes.md` (`wsdoc.ReadConvention`, the same embedded bytes `playbook_tools.go:313-320` appends; `wsdoc` reads only its embed, `conventions.go:27-43`), as framed third and fourth inputs in `whiteboard_prompt_digest.go`, so schema and recipe changes both refresh live executors. Update the framing header/count and `whiteboard_prompt_digest_test.go`. The test seam takes the convention bytes as injectable inputs beside the existing `fs.FS`, framed under the fixed synthetic path labels `conventions/ws-view.md` and `conventions/ws-view-recipes.md` (labels are hashed, so the independent oracle `expectedPromptBase`, `whiteboard_prompt_digest_test.go:33-45`, must encode the same labels and `files:4`). A convention read failure flows through the existing `boardSidecarPromptSnapshotFrom` empty-base path (logged, fail-open dispatch), never a separate path, with no silent fallback, per (6211). `mcp` already imports `wsdoc` (`playbook_tools.go:3-7`), so no import cycle. This supersedes the two-resource scope of prior decision (6210) in `261220-feat-sidecar-prompt-digest-auto-respawn`, as Owner-confirmed by (7494); the framing, fixed order, and once-prepared snapshot rules of (6210)/(6211) stay intact. The changed digest triggers a one-time fresh-child replacement of live sidecar executors after upgrade, which is the intended refresh path.
  - *Rejected:* Leaving either convention outside the digest (running executors keep stale syntax or recipes); hashing the full rendered playbook (unstable caller inputs, rejected in (6210)).
- **(7532) [confirmed, technical, auto-confirmed]:** Leave `agents-plugin-wsflow/rsrc/lead-workflow-manual/explanations.md` untouched; restrict lead-side edits to minimal telegraphic clauses in `whiteboard-execute.md` and `whiteboard.md`. `whiteboard_text.go:84-90` (`executeLeadTemplate`) already rewrites the `explanations.md:4` sentence when sidecar mode is active.
  - *Rejected:* Editing `explanations.md` (risks the sidecar rewrite match and the lead-prompt shrink invariant).
- **(7533) [confirmed, technical, auto-confirmed]:** Document `v:trigger`'s existing `variant` attribute alongside `ws-set`, `ws-toggle`, and `active-when` at `ws-view.md:25-28`, without changing lint logic: `ws_view_lint.go:20-34` (`variant` at `:31`) and `:327-330` already accept all four attributes.
  - *Rejected:* Modifying `ws_view_lint.go`.
- **(7534) [confirmed, technical, auto-confirmed; source retargeted by (7530)]:** Place the test that lints every `<ws:view>` recipe snippet in `ws-view-recipes.md` inside package `wswhiteboard` (for example in `ws_view_lint_test.go`, reading `wsdoc.ReadConvention("ws-view-recipes")` and calling the unexported `viewSchemaWarnings`, `ws_view_lint.go:75-98`). Because `viewSchemaWarnings` lints only parsed `<ws:view>` blocks and fenced content stays literal (`ws-view.md:3`), linting the whole document would pass vacuously: the test extracts each recipe fence body (identified by one fixed fence info string, for example `xml recipe`, shared by the convention and the test) and lints it individually, and asserts it found at least the three required recipes. Recipes carry no placeholder syntax such as the schema fences' `state?=` / `cols?="1:1"` (`ws-view.md:7-30,34-41`). `wswhiteboard` does not import `wsdoc` today and `wsdoc` imports only the standard library, so the test import is acyclic. `ws_view_convention_test.go` keeps the substring/vocabulary assertions.
  - *Rejected:* Exporting a new lint API from `wswhiteboard` just for a `wsdoc` test; asserting lint cleanliness from `wsdoc` without access to the checker.
- **Compatibility Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`): modifies only shipped markdown prompt resources (`agents-plugin-wsflow/rsrc/` + `manifest.json`), embedded convention text (`agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` plus the new additive `ws-view-recipes.md` name readable through the existing `convention.read` argument, no schema change), the sidecar-only playbook append in `playbook_tools.go`, and the local runtime sidecar digest (`agents-plugin-tool/internal/mcp/whiteboard_prompt_digest.go`). No MCP tool schema, wire/hello negotiation, config key, or on-disk whiteboard store shape changes; old and new binaries read and write identical whiteboard entries seamlessly.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — every shipped prompt and convention line must be strictly downstream-first; zero repository-local terms, ticket stems, decision IDs, or project-specific names.
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-tool/internal/wsdoc/conventions/`) — preserve telegraphic compression on lead-side (`whiteboard-execute.md`) and shared (`whiteboard.md`) playbooks (`:66-68`); multi-recipe examples in the sidecar-only `ws-view-recipes.md` are an explicit specialist-sidecar exception to `:91` (per (7530)); `ws-view.md` stays a terse schema.
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`) — edit canonical `agents-plugin-wsflow/rsrc/` directly; regenerate `agents-plugin-wsflow/rsrc/manifest.json` from `agents-plugin-tool/` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest` (`wsflow-mirroring.md:79-86`) and verify package asset sync via `python3 scripts/generate-package-assets.py --check` (from `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`) — keep the sidecar prompt digest deterministic and once-prepared (`sync.OnceValue`, `whiteboard_prompt_digest.go:50-57`); any input read failure yields the unavailable (empty) digest with no silent fallback to different bytes (`whiteboard_prompt_digest_test.go:117-203`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — keep all changes strictly T0 transparent.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`) — `whiteboard_prompt_digest.go` must retain single-read initialization (`sync.OnceValue`), with no per-call disk I/O.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — any new or modified Go tests follow unified wait criteria (no raw sleeps/timers).
- **Sidecar prompt contract invariants (`agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go`):**
  - `checkSidecarText` (`:18-43`) forbids `wb:`, raw `whiteboard.update`/`whiteboard.query` (and underscore variants), raw `<ws:view`, `Whiteboard XML Quick-Card`, and `lineDiscussionNoCounter` in lead-facing sidecar renders, and enforces exactly one 342-byte citation line with six `<ws:wref ` entries.
  - `TestWhiteboardSidecarLeadPrompts` (`:60`, guide checks `:163-184`) requires exactly 12 `\n- ` rules in the sidecar `## Whiteboard` guide and fails when `len(after) >= len(before)` — the sidecar-mode lead prompt must stay strictly smaller than the non-sidecar prompt. Add the `whiteboard-execute.md` clause inside the existing rule (no new bullet) and keep it short enough to preserve the shrink margin.
  - `TestWhiteboardSidecarPlaybooks` (`:207`, render loop `:237-250`) asserts rendered playbooks pass `checkSidecarText` and carry execute guidance; `TestWhiteboardSidecarExecutorPromptContract` (`:409`, stale strings `:459-462`, `:480-483`) asserts required executor phrases and rejects stale prompt strings.
  - `agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go:8-50` asserts current `<ws:view>` vocabulary (`:14-39`) and rejects `height="430"`, four-space-indented `flowchart LR`, and any `depth-lock` in the convention body (`:40-45`); extend the same guards to `ws-view-recipes.md`; every new recipe must avoid those strings and pass `<ws:view>` lint (`viewSchemaWarnings`) with zero warnings.
  - `agents-plugin-tool/internal/wsagent/whiteboard_only_test.go:1165` forbids `# Interactive views` inside lead ambient blocks.
- **Scope exclusions:**
  - Do not flip `whiteboard_sidecar` default ON/OFF in this ticket (tracked separately under session UI/config policy).
  - Do not add server-side prose-density lint errors/advisories to `whiteboard.update`.
  - Do not add recipe text or a recipe pointer to `ws-view.md` or any lead-facing prompt; `runner_instructions.go:193-198` behavior stays unchanged (per (7530)).
  - Do not touch frontend `<ws:view>` compiler/renderer code (`agents-plugin-tool/frontend/src/ws-view/`) or `ws_view_lint.go` behavior.

## Prior Decisions

- 261220-feat-sidecar-prompt-digest-auto-respawn (2026-12-20, Decisions): "(6210) Fingerprint the exact two canonical base-resource byte strings named by (6198), in fixed path order with a versioned, unambiguous path/length/content frame before SHA-256." — bearing: contradiction-candidate
- 261220-feat-sidecar-prompt-digest-auto-respawn (2026-12-20, Decisions): "(6211) ... If no valid snapshot is prepared, expose an unavailable digest and use the confirmed fail-open dispatch behavior; never fall back silently to different embedded bytes." — bearing: constrains
- 760c283e43 (2026-12-20, commit): "Why a process sync.OnceValue snapshot captured in NewServerWithOptions: that constructor also builds per-connection and render-helper servers, so per-server preparation would re-read resources" — bearing: constrains
- 521f107017 (2026-12-20, commit): "T0 prompt/manifest/prompt-test only; zero Go runtime/schema/UI/DB changes. Shared panel-granularity rule lives outside lead-only blocks" — bearing: supports
- 8e254d8d1c (2026-12-23, commit): "Both lead guidance variants reserve replacement for executor failures and omit the field when unsupported." — bearing: constrains
- d25d7c188b (2026-12-15, commit): "docs(ws-view): add <v:chart> to compact convention and agent prompts" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | whiteboard-executor.md, whiteboard.md, whiteboard-execute.md, manifest.json, ws-view.md, new ws-view-recipes.md, conventions.go, playbook_tools.go, whiteboard_prompt_digest.go, plus existing tests in internal/mcp, internal/wsdoc, internal/wswhiteboard, internal/wsagent |
| scope.surface | cross-module | agents-plugin-wsflow/rsrc shipped prompts, internal/wsdoc embedded conventions, internal/mcp playbook append and digest, internal/wswhiteboard lint test; no MCP schema change |
| scope.new_public_symbol | yes | new convention.read name ws-view-recipes (conventionCanonicalNames) per (7530); digest seam and recipe-lint test stay package-internal |
| scope.new_type_contract | no | wsagent.BoardSidecarPromptBase string type reused unchanged |
| scope.test_surface | existing | whiteboard_prompt_digest_test.go, whiteboard_sidecar_prompt_test.go, whiteboard_sidecar_test.go, ws_view_convention_test.go, ws_view_lint_test.go, companion_lead_instructions_test.go |
| complexity.reuse_points | confirmed | wsdoc.ReadConvention conventions.go:27-43; viewSchemaWarnings ws_view_lint.go:75-82; boardSidecarPromptBaseFromFS whiteboard_prompt_digest.go:19-37 |
| complexity.side_effect_risk | moderate | digest change replaces every live sidecar executor once after upgrade; prompt text changes reach all downstream sidecar output |
| risk.correctness | moderate | digest seam gains two convention inputs; sidecar-only append must not leak into lead renders; every recipe must lint clean and use real data only |
| risk.fit | moderate | lead prompt must stay telegraphic and shrink-invariant; shipped-surface-boundary forbids repo-local terms in recipes |
| risk.test | moderate | whiteboard_sidecar_prompt_test.go:182-184 shrink margin, exact 12-rule count, 342-byte citation line; new recipe-lint loop |
| risk.security_or_contract | low | T0: no tool schema, hello, config, or store change; additive convention name only; v:chart recipes use inline data.values only, no data.url |

## Phases

### Phase 1: Enrich `whiteboard-executor` Visual/Readability Policy, Add Sidecar-Only `ws-view-recipes.md`, and Include Both `<ws:view>` Conventions in Prompt Digest

1. **Minimal telegraphic lead & shared updates (per `(7492)` and `(7494)`):**
   - `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (`:6`, the presentation-hints/intents rule): extend that existing bullet with a compact clause instructing leads to pass structured facts, real metrics/comparisons, and presentation hints rather than prose walls, and to let the executor rewrite/prune live state panels cleanly into current snapshots instead of appending incremental history. Add no new bullet (exact 12-rule count) and keep the sidecar lead prompt strictly smaller than the non-sidecar prompt (`whiteboard_sidecar_prompt_test.go:182-184`).
   - `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (`:79-80`): add one crisp telegraphic clause for live-state panel updates — rewrite/prune completed or superseded entries so a live state board remains a compact current snapshot rather than an append-only log.
2. **Dedicated `whiteboard-executor` specialist visual & readability authoring rules (per `(7494)` and `(7495)`):**
   - Expand `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (`:43-48` presentation section) with concrete, specialist-grade editorial guidance:
     - **Human-scannability & anti-bloat discipline:** Write plain, direct user-language prose; forbid omnibus multi-clause bullets, stacked parenthetical chains, and inline dumps of raw commit hashes, internal ticket stems, or long `path:line` lists. Keep primary panel bodies compact and scannable; fold raw hashes, line citations, and deep provenance into `<v:deep>` blocks.
     - **Live-state panel snapshot & pruning rule:** When updating a live `state` panel, rewrite or prune completed/superseded items rather than appending onto existing bullets so the live board stays a tight current-state snapshot (using full panel replacement or pruning `<wb:change>` edits whenever stale items accumulate).
     - **Active visual-first mapping (real data only):** Replace the overly defensive sparse-data wording (`:45`) with an explicit component selection table/rule:
       - Quantitative metrics / status KPIs -> `v:metric` (inside `v:grid` or `v:row`)
       - Numeric comparisons, trends, before/after benchmarks, canary series -> `v:chart` (Vega-Lite JSON with inline `data.values`) paired with `v:metric`
       - Architecture, flows, state machines, sequences -> `v:mermaid`
       - Trade-offs / option evaluations -> `v:compare` or `v:tabs`
       - Sequential workflows / rollout phases -> `v:steps`/`v:step`
       - Deep evidence, hashes, citations, raw technical details -> `v:deep`
       - Real-data invariant: never fabricate numbers or force charts/diagrams when no real quantitative or structural data exists; use compact prose or a short Markdown table honestly when data is sparse.
3. **`v:trigger` docs fix (`ws-view.md`) and sidecar-only recipes convention (`ws-view-recipes.md`, per (7530)):**
   - In `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`, document `variant` alongside `ws-set`, `ws-toggle`, `active-when` on `v:trigger` (`ws-view.md:25-28`, matching `ws_view_lint.go:31,327-330`); add nothing else.
   - Create `agents-plugin-tool/internal/wsdoc/conventions/ws-view-recipes.md` and register `"ws-view-recipes"` in `conventionCanonicalNames` (`conventions.go:14-18`). In `playbook_tools.go:313-320`, append `wsdoc.ReadConvention("ws-view-recipes")` after `ws-view` only when `sidecarLive` (same error handling as the existing append).
   - In `ws-view-recipes.md`, add concise, lint-clean, copy-adaptable recipes (fixed fence info string per (7534)) covering:
     - Vega-Lite `v:chart` horizontal/vertical bar comparison (inline `data.values`, valid `$schema`/encoding, no `data.url`, no `<ws:wref>` inside JSON)
     - Vega-Lite `v:chart` line+point / multi-series trend (inline `data.values`)
     - Compact KPI + comparison + collapsible evidence layout (`v:grid` + `v:metric` + `v:compare` or `v:tabs` + `v:deep`)
   - Ensure every added recipe obeys `ws_view_convention_test.go:40-45` (no `height="430"`, no four-space-indented `flowchart LR`, no `depth-lock`) and passes `wswhiteboard` `<ws:view>` lint (`viewSchemaWarnings`) with zero warnings. Recipes stay downstream-generic (no repository-local names).
4. **Prompt digest sync (`agents-plugin-tool/internal/mcp/whiteboard_prompt_digest.go`):**
   - Per (7531), include embedded `ws-view.md` and `ws-view-recipes.md` as framed third and fourth inputs in the digest hash (deterministic order after the two resources, explicit path + length framing with updated header/count, unavailable digest on any read error with no silent fallback, single-init via `sync.OnceValue`). Make the convention bytes injectable in the test seam beside the existing `fs.FS`.
   - Update `agents-plugin-tool/internal/mcp/whiteboard_prompt_digest_test.go` to cover the 4-input framing, determinism, mutation sensitivity when either convention's content changes, and the convention-read failure path (unavailable digest).
5. **Manifest regeneration & verification tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`, from `agents-plugin-tool/`).
   - Extend `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go`, `agents-plugin-tool/internal/mcp/whiteboard_sidecar_test.go`, `agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go`, `agents-plugin-tool/internal/wsagent/companion_lead_instructions_test.go`, and (per (7534)) `agents-plugin-tool/internal/wswhiteboard/ws_view_lint_test.go` to assert:
     - Executor prompt contains the visual-first component guidance, live-state pruning rule, `<v:deep>` evidence-folding rule, and real-data-only invariant while preserving existing required strings and `checkSidecarText` compliance.
     - `ws-view.md` documents `v:trigger` `variant`; `ws-view-recipes.md` resolves via `ReadConvention("ws-view-recipes")` and `"ws-view-recipes.md"`, contains the Vega-Lite chart recipes, and obeys the `:40-45` forbidden-string guards (`ws_view_convention_test.go`); every recipe fence in `ws-view-recipes.md` passes `viewSchemaWarnings` with zero warnings, at least three found (`wswhiteboard` test per (7534)).
     - Rendered `whiteboard` playbook on the executor-caller path contains both `ws-view` and `ws-view-recipes` text (`whiteboard_sidecar_test.go:87,168`, which already compares against `wsdoc.ReadConvention("ws-view")`); `whiteboard_playbook_test.go`'s fixture reads as a lead with `sidecarLive` false (`playbook_tools.go:261-268`) and must not contain recipe text.
     - Whiteboard-only non-sidecar hosted lead `instructions.md` still contains `ws-view` exactly once and no `ws-view-recipes` text (`TestLeadViewSyntaxInstructions`, `companion_lead_instructions_test.go:82,102-108`).
   - Run from `agents-plugin-tool/`:
     - `go test ./internal/wsrsrc`
     - `go test ./internal/wsdoc ./internal/wswhiteboard`
     - `go test ./internal/mcp -run 'TestWhiteboard|TestBoardSidecar'` (digest tests are named `TestBoardSidecarPromptDigest...`; no `TestSidecar`/`TestPromptDigest` prefixes exist)
     - `go test ./internal/wsagent -run 'TestWhiteboard|TestLeadViewSyntaxInstructions'`
     - `python3 scripts/generate-package-assets.py --check`
   - **Done when:** all commands above pass; the executor prompt, `whiteboard.md`, and `whiteboard-execute.md` carry the step 1–2 rules within the lead-side invariants; the recipe-lint test lints at least three extracted `ws-view-recipes.md` recipes with zero warnings; recipes reach only the sidecar executor's `whiteboard` playbook, never lead renders or instructions; and the digest changes when either convention's bytes change.

### Result (e2b7c7c7b7) - 2026-12-25

Landed on `impl/develop/cupid-decay-gully` (`b9de681ab4..e2b7c7c7b7`):

- `3dce2cca9b` — Prompt contract updates. `whiteboard-executor.md` Authoring adds a visual-first mapping rule. It maps KPIs to `v:metric`, numeric comparisons and trends to `v:chart` with `v:metric`, structure to `v:mermaid`, trade-offs to `v:compare`/`v:tabs`, procedures to `v:steps`, and evidence to `v:deep`. It also adds a real-data-only fallback, a human-scannable/anti-bloat rule with `<v:deep>` provenance folding, and a live-state snapshot/pruning rule. The defensive `Sparse data:` sentence was replaced. `whiteboard.md` Panel granularity gains one live-state snapshot clause. `whiteboard-execute.md` gains one sentence inside the existing presentation-hints bullet, adding no new bullet. `ws-view.md` documents `v:trigger` `variant` (`primary|pill`) only. `manifest.json` was regenerated.
- `9ac700345e` — New sidecar-only convention `ws-view-recipes.md`, registered in `conventionCanonicalNames`. It has three `xml recipe` fences: a bar comparison with `v:metric`, a multi-series line trend, and a KPI + `v:compare` + `v:deep` layout. `playbook_tools.go` appends it after `ws-view` only on the `sidecarLive` whiteboard path. The prompt digest is now `board-sidecar-prompt-digest-v2`. It frames four inputs (two rsrc files, then `conventions/ws-view.md` and `conventions/ws-view-recipes.md`) through an injected convention reader. A nil reader or any read error gives the empty base through the existing snapshot path, and `sync.OnceValue` is unchanged. Tests were extended in the digest, sidecar prompt, sidecar, and whiteboard playbook tests (`internal/mcp`), the wsdoc convention test, the wswhiteboard recipe lint test (≥3 recipes with zero warnings, plus a non-vacuity sentinel), and the wsagent companion lead instructions test (ws-view appears once, no recipe text).
- `e2b7c7c7b7` — Comment-only clarification of the executor-only recipe append, from the Fit review.

Verification (from `agents-plugin-tool/`):
- `go vet` on the mcp/wsdoc/wswhiteboard/wsagent packages: ok.
- Full `go test -count=1` of `wsdoc`, `wswhiteboard`, `wsrsrc` and `mcp`: ok.
- Full `wsagent`: two timing failures, `TestCollectionConversationReportsDeliveredTogether` and `TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff` (context deadline). Both pass 3/3 in isolation, and they are unrelated to this ticket: the only `wsagent` diff is one assertion in `companion_lead_instructions_test.go`.
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestCommonCodeHasNoHarnessNameBranch` and `generate-package-assets.py --check`: ok.
- The sidecar lead prompt is still about 16 KB smaller than the non-sidecar prompt on all five harnesses; the 12-rule count and 342-byte citation line hold.
- Full four-lens review at large tier (correctness, fit, test, performance) over `b9de681ab4..9ac700345e`: all clean, no escalation.

Decisions:
- Digest header bumped to v2. The ticket asked for an updated header and count, so the version marker changed with the input set.
- Recipe fence info string `xml recipe` is the shared contract between `ws-view-recipes.md` and `TestViewRecipesLintClean`.
- Lead clause placed as its own sentence after the verbatim-asserted ownership sentence, so the existing phrase assertion stays exact.

Deferred Minors (review, optional):
- Leak-guard sentinels (`xml recipe`, `# View recipes`) are duplicated across three tests and could go vacuous if renamed.
- The lead and shared live-state clauses are not pinned by phrase asserts.
- Mapping bullets use ASCII `->`, not `→`.

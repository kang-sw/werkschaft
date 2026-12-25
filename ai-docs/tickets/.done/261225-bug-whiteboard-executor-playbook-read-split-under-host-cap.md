---
title: 보드 전용 whiteboard-executor의 playbook.read("whiteboard") 16KB 호스트 잘림(spill 불가) 해소를 위한 뷰 문서 분리 및 크기 상한 가드 (#376)
related:
  261225-bug-whiteboard-execute-zero-commit-failure-detection: also edits whiteboard-executor.md and its manifest.json hash; whichever lands second rebases and regenerates the manifest
  261224-feat-whiteboard-executor-rich-visual-prompt-and-wsview-recipes: predecessor that introduced the executor-only ws-view-recipes append and digest v2
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1bfad84d1abb382b
sage-review-completeness-reviewed: 1bfad84d1abb382b
completed: 2026-12-25
---

# Split whiteboard-views out of sidecar playbook.read("whiteboard") so board-only executors stay under host truncation limits (#376)

## Background

Dogfood incident `#376`: on post-compaction restore, a board-only
`whiteboard-executor` called `ws/playbook.read(name: "whiteboard")` and hit host
CLI MCP tool-result truncation (the host truncated mid-output and saved the
remainder to a spill file on disk). `whiteboard-executor` is deliberately
board-only (`no-repo-context: true`, no `fs.read` or native file-read tool;
`whiteboard-executor.md:3-7,23`, `wsagent/router_board.go:64-78`,
`wsagent/router_silent.go:524-543`), so it cannot read the spill file and loses
the tail of its own instructions (`ws-view` grammar and recipes).

Byte accounting on the `sidecarLive` append path (`readPlaybook` in
`agents-plugin-tool/internal/mcp/playbook_tools.go:203-341`, sidecar proof
`:257-272`, view append `:313-327`; `handlePlaybookRead` in
`server_dispatch_tickets_playbook.go:573-581`):

- `whiteboard.md` after frontmatter, namespace substitution, and sidecar
  lead-only removal: 7,376 B
- `+ command-syntax` (1,225 B): 8,602 B
- `+ trimmed ws-view` (4,613 B): 13,217 B
- `+ trimmed ws-view-recipes` (2,794 B): 16,013 B, i.e. **16,014 B** on the wire
  including the handler's trailing newline.

Host CLIs truncate MCP tool outputs around ~10 KB; the repo already documents
this at `server_tickets.go:514-518`, where `tickets.query` caps at 7,680 B to
avoid ~10 KB host truncation. A single 16,014 B response (core `whiteboard`
8,602 B + `ws-view` 4,613 B + `ws-view-recipes` 2,794 B) therefore guarantees
truncation for board-only executors.

## Decisions

Decision band `7720-7729`, `Last ID: 7726`. No Open Decision Queue: autonomous
dogfood bug fix inside the agreed board-only `whiteboard-executor` contract
(`pref.drain-first-and-dogfood-batch-triage` + Owner overnight landing directive
2026-12-25 02:26 KST).

- `(7720)` [auto-confirmed technical] Split `ws-view` + `ws-view-recipes` out of
  the live-sidecar `playbook.read("whiteboard")` into a dedicated readable
  playbook target `whiteboard-views` (Shape 2 over schema pagination).
  - Stop appending `ws-view` and `ws-view-recipes` inline inside `readPlaybook`
    (`mcp/playbook_tools.go:313-327`) for live board-sidecar executors, so
    `playbook.read(name: "whiteboard")` returns the core board grammar +
    command-syntax only (~8,602 B, under the ~10 KB host cap).
  - Register `whiteboard-views` as a readable `playbook.read` target returning
    trimmed `ws-view` + `ws-view-recipes` (~7,409 B, also under the cap) without
    adding any MCP tool argument or changing the `12_workflow_playbook.d.ts`
    schema.
  - Keep the recognized-sidecar lead substitution (`whiteboard-execute`,
    3,502 B) and ordinary non-sidecar lead `playbook.read("whiteboard")`
    behavior unchanged.
  - Who may read `whiteboard-views` is settled by `(7724)`; executor
    filesystem/tool authority is not widened.
- `(7721)` [auto-confirmed technical] Executor playbook update and automatic
  digest respawn.
  - Update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`
    (`:25`, plus the `:53` sentence that says the `whiteboard` playbook carries
    the view recipes after the view grammar) so after launch/compaction (or when authoring `<ws:view>` panels)
    the executor reads `playbook.read(name: "whiteboard")` for board commands
    and `playbook.read(name: "whiteboard-views")` for `<ws:view>` grammar and
    recipes: two small reads, each < 9 KB, instead of one 16 KB read.
  - Keep `whiteboard_prompt_digest.go` (`:17-26,80-88`) hashing
    `whiteboard-executor.md`, `whiteboard.md`, `ws-view`, and `ws-view-recipes`
    so any daemon upgrade rotates the prompt digest and replaces retained
    executors (`whiteboard_execute.go:511-514`) before continuation. The
    digest inputs are exactly these four (`whiteboard_prompt_digest.go:18,23-26`);
    `command-syntax` is not an input, so editing `whiteboard-executor.md` alone
    already rotates the digest. No digest code change is needed.
  - Keep `agents-plugin-wsflow` packaging parity per
    `ai-docs/manuals/wsflow-mirroring.md`: resources are edited in place
    (mirror generators retired, `:60-63`), and the
    `whiteboard-executor/whiteboard-executor.md` sha256 in
    `agents-plugin-wsflow/rsrc/manifest.json:91` must be regenerated
    (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`,
    `:70-78`). Keep downstream-first prose per `shipped-surface-boundary.md` and
    `skill-authoring.md`.
- `(7722)` [auto-confirmed technical] Size-budget regression guard test. Add a
  unit test in `agents-plugin-tool/internal/mcp` asserting that for a live
  board-sidecar executor, BOTH `playbook.read(name: "whiteboard")` and
  `playbook.read(name: "whiteboard-views")` render cleanly and stay strictly
  under a safe ceiling (`<= 9,600` B, safely below the ~10 KB host truncation
  threshold documented at `server_tickets.go:514-518`) so future playbook edits
  cannot silently reintroduce mid-output truncation.
- `(7723)` [auto-confirmed technical] Compatibility tier **T0 transparent**
  (`ai-docs/manuals/release-compatibility.md`).
  - Zero MCP schema change (`playbook.read` arguments `{ name, session_key? }`
    unchanged).
  - Same-daemon invariant: a board-sidecar executor is always launched and
    served by the same daemon, and `whiteboard_prompt_digest.go` replaces
    retained executors whenever the digest changes
    (`whiteboard_execute.go:511-514`). Old daemons run old
    `whiteboard-executor.md` against old inline `whiteboard`; new daemons run
    new `whiteboard-executor.md` against split `whiteboard` + `whiteboard-views`.
  - Add a new Scenario Sheet row in `ai-docs/manuals/release-compatibility.md`
    at the next free row number at implementation time. Re-check then and do
    not hardcode: at `6b9d71c225` the last row is `82b`
    (`release-compatibility.md:247`), and other `ready/` tickets also queue rows.
- `(7724)` [auto-confirmed technical] Serve `whiteboard-views` only under the
  same live board-sidecar proof that gates today's inline append, over serving
  it to any `playbook.read` caller. Reason: this keeps the recipes
  executor-only, as prior decision `(7530)` and commit `e2b7c7c7b7` require
  (recipes never reach lead renders), and adds no lead-visible playbook name.
  Non-sidecar callers can already read `convention.read("ws-view")` and
  `convention.read("ws-view-recipes")`.
  - Resolve the name inside `readPlaybook` before the rsrc loader, following
    the retired-stem early returns there (`playbook_tools.go:207-228`). The
    other option was a new `agents-plugin-wsflow/rsrc` stem, which would need
    manifest, mode, and kind registration and would also show up in
    `playbook.render` discovery.
  - The proof is `boardSidecarCaller(callerKey)` plus `boardSidecarFor`
    (`playbook_tools.go:261-267`; `whiteboard_sidecar.go:267-306`). It covers
    both the bound executor and the private board-router session
    (`whiteboard_sidecar.go:268-273`). Both run the `whiteboard-executor`
    playbook (`router_board.go:76`).
  - When the proof fails, refuse as `(7725)` specifies.
- `(7725)` [auto-confirmed technical; design review] When the `(7724)` proof
  fails, `playbook.read(name: "whiteboard-views")` returns a specific error,
  over falling through to the loader's generic not-found. The error states
  that `whiteboard-views` is served only to live board-sidecar executors, and
  points other callers to `convention.read("ws-view")` and
  `convention.read("ws-view-recipes")`. Reason: an executor that fails the
  proof (for example, a session-lookup race) has no `convention.read`, so it
  needs a diagnosable error. A generic not-found would be misleading. The
  refusal still fails closed and leaks no recipe text.
- `(7726)` [auto-confirmed technical; design review] The `(7722)` ceiling is
  fixed at `9,600` B. The core `whiteboard` read is ~8,602 B, which leaves
  ~1 KB of headroom for the `prefer_diagram` and log-emoji additions, the
  recommended-tier suffix, and the trailing newline. If the guard fails,
  trim or relocate content in `whiteboard.md`, `ws-view.md`, or
  `ws-view-recipes.md`, keeping the recipes executor-only per `(7530)`. Never
  raise the ceiling to make the guard pass.

Rejected alternatives:

- Granting `fs.read` or spill-directory access to `whiteboard-executor`: widens
  a deliberately strict board-only, no-file surface and still cannot reliably
  reach arbitrary host-CLI temp spill paths outside ws scratch.
- Adding optional `offset`/`max_bytes`/`section` pagination arguments to
  `playbook.read` (Shape 1): requires MCP schema generation, tool golden
  updates, and prompt fallback handling against older daemons that reject
  unknown arguments, while the problem is already eliminated by splitting the
  two 7-8 KB documents.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Recipes stay executor-only: no lead render, lead `instructions.md`, or
  non-sidecar `playbook.read` gains `ws-view-recipes` text (`(7530)`,
  `(7724)`; guarded by `wsagent/companion_lead_instructions_test.go:108`).
- No widening of `whiteboard-executor`'s tool allowlist
  (`router_silent.go:524-543`, `router_board.go:64-78`).
- Unified wait criteria (`testing.md`); `TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards` must pass with no new baseline rows.

## Prior Decisions

- 261224-feat-whiteboard-executor-rich-visual-prompt-and-wsview-recipes (2026-12-24, Decisions): "(7530) Put the new <ws:view> / Vega-Lite recipes in a separate recipes-only embedded convention agents-plugin-tool/internal/wsdoc/conventions/ws-view-recipes.md" — bearing: constrains
- 9ac700345e (2026-12-25, commit): "Governing: ticket 261224 decisions (7530)(7531)(7534); recipes reach only the sidecar executor whiteboard playbook, never lead renders/instructions." — bearing: constrains
- e2b7c7c7b7 (2026-12-25, commit): "the append block now also serves ws-view-recipes, which lead renders and lead instructions.md must never receive" — bearing: constrains
- 261224-feat-whiteboard-executor-rich-visual-prompt-and-wsview-recipes (2026-12-24, Decisions): "(7531) Add both embedded conventions ... as framed third and fourth inputs in whiteboard_prompt_digest.go, so schema and recipe changes both refresh live executors." — bearing: supports
- 9ac700345e (2026-12-25, commit): "Digest v2 hashes 4 inputs (2 resources + ws-view + ws-view-recipes under synthetic labels)" — bearing: supports
- 9fb20434db (2026-12-20, commit): "Preserved whiteboard-executor.md frontmatter, WorkflowLang/McpNamespace placeholders" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/playbook_tools.go, agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md, agents-plugin-wsflow/rsrc/manifest.json, ai-docs/manuals/release-compatibility.md, mcp tests |
| scope.surface | public-interface | new sidecar-only playbook.read name whiteboard-views and shipped executor prompt text; playbook.read schema unchanged (toolsot/12_workflow_playbook.d.ts:41-50) |
| scope.new_public_symbol | yes | playbook.read name whiteboard-views, gated to live board sidecars per (7724); no new Go export |
| scope.new_type_contract | no | none; arguments stay name and session_key |
| scope.test_surface | existing | whiteboard_sidecar_test.go:87-102 and :176-218 plus whiteboard_router_test.go:440-462 assert inline ws-view in the sidecar whiteboard read and must flip; size guard can live in the same package |
| complexity.reuse_points | confirmed | sidecarLive proof playbook_tools.go:261-267, wsdoc.ReadConvention ws-view and ws-view-recipes :317-326, retired-stem early returns :207-228 |
| complexity.side_effect_risk | moderate | every live executor and private board-router whiteboard read changes shape; digest rotation replaces retained executors on upgrade (whiteboard_execute.go:511-514) |
| risk.correctness | moderate | whiteboard-views gating must reuse the exact sidecarLive proof, including routerExplore sessions (whiteboard_sidecar.go:268-273), and the proof currently runs after the rsrc load |
| risk.fit | low | follows the existing in-readPlaybook name interception pattern and keeps recipes executor-only per (7530) |
| risk.test | moderate | three existing tests flip expectations; new byte-ceiling guard depends on knob variants such as prefer_diagram and log-emoji additions |
| risk.security_or_contract | moderate | executor authority must stay board-only (router_silent.go:524-543); recipe exposure must stay sidecar-only; T0 claim relies on same-daemon digest replacement |

## Phases

### Phase 1: Split `whiteboard-views` from sidecar `playbook.read("whiteboard")`, update executor playbook, add size-budget test and T0 compat row

- Stop appending `ws-view` + `ws-view-recipes` inline for live sidecar
  `playbook.read("whiteboard")` (`playbook_tools.go:313-327`). Serve
  `whiteboard-views` through `playbook.read` under the `(7724)` gate, and
  update the `:313-315` comment to match.
- Update `whiteboard-executor.md:25` and `:53`, and regenerate its
  `manifest.json:91` hash. Digest inputs need no change
  (`whiteboard_prompt_digest.go:18,23-26`).
- Update the existing inline-view assertions:
  `whiteboard_sidecar_test.go:87-102` (`TestWhiteboardExecuteNestedExplore`),
  `:176`, `:213-218` (`TestWhiteboardSidecarPreferDiagramUsesParent`), and
  `whiteboard_router_test.go:440-462` (`TestWhiteboardRouterDirect`
  private-router read). Move these assertions to the `whiteboard-views` read
  and assert that `whiteboard` no longer contains them.
- Add unit tests for both reads, the `(7725)` refusal for non-sidecar callers
  (ordinary lead and hosted sidecar-mode lead), digest rotation, preserved
  non-sidecar behavior, and the `<= 9,600`-byte host-truncation guard. The
  guard must cover reads with the `prefer_diagram` and log-emoji additions
  enabled. If the guard fails, trim content, never raise the ceiling
  (`(7726)`).
- Add the T0 Scenario Sheet row in `release-compatibility.md`.

Verification:

- `go test -race` on `agents-plugin-tool/internal/mcp` (via `exec.locked`),
  `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and
  `go test ./internal/wsrsrc` for manifest drift.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with no new
  baseline rows.
- Scenarios: board-sidecar `playbook.read("whiteboard")` returns core grammar +
  command-syntax (`<= 9,600` B, no `ws-view` inline);
  `playbook.read("whiteboard-views")` returns `ws-view` + `ws-view-recipes`
  (`<= 9,600` B) for live sidecars and the `(7725)` sidecar-only refusal otherwise; `whiteboard-executor` stays strictly board-only (no
  `fs.read`); prompt digest changes across the split so stale executors respawn
  cleanly.

### Result (7f05d47e56) - 2026-12-25

- Landed (`47e5bc15dc..7f05d47e56`, with develop `37c6a3619d` merged in at `44b1490aa8`):
  - Live board-sidecar `playbook.read("whiteboard")` no longer inlines `ws-view` + `ws-view-recipes` (`4f2ebe1dec`).
  - The new name `whiteboard-views` is resolved early in `readPlaybook` (`playbook_tools.go:221`, `readWhiteboardViews` at `:328`). It is served only to callers that pass `liveBoardSidecarCaller` (`whiteboard_sidecar.go:311`, the same proof the old inline append used).
  - Any other caller gets the `(7725)` refusal, which points to `convention.read` for both conventions and contains no recipe text.
  - `whiteboard-executor.md:25,53` now tells executors to make two reads. Its manifest hash was regenerated.
- The private board-router's `playbook.read` name gate (`router_explore.go:152`) now admits `whiteboard-views` (`e822180203`). The test leaf found this gap: without it, router executors could not follow the new prompt.
- Tests (`7388526e7e`, `e47058f02e`):
  - New: `TestWhiteboardViewsReadExecutorSplitUnderHostCap` and `TestWhiteboardViewsReadRefusedForLeads`.
  - Flipped to the split: `TestWhiteboardExecuteNestedExplore`, `TestWhiteboardSidecarPreferDiagramUsesParent` and `TestWhiteboardRouterDirect`. The router test also checks that other names are still refused.
  - `TestWhiteboardSidecarIsolation` now covers liveness-proof refusals.
  - Added an executor prompt assertion for the two-read instruction.
  - The 9,600 B guard runs with `prefer_diagram` + log-emoji on. Measured sizes: executor `whiteboard` 9,281 B (about 319 B headroom), router `whiteboard` 8,973 B, `whiteboard-views` 7,410 B.
  - Digest rotation on `whiteboard-executor.md` is already covered by the `executor` case in `whiteboard_prompt_digest_test.go`.
- Compat: Row 92, T0 transparent (`26c0fc102e`, refreshed in `7f05d47e56`).
- Verification:
  - Passed after the merge: `go vet ./internal/mcp`, `generate-package-assets.py --check`, `go test ./internal/wsrsrc`, `go test ./internal/mcp -run '^(TestWhiteboard.*|TestPlaybook.*|TestReturnShape.*|TestToolSchema.*)$'`, and wstestutil `TestTestwaitRatchet`/`TestWindowsTestStaticGuards` with no baseline rows added.
  - Passed before the merge: `go test -race ./internal/mcp -run '^(TestWhiteboard.*|TestPlaybook.*|TestRouter.*|TestBoardSidecar.*|TestLead.*)$'`.
  - Full-package `-race` hung twice, in unrelated tests. In both runs a handler was stuck in `syscall.forkExec`: the Darwin fork-child environment flake family. Both tests pass when run alone. The lead accepted this.
- Review: full, with four `:large` lenses over `47e5bc15dc..44b1490aa8`. All four were clean, with minors only. The minors were fixed in `e47058f02e`, except one follow-up: the `whiteboard.md:84` pointer to `convention.read("ws-view")` is still served to executors. `whiteboard-executor.md:25-26` overrides it.

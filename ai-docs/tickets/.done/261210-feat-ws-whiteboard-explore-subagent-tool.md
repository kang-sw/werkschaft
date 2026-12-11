---
title: "전용 화이트보드 탐색 MCP 도구(ws/whiteboard.explore) 및 읽기 전용 소형 탐색 에이전트"
related:
  261210-feat-wsflow-guide-readonly-agent: sibling narrow read-only small-tier agent pattern
  261210-feat-whiteboard-query-open-default-pagination-and-cap: complementary bounded whiteboard.query surface
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7d758141365ff372
sage-review-completeness-reviewed: 7d758141365ff372
completed: 2026-12-11
---

# Dedicated whiteboard exploration MCP tool (`ws/whiteboard.explore`) and read-only explorer agent

## Background

Long-lived hosted lead sessions accumulate dozens to hundreds of whiteboard topics, long discussions, and panels written largely in non-English user languages (such as Korean, which uses noticeably more tokens per unit of information than English). When a frontier-model lead directly sweeps the whiteboard using `ws/whiteboard.query` to reconstruct prior decisions or find forgotten topics, every intermediate query payload stays in the lead's conversation context, burning frontier input tokens and accelerating compaction.

This ticket adds a lead-only MCP tool `ws/whiteboard.explore` backed by a lightweight, read-only, ephemeral `small`-tier explorer agent that absorbs broad board-search noise and returns a compact English summary plus pinpoint `whiteboard.query` commands so the lead can fetch exact verbatim payloads only when needed.

## Decisions

- **(3308)=a — Dedicated lead-only MCP tool `ws/whiteboard.explore` with 30s sync wait and async `agent_id` fallback:**
  - Add a new lead-only MCP tool `ws/whiteboard.explore` accepting `{ prompt: string, topic?: string, wait_sec?: number, async?: boolean }` (short natural-language query plus optional topic hint, optional sync wait window override, and `async: true` escape hatch).
  - Default synchronous wait window is **30 seconds** (matching `execjob.HostedWindow = 30s`), racing explorer turn completion against the wait window, daemon drain, and request context:
    - If the explorer finishes within the window, `ws/whiteboard.explore` returns the structured result **inline synchronously** (saving an entire frontier lead turn round-trip).
    - If the window expires first (or `async: true` is passed), the call converts cleanly to async and returns `{ status: "async", agent_id: "id:..." }` with a standard non-polling directive; the final report is delivered automatically via the normal child-completion mailbox wake.
  - **Lead steering guidance (owner note on `(3308)=a`):** Because `whiteboard.explore` is exposed only to leads, include explicit concise steering in the tool description / catalog brief and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` instructing leads to **prefer `whiteboard.explore` over direct `whiteboard.query` for broad or open-ended board sweeps**, reserving direct `whiteboard.query` for known `panel`/`entry`/`id` targets or exact queue-ID checks.
  - Document in the tool schema/catalog that calling `whiteboard.explore` synchronously inside a single-threaded `ws/do` script blocks that script up to `wait_sec` (call directly or pass `async: true` when batching).
  - Rejected: playbook-only `agent.spawn_playbook("whiteboard-explore")` without a dedicated MCP tool — rejected because async-only spawning always costs an extra expensive lead turn round-trip even for fast local-model sweeps.

- **(3309)=a — Ephemeral lifecycle, minimal read-only toolset (`whiteboard.query` + scoped `whiteboard.read_referenced`), zero unreferenced source/shell access:**
  - The explorer runs with a **leaf-scoped** read-only session (`authority: "read-only"`, `no-repo-context=true`, `delegates=false`, `mailbox=false`) and **ephemeral lifecycle**: it terminates/cleans up automatically once its single exploration turn finishes (either after inline sync return or after delivering its async completion report), keeping child session lists and memory clean.
  - **Native-tool isolation enforcement (settled by `(3357)=c`):** "zero unreferenced source/shell access" is hard-enforced at launch on harnesses that can remove native tools (`claude`, `codex`) and prompt-level/advisory on harnesses that cannot (`agy`); the ws tool allowlist and the server-side `whiteboard.read_referenced` boundaries hold on every harness.
  - **Board read admission:** Add a dedicated leaf-scoped read-only board-explorer admission in `whiteboardToolAccess` (and `ws/do` preflight / code-mode catalog filtering) that permits ONLY `whiteboard.query` (and `whiteboard.read_referenced` per `(3317)=a`) against the spawning top-level lead's board (reusing read-only snapshot semantics: `whiteboard.update` and `whiteboard.load` remain strictly denied, seen-markers are never mutated, and the board knob / idle lease are never mutated). Do NOT reuse `role: sublead` (which grants a lead-scoped key and status-write privileges).
  - **Scoped board-referenced read (extending `(3309)=a` via `(3317)=a`):** Expose a dedicated scoped read tool (`whiteboard.read_referenced`) to the explorer instead of plain `fs.read` (which allows arbitrary unreferenced codebase reads), reusing the `studio.view_attachment` confinement pattern (`internal/mcp/studio_attachment.go`) + `readFSImage`/`localImageMIME` (`readFSImage` in `agents-plugin-tool/internal/mcp/server_fs_image.go`; `localImageMIME`/`readLocalImage`/`localImageBlock` in `agents-plugin-tool/internal/mcp/local_image.go`) for image rendering and capped UTF-8 text reads for non-image files.
  - Embed the concise `whiteboard.query` parameter grammar and `whiteboard.read_referenced` rules directly inside the explorer's tiny system prompt so the explorer requires no `playbook.read`, no general filesystem text tools, no shell/exec tools, and no repo manuals/notes.
  - Rejected: reusable idle `mailbox: true` explorer sessions — rejected to avoid accumulating dozens of idle child sessions during long lead runs; rejected reusing plain `fs.read` — rejected to prevent arbitrary unreferenced source-code reads.

- **(3317)=a — Board-referenced file read scope (`whiteboard.read_referenced`):**
  - Allow read-only access to **any file inside the lead worktree root or the lead session's inbox attachments whose path appears verbatim (`findstring` / exact path match) in the board content** (topics, panels, logs, replies, items, related tickets — the last resolved from topic-linked ticket stems per `(3358)=a`), plus **sibling/nested helper files within the same mockup directory when a `wb:panel src` references `.../index.html`** (e.g., `styles.css`, `app.js`, `mock-api.js` under that mockup folder).
  - **Dual rendering:**
    - Images (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp` with lexical extension check + magic-byte verification + harness-appropriate size cap) return multimodal `ImageContent` + text metadata (supported end-to-end by `werk` Responses routes and Claude, with graceful text metadata fallback on non-vision routes).
    - Non-image text/HTML/mockup/ticket/code files return UTF-8 text under explicit byte and line caps.
  - **Security boundaries (mandatory):** Canonicalize and verify every resolved path stays inside the lead worktree root or the lead session's inbox attachments directory (`wsinbox.AttachmentsDir`), blocking `..` traversal and symlinks escaping allowed roots, and block credential/secret files (`.env*`, `*credentials*`, private keys, etc., via `CheckPath` and secret-pattern deny).
  - Rejected: `(3317)` option `b` (restricting board-referenced reads to an extension/directory allowlist of images + `ai-docs/`/mockups/docs only) — rejected because requiring verbatim board citation already prevents arbitrary codebase wandering without maintaining a brittle extension allowlist.

- **(3310)=a — Dedicated `whiteboard-explore` tier role inheriting `explore:small`:**
  - Register a dedicated tier role `whiteboard-explore` with fallback chain `whiteboard-explore -> explore:small -> small -> <caller>.small`, declared the way the landed `explore` playbook declares its role (`agents-plugin-wsflow/rsrc/explore/explore.md` frontmatter: `tier: small`, `tier-role: playbook-explore`, `tier-parent: explore:*`) and the way `261210-feat-wsflow-guide-readonly-agent` plans `wsflow-guide` (`tier: small`, `tier-role: wsflow-guide`, `tier-parent: explore:*`). Packaged tier-role discovery (`TierRoles` in `agents-plugin-tool/internal/wsrsrc/tier_roles.go`) reads roles only from manifest-listed base playbook files `<name>/<name>.md`, so the explorer prompt lives at `agents-plugin-wsflow/rsrc/whiteboard-explore/whiteboard-explore.md` with frontmatter `tier: small`, `tier-role: whiteboard-explore`, `tier-parent: explore:*`.
  - By default this automatically inherits `explore:small` (enabling fast startup on in-process `werk` models such as `qwen4-35b-a3b` where configured, and safe fallback on downstream projects without `werk`), while allowing independent override in `agent.tier_routing` / config settings.
  - Rejected: sharing `explore:small` with no distinct role — rejected because operators benefit from routing Korean/multilingual board sweeps independently of codebase exploration.

- **Structured output contract:**
  - The explorer always returns a concise **English** report containing:
    1. **Summary:** compact English synthesis answering the lead's question, citing exact topic stems, item IDs `(nnnn)`, and decision statuses.
    2. **Recommended `whiteboard.query` commands:** minimal exact argument objects (e.g., `{"panel": "p14"}`, `{"entry": "e8426"}`, `{"ids": [3284, 3291]}`) with a 1-line rationale each so the lead can fetch verbatim source payloads with zero search noise.
    3. **Gaps / Unread images:** explicit note if an image could not be viewed on a non-vision harness or if no matching record was found.

- **(3321) — `wait_sec` range (technical):** `wait_sec` is an integer in `0..60`, default `30`; `0` behaves exactly like `async: true`; a value outside the range is a validation error, not a silent clamp.
  - Bounded `0..60` over an unbounded or `0..600` range - every synchronous second holds the lead's MCP request and blocks a single-threaded `ws/do` script, and past a minute the async mailbox wake costs less than the blocked wait; `30` keeps parity with `execjob.HostedWindow`.
  - Rejected: clamping out-of-range values - a silent clamp hides a lead's mistaken expectation of a long synchronous wait.

- **(3322) — `whiteboard.read_referenced` text caps and continuation (technical):** Non-image reads return at most `max_bytes` UTF-8 bytes (default `16384`, maximum `65536`) and at most `2000` lines per call, cut on a line boundary (or a UTF-8 rune boundary when a single line exceeds the budget); a cut response carries `truncated: true`, `next_offset` (0-based line offset), and, only when the cut falls inside a line, `next_byte_offset` (byte position within that line, on a rune boundary); the call accepts `offset` and `byte_offset` to resume, so the unread remainder of an oversized line is reachable without repeating or skipping content (the `fs.read` JSON cursor pair). Invalid UTF-8 / binary non-image files are refused with an error naming the file as binary.
  - `16384`/`65536` over the `fs.read` JSON budget (`65536`/`262144`) - the explorer is a small-tier model whose context must absorb many board payloads; the pair matches the existing `conv` entry-read precedent (`internal/mcp/toolsot/18_conversations.d.ts`: default 16384, max 65536).
  - Line-offset cursor with an intra-line byte cursor over a single whole-file byte cursor - matches how the explorer cites files by line and reuses the `fs.read` JSON `offset`/`byte_offset` contract.

- **(3323) — `ws/whiteboard.explore` result shape and failure representation (technical):**
  - Inline completion: `{ status: "completed", agent_id, report }`, where `report` is the explorer's final English text with the three mandated headings (`Summary`, `Recommended whiteboard.query commands`, `Gaps / Unread images`).
  - Async conversion (window expiry, `async: true`, or `wait_sec: 0`): `{ status: "async", agent_id }` plus the standard non-polling directive; the final report arrives by the normal child-completion mailbox wake.
  - Explorer turn ends in error inside the window: `{ status: "failed", agent_id, error }`, and the ephemeral child is cleaned up.
  - Launch or admission failure (non-lead caller, tier resolution failure, spawn refusal): an MCP tool error; no child remains.
  - Request context cancellation or daemon drain inside the window: the call returns a cancellation error and stops and cleans up the child (no orphan, no later mailbox report for that child).
  - Free-text `report` with mandated headings over a parsed JSON report schema - small-tier models produce headed prose more reliably than strict JSON, the lead consumes it as text, and no parser contract can break on a malformed explorer turn.

- **(3324) — Board path-reference matching rules (technical):**
  - Relative request paths resolve against the lead worktree root; absolute request paths are accepted only when they canonicalize inside the lead worktree root or the lead session's inbox attachments directory.
  - Before comparison, both the request path and board-extracted candidates normalize `\` to `/` and drop a trailing line/anchor suffix (`#L…`, `:<line>[:<col>]`); comparison is case-sensitive.
  - A request is admitted when its normalized root-relative form or its normalized absolute form occurs in board content as a whole token bounded by start/end of text, whitespace, or one of the delimiters `` ` `` `"` `'` `(` `)` `[` `]` `<` `>` `,` `;` (so a cited `foo/a.go` does not admit `a.go`), or when it is a file inside the directory of a cited `wb:panel src` `.../index.html` (any depth).
  - Boundary-aware whole-token matching over raw substring `findstring` - a raw substring would let a short cited path suffix admit unrelated files and vice versa; case-sensitive over case-folded - a miscased request is simply denied and retried with the cited spelling, while folding widens the admitted set on case-sensitive filesystems.

- **(3325) — Rationale wording is qualitative and non-contract (technical):** The Background token-cost note, the `(3310)` startup note, and the `(3308)` rejection rationale use qualitative wording; no unmeasured performance number is an acceptance target.
  - Qualitative wording over the earlier numbers ("2–3× tokens", "sub-second startup", "5–15s sweeps") - no tokenizer measurement or benchmark backs them.

- **(3357)=c — Native-tool isolation is hard where the harness can enforce it, prompt-level elsewhere:**
  - On harnesses whose CLI can remove native tools, the explorer launch hard-disables them: `claude` via `--disallowedTools` (cutover tool lists, `internal/wsagent/claude.go`) and `codex` via `features.shell_tool=false` (`internal/wsagent/codex.go`). That plumbing is driven today by the session's cutover holder rather than per child, so the explorer launch must apply it per child, independent of the lead's cutover state. `werk` children carry only the narrowed ws tool surface.
  - On harnesses with no launch-level removal (today `agy`, whose exec cutover is a prompt instruction and whose ephemeral launches force `ExecCutover=false`, `internal/wsagent/agy.go`), the explorer runs anyway with a prompt-level restriction: its prompt forbids native shell/file tools and directs every read through `whiteboard.query` / `whiteboard.read_referenced`. On those routes the `(3309)` native-tool isolation is advisory. The ws-side guarantees still hold on every route: only the two board tools are admitted, and `whiteboard.read_referenced` enforces the `(3317)`/`(3324)` boundaries server-side.
  - Owner rationale: correcting the lead's broad-sweep habit is the main win; advisory isolation on non-enforcing harnesses is sufficient.
  - Rejected: (a) refusing the launch with an MCP tool error on non-enforcing routes - leaves the tool unusable by default for agy leads; (b) auto-rerouting to a fixed external enforceable tier (the `explore` playbook's 16cf4dbf1 policy) - not needed for this tool's risk level.

- **(3358)=a — Topic-linked ticket stems admit their ticket files:**
  - The "related tickets" board source of `(3317)` works through stems, not paths: each ticket stem linked to a topic (`<wb:topic tickets>`) is resolved through the ticket index to its single ticket file in any status (`ai-docs/tickets/<status>/<stem>.md`, including `.done/` and `.dropped/`), and exactly that file is admitted, under the same lead-worktree containment and secret checks as any other `whiteboard.read_referenced` path. No globbing; a stem that does not resolve admits nothing.
  - Rejected: (b) dropping "related tickets" as a source - tickets hold the decisions the explorer is asked to reconstruct, and dropping it would narrow the confirmed `(3317)=a` scope.

- **Compatibility tier: T0 transparent:**
  - `ws/whiteboard.explore` and the explorer-only `whiteboard.read_referenced` are additive read-only MCP tools; `whiteboard-explore` is an additive tier role with full fallback to `explore:small -> small -> <caller>.small`. No existing tool contracts, wire payloads, or on-disk board/session schemas break.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Applicable manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — all shipped tool descriptions, explorer system prompt, and `whiteboard.md` guidance must stay strictly downstream-neutral.
  - `ai-docs/manuals/skill-authoring.md` & `ai-docs/manuals/wsflow-mirroring.md` — canonical playbook/prompt resources under `agents-plugin-wsflow/rsrc/`.
  - `ai-docs/manuals/ws-mcp.md` — schema changes in `internal/mcp/toolsot/`, `go generate` for `tools_generated.go`, and golden updates (`tools_golden.json`, `return-shapes/baseline.json`).
  - `ai-docs/manuals/config-settings-ui.md` — if `whiteboard-explore` appears in tier-routing settings/manifests, keep config registry, manifests, and i18n in sync.
  - `ai-docs/manuals/release-compatibility.md` — maintain strict T0 compatibility.
  - `ai-docs/manuals/performance.md` — read-only board snapshots without renewing idle lease or mutating disk; zero extra startup preload; clean ephemeral teardown on completion or daemon drain.
  - `ai-docs/manuals/testing.md` — deterministic event-driven synchronization (channels/gates, zero wall-clock sleeps in sync-wait/async-conversion tests).
- **Security isolation:**
  - `ws/whiteboard.explore` is strictly lead-only (`whiteboardToolAccess` / top-level lead gate); children cannot recursively spawn board explorers.
  - Explorer child cannot call `whiteboard.update`, `whiteboard.load`, `fs.read`, `fs.write`, `exec.*`, or `agent.spawn*`.
  - `whiteboard.read_referenced` must:
    - admit only paths appearing verbatim (whole-token match per `(3324)`) in the parent lead's board content (topics, panels, logs, replies, items), the ticket files of topic-linked ticket stems resolved through the ticket index per `(3358)`, or sibling/nested helper files inside the same mockup directory when a `wb:panel src` references `.../index.html`;
    - canonicalize every resolved path and verify containment inside the lead worktree root or the lead session's inbox attachments directory (blocking `..` traversal and symlink escapes);
    - block credential/secret files (`.env*`, `*credentials*`, private keys, etc., via `CheckPath` and secret-pattern deny);
    - enforce magic-byte verification and size caps for image `ImageContent`, and explicit byte and line caps for UTF-8 text responses.
  - Per `(3357)=c`: on `claude` and `codex`, native filesystem/shell tools are hard-disabled for the explorer per child via the existing disallowed-tools / `features.shell_tool=false` plumbing; on harnesses without launch-level removal (`agy`), the restriction is prompt-level and advisory. On every harness only the narrow explorer ws allowlist (`whiteboard.query`, `whiteboard.read_referenced`) is exposed.
- **Drain & cancellation safety:** In-flight 30s synchronous waits must unblock immediately on request context cancellation or daemon drain without leaking goroutines or orphaned child sessions.

## Prior Decisions

- 03a98e007 (2026-12-10, commit): "codeCatalogKey omitted TrackerSupportKey even though codeModeVisibleTools uses it" — bearing: constrains
- 15b8de7e4 (2026-12-04, commit): "A shared whiteboardToolAccess helper now serves runtime access, discovery, and catalog projection" — bearing: constrains
- f936f84d2 (2026-12-01, commit): "first-class role-less read-only Explore playbook with 5-heading final report and external-harness tier policy." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, internal/wsagent/, internal/wsrsrc/; agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md and new explorer prompt |
| scope.surface | cross-module | New MCP tools cross child authority, harness launch, tier discovery, board query and image transport |
| scope.new_public_symbol | yes | whiteboard.explore, whiteboard.read_referenced and whiteboard-explore tier role |
| scope.new_type_contract | yes | explore arguments and inline/async result union; scoped read result and authority marker |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_sublead_test.go, whiteboard_query_test.go, testdata/tools_golden.json, testdata/return-shapes/baseline.json; internal/wsrsrc/tier_roles_test.go |
| complexity.reuse_points | confirmed | Read whiteboardToolAccess, Hosted.Launch select, readConfinedStudioImage, readFSImage, localImageMIME/readLocalImage/localImageBlock and TierRoles |
| complexity.side_effect_risk | high | Child spawning, completion delivery and teardown race cancellation/drain and share admission/catalog caches |
| risk.correctness | high | Sync-to-async ownership transfer must avoid duplicate or lost reports and orphaned children |
| risk.fit | moderate | Dedicated explorer must preserve existing lead/sublead behavior and per-harness launch restrictions |
| risk.test | high | Cross-harness isolation, image routing, symlink races and completion races need deterministic coverage |
| risk.security_or_contract | high | New child board access and referenced-file reads expand an authority boundary; secret denial and confined opens are mandatory |

## Phases

### Phase 1: Board-explorer admission, scoped `whiteboard.read_referenced`, 30s sync-wait `ws/whiteboard.explore`, and `whiteboard-explore` tier role

1. **Read-only board-explorer admission & scoped board-referenced read (`agents-plugin-tool/internal/mcp/`, `internal/wsagent/`):**
   - Introduce a leaf-scoped read-only board-explorer capability/marker admitted in `whiteboardToolAccess` (dispatch, `ws/do` preflight, and code-mode catalog filtering) that maps `whiteboard.query` onto the parent top-level lead's board read-only (no seen-marker updates, no board-knob writes, `whiteboard.update`/`whiteboard.load` denied).
     - Keep the admission a new branch inside the single shared `whiteboardToolAccess` helper (`internal/mcp/server_inventory.go`; 15b8de7e4), and add every new input it reads (the explorer marker) to `codeCatalogKey` (`internal/mcp/code_mode_catalog.go`; 03a98e007) so catalog caching cannot leak the explorer surface to other sessions or hide it from the explorer.
     - Do not add `ws/whiteboard.explore` to `isWhiteboardTool` (`internal/mcp/whiteboard_tools.go`): that set admits marked sub-leads and redirects their calls onto the lead's key, which would contradict the top-level-lead-only rule.
     - Serve the explorer's board reads through a non-touching snapshot read (the peek/audit/registry pattern in `internal/mcp/dashboard_board_peek.go`), not through the sub-lead path `readWhiteboard` -> `sessionStore.touch` (`internal/mcp/whiteboard_store.go`), which renews the lead board's idle lease.
   - Add `whiteboard.read_referenced` implementing:
     - Verbatim path-reference extraction/matching (whole-token match per `(3324)`) across the parent lead's board content (topics, panels, logs, replies, items), plus sibling/nested helper allowance under the same mockup directory when a `wb:panel src` references `.../index.html`.
     - Topic-linked ticket stems (`<wb:topic tickets>`) resolved through the ticket index to their single ticket file in any status, admitting exactly that file (`(3358)=a`); an unresolvable stem admits nothing.
     - Canonicalized containment within the parent lead's worktree root and inbox attachments directory (`studio_attachment.go` symlink-safe opening pattern), blocking `..` traversal, symlink escapes, and credential/secret files (`.env*`, `*credentials*`, private keys, `CheckPath`).
     - Dual rendering: multimodal `ImageContent` + text metadata for `.png`/`.jpg`/`.jpeg`/`.gif`/`.webp` (reusing `localImageMIME`/`readLocalImage`/`localImageBlock` and provider image-byte cap routing, with text fallback on non-vision routes), and UTF-8 text under explicit byte and line caps for non-image files.
   - Support an explicit minimal toolset allowlist for the explorer (`whiteboard.query` + `whiteboard.read_referenced` only, with `no-repo-context=true`, `delegates=false`, `mailbox=false`) across `werk` and CLI harnesses (`claude`, `codex`, `agy`).
     - This is new plumbing, not reuse: a child's ws tool surface today is `ChildSafeWSTools` intersected with the backend `WorkerProfile.WSTools` (`internal/wsagent/builtin.go`, `internal/wsagent/agent_spawn.go`), and the only per-playbook narrowing is the `mailbox`/`delegates` marker filters (`playbookProfile` in `internal/wsagent/agent_playbook.go`). Add an explorer marker filter of the same kind that narrows the child to exactly the two tools, and make both tools visible to that marked child while the gate keeps denying them to every other child.
     - Native-tool removal per `(3357)=c`: the explorer launch applies `claude` `--disallowedTools` and `codex` `features.shell_tool=false` per child, independent of the lead session's cutover holder; `agy` launches carry the prompt-level restriction only.

2. **Tier role & explorer prompt (`agents-plugin-tool/internal/wsrsrc/`, `agents-plugin-wsflow/rsrc/`):**
   - Register tier role `whiteboard-explore` with parent `explore:small` (falling back through `small -> <caller>.small`) in tier-role discovery and config manifests/UI if applicable.
   - Author the compact `whiteboard-explore` prompt (`agents-plugin-wsflow/rsrc/whiteboard-explore/whiteboard-explore.md`, manifest-listed, with the tier frontmatter above) embedding the concise `whiteboard.query` grammar, `whiteboard.read_referenced` usage rules, and the mandatory English `Summary` + `Recommended whiteboard.query commands` output format, plus the `(3357)=c` prompt-level rule forbidding native shell/file tools (binding on harnesses without launch-level removal).
   - Merge coordination with `261210-feat-whiteboard-query-open-default-pagination-and-cap` (unmerged sibling that changes the `whiteboard.query` default, pagination, and cap): whichever of the two lands second reconciles the embedded grammar copy in this prompt, and the prompt tests that pin it, with the landed `whiteboard.query` surface.

3. **Lead-only `ws/whiteboard.explore` tool with 30s sync -> async conversion (`agents-plugin-tool/internal/mcp/`, `internal/wsagent/`):**
   - Add `ws/whiteboard.explore` in `internal/mcp/toolsot/08_board_tracker.d.ts`, regenerate `tools_generated.go` and affected goldens (`tools_golden.json`, `return-shapes/baseline.json`).
   - Implement an event-driven single-turn completion wait (modeled on `execjob.Hosted.Launch`'s `HostedWindow = 30s` `select` over completion channel, deadline timer, daemon drain, and request ctx):
     - Return inline on completion within `wait_sec` (default `30`, range `0..60` per `(3321)`) and clean up the ephemeral child session; result shapes per `(3323)`.
     - Convert cleanly to async on timeout or `async: true`, returning `status: "async"` + `agent_id` so completion arrives via mailbox wake, followed by ephemeral cleanup.
     - Report ownership transfer: every settled child turn reports to its lead parent through `AgentTurnReporter` (`internal/mcp/agent_report.go`), and `mailbox: false` only removes `mailbox.*` tools; the only existing suppression switch (`suppressReportDelivery`) is a test seam. Add a production per-child report-ownership flag, set atomically by whichever side wins the wait race: an inline return claims the report and suppresses mailbox delivery; an async conversion (or `async: true` / `wait_sec: 0`) leaves delivery to `AgentTurnReporter`. Exactly one of the two paths ever delivers the report.
     - Ephemeral cleanup is explicit: nothing closes a child because its turn finished, so call `CloseConversation` (`internal/wsagent/runner_operations.go`) after the inline return, after the async report is delivered, and on cancellation/drain.
   - Add the concise lead steering line ("prefer `whiteboard.explore` over direct `whiteboard.query` for broad board sweeps; use `whiteboard.query` directly for known `panel`/`entry`/`id` fetches") to the tool schema description and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`.

4. **Tests & Verification:**
   - Add deterministic unit/integration tests covering:
     - Leaf board-explorer admission: `whiteboard.query` reads parent lead's board without mutating seen-markers, the board knob, or the board's idle lease (lease timestamp unchanged after an explorer read); the explorer's code-mode catalog differs from a plain read-only child's under `codeCatalogKey`, and a marked sub-lead does not gain `ws/whiteboard.explore`; `whiteboard.update`, `whiteboard.load`, `fs.read`, and `exec.*` are denied; non-leads cannot invoke `ws/whiteboard.explore`.
     - `whiteboard.read_referenced`:
       - Verbatim path matching across topics, panels, logs, replies, items, and related tickets, plus sibling/nested helper files (`styles.css`, `app.js`, `mock-api.js`) under a `wb:panel src` `.../index.html` mockup directory; `(3324)` token boundaries (a cited `foo/a.go` does not admit `a.go`), `\`/`/` normalization, `#L…`/`:<line>` suffix stripping, and case-sensitive denial.
       - `(3358)` ticket stems: a topic-linked stem admits its ticket file in `todo/`, `ready/`, `.done/`, and `.dropped/`; a sibling ticket whose stem is not linked stays denied; an unresolvable stem admits nothing.
       - `(3322)` text caps: default/maximum `max_bytes`, the 2000-line cap, `truncated`/`next_offset` continuation via `offset`, intra-line `next_byte_offset`/`byte_offset` continuation through a single line longer than `max_bytes` (concatenated chunks equal the file, no repeat or gap), and binary non-image refusal.
       - Dual rendering: valid PNG/JPEG/GIF/WebP returns `ImageContent` + metadata (rejecting wrong magic bytes and oversized images); referenced HTML/CSS/JS/source/ticket files return UTF-8 text respecting byte and line caps.
       - Security boundaries: unreferenced repo file denied, `..` traversal denied, symlink escape outside lead worktree root / inbox attachments denied, credential/secret files (`.env*`, `*credentials*`, private keys) denied even if cited.
     - `(3357)=c` launch isolation: a `claude` explorer launch carries the native-tool `--disallowedTools` set and a `codex` launch carries `features.shell_tool=false` even when the lead session holds no cutover; an `agy` explorer launch carries the prompt-level restriction; every harness exposes only the two board ws tools.
     - `wait_sec` validation: `0` behaves as `async: true`; values outside `0..60` are rejected.
     - Sync-to-async wait primitive: fast completion returns inline (`status: "completed"`) and cleans up ephemeral session; an explorer turn error returns `status: "failed"`; an inline return produces no mailbox report for that child, an async conversion produces exactly one, and the race between turn completion and window expiry (driven by deterministic barriers) never yields zero or two deliveries; every path ends with the child closed; slow completion (deterministic barrier, no sleep) converts to async with `agent_id` and delivers final report via mailbox; `async: true` returns immediately; ctx cancel / daemon drain unblocks cleanly without leaks.
     - Tier role resolution `whiteboard-explore -> explore:small -> small -> <caller>.small` and MCP schema/return-shape goldens.

### Result (8ebdf9fe72) - 2026-12-11

- **What landed:**
  - **`ws/whiteboard.explore`** (`internal/mcp/whiteboard_explore.go`):
    - Tier 2, top-level lead only.
    - Spawns the `whiteboard-explore` leaf and waits `wait_sec` (`0..60`, default `30`, `0` = async). It returns `completed` or `failed` inline, or `async` with `agent_id`.
    - A direct `agent.spawn_playbook` of the role is refused.
    - Catalog brief: "Read-only broad board searches; prefer over whiteboard.query." The steering line is in the tool description and in the `## Query` section of `whiteboard.md`.
  - **Report ownership** (`internal/wsagent/owned_turn.go`, claimed in `spawn.go` `reportLast` through the `AgentPlaybookSpawnRequest.Owned` request field):
    - Exactly one of the inline return or the mailbox report carries the result.
    - `Record.CloseAfterReport` (T0) plus a tracked `grantWorkLater(CloseConversation)` close the child on every path: inline, async after the report, cancel, and drain.
    - The MCP host needed no new `CloseConversation` surface.
  - **Board-explorer admission:**
    - Authority comes only from the key-dir marker `board-explorer.json`, written by the handler. The system-prompt marker only narrows.
    - `whiteboardToolAccess` and `sessionToolAccess` admit the explorer. `codeCatalogKey` gains an explorer dimension.
    - The child gets exactly `whiteboard.query`, served as a non-touching snapshot read, and `whiteboard.read_referenced`.
    - Native tools are removed per child on `claude` and `codex`. On other harnesses the restriction is prompt-level.
  - **`whiteboard.read_referenced`** (`internal/mcp/whiteboard_read_referenced.go`):
    - Admits a path only on a complete-citation match with `(3324)` boundaries, over a typed board walk (`wswhiteboard.AnyString`).
    - Resolves only the requested linked ticket stem `(3358)=a`, and allows helpers under a cited mockup `index.html` directory.
    - Confines reads to a pinned root (lead worktree root or inbox attachments) and denies symlink and `..` escapes.
    - Denies `.env*`, `*credentials*` and private keys on both the requested and the opened path.
    - Pages are bounded: `max_bytes` defaults to 16384 (max 65536), at most 2000 lines, with `byte_offset` continuation. The first 16 KiB page of an 8 MiB file reads at most 20 KiB.
    - The image cap is shared with `fs.read` through `localImageCapBytes`.
  - **Prompt and role:**
    - Prompt `agents-plugin-wsflow/rsrc/whiteboard-explore/whiteboard-explore.md`, with three mandated English headings.
    - Manifest and `runtime.json` entries (T0, `>=0.55.6-dev`).
    - Tier role chain `whiteboard-explore -> explore:small -> small -> <caller>.small`.
    - i18n description in all 11 locales; the role count is 32.
  - **Tests:**
    - The ownership race, using deterministic barriers.
    - Real-Runner integration.
    - Admission and catalog gating.
    - `claude`/`codex` launch isolation, fresh and rejoin.
    - `read_referenced` matching, caps, security, bounded reads and resolver counts.
    - A grammar pin and render check for the shipped prompt.
    - Scratchpad non-widening: `TestWhiteboardExplorerScratchpadDoesNotWidenSurface` and `TestWhiteboardReferencedScratchpadConfinement`.
- **Integration:**
  - Synced `origin/develop` three times:
    - `71842dfb5f` into `86ee37b1da`.
    - `5e9a341760`, which brought the session scratchpad, into `337095e332`.
    - `b30bfca530` into `8ebdf9fe72`.
  - Catalog bytes, with budgets unchanged: standard lead 22592/28000, full lead 29993/30000, Tier 1 lead 11228/12000, worker Tier 1 6812/7000.
- **Verification** (w5090, final tree `8ebdf9fe72`, source frozen during the gate):
  - Pass:
    - `go generate ./internal/mcp` and the freshness check.
    - `gofmt`.
    - Linux and Windows `go vet ./internal/... ./cmd/...`.
    - `go build ./...`.
    - `go test -race` for `internal/mcp`, `internal/wsagent`, `internal/wsrsrc`, `internal/wsi18n`, `internal/wsfs`, `internal/wsstate`, and `cmd/ws-mcp` (`-p=1`).
    - Package assets `--check`.
    - Local Python suite: 210 tests passed, 2 skipped.
  - `internal/wswhiteboard`: `TestTopicTicketIconBrowser` failed in the full run and passed when rerun alone.
  - `internal/wsdashboard`: `TestSessionPageFollowsTheLanguageChoice` also fails when run alone (`i18n_test.go:80`). Its test and template are identical to upstream. This branch's dashboard change is only the scoped secret-name helper and its test.
  - Warnings: 5 `net/http` cookie-value notices from the dashboard tests; 0 from the compiler or `go vet`.
- **Review (lite):**
  - `code-review-lite` and `code-review-performance:medium` ran on the branch's net change on top of develop.
  - They found 0 Critical and 5 Important:
    - the `.env*` deny gap;
    - path matching that split paths at spaces and punctuation;
    - a whole-file scan per page;
    - a full-board JSON round-trip per call;
    - per-ticket resolution on every read.
  - The gate also flagged a harness-name token in the new reader.
  - All six were fixed in `c903afc9d5`.

## Verification

- From `agents-plugin-tool/`, run `go generate ./internal/mcp` (the `go:generate` directive in `internal/mcp/server_schemas.go`), `gofmt`, Linux & Windows `go vet`, and `go test -race` across affected packages (`internal/mcp`, `internal/wsagent`, `internal/wsrsrc`, `internal/wswhiteboard`, `cmd/ws-mcp`) on `w5090`.
- Verify all unit/integration tests pass without skipped or relaxed assertions for:
  - verbatim path extraction from board content and `.../index.html` mockup sibling allowance,
  - dual rendering (`ImageContent` for images vs byte/line-capped UTF-8 text for non-image files),
  - security isolation (unreferenced repo files denied, symlink escapes denied, credential/secret files denied, referenced HTML/CSS/JS/source/ticket/image files allowed),
  - 30s sync-to-async conversion and ephemeral lifecycle cleanup.


## Resolution (2026-12-11)

Lead-only ws/whiteboard.explore (30s sync wait, async agent_id fallback), board-explorer-only whiteboard.read_referenced, and the whiteboard-explore tier role and prompt landed on impl/develop/gore-sake-grimy at 8ebdf9fe72, after the lite review fixes and a sync with origin/develop b30bfca530.

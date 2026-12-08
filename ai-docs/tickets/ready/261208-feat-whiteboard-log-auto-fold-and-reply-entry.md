---
title: "화이트보드 로그 자동 접기(Fold Bar B) · wb:reply(R1-a) · 대화창 요약(.wbupdate-reply) 구현"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ac177b46eb006796
sage-review-completeness-reviewed: ac177b46eb006796
---

# Whiteboard Log Auto-Folding, Reply Entries, and Conversation Summaries

## Background

Long topic streams leave status telemetry expanded and direct owner answers have no dedicated lightweight entry. Ship roadmap Phase 1: deterministic Fold Bar B, flat `wb:reply`, R1-a cards, conversation summaries, and mechanical artifact boundaries. This ticket's numbered implementation phases are all within roadmap Phase 1.

Approved v3 reference: [interactive mockup](../../assets/mockups/261208/wb-log-compaction/index.html), committed on develop at `c44b5707b8`. Inspect its sibling `styles.css` and `app.js`; reference coordinates below describe the current checkout at `25cc60f480`. No implementation is authorized for roadmap Phase 2 AI summarization.

## Decisions

- **`(2955)=a` — Two-track roadmap:** deterministic folding and reply entry first: zero LLM latency/cost. A separate follow-up ticket may plug optional EphemeralPool AI summaries into the same Fold Bar B second-line slot. Reserve the layout slot; do not add AI calls, model configuration, or a fake summary in this ticket.
- **`(2956)=a^3` — Default expansion:** keep every panel, reply, owner input/entry, and latest three actual `wb:log` entries per topic outside automatic folds. Older logs and non-owner system entries fold. Reply entries use the existing agent kind but must not count as logs. Preserve chronology: folds consist of contiguous eligible ranges and never swallow intervening owner rows, replies, or panels. System-only ranges must remain reachable and have a safe empty-log preview; do not copy the mockup's assumption that every fold has a last log.
- **`(2957)=a` — Flat reply and structural boundary:** `<wb:reply about="quoted owner inquiry">compact block Markdown with <ws:wref> references</wb:reply>`, scoped by the existing topic group; `about` is optional. No nested `wb:chat` wrapper. Reject attributes `name`, `recap`, `src`, nested `wb:change`, and active `<ws:view>` at parse/validation time, before any state mutation. Preserve existing escaped/code-literal conventions so documentation of a tag does not execute it. Reply has no durable panel identity or version lifecycle. Playbook trigger distinction: log = one-line status transition telemetry; reply = direct answer to an owner question/comment without opening a durable artifact; panel = durable structured document/state/analysis/mockup or ws:view.
- **`(2959)=b` — Fold Bar B:** borderless tonal two-line bar. First line shows folded count, time range, chevron; second line shows last folded log preview. Include per-topic expand/collapse all (“모두 펼치기 / 접기”) and an inline system-event inclusion toggle (“시스템 이벤트 N건 함께 보기”) inside expanded folds. Counts count events, not groups. No loss of entries. The mockup's Before/After, v2/v3 padding, rail-guide and Phase 1/2 switches are demonstration controls, not product settings.
- **`(2960)=a`, `(2964)=a`, `(2966)=ok` — R1-a:** tonal card with 14px outer horizontal padding and recessed optional quote with 12px inner padding. Inline question-mark SVG, italic about, no literal “오너 질의” label. Question icon, prose and bottom reference chips share the 26px left rail; prose/chips have symmetric 26px right space, including without about. Keep gutter timestamps aligned. Chat renders a dedicated `.wbupdate-reply` inside `.wbupdate-rows`, outside log wells, without L badge. Optional one-line ellipsized question/italic about strip; symmetric 22px prose rail; five-line clamp with soft fade and overflow-only expand/collapse; footer localized “답변” / “Reply” and `#eN ↗` board jump.
- **`(2968)=a` — Landing:** ready ticket for Dual Sage combined review, then Main lead /lead-run. Sage posture remains required until reviews actually pass.
- **`(2971)` — Fold Bar B is separate from the 1000px history window (auto-confirmed, announced):** the client history gap (`assets/stream.js:29` `WINDOW_PX`, `.history-gap` load-up/down chunks, `testdata/history-fold-rule.cjs`, `history-initial-window.cjs`) keeps the `261115-feat-ws-whiteboard-history-fold-rule` behavior unchanged: rows older than the window, owner inputs and closed Q/A included, stay inside the gap and are not lifted out. `(2956)=a^3`'s owner/panel/reply protection applies only to Fold Bar B over rows already rendered in the stream. Fold Bar B classification still counts the latest three logs across the whole topic (Phase 2), so a gap load renders older logs folded and never shifts that set. Rejected: making the history gap lift owner inputs - it reverses the 261115 decision, which no owner decision here reopens.
- **Compatibility correction confirmed by lead follow-up (2026-12-08):** use board `Entry{Kind: "agent", Role: "reply", About: ...}` with `role,omitempty` and `about,omitempty`. Use `Effect{Kind: "log", Field: "text", After: body, Role: "reply", About: ...}` and resolved EntryID. Reuse existing log fields instead of adding another effect variant or duplicate Text field; new consumers dispatch on Role before log grouping. Existing entry kind and effect kind remain valid. Add fields to the new strict decoder's exact key allowlist and validation; do not globally relax unknown-field, null or duplicate-key rejection.

### Compatibility verdicts and source evidence

1. **Board SQLite persistence: T0, patch-eligible.** This is queried structured history (performance storage type 4), not a new JSONL store. `agents-plugin-tool/internal/wswhiteboard/entries.go:19,32` defines existing agent kind and Entry. `entry_json.go:14-29` decodes known fields and retains unknown JSON members; `entry_json.go:33-48` merges unknown fields back on marshal. Thus old readers retain role/about even in detached snapshots; they do not merely discard them. `board_db_seek.go:128-139` (`decodeBoardEntry`) invokes that decoder. `board_db_write.go:72-101` computes before/after from memory; `boardWriteDelta` at lines 179-241 compares and skips existing entry rows (206-212), inserts new rows (217), and rejects removal (235-238). There is no whole-board entry rewrite on an ordinary old-binary update. Old rendering uses the existing agent branch in `assets/page.tmpl:76`, displaying readable answer text; reopening new code recovers the retained reply metadata. `board_db_write.go:339` serializes entries through folderJSON and the custom marshaler. Add downgrade/update/reopen fixtures proving metadata survives, including snapshot export/import; do not claim every ancient folder schema is supported.
2. **Conversation RingWhiteboardEffects: T1, display-degraded, patch-eligible.** `agents-plugin-tool/internal/wslive/whiteboard_effects.go:24-27` defines the v1 envelope; `NewWhiteboardEffects:33-65` emits bounded JSON in existing ring Text. Existing `wswhiteboard.Effect` and log text projection are in `effects.go:13-23,183-190`. Contrary to the original request's premise, shipped `whiteboardJSON` rejects unknown effect keys at `whiteboard_effects.go:133-136` and calls DisallowUnknownFields at 160-162; `DecodeWhiteboardEffects:88-103` fails the whole carrier. Old binaries therefore show unavailable plus escaped bounded raw fallback via `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:497` (`whiteboarddiagnostics`) and `wslive/whiteboard_effects.go:209-212` (`WhiteboardEffectsFallback`), not a readable L-row projection. Decode only reads the carrier; `wslive/ring.go:15,74-75,172-176` and `ring_store.go:198-201` describe held-open append-only JSONL segment storage, preserving Text with normal whole-segment retention. Old display mutates zero ring data; reopening the retained record in the new binary renders reply correctly. No envelope version bump or old-version lockout. Test the shipped decoder behavior explicitly, including a mixed reply/log carrier.
3. **XML update/query: T0 additive caller surface.** Existing grammar and parse dispatch are `agents-plugin-tool/internal/wswhiteboard/commands.go:22-56` (`grammar`, `parseCommands`); add one command without changing existing commands. `query.go:101,188,280,308` (`parseQuery`, `queryItems`, filter matches, `FormatQuery`) remain backward compatible: expose reply metadata/text through existing entry retrieval and additive formatting. Old callers on new binaries retain their existing semantics. New reply calls require a supporting binary; this is not a claim that old parsers accept a new command.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- Zero additional disk I/O on board/chat render or toggles; reuse memory snapshots and committed effect payloads. No board lookup to reconstruct chat answers. Ring remains type 1; board remains type 4. Bound preview bytes and UTF-8 work before sanitization; crop Role/About as well as After within existing 64KiB carrier and 128-effect limits. Do not create an idle measurement loop; batch overflow measurements after DOM writes.
- Follow `frontend-typescript.md:14-17`: new independent logic (the chat reply clamp/overflow measurement and its expander) is authored in frontend TypeScript and regenerated through the existing pipeline, never by editing compiled JS. Fold Bar B, expand-all, system inclusion and navigation changes are edited in place in the existing classic fragments that own fold capture/restore (`wswhiteboard/assets/stream*.js`, `wsdashboard/assets/dashboard-conv-navigation.js`); do not convert those fragments or build a parallel TS fold controller. Follow the live UI source-worktree loop before implementation and restore the source swap after acceptance.
- Keep downstream shipped text independent of this repo's tickets, commits, manuals, or mockup paths. Canonical resources are edited directly; there is no retired mirror tree to recreate.
- All settled owner decisions above are implementation authority. No AI summary implementation, new model settings, new locale, schema migration, ring retention change, or panel lifecycle redesign.

## Ground Truth and Reuse

Paths below are relative to the repository; rediscover symbols before editing rather than treating line numbers as permanent edit targets.

| Surface | Evidence and change boundary |
|---|---|
| Grammar/state | `agents-plugin-tool/internal/wswhiteboard/commands.go:22-56` grammar/parseCommands, `store.go:633,669` Apply/applyCommands, `entries.go:118,146,345` appendEntry/applyPanel/applyLog. Implement reply beside log; do not route block prose through inlineLog (364). Shared parser is `internal/wsxmlcmd/`; scope any change there to reply validation and regress existing code literals. |
| Schema/query/effects | `entries.go:32` Entry, `entry_json.go:14,33,53` JSON/clone, `effects.go:13,41,88,183` Effect/EffectFields/semanticEffects, `query.go:308,423,468` FormatQuery/writeDetails/writeSummary. Audit all Entry/Effect readers, aliases and summary classifiers; optional metadata must not accidentally promote reply to a panel or a one-line status recap. |
| Stream projection | `agents-plugin-tool/internal/wswhiteboard/stream_view.go:120,143-178` StreamSegment/EntryPage.Segments already groups adjacent systems, retaining owner answers at 159-160. `stream_render.go:37` RowOf; `assets/page.tmpl:70,72,76` entrypage/logrow/entry; `assets/page-stream.css:68-69,142-148,313-315` existing system folds. Update, do not add a competing folding model. `stream_test.go:452` TestStreamSegmentsNeverFoldRuns reflects old behavior and needs a behavior-based replacement. `stream_script_test.go:171-173` covers restoring regrouped system folds. |
| Chat projection | `agents-plugin-tool/internal/wslive/whiteboard_effects.go:33,88,106,165` writer/decoder/validator; `agents-plugin-tool/internal/wsdashboard/conversation_presentation.go:154,185,211-216` RowGroups/WhiteboardCard/log row. Split replies before grouping consecutive logs. `conversation_log_markdown.go:54` renderConversationLogMarkdown is inline; reuse safe block rendering patterns from `whiteboard_preview.go:128` whiteboardPanelPreview without introducing panel embeds. |
| Chat templates/styles/navigation | `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:493,495,497` whiteboardentry/whiteboardtopics/whiteboarddiagnostics; `assets/dashboard-conversation.css:263-271` wbupdate structure, `assets/dashboard-conv-turns.css:252-272` caps; `assets/dashboard-conv-navigation.js:121-138` existing board jump delegation. Reply expander clicks must not trigger topic navigation. Wire clamp behavior through the frontend source/build pipeline. |
| Locale parity | Exact current files in `agents-plugin-tool/internal/wsi18n/tables/`: `en.json`, `ko.json`, `ja.json`, `zh-Hans.json`, `zh-Hant.json`, `de.json`, `es.json`, `fr.json`, `pt-BR.json`, `ru.json`, `it.json`. The initial pt/vi list was inaccurate. Add every new count/time/toggle/reply/accessibility string to these 11 tables. |
| Shipped command guidance | `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:84,92-100,105-117` topic scope, command table and examples. Update triggers, syntax, capability wording and examples together. `agents-plugin-tool/internal/wsdoc/conventions/` owns embedded conventions, not another whiteboard playbook; change only actual stale references found by repo-wide search. |
| Approved visual reference | `ai-docs/assets/mockups/261208/wb-log-compaction/index.html:18-27,40-69,88` controls/spec. `styles.css:4-27` theme tokens; 138-163 tonal R1-a and exact rail; 234-258 chat block/clamp/footer; 260 onward Fold Bar B. `app.js:5,138,164,211,239` KEEP_LATEST/planAfter/runMarkup/wbReply/measureClamp. Reuse canonical wb tokens (primary, muted, card, bg, fg, muted-fg); the mockup uses a soft gradient fade overlay rather than a literal CSS mask. Preserve that visual result. |

## Prior Decisions

- 261115-feat-ws-whiteboard-history-fold-rule (2026-11-16, Result): "the server fold (closed questions, answers and old owner inputs no longer anchor; only an open question is lifted out) landed in `9986256aa`" — bearing: constrains (scoped to the history gap by `(2971)`; Fold Bar B is a separate fold)
- 078cd5655 (2026-12-08, commit): "Reserve rail space only when at least 280px remains; otherwise use the viewport and existing lifted iframe to paint above the rail." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard, wsxmlcmd, wslive, wsdashboard, wsi18n and canonical whiteboard resource |
| scope.surface | cross-module | XML command, immutable Entry metadata, committed Effect carrier and board/chat presentation |
| scope.new_public_symbol | yes | wb:reply command and optional Role/About fields |
| scope.new_type_contract | yes | Entry and Effect role/about optional JSON members; existing kind values retained |
| scope.test_surface | existing | Existing agents-plugin-tool/internal/wswhiteboard/stream_test.go and stream_script_test.go; parser/store/query/effects suites and agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go receive new cases; no new test file is required by the phase text |
| complexity.reuse_points | confirmed | Entry JSON preservation, boardWriteDelta immutable rows, EntryPage.Segments, RowGroups, safe preview renderer |
| complexity.side_effect_risk | moderate | Board writes remain append-only; render changes must preserve history navigation |
| risk.correctness | moderate | Global latest-three classification and owner protection across pagination |
| risk.fit | moderate | Shared parser literals, safe block Markdown and keyed live updates |
| risk.test | high | Cross-version fixtures and both board/chat browser interactions |
| risk.security_or_contract | moderate | T1 old ring display, strict reply structural rejection and sanitized Markdown |

## Phases

### Phase 1: Reply grammar, immutable entry metadata, and committed effects

Implement the flat topic-scoped reply command, strict structural guardrails, Entry Role/About, JSON preservation and query visibility. Emit existing log/text Effect with additive Role/About and committed EntryID; update bounded writer, strict decoder and validators. Keep reply body safe compact block Markdown with wrefs. Parsing/validation failure must leave the board unchanged.

Acceptance:
- Replies with/without about, multiline prose, lists, Unicode and wrefs round-trip through query, SQLite restart, snapshot export/import, and effects.
- Each forbidden attribute/active nested tag fails before mutation; exercise wb:chat, wb:change, ws:view, raw/CDATA and code-literal boundaries against the shared parser's existing conventions.
- Old agent entries and old v1 carriers remain accepted; new metadata survives old board read/update/new reopen. Old effect decoder produces expected T1 diagnostics without changing ring Text; new reopen restores reply rendering.
- Test Role/About bounds and malformed JSON, duplicate keys, null, unknown role and overflow; preserve existing decoder protections. Role is a closed set (absent or `reply`): an unknown role fails the whole effects carrier, like any other invalid field, and a test pins that.

Verification: targeted Go parser/entry/query/effects/board DB and wslive tests on w5090, with old-reader fixture structs/code matching the cited revision. Existing production behavior, not test convenience, determines failures.

### Phase 2: Deterministic Fold Bar B, board R1-a, and chat reply UI

Depends on Phase 1 metadata and effect contract. Implement contiguous folding with per-topic global latest-three log classification, protected rows, two-line previews, expand-all and system inclusion controls. Apply R1-a and chat rendering to SSR and live updates, including incremental history loads and entry jumps. Preserve user expansion across unrelated refreshes using existing state capture/restore and stable identities; count latest three across the topic, not merely the loaded history page.

Acceptance:
- 0/1/3/4+ logs, multiple topics, interrupted ranges, only-system ranges and owner answers exercise deterministic counts and chronology. No panel/reply/owner entry is automatically folded. Settled ask item cards (`history_items.go:44-73`) follow the literal `(2956)` rule: answered/commented cards stay protected through `OwnerAnswer()`, while assumed/withdrawn cards are non-owner system entries and fold; test both and record the behavior in the Result. System inclusion is independently reversible inside an expanded range.
- A fold range that crosses a history page boundary is split while pages load (commit `391653925`) and merges back into one contiguous range after the load, reusing the existing fold regrouping restore (`stream_script_test.go:171-173`); counts stay per contiguous run.
- A new fourth log moves the prior third into an eligible fold without losing entry anchors; history pagination and jumping to a folded entry reveal it. Fold controls work by keyboard and expose accessible expanded state.
- Board icon/prose/chips align at 26px from the card edge with symmetric right breathing room, with and without quote; timestamp gutter alignment is consistent.
- Chat replies are sibling tonal blocks inside wbupdate-rows, never in log wells and never marked L. Mixed log/reply/panel updates preserve order. Escaped about is italic and ellipsized; body and footer use the symmetric 22px rail. Five-line soft fade only when overflowing; short replies have no expander. Resize/refresh recomputes overflow without persistent frame work. Expander works independently of board jump. A reply body cut by the writer's 4096-byte `After` bound (`whiteboard_effects.go:19,52`) shows a visible truncation marker (for example an ellipsis beside `#eN ↗`) so chat never presents a cut reply as complete; the full text stays one board jump away. The carrier-wide `Truncated` flag (`whiteboard_effects.go:42,63`) plus a near-4096 length cannot tell a cut reply from one exactly at the limit, so the writer must signal the cut per reply within the existing rules (no new effect variant, no duplicate Text field, only Role/About added to the strict allowlist). Name the chosen signal in the Phase 2 Result and pin it with tests for a reply exactly at 4096 bytes (no marker) and one just over (marker). A marker carried inside `After` must fit the bound: `validWhiteboardEffect` rejects an over-long `After` and fails the whole carrier (`whiteboard_effects.go:166`), so cut to `4096 - len(marker)` at a character boundary before appending it, and the just-over test also asserts the whole carrier still decodes.
- Every new label is localized across the exact 11 files listed above. Dark/Light, narrow widths, long Unicode about/body, safe Markdown/wrefs, empty about, and malicious content remain usable and escaped.

Verification: targeted Go SSR/projection tests plus w5090 Playwright board and conversation browser cases. Assert actual computed rails and DOM placement, not only screenshots; capture Dark/Light acceptance images and compare each side by side with the matching state of the approved v3 mockup (`ai-docs/assets/mockups/261208/wb-log-compaction/index.html`, v3 padding, rail guide off). Measure before/after render/toggle file operations (zero added), DOM updates and forced layout counts. Run frontend build/tests for changed source.

### Phase 3: Shipped boundary guidance and integrated acceptance

Depends on Phases 1–2's final syntax and rendering. Update canonical whiteboard command table and trigger guidance with flat reply examples and mechanical prohibitions; remove stale blanket advice that all answers must become panels or logs. Read changed guidance as a downstream project. Regenerate affected resource/package manifests and embedded assets using canonical commands; no mirror recreation.

Verification and final acceptance:
- w5090 targeted: `go test -short ./internal/wswhiteboard ./internal/wsxmlcmd ./internal/wslive ./internal/wsdashboard ./internal/wsi18n`, selecting changed behavior during iteration; one final relevant broader `go test -short -race` pass.
- w5090 browser tests use `WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright` and `PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright`, both set even when tests override HOME. Discover current browser test names and run changed board/chat suites including Dark/Light cases above.
- In `agents-plugin-tool/frontend`: `npm test`, `npm run build`; inspect generated diff. In repo root: `python3 -m unittest discover agents-plugin-wsflow/tests`; in tooling: `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`, `python3 scripts/generate-package-assets.py` and `--check` / `--inventory`. Run affected MCP whiteboard contract tests if schema/help inventory changes.
- Heavy work runs through remote w5090 parallel-run with sync inside the slot, per worker notes; no local heavy Go/build runs. Use event-driven bounded waits per testing manual.
- Final Result records actual commands/output, UI evidence, I/O counts, T0 board / T1 ring / T0 additive caller verdicts and any limitations. Exercise old/new reopen using unchanged retained entries; no claimed T0 ring fallback.
- Review the completed implementation independently under the configured run workflow. This draft deliberately leaves Dual Sage review to the lead; do not stamp reviews completed merely because ticket verification passes.

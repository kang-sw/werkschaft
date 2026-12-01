---
title: "화이트보드·대화 통합 참조 문법 <ws:wref> 도입 및 {{123}} 제거"
sage-review-design: completed
sage-review: required
sage-review-completeness: completed
related:
  261105-feat-whiteboard-explicit-item-ref-syntax: superseded-contract
  261130-refactor-drop-ws-plugin-unify-wsflow: coordinates
sage-review-design-reviewed: b0e3243947ec287f
sage-review-completeness-reviewed: b0e3243947ec287f
completed: 2026-12-01
---

# Unified whiteboard and conversation references

## Background

Introduce one authored reference syntax, `<ws:wref>`, across whiteboard and
lead conversation rendering. The brace syntax collides with templates and
other languages. Remove its reference interpretation immediately; retained
board text must display brace references literally. This ticket captures
design only in `todo/`; it does not authorize implementation or promotion.

Source evidence below was inspected directly at base `aabd332e8` on
`impl/develop/ticket-wb-wref-syntax`. Paths beginning `internal/` or
`assets/` below are relative to `agents-plugin-tool/` (assets paths are
qualified by their containing package). Recheck coordinates after rebasing.

## Decisions

- **Owner (1907)=a — targets and rendering.** Support `q` (item/question ID),
  `p` (panel, accepting both `3` and `p3`), `topic` (topic stem), and
  `e` (log/panel entry ID). Self-closing references render canonical labels:
  `(123)`, `p3`, topic title, and `eN`. Paired references render their
  specified custom label. Resolved references are clickable `.wbref` jump
  chips uniformly in board titles, logs, all item fields, Markdown panels,
  raw HTML blocks within panels/fields, ordinary lead replies, update cards
  and recaps, and chat panel previews. Unknown or missing targets produce
  muted non-clickable label text; they never reject a write.
- **Owner (1908)=c — immediate removal.** Remove legacy `{{123}}` and
  `{{p3}}` parser/renderer behavior immediately. Past authored entries
  containing these strings show literal raw text (server-written system
  events follow (1917)). Shipped playbooks, manuals and
  conventions document only `<ws:wref>`; include no deprecation wording,
  migration notice, compatibility alias, or dual-syntax teaching. This
  supersedes the `{{nn}}` resolution contract of
  261105-feat-whiteboard-explicit-item-ref-syntax (three-way anchor, plain,
  verbatim rendering); that contract is no longer current.
- **Composer boundary.** User/composer `{{pN}}` capsules are metadata-bound
  to `wb:mention`, a separate protocol. Preserve that path and its tests.
  Any migration of that protocol requires an explicitly authorized follow-up.
  A plain brace sequence without matching mention metadata remains literal.
- **Owner (1909)=b — ticket and design review first.** Populate this design,
  edge cases, compatibility evidence and verification matrix in `todo/`.
  The approved visual reference is the tracked
  [wb-wref-chips mockup](../../assets/mockups/261201/wb-wref-chips/index.html).
  The confirmed style is **Variant A: Tonal Pill**: use a borderless Material
  tonal fill per `ai-docs/manuals/dashboard-style.md`, semantic kind
  accents/icons for `q`, `p`, `topic` and `e`, a subtle hover lift, and the
  contextual `.cbar .wbref` high-contrast override on policy headers. Preserve
  dark/light theme parity. **Rejected:** Variant B (Subtle Hairline, 1px
  border) and Variant C (Inline Accent Token, left accent bar/dot).
- **Owner (1913)=a — confirmed visual style.** Implement the approved Variant
  A treatment consistently across all five mockup contexts (1: topic log and
  questions, 2: panel Markdown and options, 3: lead conversation bubble,
  4: whiteboard update card, 5: edge cases and states); the tracked
  reference above is authoritative for side-by-side Chromium verification.
  `.cbar` is the policy-item header bar, whose saturated background needs the
  high-contrast chip override.
- **(1918) Target value normalization.** `q` accepts decimal digits only
  (`q="123"`); `e` accepts both `12` and `e12`, mirroring the `p` alias rule.
  Surrounding whitespace is trimmed; any other form (`q="(123)"`, `q="#123"`,
  `e="x12"`) is malformed and degrades per the invalid-input baseline.
  Digits-only `q` over accepting the `(123)` display form - parentheses are
  display decoration, and accepting them would make the attribute grammar
  depend on the label format. **Rejected:** accepting display-form `q`
  values.
- **(1919) Phases 1-2 integrate together.** Phases 1 and 2 may be separate
  commits on the implementation branch, but they merge to the base branch
  together, so no released build parses braces on one surface and not the
  other. Landing them together over moving all conversation brace removal into
  Phase 1 - Phase 2's conversation parsers need the loaded-board context
  threading it introduces, so moving only the removal would leave references
  unresolved there. **Rejected:** a released interim with divergent brace
  handling.
- **(1920) Board-less RenderText callers.** File viewers and other
  `TextTargets`/`RenderText` callers without board context
  (`wsdashboard/file_route.go`, `fs_routes.go`, `fs_outside.go`; find them
  by searching for `RenderText(`) use the shared resolver with an empty
  lookup. Every reference renders as a muted, non-navigating unresolved label
  (the paired label, or the textual target label). Shared empty-lookup
  resolution over leaving today's raw-HTML handling - the latter unwraps
  self-closing tags to nothing and keeps a second grammar path.
  **Rejected:** leaving these callers on raw-HTML handling.
- **Compatibility: T1 (display-degraded).** Keep stored text, schema, tool
  arguments and command envelopes unchanged. Older renderers lack the chip
  interpretation and may escape, ignore or unwrap the unknown tag depending
  on surface. Their read/render paths do not mutate stored source. New
  renderers interpret `<ws:wref>` and display old authored brace references
  literally, while server-written system events keep their stored brace form
  and chips per (1917).
  No conversion of historical bodies or release lockout is authorized.

- **Owner (1917)=a — server-written system events.** The store writes
  brace item references into every item lifecycle event (search
  `"Item {{%d}}` in `internal/wswhiteboard/store.go`: added, withdrawn,
  answered/commented/assumed, patched) and into coalesced
  `Items added: <class> {{N}}, ...` (`history_items.go`). Prefix matchers
  depend on that text (`stream_view.go` OwnerAnswer/user-commented,
  `timeline_view.go` timelineCreated and the `Items added:` split,
  `history_items.go`, the added-event lookup in `store.go`). Keep the stored
  system-event text and these producers and matchers unchanged. Render
  server-written `EntrySystem` entries through a structured, ItemID-aware
  path. That path turns only the known producer forms (`Item {{N}} ` prefix
  matching `ItemID`, `<class> {{N}}` inside `Items added:`) into the same
  q-reference chip/label the shared resolver yields. It applies to every
  projection of these entries (board HTML, conversation logs/recaps/cards,
  and plain-text summaries). The (1908) literal rule covers authored text
  only. Authored text embedded in a system event (an item title or quote
  after the producer prefix) follows the authored rules: `<ws:wref>`
  resolves and braces stay literal. Braces remain a server-internal storage
  format and are never taught as syntax. **Rejected:** (b) switching
  producers to `<ws:wref>`, because old binaries' prefix matchers would
  misclassify new events after a downgrade, breaking T1. Also rejected:
  (c) literal braces in system rows, because lifecycle rows would lose item
  navigation.

## Constraints

Apply the actual `AGENTS.md` Implementation Conventions path mapping:

- `ai-docs/manuals/shipped-surface-boundary.md`: every changed file under
  the three plugin/tool packages. Shipped guidance must work in downstream
  projects; this ticket's owner IDs, local mockup and repository-only rules
  belong here rather than in shipped playbooks.
- `ai-docs/manuals/skill-authoring.md`: shared resources, skills and
  `internal/wsdoc/conventions/`. Apply the invariant checklist to each
  changed Invariants/Constraints line; teach the syntax once at its owner.
- `ai-docs/manuals/wsflow-mirroring.md`: shared ws resources and wsflow.
  Generate byte-identical shared resources; preserve product-mode namespace
  rendering and validate the wsflow package.
- `ai-docs/manuals/ws-mcp.md`: `internal/mcp/`, including the workflow
  manual caller. Preserve existing MCP envelopes and restore behavior.
- `ai-docs/manuals/release-compatibility.md`: all changed `internal/`
  code. Prove both downgrade and re-upgrade behavior with retained source.
- `ai-docs/manuals/performance.md`: all tooling. Resolve from the already
  loaded board in memory, with zero file reads/writes or subprocesses per
  interactive reference parse, lookup or render. Count before/after file
  operations per render/update action. No new persisted representation is
  needed: ticket is Type 5, board source remains Type 4, transcript source
  remains its existing Type 1 store. Do not add a reference database.
  Follow Frontend Minimal Updates: keyed invalidation, local DOM patches,
  batched layout reads, no idle animation or polling.
- `ai-docs/manuals/dashboard-style.md`: whiteboard/dashboard asset changes
  and mockups. Use the selected chip style consistently in dark and light
  themes, with visible keyboard focus and muted unresolved text.
- If implementation reaches `frontend/`, generated dashboard assets, or
  `generated_assets.go`, also read `frontend-typescript.md` as that matching
  row requires. No generated asset editing is presumed by this design.
- Preserve LF endings. Keep changes within grouped packages and existing
  navigation/security boundaries.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/rsrc/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

## Scope and design

### Shared reference contract

Examples: `<ws:wref q="123"/>`, `<ws:wref p="3"/>`,
`<ws:wref p="p3">the panel</ws:wref>`,
`<ws:wref topic="design"/>`, and `<ws:wref e="e12"/>`.

Use one parser/resolver and structured result (target kind, normalized ID,
label, navigation anchor, owning-topic anchor, resolved status) across HTML,
plain-text summaries and dependency collection. Reuse the existing loaded
board indexes and include closed topics and retained entries. Topic lookup
uses stems; canonical display uses the current title. Normalize panel aliases
to the same identity. Do not infer a filesystem or external URL from a target.

Design-review baseline for invalid input: require exactly one nonempty target
attribute for resolution; zero, multiple, duplicate or malformed targets
degrade without navigation. Preserve a supplied paired label as escaped text;
otherwise use a safe textual target label (or `reference` when absent).
Unknown/deleted targets use the same fallback. Recognized extra presentation
attributes grant no behavior. Keep label contents textual rather than granting
arbitrary nested HTML, scripts or nested interactive controls. Review these
mechanics against the settled owner behavior before promotion.

References in code spans/fences, escaped examples and literal code/pre HTML
remain literal. Parse complete tokens only; incomplete streaming tags must
remain safe and converge to the committed rendering when complete. Prevent
nested anchors when a reference appears inside an authored link. Entity
decoding must occur at the existing pipeline boundary, without double
decoding or interpreting encoded hostile markup.

Resolved chips carry `data-wb-nav` and `data-wb-topic` with canonical
anchors: `item-N` (existing check-item alternate handled by navigation),
`pN`, `topic-<UTF-8 hex>`, or `eN`. Use existing click and keyboard
activation; unresolved text has neither navigation attributes nor link role
or tab stop. A generated-chip trust mechanism must preserve these attributes
through sanitizers without broadly admitting arbitrary user-authored event
handlers, URLs or navigation attributes.

### Verified implementation seams

- Command bodies: `internal/wsxmlcmd/wsxmlcmd.go:430-434` assigns the decoded
  leaf body; `:808-834` collects body segments, `:893-897` returns them,
  `:990-1001` rejects only known field openings and otherwise retains
  `<`, and `:1033-1049` decodes entities while retaining literal source.
  Thus a differently prefixed `ws:wref` in a wb body is content, not a wb
  command. Confirm this with tests for panel, log, title, option, why,
  recommend and link, both paired and self-closing, without XML escaping.
  `internal/wswhiteboard/store.go:1407-1422` still requires recommendations
  to begin with an option letter: use `a: <ws:wref .../>`, not a bare tag.
- Board Markdown: `internal/wswhiteboard/markdown.go:590-625` implements
  the brace inline parser; `:1102-1132` emits item/panel anchors only.
  Replace this machinery, not just its regex.
  `:212-240` exposes Inline, TextInline, Block and itemField raw HTML.
  References in raw HTML blocks need explicit transformation; a Goldmark
  inline parser alone cannot cover them. Coordinate `inline_tags.go`
  precedence with the new namespaced tag and preserve code literals.
- `internal/wswhiteboard/sanitize.go:199-231` unwraps unknown elements.
  `:493-515` drops tags for PlainHTML; a self-closing reference has no
  child label to retain. `render.go:1008-1009` calls PlainHTML before
  FirstLine for settled picked-option chips. Preserve the target through
  this path using reference-aware conversion rather than losing it.
  Replace brace splitting in `render.go` Parts (`:1096`) and regex
  declarations (`:127-130`).
- `internal/wswhiteboard/store.go:400-420` TextRefs handles brace item
  references for text output. Replace with reference-aware canonical/custom
  label conversion and keep `internal/mcp/workflow_manual.go:335-351`
  restore summaries readable without HTML markup.
- `internal/wswhiteboard/markdown_text.go:8-46` TextTargets lacks board
  context; `:54-68` constructs a page without board indexes.
  `internal/wsdashboard/pageview_conversation.go:36-50` has separate
  streaming/finished RenderText closures. Thread immutable in-memory board
  lookup through both, and through committed segment rendering in
  `page_regions.go:190-230`. Do not enable arbitrary HTML in streaming
  replies merely to support references.
- `internal/wsdashboard/conversation_log_markdown.go:72-94,185-207`
  separately parses brace references and emits `.wbref` navigation.
  `conversation_board_navigation.go:22-39` builds loaded-board targets,
  `:123-150` splits brace card text, and `:154-169` keys only current
  chips/cards/nested blocks. `entry_cache.go:50-54` consumes that key.
  Share resolution across logs, recaps and lead replies; collect dependencies
  from ordinary reply source too. Include resolved status, canonical label,
  destination and owning topic in the dependency fingerprint. Target
  creation/removal/moves and topic-title changes must refresh affected
  cached replies; unrelated board changes must retain cache hits.
- `internal/wsdashboard/whiteboard_preview.go:160-171` preprocesses before
  sanitizing; `:292` replacePreviewFragments and `:393`
  consumeHTMLFragment treat tags as HTML fragments. Exempt complete wref
  tokens from HTML badge replacement and preserve paired labels; route them
  through shared resolution. Extend keepPreviewAttrs narrowly for generated
  `.wbref` navigation, with identical unresolved behavior.
- `internal/wswhiteboard/assets/doc-frame.js:314` intercepts only
  item/check/panel fragments, while
  `internal/wsdashboard/assets/dashboard-frames.js:400` also accepts eN
  and encoded topic anchors. Align iframe forwarding with the host grammar,
  preserving existing message-origin/frame validation.
- Composer evidence: `internal/wsdashboard/pageview_inbox.go:169-172`
  defines panel capsule anchors and `:405-425` requires matching unused
  mention metadata. `assets/dashboard-composer-delivery.js:479-500`
  restores capsules only against backMentions.
  `assets/dashboard-composer-references.js:28-36` creates the anchor plus
  mention metadata. Both asset paths are under `internal/wsdashboard/`.
  These are explicit exclusions from removing authored brace references.
- Actual shipped resource paths are
  `agents-plugin/rsrc/whiteboard/whiteboard.md` and
  `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, rather than the
  flat paths in the initial request. The ws resource has brace examples at
  `:101,179`. Search both distributions and bundled conventions/manual
  generation/tests for further authored-reference teaching. Preserve real
  Go template placeholders such as `{{.McpNamespace}}`.

### Compatibility evidence and acceptance

Old means the inspected pre-change binary/source at `aabd332e8`; new means
the planned implementation, whose final source coordinates must be recorded
in its Result. The new reader is not claimed to exist in this drafting commit.

The old parser retains tag text through the command-body path cited above.
The old board writer stores topic/item JSON at
`internal/wswhiteboard/board_db_write.go:270` and entry JSON at `:294`;
panel bodies are retained separately from entry JSON at `:289-292`, then
inserted as text at `:175-176`. The old reader selects entry JSON plus panel
body at `board_db_import.go:186`, unmarshals at `:199` and restores
`entry.Text` at `:208`. Unknown markup inside string fields is therefore
not an unknown JSON field that an old writer could discard. Old raw HTML
rendering unwraps the unknown element (`sanitize.go:199-231`); escaped
rendering has no wref parser and displays source. Self-closing tags may have
no visible label on old raw-HTML surfaces. These are display degradations,
not stored-text loss.

The new implementation must keep these storage paths unchanged: render
resolved chips from source in memory, never serialize derived HTML back into
source fields. Reopening new after an old read/render/unrelated update must
recover the exact authored tag text and its chip rendering. Keep legacy
stored brace text unchanged throughout downgrade/re-upgrade; only its new
display becomes literal. Test item fields, log entries and panel bodies,
plus retained conversation text. No migration, schema bump, API argument
change or binary version fence is needed for T1. If implementation discovers
a destructive old write path, stop promotion/release and resolve the evidence
rather than silently retaining the T1 label.

## Prior Decisions

- 261105-feat-whiteboard-explicit-item-ref-syntax (2026-11-05, ticket Decisions): "A {{nn}} resolves three ways: an item on the page renders as an in-page anchor (nn); a stored item the page omits renders plain (nn); an ID the store does not hold renders verbatim {{nn}}." — bearing: superseded by (1908)=c
- 6881738e (2026-11-06, commit): "{{nn}} inside link text renders plain (nn): anchors do not nest." — bearing: supports
- 5695371f (2026-11-13, commit): "Reuse board SSE regions and trusted frame metadata; materialize inert older/closed history only for known targets and preserve viewport anchors." — bearing: constrains
- f5b68b5d (2026-11-27, commit): "Rendered panel previews server-side via Goldmark (omitting HTML block/inline HTML parsers and html.WithUnsafe, plus final golang.org/x/net/html allowlist sanitization) into entryCache per (entry, lang)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsxmlcmd.go, wswhiteboard markdown.go, sanitize.go, render.go, store.go, markdown_text.go, wsdashboard conversation_log_markdown.go, conversation_board_navigation.go, whiteboard_preview.go, doc-frame.js, workflow_manual.go, both whiteboard.md resources |
| scope.surface | cross-module | wswhiteboard parser/resolver consumed by wsdashboard and internal/mcp; shipped rsrc guidance in agents-plugin and agents-plugin-wsflow |
| scope.new_public_symbol | yes | no symbol named; wsdashboard already imports wswhiteboard.TextTargets (pageview_conversation.go#L36-L50), so a shared resolver must be exported |
| scope.new_type_contract | yes | structured resolver result (target kind, normalized ID, label, anchor, owning-topic anchor, resolved status) and board lookup threaded into TextTargets |
| scope.test_surface | existing | existing wswhiteboard and wsdashboard Go tests plus Node and browser harnesses under wsdashboard/testdata; the ticket names no new test file |
| complexity.reuse_points | confirmed | loaded board indexes and BoardNavigationTargets (conversation_board_navigation.go#L22-L26), onPage and panelOnPage maps, existing wbref chip and data-wb-nav click path read |
| complexity.side_effect_risk | high | removes brace parsing on six render or text paths while the composer pN capsule path must stay intact, and reply cache keys change |
| risk.correctness | high | edge-case grammar, streaming tokens, nested anchors and sanitizer-preserved chips across board, logs, previews and replies |
| risk.fit | moderate | must replace parsers in two packages and keep the wb:mention composer protocol untouched |
| risk.test | high | browser jump cross product, cache invalidation and T1 downgrade round trips need harness coverage with no wref tests yet |
| risk.security_or_contract | high | generated-chip attributes must pass sanitizers without admitting forged navigation, and stored text must stay unchanged for T1 |

## Phases

Phases 1 and 2 merge to the base branch together per (1919). Each phase's
completion boundary is its rows in the verification matrix's Phase column.

### Phase 1: Shared references and complete board rendering

Implement the shared grammar, resolution, labels and plain-text projection;
replace authored brace parsing in Markdown, Parts and TextRefs. Confirm
command pass-through with all seven body/field locations and retain the
recommendation prefix rule. Cover title/log/item/link/readings, Markdown
panels and raw HTML blocks, generated-chip sanitization and picked-option
summaries. Add the structured system-event path of (1917) for board and
text projections. Use the selected visual variant for board chips in both themes.
Preserve retained source and verify T1 round trips. This slice owns board
behavior; conversation integration depends on its shared contract.

### Result (c638c2dab) - 2026-12-01

Implemented the shared parser/resolver and immutable loaded-board lookup in
`wref.go`, with canonical/custom labels for all four kinds, normalized aliases,
safe invalid/missing labels, complete-token streaming, literal code boundaries,
and generated-chip trust. Board titles, logs, every item field, picked options,
Markdown/raw HTML panels and text projections share this contract. Authored
braces are literal; attributed system producer forms resolve without changing
stored text or matchers. Query discovery/stream/current/item summaries now use
loaded-board resolution; direct entry/panel retrieval preserves exact payloads.

Verification: final-tree acceptance A below covers grammar, commands, every
board pipeline, hostile input, all literal boundaries (including nested and
self-closing nonvoid HTML), plain/system projections, browser appearance and
actual historical board round trips. The focused review contracts also passed
on w5090 (`exec_squire-murmuring-outsmart`, 0.051s board / 0.079s dashboard).
T1 and zero-I/O evidence are recorded with the final acceptance below.

### Phase 2: Conversation, previews and navigation integration

Depends on Phase 1. Supply loaded-board context to ordinary streaming and
committed replies, logs/recaps, cards and previews. Replace their separate
brace parsers, apply the (1917) system-event path to conversation logs,
recaps and cards, and teach cache dependency collection about reply references.
Preserve generated chip attributes in previews without widening HTML trust.
Extend doc-frame fragment forwarding for topic/eN. Keep composer mentions
working unchanged. Verify every target from each surface in the matrix below,
including closed-topic reveal, lazy topic mounting and session isolation.

### Result (c638c2dab) - 2026-12-01

Integrated loaded-board resolution into live/committed/segmented replies,
logs, recaps, update cards, previews, board-less rendering, and local cache
dependency fingerprints. Nested raw-HTML previews preserve shared reference
markers through HTML collapse and existing sanitization. Iframe forwarding
supports item/check, panel, entry and encoded-topic anchors with existing
origin/frame validation. Composer mention metadata/capsules remain covered.

The iframe timeout was a fixture lifecycle error: diagnostics observed a
connected zero-height placeholder, open details and visible ancestry, with no
console/page errors. The framed fixture had never received the real shell's
first shown message, so mounting correctly stayed staged. Its parent now sends
that handshake. The browser matrix reaches all five production surfaces and
open/closed/lazy targets. The expanded visual gate exposed generic update-card
anchor styles overriding chip color/weight; six generic anchor rules now
exclude the exact wbref class. The theme comparison waits for the existing
130ms transition to settle.

Verification: final acceptance A covers all 180 exact production activations,
missing/session/code/provenance guards, retained-ring compatibility, cache
refresh/isolation, and composer/Node/browser contracts. Side-by-side visual
comparison evidence below covers all five contexts in both themes, focus/hover
and the policy-header contrast override.

### Phase 3: Shipped syntax guidance and final acceptance

Depends on Phases 1-2. Replace authored-reference examples and descriptions
in canonical ws resources and generated wsflow mirrors with only the new
syntax, including paired-label examples and safe unknown-target behavior.
If 261130-refactor-drop-ws-plugin-unify-wsflow has landed first and retired
`agents-plugin/` and the mirror machinery, edit whichever canonical
resource tree exists then and run the mirror or single-package checks that
are current at that time.
Audit other shipped references, conventions, workflow manual output and
fixtures; avoid brace deprecation notices. Run wsflow mirroring/product-mode
checks and complete the cross-surface regression matrix. Record actual
commands, results, compatibility coordinates and file-operation measurements
in Result before completion.

### Result (c638c2dab) - 2026-12-01

Shipped guidance and MCP recap fixtures landed in `e2af2f7e2`. The canonical
whiteboard resource teaches only ws:wref, including all kinds, paired labels,
normalization, muted fallback and literal examples. Generated wsflow resources
and manifests match byte-for-byte. The shipped-tree audit found no additional
authored-brace teaching to change; real template placeholders and composer
mention metadata remain intact. Resource guards cover both products and
namespaces; MCP fixtures cover agent/panel summaries and literal braces.

Independent full-branch lite review read
`74725cc11..cc13e9d7e`. Its complete artifact is
`C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@439570fb/review-paths/5bc5bed2-01-findings.md`.
There were no Critical findings and three Important findings: missing real
query-summary projection, references swallowed by enclosing preview HTML, and
self-closing literal HTML openings. All three were fixed with regressions in
`c638c2dab`; focused checks passed. The one-pass lite allocation requires no
second review. No introduced review finding remains unresolved.

#### Fresh final-tree acceptance

All runtime verification ran on w5090 against `c638c2dab`, never on Windows.
Each group used `bash D:/sys_lock.sh remote w5090 run <label> 25 --sync`
with worktree `D:/Workspace/Repos/.ws-worktrees/devenv/chowder-pectin-wince`,
then `-- '<remote command>'`. PATH prepended `$HOME/.local/node/bin` and
`$HOME/sdk/go/bin`. A additionally exported:

```sh
WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright
PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright
WS_WREF_ARTIFACTS=$PWD/wref-artifacts
WS_WREF_COMPAT_SOURCE=/storage/sys-lock/src/bb2cab0bf0056efcfcbfcb52
```

A (`wref-final-core`, `exec_limpness-covenant-drab`) ran from
`agents-plugin-tool`, chained with `&&`:

```sh
go vet ./internal/wsxmlcmd ./internal/wswhiteboard ./internal/wsdashboard ./internal/mcp ./internal/wsdoc ./internal/wsi18n ./internal/wsrsrc
go test ./internal/wsxmlcmd ./internal/wswhiteboard -skip "^(TestCodeBlocksScriptReachesEveryPageAndFrame|TestPillGrowBrowser)$" -count=1
go test -short ./internal/wsdashboard -skip "^TestCSSClassesDoNotCollideAcrossModules$" -count=1
go test ./internal/wsdashboard -run "^TestWref" -count=1 -v
go test ./internal/wsdashboard -run "Test(ConversationBadgeNavigationNode|SplitReply|InlineCapsules|ComposerInline|OutboxBubble|ComposerOutbox|MessageCarriesMentions|MessageEntryMentions|FrameInlineClient)" -count=1 -v
go test -tags heavy ./internal/wsdashboard -run "^Test(InlineCapsulesBehavior|ComposerInlineWireAndHelpers)$" -count=1 -v
```

A result: PASS, exit zero; all 10,583 output bytes read. XML 40.571s, board 221.234s, dashboard short 51.322s, Wref 74.293s (browser 73.66s), selected Node/browser 7.053s, heavy contracts 0.177s.

B (`wref-final-resources`, `exec_sagging-unluckily-agreed`) first ran
`python3 agents-plugin-tool/scripts/generate-package-assets.py` from the root,
then, from `agents-plugin-tool`, chained:

```sh
go test ./internal/mcp -skip "^Test(ClaudeSpawnIdiomRendersAtEverySite|SpawnIdiomSitesListIsComplete)$" -count=1
go test ./internal/wsdoc ./internal/wsi18n ./internal/wsrsrc -count=1
```

It then ran `python3 -m unittest discover agents-plugin-wsflow/tests` from the
root. B result: PASS, exit zero; all 710 output bytes read. MCP 321.634s, wsdoc 5.429s, wsi18n 6.965s, wsrsrc 1.199s; wsflow Python 22 tests in 4.351s, two skips. Regenerating embedded inputs is the
documented source-test prerequisite in `ws-mcp.md`; stale warm-checkout assets
had caused two settings-catalog failures, which passed with fresh generation.
They are environment failures, not baseline exclusions.

C (`wref-final-css`, `exec_calamity-daytime-varmint`) ran
`go test ./internal/wsdashboard -run '^TestCSSClassesDoNotCollideAcrossModules$' -count=1`.
C result: exit one with exactly the five documented baseline collisions below, zero new wbref collisions; all 1,887 final CSS output bytes read. The prior actual old/current comparison
(`exec_dwelling-mud-custody`, all output read) reported exactly the same five
baseline names: `bot-btn`, `btn`, `gear`, `rfoot`, `shell-bottom`, with zero new
wbref collisions. The earlier introduced active-modifier collision is fixed.

D (`wref-final-generated`, `exec_math-overstay-discard`) ran after B:

```sh
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
cd agents-plugin-tool
go vet ./internal/wsxmlcmd ./internal/wswhiteboard ./internal/wsdashboard ./internal/mcp ./internal/wsdoc ./internal/wsi18n ./internal/wsrsrc
```

The generator check and vet were chained with `&&`. D result: PASS, exit zero;
all 363 output bytes read. This verifies the fresh generated package inputs.

Baseline classification: two existing board failures were previously reproduced
at the base and remain excluded: asset-adjacency expectations in
`TestCodeBlocksScriptReachesEveryPageAndFrame`, and removed pill wrappers in
`TestPillGrowBrowser`. The existing iframe-anchor test's topic expectation was
updated for this ticket's intentional e/topic support; it passes with metadata
and modifier-key guards. Unfiltered MCP initially exposed two stale-asset
settings failures plus `TestClaudeSpawnIdiomRendersAtEverySite` and
`TestSpawnIdiomSitesListIsComplete`. An exact `74725cc11` archive on w5090,
with embedded assets regenerated, passed both settings tests and reproduced
only those two unrelated explore/spawn-guidance failures
(`exec_amiss-salaried-trailside`, all 5,784 bytes read). Their source/guidance
is untouched. Final B excludes only those two tests; unrelated code is unchanged.

Matrix coverage (A/B are the fresh groups above):

| Matrix row | Evidence |
|---|---|
| Grammar/resolver | A board `TestWrefGrammarAndResolution` |
| Literal/streaming boundaries | A board literal/nested/incomplete/large/entity tests; dashboard reply modes |
| Command parsing | A XML `TestWrefBodiesPreserveForeignNamespaceAndBoundaries`; board command pass-through |
| Board rendering | A every-pipeline, board-fields/retained-entry and picked-chip tests |
| Sanitizers | A render-boundaries/trust and encoded-forgery tests; dashboard preview/trust plus nested HTML |
| Text consumers | A real query-summary projection and canonical/custom text tests; B MCP authored-reference restore fixtures |
| System events | A historical/missing and text/system projection; dashboard provenance |
| Board-less RenderText | A dashboard reply-mode no-board cases, both raw/escaped |
| Conversation | A reply modes/segments, logs/recaps/preview and nested HTML |
| Cache | A board folded-history dependencies; dashboard refresh/isolation |
| Compatibility | A actual old/new board and conversation historical tests, both writer directions |
| Browser jumps | A 180 exact-target activations across 3 modes, 5 surfaces, 4 kinds, 3 inputs |
| Appearance | A board dark/light appearance; five production-context style/focus/hover checks |
| Chromium mockup parity | A captures plus manual side-by-side comparison below |
| Composer boundary | A selected composer/capsule/outbox/mention/browser/Node and two heavy contracts |
| Performance | A loaded-board render/update wrapper delta zero; dependency-local cache tests; source audit |

T1 evidence: actual old source is `aabd332e8`, not an emulated parser. Both
old-write and new-write paths exercise old parse/store/load/render, an unrelated
old write, and new reopen. Exact item JSON/log/panel source and retained reply
source survive; chips recover and authored braces remain literal. Old and new
board writers retain JSON strings and separate panel text
(`board_db_write.go:155-178,270-294`); readers restore it at
`board_db_import.go:177-208`. Ring writers marshal retained entries at
`wslive/ring_store.go:705,998`, and segment readers unmarshal at `:479`;
public `ReadRingPage` is `ring.go:218`. These storage paths and system-event
producers/matchers are unchanged by this branch.
New display-only paths are `wref.go:39,201,233,394,450,541`,
`store.go:401,406`, and real query summary routing in `query_entries.go:449`.
No schema, protocol, argument or version fence changed; no reference DB exists.

Performance: loaded board + chat reference render/update measured 3133 before and 3133 after, delta zero. Counters cover project wrappers, not raw OS or
third-party calls; source inspection supplements them. Lookup, parsing,
projection and dependency collection use only already-loaded memory and invoke
no filesystem or subprocess operations. No new polling, idle frames, or broad
DOM replacement was added. Runtime was remote per V3 policy; no Windows AV
latency claim is made.

Visual evidence: A fetched `wref-artifacts` into
`C:/Users/user/AppData/Local/Temp/wref-final`. The linked approved reference is
`ai-docs/assets/mockups/261201/wb-wref-chips/index.html`, Variant A. Its actual
Chromium render was captured, rather than recreating a CSS-only reference.
For both `dark` and `light`, manual comparison used these production/reference
capture pairs under that directory:

| Context | Production capture | Approved mockup capture |
|---|---|---|
| 1 | `production-{theme}-1-topic-question.png` | `mockup-{theme}-context-1.png` |
| 2 | `production-{theme}-2-panel-options.png` | `mockup-{theme}-context-2.png` |
| 3 | `production-{theme}-3-lead-chat.png` | `mockup-{theme}-context-3.png` |
| 4 | `production-{theme}-4-update-card.png` | `mockup-{theme}-context-4.png` |
| 5 | `production-{theme}-5-edge-cases.png` | `mockup-{theme}-context-5.png` |

Compared all ten production captures in the table vs their corresponding approved mockup captures: match. Also compared `comparison-dark.jpg` and `comparison-light.jpg` vs the linked Variant A reference: match. The comparison covers the chip treatment within each
real context: borderless tonal fill, semantic accents/icons, typography,
ellipsis, muted missing labels, code/brace adjacency, visible keyboard focus,
hover lift and the high-contrast policy-header override. Fixture prose, target
numbers and container dimensions differ. Computed-style checks independently
assert all kinds in both themes and each production context; focus/hover
captures and `visual-evidence.json` supplement manual comparison.

Local final checks: `git diff --check 74725cc11` passed; UTF-8/LF/no-NUL scan
passed all 57 changed text files; no Co-Authored-By trailer exists in the branch.
Canonical/generated whiteboard guidance and manifests compare byte-identical.
Final cleanup: removed `D:/Temp/wref-board-matches.txt`, `D:/Temp/wref-compat/`
and `D:/Temp/wref-phase2/`, plus the owned stale `wref-base-check/`,
`wref-format/` and `wref-visual/` directories under the local temp directory.
Only the small final visual gate evidence is retained there (2.32 MB);
the phase-result scratch file is removed after recording.
The worktree and branch are retained for the lead; no merge, push or release.

## Verification matrix

| Area | Phase | Required cases and expected outcome |
|---|---|---|
| Grammar and resolver | 1 | Each q/p/topic/e target, p=3 and p=p3 equivalence, e=12 and e=e12 equivalence, digits-only q with `(123)`/`#123` degrading as malformed per (1918), self-closing canonical and paired custom labels; whitespace/quotes/entities; zero/multiple/duplicate/empty/malformed attributes and unknown targets degrade safely without rejecting writes |
| Literal boundaries | 1 (board), 2 (streaming) | Code spans, fenced/indented code, escaped examples and HTML code/pre remain literal; incomplete streaming tokens converge; nested links never create nested interactive controls |
| Command parsing | 1 | Paired/self-closing tags survive unescaped in panel/log/title/option/why/recommend/link; recommendation a: prefix stays required; enclosing command boundaries remain sound |
| Board rendering | 1 | All item fields including TextInline links/readings, settled picked-option chips, titles/logs, Inline, Markdown and raw HTML block paths show correct labels and navigation |
| Sanitizers | 1 (board), 2 (reply/preview) | Generated wbref survives reply and preview passes; unresolved references have no navigation; hostile labels/attributes/URLs/scripts and forged navigation are inert; sibling content after self-closing tags is preserved |
| Text consumers | 1 | TextRefs and MCP restored summaries yield canonical/custom text for all four kinds and retain authored brace literals |
| System events | 1 (board, text), 2 (conversation) | Per (1917): each item lifecycle producer (added/withdrawn/answered/commented/assumed/patched) and coalesced `Items added:` render the producer `{{N}}` as a q chip (or canonical `(N)` text) on new and historical entries, and an event whose item no longer resolves renders the muted unresolved `(N)` label; stored text and prefix matchers (OwnerAnswer, user-commented, timelineCreated, added-event lookup) unchanged; an item title containing `{{5}}` stays literal and one containing `<ws:wref>` resolves |
| Board-less RenderText | 2 | File viewer and other no-board `RenderText` callers render every reference as a muted non-navigating label (paired or textual target label) per (1920); self-closing tags do not vanish |
| Conversation | 2 | Live and committed lead replies, segmented replies, update logs, recaps, update cards and panel previews resolve consistently; previews retain custom labels rather than HTML badges |
| Cache | 2 | Reuse an existing cached reply; create/delete target, move item/panel/entry to another topic, rename topic title, then rerender and assert updated HTML. Unrelated board updates remain hits; nested blocks and session switches do not leak context |
| Compatibility | 1 | New source through old parse/store/load/render/unrelated write and back to new retains source and restores chips; brace text stays stored identically and renders raw on new; include JSON fields and separate panel body storage |
| Browser jumps | 2 | Cross product of q/p/topic/e with board, panel iframe, ordinary lead chat, update card and preview; click and keyboard activation reveal/scroll correct target in open/closed/lazy topics; missing targets do nothing |
| Appearance | 1 (board), 2 (conversation/preview) | Approved Variant A: Tonal Pill from the [tracked wb-wref-chips mockup](../../assets/mockups/261201/wb-wref-chips/index.html), dark/light themes, hover/focus/disabled, long/custom/Unicode labels, wrapped rows, inline prose and code adjacency |
| Chromium mockup parity | 3 | Capture side-by-side Chromium screenshots of the implementation and Variant A in the tracked mockup for all five contexts in both dark and light themes; confirm matching tonal fills, semantic kind accents/icons, hover lift and policy-header `.cbar .wbref` contrast override |
| Composer boundary | 2 | Matching wb:mention metadata still restores {{pN}} capsules in inbox/delivery; missing metadata remains literal; creation/draft restoration retains metadata |
| Performance | 1 (board), 2 (conversation/cache) | Zero file operations on reference render/lookup; dependency-local cache invalidation; no new polling/idle frames or broad DOM replacement |

Phase 3 also reruns every row above as the final cross-surface acceptance.
Its Result records a fresh run for each row against the final tree; earlier
phase Results may be cited only as history, not as final evidence.

Run focused unit/render/sanitizer/cache tests while implementing, then
`go test ./internal/wsxmlcmd ./internal/wswhiteboard ./internal/wsdashboard ./internal/mcp ./internal/wsrsrc`
from `agents-plugin-tool/`, plus repository wsflow/package mirror tests.
Use the existing Node/JS contract and real-browser harnesses for jump
navigation, including iframe forwarding and cache-driven rerenders.
Record exact invocations and environment-dependent browser availability;
a source regex assertion alone does not prove a working jump.

## Promotion and completion

The tracked mockup is the approved visual reference and Variant A is recorded
above. Keep the ticket in `todo/` until Sage design plus completeness reviews
pass on the populated body. All owner policy decisions above are settled. At implementation
completion every matrix row must have recorded evidence, all shipped
authored-reference teaching must use only `<ws:wref>`, and the T1 source
retention claim must hold in both version directions.

## Implementation checkpoint - 2026-12-01

This is an incomplete implementation checkpoint, not a phase Result. Retain
`impl/develop/feast-dingo-dry`; Phases 1-2 must still land together. No merge,
push, independent review, final acceptance, or ticket closure has occurred.

- Base: `74725cc11ccea19610d40901fa9206dea55414d8`.
- Board/shared-reference checkpoint: `5c86032ee5fb135f9bba1e83211dbadf2426c9a8`.
- Dashboard/context/navigation checkpoint:
  `33883b06d4bd80c76e602b1db1bc7a3b5386b53d`.
- The worker stopped under the repeated-failure rule: the new production
  browser gate failed twice at startup waiting for `.fromlead .wbref` on
  `/s/wrefopen?frame=1`. The second run changed visible to attached and added
  an HTTP preflight; the preflight found the lead bubble and generated item
  navigation, but Chromium still found no chip. Browser page URL, shell/frame
  context, and authentication need diagnosis before another acceptance run.

### Verification to date

Every runtime command below ran remotely on `w5090` through
`bash D:/sys_lock.sh remote w5090 run wref-impl 25 --sync
'D:\Workspace\Repos\.ws-worktrees\devenv\chowder-pectin-wince' -- '<command>'`.
The remote PATH prepends `$HOME/.local/node/bin` and `$HOME/sdk/go/bin`.
Playwright uses `WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright`
and `PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright`. Historical tests use
`WS_WREF_COMPAT_SOURCE=/storage/sys-lock/src/bb2cab0bf0056efcfcbfcb52`, an actual
archive of `aabd332e8`. These are checkpoint observations, not fresh final-tree
acceptance evidence.

- From `agents-plugin-tool/`,
  `go test ./internal/wsxmlcmd ./internal/wswhiteboard -run '^TestWref' -bench '^BenchmarkWrefLiteralScanner$' -benchtime=1x -count=1 -v`
  passed, including actual historical board round trips, literal boundaries,
  command fields, system projections, sanitizers and both-theme computed-style
  parity. `go vet ./internal/wsxmlcmd ./internal/wswhiteboard` passed.
- `go test ./internal/wsxmlcmd ./internal/wswhiteboard -skip '^(TestCodeBlocksScriptReachesEveryPageAndFrame|TestPillGrowBrowser)$' -count=1`
  passed (42.132s / 265.778s). Both exclusions were independently confirmed in
  the base: the code-block test assumes adjacent form/code assets although
  `topicClose` intervenes, and pill teardown removes the wrappers that the
  browser fixture expects to retain.
- Updated appearance-only
  `go test ./internal/wswhiteboard -run '^TestWrefTonalAppearanceBrowser$' -count=1 -v`
  passed in Chromium, dark and light (2.570s). No five-context production
  screenshots or visual comparison were completed.
- `go test ./internal/wsdashboard -run 'Test(WrefDashboard|ConversationLog|ConversationBoard|ConversationBadge|SplitReply)' -count=1 -v`
  passed, including badge navigation, render modes, previews, system provenance,
  cache refresh/isolation and file-operation counters.
- `go test ./internal/wsdashboard -run 'TestWref(ConversationHistoricalCompatibility|Dashboard)' -count=1 -v`
  passed. Actual old and new ring writers, old `ReadRingPage`/`RenderText`, an
  unrelated old append, and new reopen retained exact source and restored all
  four chips. The measured loaded-board/chat render/update wrapper counters
  were 9 before and 9 after (delta zero; an earlier run measured 173/173).
  Counters omit raw OS/third-party operations; source audit supplements them.
  Windows antivirus latency was not measured.
- `go test -short ./internal/wsdashboard -skip '^(TestCodeBlocksScriptReachesEveryPageAndFrame|TestPillGrowBrowser)$' -count=1`
  failed `TestCSSClassesDoNotCollideAcrossModules`; chained dashboard/MCP vet
  therefore did not run. Five generic overlaps (`bot-btn`, `btn`, `gear`,
  `rfoot`, `shell-bottom`) exist in the base. A distinct **introduced** overlap
  is `.wbref.is-active` in `wswhiteboard/assets/page.css`, conflicting with
  dashboard composer `is-active`; fix that modifier rather than classifying
  the whole failure as baseline.
- `go test ./internal/wsdashboard -run '^TestWrefProductionBrowser$' -count=1 -v`
  failed twice before navigation assertions: `exec_gimmick-faucet-cardigan`
  (visible timeout) and `exec_schematic-rephrase-morse` (attached timeout),
  both approximately 13.9s. No screenshots were produced.

Phase 2 command transcripts and full outputs are retained locally at
`D:/Temp/wref-phase2/verification.log` (45,319 bytes, read in full by the
worker); the browser diagnostic is remote
`/tmp/wref-phase2-acceptance/browser.log`. Phase 1 command records are in the
checkpoint commit's AI Context and delegated execution logs
`exec_lifter-islamist-bruising` and `exec_glutton-cosponsor-valid`.

### Remaining work for retry

1. Diagnose the repeated browser startup failure before rerunning the gate;
   its activation cross product, lazy/closed destinations, guards and session
   assertions have not executed.
2. Fix the introduced CSS modifier collision. Complete the shared scanner's
   nested raw `<code>`/`<pre>` protection: the current single literal-state
   string can end outer protection at an inner closing tag, a comment, or a
   closing-tag string inside quoted markup. Add regressions for raw/escaped
   HTML and plain projections, with valid references outside the literal
   region. Audit incomplete quoted openers for repeated EOF scanning.
3. Complete Phase 3 canonical syntax guidance, generated resource manifest and
   wsflow mirror, MCP summary/browser fixtures, and product-mode/package checks.
   Authored brace teaching is still present in shipped resources; preserve
   composer mention metadata and stored system-event producer forms.
4. Complete the remaining Node/composer/outbox suites and MCP/dashboard vet,
   obtain independent lite review, then run every matrix row fresh against
   the final tree. Capture and inspect all five approved mockup contexts in
   both themes against actual production, including hover/focus and `.cbar`.
5. Record completed phase Results in order and close through `tickets.close`
   only after the acceptance requirements are met.

Dogfood follow-up reported to the lead: Windows `exec.shell` silently cut a
long command near 8 KiB and returned exit zero with a missing-heredoc warning.
Bounded chunks and explicit saved-file checks recovered the source; tooling
changes were outside this ticket. Generated NULs, a missed log restoration,
and an invalid test fixture were corrected before the passing focused runs.

## Authorized retry checkpoint - 2026-12-01

The lead authorized a technical retry from `573a5847e`. Commit
`40f4ed20da4114b49b228818f7d60360e5900d19` replaces the introduced
`.wbref.is-active` selector with `.wbref.wbref-active`, protects nested raw
code/pre elements and closing-tag text inside comments/quoted attributes,
and stops repeated scanning of incomplete markup tails. Added regressions
cover seven nested-literal cases and two large incomplete-input cases.
The CSS collision suite has not been rerun since this correction; the five
previously identified baseline overlaps remain outside this change.

The original browser startup issue was a fixture error: `dashboard.js`
redirects a top-level `?frame=1` document into the shell. The fixture now
uses a real parent iframe, matching the working browser harnesses. Startup
diagnostics include page/frame URLs, console events, page errors, and
conversation DOM state. The original startup timeout is resolved.

Verification during the retry used the same remote wrapper and PATH above:

- `go test ./internal/wswhiteboard -run '^TestWref' -count=1 -v` and
  `node --check internal/wsdashboard/testdata/wref-browser.cjs` passed
  (`exec_recent-entire-unloader`, exit zero, all 7,395 output bytes read).
  Board tests took 1.165s, including the new nested literal and incomplete
  tail cases. Appearance and historical compatibility tests skipped because
  their environment variables were absent; this was focused verification,
  not final acceptance.
- With the documented Playwright environment and
  `WS_WREF_ARTIFACTS=/tmp/wref-phase2-acceptance`,
  `go test ./internal/wsdashboard -run '^TestWrefProductionBrowser$' -count=1 -v`
  passed the twelve open-board q/p/topic/e activations (click, Enter, Space),
  then timed out waiting for the source panel iframe
  (`exec_brittle-stupor-strike`, exit one, 15.412s).
- Static analysis showed `mountFrame` replaces its placeholder and copies
  its attributes onto the iframe. The fixture selector was corrected from
  `[data-doc-key="entry:e201"] iframe` to
  `iframe[data-doc-key="entry:e201"]`, and the opened panel is scrolled into
  view to allow viewport-based mounting.
- The same browser invocation again passed the twelve open-board actions
  but timed out waiting for that iframe to be visible
  (`exec_gag-duchess-spider`, exit one, 16.300s; all 1,324 output bytes read).
  This repeated iframe-availability failure triggers the worker retry stop.
  The exact mounting/fixture cause remains unresolved; no further runtime
  retry was attempted. No screenshots or visual-parity evidence were produced.

The branch and worktree remain retained without merge or push. Phase 3
guidance, generated mirrors and MCP fixtures remain unchanged. Independent
review, the remaining browser cross product, fresh final-tree acceptance,
phase Results, ticket closure, and final temporary-artifact cleanup remain
pending. No phase is claimed complete by this checkpoint.


## Resolution (2026-12-01)

All three phases are complete. Fresh w5090 acceptance, actual historical T1 round trips, zero file-operation delta, 180 browser activations, all ten Variant A comparisons, shipped mirrors and independent lite-review fixes are recorded in the phase Results. The five CSS collisions and two excluded tests each in board and MCP are documented pre-existing baselines; no introduced finding remains. Ticket verification passed with a Sage freshness warning, explicitly accepted: comparison to the approved base confirms Decisions, Constraints, phase plans and the verification matrix are unchanged; only implementation Results/checkpoints were added. The clean implementation branch and worktree remain retained for the lead without merge, push or release.

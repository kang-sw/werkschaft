---
title: "화이트보드·대화 통합 참조 문법 <ws:wref> 도입 및 {{123}} 제거"
sage-review-design: required
sage-review: required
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
  `{{p3}}` parser/renderer behavior immediately. Past entries containing
  these strings show literal raw text. Shipped playbooks, manuals and
  conventions document only `<ws:wref>`; include no deprecation wording,
  migration notice, compatibility alias, or dual-syntax teaching.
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
  A treatment consistently across all five mockup contexts; the tracked
  reference above is authoritative for side-by-side Chromium verification.
- **Compatibility: T1 (display-degraded).** Keep stored text, schema, tool
  arguments and command envelopes unchanged. Older renderers lack the chip
  interpretation and may escape, ignore or unwrap the unknown tag depending
  on surface. Their read/render paths do not mutate stored source. New
  renderers interpret `<ws:wref>` and display old brace references literally.
  No conversion of historical bodies or release lockout is authorized.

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

## Phases

### Phase 1: Shared references and complete board rendering

Implement the shared grammar, resolution, labels and plain-text projection;
replace authored brace parsing in Markdown, Parts and TextRefs. Confirm
command pass-through with all seven body/field locations and retain the
recommendation prefix rule. Cover title/log/item/link/readings, Markdown
panels and raw HTML blocks, generated-chip sanitization and picked-option
summaries. Use the selected visual variant for board chips in both themes.
Preserve retained source and verify T1 round trips. This slice owns board
behavior; conversation integration depends on its shared contract.

### Phase 2: Conversation, previews and navigation integration

Depends on Phase 1. Supply loaded-board context to ordinary streaming and
committed replies, logs/recaps, cards and previews. Replace their separate
brace parsers and teach cache dependency collection about reply references.
Preserve generated chip attributes in previews without widening HTML trust.
Extend doc-frame fragment forwarding for topic/eN. Keep composer mentions
working unchanged. Verify every target from each surface in the matrix below,
including closed-topic reveal, lazy topic mounting and session isolation.

### Phase 3: Shipped syntax guidance and final acceptance

Depends on Phases 1-2. Replace authored-reference examples and descriptions
in canonical ws resources and generated wsflow mirrors with only the new
syntax, including paired-label examples and safe unknown-target behavior.
Audit other shipped references, conventions, workflow manual output and
fixtures; avoid brace deprecation notices. Run wsflow mirroring/product-mode
checks and complete the cross-surface regression matrix. Record actual
commands, results, compatibility coordinates and file-operation measurements
in Result before completion.

## Verification matrix

| Area | Required cases and expected outcome |
|---|---|
| Grammar and resolver | Each q/p/topic/e target, p=3 and p=p3 equivalence, self-closing canonical and paired custom labels; whitespace/quotes/entities; zero/multiple/duplicate/empty/malformed attributes and unknown targets degrade safely without rejecting writes |
| Literal boundaries | Code spans, fenced/indented code, escaped examples and HTML code/pre remain literal; incomplete streaming tokens converge; nested links never create nested interactive controls |
| Command parsing | Paired/self-closing tags survive unescaped in panel/log/title/option/why/recommend/link; recommendation a: prefix stays required; enclosing command boundaries remain sound |
| Board rendering | All item fields including TextInline links/readings, settled picked-option chips, titles/logs, Inline, Markdown and raw HTML block paths show correct labels and navigation |
| Sanitizers | Generated wbref survives reply and preview passes; unresolved references have no navigation; hostile labels/attributes/URLs/scripts and forged navigation are inert; sibling content after self-closing tags is preserved |
| Text consumers | TextRefs and MCP restored summaries yield canonical/custom text for all four kinds and retain brace literals |
| Conversation | Live and committed lead replies, segmented replies, update logs, recaps, update cards and panel previews resolve consistently; previews retain custom labels rather than HTML badges |
| Cache | Reuse an existing cached reply; create/delete target, move item/panel/entry to another topic, rename topic title, then rerender and assert updated HTML. Unrelated board updates remain hits; nested blocks and session switches do not leak context |
| Compatibility | New source through old parse/store/load/render/unrelated write and back to new retains source and restores chips; brace text stays stored identically and renders raw on new; include JSON fields and separate panel body storage |
| Browser jumps | Cross product of q/p/topic/e with board, panel iframe, ordinary lead chat, update card and preview; click and keyboard activation reveal/scroll correct target in open/closed/lazy topics; missing targets do nothing |
| Appearance | Approved Variant A: Tonal Pill from the [tracked wb-wref-chips mockup](../../assets/mockups/261201/wb-wref-chips/index.html), dark/light themes, hover/focus/disabled, long/custom/Unicode labels, wrapped rows, inline prose and code adjacency |
| Chromium mockup parity | Capture side-by-side Chromium screenshots of the implementation and Variant A in the tracked mockup for all five contexts in both dark and light themes; confirm matching tonal fills, semantic kind accents/icons, hover lift and policy-header `.cbar .wbref` contrast override |
| Composer boundary | Matching wb:mention metadata still restores {{pN}} capsules in inbox/delivery; missing metadata remains literal; creation/draft restoration retains metadata |
| Performance | Zero file operations on reference render/lookup; dependency-local cache invalidation; no new polling/idle frames or broad DOM replacement |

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

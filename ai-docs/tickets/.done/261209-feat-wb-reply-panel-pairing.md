---
title: 화이트보드 wb:reply · wb:panel 결합 카드(Option B) 및 후속 턴 점프 칩 구현
related:
  261208-feat-whiteboard-log-auto-fold-and-reply-entry: prerequisite (landed .done) introducing wb:reply (R1-a), Fold Bar B, and dashboard .wbupdate-reply
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e2d0a672e9503f38
sage-review-completeness-reviewed: e2d0a672e9503f38
completed: 2026-12-09
---

# Whiteboard `wb:reply` · `wb:panel` Pairing Card (Option B) & Later-Turn Jump Chip

## Background

Today `wb:reply` and `wb:panel` are independent stream entries with no structural link: a short summary reply and its companion long-form panel (`<ws:view>`, mockup, spec, or state) render as separate visual rows even when emitted in the same `ws/whiteboard.update` batch, forcing leads either to bloat `wb:reply` or leave users scanning for which panel a reply summarizes.

We want an additive `panel="<name|pN>"` attribute on `<wb:reply>` so leads can explicitly pair a concise reply with its target panel:
1. When `<wb:reply panel="x">` and `<wb:panel name="x">` (or matching `pN`) appear adjacently or in the same `ws/whiteboard.update` batch, render them as a single full-width **Option B paired card** (panel header toggle → always-visible embedded reply band styled with the dimmed borderless card tone → collapsible panel body) on the whiteboard and mirror that paired layout in dashboard `.wbupdate` chat summary cards.
2. When a later-turn `<wb:reply panel="pN">` references an earlier panel across intervening entries, keep the reply in its chronological position and render a clickable `re: #pN` jump chip that scrolls to the target panel and runs the header highlight flash without auto-expanding a collapsed panel.

Approved visual reference: [ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html](ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html) (plus sibling `styles.css` and `app.js`, landed at commit `2571162455`).

## Decisions

- **Additive `panel="<name|pN>"` pairing attribute on `wb:reply` (`(3011)=a`):** Extend `<wb:reply>` with an optional `panel` attribute naming a panel stem or `pN` ID, keeping `wb:panel`'s `src`, `<ws:view>`, and `wb:change` semantics completely intact and keeping the embedded reply always visible even when the panel body is collapsed.
  - *Rejected:* Embedding a summary attribute on `wb:panel` (breaks `src`/`wb:change` ergonomics and mixes one-shot reply prose into versioned panel state) or merging `wb:reply` and `wb:panel` into a single command (breaking XML change).
- **Same-batch/adjacent paired card + later-turn chronological jump chip (`(3012)=a`):** When a `<wb:reply panel="...">` and its target `<wb:panel>` arrive in the same `ws/whiteboard.update` batch (in either order) or are immediately adjacent, render them together as one paired card. When a later-turn reply references an earlier panel after intervening entries, keep the reply in chronological order and display a clickable `re: #pN` jump chip (and mirror the same chip in dashboard `.wbupdate-reply-foot`).
  - *Rejected:* Pulling later-turn replies backward into the original panel card (breaks chronological stream reading) or rendering chips only without a paired card (fails to visually bind same-turn summary + detail).
- **Approved v2 full-width Option B layout with dimmed borderless card tone (`(3013)=a`, `(3041)=b`):** Adopt **Option B** from the approved v2 mockup (`ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html`, commit `2571162455`):
  - Full-width paired card aligned from the left avatar column edge to the right edge of `.history-live` (`0px` left offset, matching `.entry-panel` and `.wb-lfold`).
  - Single unified `.entry-panel` paired card containing: (1) panel header toggle `button[aria-expanded]` (replacing `<summary>` so the sibling reply band stays visible when collapsed), (2) always-visible embedded reply band (`.wb-rabout` quote + `.wb-rbody` prose) aligned with the dimmed borderless card tone used by question/item & reply surfaces (no outer border), and (3) collapsible panel body (`.entry-body.doc-body`).
  - Dashboard `.wbupdate` chat summary mirrors Option B: panel bar on top → always-visible reply band → 4-line faded body preview (when expanded/available).
  - *Rejected:* Option A (reply strip docked above a native `<details>` bar) — Option B gives a clearer single-card reading hierarchy (panel title/recap → always-visible 1-paragraph summary → optional full body).
- **Later-turn `re: #pN` jump chip scrolls and flashes without auto-expanding (`(3015)=a`):** Clicking a `re: #pN` jump chip scrolls the target panel into view and plays the `wb-flash` header highlight animation without automatically expanding a collapsed panel (preserving scroll-anchor stability on long panels / `<ws:view>`).
  - *Rejected:* Auto-expanding collapsed panels on jump-chip click — shifts viewport height abruptly when jumping to large panels.
- **Standalone feature ticket placement (`(3043)=ok`):** Tracked as standalone feature ticket `261209-feat-wb-reply-panel-pairing` (`todo/` -> `ready/` after Dual Sage review), related to landed prerequisite `.done/261208-feat-whiteboard-log-auto-fold-and-reply-entry`.
- **Compatibility tier — `T1 display-degraded` (`(3044)=ok`, `release-compatibility.md`):** `Entry.ForPanel` (`for_panel`) and `Entry.ForEntry` (`for_entry`) are additive JSON fields preserved in `Entry.unknown` by older binaries without data loss; older board readers render retained replies without pairing, but older committed-effect readers reject unknown effect keys and show diagnostics/raw fallback rather than a normal unlinked reply; retained ring Text allows new readers to recover the display (`agents-plugin-tool/internal/wswhiteboard/entry_json.go#L14-L48`, `agents-plugin-tool/internal/wslive/whiteboard_effects.go#L124-L181`). Permits patch release (no minor bump).
- **Dedicated `for_panel`/`for_entry` fields + batch-end post-pass + display-time resolution (`(3045)=ok`):** Store pairing metadata in dedicated `Entry.ForPanel` and `Entry.ForEntry` fields registered in `entry_json.go:23`, resolve same-batch forward references in a post-pass at the end of `Apply` emitting a non-blocking `out.Warnings` notice for unresolved dangling stems, and dynamically resolve cross-turn forward references at display/query time without mutating historical entries.
  - *Rejected:* Reusing `Entry.PanelID` (`wref.go:113-120` indexes every `e.PanelID != ""` into `<ws:wref>` panel maps regardless of `Kind`, polluting panel references) or hard-rejecting forward references (breaks `<wb:reply panel="x">` written before `<wb:panel name="x">` in one batch).
- **Option B production CSS tonal alignment (`(3046)=ok`):** Unify the embedded reply band and question-quote surface with production dimmed borderless card tokens — `.wb-rcard` (`color-mix(in srgb, var(--wb-primary) 5%, color-mix(in srgb, var(--wb-muted) 46%, var(--wb-card)))`, borderless, `border-radius: 8–10px`), `.wb-rabout` (`color-mix(in srgb, var(--wb-bg) 62%, transparent)`), and `.card`/`.acks`/`.checks` (`var(--wb-bg)`, `page-items.css:102`) — while preserving production `.entry-panel` header tint percentages (`page-stream.css:166-169`: 8%/12%/13%/17% + 26% spine/divider) across all three `page.css` theme blocks (light `:5-54`, dark default `:67-98`, dark pin `:99-130`).
  - *Rejected:* Mockup-only prototype tint percentages (`4%/10%/12%/15%/17%/20%`) — diverges subtly from adjacent production `.entry-panel` cards.
- **Pairing target version and cardinality (`(3047)`, technical):** A reply's `for_entry` pins one panel version: inside its own batch, the last version of the resolved `pN` written in that batch; otherwise the newest existing version at `Apply` time; a dangling stem resolved at display time binds the first version bound to that name written after the reply. Every panel version renders at its own write position (`EntryView` doc, `stream_view.go`), so the paired card is that version's row. A panel version embeds at most one reply, the earliest in write order that pairs with it; every further reply targeting the same version renders as a standalone `.wb-reply` with the `re: #pN` chip. A resolved chip scrolls to the pinned version's row, whose Historical header already links to the Newest version.
  - *Rejected:* Stacking several replies in one band (unbounded band height; departs from the approved single-band Option B mockup). Chip targeting the newest version (can land on content the reply did not describe).
- **Same-batch signal, adjacency, and paired-card placement (`(3048)`, technical):** Same batch means equal non-zero `Entry.Seq`, the per-update batch number (`entries.go` `Seq`; `history_spans.go` `retargetTimeline` already groups the last batch by `e.Seq == last.Seq` with a `Seq > 0` guard); a zero `Seq` never counts as same-batch. "Immediately adjacent" is measured over renderable entries (`renderableEntry`, `topic_facts.go`), so the hidden per-post `Panel [pN] added` system event (`panelEvent`, `stream_view.go`) never separates a pair. A same-batch pair separated by other renderable entries renders as one card at the panel version's write position, and the reply leaves its own position. The display path never holds full history (`BoardDB.displayProjectionLocked` hands the view builder a tail selection plus anchors; `TopicRange`/`rangeView` never full-load), so pairing is a whole-history fact in `streamFacts` (`collectStreamFacts`, `topic_facts.go`), following the Fold Bar B `LatestLogs` precedent: reply -> pinned panel entry, panel entry -> embedded reply, and the display-time binding of dangling stems. The tail, range, and query paths all read these facts, so a pair never splits across a tail, page, or inert-gap boundary and eager and range renders stay identical.
  - *Rejected:* Anchoring the card at the reply's position, or at the earlier of the two (moves the panel version row away from its version numbering, `#eN` version links, and unread ordering). Computing pairing in `stream_view.go` over the loaded selection (misses pairs whose halves sit in different slices), or forcing a full-history load (breaks the no-full-load display contract and `performance.md`).
- **Cross-topic `pN` references (`(3049)`, technical):** Panel IDs are board-wide (`wref.go` reference map), so `Apply` resolves a `pN` selector board-wide and stores canonical `for_panel`/`for_entry` even when the panel belongs to another topic, plus a non-blocking `out.Warnings` note that pairing is topic-local. Such a reply never pairs; it renders the resolved `re: #pN` chip, which navigates through the same target-materialization path as same-topic chips (`loadTarget` in `stream-navigation.js` already materializes deferred topics and history gaps). A name selector stays topic-local.
  - *Rejected:* Leaving a cross-topic `pN` unresolved (a permanent `· 대기 중` chip misreports an existing panel as pending). Pairing across topics (a paired card would mix two topics' streams).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **No `Entry.PanelID` reuse on reply entries:** `internal/wswhiteboard/wref.go:113-120` indexes every entry with `e.PanelID != ""` into `<ws:wref>` panel maps regardless of `Kind`; reply pairing metadata MUST use dedicated fields so `<ws:wref p="N"/>` resolution is never polluted.
- **No extra file I/O on render/query:** Pairing resolution operates strictly in memory over loaded entries and SQLite JSON fields (`performance.md`).
- **All three theme blocks in sync:** Any token adjustments in `internal/wswhiteboard/assets/page.css` MUST stay synchronized across light (`:5-54`), dark default (`:67-98`), and dark pin (`:99-130`).
- **Verification environment:** Routine Go/Playwright tests run on `w5090` via `ws/exec.locked`; Playwright browser verification MUST include a side-by-side visual/geometry comparison against `ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html`.

## Prior Art

- Whiteboard XML grammar & command application: `agents-plugin-tool/internal/wswhiteboard/commands.go:22-46`, `store.go:634-765`, `entries.go:17-67`, `reply.go:18-70`, `entry_json.go:23`.
- Whiteboard `<ws:wref>` panel map & query projection: `agents-plugin-tool/internal/wswhiteboard/wref.go:113-120`, `query_entries.go:469-493`, `stream_view.go:22-65`, `stream_render.go:12-90`, `render.go:208-337`.
- Whiteboard templates & CSS: `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:74`, `page-fold.tmpl:13`, `page.css:5-130`, `page-items.css:102-310`, `page-stream.css:152-217,302`, `page-fold.css:5-54`.
- Dashboard chat summary projection & CSS: `agents-plugin-tool/internal/wsdashboard/conversation_presentation.go:135-295`, `conversation_reply_markdown.go:19-39`, `whiteboard_preview.go:133`, `assets/dashboard-wbupdate.tmpl:6`, `assets/dashboard.tmpl:493-495`, `assets/dashboard-conv-turns.css:184-273,379-403`, `assets/dashboard-conversation.css:276-302`.
- Shipped whiteboard playbook: `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:20-54`.
- Approved Option B v2 mockup: `ai-docs/assets/mockups/261209/wb-reply-panel-pairing/` (`index.html`, `styles.css`, `app.js`, commit `2571162455`).

## Locked XML, Store, and UI Contract

### XML Command Form
```xml
<wb:reply about?="short context" panel?="panel-name|pN">brief ~1-paragraph direct answer</wb:reply>
```

### Additive Entry JSON Fields (`internal/wswhiteboard/entries.go`, `entry_json.go`)
```json
{
  "for_panel": "p248",
  "for_entry": "e5500"
}
```
- When `panel="analysis"` resolves in the same batch or against an existing panel in the topic, store the canonical panel ID (`pN`) in `for_panel` and the matched panel entry ID (`eN`) in `for_entry` (when `panel` references an unresolved forward stem, retain the raw stem in `for_panel` and leave `for_entry` empty for display-time resolution).

### Option B Paired Card DOM & Tonal Sketch
```html
<div class="wb-entry panel wb-paired-b" data-panel="pN" data-entry="ePanel" data-reply-entry="eReply">
  <div class="entry-panel">
    <button type="button" class="entry-panel-head" aria-expanded="false">
      <!-- .pmark, .entry-recap, .pmeta, .pchev -->
    </button>
    <div class="wb-pair-reply">
      <!-- optional .wb-rabout (.wb-rqi + .wb-raq) + .wb-rbody.md -->
    </div>
    <div class="entry-body doc-body" hidden>
      <!-- rendered panel HTML / <ws:view> / iframe -->
    </div>
  </div>
</div>
```
- Later-turn reply referencing an earlier panel keeps `.wb-reply` layout and renders a `.wb-rechip` button (`re: #pN` or `re: <stem> · 대기 중` when dangling).
- Only paired cards (`.wb-paired-b`) switch to the `button[aria-expanded]` header; unpaired panels keep `details.entry-panel` with `<summary>`.

### Committed-Effect Carrier Keys (`internal/wslive/whiteboard_effects.go`)
- Reply effects carry the pairing as new camelCase keys `forPanel` and `forEntry`, matching the carrier's `entryId`/`panelId` style. `panelId` is not reused: `validWhiteboardEffect` requires `PanelID == ""` on `log` effects.
- Following the `role`/`about` precedent, add both keys to the depth-3 allowlist in `whiteboardJSON`, keeping the rejection of unknown, null, and duplicate keys. `validWhiteboardEffect` accepts them only with `role=reply`, requires `forEntry` to be an `eN` ID, and requires `forPanel` to be a `pN` ID or a stem of at most 128 bytes; `NewWhiteboardEffects` crops them to those bounds.

## Prior Decisions

- 2571162455 (2026-12-09, commit): "Playwright 8-combo verified (compact/expanded x dark/light, 812px full-span, 0 errors)." — bearing: supports
- 261208-feat-whiteboard-log-auto-fold-and-reply-entry (2026-12-09, Result): "strict carrier allowlist adds only `role`,`about` at effect depth (unknown-field/null/duplicate-key rejection kept)." — bearing: constrains
- 29d73bc486 (2026-12-09, commit): "Owner decision (3000)=a delegated via Discussion lead" — bearing: supports
- c889fa497 (2026-12-09, commit): "show wb:reply chat cards in full without clamping" — bearing: constrains
- 9e7331873 (2026-12-07, commit): "Preserve no-body panel notes and version/hash navigation." — bearing: constrains
- 19af0d7c5 (2026-12-06, commit): "prevents whiteboard fullscreen overlay/diagram modal from closing on live wb:panel updates." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md |
| scope.surface | cross-module | XML reply grammar, Entry persistence, wslive effects, board SSR and dashboard projection |
| scope.new_public_symbol | yes | Entry.ForPanel and Entry.ForEntry; optional wb:reply panel attribute |
| scope.new_type_contract | yes | Additive for_panel/for_entry JSON members and committed-effect pairing metadata |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/reply_test.go, stream_test.go; agents-plugin-tool/internal/wsdashboard/conversation_reply_test.go, whiteboard_effects_browser_test.go |
| complexity.reuse_points | confirmed | Entry unknown-member preservation, EntryPage.Segments, WhiteboardCard, existing reply templates and tonal CSS read from HEAD |
| complexity.side_effect_risk | high | Pairing changes immutable-entry batch finalization, effect publication, history grouping and panel interaction state |
| risk.correctness | high | Forward resolution, exact panel versions, chronology and history-page boundaries must agree |
| risk.fit | high | Existing details-based navigation, fullscreen and lazy frames must work with the new button header |
| risk.test | high | Board/chat parity, old-reader recovery and light/dark browser geometry require integration coverage |
| risk.security_or_contract | high | XML validation and strict effect-carrier allowlist must preserve bounded sanitized rendering and T1 recovery |

## Phases

### Phase 1: XML Grammar, T1 Store Pairing Metadata, Batch/Display Resolution, and Playbook Guidance

Add `panel` attribute support to `wb:reply`, store dedicated T1 pairing fields, resolve same-batch and cross-turn references cleanly, and document the feature in `whiteboard.md`.

- **XML grammar & parsing (`internal/wswhiteboard/commands.go`):**
  - Add optional `panel` attribute to the `"reply"` command spec (`agents-plugin-tool/internal/wswhiteboard/commands.go#L33`), validating non-empty trimmed UTF-8 (`<= 128` bytes is a new reply-selector limit; existing panel names are trimmed and checked for non-emptiness, while panel IDs match `^p[1-9][0-9]*$`: `agents-plugin-tool/internal/wswhiteboard/entries.go#L154-L164`).
- **Store model & batch post-pass (`entries.go`, `entry_json.go`, `reply.go`, `store.go`):**
  - Add `ForPanel string` (`json:"for_panel,omitempty"`) and `ForEntry string` (`json:"for_entry,omitempty"`) to `Entry` and register both in `entry_json.go:23` (never touch `Entry.PanelID` on reply entries).
  - In `applyReply` (`reply.go`), store the requested `panel` attribute without rejecting forward references.
  - At the end of the `Apply` batch loop (`store.go`), run a post-pass resolving every newly added reply's `panel` reference against panels created earlier or later in the same batch and existing topic panels (a `pN` selector resolves board-wide per `(3049)`), populating canonical `ForPanel` (`pN`) and `ForEntry` (`eN`). Emit a non-blocking warning in `out.Warnings` (surfaced by `whiteboard_tools.go`) when a `panel` reference remains unresolved at batch end.
  - Preserve `ForPanel` / `ForEntry` in SQLite `entries.entry_json` and `wslive` committed effect metadata so dashboard chat cards receive the exact pairing info without extra file I/O.
- **Display-time resolution & `whiteboard.query` (`topic_facts.go`, `board_db_display.go`, `range_summary.go`, `range_rows.go`, `query_entries.go`):**
  - Dynamically resolve cross-turn forward references (e.g., Turn 1 reply `panel="analysis"` followed by Turn 2 `<wb:panel name="analysis">`) at display/query time without mutating historical Turn 1 entries.
  - Compute the `(3047)`/`(3048)` pairing as whole-history facts in `streamFacts`/`collectStreamFacts`: reply -> pinned panel entry, panel entry -> embedded reply, and dangling-stem bindings. Bump `summaryFormat` to 7 (`board_db_display.go`; format 6 added `LatestLogs`), and carry the facts through `rangeFactsLocked`/`rangeEntryFact` (`range_summary.go`) and `rangeView` (`range_rows.go`), so tail, range, and `query_entries.go` reads agree without a full-history load.
  - Expose resolved `panel pN` (or unresolved stem) in `whiteboard.query` output for reply entries.
- **Shipped playbook documentation (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`):**
  - Document `panel?="name|pN"` on `wb:reply` and explain same-batch paired card vs later-turn `re: #pN` chip behavior cleanly (host-neutral, downstream-first per `shipped-surface-boundary.md` and `skill-authoring.md`).
- **Verification:**
  - Unit tests in `internal/wswhiteboard` covering: `panel` attr parsing/validation, same-batch reply-before-panel & panel-before-reply resolution, unresolved dangling non-blocking warning, cross-turn display-time resolution, `(3047)` version pinning (multiple versions of one `pN` in a batch pin the last; an existing panel pins its newest version at `Apply`), `wref.go` isolation (reply never shadows `<ws:wref p="N"/>`), T1 round-trip preserving unknown/additive fields, and `whiteboard.query` projection.
  - Pairing facts: a reply in the tail whose panel sits in an inert gap or older range (and the reverse) still resolves; the range render stays byte-identical to eager rendering (`eagerRangeOracle`, `range_rows_test.go`); no test path records an `entries-full-load`; a pre-format-7 display summary rebuilds.
  - Effect carrier: `forPanel`/`forEntry` accepted only with `role=reply` and within the bounds above; null, duplicate, or out-of-bounds values rejected.
  - T1 downgrade evidence in `internal/wslive`: an effect carrying the new pairing keys is rejected by the pre-change strict allowlist (`whiteboardJSON`) and renders through `WhiteboardEffectsFallback` without data change, while the new decoder restores the pairing from the same retained ring Text.
  - `go test -race` on `w5090` for `./internal/wswhiteboard/...`, `./internal/wslive/...`, `./internal/mcp/...`.

### Result (e047b4366) - 2026-12-09

Landed in four commits on `impl/develop/afar-audio-palm` (`9783f7742..e047b4366`):
- `e90eff6f5` spine: `Entry.ForPanel`/`ForEntry` (`for_panel`/`for_entry`, registered in `entry_json.go`), `Effect.ForPanel`/`ForEntry` (`forPanel`/`forEntry`), and `streamFacts.Replies` (reply ID → `replyPairFact{Panel,Entry,Paired}`) / `streamFacts.Embeds` (panel version ID → embedded reply ID).
- `97f29fe9b` grammar, store, and carrier: `reply` accepts optional `panel` (trimmed, non-empty, single-line valid UTF-8, ≤128 B), and `applyReply` stores the raw selector. `finishReplyPairings` (`reply_pairing.go`) runs after the command loop and pins the last version of the resolved `pN` written in the batch, or else the newest existing version. A `pN` resolves board-wide and a name topic-locally. Cross-topic pins get a topic-local warning; unresolved selectors keep the raw stem and get a non-blocking warning. It patches the emitted reply effects too. `PanelID` is never set on replies. The `wslive` allowlist and validation take `forPanel`/`forEntry` only with `role=reply` (`forEntry` must be an `eN` with a `pN` `forPanel`; a stem is ≤128 B) and crop on write. The MCP projection scrubs `ForPanel` with the existing session-key scrubber, and the quick-card lists `panel` (696 B, budget 700 B). T1 fixtures (`testdata/pre_pairing`) cover old Entry unknown-member re-emission and the old strict carrier falling back to `WhiteboardEffectsFallback` from unchanged ring Text, which the new decoder restores.
- `d2f7544cd` display facts: `collectReplyPairFacts` (`reply_facts.go`) is shared by `collectStreamFacts` and `Query`. A dangling name binds to the first matching later version, and historical entries are never mutated. A reply pairs only if it pins a version in the same topic and either has the same non-zero `Seq` or sits next to it in renderable order; each version takes the earliest qualifying reply. `summaryFormat` = 7, and formats 1–6 each rebuild once. Range facts gain keys `r`/`b`. Pair partners ride anchors, `summary.IDs`, and sparse tail shells (render-order `Position`). `rangeView` point-reads an out-of-slice embedded reply into its local `doc.Entries` without adding it to `wanted`. Query annotates `panel pN entry eN`, a quoted pending stem, or the cross-topic canonical IDs.
- `372517286` + `e047b4366` docs: `whiteboard.md` changes the syntax line and the reply-constraints line and adds a `wb:reply panel` bullet (additive edits only, host-neutral). `rsrc/manifest.json` hash refreshed.

Verification (w5090 `exec.locked`, full outputs read):
- Targeted `-v` reply-pairing, effects, facts, tail, range, and query tests: 0 FAIL / 0 SKIP.
- `go test -race ./internal/wswhiteboard/... ./internal/wslive/...`: PASS.
- `go vet` and `GOOS=windows GOARCH=amd64 go vet` for `./internal/wswhiteboard/... ./internal/wslive/... ./internal/mcp/...`: PASS.
- Path tests assert zero `entries-full-load`, exact tail spans, byte-identical eager/range HTML (`eagerRangeOracle`), and a single rebuild per old summary format.
- `WSRSRC_REGEN=1 TestGenerateRealManifest`: no drift. `go test ./internal/wsrsrc`: ok. `generate-package-assets.py` + `--check`: OK.
- Targeted `go test ./internal/mcp` (manual, playbook, golden, reply-pairing): ok. `test_shipped_surfaces_downstream_neutral`: OK (run locally; the w5090 copy has no git).

Pre-existing failures, unchanged at base `9783f7742`:
- `internal/mcp TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence:67` ("retry lost raw fields/body").
- wsflow `test_the_default_start_wait_matches_the_go_constant` (launcher 45 s vs `ensure.go` 90 s; neither file is touched).

The full `-race` run of `./internal/mcp/...` runs in the integrated Phase 2 verification.

Decisions:
- Batch membership comes from the committed reply effect IDs, because `Entry.Seq` is stamped after `Apply`.
- Phase 1 does not suppress rows: Phase 2 hides the standalone row of a paired reply in shared `streamViewFacts`, so eager and range rendering stay byte-identical.

### Phase 2: Whiteboard Option B Paired Card SSR, Jump Chip Interaction, and Dashboard `wbupdate` Mirroring

Render the approved Option B paired card on the whiteboard, wire later-turn `re: #pN` scroll+flash jump chips, mirror Option B in dashboard `.wbupdate` chat cards, and verify side-by-side against the approved v2 mockup.

- **Whiteboard stream pairing & SSR (`stream_view.go`, `stream_render.go`, `render.go`, `assets/page.tmpl`, `assets/page-fold.tmpl`, `assets/page-stream.css`, `assets/page-fold.css`, `assets/page.css`, `assets/stream-panels.js`, `assets/stream-navigation.js` (existing interaction owners; `git ls-tree -r --name-only HEAD agents-plugin-tool/internal/wswhiteboard/assets` has no `page.js`)):**
  - Detect same-batch or immediately adjacent reply+panel pairs (regardless of order within the batch) during stream view grouping so the pair renders as a single full-width Option B card (`button[aria-expanded]` header → always-visible embedded reply band → collapsible `.entry-body.doc-body`) instead of two separate rows.
  - Style the Option B paired card with 100% `.history-live` width (`0px` left offset), borderless dimmed tonal surface aligned with whiteboard question/item & reply cards (`.wb-rcard` / `.wb-rabout` / `.card`), and synchronized light/dark/dark-pin theme tokens in `page.css`.
  - Keep non-adjacent later-turn replies in chronological `.wb-reply` position with a `.wb-rechip` jump chip (`re: #pN`, or `re: <stem> · 대기 중` when dangling). Clicking a resolved `.wb-rechip` scrolls the target panel into view and triggers `wb-flash` on its header **without** auto-expanding a collapsed panel (`(3015)=a`).
  - Ensure all existing panel actions (`.d-max`/`.d-min`, `.pfmention`, version links, unread `.wb-panel-updated`/`.wb-panel-pending`, `<ws:view>` / `doc-frame` lazy mount on expand) work identically on paired cards with `button[aria-expanded]`; unpaired panels keep `<details>` unchanged. Sites tied to `<details>` that must gain a paired-card branch: `stream-panels.js` (`panel.open`, `details.entry-panel` selectors), `stream.js` (`.entry-panel[open] .doc-frame`), the `[open]` selectors in `page-panels.css`, and `stream-navigation.js` (`openTarget`/`loadTarget` set `panel.open = true`).
  - The `.wb-rechip` click reuses `loadTarget`'s materialization (deferred topics, history gaps, lazy fetch) and flash, but skips the panel-opening steps (`openTarget`'s panel branch and `loadTarget`'s `panel.open = true`), keeping `(3015)`'s no-auto-expand rule; ordinary `#pN`/`<ws:wref>` navigation keeps opening panels as today.
  - Batch input header: `collectTimelineFacts` sets `FirstBatch[e.Seq]` to a batch's first renderable entry (`topic_facts.go`), and `timeline_view.go` anchors the owner-input header on that row. When `(3048)` moves that entry (a reply written before its panel) into the panel's card, re-anchor the header to the batch's first remaining row.
- **Dashboard `.wbupdate` chat summary mirroring (`internal/wsdashboard/conversation_presentation.go`, `assets/dashboard-wbupdate.tmpl`, `assets/dashboard.tmpl`, `assets/dashboard-conv-turns.css`, `assets/dashboard-conversation.css`):**
  - Group same-batch paired `wb:reply` + `wb:panel` rows in `WhiteboardCard` into an Option B mirrored card (panel bar → always-visible dimmed borderless reply band → 4-line faded body preview).
  - Render `re: #pN` jump chip in `.wbupdate-reply-foot` for later-turn panel references.
- **Verification:**
  - Go SSR/presentation tests in `internal/wswhiteboard` and `internal/wsdashboard` for paired grouping (both orders), later-turn non-adjacent separation, dangling chip rendering, and dashboard `WhiteboardCard` Option B output.
  - `(3047)`/`(3048)`/`(3049)` cases: a second reply to an already paired version renders standalone with a chip; a moved first-of-batch reply keeps the batch input header on the batch's first remaining row; a cross-topic `pN` reply renders a resolved non-pending chip and never pairs; a same-batch pair separated by other renderable entries renders at the panel version's position; the hidden panel event does not break adjacency; a zero-`Seq` reply never same-batch pairs; a pair straddling a `HistoryWindow` chunk or inert-gap boundary still renders as one card.
  - Playwright browser tests on `w5090` covering dark & light themes, collapsed & expanded Option B toggle (`aria-expanded`, reply stays visible when collapsed, body height collapses to 0), full-width `0px` left offset matching `.entry-panel`/`.wb-lfold`, `re: #pN` click scrolling + `wb-flash` without expanding collapsed target (including a target inside an unloaded history gap), unpaired panels still toggling via `<details>`, and **side-by-side visual screenshot comparison against `ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html`**.
  - `go test -race` on `w5090` across `./internal/wswhiteboard/...`, `./internal/wsdashboard/...`, plus `GOOS=windows go vet ./...`.

### Result (9fb36dec6) - 2026-12-09

Landed on `impl/develop/afar-audio-palm` (`bc49c78dc..9fb36dec6`):
- `136ddb2026` whiteboard SSR:
  - A paired reply renders inside its panel version's card: `article.wb-entry.panel.wb-paired-b` > `div.entry-panel`, containing `button.entry-panel-head[aria-expanded]`, then `span.entry-panel-tools`, then the `div.wb-pair-reply#eR` band, then `.entry-body.doc-body`. The new `assets/page-pair.tmpl` holds this markup. Unpaired `<details>` markup is byte-identical to base.
  - Shared `streamViewFacts` hides the paired reply's own row before pagination. Eager and range renders therefore stay identical (`eagerRangeOracle`). The batch input header moves to the batch's first remaining row.
  - Standalone replies gain `.wb-rfoot`. A resolved chip is `button.wb-rechip[data-jump][data-panel]`; a pending chip is `span.wb-rechip.pending[aria-disabled]` (`대기 중`). All 11 locales have the strings.
- `a0d7eb9d44` whiteboard JS/CSS:
  - A shared disclosure helper, `window.wbPanel` (`isPanelOpen`/`setPanelOpen`, firing a synthetic `toggle`), now drives panel state, persistence, live morph, navigation, folds, panel diff, viewer and card find.
  - The header button toggles the card. A `.wb-rechip` click reuses `loadTarget` with `opts.quiet`: it materializes, flashes and scrolls without unfolding. `#eR` lands on the band without opening the card.
  - CSS in `page-stream.css`/`page-fold.css` keeps the production 8/12/13/17% header tints and the 26% divider, plus the `.wb-rcard` band and `.wb-rabout` surfaces. No `page.css` token change.
- `20f81650f8` dashboard `.wbupdate`:
  - `WhiteboardCard` merges into a panel row the first reply, in write order, whose `forEntry` equals that row, in either batch order. The card shows the panel bar (`button[aria-expanded]`), an always-visible reply band, then a 4-line faded preview.
  - Further replies and pins to panels outside the card get a `.wbupdate-rechip` (`data-wb-quiet`). A bare stem renders an inert `aria-disabled` span. Effects without pairing keys render as before.
- `069a06e424` dashboard-hosted board parity:
  - Paired `div.entry-panel` cards gain every panel action: fold, the `d-max`/`d-min` sheet, `pfmention`, version links, unread markers, the zoom group, lazy frame mount on expand, and the whiteboard rail sticky head.
  - They reach `window.wbPanel` through `wbPanelApi()` in `dashboard.js`, which binds `wbForm` on first use. This also fixes a first-boot TypeError in `restoreOpen` and the virtual sweep.
- `c97db24a3` review fix (performance): `whiteboard.query` annotates only the replies it prints. A canonical pin folds no history; a dangling selector folds only its own topic.
- `9fb36dec6` review fix (correctness, `(3049)`): cross-topic chips navigate board-wide.
  - Whiteboard `chipJump` calls `loadTarget(document, …, {quiet})` on a standalone page and `wbBoardJump(id, {quiet})` inside the dashboard. `boardJump` gains `quiet` and reveals state-filtered topics.
  - The conversation chip drops its source-topic `data-wb-topic`. `effectJump` with `{quiet, boardWide}` searches every board box, lazy load and closed page before it reports a missing element.
  - The stored effect shape is unchanged.

Verification (w5090 `exec.locked`, full outputs read):
- New and changed tests under `-v`: 0 FAIL / 0 SKIP. Covered:
  - `reply_pair_render_test.go`;
  - `TestReplyPairBrowser` (dark/light × 806/420 px, eager/lazy);
  - `TestReplyPairLazyTargetFragment`;
  - `TestReplyPairCrossTopicChipBrowser` (eager: loaded, gap and deferred targets; lazy `target=` fetch);
  - `conversation_reply_pair_test.go`;
  - `TestWhiteboardReplyPairBrowser`;
  - `TestBoardPairedPanelBrowser`;
  - `TestBoardCrossTopicChipBrowser`;
  - `TestQueryReplyPairingProjection`.
- Visual comparison, captures deleted afterwards:
  - compared `pair-open-light-806.png` vs `mock-b-light.png` (`index.html?opt=b&open=1&view=stream&theme=light&guides=0`): match.
  - compared `pair-open-dark-806.png` vs `mock-b-dark.png`: match.
  - Remaining differences follow from the markup contract: `#pN` sits in the tools, the band has no avatar, and the about line is boxed.
- Integrated gate (HEAD `9fb36dec6`, w5090 `-race -count=1`, `GOMAXPROCS=4 -p 2`):
  - Builds clean: frontend build ok; `go vet` and `GOOS=windows GOARCH=amd64 go vet` ok across `wswhiteboard`, `wsdashboard`, `wslive` and `mcp`.
  - gofmt: every committed blob the branch touches is clean. The `timeline_facts.go` hit came only from a CRLF working copy, now restored to LF with the same blob hash.
  - mcp `-run 'Whiteboard|ReplyPairing|WorkflowManual'`: 228 pass / 1 fail / 6 skip. The fail is the known `:67`; the skips are opt-in fixtures and measurements.
  - wslive `-run 'Whiteboard|Reply'`: 15 / 0 / 0.
  - wswhiteboard `-run 'Reply|Panel|Fold|History|TopicRange|Rail|Stream|Navigation|Chip|Query'`: 285 / 0 / 2 (opt-in skips).
  - wsdashboard `-run 'Whiteboard|Conversation|Reply|WBUpdate|Wbupdate|Navigation|Board'`: 288 / 29 / 1. All 29 failures fail identically at merge base `9783f7742`: base rerun 0 pass / 29 fail, same first error lines.
- Full-package `-race` was replaced by targeted `-run` filters, following the 2026-12-09 w5090 resource advisory (disk 98%, loadavg ~32). Full `./internal/wswhiteboard/...` `-race` ran at `136ddb2026` and `a0d7eb9d44` and passed apart from the pre-existing `TestPanelDiffBrowser`.
- Pre-existing failures, proven by base comparison:
  - wswhiteboard `TestPanelDiffBrowser:166` (identical at `bc49c78dc`).
  - 29 wsdashboard browser tests, all identical at `9783f7742`. Causes: 503 on `/api/locks` or `/api/alerts/history`; `auEpoch is not defined`; `ERR_FILE_NOT_FOUND` for `ai-docs/tickets/assets`; the board snap-deck/scroll TAP harnesses; hold/toolbar/maximize/note-typing probes.
  - mcp `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence:67`.
- Load flakes: `TestRailDragReorderBrowser` (passed 4/4 at `-count=4`) and `TestTopicStateCompactBrowser`.

Decisions:
- Interactive header controls are siblings of the disclosure button, because a link or button cannot nest inside it. Recap text is escaped.
- The embedded reply keeps its `eR` anchor on `div.wb-pair-reply`, without `wb-entry` or `data-history-anchor`. Range cut/merge therefore sees one primary row.
- Chips carry no recap, for eager/range parity.
- The dashboard chip class is `.wbupdate-rechip`, because the board's `.wb-rechip` capture handler would swallow conversation clicks. The paired bar's `#pN` is a non-link span.
- Dashboard-hosted board parity (`069a06e424`) goes beyond the ticket's listed sites, because the board embeds the same paired markup.
- Review was lite (`code-review-lite` + `code-review-performance:medium`). Each reviewer raised one Important finding, and both are fixed (`c97db24a3`, `9fb36dec6`). No Critical findings.

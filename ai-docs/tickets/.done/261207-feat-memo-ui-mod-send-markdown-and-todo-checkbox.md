---
title: "메모 UI 키 입력 개선(Enter 개행 · Ctrl+Enter 저장) 및 마크다운·TODO 체크박스 렌더링·토글"
related:
  261112-feat-ws-dashboard-rail-memo-pad: "origin of the memo pad; its 'Enter saves' and 'Text is plain; only URLs become links' decisions are reversed here by owner directive (2026-12-07) and (2713)=b"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4c040874f923fe73
sage-review-completeness-reviewed: 4c040874f923fe73
completed: 2026-12-07
---

# Memo pad: Enter newline / Ctrl+Enter save, safe Markdown rendering, and interactive TODO checkboxes

## Background

The dashboard memo pad (`#memo-pad`, `agents-plugin-tool/internal/wsdashboard/assets/memo.js`)
saves on plain `Enter` and shows saved memos as plain text with only bare URLs
linked:

- Both the add field (`#memo-input`) and the inline edit textarea attach
  `WsInput` with `keymap: "enter-save"` (`memo.js:77-102`, the keymap at
  `memo.js:80`). The `!window.WsInput` fallbacks also save on plain Enter
  (`memo.js:222-233` for edit, `memo.js:355-363` for add).
- The key hints say "Enter save / Shift+Enter newline": `KEYS_FULL` /
  `KEYS_SHORT` (`memo.js:15-16`) for the inline editor, and the add field's
  `aria-description` and `.memo-hint` in the `memopad` template
  (`assets/dashboard.tmpl:198`).
- Saved notes render through `textLinks()` (`memo.js:170-179`, called at
  `memo.js:200`): text nodes plus `<a>` for `https?://` matches. The editor
  already highlights Markdown live (`features.markdown: true`, `memo.js:83`),
  so the saved card loses formatting the user just saw while typing, and
  `- [ ]` task lists (continued by `listContinuation`,
  `ws-input.js:158-164`) cannot be checked off without opening the editor.

The owner wants memos to behave like a lightweight Markdown TODO pad: Enter
writes multi-line notes, Ctrl/Cmd+Enter saves, and saved cards show basic
Markdown with clickable task checkboxes that persist.

## Decisions

- **Owner directive (2026-12-07 10:00 KST) - `mod-send` keymap in the memo
  pad.** Both `#memo-input` and the inline edit textarea switch from
  `keymap: "enter-save"` to the existing `keymap: "mod-send"`
  (`ws-input.js:625-651`): `Ctrl+Enter` / `Cmd+Enter` (no Alt) submits
  (`ws-input.js:633-634`); plain `Enter` and `Shift+Enter` take the newline
  path, which keeps `listContinuation` including `- [ ]` task continuation
  (`ws-input.js:642-650`, `ws-input.js:158-164`). Under `mod-send`
  `WsInput` treats `Shift+Enter` exactly like plain `Enter` (both are
  `insertingNewline`, `ws-input.js:642`), so on a list line both continue the
  list; the owner directive asks for both to insert a newline while keeping
  list continuation, which is this behavior. No `Shift+Enter`-only plain
  newline is added. The IME guard
  (`e.isComposing || e.keyCode === 229`, `ws-input.js:599`) is unchanged.
  `Esc` still cancels an inline edit (`ws-input.js:604-611`). This matches
  the whiteboard `BoardPopupComposer`, which applies on `(e.metaKey ||
  e.ctrlKey) && e.key === "Enter"` (`wswhiteboard/assets/board-popup-composer.js:939-957`)
  and labels it "⌘/Ctrl+Enter" (`board-popup-composer.js:22`).
- **Owner (2713)=b - safe basic Markdown plus interactive GFM task
  checkboxes in `#memo-list`.** Rejected: (2713)=a, task checkboxes plus bare
  URL links only, which would keep saved cards unformatted while the editor
  highlights Markdown.
- **Compatibility: T0 transparent** (technical). The toggle reuses the
  existing `POST /rail/memos` `{action:"edit", id, text}` route
  (`memos.go:615-680`, edit dispatch at `memos.go:657-658`) and
  `EditGlobalMemo` (`memos.go:496-555`), which rewrites only the memo's
  `text` field and preserves unknown fields and position
  (`memos.go:521-525`); storage goes through the unchanged
  `wsmeta.Store.UpdateGlobalMemo` (`wsmeta/global_memos.go:36-49`) or the
  fallback file. The stored value remains the Markdown text after the
  server's existing leading/trailing whitespace trim (`memos.go:496-502`);
  rendering is client-only. No route, wire field, SSE payload
  (`notifyMemoChanged`, `memos.go:407-419`), schema, or config changes, so
  older and newer daemons and pages interoperate unchanged; an older page
  simply shows the same text plain.
- **Renderer reuses `window.WsMdParser`** (technical). `WsMdParser.parse(text)`
  (`md-parser.js:295-824`, exported at `md-parser.js:826-828`) returns
  `{ lines: [{ start, end, hasNewline, kind, blockClass, qDepth, indent,
  tokens: [{ start, end, cls }] }], refDefs }` with exact UTF-16 offsets
  (`flattenTokens`, `md-parser.js:257-293`). It is already loaded before
  `memo.js` on every page that mounts the pad: `md-parser.js` is part of
  `MentionScript` (`pages.go:721`, assigned at `pages.go:789`), emitted
  before `MemoScript` (`pages.go:795`) at `dashboard.tmpl:92-94`,
  `dashboard.tmpl:162-163`, and `dashboard.tmpl:547-549`. Using it for both
  the card renderer and the toggle helper gives one block/fence state
  machine for "which lines are task items" (fences at `md-parser.js:352-385`,
  indented code at `md-parser.js:387-394`, task lines at
  `md-parser.js:538-553`). Rejected: a second hand-written Markdown parser in
  `memo.js` - two fence/list state machines can disagree, and a disagreement
  makes `data-task-idx` flip the wrong line.
- **Line-based DOM, not nested list trees** (technical). The parser output is
  per source line, so each source line becomes one block element; list depth
  comes from `indent` (0-6) and quote depth from `qDepth`. Rejected: building
  nested `<ul>/<ol>/<li>` trees - the line tokenizer has no list-item
  containment or lazy-continuation model to build them from.
- **Per-memo optimistic overlay for toggles, outside `change()`** (technical).
  `change()` sets the global `busy` flag and disables `#memo-input`
  (`memo.js:306-328`), so a toggle routed through it would block the add
  draft and every other memo. The toggle keeps its own per-memo in-flight
  map instead (see Phase 1, "Toggle lifecycle"). `EditGlobalMemo` is
  last-write-wins with no revision check (`memos.go:496-555`), and each POST
  carries the memo's full text, so two in-flight toggles on the same memo
  could land out of order and drop one; one toggle in flight per memo
  prevents that. Rejected: routing toggles through `change()` (blocks the
  add field and all other edits for every click); unguarded concurrent
  toggles on one memo (lost updates).
- **Accessible structure of `.memo-text`** (technical). Today `.memo-text`
  carries `role="button"` and `aria-label="Edit memo"` (`memo.js:202`); a
  `role="button"` host makes its descendants presentational and the
  `aria-label` replaces the memo's own text as its accessible name, which
  would hide the new checkboxes and links from assistive technology. The
  host drops `role="button"` and `aria-label`, keeps `tabIndex = 0`, click
  to edit, and Enter-on-itself to edit (`memo.js:235-236`), and gets
  `aria-description="Click or press Enter to edit"`; the CSS hook
  `.memo-text[role="button"] { cursor: text; }` (`memo.css:55`) moves to a
  writable-state selector (for example `.memo-text[tabindex]`). Rejected:
  keeping `role="button"` (checkbox semantics hidden inside it).
- **Hint text** (technical): platform-neutral "Ctrl+Enter" in visible hints
  and "Ctrl+Enter (⌘+Enter on Mac) to save, Enter for a newline" in the add
  field's `aria-description`. Rejected: platform-sniffed glyphs - the memo
  hints are static strings (`memo.js:15-16`, `dashboard.tmpl:198`) and the
  pad has no platform helper today.

## Constraints

- **No `innerHTML` for memo content.** Saved text builds DOM only with
  `createElement` and `createTextNode`; raw HTML in a memo (for example
  `<b>x</b>`) stays literal text. The existing static `keys.innerHTML =
  KEYS_*` hint assignment (`memo.js:218`) carries no memo content and may
  stay.
- **Link scheme allowlist.** An anchor is created only when the destination
  parses as an absolute `http:` or `https:` URL (case-insensitive scheme);
  anchors get `target="_blank"` and `rel="noopener noreferrer"`, as
  `textLinks()` does today (`memo.js:174-175`). Every other destination
  (`javascript:`, `data:`, `mailto:`, relative, `www.` without a scheme,
  reference-style links whose URL the parser does not return) renders as
  plain text. Images (`![alt](url)`) render their alt text only and never
  load the URL.
- **Fallback without the parser.** When `window.WsMdParser` is absent the
  card renders as today (`textLinks()`), with no checkboxes, and
  `toggleTaskItem` returns `null`.
- **CSS collision safety.** Every new class in `memo.css` uses the `memo-`
  prefix declared in its header (`memo.css:1`, module entry
  `css_collision_test.go:27`), so `TestCSSClassesDoNotCollideAcrossModules`
  (`css_collision_test.go:276`) keeps passing without a new exception. New
  rules may target plain elements (`strong`, `em`, `s`, `code`, `pre`,
  `input`) only under `.memo-text`.
- **Style (`ai-docs/manuals/dashboard-style.md`).** Colors derive from the
  existing sticky-paper tokens (`--memo-ink`, `--memo-ink-soft`,
  `--memo-link`, `--memo-hue`; light and dark values at `memo.css:4-6`) and
  `--wb-*` tokens via `color-mix()`; no new hard-coded hex values, no light
  backgrounds, no high-contrast `1px` boxes around lines, list items, or code.
  Both `data-theme="light"` and the dark default must read correctly.
- **Masonry stability.** A toggle does not change a card's height (only the
  checked state and strike/muted styling change) and must not re-place any
  card: optimistic updates happen in place, and any settle-time render uses
  `render(true)` so `slots` keep every column (`memo.js:255-260`). Every
  toggle also comes back as a `ws-memos` echo, and `receive()` renders
  without `keep` today (`memo.js:303`), which would re-place cards after an
  earlier kept-placement edit; `receive()` therefore renders with `keep` when
  the incoming memo id sequence equals the current one (a text-only update),
  and re-places as today when ids are added, removed, or reordered. The
  deferred path applies the same check: `finishCancelledEdit()` applies a
  deferred payload with `render(false)` today (`memo.js:136-140`) and instead
  keeps placement when the deferred id sequence equals the current one, so
  Esc after a toggle echo deferred during an edit keeps every column.
- **Live-edit safety.** Nothing in the toggle path may rebuild `#memo-list`
  while an inline edit textarea is open (`isEditing()`, `memo.js:131-133`);
  the existing SSE deferral (`deferredMemos`, `memo.js:23-25,290-305`) stays.
- **Performance (`ai-docs/manuals/performance.md`).** Client-only change: no
  new request besides the explicit toggle POST, no timers or polling, no
  daemon I/O change. Parsing runs once per memo per render (memos are at most
  8000 bytes, `memos.go:27`); a per-text parse cache is allowed but not
  required.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`).** T0
  as recorded in Decisions; no cross-version surface changes, so no
  compatibility-table row is added.
- **Tests (`ai-docs/manuals/testing.md`).** Node harness tests use the
  existing virtual clock / promise flushing (`memo_test.cjs:73-74`), no
  real-time sleeps.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261112-feat-ws-dashboard-rail-memo-pad (2026-11-13, Decisions): "A single
  input at the top adds a memo on Enter (Shift+Enter for a newline) ...
  (Enter saves, Esc cancels)" and "Text is plain; only URLs become links" -
  bearing: reversed by the owner directive (2026-12-07) and (2713)=b. Its
  other decisions (writes only from `localViewer`, five-second undo) stand.
- cf91f116 (2026-11-29, commit): "Kept the existing main-composer mic, accumulator, and lock path unchanged while reusing its PTT/span primitives for secondary fields." — bearing: constrains
- 7ad9d34a (2026-11-26, commit): "Preserved standalone wswhiteboard degradation when WsInput is absent, avoided forced scrollHeight layout reads on .wsc-backing surfaces, and kept memo.css free of .wsc- selectors per css_collision_test.go." — bearing: constrains
- 92bf09b9 (2026-11-15, commit): "Use the selected memo.sync session and matching active same-origin frame rather than workspace-wide topics; generation guards drop delayed results across session/workspace changes" — bearing: constrains
- 261126-feat-ws-unified-composer-input-component (2026-11-26, Decisions): "Pluggable adapters (never sharing draft state across instances)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/memo.js, memo.css, dashboard.tmpl; testdata/memo_test.cjs, ws-input.test.cjs, ide-shell-phase2.browser.cjs |
| scope.surface | public-interface | Phase 1 exports window.WsMemo.toggleTaskItem alongside existing layout in assets/memo.js |
| scope.new_public_symbol | yes | window.WsMemo.toggleTaskItem |
| scope.new_type_contract | yes | toggleTaskItem(rawText, index) returns updated string or null; Phase 1 section 3 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/memo_test.cjs, ws-input.test.cjs, ide-shell-phase2.browser.cjs |
| complexity.reuse_points | confirmed | assets/md-parser.js parse and flattened UTF-16 tokens read; assets/ws-input.js mod-send keymap and memos.go EditGlobalMemo read |
| complexity.side_effect_risk | high | full-text toggle writes race with SSE, panel generations, and concurrent edits; memo.js receive/change and memos.go EditGlobalMemo |
| risk.correctness | high | optimistic overlays must preserve task offsets, edits, focus, and deferred SSE state |
| risk.fit | moderate | new card DOM must retain shared-input edit lifecycle and masonry placement in memo.js |
| risk.test | high | fake DOM extensions and browser verification in both themes must cover held requests and deferred rendering |
| risk.security_or_contract | moderate | saved user Markdown becomes interactive DOM and links; Phase 1 requires scheme allowlist and accessible checkbox semantics |

## Phases

### Phase 1: Mod-send keymap, Markdown card renderer, and persistent task toggles

#### 1. Keymap and hints

- `memo.js` `attach()`: `keymap: "mod-send"` (was `"enter-save"`,
  `memo.js:80`). `onSubmit` / `onCancel` wiring is unchanged.
- Fallback without `WsInput` (`memo.js:222-233` edit, `memo.js:355-363` add):
  save on `(e.ctrlKey || e.metaKey) && !e.altKey && e.key === "Enter"`;
  plain `Enter` and `Shift+Enter` are not prevented (native newline). The
  `e.defaultPrevented || e.isComposing || e.keyCode === 229` guard and the
  fallback `Escape` handling stay.
- `KEYS_FULL`: `<kbd>Ctrl</kbd>+<kbd>Enter</kbd> save`, `<kbd>Enter</kbd>
  newline`, `<kbd>Esc</kbd> cancel`. `KEYS_SHORT`: `<kbd>Ctrl↵</kbd> save`,
  `<kbd>↵</kbd> newline`, `<kbd>Esc</kbd> cancel`.
- `dashboard.tmpl:198` add field: `aria-description="Ctrl+Enter (⌘+Enter on
  Mac) to save, Enter for a newline"`; its `.memo-hint` shows
  `<kbd>Ctrl</kbd>+<kbd>Enter</kbd> save` and `<kbd>Enter</kbd> newline`.
- Update the file header comment (`memo.js:1`, "No markdown or HTML.") to
  "Basic Markdown via WsMdParser, never raw HTML."

#### 2. Card renderer (replaces the `textLinks()` call at `memo.js:200`)

A `renderMarkdown(box, text)` helper fills `.memo-text` from
`WsMdParser.parse(text)` (no mention or capsule arguments). Block mapping by
`line.kind`:

| `kind` | Output |
|---|---|
| `para`, `quote-para`, `table-head`, `table-row`, `table-delim` | `div.memo-md-line` with inline content; table lines keep their pipe characters as text (no table layout) |
| `blank` | empty `div.memo-md-line` that still takes one line of height |
| `atx-head`, `setext-head` | `div.memo-md-line.memo-md-h<N>` with `role="heading"` and `aria-level=N` (N from `blockClass` `wsmd-h<N>`) |
| `setext-marker`, `fence-open`, `fence-close` | omitted |
| `fence-body`, `indented-code` | consecutive lines grouped into one `pre.memo-md-pre > code`, text verbatim (indented code drops up to 4 columns of leading indent); no inline parsing |
| `list` (plain) | `div.memo-md-line.memo-md-li` indented by `indent`; unordered marker shown as a bullet glyph (`aria-hidden`), ordered marker text (`1.`) kept |
| `list` with a `wsmd-task` token | task line, see below |
| `hr` | `div.memo-md-hr` (`role="separator"`) |
| `refdef` | the raw line as plain text |

A line with `qDepth > 0` additionally gets `memo-md-quote` and a depth
indicator (quote bar via `color-mix`, not a border box). Inline mapping by
token `cls`:

- Class matching always splits `cls` on spaces and tests exact words (for
  example the word `wsmd-task`, never a substring that would also match
  `wsmd-task-done` / `wsmd-task-checked`, `md-parser.js:548-550`).
- Tokens whose class list contains `wsmd-marker` are dropped, except table
  pipes (`wsmd-table-pipe`, kept as text) and the list marker (rendered as
  above). This also drops escape backslashes (`md-parser.js:589-593`).
  Table delimiter rows (`table-delim`) are one whole-line `wsmd-marker`
  token (`md-parser.js:481`), so they render their raw line text instead.
- List lines: the leading-indent text before the list marker is not
  rendered (depth comes only from `indent`), so nesting is not doubled under
  `white-space: pre-wrap`.
- Never nest anchors: inside a link run, an inner `wsmd-autolink` (link
  labels are scanned recursively, `md-parser.js:659`) renders as text.
- `wsmd-strong` → `strong`, `wsmd-em` → `em`, `wsmd-strike` → `s`,
  `wsmd-code` → `code.memo-md-code`; combined classes nest (for example
  `strong > em`).
- Inline link (`md-parser.js:654-663`): the `wsmd-link` text run plus the
  following `wsmd-link-url` token become
  `a.memo-md-link[href][target=_blank][rel="noopener noreferrer"]` around the
  formatted text when the URL passes the allowlist; otherwise the text renders
  plain. `wsmd-link-url` tokens are never shown as text.
- Autolinks (`wsmd-autolink`; angle form `md-parser.js:613-625`, bare form
  `md-parser.js:694-714`): the token text is the href when it passes the
  allowlist; otherwise plain text.
- Reference links (`md-parser.js:665-690`; the parser keeps only label
  presence, no URL) and image alt text (`wsmd-img-alt`) render as plain text.
- Every other token is a text node.

Task lines (`- [ ]`, `- [x]`, `- [X]` with `-`/`*`/`+` markers at any
indent, also inside blockquotes; fenced and indented code never yields
tasks because the parser classifies those lines first):

- The `wsmd-task` token (the `[ ]` text, `md-parser.js:548`) becomes
  `label.memo-task-box > input[type=checkbox].memo-task-input` with
  `data-task-idx="N"`, N counting task lines in document order from 0;
  `checked` for `x`/`X`. The label wraps only the checkbox (a hit-target
  wrapper); the task body stays ordinary text so clicking it still opens the
  editor.
- The checkbox's accessible name is the task body's rendered plain text
  (`aria-label`), or "Task" when the body is empty.
- A checked line gets `memo-task-done`: body ink `--memo-ink-soft` with
  `text-decoration: line-through`; the checkbox keeps full contrast.
- `disabled` when `!writable` or while that memo has a toggle in flight;
  the same render also disables that memo's ✕ (`memo.js:238` today sets only
  `del.disabled = busy`), so an SSE render during the toggle cannot re-enable
  delete and race it.

Edit entry (`memo.js:235`): a click whose target is inside `a`,
`.memo-task-box`, or `input` does not open the editor. The Enter-to-edit
handler (`memo.js:236`) already requires `e.target === text`, so Space/Enter
on a focused checkbox never opens the editor.

#### 3. Pure helper `toggleTaskItem(rawText, index)`

Exported as `window.WsMemo.toggleTaskItem` next to `layout`. It parses
`rawText` with `WsMdParser.parse`, finds the `index`-th `wsmd-task` token in
document order (the same order as `data-task-idx`), and flips the single
character at `token.start + 1`: `' '` → `'x'`, `'x'`/`'X'` → `' '`. Every
other character (other lines, indentation, trailing whitespace, line
endings) is returned unchanged. It returns `null` for an out-of-range index,
a non-string input, or a missing `WsMdParser`.

#### 4. Toggle lifecycle

State: `toggling`, a map from memo id to the pending text. Display text for a
memo is `toggling[id]` when present, else `m.text`; every render (including
SSE-triggered ones) uses it.

1. On the checkbox `change` event: ignore and restore `checked` when
   `!writable`, when the memo already has a pending toggle, or when
   `toggleTaskItem(displayText, N)` returns `null`.
2. Optimistic, in place (no `render()`): set `toggling[id] = next`, update
   the line's `memo-task-done` class, disable that memo's checkboxes and its
   ✕ delete button, and record whether that checkbox holds focus (an SSE
   render during flight may replace the node, so focus is decided here, not
   at settle). Focus stays on the checkbox; masonry is untouched;
   `busy` and `#memo-input.disabled` are not touched, so the add draft stays
   editable and saveable.
3. `request("/rail/memos", POST {action:"edit", id, text: next})`
   (`memo.js:272-277`), recording `generation` and `syncGen` at send time.
4. Success: delete `toggling[id]`. If `syncGen` is unchanged since send, merge
   only the response's row for `id` into `items` (and into `deferredMemos`
   when it is non-null); if the id is absent from the response, drop it. If
   `syncGen` changed (a `ws-memos` payload or a concurrent `change()`
   response, which also bumps it at `memo.js:315`), skip the merge - the
   toggle's own SSE echo, always published by `notifyMemoChanged`
   (`memos.go:553`), carries this edit or a newer state (same rule as
   `reload()`, `memo.js:279-285`); the card may show the older state until
   that echo arrives.
5. Failure: delete `toggling[id]` and `say(e.message)` into `#memo-status`;
   `items` was never changed, so dropping the overlay restores the last
   server-known text and checked state exactly.
6. Settle display: when `!isEditing()`, `render(true)` and, if step 2
   recorded that the toggled checkbox had focus, return focus to the checkbox with the same memo id and
   `data-task-idx`. When an inline edit is open, update the checkbox state,
   `memo-task-done`, and `disabled` in place on the current DOM (looked up by
   memo id and index, not a captured node, since an SSE render may have
   replaced it); the deferred render applies later.
7. `generation` changed (panel closed or reopened): delete `toggling[id]` and
   do nothing else; `reload()` owns the state.
8. `edit()` (`memo.js:203-204`) refuses to open for a memo with a pending
   toggle, so a textarea never starts from text that may still roll back.

#### 5. Styles (`memo.css`)

New `memo-` classes: `memo-md-line`, `memo-md-h1`..`memo-md-h6` (modest
sizes, about 1.25em down to 1em), `memo-md-li`, `memo-md-quote`,
`memo-md-pre`, `memo-md-code`, `memo-md-hr`, `memo-md-link` (or keep
`.memo-text a`), `memo-task-box`, `memo-task-input`, `memo-task-done`.
Code wash and quote bar use `color-mix(in srgb, var(--memo-ink) N%,
transparent)`; the checkbox uses `accent-color` derived from `--memo-*`
tokens; `pre` scrolls horizontally inside the card (`overflow-x: auto`)
instead of widening it. `.memo-text` keeps `white-space: pre-wrap` so spaces
inside a line survive.

#### Verification

- `testdata/memo_test.cjs` (run by `TestMemoScript`, `memos_test.go:178-188`):
  - Load `assets/md-parser.js` into the same VM context before `memo.js`
    (today `memo.js` runs alone, `memo_test.cjs:72`), and extend the fake
    `El` as needed (`type`, `checked`, `disabled`, attribute selectors,
    `change` events).
  - Keymap (fallback path, no `WsInput` in this harness): plain `Enter` and
    `Shift+Enter` on `#memo-input` and on an edit textarea do not POST;
    `Ctrl+Enter` and `Cmd+Enter` (`metaKey`) save; `Ctrl+Alt+Enter` does not;
    the existing IME / `defaultPrevented` / picker-owned Enter cases
    (`memo_test.cjs:102-105,124-127`) still do not save. Existing save steps
    that fire a bare `Enter` (`memo_test.cjs:111,116,128,132,149,154,159,230,232,240`)
    switch to `ctrlKey: true`.
  - Rendering of one memo containing a heading, `**b**`, `_i_`, `~~s~~`,
    inline code, a fenced block containing `- [ ] not a task`, `- [ ] a`,
    `  * [X] nested`, `+ [x] c`, `[ok](https://example.com)`,
    `[bad](javascript:alert(1))`, `<https://e.org>`,
    `[https://a.com](https://b.com)`, a two-column table, and `<b>raw</b>`:
    exactly three checkboxes with `data-task-idx` 0..2 and states
    unchecked/checked/checked; the fenced line is text inside `pre`;
    anchors only for the three allowlisted links, each with `target`/`rel`,
    and no `a` inside an `a`; the table delimiter row shows its raw text; no
    `b` element; `role="heading"` present. The existing "HTML stays text" and
    one-link assertions (`memo_test.cjs:113-114`) still hold.
  - `toggleTaskItem` unit cases: each marker, `[X]` → `[ ]`, nested indent,
    a checked line whose body has inline formatting followed by an unchecked
    line (index counting stays exact),
    a task inside a ``` fence and a `~~~` fence is skipped, a line starting
    with an inline code span is not a task, out-of-range returns `null`, and
    every untouched character is byte-identical.
  - Toggle with a held POST: the request body is `{action:"edit", id, text}`
    with only the N-th box flipped; no textarea opens; the memo's checkboxes
    and ✕ are disabled while held and `#memo-input` stays enabled with its
    draft; a second change on the same memo while held sends nothing; a
    toggle on another memo proceeds; columns from the existing `columns()`
    helper (`memo_test.cjs:222`) are unchanged after settle.
  - Failure (`failWrite`): the checkbox returns to its prior state,
    `#memo-status` shows the error, and `remote` is unchanged.
  - An SSE `receive()` while a toggle is held renders the pending state with
    that memo's ✕ still disabled; an SSE text-only update keeps every column,
    including one deferred during an inline edit and applied on Esc; an
    open inline edit on another memo survives a toggle settle (textarea and
    value preserved).
  - Read-only (`local = false`): checkboxes render `disabled`.
- `testdata/ws-input.test.cjs` memo test (`ws-input.test.cjs:734-856`, run
  by `TestWsInputComponent`, `ws_input_test.go:9-22`): replace the
  Shift+Enter-continues / Enter-saves block (`ws-input.test.cjs:842-855`)
  with: plain `Enter` on `- **memo item**` continues the list without saving
  (`"- **memo item**\n- "`), `- [ ] task` + `Enter` continues as `- [ ] `,
  `Shift+Enter` on a non-list line inserts a newline without saving (on a
  list line it continues the list like plain `Enter`), `Ctrl+Enter` saves once;
  the saved card renders a `strong` element; the inline editor also saves on
  `Ctrl+Enter` and not on plain `Enter`.
- `TestCSSClassesDoNotCollideAcrossModules` (`css_collision_test.go:276`)
  passes with no new exception entry.
- Browser, both themes: extend the memo section of
  `testdata/ide-shell-phase2.browser.cjs` (`:483-514`, run by
  `TestIdeShellPhase2Browser`, which loops `dark` and `light`) to seed a memo
  with `- [ ] browser task` and `**bold**`, assert the checkbox and `strong`
  are visible, click the checkbox, assert no editor opened, and assert
  `GET /rail/memos` returns the text with `- [x] browser task`; capture the
  card in both themes for a visual check of the done styling and code wash.
- The keymap switch and every test that assumed Enter-saves
  (`ws-input.test.cjs:842-855`, the `memo_test.cjs` steps above) change in
  the same commit so the suites stay green at each commit.
- Run the Go/Node suites on w5090 per the worker notes (targeted
  `-run 'TestMemoScript|TestWsInputComponent|TestCSSClassesDoNotCollideAcrossModules|TestIdeShellPhase2Browser'`
  on `./internal/wsdashboard/`).


### Result (a07234b9) - 2026-12-07

Landed in `442af5c2d` (Phase 1 implementation and tests) and `a07234b9b` (lite review fix).

- **Keymap and hints:** Switched `memo.js` `attach()` to `keymap: "mod-send"` and updated `!WsInput` fallback handlers for both `#memo-input` and inline edit textareas to submit on `(e.ctrlKey || e.metaKey) && !e.altKey && e.key === "Enter"` while letting plain `Enter` and `Shift+Enter` take the newline path (preserving IME / `defaultPrevented` / `Escape` guards). Updated `KEYS_FULL`, `KEYS_SHORT`, file header comment, and `assets/dashboard.tmpl` (`memopad` `aria-description` and `.memo-hint`).
- **Safe Markdown renderer and pure task helper:** Added `renderMarkdown()` and exported `window.WsMemo.toggleTaskItem(rawText, index)` in `assets/memo.js`, reusing `window.WsMdParser.parse` with pure DOM construction (zero `innerHTML` for memo content), exact-word class matching, `http:`/`https:` scheme allowlist with `target="_blank" rel="noopener noreferrer"`, no nested anchors, alt-text-only images, verbatim grouped `pre.memo-md-pre > code` blocks (4-column indent stripping for indented code), accessible task checkboxes (`label.memo-task-box > input.memo-task-input[data-task-idx]`), and `textLinks()` fallback when `WsMdParser` is absent. Dropped `role="button"` / `aria-label` from `.memo-text` in favor of `tabindex="0"` and `aria-description="Click or press Enter to edit"`.
- **Persistent optimistic task toggles & masonry stability:** Implemented per-memo generation-tagged `toggling` state outside `change()`, in-place optimistic UI updates, selective `syncGen`-guarded row merging, failure rollback with `#memo-status` reporting, focus restoration on settle, in-place settle while another memo is editing (resolving the latest memo state by id from `deferredMemos || items` so chained toggles or edits during another memo's open edit never revert prior task updates), and column-preserving `render(true)` for text-only SSE updates (including deferred updates applied on `Esc`).
- **Styles (`assets/memo.css`):** Added `memo-`-prefixed Markdown and task checkbox rules derived from `--memo-*` and `--wb-*` tokens via `color-mix()` (zero hard-coded hex values, zero `1px` boxes), horizontal `overflow-x: auto` on `.memo-md-pre`, and `.memo-text[tabindex]` cursor hook.
- **Verification:**
  - Local Node tests: `node agents-plugin-tool/internal/wsdashboard/testdata/memo_test.cjs` and `node --test agents-plugin-tool/internal/wsdashboard/testdata/ws-input.test.cjs` (20/20 pass).
  - `w5090` Go/Node/CSS/Browser gate (`a07234b9b`): `TestCSSClassesDoNotCollideAcrossModules` PASS (0.13s), `TestIdeShellPhase2Browser` PASS (20.32s, dark & light themes across 1200x800, 1440x900, 1920x1080), `TestMemoScript` PASS (0.08s), `TestWsInputComponent` PASS (0.21s), `GOOS=windows go vet ./internal/wsdashboard/` PASS.
  - Visual check (`memo-pad-dark.png` & `memo-pad-light.png` captured from `TestIdeShellPhase2Browser`): verified `Ctrl+Enter save` / `Enter newline` hints, modest heading weight/scale, sticky-paper-harmonized high-contrast checkboxes, muted line-through `.memo-task-done` body styling, borderless tonal `color-mix` washes for inline code and horizontally scrolling fenced code blocks, and intact two-column masonry layout in both dark and light themes.
- **Lite review:** One pass via `code-review-lite` raised 1 Important finding (`memo.js:658` stale render-time `m` in retained handlers after in-place settle during another memo's open edit); fixed in `a07234b9b` with chained-toggle regression coverage in `memo_test.cjs`. No Critical findings; no unresolved findings.

#### Edition (93cd93a9) - 2026-12-07

Addressed final triple-dot `code-review-lite` Important finding (`memo.js` stale `data-task-idx` after deferred SSE task insertion, removal, or reordering while another memo's inline editor stays open):
- Tracked each rendered card's text (`renderedTexts[id]`) and compared `normalizeTaskStates(renderedTexts[id])` against `normalizeTaskStates(curText)` via `WsMdParser.parse` before sending a toggle POST (and during in-place settle).
- Unchanged task sequences keep the `a07234b9b` chained-toggle behavior intact; any structural drift refreshes only the affected non-editing card's `.memo-text` in place without sending a stale-index POST or disrupting the open inline editor.
- Added deferred SSE insertion, removal, and reordering regression tests to `testdata/memo_test.cjs` and re-verified local Node (`memo_test.cjs`, `ws-input.test.cjs` 20/20) plus `w5090` (`TestCSSClassesDoNotCollideAcrossModules` 0.12s, `TestIdeShellPhase2Browser` 21.13s dark+light, `TestMemoScript` 0.08s, `TestWsInputComponent` 0.21s, `GOOS=windows go vet ./internal/wsdashboard/`).

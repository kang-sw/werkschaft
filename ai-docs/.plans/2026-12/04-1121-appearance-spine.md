# Appearance spine (shared contract for every leaf)

Ticket: `ai-docs/tickets/ready/261203-feat-settings-appearance-fonts-and-messenger-themes.md`
(its `## Decisions` and `## Constraints` govern; this file only fixes names the ticket leaves open).
Branch: `impl/develop/grain-ounce-dares` (one shared worktree; leaves run serially).
Mockup (visual contract): `ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/{index.html,styles.css,app.js}`.

## 1. Per-device font store

- localStorage key: `ws_dashboard_fonts`; value JSON object
  `{"ui": str, "chat": str, "code": str, "term": str, "messenger": str}`.
  Missing / empty / non-string / invalid member = that area uses its default.
  Unparseable JSON or a non-object = all defaults. Every storage access is
  wrapped in try/catch (privacy modes throw); nothing ever throws to callers.
- Area order (UI and code): `ui`, `chat`, `code`, `term`, `messenger`.
- Sanitize rule for one value (identical in TS and in the inline head bootstrap):
  `String.trim()`; empty -> default; reject (-> default) if it contains `;`, `{`,
  `}`, `<`, or `url(` (case-insensitive), or if its length > 256. Never truncate.
- Applying: for each area, valid value -> `document.documentElement.style.setProperty("--ws-font-<area>", value)`;
  default -> `document.documentElement.style.removeProperty("--ws-font-<area>")`.
  Never concatenate into a stylesheet / innerHTML.

## 2. CSS custom properties (host documents only)

| property | default (dashboard-owned `:root` rule) | consumers |
|---|---|---|
| `--ws-font-ui` | literal copy of page.css `--wb-sans` stack | dashboard host `:root` rebinds `--wb-sans: var(--ws-font-ui)` |
| `--ws-font-chat` | `var(--ws-font-ui)` | conversation stream (new rule, `font-family` only) |
| `--ws-font-code` | literal copy of page.css `--wb-mono` stack | host `:root` rebinds `--wb-mono: var(--ws-font-code)`; explicit host `monospace` literals on listed surfaces |
| `--ws-font-term` | `var(--ws-font-code)` | xterm `terminal.js` + PTY preview; effective family = `<resolved --ws-font-term>, "WsNerdSymbols"` |
| `--ws-font-messenger` | `var(--ws-font-ui)` | `.ws-cm-popup`; compact Brain frame `:root[data-compact="1"]` (which also rebinds `--ws-font-chat` and `--wb-sans` to `var(--ws-font-messenger)`) |

`page.css` and `ws-view.css` are never edited. Nothing is posted into
`iframe.doc-frame` / `iframe.ws-cm-doc`. A test asserts the literal copies equal
the page.css `--wb-sans` / `--wb-mono` declarations.

## 3. Pure logic module (TypeScript)

`agents-plugin-tool/frontend/src/appearance-fonts.ts` (entry -> `generated/appearance-fonts.mjs`),
tests in `appearance-fonts.test.ts`. Exports (names fixed):

- `FONT_AREAS: readonly ["ui","chat","code","term","messenger"]`, type `FontArea`.
- `FONTS_STORAGE_KEY = "ws_dashboard_fonts"`, `FONT_VALUE_MAX = 256`.
- `sanitizeFontFamily(value: unknown): string` — valid trimmed value or `""`.
- `parseFonts(raw: string | null | undefined): Partial<Record<FontArea,string>>` — only valid members.
- `serializeFonts(prefs): string` — JSON with only valid, non-empty members.
- `readFonts(storage?: Pick<Storage,"getItem">): prefs` / `writeFonts(prefs, storage?): boolean` — wrapped, never throw.
- `applyFonts(prefs, root: {style: {setProperty, removeProperty}}): void` — rule in section 1.
- `uniqueFamilies(fonts: Iterable<{family: string}>): string[]` — dedupe (case-sensitive exact family), sort with `localeCompare`.
- `fuzzyFilter(query: string, candidates: readonly string[], limit?: number): string[]` — case-insensitive
  subsequence match; empty query returns candidates (up to limit) in input order; ranking: prefix match first,
  then contiguous substring, then tighter subsequence span / earlier first-match index, ties by input order.
- `MESSENGER_PRESETS: readonly ["default","butter","skyline","channel","mint","forest"]`,
  `normalizeMessengerPreset(id: unknown): MessengerPreset` (unknown -> `"default"`).
- `loadLocalFamilies(win?): Promise<string[] | null>` — feature-detects `typeof win.queryLocalFonts === "function"`,
  calls it at most once per page session (module-level cache, also caches failure as `null`), returns
  `uniqueFamilies(...)`; a missing API / rejection / SecurityError resolves `null` silently.

Served like `settings_transfer_asset.go` (Go asset file + hashed URL on a data attribute + dynamic
`import()` from classic JS). Classic `.js` fragments are not converted.

## 4. Messages

- Settings frame -> shell: `{wsShell: "theme", theme: "dark"|"light"}` (handled in the shell bridge's
  settings-frame branch: `setTheme(theme, true)` + `shBroadcastTheme(...)`, same as a session frame's theme).
- Shell -> Brain compact frame (via `postToBrainFrame` in `dashboard-companion-messenger-control.js`):
  `{wsShell: "appearance", fontMessenger: string, cmTheme?: string}`.
  `fontMessenger` = sanitized stored messenger value or `""` (= default -> removeProperty).
  `cmTheme` is added in Phase 2. Sent on Brain frame load/shown, on the shell's `storage` event for
  `ws_dashboard_fonts`, and (Phase 2) on messenger-theme config change.
  Receiver: Brain side of `dashboard-shell-bridge.js`, beside `wsShell === "theme"`; it re-sanitizes
  `fontMessenger` and validates `cmTheme` against the six ids (unknown -> `default`) before
  `document.documentElement.setAttribute("data-cm-theme", id)`.
- Same-origin host documents (shell, session frames incl. Brain, settings) also re-read the store on
  the `storage` event for `ws_dashboard_fonts` and on their synchronous head bootstrap.

## 5. Phase 2 config

- Key `dashboard.companion_messenger_theme` (enum `default|butter|skyline|channel|mint|forest`,
  default `default`, global-only), catalog row `section: "appearance"`, `control: "choice"`.
- Projection field: Go `CompanionConfig.MessengerTheme` with JSON `messengerTheme` (camelCase like the
  sibling `windowMode` / `stageScene` fields; unknown -> `default` at projection/render time via
  `CompanionConfig.EffectiveMessengerTheme()`, stored value never rewritten).
- Projection plumbing (landed): shell initial config JSON + config-change refresh carry `messengerTheme`;
  compact framed pages render `<html data-compact="1" data-cm-theme="{{.Companion.EffectiveMessengerTheme}}">`
  (`page_regions.go` `sessionPageData.Companion`, `fragment_route.go`). Settings search skips catalog rows
  of section `appearance` (`dashboard-settings-search.js`); the Appearance renderer contributes static entries.
- Host popup: `.ws-cm-popup[data-cm-theme="<id>"]`; Brain compact `<html data-compact="1" data-cm-theme="<id>">`.
- Preset CSS only in `dashboard-companion-messenger-themes.css` (`.ws-cm-popup[data-cm-theme=...]`) and
  `dashboard-compact-themes.css` (`:root[data-compact="1"][data-cm-theme=...]`), each with
  `[data-theme="dark"]` and `[data-theme="light"]` palettes; `default` = today's tokens.

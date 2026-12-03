---
title: "범용 대화 액션 태그(<ws:act>) 파서·새니타이저 및 임베드 호스트 postMessage 브리지"
created: 2026-12-03
related:
  - 261201-feat-ws-companion-rig-studio-v2-coauthor
---

## Summary

Introduce a domain-agnostic inline markup tag `<ws:act>` parsed and sanitized through the existing `internal/wswhiteboard` trust pipeline (alongside `<ws:wref>`), rendered as wrappable `.wbref`-style decorated inline text in conversation replies, and relayed on explicit user activation via a generic `CustomEvent("ws:act")` + same-origin `postMessage({ wsHostAction: "invoke", ... }, location.origin)` bridge. This allows embedded hosts (starting with Rig Studio, and future hosts such as CodeViewer or 3D Scene Studio) to accept UI navigation/preview triggers from agent replies without adding any feature-specific code to the shared conversation UI.

## Background

Embedded workbenches such as Rig Studio reuse the shared conversation view (`/s/<reply_id>?frame=1&compact=1&studio=1`). Adding feature-specific widgets or hardcoded command buttons directly into the shared conversation UI couples generic chat chrome to individual surfaces. Instead, reusing the existing `<ws:wref>` server-side pre-Goldmark extraction, per-render `refTrustPrefix` trust map (`p.trusted`), and `sanitizeReply` allowlist gives Werkschaft a single secure, domain-agnostic action trigger mechanism (`<ws:act>`) that degrades gracefully to plain label text in older binaries and standalone chat views.

## Decisions

- **(1950)=a (Owner, policy):** Keep the shared conversation UI free of feature-specific code; introduce a generic `<ws:act>` agent output tag parsed/sanitized on the server and relayed via a generic `postMessage` bridge so any embedded host can subscribe to its own namespaced actions (e.g., `studio.*`).
- **(1952)=ok (Owner, check):** Confirm the `<ws:act>` specification (syntax, strict attribute/size validation, per-render `refTrustPrefix` trust stamping, `wsHostAction` `postMessage` envelope, `userActivation` + same-origin security gates, UI-navigation/preview-only posture) AND render `<ws:act>` as **wrappable `.wbref`-style decorated inline text** (matching topic references with `display: inline` + `box-decoration-break: clone`) rather than rigid `nowrap` pills so narrow embedded chat panes wrap cleanly.
- **Compatibility tier (T0 — transparent):** Older daemons do not recognize `<ws:act>`; `sanitizeReply` drops unknown tags while keeping inner text nodes (`agents-plugin-tool/internal/wswhiteboard/sanitize.go`), so canonical paired `<ws:act name="..." ...>label</ws:act>` degrades transparently to readable plain label text without corrupting stored transcripts or breaking old clients.

## Constraints

- **Zero domain coupling in shared chat:** Neither `internal/wswhiteboard` nor `internal/wsdashboard/assets/dashboard-conv-*` / `doc-frame.js` / `dashboard-frames.js` may reference `studio`, `rig`, `vrm`, or any single host's action names.
- **Security / Anti-forgery:** Raw HTML `<button data-ws-act="...">` or `<a data-ws-act="...">` authored directly in Markdown must be stripped by `sanitizeReply`. Only `<ws:act>` tags extracted pre-Goldmark and stamped with the current render's cryptographic `refTrustPrefix` nonce may emit interactive action attributes.
- **No auto-execution:** Actions may fire only on genuine user click or `Enter`/`Space` activation (`navigator.userActivation?.isActive === true`) when text selection is collapsed (`isCollapsed`). Streaming mode (`TextTargets.HTML == false`) and nested `<a>` / `data-ws-math` / code / HTML literal contexts must fall back to plain escaped text.
- **Origin pinning:** Conversation frames must send `window.parent.postMessage(..., location.origin)` (never `"*"`). Sandboxed `doc-frame` (`srcdoc`) relays through `dashboard-frames.js` + `convoFrameAllowed` with `navigator.userActivation.isActive` before forwarding to `window.parent` with `location.origin`.
- **File size & hygiene:** Respect repository file-size guard (`<40,960 B` for non-exempt source files; keep changes modular in sibling helper files such as `wact.go` and `dashboard-conv-actions.js` if needed), LF line endings, and `ai-docs/manuals/dashboard-style.md` tokens.

## Scope & Specification

### 1. Markup Syntax & Validation (`internal/wswhiteboard`)
- **Canonical paired form:** `<ws:act name="studio.clip.focus" clip="wave" frame="12">Wave · 12f 보기</ws:act>`
- **Optional self-closing form:** `<ws:act name="studio.clip.focus" clip="wave" label="Wave 보기"/>` (falls back to `label`, then `name` if `label` is omitted; paired body text wins when non-empty).
- **Attributes:**
  - `name` (required): dotted action ID matching `^[a-z0-9][a-z0-9._:-]{0,63}$` (max 64 chars). Missing or invalid `name` renders as muted/plain text fallback (never rejects or breaks Markdown rendering).
  - `label` (optional): fallback label for self-closing form. Trimmed label capped at 120 runes.
  - `tone` (optional): `default` | `blue` | `green` | `amber` | `red` | `muted` (unknown -> `default`).
  - Generic scalar params: lowercase attribute keys matching `^[a-z][a-z0-9_-]{0,31}$`, excluding reserved HTML/security keys (`name`, `label`, `tone`, `class`, `style`, `id`, `href`, `src`, `rel`, `target`, plus any `on*` or `data-*`). Maximum 8 param keys, each value <= 256 runes, serialized JSON params <= 1024 bytes. Excess or invalid params cause safe fallback to plain label text (or drop invalid keys deterministically — specify exact behavior in Phase 1).
- **Protected spans:** Identical to `<ws:wref>` in `wref.go` — ignored inside inline code spans, fenced/indented code blocks, math spans (`$...$`, `$$...$$`), backslash-escaped `\<ws:act`, entity-encoded `&lt;ws:act`, and HTML literal elements (`code`, `pre`, `script`, `style`, `textarea`).
- **DOM output (trusted):** `<button type="button" class="wsact wsact-<tone>" data-ws-act="<name>" data-ws-act-params="<json>"><escaped-label></button>` (stamped via `data-wbref="<refTrustPrefix><idx>"` and `p.trusted` so `sanitizeReply` restores only trusted attributes).

### 2. Wrappable Inline Styling & Client Bridge (`internal/wsdashboard` + `internal/wswhiteboard`)
- **Styling (`.wsact`):** Matches `.wbref` topic-reference tone (`display: inline`, `appearance: none`, `border: 0`, `font: inherit`, `text-align: start`, `white-space: normal`, `overflow-wrap: anywhere`, `box-decoration-break: clone`, subtle tinted highlight/underline + subtle inline cue glyph, hover/focus-visible ring, light/dark token support via `dashboard-style.md`).
- **Click / Keyboard activation (`dashboard-conv-actions.js` or `dashboard-conv-navigation.js`):**
  - Delegated `click` (and native `<button>` `Enter`/`Space` activation) on `[data-ws-act]` within conversation message containers.
  - Guards: ignore if `window.getSelection()` is non-collapsed; require `navigator.userActivation?.isActive !== false` (where supported) on trusted user events (`ev.isTrusted`).
  - Parse `data-ws-act-params` safely (default `{}`).
  - Dispatch local cancelable `CustomEvent("ws:act", { detail: { action, params, label, rid }, cancelable: true })` on `window`.
  - When `window.parent !== window`, send `window.parent.postMessage({ wsHostAction: "invoke", action, params, label, rid }, location.origin)`.
  - Standalone fallback: when `window.parent === window` and no local listener calls `event.preventDefault()`, show a lightweight non-destructive toast / feedback hint (i18n key in all locale tables via `wsi18n`) without throwing errors.
- **`<ws:view>` / `doc-frame` relay:**
  - Inside `doc-frame.js`, intercept trusted click on `button[data-ws-act]` (when selection collapsed) and post `{ wbDoc: "act", action, params, label, docKey }` to parent.
  - In `dashboard-conversation-frames.js` (`convoFrameAllowed`) and `dashboard-frames.js`, allow `wbDoc === "act"` only when `navigator.userActivation.isActive` is true, validate `docFrame(e.source)` + `docKey`, and route into the same local `CustomEvent("ws:act")` + `window.parent.postMessage({ wsHostAction: "invoke", ... }, location.origin)` handler.
  - If `ws-view.js` sanitizes/clones inline `.wbref` elements inside `<ws:view>`, ensure `.wsact` buttons with trusted `data-ws-act` / `data-ws-act-params` survive cleanly (coordinate with sibling `ws-view.js` tickets on `track/v0.55.1`).

## Phases

### Phase 1: Server-side `<ws:act>` parser, sanitizer trust integration, and Go tests
- Implement `<ws:act>` pre-Goldmark extraction, protected-span handling, attribute/size validation, nonce substitution, HTML restoration, and `p.trusted` / `sanitizeReply` integration in `agents-plugin-tool/internal/wswhiteboard/` (prefer a dedicated sibling file `wact.go` to keep `wref.go` compact).
- Add unit tests covering: paired and self-closing forms, tone defaults, scalar param validation & bounds, protected spans (code/math/escaped/literal HTML), streaming fallback (`TextTargets.HTML == false`), nested `<a>` fallback, and anti-forgery (raw HTML `<button data-ws-act>` stripped by `sanitizeReply`).

### Phase 2: Wrappable `.wsact` styling, conversation/doc-frame `wsHostAction` bridge, and Playwright tests
- Add `.wsact` wrappable inline styles (dark + light tokens) matching `.wbref` topic references.
- Wire delegated activation handler, `CustomEvent("ws:act")`, same-origin `postMessage({ wsHostAction: "invoke", ... }, location.origin)`, standalone fallback toast + `wsi18n` locale keys, and `doc-frame.js` / `dashboard-frames.js` / `dashboard-conversation-frames.js` relay.
- Add unit + Playwright browser verification covering narrow-column inline wrapping, click/keyboard activation, text-selection suppression, same-origin `postMessage` delivery into a parent host harness, `<ws:view>` `doc-frame` relay, and standalone fallback without errors.

## Verification

- `go test ./internal/wswhiteboard/... ./internal/wsi18n/... ./internal/wsdashboard/...`
- `GOOS=windows go vet ./...`
- Playwright browser test verifying `.wsact` inline wrapping, anti-forgery sanitization, `postMessage({ wsHostAction: "invoke" })` delivery with `location.origin`, `doc-frame` relay, and standalone fallback.

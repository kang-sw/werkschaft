---
title: "원격 채팅(PWA) 모바일 가독성 개선, <ws:split/> 멀티 말풍선 및 샌드박스 <ws:view> 지원"
sage-review-design: completed
sage-review-completeness: completed
related:
  - 261205-feat-companion-brain-remote-chat-toggle
sage-review-design-reviewed: 842df1da6f3c804e
sage-review-completeness-reviewed: 842df1da6f3c804e
completed: 2026-12-14
---

# Remote Chat PWA Mobile Readability, `<ws:split/>` Multi-Bubble, and Sandboxed `<ws:view>`

## Background

Long structured agent replies sent over Remote Chat (PWA and desktop remote-chat drawer) currently suffer from severe mobile readability friction on `360px` viewports:

- `agents-plugin-tool/frontend/src/remote-chat/ui-dom.ts:48-89` implements a minimal client-side markdown parser that lacks `###` headings, `---` horizontal rules, blockquotes, nested lists, and inline code inside `**bold**`, causing raw markdown syntax to appear in chat bubbles.
- `agents-plugin-tool/frontend/src/remote-chat/ui-styles-mobile.ts:40` clamps mobile message rows to `max-width: 86%`, while `ui-styles.ts:41-48,112-123` uses dense paragraph rhythm and heavy code pills, and `.rc-root` already defines `--wb-shadow` / `--wb-wash` (`agents-plugin-tool/frontend/src/remote-chat/ui-styles.ts#L386-L387`), so no token is missing (verified 2026-12-14).
- `<ws:split/>` is handled in dashboard conversation views (`internal/wswhiteboard/reply_split.go`, `wsdashboard/pageview_conversation.go:72`) but not in `remote-chat/`, so multi-topic replies collapse into a single long wall of text.
- Agents already know how to emit compact ~300px `<ws:view>` cards (as used in Companion Messenger and chat), yet `remote-chat/` does not render `<ws:view>`, forcing agents to either downgrade to plain prose or avoid structured comparisons/metrics on mobile.
- The `[relation: remote-owner]` reply guidance lives in `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L44` (asserted by `agents-plugin-tool/internal/wsdashboard/companion_remote_test.go#L214`), not in `internal/wsremote/hooks.go` (`hooks.go:244-259` is `Store.outbound`/`SendReply` with no `remote-owner` text; empty search for `relation: remote-owner` there). It currently tells agents to use "concise plain text or lightweight Markdown" and to "omit <ws:view> and <ws:act> markup there", so it does not mention compact `<ws:view>` and actively contradicts the new `<ws:view>` contract. The adjacent line `companion_brain_prompt.go#L45` already teaches `<ws:split/>` (framed as Messenger bubbles), so the remote-owner hint builds on it rather than repeating it. The relation line itself is defined at `agents-plugin-tool/internal/mcp/lead_mail.go#L406`.

An interactive `360px` Dark/Light visual reference mockup was built, verified with Playwright, merged on `develop @ 1d15956d7d71`, and approved by the owner (`(2932)=a`):

- Visual reference: `ai-docs/assets/mockups/261214/remote-chat-pwa-readability/index.html`

During sign-off (`(2932)=a`), the owner also requested checking and polishing subtle width, margin, and padding misalignments observed in the `360px` mockup; a layout audit confirmed 6 concrete CSS issues (settled in `## Decisions` `(2961)`) to resolve in implementation.

## Decisions

- **(2915)=b — Markdown/typography + `<ws:split/>` + agent envelope guide + compact `<ws:view>` in Remote Chat PWA.** Upgrade client markdown parsing (`###` headings, `---` rules, blockquotes, nested lists, inline code inside `**bold**`), mobile typography/code-pill lightness, `<ws:split/>` multi-bubble splitting, `[relation: remote-owner]` writing guidance, and compact ~300px `<ws:view>` rendering in Remote Chat (both standalone PWA and desktop drawer).
  - *Rejected:* `(2915)=a` (markdown + `<ws:split/>` without `<ws:view>` — leaves agents unable to use structured comparison/metric/steps views on mobile); `(2915)=c` (bespoke non-iframe native card DSL — forces agents to learn a separate syntax instead of reusing `<ws:view>`).
- **(2919)=a — Sandboxed `<iframe srcdoc>` isolation with PWA-bundled CSS/runtime and `postMessage` height/theme bridge.** Render each `<ws:view>` block inside `<iframe sandbox="allow-scripts" srcdoc="...">` (strictly omitting `allow-same-origin`), using PWA-bundled `ws-view` CSS/runtime and a `postMessage` bridge for auto-resizing height and dark/light theme sync. Keeps origin isolation matching dashboard/Companion Messenger, stays compatible with offline Service Worker caching, and adds zero CSS/JS overhead to the E2EE wire payload (`internal/wsremoterelay/protocol.go:11-12` ~48 KiB cap).
  - *Rejected:* `(2919)=b` (mounting `createView` directly into `.rc-msg-bubble` DOM without iframe isolation).
- **(2920)=a — Phase 1 core `<ws:view>` components with clean Mermaid/KaTeX code-text fallback.** Support the full core `<ws:view>` component set (`v:article`, `v:beat`, `v:lead`, `v:em`, `v:card`, `v:compare`, `v:steps`, `v:step`, `v:grid`, `v:metric`, `v:tabs`, `v:tab`, `v:callout`, `v:figure`, `v:kv`, `v:badge`, `v:trigger`, `v:popover`, `v:when`, `v:drawer`, `v:split`, `v:stack`, `v:row`, `v:term`, `v:deep`, and state expressions) while rendering `<v:mermaid>` and `<v:term formula>` (KaTeX) as clean formatted code/text fallbacks so the mobile PWA bundle and Service Worker precache remain lightweight.
  - *Rejected:* `(2920)=b` (bundling Mermaid and KaTeX assets into `site/remote/sw.js` in Phase 1).
- **(2921)=a & (2932)=a — Approved `360px` visual reference mockup.** Use `ai-docs/assets/mockups/261214/remote-chat-pwa-readability/index.html` as the visual target for both Dark and Light themes at `360px`, with the audited width/margin/padding fixes applied.
- **(2961) — Apply the 6 audited width/margin/padding fixes over the raw `360px` mockup CSS.** Incoming mobile prose bubble `max-width: 96%` (with outgoing user bubbles right-aligned at `88%`, replacing `86%` in `ui-styles-mobile.ts:40` and closing the `20.4px` right-edge step vs `100%` `<ws:view>` frames), `#root { padding: 2px 4px 8px }` inside `srcdoc` paired with `.rc-view-frame { width: calc(100% + 8px); margin: -2px -4px -8px; border-radius: 0 }` so `8px` card shadows are never clipped by `overflow: hidden`, keeping `.rc-markdown` nested inside `.rc-msg-bubble` (no double flex-gap + markdown margin), unified `6px` split-bubble gap via `.rc-split-row .rc-msg-bubble + .rc-msg-bubble`, `.kv dd { justify-self: end }` so `.term` pills hug text instead of stretching across `1fr`, and rhythm/token/safe-area fixes (`details .why { padding: 0 12px 10px }`, `.bar { margin: 10px 0 6px }`, `code { padding: 1px 5px }`, `--wb-shadow`/`--wb-wash` defined in `.rc-root` (already present at `ui-styles.ts#L386-L387`; verify only), `env(safe-area-inset-*)`). Directly eliminates every subtle alignment, shadow-clipping, and double-spacing artifact noted in `(2932)=a` while preserving the approved visual design.
  - *Rejected:* copying the raw mockup CSS verbatim (`94%` bubble width, zero-padding iframe `#root`) — leaves the right-edge step, clipped card shadows, and double spacing the audit found.
- **(2962) — Compatibility tier T1 (patch-safe) and `site/remote/sw.js` precache bump (`ws-remote-shell-v5` -> `ws-remote-shell-v6`).** Per `ai-docs/manuals/release-compatibility.md`: E2EE wire payload and stored message shapes remain plain UTF-8 text (zero wire/store schema change); older PWA builds display `<ws:split/>` or `<ws:view>` tags as raw text without losing or corrupting data (T1 display-degraded, patch-safe). Per `site/remote/sw.js:1-35`, bumping `CACHE` from `ws-remote-shell-v5` to `ws-remote-shell-v6` ensures `activate` evicts stale shell caches on PWA update.
- **(2963) — Single-phase `feat` ticket covering frontend PWA/drawer, `sw.js`, and the `[relation: remote-owner]` writing hint in `internal/wsdashboard/companion_brain_prompt.go`.** Per `tickets.template("feat")`: default to a single Phase 1 when frontend rendering, bundle outputs (`site/remote/app.mjs` + dashboard `remote-chat.mjs`), SW cache bump, and the agent envelope writing hint ship coherently as one end-to-end deliverable verified with unit tests and Playwright `360px` visual capture comparison.
- **(2971) — The Companion Brain remote-owner reply guidance now permits compact `<ws:view>`.** Consequence of `(2915)=b` (remote-owner writing guidance + compact `<ws:view>` rendering in Remote Chat); supersedes the "omit <ws:view>" clause shipped by `261205-feat-companion-brain-remote-chat-toggle` in `companion_brain_prompt.go#L44`.
  - *Rejected:* keeping the `<ws:view>` prohibition — contradicts `(2915)=b` and leaves the new renderer unused.
- **(2969) — `<ws:act>` stays forbidden in remote-owner replies.** Remote Chat gains no `<ws:act>` renderer or action handling in this ticket (`(2915)=b`/`(2920)=a` scope only `<ws:view>`), so `<ws:act>` markup would render as raw text.
  - *Rejected:* permitting `<ws:act>` in the hint — no Remote Chat consumer exists.
- **(2970)=a — The remote-owner formatting hint lives in the Companion Brain prompt only** (`companion_brain_prompt.go#L44` + `companion_remote_test.go`). Context: `[relation: remote-owner]` mail reaches any session paired to Remote Chat (`internal/mcp/mailbox_remote.go` `remotePeerRelation`, `cmd/ws-mcp/remote_mail.go` `remember`), but the only reply guidance lives in the Companion Brain prompt (`companion_brain_prompt.go#L44`); ordinary lead sessions receiving remote-owner mail get no hint, and this ticket deliberately leaves that unchanged.
  - *Rejected:* `(2970)=b` (also adding a generic hint on the remote-owner mail envelope / mailbox tool guidance) and `(2970)=c` (generic path only) — both expand the shipped mail-envelope contract, which needs its own release-compatibility/shipped-surface review in a separate ticket.

## Constraints

- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`) — `strict: true`, `erasableSyntaxOnly`, `.ts` extensions on relative imports, no Node globals in browser modules, `npm run verify` + `TestFrontendSourceContract`.
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`) — borderless Material tonal surfaces (`--wb-bg`, `--wb-card`, `--wb-muted`), `--wb-fg`, `color-mix()` washes.
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`).
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`).
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`) — `[relation: remote-owner]` writing hint in `internal/wsdashboard/companion_brain_prompt.go` must be downstream-project-neutral.
  - `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` (`agents-plugin-tool/`).
  - Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
  - Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
  - Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
  - Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
  - Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
  - Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
  - Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- **Security & CSP:** Every `<ws:view>` iframe MUST use `sandbox="allow-scripts"` WITHOUT `allow-same-origin`, enforce strict client-side tag/attribute sanitization (reusing `frontend/src/ws-view/sanitize.ts` & `compiler.ts`; no `<script>`, `<iframe>`, `on*` handlers, `javascript:` URLs, or external image/font fetches), and validate `postMessage` origin/source/numeric height bounds before resizing.
- **Wire budget:** Keep zero CSS/JS overhead on the E2EE relay wire (`agents-plugin-tool/internal/wsremoterelay/protocol.go#L11-L12`: `MaxFrameBytes = 96 * 1024`, `DefaultMaxEnvelopeBytes = 64 * 1024`); `<ws:view>` CSS and runtime are compiled into the PWA and desktop-drawer JS bundles (`node build.mjs` and `node build.mjs --target=site`).
- **Desktop drawer parity:** Both `mountMobilePwa` (`site/remote/app.mjs`) and `mountDesktopDrawer` (`internal/wsdashboard/assets/generated/remote-chat.mjs`) share `frontend/src/remote-chat/` and must both render upgraded markdown, `<ws:split/>`, and `<ws:view>` cleanly without regressing desktop layout or CSP.
- **Visual reference:** `ai-docs/assets/mockups/261214/remote-chat-pwa-readability/index.html` (`develop @ 1d15956d7d71`).

## Prior Decisions

- 261205-feat-companion-brain-remote-chat-toggle (2026-12-05, ticket): "Brain Remote-Owner Reply Guidance (companion_brain_prompt.go): concise guidance instructing Brain to reply to [relation: remote-owner] mail via mailbox.send to the supplied handle" — bearing: contradiction-candidate
- 261205-feat-companion-brain-remote-chat-toggle (2026-12-05, ticket): "Use the existing 1:1 remote-owner mailbox.send mail path (owner (2337)=b)" — bearing: supports
- a30f077f74 (2026-12-07, commit): "Implements all 5 owner remote PWA UX items requested via 1:1 remote chat." — bearing: supports
- a8a00d8495 (2026-12-06, commit): "A separate ws-remote-account database preserves ws-remote-chat version 1 (T0); backup metadata remains allowlisted" — bearing: constrains
- 261201-epic-ws-companion-remote (2026-12-01, ticket): "Generalized Companion Remote Chat, separate from ws-ext ((1550)=a)" — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | frontend remote-chat/*.ts, site/remote/sw.js, companion_brain_prompt.go |
| scope.surface | cross-module | frontend bundle (PWA + dashboard drawer), Go prompt in wsdashboard |
| scope.new_public_symbol | yes | new exported markdown/split/view helpers in remote-chat/ (names unsettled) |
| scope.new_type_contract | no | the iframe bridge reuses the existing `wbDoc` `height`/`theme`/`size` postMessage protocol (`internal/wswhiteboard/assets/doc-frame.js`, `internal/wsdashboard/assets/dashboard-frames.js`, `frontend/src/lib/overlay-presentation.ts`) |
| scope.test_surface | new-files | existing ui-dom.test.ts, ui-layout.test.ts, companion_remote_test.go; new tests for split/view planned |
| complexity.reuse_points | confirmed | ws-view/compiler.ts, dsl.ts, sanitize.ts exist; reply_split.go semantics |
| complexity.side_effect_risk | moderate | shared bundle for PWA and desktop drawer; SW cache bump |
| risk.correctness | moderate | markdown parser extension and split/view detection outside fences |
| risk.fit | moderate | prompt currently forbids ws:view; desktop drawer parity |
| risk.test | moderate | needs Playwright 360px visual acceptance plus iframe lifecycle tests |
| risk.security_or_contract | high | sandboxed iframe srcdoc of agent-authored markup, postMessage validation |

## Phases

### Phase 1: Remote Chat PWA markdown, `<ws:split/>`, sandboxed `<ws:view>`, and mobile layout polish

Implement the complete readability, splitting, sandboxed `<ws:view>`, and mobile polish upgrade across the shared `remote-chat` frontend, standalone PWA shell, and `[relation: remote-owner]` agent prompt hook:

1. **Client-side Markdown & Typography (`agents-plugin-tool/frontend/src/remote-chat/ui-dom.ts`, `ui-styles.ts`, `ui-styles-mobile.ts`):**
   - Widen the plain-text shortcut in `ui-chat.ts` (the `/[\x60*\[\n]/` + list-marker test before `markdown(doc, ...)`) so single-line `#` headings, `> ` quotes, and `---` rules also reach the markdown renderer.
   - Extend `ui-dom.ts` markdown parsing to cleanly handle `#`/`##`/`###`/`####` headings, `---` horizontal rules, blockquotes (`>`), nested unordered/ordered lists, fenced code blocks, and inline code spans nested inside `**bold**` / `*italic*` (with safe DOM construction — no `innerHTML` injection).
   - Refine mobile typography, comfortable paragraph/heading spacing (`.rc-markdown` kept strictly as a child container inside `.rc-msg-bubble`), lighter inline code pills (`1px 5px`), borderless tonal surface tokens (`--wb-shadow`, `--wb-wash` already defined in `.rc-root` at `ui-styles.ts#L386-L387`; verify, do not redefine), safe-area insets (`env(safe-area-inset-*)`), and responsive widths (`360px` / `390px` / `412px`) incorporating the audited margin/alignment fixes.

2. **`<ws:split/>` Multi-Bubble Splitting (`agents-plugin-tool/frontend/src/remote-chat/ui-chat.ts` + new helper module if needed):**
   - Split incoming agent messages on standalone `<ws:split/>` lines outside fenced code blocks (matching `internal/wswhiteboard/reply_split.go` semantics) into consecutive `.rc-msg-bubble` elements inside one grouped `.rc-msg-row.rc-split-row` with unified `6px` inter-bubble spacing and single timestamp/header chrome.
   - Ignore `<ws:split/>` inside fenced code blocks or inline code spans.

3. **Sandboxed `<iframe srcdoc>` `<ws:view>` Rendering (`agents-plugin-tool/frontend/src/remote-chat/`, reusing `frontend/src/ws-view/`):**
   - Detect top-level `<ws:view ...>...</ws:view>` blocks starting at column 0 (outside fenced code blocks), split mixed prose + `<ws:view>` replies cleanly into prose bubbles and full-width `.rc-view-row` iframe cards.
   - Compile and sanitize `<ws:view>` via shared `frontend/src/ws-view/` (`compiler.ts`, `dsl.ts`, `sanitize.ts`) into a self-contained `srcdoc` document carrying embedded `ws-view` compact CSS, interactive state runtime (`ws-set`, `ws-toggle`, `active-when`, `v:tabs`, `v:when`, `v:drawer`, `v:popover`, `v:deep`), and clean code/text fallback rendering for `<v:mermaid>` and `<v:term formula>` (no Mermaid/KaTeX bundle in Phase 1). Fallback shape follows the mockup: `<v:mermaid>` becomes a collapsed `<details>` card (title + fallback badge in the summary, a one-line "renderer arrives later" note, then the diagram source in `<pre>`); `<v:term formula>` becomes an inline `.term` pill carrying the raw formula text plus a fallback badge.
   - Each `srcdoc` carries a restrictive `<meta http-equiv="Content-Security-Policy">` (`default-src 'none'`; inline script/style only; `img-src data:`) so the no-external-fetch rule is enforced by the browser, not by sanitization alone; inlined script/CSS text must escape `</script` and `<!--`.
   - Mount with `<iframe sandbox="allow-scripts" srcdoc="...">` (no `allow-same-origin`), `postMessage` auto-height & theme (`dark`/`light`) sync bridge reusing the existing `wbDoc` protocol as in `internal/wswhiteboard/assets/doc-frame.js`: frame posts `{wbDoc:"height",height}`, host posts `{wbDoc:"theme",theme}` and `{wbDoc:"size"}` (re-report request, used as the startup handshake on frame `load`); no new message shape, and the mockup's `{wbDoc:"ready"}` is not adopted. Sandboxed frames post with origin `"null"`, so the host validates `event.source === frame.contentWindow` plus finite, bounded height. Use shadow-safe `#root` padding + compensating negative margin on `.rc-view-frame` so `8px` card shadows are never clipped.
   - Keep iframe listeners bounded and cleanly torn down when timeline rows unmount or reset (`ai-docs/manuals/frontend-authoring.md` lifecycle contract).
   - Bound live iframe residency (`frontend-authoring.md` §4 counts embedded frames): mount a view frame only near the viewport, leave a placeholder sized to its last known height when it scrolls far away, cap the number of simultaneously live frames, and never reload an existing frame when an unrelated row update re-renders its bubble (the `ui-chat.ts` bubble re-render path must preserve mounted frames).

4. **Standalone PWA & Dashboard Asset Rebuild (`agents-plugin-tool/frontend/build.mjs`, `site/remote/index.html`, `site/remote/sw.js`, `site/remote/app.mjs`, `internal/wsdashboard/assets/generated/remote-chat.mjs`):**
   - Give `build.mjs` a string-import path that also works for the site target (today `plugins: siteTarget ? [] : [workerSource, inlineGuard]`, so `worker-source:` imports are dashboard-only) to inline the ws-view runtime (classic IIFE) and `internal/wswhiteboard/assets/ws-view.css` plus the `--wb-*` tokens the views depend on into the srcdoc template, for both the site and dashboard bundles.
   - Rebuild both dashboard (`node build.mjs`) and standalone site (`node build.mjs --target=site`) bundles and check bundle size stays reasonable. Both outputs (`site/remote/app.mjs`, `internal/wsdashboard/assets/generated/*`) are gitignored build artifacts (`.gitignore`), so there is no committed bundle diff; commit only sources and `site/remote/sw.js`.
   - Update `site/remote/sw.js` `CACHE` version (`ws-remote-shell-v5` -> `ws-remote-shell-v6`) and confirm `site/remote/index.html` CSP & theme bridge work seamlessly with sandboxed `srcdoc` iframes.

5. **Agent Envelope Writing Hint (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L44` + `companion_remote_test.go#L214`; corrected from `internal/wsremote/hooks.go`, which has no `remote-owner` text):**
   - Replace the existing "omit <ws:view> and <ws:act> markup there" clause (and update the test's required parts `omit <ws:view> and <ws:act>` / `lightweight Markdown`) so it no longer forbids `<ws:view>` (`(2971)`); keep the `<ws:act>` omission (`(2969)`).
   - Add a concise, downstream-neutral formatting hint for `[relation: remote-owner]` / remote-chat deliveries noting that Remote Chat supports standard Markdown, `<ws:split/>` multi-bubble breaks, and compact (~300px) `<ws:view>` cards (core components; Mermaid/KaTeX render as code/text fallback). Build on the existing `<ws:split/>` line at `companion_brain_prompt.go#L45` (extend it to cover Remote Chat bubbles) rather than repeating it.

6. **Verification:**
   - Frontend unit & contract suite: `cd agents-plugin-tool/frontend && node build.mjs && node build.mjs --target=site && npm run verify` (covering `tsc`, `node --test "src/**/*.test.ts"` including new tests for markdown extensions, `<ws:split/>`, `<ws:view>` sanitization/srcdoc/height-bridge/Mermaid+KaTeX fallback, and `TestFrontendSourceContract`).
   - Go tests & vet: `go test -race -count=1 ./internal/wsremote/... ./internal/wsdashboard/... ./internal/wswhiteboard/...` (or targeted packages) and `go vet ./...` + `GOOS=windows go vet ./...`.
   - Visual acceptance (required per approved mockup): Playwright render of the real built Remote Chat UI at `360x780` (plus `390px` sanity check) in both Dark and Light themes side-by-side against `ai-docs/assets/mockups/261214/remote-chat-pwa-readability/index.html`, confirming zero horizontal overflow, unclipped `<ws:view>` card shadows, proper `.kv` pill width, clean `<ws:split/>` bubbles, interactive `<ws:view>` state toggle resizing the iframe, and readable Mermaid/KaTeX fallbacks.

### Result (09ed622094) - 2026-12-14

Landed on `impl/develop/chemo-wrath-crown` (`a509963c9a..09ed622094`):
- `4f7decc18e` Companion Brain remote-owner hint: allows standard Markdown and compact (~300px) `<ws:view>` cards, with Mermaid/KaTeX shown as code/text fallbacks. `<ws:act>` stays forbidden. The `<ws:split/>` line now covers Messenger and Remote Chat. Tests are updated.
- `fa40620974` spine, `4f5f5d6c49` parser. `message-parts.ts` splits `<ws:split/>` and `<ws:view>` the way `reply_split.go` does: fence-aware, with inline code and only column-0 views. `ui-dom.ts` Markdown now supports headings (h5 and h6 clamp to h4), nested lists, blockquotes, rules, emphasis and links. Links are limited to an allowlist of schemes and the parser does not use innerHTML. Plain text skips the parser through `needsMarkdown`.
- `23ef66bc59` view frames. Each frame is a sandboxed `srcdoc` iframe with `sandbox="allow-scripts"` only (no same-origin). Its meta CSP is `default-src 'none'` with inline script/style allowed, `img-src data:`, and `base-uri`/`form-action` set to none. The view source is embedded as escaped JSON. The host accepts a height message only when its origin is `null` and its source is a live frame; heights are clamped to 24–6000px. Mermaid and KaTeX get code/text fallbacks. The `build.mjs` `viewFrameAssets` plugin inlines the runtime and `ws-view.css` + `page-code.css` into both bundles, and the build fails if either contains `<!--`, `</script` or `</style`.
- `3f9e23a822`, `3cae0f3fb3` timeline integration. Placement walks a cursor and never re-inserts nodes that are already in place, so row updates do not reload iframes. On phones, prose rows are 96% wide, human rows 88% and view rows 100%; split bubbles have a 6px gap. Inside frames, card prose flows inline, metrics stay 3-up and kv pairs fit on one line. `sw.js` cache bumped from `ws-remote-shell-v5` to `v6`.
- `cc89b1c4ca`, `09ed622094` review repairs. Inline scans are now linear on adversarial text: `_` delimiters that fail to close are marked dead, backtick runs use a lookup table, and link scans are memoized. Tests check this with an operation counter. Every live frame is near the viewport. Near slots past the cap wait in a placeholder queue and mount when a frame parks or is released. `VIEW_FRAME_MAX_LIVE` went from 6 to 4. Live frames are reported to the residency ledger (`frames` limit), and a test checks the budget.

Verification (integrated, at `09ed622094`):
- `node build.mjs`, `node build.mjs --target=site`: OK. `site/remote/app.mjs` grew from 900,255 B to 1,096,923 B.
- `npm run verify` (tsc, 3864 node tests, contract): 3861 pass, 0 fail, 3 skipped (existing env-gated skips). `TestFrontendSourceContract` ok.
- `go vet ./...` and `GOOS=windows go vet ./...`: OK (run at `3cae0f3fb3`; Go is unchanged since).
- `go test -count=1 ./internal/wsremote/... ./internal/frontendcontract/`: ok. `./internal/wswhiteboard/`: ok at `3cae0f3fb3`.
- `./internal/wsdashboard/`: FAIL, only `TestBoardJSONGoldenParity`. This was already failing on develop before this branch: `fd65a59873` changed `page-bpc.css` after the last golden regen in `80d8d931e2`. The branch does not commit a regen.
- In the first run `TestCompanionBrainMailAndSubagentSSEWithoutLLM` failed once under load. It passed 3/3 in isolation and passed in the rerun.
- Visual: Playwright on the real built bundle at 360/390/412 dark and light, plus desktop 1280, compared side by side with the approved mockup: match. The only differences are the native ws-view styling (tabs, article header, step chips). No horizontal overflow, card shadows are not clipped, kv pills hug their text, and tab and Mermaid toggles resize the iframe.

Decisions: the frame cap never evicts a near frame and queues extra slots instead. The cap is 4 because each frame is a separate realm compiling about 164 KB of inlined runtime and CSS. Mermaid/KaTeX render only as fallbacks (no bundles). `site/remote/index.html` sets no CSP, so the frames carry their own.

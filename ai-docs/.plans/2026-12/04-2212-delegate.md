# Delegate Plan: Per-Topic Hold/Resume Button — Pause/Play Icons & Grayed-Out Empty State

## Target
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/agent-zesty-refocus`
- Branch: `impl/develop/fix-wb-topic-hold-pause-play-icons` (based on `develop` @ `3bd6afd63`, which includes `3e1417b0e`)
- Compatibility tier: Pure T0 (UI/template/CSS/JS/tests only, zero backend/API changes)

## Owner Feedback (Live Check `(2285)`)
> "아니요. 보류 버튼은 이게 아니라 그 11자, 지금 그 메인 패널 상단에 사용된 거하고 똑같은 일시정지 아이콘이 되어야 합니다. 재개는 재생 버튼이 되어야 될 것 같고요. 보류할 토픽이 없는 경우에는 단순히 그 자리를 비우는 식으로. 비우기보단 일시정지 버튼을 회색으로 그레이아웃 시키는 식으로"

## Requirements

1. **Icon-only button matching the top global bulk-hold button** (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`, `page.css`, `pill.js`, Go render helpers):
   - Inspect how the top global bulk-hold button renders its Pause (`||`) icon (check `wsdashboard/assets/dashboard.tmpl`, `wsicons` / `icon "..."` template helper, `wswhiteboard/render.go`).
   - Reuse the **exact same Pause (`||`) icon** for the Hold action and a **matching Play (`▶`) icon** (same viewBox, stroke-width, dimensions, and visual family from the project icon set) for the Resume action.
   - Render the per-topic `.wb-topic-hold` button as a **compact icon-only square/mini button** immediately left of `.wb-topic-close` (`×`), matching `.wb-topic-close` height and borderless Material tonal style (`ai-docs/manuals/dashboard-style.md`). No visible text inside the button; keep localized `title` and `aria-label` attributes!
   - Keep both Pause and Play SVG icons accessible to client-side `pill.js` state transitions cleanly (e.g., two `<svg>` / `<span class="wb-hold-ico ...">` children toggled via CSS/state attribute on `.wb-topic-hold`, OR clean icon swap without duplicating raw SVG strings unnecessarily — toggling two rendered icon spans via CSS classes/data-attr is clean, CSP/Sanitizer-safe, and guarantees SSR matches JS!).

2. **Three explicit states on open topics** (closed topics keep omitting `.wb-topic-hold`, matching `.wb-topic-close`):
   - **Hold state (≥1 unheld open item):** enabled button showing the **Pause (`||`)** icon, default tonal button style, localized Hold `title`/`aria-label`, `data-hold-action="hold"`, `aria-pressed="false"`. Clicking holds all unheld open items in that topic.
   - **Resume state (≥1 open item and ALL open items are held):** enabled button showing the **Play (`▶`)** icon, held tonal accent (`.is-held` with `--wb-warn` / `--wb-warn-ink` + standalone fallbacks), localized Resume `title`/`aria-label`, `data-hold-action="resume"`, `aria-pressed="true"`. Clicking resumes all held open items in that topic.
   - **Empty / no open items state (open topic with 0 open items):** **DO NOT hide (`hidden`)** the button! Keep it visible in place next to `×` showing the **Pause (`||`)** icon in a **disabled, grayed-out state** (`disabled`, e.g. `data-hold-action="empty"` / `.is-empty`, muted gray color & reduced opacity, non-clickable, `cursor: default`) so the header layout never shifts. Clicking is a no-op.
   - Keep pending-request `disabled` gating and optimistic sync/rollback working seamlessly across all 3 states (`syncTopicBars` updates icon state, `disabled`, `title`, `aria-label`, `aria-pressed`, and `.is-held`/`.is-empty` whenever items are held, resumed, or answered).

3. **i18n hygiene (`internal/wsi18n/`):**
   - Preserve localized `title`/`aria-label` strings using existing `wsi18n` keys across all 11 locale tables.
   - Verify `go test ./internal/wsi18n/... -count=1` passes completely with ZERO unused English keys (`TestEveryEnglishKeyIsUsed`) and ZERO missing keys (`TestEveryUsedKeyIsInTheEnglishTable`).
   - Also check `pill.js` size (trim any dead text-label code cleanly so it stays lean).

4. **Tests to update & verify:**
   - `agents-plugin-tool/internal/wswhiteboard/topic_user_close_render_test.go`: verify SSR renders icon-only Pause (enabled) for unheld/mixed open topics, Play (enabled + `.is-held`) for all-held open topics, disabled grayed-out Pause (NOT `hidden`) for open topics with 0 open items, and omits the button for `Closed: true` topics.
   - `agents-plugin-tool/internal/wswhiteboard/testdata/pill-hold.test.cjs`: verify `syncTopicBars` transitions between Hold (Pause, enabled) ↔ Resume (Play, enabled, `.is-held`) ↔ Empty (Pause, `disabled`, visible — NOT hidden) when items are held/resumed/answered, plus rollback, pending gating, and `WsToast.show`.
   - `agents-plugin-tool/internal/wsdashboard/testdata/board-bulk-hold.browser.cjs`: verify live Chromium dark & light modes for:
     - Pause icon visible & enabled on unheld/mixed topic -> click holds topic -> switches to Play icon (`.is-held`) -> click resumes -> switches back to Pause icon.
     - Open topic with 0 open items keeps `.wb-topic-hold` visible (NOT hidden), `disabled === true`, showing Pause icon in grayed-out muted styling, and aligned without overlapping `.wb-topic-close` / `.tnote-toggle`.
     - Existing global bulk-hold button & sibling topic isolation remain intact.

## Verification (run before committing)
1. `node build.mjs --install` inside `agents-plugin-tool/frontend/` (never commit files under `assets/generated/` except `PLACEHOLDER`).
2. `node --test internal/wswhiteboard/testdata/pill-hold.test.cjs` (inside `agents-plugin-tool/`).
3. `go test ./internal/wswhiteboard -run 'TestTopic(HoldHeaderStates|UserClose)|Test.*Pill|Test.*Hold' -count=1` (inside `agents-plugin-tool/`).
4. `go test ./internal/wsi18n/... -count=1` (inside `agents-plugin-tool/`).
5. `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test ./internal/wsdashboard -run BulkHold -v -count=1` (inside `agents-plugin-tool/`).
6. `git diff --check`.
7. Keep strictly scoped (do NOT touch the 3 pre-existing unrelated `wswhiteboard` failures). Commit cleanly via `ws/git.commit` on `impl/develop/fix-wb-topic-hold-pause-play-icons` and report the commit SHA and verification summary.

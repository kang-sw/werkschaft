# Delegate Plan: Per-Topic One-Shot Hold / Resume Button Left of Topic Close (X)

## Outcome
Add a per-topic one-shot Hold / Resume toggle button immediately to the left of the topic close button (`.wb-topic-close`) in every whiteboard topic card header, reusing the existing `POST /s/<reply-id>/board/holds` bulk-hold endpoint with zero backend API changes (T0 transparent).

## Exact Behavior Specification
Inside each `section.topic[data-topic]` header (`.tophead > .tbar`), immediately before `.wb-topic-close`:
1. **No open asks (`.AskCount == 0`):** button is hidden (`hidden` attribute), kept dynamically in sync by `pill.js`.
2. **At least one unheld open ask (`.UnheldAskCount > 0`):** button is visible and labeled short **Hold** (Korean `보류`, localized across all 11 `wsi18n` locale tables). One-shot click submits `POST /s/<reply-id>/board/holds` with `{"ids": [<all unheld open item IDs in this topic>], "held": true}`.
3. **All open asks are held (`.AskCount > 0 && .UnheldAskCount == 0`):** button is visible and labeled short **Resume** (Korean `재개`, localized across all 11 `wsi18n` locale tables), with clear visual distinction (e.g., active/amber tonal style indicating held state ready to resume). One-shot click submits `POST /s/<reply-id>/board/holds` with `{"ids": [<all held open item IDs in this topic>], "held": false}`.
4. **In-flight & synchronization:** guard against duplicate clicks while the request is pending; on completion update `heldMap`, per-item `.wb-held` / `aria-pressed`, per-topic chips (`.chip.policy`, `.wb-chip-held`), this topic's Hold/Resume toggle, and the top-bar global bulk-hold button state cleanly. Do not alter `.wb-topic-close` click delegation in `topic-close.js`.

## Target Files & Manuals
Read before editing:
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/testing.md`

Expected edits:
- `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (around `:40`, immediately before `.wb-topic-close`)
- `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (per-topic state sync around `:347-371` + click handler reusing the bulk-hold POST helper with `held: true | false`)
- `agents-plugin-tool/internal/wswhiteboard/assets/page.css` (around `:406-420`, tonal styling harmonizing with `.wb-topic-close` in dark and light themes)
- `agents-plugin-tool/internal/wswhiteboard/render.go` / `view.go` (only if i18n keys need to be plumbed to JS/template data)
- All 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files (add short Hold / Resume keys + tooltips/aria-labels consistently across `en`, `ko`, `ja`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`; verify `wsi18n` tests pass)
- Tests:
  - `agents-plugin-tool/internal/wswhiteboard/topic_user_close_render_test.go` (or dedicated render test covering 0 asks hidden, unheld asks -> Hold, all held asks -> Resume, placement left of `.wb-topic-close`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-bulk-hold.browser.cjs` (extend or add test verifying one-shot Hold -> flips to Resume -> one-shot Resume -> flips back to Hold, plus scoping only to that topic's items without affecting sibling topics)

## Constraints
- Pure **T0 transparent** compatibility: reuse existing `POST /s/<reply-id>/board/holds` (`{"ids":[...],"held":true|false}`); do NOT change backend API routes or break older servers.
- Do not modify the existing top-bar global bulk-hold button behavior (keep changes cleanly scoped to the per-topic button and shared sync helpers).
- Follow Werkschaft's borderless Material tonal surface tokens (`dashboard-style.md`).
- Stay on branch `impl/develop/feat-wb-topic-hold-toggle-button` in worktree `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious`. Commit via `ws/git.commit` with `expected_branch: "impl/develop/feat-wb-topic-hold-toggle-button"`.

## Verification
1. `go test ./internal/wsi18n/...` — PASS (all 11 locale tables valid and used)
2. `go test ./internal/wswhiteboard/...` — PASS
3. Targeted browser/dashboard test covering `board-bulk-hold` (`go test ./internal/wsdashboard -run BulkHold` or exact test name) — PASS
4. `git diff --check` — PASS, clean working tree after `ws/git.commit`.

## Return Boundary
Return a concise `delegate-report` block with commit hash, changed files, and exact verification commands/results. Do NOT merge to `develop` or release the worktree.

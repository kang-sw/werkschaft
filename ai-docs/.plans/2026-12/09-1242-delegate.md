# Delegate Brief: Fix Sweep #95 Findings (`S95-1`..`S95-4`, `M1`, `M2`) in Execution Locks Resource Telemetry FE

- **Branch:** `impl/develop/fix-s95-exec-lock-telemetry-fe`
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\chowder-pectin-wince`
- **Findings report (read in full first):** `C:\Users\user\.cache\ws@kang-sw-devenv\proj\de04b4ac\review-paths\182c7ec9-01-findings.md`
- **Required manuals to read before editing:**
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`

## Scope & Required Fixes

All 4 Important findings (`S95-1`..`S95-4`) and 2 same-file Minor findings (`M1`, `M2`) from Review Watermark Sweep #95 target the production Execution Locks resource telemetry frontend (`830749c1ab`). Preserve full T0 compatibility with `261209-feat-exec-lock-resource-telemetry-backend` (`GET /api/locks/metrics`, 404/error fallback, existing DOM IDs/backtick shortcut `72a2e6fd2d`).

1. **`S95-1` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.css:1689`) — `[hidden]` specificity bug:**
   - `.shell-bottom .lk-trigger .lk-tele` (`:1670`) currently outranks the `[hidden]` rule, leaving the telemetry pill permanently visible even on 404/errors (showing empty `| CPU MEM` on >760px windows or stale percentages after a failed poll).
   - Fix specificity cleanly (e.g., `.shell-bottom .lk-trigger .lk-tele[hidden] { display: none; }`) and ensure error/404/no-data paths reliably hide the pill.

2. **`S95-2` (`agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs:1220` + `locks-timeline.browser.cjs` / `locks_timeline_browser_test.go`) — Real graph render & browser test coverage:**
   - Replace/augment the stubbed positive telemetry tests so the real graph rendering path in `dashboard-locks-view.js` executes and assertions fail if graph drawing is disabled or returns empty paths.
   - Add a real Playwright browser test in `locks-timeline.browser.cjs` / `locks_timeline_browser_test.go` that feeds realistic `/api/locks/metrics` telemetry payload(s) into the dashboard, verifies rendered SVG graph paths/metrics UI and telemetry pill values, AND verifies that a 404/error response actually hides `.lk-tele` (`display: none` / not visible) instead of showing `| CPU MEM` or stale values.

3. **`S95-3` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:554`) — Avoid full 24h SVG rebuild on every drag/zoom frame:**
   - Currently every drag/zoom frame rebuilds SVG paths from the full 24h sample history (38–83 ms/host in JS at backend sample counts).
   - Optimize graph path building so pan/zoom only processes samples within the visible viewport window (preserving 1 boundary point immediately outside each edge for line continuity) and decimates/buckets dense series (e.g., min/max or LTTB/bucketed envelope per horizontal pixel column when visible point count exceeds plot width), keeping per-frame work bounded (`O(visible_pixels)` rather than `O(24h_samples)`) and preserving accurate hover/crosshair lookup and gap handling.
   - Add deterministic unit test(s) in `locks-helpers.test.cjs` exercising 24h dense sample counts (matching backend cadence) across zoomed and full-range windows, verifying bounded output vertex count, boundary continuity, and correctness.

4. **`S95-4` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:264`, `dashboard-locks-view.js`, `agents-plugin-tool/internal/wsi18n/tables/*.json`, and any Go template/i18n wiring):**
   - Eliminate all hardcoded Korean/English pairs and bare English telemetry UI strings introduced in `dashboard-locks.js` and `dashboard-locks-view.js`.
   - Register proper `wsi18n` keys across all 11 locale tables (`en`, `ko`, `ja`, `zh-CN`, `zh-TW`, `de`, `es`, `fr`, `pt-BR`, `ru`, `vi`), wire them through the existing dashboard i18n surface (`t(...)` / `window.__wsI18n` / template strings as established in `dashboard-locks.js`), and verify zero unused/missing key failures in `internal/wsi18n`.

5. **`M1` (`dashboard-locks.css:1803`) — Non-composited infinite `box-shadow` animation:**
   - Replace `.lk-m-pulse` infinite `box-shadow` animation with a static shadow plus compositor-friendly `opacity` / `transform` pulse (`performance.md` rule 1).

6. **`M2` (`dashboard-locks.css:1889`) — Canonical design tokens:**
   - Replace `--wb-fail` hot tone with canonical `--wb-hot` and replace ad-hoc hard-coded series hex/light-theme overrides with canonical theme-aware CSS custom properties consistent with `ai-docs/manuals/dashboard-style.md`.

## Verification (Mandatory on `w5090` — NO local `go test`)

Run all verification on `w5090` via `ws/exec.locked`:
- `profile: "w5090"`, `lane: "parallel"`, `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`, `sync_mode: "incremental"`
- Environment:
  - `export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH`
  - `export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright`
- Commands (inspect `-v` output; require 0 FAIL / 0 SKIP on all target tests):
  1. Node locks suite: `npm exec --package=node@24 -- node --test internal/wsdashboard/testdata/locks-helpers.test.cjs`
  2. `wsi18n` suite: `go test -count=1 -v ./internal/wsi18n` (note: check if pre-existing `js.loading` failure exists on base; report exact base vs changed key status and ensure ZERO new missing/unused key failures from our keys!)
  3. Dashboard locks & CSS tests: `go test -count=1 -v ./internal/wsdashboard -run 'TestLocks|TestCSSClasses'`
  4. Windows cross-vet: `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard/... ./internal/wsi18n/...`

## Commit & Return Boundary

- Commit cleanly on `impl/develop/fix-s95-exec-lock-telemetry-fe` with a clear `## AI Context` section.
- **No `Co-Authored-By` trailer** (non-Claude worker policy).
- Leave any pre-existing untracked `agents-plugin-tool/.runtime/` untouched.
- Do NOT merge into `develop` and do NOT push.
- Report commit SHA, per-finding summary (`S95-1`..`S95-4`, `M1`, `M2`), exact verification commands and `-v` pass/fail/skip counts.

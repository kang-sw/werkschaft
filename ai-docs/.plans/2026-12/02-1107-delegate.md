# Plan: Fix Telemetry Tab Share Column Rendering & Row Alignment

## Objective

Fix two visual/layout defects reported from a live dashboard screenshot (`0ff948e675c84913-1.png`) in the Telemetry tab's **Share (`비중`)** column:

1. **Percentage text collides with progress bar**: In parent/group rows (e.g., `2.3B`, `$215.12`, `59.0%`), the percentage label and its progress bar render flush against each other with no separation.
2. **Parent vs. child vertical column misalignment**: Child/sub-rows (e.g., `1.3B` `33.3%`, `1B` `25.7%`) either omit the bar or fail to reserve the bar column width, causing right-aligned `%` labels in parent rows and child rows to sit on different vertical axes instead of forming a crisp tabular column.

## Investigation & Design Requirements

1. Inspect the telemetry view source (frontend TypeScript under `agents-plugin-tool/frontend/`, CSS/templates under `agents-plugin-tool/internal/wsdashboard/assets/`, and git history around commit `23a1fb8da` which touched share-meter rendering).
2. Read the applicable manuals before editing:
   - `ai-docs/manuals/frontend-typescript.md`
   - `ai-docs/manuals/dashboard-style.md`
   - `ai-docs/manuals/performance.md`
   - `ai-docs/manuals/testing.md`
3. Fix the Share (`비중`) cell DOM and CSS across both parent rows and child rows (and any other telemetry breakdown tables sharing the same share-meter component) so that:
   - The percentage text (`tabular-nums`, right-aligned, fixed/consistent min-width) and the progress bar have clean, consistent horizontal spacing (`gap`) and never touch or overlap even at `100.0%` or narrower viewports.
   - Parent rows and child rows share an aligned vertical axis for their `%` values AND bar tracks (either both rows render aligned sub-bars or child rows reserve the exact same bar track slot width when barless — check existing design intent in `23a1fb8da` and telemetry renderers so the visual hierarchy stays clear and consistent with Werkschaft's tonal style).
   - No unnecessary DOM churn or layout reflow regression; follow `performance.md` Frontend Minimal Updates.
   - Works cleanly in both dark and light themes and across locales (e.g., EN/KO).
4. Add or update unit/DOM/browser regression tests (frontend Node tests + Go/Chromium browser test if applicable under `agents-plugin-tool/internal/wsdashboard`) asserting:
   - Positive non-overlapping gap between `%` text bounding box and bar track bounding box in parent rows.
   - Aligned `%` right edges (within <= 1px tolerance) between parent rows and child rows in the Share column.

## Verification & Execution Rules

- **All Go commands (`go test`, `go build`, `go run`) and frontend build/tests MUST run remotely on `w5090`**:
  ```bash
  bash D:/sys_lock.sh remote w5090 run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; ...'
  ```
  - Never run local `go test`, `go build`, or `go run` (Windows V3 antivirus).
  - Never poll `exec.tail` or `sys_lock status` in a loop: launch long remote verification commands asynchronously and end your turn to wait for completion notification.
  - Keep any retry strictly limited to `exit 73` (`sys_lock` runner transient error).
- Rebuild frontend bundles / check generated assets as required by `ai-docs/manuals/frontend-typescript.md` (remember generated assets under `agents-plugin-tool/internal/wsdashboard/assets/generated/` are gitignored — do not stage gitignored files).
- Run `npm test` / typecheck / build in `agents-plugin-tool/frontend`, relevant `go test` suites in `agents-plugin-tool/internal/wsdashboard`, and `go build ./cmd/ws-mcp` on `w5090`.
- Commit cleanly on `impl/develop/telemetry-share-row-rendering` via `ws/git.commit` with clear `## AI Context`, keeping this plan file unchanged and **NO `Co-Authored-By` trailer**.
- Leave worktree clean with no untracked temporary files; do NOT release the worktree or merge into `develop`.

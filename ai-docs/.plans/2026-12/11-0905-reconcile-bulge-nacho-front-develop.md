# Plan: Reconcile `impl/develop/bulge-nacho-front` with `develop` (`f6a8f2d5eea44e61d914eb4c49f702122125613e`)

## Assignment
- **Target branch:** `develop` (assigned OID: `f6a8f2d5eea44e61d914eb4c49f702122125613e`)
- **Branch to repair:** `impl/develop/bulge-nacho-front` (currently at `e2b6ff7b1734674ba27d593a05be73d9e275e181`)
- **Conflict files (2):**
  1. `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`
  2. `ai-docs/manuals/release-compatibility.md`
- **Overlap files to sanity-check after merge:**
  - `agents-plugin-tool/internal/wsagent/runner_conv.go`
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`
  - `agents-plugin-tool/internal/wsdashboard/fixture_env_test.go`
  - `agents-plugin-tool/internal/wsdashboard/page_routes.go`
  - `agents-plugin-tool/internal/wsdashboard/pages.go`
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` (11 locales)

## Steps
1. Verify `git rev-parse develop` equals `f6a8f2d5eea44e61d914eb4c49f702122125613e` (if `develop` moved, stop and report the observed OID).
2. Run `git merge --no-ff develop` inside this worktree on `impl/develop/bulge-nacho-front`.
3. Resolve the 2 conflicts preserving BOTH sides cleanly:
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: preserve all tests/expectations from both `develop` (preview-region capture / alert-sound / rig-studio) and `bulge-nacho-front` (context-bar morph / telemetry / HUD).
   - `ai-docs/manuals/release-compatibility.md`: preserve all table rows from both `develop` and `bulge-nacho-front`, renumbering row numbers cleanly in ascending order without duplicate row numbers!
4. Inspect the auto-merged overlap files (`dashboard.tmpl`, `page_routes.go`, `pages.go`, `runner_conv.go`, `fixture_env_test.go`, `wsi18n/tables/*.json`) for any duplicate script tags, duplicate JSON keys, missing i18n keys, or semantic clashes.
5. Complete the merge commit cleanly (with `## AI Context` explaining the conflict resolution).
6. Run verification:
   - `npm run verify` (in `agents-plugin-tool/frontend` — confirms typecheck, unit tests, and `node build.mjs --check` across all bundles after merge; rebuild generated bundles if needed and commit if any generated asset changed).
   - `go vet ./...` (in `agents-plugin-tool`).
   - `go test -count=1 ./internal/wsi18n/...` (verifies all 11 locale tables parse cleanly with complete key parity).
   - `go test -count=1 -run 'TestAssetSource|TestCSSClassesDoNotCollideAcrossModules|TestDashboardAssets|TestPageRoutes' ./internal/wsdashboard` (and targeted `go test -race -count=1 -run 'TestContextBar|TestSessionUsage|TestHUD' ./internal/wsdashboard`).
   - `git diff --check`
7. Delete this plan file if untracked, confirm `git status` is clean, and do NOT merge into `develop` or push.

## Return Boundary
Report the observed `develop` OID, the new `impl/develop/bulge-nacho-front` tip SHA, exact conflict/overlap resolutions, and verification outputs.

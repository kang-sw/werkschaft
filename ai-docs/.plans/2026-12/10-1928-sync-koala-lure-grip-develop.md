# Plan: Sync `impl/develop/koala-lure-grip` with `develop` (`8e981ca8cd`) & Verify Overlaps + `//go:build browser` Tag

## Outcome
Synchronize `impl/develop/koala-lure-grip` (`261210-feat-file-preview-card-editing-and-save`, currently at `13b74e1bca8b6d6e4e18075cf781cbf383a9191c`) with assigned `develop` OID `8e981ca8cdaac9054b871d2b8c9427bffc3302e6`, verify all 13 overlapping files cleanly, apply the `//go:build browser` tag convention from `17bc79724f` to `preview_edit_browser_test.go` if required by `develop`'s guard test, and confirm all affected tests pass on `w5090`.

## Target Checkout & Branch
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\eastcoast-manpower-irritate`
- Branch: `impl/develop/koala-lure-grip`
- Assigned target OID: `8e981ca8cdaac9054b871d2b8c9427bffc3302e6`

## 13 `target_overlaps` to Verify
- `agents-plugin-tool/internal/wsdashboard/preview_outside_test.go`
- `agents-plugin-tool/internal/wsdashboard/webcard_entry_test.go`
- All 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`)

## Authorized Actions & Constraints
1. Merge `8e981ca8cdaac9054b871d2b8c9427bffc3302e6` into `impl/develop/koala-lure-grip` (`git merge --no-edit 8e981ca8cdaac9054b871d2b8c9427bffc3302e6`). If any conflict arises, resolve preserving both sides' intent.
2. Inspect the resulting merge across all 13 overlapping files:
   - Ensure `preview_outside_test.go` and `webcard_entry_test.go` compile cleanly and keep both sides' tests and build tags (`//go:build browser` if present on `develop`).
   - Ensure all 11 `internal/wsi18n/tables/*.json` files are valid JSON, preserve both `develop`'s edits (including `wsflow-guide` addition and Sweep #117 6-key deletions) and `koala-lure-grip`'s new preview-edit keys.
3. Check `agents-plugin-tool/internal/wsdashboard/preview_edit_browser_test.go` against the `//go:build browser` convention landed in `17bc79724f` (`261209-refactor-go-test-throughput-browser-and-git-split`):
   - Inspect `gallery_browser_test.go` and the browser-tag guard test on `develop`.
   - If `preview_edit_browser_test.go` needs `//go:build browser` to pass the untagged guard test (matching `gallery_browser_test.go`), add `//go:build browser` at line 1 cleanly.
4. Verify on `w5090` (NEVER run local `go test` on Windows due to AhnLab V3!) via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow", ".agents", ".claude-plugin", "scripts", ".github"], sync_mode: "incremental")`:
   - `export PATH="$HOME/.local/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"`
   - `export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
   - `export WS_PLAYWRIGHT_MODULE=/home/sw.kang-libhbs/ws-build/devenv-playwright/node_modules/playwright`
   - `export PLAYWRIGHT_BROWSERS_PATH=/home/sw.kang-libhbs/.cache/ms-playwright`
   - `ulimit -n 65536 2>/dev/null || true`
   - Do NOT use `set -o pipefail` or `/usr/bin/time` (w5090 runs dash).
   - Run:
     ```sh
     cd agents-plugin-tool && node frontend/build.mjs --install && python3 scripts/generate-package-assets.py && \
     go vet ./internal/wsdashboard/... ./internal/wsi18n/... && \
     GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsi18n/... && \
     go test -race -count=1 ./internal/wsi18n/... && \
     env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdashboard -run 'TestFSPreview|TestFSSource|TestFSSave|TestFSWritePreview|TestFSLocalBrowse|TestFSOutside|TestFSWrite|TestWebCard|TestBrowser|TestGuard' && \
     env -u WS_MCP_NAMESPACE go test -tags browser -race -count=1 -v ./internal/wsdashboard -run TestPreviewEditBrowser
     ```
   - Also run the exact browser-tag guard test package/name from `17bc79724f` (locate via grep on `//go:build browser` guard test) so we are 100% certain untagged `go test` and guard tests are green!
5. Delete this temporary plan file (`ai-docs/.plans/2026-12/10-1928-sync-koala-lure-grip-develop.md`) before finishing.
6. If any follow-up edit was needed after the merge commit (e.g., adding `//go:build browser` to `preview_edit_browser_test.go`), commit it cleanly via `ws/git.commit` on `impl/develop/koala-lure-grip` (NO `Co-Authored-By`, NO `followups`). Do NOT push or merge to `develop`.

## Return Boundary
Return a concise `delegate-report` containing:
- Final tip SHA on `impl/develop/koala-lure-grip` and observed `develop` OID (`8e981ca8cdaac9054b871d2b8c9427bffc3302e6`)
- Summary of the 13 overlap checks and whether `//go:build browser` was added to `preview_edit_browser_test.go`
- Exact w5090 verification results (0 failures, 0 unexpected skips)
- Any `dogfood_surprises:` encountered.

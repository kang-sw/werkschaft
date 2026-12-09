# Merge Conflict Resolution Brief: `wb-reply-panel-pairing` (`impl/develop/afar-audio-palm`)

## Assignment
Resolve the 4 merge conflicts between `impl/develop/afar-audio-palm` (HEAD `9a9eeb19a0c1a0c2390ef54899d101846e1d95e7`) and target branch `develop` (assigned target OID `8ba839e4521f01cb8f4230b2db2344d0f13ddb48`) inside `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment`, regenerate any derived assets (`agents-plugin-tool/frontend/build.mjs` and/or `generate-package-assets.py` if needed), verify on `w5090`, commit the merge commit cleanly on `impl/develop/afar-audio-palm`, and report the repaired tip SHA.

## Constraints
- Merge via `git merge --no-ff 8ba839e4521f01cb8f4230b2db2344d0f13ddb48` on `impl/develop/afar-audio-palm` (do NOT rebase).
- Preserve BOTH all recent `develop` changes (locks modal cards, hold-confirm, file-explorer details, whiteboard/wsflow updates) AND all `wb-reply-panel-pairing` Option B pairing features & review fixes (`c97db24a3`, `9fb36dec6`).
- Check the 4 conflict files:
  1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`
  2. `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`
  3. `agents-plugin-wsflow/rsrc/manifest.json` (regenerate via `python agents-plugin-tool/scripts/generate-package-assets.py` if appropriate so hashes/manifests match!)
  4. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`
- Also quickly audit semantic interactions on overlapping `wswhiteboard`/`wsdashboard` files (`dashboard-conv-turns.css`, `dashboard-layout.css`, `page-fold.tmpl`, `panel-diff.js`, `stream-panels.js`, `store.go`, `stream_view.go`, `timeline_facts.go`, `topic_facts.go`, i18n tables).
- No local `go test` (Windows V3 rule): run Go/browser tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", priority: "user", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` (use `lane: "parallel"` if running browser tests). Prepend:
  `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright`
- For wsdashboard `*Browser` tests, run `cd agents-plugin-tool && node frontend/build.mjs --install` inside the SAME `w5090` job (and commit any updated generated assets if frontend sources changed).
- Non-Claude worker attribution rule: commit must carry NO `Co-Authored-By` trailer.
- Delete this plan file (`ai-docs/.plans/2026-12/09-2005-delegate.md`) before reporting completion, leave the worktree clean, and report any `dogfood_surprises:`.

## Required Verification
1. Regenerate manifests/assets (`cd agents-plugin-tool && python3 scripts/generate-package-assets.py` & `node frontend/build.mjs --install` if needed).
2. On `w5090`:
   - `GOOS=windows GOARCH=amd64 go vet ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wslive/... ./internal/mcp/...`
   - `GOMAXPROCS=4 go test -p 2 -short -race -count=1 -v -run 'TestReplyPair|TestWhiteboardReplyPair|TestBoardPairedPanel|TestBoardCrossTopicChip|TestQueryReplyPairingProjection|TestDashboardAssetSourceAssembly' ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/mcp/...`
   - Verify 0 FAIL / 0 SKIP in `-v` output for the targeted new/changed tests.
3. Verify clean merge-tree against assigned target OID:
   - `git -c merge.directoryRenames=false merge-tree --write-tree 8ba839e4521f01cb8f4230b2db2344d0f13ddb48 HEAD` (exit 0)
4. Ensure clean working tree (`git status --short` empty) and report repaired HEAD SHA, observed target OID, resolved conflicts, and test outputs.

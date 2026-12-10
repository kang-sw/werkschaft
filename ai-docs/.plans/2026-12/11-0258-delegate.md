# Delegate Brief: Fix Pre-Existing `b30bfca530` Browser Test Failures (`TestHeadRenameScript` & `TestFileCardScrollBrowser`)

## Context
We are cutting `v0.55.6` from `release/0.55.6` (based at `b30bfca5308ead7dfa18613d0bdacd6f1c615fdd`). Two pre-existing `-tags browser` tests in `agents-plugin-tool/internal/wsdashboard` are failing on `b30bfca530` and must be fixed cleanly so both `release/0.55.6` and `develop` pass 3-OS `CI=1` verification:

1. **`TestHeadRenameScript`** (`agents-plugin-tool/internal/wsdashboard/label_route_browser_test.go`):
   - Observed failure under `go test -race -tags browser ./internal/wsdashboard -run '^TestHeadRenameScript$'`:
     `"an IME Enter neither saves nor closes: got [3,true] want [4,true]"`
   - Likely cause: commit `10b98f166c` added a double-quote toast guard to `labelSave` in `dashboard-actions.js`, and the moved Node test cases in `label_route_browser_test.go` were not updated accordingly. Verify the exact production vs test behavior before editing — do NOT weaken real IME Enter safety; fix whichever side (test expectation or production bug) is genuinely wrong.

2. **`TestFileCardScrollBrowser`** (`agents-plugin-tool/internal/wsdashboard/file_card_scroll_browser_test.go` and its fixture `file-card-scroll.browser.cjs`):
   - Observed failure under `go test -tags browser -count=1 ./internal/wsdashboard -run '^TestFileCardScrollBrowser$'`:
     - Fails 3/3 on `b30bfca530` at `fixture:105` (`settled()` `TimeoutError`).
     - Also note `fixture:110` searches for a button with title `wsT('js.preview.reload')`, whereas commit `1a4c0612f4` (`preview-track`) changed eligible cards' reload button title to a track tip.
   - Diagnose the actual root cause in `file-card-scroll.browser.cjs` / `file_card_scroll_browser_test.go` (and check whether there is a real product regression in `preview-track` or just a stale fixture selector/wait). Fix cleanly per `ai-docs/manuals/testing.md` (event-driven synchronization, no sleeps) and `ai-docs/manuals/frontend-typescript.md` if any TS/asset is touched.

## Environment Note
- If `go` or `node` is not found in `ws/exec.shell` / `ws/exec.locked` due to a minimal GUI-inherited `PATH`, prepend `export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"` in your shell commands.
- Use `ws/exec.shell` for fast narrow tests (`go vet`, single `-run` non-Chromium test) and `ws/exec.locked` (with NO `lane` parameter!) for Chromium browser runs / `-race` tests.
- Keep edits minimal and surgical so this commit can cherry-pick cleanly onto `release/0.55.6` AND merge cleanly into `develop`.

## Required Verification (all inside this worktree)
1. `go vet ./internal/wsdashboard/...` AND `go vet -tags browser ./internal/wsdashboard/...`
2. `go test -race -tags browser -count=3 ./internal/wsdashboard -run '^TestHeadRenameScript$'` -> 3/3 PASS
3. `go test -tags browser -count=3 ./internal/wsdashboard -run '^TestFileCardScrollBrowser$'` -> 3/3 PASS
4. If any JS/TS/asset file is modified, rebuild (`node frontend/build.mjs --install`) and run `npm run --prefix frontend verify` (0 failed).
5. Commit your fix cleanly on `impl/develop/fix-0556-browser-tests` with `## AI Context` explaining root cause and fix for both tests.

## Return Boundary
- Do NOT push or merge into `develop` or `release/0.55.6`.
- Report exact root cause of both failures, files changed, commit SHA, and full verification output.

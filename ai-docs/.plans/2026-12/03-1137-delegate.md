# Delegate Brief: Prepare `track/ws-ext` Merge into `develop` (`impl/develop/merge-ws-ext`)

## Outcome
Prepare branch `impl/develop/merge-ws-ext` (branched from `track/ws-ext` @ `15cff0913ece1432348a2b7e2f7bb6d382e08c5c`) inside worktree `D:\Workspace\Repos\.ws-worktrees\devenv\degrease-unadvised-nutcase` so that it cleanly integrates latest `develop`, resolves all merge conflicts and semantic overlaps, fixes the 7 unbaselined `time.Sleep` sites in `internal/wsext/supervisor_test.go` so `TestTestwaitRatchet` passes, passes full `w5090` verification, and is ready for the lead to land cleanly into `develop` via `ws/git.merge`.

## Worktree & Branch Boundary
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\degrease-unadvised-nutcase`
- **Branch:** `impl/develop/merge-ws-ext` (already checked out on `15cff0913ece1432348a2b7e2f7bb6d382e08c5c`)
- **Do NOT touch:** Root checkout `D:\Workspace\Repos\devenv`, `D:\Workspace\Repos\.ws-dashboard-worktrees\devenv\261201-1931`, or `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment`.
- **Do NOT merge into `develop` or push to `origin`.** Commit only on `impl/develop/merge-ws-ext` and return cleanly so the lead can release the worktree, coordinate the final ping with the `develop` lead, and merge + push.

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/testing.md` (event-driven synchronization, AST `TestTestwaitRatchet` rules — never add baseline rows)
- `ai-docs/manuals/config-settings-ui.md` (manifest, catalog, digests, translations parity)
- `ai-docs/manuals/release-compatibility.md` (preserve T0 compatibility for `ws-ext` additions)
- `ai-docs/manuals/ws-mcp.md` and `ai-docs/manuals/performance.md` where touched files require them

## Tasks

### 1. Merge Latest `develop` into `impl/develop/merge-ws-ext`
- Inspect `git rev-parse develop` (expected around `9308d56eafb9fea5103ea1e3d380858e4969337e` or newer; record exact SHA).
- Run `git -c merge.directoryRenames=false merge --no-ff develop` inside `degrease-unadvised-nutcase`.
- Resolve all **6 expected conflict files** (and any additional conflicts if `develop` moved):
  1. `agents-plugin-tool/internal/mcp/dashboard_config_test.go`
  2. `agents-plugin-tool/internal/mcp/dashboard_settings_config_test.go`
  3. `agents-plugin-tool/internal/wsdashboard/daemon_http.go`
  4. `agents-plugin-tool/internal/wsdashboard/pages.go`
  5. `agents-plugin-tool/internal/wsholder/manager.go`
  6. `agents-plugin-tool/internal/wsholder/manager_launch.go`
- Semantically audit and reconcile the **23 auto-merged overlap files** so neither `develop` fixes nor `track/ws-ext` features are dropped:
  - `agents-plugin-tool/internal/wsholder/manager_test.go` (reconcile with `develop`'s `manager_launch.go` refactor while preserving `track/ws-ext`'s Windows `py -3` fallback and tests)
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` (11 locales — reconcile `track/ws-ext` extension keys with `develop` key removals such as `js.tiers.playbook.*` so `wsi18n` parity tests pass)
  - `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`, `agents-plugin-tool/internal/mcp/config_transfer_audit_test.go`, `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js` (ensure `dashboard.extension_sources` + all `develop` settings/digests/counts stay consistent)
  - `agents-plugin-tool/internal/wsdashboard/daemon.go`, `daemon_runtime.go`, `daemon_start.go`, `localhost_auth.go`, `companion_pack_install.go`
- Check if `python3 scripts/generate-package-assets.py --check` reports drift after merging `develop` and regenerate if needed.
- Commit the resolved merge commit cleanly on `impl/develop/merge-ws-ext` (include `## AI Context` explaining key conflict resolutions; NO `Co-Authored-By` trailer).

### 2. Fix `TestTestwaitRatchet` Blocker in `internal/wsext/supervisor_test.go`
- Inspect the 7 raw `time.Sleep` sites in `agents-plugin-tool/internal/wsext/supervisor_test.go` (lines 45, 94, 98, 141, 183, 213, 1019) and any other unbaselined timer sites flagged by `TestTestwaitRatchet`.
- Replace them with deterministic event-driven synchronization (channels, conditions, polling helpers, fake clocks/hooks per `ai-docs/manuals/testing.md`). Do NOT add new rows to `internal-*-*.tsv` baselines. Only use `// testwait:allow <reason>` if a test genuinely measures elapsed real time and cannot be event-driven.
- Commit the test synchronization fix as a separate logical commit on `impl/develop/merge-ws-ext` (with `## AI Context`, NO `Co-Authored-By` trailer).

### 3. Verification on `w5090` (Mandatory — NO local `go test` on Windows due to AhnLab V3)
- Use `w5090` remote build/test slot via:
  ```bash
  D:/sys_lock.sh remote w5090 parallel-run merge-ws-ext 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/degrease-unadvised-nutcase' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; ...'
  ```
- Keep `--sync` inside the slot. Iterate with targeted packages first, then run the full final verification gate once:
  1. `python3 scripts/generate-package-assets.py --check`
  2. `cd agents-plugin-tool && go test -count=1 -run '^TestTestwaitRatchet$' ./internal/wstestutil`
  3. `cd agents-plugin-tool && go test -race -count=1 ./internal/wsext ./internal/wschat ./internal/wscred ./internal/wsholder ./internal/wsi18n ./internal/wsconfigservice ./internal/mcp ./internal/wsdashboard`
     *(If Playwright browser tests are invoked inside `wsdashboard`, set `export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright`.)*
  4. `cd agents-plugin-tool && GOOS=windows go build ./...`
  5. `git diff --check` and confirm LF-only line endings (CR=0 on modified files).
- Verify clean merge readiness against current `develop` using `ws/git.merge_plan(branches: ["impl/develop/merge-ws-ext"], target: "develop", format: "json")` (or `git -c merge.directoryRenames=false merge-tree --write-tree develop impl/develop/merge-ws-ext`).

## Constraints & Standing Rules
- **Non-Claude attribution rule:** Do NOT include any `Co-Authored-By` trailer or implementer marking in commits.
- **No local `go test` / heavy Go builds** on Windows (AhnLab V3).
- **Temp files:** Only under `D:/Temp/<purpose>/` and delete before returning. Never create folders in `C:/` or `D:/` root.
- **Ignore per-merge file-size advisories.**
- **Scope boundary:** Do not refactor unrelated code, do not touch `261127-feat-ws-pluggable-chat-mail-client` Phase 3 (`7c7226a36`) or ticket lease files, and do not push to `origin`. If `develop` moves mid-task and causes a new conflict, report observed `develop` OID and branch tip (or re-merge cleanly if trivial).

## Return Format
End with the standard `delegate-report` block including:
- Merged `develop` OID and final `impl/develop/merge-ws-ext` tip SHA + commit list
- Summary of how each of the 6 conflicts, notable overlaps, and 7 `supervisor_test.go` sleeps were resolved
- Exact `w5090` verification commands and observed pass/fail counts
- `git_merge_plan` / `merge-tree` status against current `develop`

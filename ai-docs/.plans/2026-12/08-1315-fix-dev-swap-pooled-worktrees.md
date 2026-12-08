# Delegate Implementation Plan: Admit Pooled Worktrees in `dev_swap.go` + `scripts/dev.py live-source` Helper

- **Branch:** `impl/develop/fix-dev-swap-pooled-worktrees`
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial`
- **Owner Decision:** `(2912)=a` (2026-12-08)

## Required Manuals
Read before editing:
1. `ai-docs/manuals/live-ui-workflow.md`
2. `ai-docs/manuals/performance.md`
3. `ai-docs/manuals/testing.md`

## Problem
`ai-docs/manuals/live-ui-workflow.md` prescribes iterating on FE-first UI work inside a pooled `full` worktree (e.g., `D:\Workspace\Repos\.ws-worktrees\devenv\<slug>`) and swapping it into the running daemon via `POST /api/dev/live-source/swap`.
However:
1. `d.devSourceRoots()` (`agents-plugin-tool/internal/wsdashboard/dev_swap.go:61-71`) currently collects roots only from `d.settingsTargets()` (`config_routes.go:183-204`), which delegates to `d.railBaseView()` -> `buildRailViewWith()` (`pageview_rail_build.go:144-148, 307-309`), where pooled worktrees are explicitly hidden (`railPooled` in `pageview_rail_repo.go:47-50`). Because pooled worktrees live at `../.ws-worktrees/<repo>/<slug>` (sibling of the repo root), `POST /api/dev/live-source/swap` fails with `403 "source path outside registered workspaces and worktrees"`.
2. There is no CLI helper in `scripts/dev.py` for querying status, swapping a worktree path, or reverting `/api/dev/live-source` — callers currently must manually read the daemon endpoint token, call `POST /auth/cookie`, and craft `Origin` + `Cookie` headers for `POST /api/dev/live-source/swap`.

## Specific Requirements

### 1. Admit Pooled Worktrees of Registered Repos in `dev_swap.go`
- Inspect `agents-plugin-tool/internal/wsdashboard/dev_swap.go`, `config_routes.go`, `pageview_rail_repo.go` (`railPooled`), and `internal/worktree` / `internal/mcp/worktree_tools.go` to see the exact canonical pool directory layout(s) (both sibling `<parent>/.ws-worktrees/<repo-name>` and in-repo `<repo>/.ws-worktrees`, plus any configured pool root if applicable).
- Extend `d.devSourceRoots()` so that for every registered workspace/worktree root already returned by `d.settingsTargets()`, it ALSO appends the canonical worktree pool root(s) belonging to that registered repo (deduplicated, without spawning `git` subprocesses on the interactive HTTP request path per `ai-docs/manuals/performance.md`!).
- **Strict Security Invariants:**
  - Preserve `filepath.EvalSymlinks` + `devSourceWithin` before and after `wsdevassets.Open(target)` (no path traversal, no symlink escape out of admitted roots).
  - Do **NOT** admit the parent `.ws-worktrees/` directory across all repos — admit ONLY the specific repo's pool subdirectory (e.g., `<parent>/.ws-worktrees/<repo-slug>` matching the registered repo's pool root)! Unregistered repos' pooled worktrees MUST still return `403`.
  - Keep existing admission behavior for registered workspaces and non-pooled worktrees 100% intact.

### 2. Focused Unit Tests (`agents-plugin-tool/internal/wsdashboard/dev_swap_test.go`)
- Inspect existing tests in `dev_swap_test.go` and `dev_recovery_test.go`.
- Add focused tests verifying:
  1. A pooled worktree under `<parent>/.ws-worktrees/<registered-repo>/<slug>` passes `admittedDevSource` / `POST /api/dev/live-source/swap` (`200`).
  2. A pooled worktree under `<parent>/.ws-worktrees/<unregistered-repo>/<slug>` is rejected (`403`).
  3. A symlink inside an admitted pooled worktree pointing outside the pool/workspace is rejected (`403`).
  4. Re-POSTing the same pooled worktree bumps `generation` cleanly and `/dev/ems/revert` still reverts cleanly.

### 3. Add `live-source` Subcommand to `scripts/dev.py` & Brief Manual Update
- Inspect `scripts/dev.py` to reuse its existing daemon endpoint/port/token discovery logic.
- Add `scripts/dev.py live-source`:
  - `status`: `GET /api/dev/live-source` -> print formatted status (`active`, `path`, `generation`, `build`, `swap_allowed`, `last_error`).
  - `swap <path>`: resolve `<path>` to absolute path, verify `<path>/agents-plugin-tool/internal/wsdashboard/assets/generated` has `.mjs` bundles (or warn clearly if missing so the user doesn't hit `500`), fetch `ws_dashboard_localhost` cookie via `POST /auth/cookie` (`Authorization: Bearer <token>`, no `Origin`), then `POST /api/dev/live-source/swap` (`Origin: http://127.0.0.1:<port>`, `Cookie: ws_dashboard_localhost=<val>`, body `{"path": "<abs>"}`), printing the response cleanly and exiting non-zero on HTTP error.
  - `revert`: fetch `ws_dashboard_localhost` cookie and `POST /dev/ems/revert` (`Origin` + `Cookie`), confirming reversion to embedded assets.
- Keep `scripts/dev.py` pure stdlib Python (matching existing style, Windows + macOS/Linux compatible).
- Update `ai-docs/manuals/live-ui-workflow.md` briefly to mention `python scripts/dev.py live-source status|swap <path>|revert` and note that pooled worktrees of registered repos are admitted automatically.

## Verification & Boundaries
- Local (1-2s): `python3 -m py_compile scripts/dev.py` (and `python3 scripts/dev.py live-source --help` to confirm CLI parsing).
- **Do NOT run `go test` locally on Windows (AhnLab V3 rule).**
- Run Go tests and Windows vet on `w5090`:
  `bash D:/sys_lock.sh remote w5090 parallel-run dev-swap-fix 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -race ./internal/wsdashboard -run "<exact matching test regex>" && GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard'`
- Commit cleanly on `impl/develop/fix-dev-swap-pooled-worktrees` via `ws/git.commit` (with `## AI Context`; NO `Co-Authored-By` trailer for non-Claude workers!). Do **NOT** push or merge to `develop`.
- Return a concise `delegate-report` block with commit SHA, changed files, exact verification commands/outputs, and any caveats.

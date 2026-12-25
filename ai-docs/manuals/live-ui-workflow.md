---
summary: Required before starting or editing Werkschaft dashboard/whiteboard UI work - FE-first live-source worktree loop, hybrid /lead-mockup split, esbuild watch, contract-lock handoff to backend worktrees, /dev/ems recovery, and repo-local guardrails.
---

# Live UI Workflow

Repo-local workflow for Werkschaft dashboard (`agents-plugin-tool/internal/wsdashboard/assets/`), frontend TypeScript (`agents-plugin-tool/frontend/`), whiteboard (`agents-plugin-tool/internal/wswhiteboard/assets/`), and mockup (`ai-docs/assets/mockups/`) work.

> [!NOTE]
> This manual is a repo-local specialization for `devenv` UI iteration and does **not** modify shipped `agents-plugin-wsflow/` skills or playbooks.

Frontend authoring, build/delivery, and runtime requirements are owned by
[Frontend Authoring & Runtime Contract](frontend-authoring.md).

## 1. Scope & Hybrid `/lead-mockup` vs Live-Source Decision Rule

Per `(2869)=a`, choose between `/lead-mockup` and direct live-source FE iteration based on the nature of the UI change:

| Change Type | Workflow | Target Location |
|---|---|---|
| Existing dashboard/whiteboard surface changes, CSS/interaction polish, or already-settled layouts | **Skip `/lead-mockup`**; iterate directly in a dedicated FE live-source worktree attached via `POST /api/dev/live-source/swap` | `impl/develop/fe-<topic>` worktree |
| Greenfield new screens or multi-option visual/layout comparisons (A/B/C alternatives) | **Keep `/lead-mockup`** | `ai-docs/assets/mockups/YYMMDD/<topic>/` |

Live dev source swap and emergency recovery (`(2832)=a`, `(2833)=a`, `(2834)=a`, `(2836)=a`) let a running dashboard daemon serve disk assets from an admitted worktree without rebuilding Go or restarting the daemon.

## 2. Dedicated FE Live-Source Worktree Loop

1. **Acquire a dedicated FE worktree.**
   - Acquire a pooled `full` worktree (for example, branch `impl/develop/fe-<topic>`).
   - Pooled worktrees of registered repositories are admitted automatically, including configured, sibling, and legacy in-repo pools (`d.devSourceRoots()` in `agents-plugin-tool/internal/wsdashboard/dev_swap.go`).
   - Admission resolves symlinks (`filepath.EvalSymlinks`) and enforces `devSourceWithin` (case-insensitive on Windows via `admissionPathKey`) both before and after `wsdevassets.Open(target)`. Paths outside registered workspaces/worktrees return `403`.

2. **Build frontend bundles BEFORE swapping.**
   - In `<wt>/agents-plugin-tool/frontend/`, run:
     ```sh
     node build.mjs --install
     ```
   - This populates `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs` so `generatedAsset()` never returns `500` on missing generated modules.

3. **Watch frontend TypeScript edits.**
   - For iterative `frontend/src/` work, keep esbuild watch running in the FE worktree:
     ```sh
     node build.mjs --watch
     ```

4. **Trigger the live-source swap.**
   - **Gate:** `-dev` builds (`<major>.<minor>.<patch>-dev`) allow swapping automatically. Release builds require the global-only setting `dashboard.dev_source_swap_enabled` set to `"true"` (read on every call; no daemon restart required).
   - **CLI:** `python scripts/dev.py live-source status`, `python scripts/dev.py live-source swap <path>`, or `python scripts/dev.py live-source revert` handles endpoint discovery and cookie authentication. The agent trigger approval policy below also applies to the CLI.
   - **Endpoints:**
     - `GET /api/dev/live-source` — returns status JSON (`active`, `path`, `generation`, `build`, `swap_allowed`, `swap_refusal`, `last_error`, `ems_url`).
     - `POST /api/dev/live-source/swap` — body `{"path":"<abs>"}` (max 4 KiB, no unknown fields), `Origin: http://127.0.0.1:$PORT`, and `Cookie: ws_dashboard_localhost=$COOKIE`.
   - **`daemon.curl` is permanently blocked on `/api/dev/live-source/swap`** (`(2834)=a`).
   - **Agent trigger policy (`(2870)=c`):**
     - **With explicit owner approval:** an agent may trigger `POST /api/dev/live-source/swap` (and same-path `Gen` refresh) via local `exec_shell` `curl` using the `ws_dashboard_localhost` cookie and `Origin: http://127.0.0.1:$PORT`:
       ```sh
       curl -s -X POST -H "Cookie: ws_dashboard_localhost=$COOKIE" \
         -H "Origin: http://127.0.0.1:$PORT" -H "Content-Type: application/json" \
         -d '{"path":"<worktree-or-agents-plugin-tool-abs-path>"}' \
         "http://127.0.0.1:$PORT/api/dev/live-source/swap"
       ```
     - **Without explicit owner approval:** the agent prepares and builds the worktree, then provides the exact swap command or lets the owner trigger the swap. (Once one-shot `call_user` command actions land, this becomes a zero-friction human-in-the-loop trigger.)

5. **Reload rules.**
   - `scripts/dev.py rerun daemon` automatically restores an active live-source mount after the replacement passes health checks, using normal swap admission. Pass `--embedded` to reset to embedded assets. Missing or rejected paths warn and fall back safely to embedded assets. Carry-over lives only in CLI memory, with zero daemon persistence or startup file I/O.
   - The active mount watches asset directories with native notifications on Windows/Linux. A one-second background metadata check covers confined symlink targets, platforms without a native adapter, and native watcher setup failures. Ordinary native mounts without symlinks do no periodic file scans. Save bursts are debounced before publishing a new content revision and generation.
   - Published edits invalidate compiled templates and conversation-entry HTML, and push an `assets` SSE event to open tabs. Warm page, stream, fragment and subresource requests share the compiled output from RAM.
   - Re-POSTing `POST /api/dev/live-source/swap` with the same `path` remains an explicit forced refresh. Closing the owning daemon unmounts the source and joins its watcher; an older daemon cannot unmount a successor's source.

6. **Emergency recovery (`/dev/ems`).**
   - Broken live assets keep the last-good compiled output for the same source root. `/api/dev/live-source` and `/dev/ems` report the build error. Before the first successful build, failures still return `500` with a Go-literal error page linking to `/dev/ems` (fragments/JSON return error text; LAN viewers get `"render failed"`). Template execution failures also retain this error response. Recovery keeps the mount active until the owner reverts it.
   - To restore embedded assets, click the `Live source · <basename>` chip in the dashboard header to open `GET /dev/ems` and click the red **Revert to embedded assets** button, or send `POST /dev/ems/revert` (same-origin local viewer; redirects `303` to `/dev/ems?reverted=1`).

## 3. Contract-Lock Handoff -> Backend Worktree Delegation

When UI work requires accompanying Go backend changes, freeze shared contracts **before** delegating backend work to a separate worktree so FE and BE branches merge cleanly without template or route collisions:

- HTTP routes, methods, and status codes.
- JSON request and response payload shapes.
- Go template data struct fields (`*PageData`).
- Boot JSON payload schemas (`*Boot`).
- CSS class names, `data-*` attributes, and custom-property token hooks.

## 4. Non-Live Surfaces & Operational Traps

1. **Trap 1: `entryCache` generation isolation.**
   A published in-place edit bumps `Gen`; `entry_cache.go` partitions cached HTML by `renderFor(generation, ...)`. Wait for publication before checking an edit. A same-path swap forces fresh entry rendering immediately.

2. **Trap 2: Missing `generated/*.mjs` on a fresh worktree.**
   With live source active, `generatedAsset()` reads only from the live root and never falls back to embedded copies. Swapping before running `node build.mjs --install` causes `500` errors on pages/routes that load generated modules.

3. **Trap 3: `daemon.curl` blocked on swap (`(2834)=a`).**
   `daemon.curl` can query `GET /api/dev/live-source` and trigger `/dev/ems/revert` (with its usual confirmation), but is permanently forbidden from `/api/dev/live-source/swap`. Follow `(2870)=c` for local `exec_shell` `curl` approval.

4. **Trap 4: Non-live surfaces still require a Go rebuild + daemon reload.**
   Live-source swap only covers `internal/wsdashboard/assets` and `internal/wswhiteboard/assets`. The following surfaces still require `scripts/dev.py rerun daemon` (never touching `AppData\Local\Werkschaft`):
   - Go template data structs and handler logic.
   - New HTTP routes or JSON endpoints.
   - Vendored Mermaid / KaTeX bundles.
   - Insights report runtime.
   - `wswhiteboard.ImageViewerAssets` (pinned embedded in `internal/wswhiteboard/render_assets.go`).
   - Go-literal HTML pages (`overlay_sandbox.go`, `session_finding.go`, `dev_recovery.go`).
   - MCP-server whiteboards.

## 5. Repo-Local Guardrails

- **Parallel worktree mode:** Never edit the root checkout directly; always work in a dedicated pooled worktree.
- **Live-mounted worktree advancement:** Never run a non-fast-forward `git merge`, `git rebase`, `git checkout`, or conflict resolution directly inside a live-mounted worktree. Perform all merges, rebases, conflict resolution, tests, and `build --check` in a separate integration worktree first. Advance a live-mounted worktree only with `git merge --ff-only <pre-tested sha>` to an already-verified commit. Before and after every swap or advance, inspect the worktree's actual gitdir (the worktree `.git` is a file pointing to it) and verify that no in-progress git operation (`MERGE_HEAD`, `REBASE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `rebase-merge/`, or `rebase-apply/`) and no unmerged index entries remain. After each swap, and before notifying the user (for example, via `call_user`), verify served JavaScript syntax with `node --check` against the served asset and run a headless page-boot smoke check with zero console errors.
- **Electron dev isolation:** Never overwrite `AppData\Local\Werkschaft` (the installed auto-updating app). Dogfood dev Electron builds only in `AppData\Local\Werkschaft-Dev`.
- **Fast-verification-first & Windows V3 build/test policy (`(3807)=a`):** On Windows with AhnLab V3, local `node frontend/build.mjs --install`, `npm run --prefix frontend typecheck`, and `npm test --prefix frontend` (plus tiny 1–3s `node --test` runs) are allowed. `npm run --prefix frontend verify` also invokes `go test` through its `contract` step, so run the complete `verify` command on `w5090` rather than locally on V3. For routine frontend changes targeting `develop`, pair those local frontend checks with asset parity (`python3 scripts/generate-package-assets.py`), the fast static source contract (`go test ./internal/frontendcontract/...`) and affected untagged `go test` checks on `w5090`, and the live-source visual peek/look gate. Hosts without V3 may run the complete `verify` and fast Go checks locally. Reserve `w5090` Playwright/`-tags browser` runs (`-run <specific>`) for opt-in targeted quantitative budget/protocol verification or specific browser bug reproductions — **never** run unfiltered per-ticket `go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard` sweeps, never babysit unrelated flaky browser tests, record unrun broad browser suites under `omitted:`, and leave `scripts/ci-test-shard.sh` / `ci_contract_test.go` contracts untouched.
- **Shipped-surface boundary (`AGENTS.md` Rules 4–5, `ai-docs/manuals/shipped-surface-boundary.md`):** Never leak any repo-local live-swap, `w5090`, or `Werkschaft-Dev` rules into `agents-plugin-wsflow/` or shipped MCP strings.

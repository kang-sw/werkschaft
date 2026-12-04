# Delegate Plan: Session Rail Background Exec Job Count Badge (`×M`)

## Target
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/appraisal-scallion-print`
- Branch: `impl/develop/feat-rail-bg-exec-count-badge` (based on `develop` @ `3bd6afd63`)
- Compatibility tier: Pure T0 (server-rendered rail HTML + additive Go/UI fields; zero new persistent storage or wire-breaking changes; zero extra file I/O per `ai-docs/manuals/performance.md`)

## Owner Decision `(2282)=a`
- **Visual design:** Match the existing Session Rail Subagent badge (`.sbn` at `assets/dashboard.tmpl:618` — cyan robot icon + subscript `×N`) right beside it with a matching background-exec icon + subscript `×M` badge (hidden when `0`).
- **Counting scope (`(2282)=a`):** Sum **lead + all recursive descendant subagents** across **both agent-origin and user-origin `!` hosted background exec jobs** (`HostedExecJobs` / `RunningOwners` across self + recursive subtree).
- **Hover card breakdown:** Show the total running background exec jobs and break down `direct N · subagents M` (localized across all 11 `wsi18n` locale tables) when descendant jobs are present (or keep clean single count when only direct jobs exist).
- **Worktree-fold rollup:** Mirror `.wt-rollup-sbn` in `assets/rail.js:963-1017` and `assets/dashboard-rail-leads.css:451-464` so collapsed worktree headers also sum descendant background exec counts next to the subagent rollup.

## Grounded Implementation Surface
1. **Go counting & rail row model** (`agents-plugin-tool/internal/wsdashboard/`):
   - Inspect `rail.go:67-79,142-143`, `pageview_rail_build.go:45-58`, `pageview_rail_row.go:47-69,261-315,396-402`, `pageview_hover.go:38-40,141-172`, and `exec_hud.go:43-69,241-289`.
   - Reuse the in-memory `HostedExecJobs` (`RunningOwners` map) and the session/agent tree (already loaded in memory during rail build — zero new disk I/O!) to compute per-lead:
     - `OwnExecJobs` (direct running hosted jobs for `reg.ReplyID`)
     - `DescendantExecJobs` (sum of `RunningOwners[descendantReplyID]` across all recursive descendants of that lead; guard against cycles/double-counting with a visited set)
     - `SubtreeExecJobs` (`OwnExecJobs + DescendantExecJobs`, or include process-local if applicable only without double-counting sibling leads — keep exact per-lead ownership semantics clear and tested!).
   - Confirm `ExecJobsChanged` (`daemon_runtime.go:106-124`) already invalidates/wakes the rail whenever hosted exec jobs start or stop.
   - Update `pageview_hover.go` & `pageview_rail_row.go` so the hover card renders total background jobs and localized direct/descendant breakdown when `DescendantExecJobs > 0`.

2. **Template, CSS & Worktree Rollup** (`agents-plugin-tool/internal/wsdashboard/assets/`):
   - `dashboard.tmpl:618`: Right after the `.sbn` subagent badge, render the background-exec badge (e.g., `.ebn` with `data-bgexec="{{.SubtreeExecJobs}}"` when `> 0`) using the exact same compact icon + `<span class="...">&times;{{.SubtreeExecJobs}}</span>` structure as `.sbn`.
   - Icon & color (`dashboard-rail-leads.css:234-252,370-417,451-464`):
     - Use a distinct existing icon from `wsicons` (e.g., `icon "app-window"` matching the hover exec metric at `dashboard.tmpl:632`, or `icon "terminal"` — check which looks crisper at 14-16px next to `icon "robot"`!) and a distinct Material tonal accent token (e.g., warm amber `--ebn-accent` / `--ebn-glow` in both dark & light themes per `ai-docs/manuals/dashboard-style.md`, cleanly contrasting with cyan `--sbn-accent`!).
     - Ensure zero CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).
   - `rail.js:963-1017`: Mirror `.wt-rollup-sbn` aggregation to sum `.ebn` counts into a matching `.wt-rollup-ebn` rollup badge on collapsed worktree headers (omitted when 0).

3. **i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add any new tooltip / aria-label / hover breakdown keys across ALL 11 locale tables (`en`, `ko`, `ja`, `zh-CN`, `zh-TW`, `de`, `es`, `fr`, `pt-BR`, `ru`, `vi`), reusing existing keys where appropriate.
   - Confirm `go test ./internal/wsi18n/... -count=1` passes cleanly (0 missing, 0 unused).

## Verification (run before committing)
1. `node build.mjs --install` inside `agents-plugin-tool/frontend/` (never commit files under `assets/generated/` except `PLACEHOLDER`).
2. Add/update Go unit tests in `agents-plugin-tool/internal/wsdashboard/` covering:
   - Direct-only, descendant-only (including multi-level nested descendants), combined self+descendant, and zero-count omission for rail row rendering (`.ebn` markup & `×M`).
   - Hover card breakdown (`OwnExecJobs` + `DescendantExecJobs`).
   - Both agent-origin and user-origin `!` hosted jobs counted.
   - `TestCSSClassesDoNotCollideAcrossModules` and rail render/rollup tests (including JS unit/browser check if a rail rollup test exists).
3. Run inside `agents-plugin-tool/`:
   - `go test ./internal/wsi18n/... -count=1`
   - `go test ./internal/wsdashboard -run 'Test.*Rail|Test.*Hover|TestCSSClassesDoNotCollide|Test.*Exec' -count=1`
   - `git diff --check`
4. Commit cleanly on `impl/develop/feat-rail-bg-exec-count-badge` via `ws/git.commit` (explicit paths only, include this plan if unchanged, exclude `assets/generated/`) and report the commit SHA and verification summary.

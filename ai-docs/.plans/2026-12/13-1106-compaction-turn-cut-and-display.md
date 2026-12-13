# Plan: Compaction Active Display ("압축 중") & Remaining Turn-Cut / Wake Fixes

- **Branch:** `impl/develop/fix-compaction-turn-cut-and-display` (based on `develop @ 212c5ce579`)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\charred-stencil-imbecile`
- **Owner Decision:** `(3757)=a` — **Pure T0** (use existing `wslive.Agent.Compacting` boolean already projected onto snapshots; zero new wire/ring fields, keep `PhaseCompacting` lead-only).

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/frontend-typescript.md`
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/live-ui-workflow.md`

## Scope

### Part A — Pure T0 Dashboard UI: Display `"압축 중"` Instead of `"대기 중"` / `"휴면"` While `Compacting == true`
1. **Compact HUD & Hover Card:**
   - `agents-plugin-tool/internal/wsdashboard/pageview_hud.go:153-162, 415-431`: Update `hudNodeState(a)` to return `"compacting"` when `a.Compacting` is true (so compacting depth-1 subagents are treated as active and not folded/hidden as `"idle"` in `hudProjection`).
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js:3-11, 37-40, 119-137, 161-178`: Add `"compacting"` to `HUD_STATE_KEYS` (`js.hud.compacting` = `"압축 중"`) so `hudStateText` / `hudUpdateNode` / `aria-label` display `"압축 중"`.
   - `agents-plugin-tool/frontend/src/hud-card.ts:181-182, 226-228` (and rebuild generated assets under `internal/wsdashboard/assets/generated/` per `frontend-typescript.md`): Support `"compacting"` in `cardModel` / `fill` so `.v-state` and `.tt-pill` display `"압축 중"`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css:121-152` & `dashboard-hud-card.css:25-33`: Add `[data-state="compacting"]` visual styles consistent with Werkschaft's dark tonal surface tokens (`dashboard-style.md`).
2. **Agents Panel, Compact Agents, & Model Hover:**
   - `agents-plugin-tool/internal/wsdashboard/pageview.go:341-366`: Include `a.Compacting` in `activeChild(a)` so an idle-compacting subagent stays in active agents instead of falling into `EndedAgents`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:321, 333, 641`: When `.Compacting` is true, render `{{template "tphase" "compacting"}}` (`phase.compacting` = `"압축 중"`) instead of falling through to `aended` (`"휴면"`/`"완료"`) or `"thinking"`/`"idle"`.
3. **Overview Agents:**
   - `agents-plugin-tool/internal/wsdashboard/overview_agents_route.go:287-288, 354-368`: Include `row.Compacting` in `active`, and do NOT overwrite `item.Phase = "compacting"` with `"holding"` when `row.Compacting` is true.
   - `agents-plugin-tool/internal/wsi18n/tables/ko.json` (`:2774` `js.overview.agents.state.compacting`) & `en.json` & `frontend/src/overview-agents.ts:104-121`: Align Korean wording to `"압축 중"` (matching `phase.compacting` / `js.hud.compacting`) and update affected tests if any assert the old label.

### Part B — Remaining `wsagent` Compaction Turn-Cut, Wake, & Held-Mail Fixes
Inspect the exact source lines before editing (`compaction.go:1-579` and `children.go:1-349` were not previously read by the explorer):
1. **Missed wakeup when `KindCompact` ends before `ev.compactCommandDone` (`agents-plugin-tool/internal/wsagent/runner_events.go:92-95, 143-154`):**
   - When `ev.compactCommandDone` clears `c.compactCommand = false`, call `c.kick()` and `c.releaseHeld()` so a `KindCompact` (`CompactEnd`/`CompactFailed`) that hit `compactIdle()` while `c.compactCommand == true` cannot swallow the wakeup or leave held child reports stranded.
2. **Rotated non-lead worker `postCompact` process-start gate (`agents-plugin-tool/internal/wsagent/compaction.go:1184-1195, 1715`):**
   - `finishExternalSessionRotation` clears `rec.SessionID = ""`. When `c.proc == nil` during `postCompact` for a rotated non-lead worker that has continuation work/note/mail, ensure `startProcess()` is allowed instead of blocked by `c.rec.Lead || c.rec.SessionID != ""`.
3. **Held-mail consistency across non-durable `postCompact` vs durable `compactDurableContinue()` (`agents-plugin-tool/internal/wsagent/compaction.go:1215-1246`, `durable_turn.go:123-150`):**
   - Ensure held `c.rec.Mail` is delivered cleanly **once** (neither duplicated when non-durable `postCompact` injects `formatHeldMailRestore` without consuming `c.rec.Mail` before `kickInput()`, nor silently omitted in durable `compactDurableContinue()`).
4. **Child turn-cut / empty `(no final message)` report edge cases (`agents-plugin-tool/internal/wsagent/compaction_turn_cut.go:135`, `compaction_native_reconcile.go:11-59`, `runner_events.go:675, 765-772`, `children.go` `settleTurn` / `reportBody:1252-1254`):**
   - Verify and fix cases where an interrupted child turn emits a non-empty abort/cancel `turnErr` or settles during native reconcile without final assistant text, preventing premature `TurnDone` settlement with `(no final message)` when compaction cut requested continuation.

## Verification (Mandatory Remote `w5090` for Go Tests)
- **NEVER run `go test` locally on Windows.** Run ALL `go test` on `w5090` via:
  `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", cmd: ...)`
  - Omit any legacy `lane` argument; start commands with `export PATH="/usr/local/go/bin:$HOME/go/bin:$HOME/.local/bin:$PATH"`; NEVER use `set -o pipefail`.
- Update/add focused regression tests in:
  - Dashboard/FE: `pageview_hud_test.go`, `overview_agents_route_test.go`, `pageview_holding_test.go` / `pageview_agents_test.go`, `frontend/src/hud-card.test.ts`, `frontend/src/overview-agents.test.ts`, `testdata/agents-island.test.cjs`
  - Agent: `compaction_turn_cut_test.go`, `ws_managed_compaction_test.go`, `compaction_native_reconcile_test.go`, `compaction_state_test.go`, `worker_compaction_test.go`
- Run:
  1. Frontend TS build + unit tests (`npm run verify` / vitest / esbuild per `frontend-typescript.md`)
  2. `go test -race ./internal/wsagent/...` and `go test -race ./internal/wsdashboard/...` on `w5090`
  3. `go vet ./internal/wsagent/... ./internal/wsdashboard/...`
  4. `generate-package-assets --check` (if generated/bundled assets changed) and `git diff --check`
- Temp files strictly under `D:/Temp/<purpose>/` (never C:/ or D:/ root); clean up before returning.

## Commit & Report
- Commit cleanly on `impl/develop/fix-compaction-turn-cut-and-display` via `ws/git.commit` with `expected_branch: "impl/develop/fix-compaction-turn-cut-and-display"` and `## AI Context` (split into 2 logical commits — UI T0 display + wsagent fixes — if cleaner, or 1 cohesive commit).
- Non-Claude implementer: **NO `Co-Authored-By` trailer**.
- Report exact commit SHA(s), changed files, verification outputs, and any `dogfood_surprises:`.

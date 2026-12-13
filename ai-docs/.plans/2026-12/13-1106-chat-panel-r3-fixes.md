# Plan: Chat Panel Per-Call Stream — R3 Review Fixes (#4 & #5)

- **Branch:** `impl/develop/glue-both-runny` (existing head `1594f15a380befa47c4d12cca1d4b8089099c7bd`; commit cleanly on top, do NOT rebase)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment`
- **Ticket:** `261213-feat-chat-panel-per-call-ring-and-chronological-stream` (Option B Pure T0 — zero new ring/wire fields)

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/frontend-typescript.md`
- `ai-docs/manuals/live-ui-workflow.md`

## Scope (Exactly 2 Codex-Review Important Findings)

### 1. Finding #4 — `wslive` `BatchCallCap` (>32 calls) Live-Call Loss in `ToolGap`
- **Target:** `agents-plugin-tool/internal/wslive/state_projection.go` (around line 236 and surrounding `BatchCallCap` / `ToolGap` / running-batch projection logic) and related `wslive` tests.
- **Bug:** When a running tool batch hits the 32-call cap (`BatchCallCap`), overflow live calls can be dropped/lost in `ToolGap` when earlier calls complete and subsequent live calls arrive.
- **Fix:** Preserve overflow live calls accurately across completed + live batch transitions without adding any new ring/wire fields (strictly T0 compatible) and without raising unbounded memory.
- **Required Test:** Add a 33-call regression test where 32 calls complete and the 33rd remains live, then completes — assert the 33rd live call is visible while running and the final completed count reflects all 33 calls with zero loss.

### 2. Finding #5 — Running `.au-dur` Triggers Redundant `/audit/events?call` Refetches
- **Target:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (around line 510) and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js` (around lines 753–758, `auHasCompletionSignal`), plus CJS/Go tests.
- **Bug:** In-flight running rows (`.au-run`) render `.au-dur`, causing `auHasCompletionSignal` to treat the running row as completed and refetch `/audit/events?call=...` on every live SSE/fragment update (performance regression).
- **Fix:** Reject `.au-run` rows in `auHasCompletionSignal` (and tighten template/markup semantics if needed) so running tool rows NEVER trigger `/audit/events` completion refetches until `.au-run` is removed on actual completion.
- **Required Test:** Add a unit/DOM test verifying zero `/audit/events` fetches occur across repeated live updates while a row has `.au-run` + `.au-dur`, and confirming the completion fetch fires once when `.au-run` clears.

## Out of Scope / Guardrails
- Do **NOT** write `### Result` or move/close the ticket yet (the lead will run an independent `code-review-lite` over `c510df7482..HEAD` before closing).
- Keep the ring cap unchanged (do not alter the `0.40x` retention density cap; that is a separate follow-up ticket).
- Do not touch unrelated files or pre-existing baseline failures (`Claude-import`, scroll-follow browser test, `TestConversationRowGrammarBrowser`, `go vet -tags browser`).
- Preserve LF line endings in existing LF files.

## Verification (Mandatory Remote `w5090` for Go Tests)
- **NEVER run `go test` locally on Windows** (AhnLab V3 trips on fake binaries). Run ALL `go test` on `w5090` via:
  `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", cmd: ...)`
  - Omit any legacy `lane` argument.
  - Non-login dash shell on `w5090`: always start commands with `export PATH="/usr/local/go/bin:$HOME/go/bin:$HOME/.local/bin:$PATH"` and NEVER use `set -o pipefail`.
- Run:
  1. `go test -race -count=3 ./internal/wslive/...` (including new 33-call cap test)
  2. `go test -race ./internal/wsdashboard/...` (focused/full as fast, citing any known pre-existing baseline failures cleanly)
  3. `go vet ./internal/wslive/... ./internal/wsdashboard/...`
  4. JS CJS tests covering `dashboard-audit-rows.js` (and `npm run verify` / `generate-package-assets --check` if applicable)
  5. `git diff --check`
- Temp files strictly under `D:/Temp/<purpose>/` (never C:/ or D:/ root); clean up before returning.

## Commit & Report
- Commit R3 changes cleanly on `impl/develop/glue-both-runny` via `ws/git.commit` with `expected_branch: "impl/develop/glue-both-runny"` and `## AI Context`.
- Non-Claude implementer: **NO `Co-Authored-By` trailer**.
- Report exact commit SHA, changed files, test commands + pass/fail output, and any `dogfood_surprises:`.

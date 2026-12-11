# Plan: Remediate Review Sweep #130 Important Findings (S130-C1, S130-C2, P130-I1 + Safe Minors)

## Objective
Fix all 3 open Important findings (plus 3 closely-coupled safe Minors) from Review Sweep #130 (`cf1fc3a49b..4319134f7c`) on branch `impl/develop/fix-sweep130-important-findings`.

Read the full Sweep #130 findings artifact first:
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/a82e40ab-01-findings.md`

## Findings to Fix
1. **S130-C1** (`agents-plugin-tool/internal/wsdashboard/assets/cards-scroll.js:127`):
   - Issue: When a newly opened card's saved scroll position gets clamped, the restore clears the pending target without keeping/persisting it, causing the saved position to be deleted entirely (worse than keeping the clamped position).
   - Fix: Preserve the intended restore/clamped scroll target cleanly per the `cards-scroll.js` contract (also check `T130-M2` in `file-card-scroll.browser.cjs:193` and add regression coverage for clamped restore retention + user input after clamped deadline).
2. **S130-C2** (`agents-plugin-tool/internal/wsdashboard/overview_agents_route.go:397` and agent-inspector / session-usage route):
   - Issue: S129-I2 properly stopped Overview's bulk list from scheduling cold SQLite warms for >256 ended agents, but nothing warms a single ended agent's usage on demand when the user opens that specific agent's inspector (so after a daemon restart or cache eviction, it shows dashes indefinitely).
   - Fix: Keep the bulk Overview list cache-only (do NOT regress S129-I2!), and trigger a single-agent bounded on-demand warm when the individual agent inspector / usage detail endpoint is opened for an uncached ended agent (read `a82e40ab-01-findings.md` and `overview_agents_route.go` / `session_usage*.go` carefully to pick the exact single-agent inspector path). Add unit/route test coverage.
3. **P130-I1** (`agents-plugin-tool/internal/mcp/commit_provenance.go:47`, plus **F130-M3**):
   - Issue: The 30s cold-open budget added in `26c0c03a5c` also applies while waiting behind another caller's database open on the registry path, allowing a successful `git.commit` or `git.merge` to block up to 30s instead of ~300ms.
   - Fix: Keep Windows cold-open resilience (do NOT regress `TestCommitProvenanceGitMerge/linear_docs` on cold Windows CI!) while ensuring `git.commit`/`git.merge` cannot stall up to 30s waiting behind another caller's DB open on the registry path (read `a82e40ab-01-findings.md` for the exact performance reviewer diagnosis and recommended mechanism). Name the timeout constant cleanly (`F130-M3`). Add regression test coverage.
4. **Coupled safe Minors** (in already-adjacent files):
   - **T130-I1** (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-reset.js:16`): guard `typeof document !== "undefined"` before `document.dispatchEvent(...)` so Node VM fixtures don't throw `document is not defined`.
   - **F130-M4** (`agents-plugin-tool/internal/wsmeta/store.go:45`): remove or align unused `OpenRetryBound` if confirmed dead code across the repo.
   (Leave `B130-1` baseline fixture debt untouched unless trivial and strictly safe.)

## Required Manuals & Constraints
- Read before editing:
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md` (strictly T0 transparent)
- If touching frontend/dashboard assets, verify whether any generated assets need rebuilding (`agents-plugin-tool/frontend/` or `wsdashboard` asset drift tests).
- Never pass `lane` to `ws/exec.locked`.

## Verification
From `agents-plugin-tool/`:
- `go test -race -count=3 ./internal/mcp -run TestCommitProvenance`
- `go test -race ./internal/wsmeta`
- `go test -race ./internal/wsdashboard -run 'TestOverviewAgents|TestSessionUsage|TestFileCardScroll|TestCardScroll|TestPreview|TestAsset'`
- `go test -race -tags=browser -run TestFileCardScroll ./internal/wsdashboard/...` (if browser tag works locally; report clearly if skipped/run)
- `git diff --check`
- Delete this plan file before committing (or ensure clean final tree) and commit on `impl/develop/fix-sweep130-important-findings` via `ws/git.commit` with `resolves: ["cardiac-maternal-octane", "bondless-borough-operable", "traffic-punctured-alive", "barge-dwelled-overfill", "photo-baffling-waffle", "submerge-stature-majority"]` (omitting any minor ID not actually resolved).
- Report commit SHA, changed files, per-finding fix summary, and exact verification commands + pass/fail output.

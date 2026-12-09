# Delegate Brief: Fix Sweep #96 Important Findings (S96-1 & S96-2)

## Target Checkout & Branch
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\frolic-suction-henchman`
- Branch: `impl/develop/fix-sweep96-important` (based on `develop @ 5a62ba82bbfefd02109c2c6dbe6e169943d786dc`)
- Reference consolidated findings artifact (read-only): `C:\Users\user\.cache\ws@kang-sw-devenv\proj\de04b4ac\review-paths\0db56672-01-findings.md`

## Scope (2 Bounded Important Fixes — T0)

1. **`S96-1` (Test) — `agents-plugin-tool/internal/wslockview/remote_test.go:199-209`**
   - Symptom: `TestRemoteHeldSnapshotRestoresQueuedOnly` puts every assertion on `own` inside `if a.Domain == own` without asserting `own` was actually found; a regression dropping `own` from `s.Remote[0].Attempts` passes silently.
   - Required fix: Track match count for `a.Domain == own` and assert `found == 1` (fail loudly if 0 or >1). Keep all existing assertions intact.

2. **`S96-2` (Performance) — `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:277-278` & `:530`**
   - Symptom: `lkSeriesCollect` allocates a fresh array (`ring.filter(...).slice(-57601)`) on every 1.5s modal poll response (`:530`) and passes it to `lkSeriesIndexed`, causing `WeakMap` `lkSeriesCache` to miss every single poll and rebuild the entire 24h min/max pyramid + point clones every 1.5s even when samples are unchanged (3 hosts × 17,280 pts: 23.5–34.1 ms base → 74.3–97.6 ms, ~0.13 MiB → ~6.72 MiB retained/host).
   - Required fix: Eliminate redundant per-poll full-ring copy + full min/max pyramid rebuild when the host ring/samples are unchanged (and update incrementally or reuse a per-host cached index keyed on host/ring watermark/last sample timestamp & length so unchanged 1.5s polls are O(1) and single-sample appends do not rebuild/re-clone the full 57,601-point ring). Verify memory remains bounded and chart rendering / zoom / pan / brush behavior is 100% preserved.
   - Add or extend deterministic unit tests in `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs` proving cache hit / zero redundant pyramid rebuild across repeated 1.5s poll ticks with unchanged samples AND correct update when a new sample arrives or ring resets/truncates.
   - Read `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` before editing.

## Constraints & Rules
- Compatibility tier: **T0** (test + internal JS cache optimization; no wire/API changes).
- Non-Claude worker rule: commit message must carry **NO `Co-Authored-By` trailer**.
- Do NOT run `go test` locally on Windows (AhnLab V3). Run all Go tests and Playwright/browser tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental", cmd: "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright; export PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && ...")`.
- Report any `dogfood_surprises:` if encountered.

## Required Verification (zero post-gate edits; inspect `-v` / test output for 0 FAIL / 0 SKIP)
1. `go test -v -race -count=1 ./internal/wslockview -run TestRemoteHeldSnapshotRestoresQueuedOnly` + full `go test -race -count=1 ./internal/wslockview/...`
2. `node --test internal/wsdashboard/testdata/locks-helpers.test.cjs`
3. `go test -race -count=1 ./internal/wsdashboard -run "TestLock|TestLocksTimeline"` (includes Chromium browser checks)
4. `GOOS=windows GOARCH=amd64 go vet ./...`
5. Verify a quick Node micro-benchmark / check showing repeated 1.5s poll calls on 3 hosts × 17,280 pts reuse cached index (sub-ms on unchanged polls).

## Commit & Return
- Commit explicitly changed files (exclude `ai-docs/.plans/...` or remove unused plan? Leave the brief file alone unless instructed — do NOT stage unrelated files) on `impl/develop/fix-sweep96-important` via `ws/git.commit`, passing:
  `resolves: ["statistic-strike-extras", "agnostic-festive-unsteady"]`
  so both Sweep #96 Important followup IDs are formally resolved in the commit!
- Return exact commit SHA, changed files, test outputs, micro-benchmark numbers, and `dogfood_surprises:` (or `none`).

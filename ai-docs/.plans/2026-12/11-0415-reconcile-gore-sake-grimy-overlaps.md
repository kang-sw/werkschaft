# Delegate Brief: Reconcile gore-sake-grimy Semantic Overlaps Against develop (a5533be2bb)

## Outcome
Merge `develop` (`a5533be2bb08093abe626a27f54af68a1744a4d2`) into `impl/develop/gore-sake-grimy` inside `/Users/kang-sw/.ws-worktrees/devenv/backshift-darkening-threefold`, verify/reconcile the 4 overlapping files with `strut-spout-diner` (`4c056f67e7`), ensure `go generate ./internal/mcp`, golden tests, return-shape baseline, catalog byte budget (<= 30,000 B full lead), and `exec_cutover` tests all pass cleanly, and leave `impl/develop/gore-sake-grimy` ready to merge into `develop`.

## Input Paths (Reported Overlaps)
- `agents-plugin-tool/internal/mcp/tools_generated.go`
- `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
- `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json`
- `agents-plugin-tool/internal/wsagent/exec_cutover.go`

## Authorized Actions
1. Run `git merge --no-ff a5533be2bb08093abe626a27f54af68a1744a4d2` on `impl/develop/gore-sake-grimy`.
2. Regenerate `go generate ./internal/mcp` (from `agents-plugin-tool`) and inspect `git diff` on the 4 overlapping files.
3. Run targeted verification:
   - `go vet ./internal/mcp/... ./internal/wsagent/...`
   - `go test -count=1 -run 'TestToolsGolden|TestCatalog|TestToolCatalog|TestReturnShape|TestDevOnlyDiscovery|TestWhiteboardExplore|TestExecLocked' ./internal/mcp`
   - `go test -count=1 -run 'TestExecCutover|TestAgyCutover' ./internal/wsagent`
   - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check` (from `agents-plugin-tool`)
4. If the combined catalog bytes exceed the 30,000 B full-lead cap (note `gore-sake-grimy` alone had 29,993/30,000 B before `strut-spout-diner` graduated `exec.locked`) OR any golden/baseline test fails:
   - Fix only the semantic overlap / generated artifacts / golden/baseline cleanly (if catalog bytes exceed 30,000 B and cannot be trimmed trivially without changing tool contracts, stop and report `status: blocked` with the exact byte counts and breakdown!).
5. Commit cleanly on `impl/develop/gore-sake-grimy` (keeping working tree clean, delete or do not leave untracked temp files). Do NOT push or merge to `develop`.

## Settled Constraints
- Remember `ws/exec.locked` has NO `lane` parameter; use `ws/exec.shell`/`ws/exec.run` for fast narrow tests and `go generate`.
- Strip `WS_*` / `WERKSCHAFT_*` if any mcp test is sensitive, and run `python3 scripts/generate-package-assets.py` before `./internal/mcp` tests.
- Do not push to `origin` or modify `develop`.

## Return Boundary
Return `status: done` (or `status: blocked` if catalog budget exceeds cap), the new tip SHA of `impl/develop/gore-sake-grimy`, observed `develop` OID (`a5533be2bb`), exact catalog byte counts, and verification outputs.

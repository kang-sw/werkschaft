# Fix TestHarnessWordingGolden Explore Golden Drift After (3531)=c

## Objective
Fix deterministic CI failure `TestHarnessWordingGolden` in `agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go:93`.

## Symptom
Mac CI=1 pre-flight on `306babf961b4` reported:
- `--- FAIL: TestHarnessWordingGolden (0.50s)` at `playbook_harness_golden_test.go:93`
- `testdata/harness-wording/claude-render-explore.golden`, `codex-render-explore.golden`, and `pi-render-explore.golden` do not match rendered output because rendered `## Process` contains the `(3531)=c` (`d8ab761734`) lines:
  `For large Git-tracked repositories, prefer \`ws/git.search\`\nwhen listed, or narrow \`ws/fs.grep\` by \`path\`/\`glob\`.`

## Authorized Scope & Constraints
- Inspect `git show d8ab761734 --stat` and `agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go` to confirm the extra lines in the `explore` playbook are intentional and verify how the golden files are updated.
- Update ONLY the drifted golden files under `agents-plugin-tool/internal/mcp/testdata/harness-wording/` (and inspect the exact `git diff` of those golden files to ensure ONLY the intentional `(3531)=c` wording delta appears, with LF line endings).
- Do NOT change production code or playbook wording unless you discover a genuine unintended bug (in which case stop and report).
- Never pass `lane` to `ws/exec.locked`.

## Verification
From `agents-plugin-tool/`:
1. `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
2. `go test -count=1 -run 'TestHarnessWording|TestPlaybook|Golden' ./internal/mcp ./internal/wsrsrc`
3. Verify `git diff` is strictly the expected golden lines and `ws/exec.list` has zero running jobs.

## Commit & Return
- Remove this plan file (`ai-docs/.plans/2026-12/11-1238-fix-harness-wording-explore-golden.md`) before committing.
- Commit ONLY the updated golden files on `impl/develop/fix-harness-wording-explore-golden` via `ws/git.commit` with `expected_branch: "impl/develop/fix-harness-wording-explore-golden"` and clear `ai_context`.
- Return commit SHA, exact golden diff summary, and verification results.

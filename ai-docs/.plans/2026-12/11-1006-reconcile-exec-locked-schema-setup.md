# Plan: Reconcile `impl/develop/fix-exec-locked-schema-exclusive-and-setup-contract` with `develop`

## Objective
Merge `develop` (`30a431269845aa004234cc58d2a7f69f575e5449`) into `impl/develop/fix-exec-locked-schema-exclusive-and-setup-contract` (`9aa68d02634b8598973d23295033149669419104`), reconcile overlapping generated artifacts with `(3531)=c` (`d8ab761734`), regenerate all derived files cleanly, and verify byte caps + tests.

- **Branch:** `impl/develop/fix-exec-locked-schema-exclusive-and-setup-contract`
- **Target branch:** `develop`
- **Assigned target OID:** `30a431269845aa004234cc58d2a7f69f575e5449`
- **Overlapping files:**
  - `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`
  - `agents-plugin-tool/internal/mcp/tools_generated.go`
  - `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
  - `agents-plugin-wsflow/rsrc/manifest.json`
  (plus `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json`, `agents-plugin-wsflow/rsrc/exec-locked-setup.md`, `ai-docs/manuals/ws-mcp.md`)

## Instructions
1. Confirm `git rev-parse develop` matches `30a431269845aa004234cc58d2a7f69f575e5449` (if it moved, report observed OID and stop).
2. Run `git merge develop --no-commit` inside `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious`.
3. Inspect `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` carefully to ensure BOTH `develop`'s `(3531)=c` changes (`fs.grep`/`git.search`) AND this branch's `exec.locked` schema/exclusive additions are preserved cleanly.
4. Regenerate all derived artifacts using the repository's canonical generators (check `Makefile` / `go generate` / `scripts/generate-package-assets.py` / `agents-plugin-tool/internal/mcp/` test regeneration flags):
   - `agents-plugin-tool/internal/mcp/tools_generated.go`
   - `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
   - `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` (if affected)
   - `agents-plugin-wsflow/rsrc/manifest.json` (via `python3 scripts/generate-package-assets.py`)
5. Run verification:
   - From `agents-plugin-tool/`:
     - `go test -race ./internal/mcp -run 'TestListedToolSchemasFitByteCap|TestToolsGoldenParity|TestToolsGeneratedFreshness|TestToolCatalogTiersAndBudget|TestReturnShapes|TestExecLocked'`
     - `go test -race ./internal/wsrsrc/...`
     - Notice: `(3531)=c` brought the full catalog close to the 30,000 B cap (`29,993/30,000 B`) and `exec.locked` was `1445 B <= 1450 B`. If `TestToolCatalogTiersAndBudget` or `TestListedToolSchemasFitByteCap` exceeds the cap after combining both branches, STOP and report the exact byte counts + failing test output (or tighten wording only if clearly safe and mechanical — prefer reporting if wording trade-off is non-trivial).
   - From repo root:
     - `python3 scripts/generate-package-assets.py --check`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
   - Check `git diff --check` and `git -c merge.directoryRenames=false merge-tree --write-tree 30a431269845aa004234cc58d2a7f69f575e5449 HEAD`.
6. Delete this plan file before committing (or ensure no untracked plan file remains), commit the merge resolution on `impl/develop/fix-exec-locked-schema-exclusive-and-setup-contract` with `## AI Context`, and report:
   - Repaired branch tip SHA & verified target OID (`30a431269845aa004234cc58d2a7f69f575e5449`)
   - Exact byte-cap test results (`TestListedToolSchemasFitByteCap`, `TestToolCatalogTiersAndBudget`)
   - Full verification command list and pass/fail results.

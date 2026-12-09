# Plan: Forward-Merge `origin/develop @ 101a8f4cb2` into `impl/develop/fix-ws-restore-worker-tool-catalog-drift`

## Goal
Resolve the 2 test-file merge conflicts (`agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` and `agents-plugin-tool/internal/wsagent/tool_catalog_test.go`) between `impl/develop/fix-ws-restore-worker-tool-catalog-drift` (`6778b0d36f8fbb33d6e1684ccb34c67cb3017011`) and `origin/develop @ 101a8f4cb2` so the branch merges cleanly into `origin/develop` with zero conflicts and all touched tests green.

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/release-compatibility.md`

## Exact Steps
1. Verify `origin/develop` reaches `101a8f4cb2` (run `git fetch origin develop` if local `origin/develop` is behind `101a8f4cb2`; verify exact OID of `101a8f4cb2` is an ancestor or equals `origin/develop`).
2. Merge `101a8f4cb2` (exact target OID, or current `origin/develop` if `101a8f4cb2` is already at tip — report exact merged OID!) into `impl/develop/fix-ws-restore-worker-tool-catalog-drift` (`git merge --no-commit 101a8f4cb2`).
3. Resolve the conflicts in:
   - `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go`
   - `agents-plugin-tool/internal/wsagent/tool_catalog_test.go`
   (and inspect any other merged/overlapping files to ensure BOTH `origin/develop @ 101a8f4cb2` changes AND our `<ws-restore>` worker catalog authority/profile drift + `installedCatalogHash` dedup changes from `6778b0d36f` are 100% preserved!).
4. Run final verification on `w5090` `lane: "lite"` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with PATH prepend:
   ```bash
   export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
   ```
   - `go vet ./...` and `GOOS=windows go vet ./...` (0 warnings).
   - `cd agents-plugin-tool && go test -race -timeout=180s -run='Test.*(Restore|Catalog|Worker|Compaction|Authority|Profile|Visibility|ToolCatalog)' ./internal/mcp/... ./internal/wsagent/... ./cmd/ws-mcp` (excluding only known unrelated base failures `TestAgentWorkerPlaybookRenderMatchesConnection`, `TestDevOnlyDiscovery`, `TestListedToolSchemasFitByteCap` if matched by regex).
5. Zero file edits after the final gate passes; complete the merge commit cleanly (include `## AI Context`, NO `Co-Authored-By` trailer).
6. Verify `git -c merge.directoryRenames=false merge-tree --write-tree 101a8f4cb2 HEAD` exits 0 with zero conflicts.
7. Report `status: done`, exact merge commit SHA, merged target OID, `merge-tree` output, verbatim final gate output, and any `dogfood_surprises:`.

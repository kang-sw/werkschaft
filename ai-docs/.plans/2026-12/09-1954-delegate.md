# Wave 2d Merge Conflict Resolution Brief (`impl/develop/map-ice-kabob`)

## Assignment
Resolve merge conflicts between `impl/develop/map-ice-kabob` (currently at `46198f826a26cc858bae960274cb17105eb81ff5`) and target branch `develop` (assigned target OID: `658f53684a69e1bf4a46fc472ae320e3be8a447d`) in this pooled worktree (`D:\Workspace\Repos\.ws-worktrees\devenv\capacity-idiocy-jot`), verify all affected packages on `w5090`, commit the merge commit cleanly on `impl/develop/map-ice-kabob`, and report the repaired tip SHA.

## Constraints
- Use `git merge --no-ff 658f53684a69e1bf4a46fc472ae320e3be8a447d` on `impl/develop/map-ice-kabob` (do NOT rebase or rewrite existing commits).
- Preserve ALL three feature sets cleanly with zero regressions:
  1. `fetch_dest` (`4a9854cb80`)
  2. `w5090-remote-gocache-trimpath-and-prune` (`b5f3f707c9`)
  3. Wave 2d (`impl/develop/map-ice-kabob` @ `46198f826a`: Windows loopback tunnel, `remote_links` + bracket escaping in `RemoteLinkExcludesForSync`, `max_cpu_count`, `remote_env`, `guard_processes` + exit 75/76, filtered `fetch_paths`)
- No local `go test` (Windows V3 rule): run all Go build/test/vet checks on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", priority: "user", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")`. Prepend:
  `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
- Non-Claude worker attribution rule: commit must carry NO `Co-Authored-By` trailer.
- Keep unrelated files untouched and delete this plan file (`ai-docs/.plans/2026-12/09-1954-delegate.md`) before reporting completion.
- Report any `dogfood_surprises:` encountered during work.

## Conflict Files (9)
1. `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go`
2. `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`
3. `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_worker.go`
4. `agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go`
5. `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json`
6. `agents-plugin-tool/internal/wslockremote/control.go`
7. `agents-plugin-tool/internal/wslockremote/fetch.go`
8. `agents-plugin-tool/internal/wslockremote/profile.go`
9. `agents-plugin-tool/internal/wslockremote/profile_test.go`

## Overlap Files to Audit for Semantic Interaction
- `agents-plugin-tool/cmd/ws-mcp/lock.go`
- `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_test.go`
- `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go`
- `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_paths.go`
- `agents-plugin-tool/cmd/ws-mcp/lock_remote_worker.go`
- `agents-plugin-tool/internal/wslock/outcome.go`
- `agents-plugin-tool/internal/wslockremote/start.go`
- `agents-plugin-tool/internal/wslockremote/sync_test.go`
- `ai-docs/manuals/ws-mcp.md`

## Required Verification
1. Regenerate package assets if needed (`python agents-plugin-tool/scripts/generate-package-assets.py` or on `w5090` `cd agents-plugin-tool && python3 scripts/generate-package-assets.py`) so i18n/config manifests match `exec_lock_profiles.json` cleanly.
2. On `w5090` (`priority: "user"`):
   - `GOMAXPROCS=4 go test -p 2 -short -race -count=1 ./internal/wslock/... ./internal/wslockremote/... ./internal/wsconfig/... ./internal/wsi18n/...`
   - `GOMAXPROCS=4 go test -p 2 -short -race -count=1 -run 'Lock|Remote|Wave2d|Fetch|Gocache|Trimpath|Prune|Settings|Manifest' ./internal/mcp/... ./cmd/ws-mcp/...`
   - `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wslock ./internal/wslockremote ./internal/mcp ./cmd/ws-mcp`
   - `GOOS=windows GOARCH=amd64 go vet ./...`
3. Verify clean merge-tree against assigned target OID:
   - `git -c merge.directoryRenames=false merge-tree --write-tree 658f53684a69e1bf4a46fc472ae320e3be8a447d HEAD` (exit 0)
4. Ensure clean working tree (`git status --short` empty after removing this plan file) and report repaired HEAD SHA, observed target OID, resolved conflicts, and test results.

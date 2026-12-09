# Plan: Distinguish `HostedMaxJobs` Eviction in `ws/exec.tail` (T0)

## Goal
When a finished hosted exec job is pruned to enforce `HostedMaxJobs` (`200`, `agents-plugin-tool/internal/execjob/hosted_types.go:318`), `ws/exec.tail` currently returns the same generic `"exec job not found"` error as for an unknown or cross-conversation ID. Record pruned `{id, owner}` entries in a bounded in-memory ring and return a distinct `ErrExecEvicted` (wrapping `ErrExecNotFound`) for the owning session only, while preserving cross-conversation isolation and zero hot-path disk I/O.

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/performance.md` (bounded in-memory caches, zero disk I/O)
- `ai-docs/manuals/testing.md` (deterministic, event-driven tests, no naked sleeps)
- `ai-docs/manuals/release-compatibility.md` (T0 compatibility verification)
- `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral MCP error wording)
- `ai-docs/manuals/ws-mcp.md`

## Exact Scope & Design
1. **Bounded owner-scoped evicted-ID ring in `agents-plugin-tool/internal/execjob/`:**
   - Add a bounded FIFO ring + O(1) lookup map on `Hosted` (e.g., `hostedEvictedCap = 512`, modeled on `externalGoneLimit` in `internal/wslockview/external_gone.go:8,104-108`) storing `id -> owner`.
   - Zero disk I/O; strictly bounded memory (evicting the oldest ring entry from both ring and map when capacity is reached).
   - Record `(id, job.Owner)` under `h.mu` when `hosted_launch.go:561-582` prunes a finished job to stay within `HostedMaxJobs`.
   - On job admission/insertion for an ID, delete any stale evicted record for that ID as defensive hygiene.
2. **Distinct `ErrExecEvicted` wrapping `ErrExecNotFound` (T0):**
   - Expose `ErrExecEvicted` such that BOTH `errors.Is(err, ErrExecEvicted)` and `errors.Is(err, ErrExecNotFound)` evaluate to `true` (so existing callers/tests asserting `errors.Is(err, ErrExecNotFound)` continue to pass unchanged).
   - In `Hosted.owned(owner, id)` (`internal/execjob/hosted_ops.go:420-429`): when `id` is absent from `h.jobs`, check the evicted map. **ONLY if `evictedOwner == owner`** return `ErrExecEvicted`. If `id` was evicted for a *different* owner (or never existed), return plain `ErrExecNotFound` so cross-conversation existence is never leaked (preserving `internal/mcp/server_exec_hosted_test.go:461-463`).
3. **Clear MCP `exec.tail` error surface in `agents-plugin-tool/internal/mcp/server_exec_hosted.go`:**
   - Inspect how `exec.tail` (and adjacent `exec.*` handlers at `server_exec_hosted.go:78-99`) format errors returned from `Hosted`.
   - When `errors.Is(err, execjob.ErrExecEvicted)`, emit a clear, concise, downstream-neutral error message stating that the exec job was evicted from retained history (cap 200) and its output is no longer retained — while keeping unknown and cross-conversation lookups on the existing `"not found"` error text.
   - Do NOT change any persisted SQLite/disk schema, MCP tool schema, or public MCP argument (strictly T0).
4. **Tests:**
   - `internal/execjob/`:
     - Pruned finished job returns `errors.Is(err, ErrExecEvicted) == true` and `errors.Is(err, ErrExecNotFound) == true` for its owner.
     - Cross-conversation lookup of a pruned job ID returns plain `ErrExecNotFound` (`errors.Is(err, ErrExecEvicted) == false`).
     - Truly unknown ID returns plain `ErrExecNotFound` (`errors.Is(err, ErrExecEvicted) == false`).
     - Bounded cap enforcement: recording > cap evictions keeps map/ring length <= cap and drops oldest IDs cleanly.
   - `internal/mcp/`:
     - `exec.tail` returns the clear evicted-history message for an owner's pruned job while preserving existing `"not found"` behavior for unknown and cross-conversation IDs.

## Verification Gate (`w5090`, `lane: "lite"`)
Run on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with PATH prepend:
```bash
export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
```
1. `go vet ./...` and `GOOS=windows go vet ./...` (must exit 0 with 0 warnings).
2. `go test -race -timeout=180s ./internal/execjob/...`
3. `go test -race -timeout=180s -run='TestHostedExec|TestExec' ./internal/mcp/...`

## Commit & Return Boundary
- Zero file edits after the final verification gate passes.
- Commit cleanly on `impl/develop/fix-exec-tail-evicted-job-error` using `ws/git.commit` (include `## AI Context`, NO `Co-Authored-By` trailer, keep this untracked plan file out of the commit).
- Report `status: done`, exact commit SHA, touched files, verbatim final gate output, and any `dogfood_surprises:`.

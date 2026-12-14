---
title: "근거 검색(rationale.query) 취소·시간 제한·스트리밍 안전장치 및 클론 공용 SQLite 커밋 캐시"
---

# Rationale Query Bounded Streaming Scan and Clone-Shared SQLite Commit Cache

## Background

During dogfooding on `devenv` (`24,736` commits, 32 worktrees, Windows + AhnLab V3), invoking `ws/rationale.query` without `since` failed with a misleading `git log ... -n 20001: exit status 1 <up to ~40 MB partial stdout>`:

1. **Unbounded scan + Windows cancellation misreporting:** `scanCommits` (`agents-plugin-tool/internal/wsrationale/commits.go:52-92`) runs `git log --date=short --diff-merges=first-parent --name-only ... -n 20001` via `wsgit.ExecRunner.RunGit` (`internal/wsgit/git.go:35-63`), which calls `cmd.CombinedOutput()` with no deadline, no process-tree kill, and no output cap. On `devenv` this takes **24–34s** idle (82s under load) and streams **41.4 MiB** per call (far past the `commits.go:12-15` 2s follow-up trigger). When the request context is cancelled mid-scan, Go on Windows calls `TerminateProcess(handle, 1)` and `Cmd.Wait` prefers `exit status 1` over `ctx.Err()`, so `wsgit.RunGit` drops the cancellation cause and embeds up to 40 MiB of partial git stdout straight into the MCP error response (`internal/mcp/server_util.go:109-129`). Furthermore, `ws/do` passes `RemainingBudget` as a field rather than a ctx deadline for `rationale.query` (`internal/wsdo/run.go:558-560,616-627`).
2. **Silent truncation past `scanCap`:** `devenv` has `24,736` commits > `scanCap = 20000`, so every full `rationale.query` currently silently truncates and drops the oldest ~4,700 commits' rationale.
3. **Immutable commit metadata re-walked on every call:** A commit's hash, author date, subject, body (`## AI Context` / `## Ticket Updates`), extracted ticket stems, and `--diff-merges=first-parent --name-only` path list are immutable by commit OID, yet re-streamed from Git on every call. (Supersedes dropped research `260924-research-rationale-incremental-history-cache`.)

## Decisions

- **(3843)=a (bounded scan & Windows cancellation fix):** Preserve cancellation causes, kill the full Windows git process tree (`gitbatch.Bound` / `gitbatch.RunOutput` pattern), bound scans with an internal 20s timeout (`internal/mcp/git_search.go:33` precedent) returning an actionable hint to narrow with `since`/`paths`, replace `CombinedOutput` with streaming stdout + early-stop/cap, and propagate `ws/do` `RemainingBudget` as an inner-call ctx deadline (matching `computerUseTool`).
  - Rejected: Introducing a default narrow `since` window (e.g., 90 days) that silently shrinks default query coverage; only patching error text without addressing the 34s/41 MiB full scan.
- **(3845)=a (single 2-phase ticket: Phase 1 guardrails -> Phase 2 clone-shared SQLite commit cache):**
  - **Phase 1 (merge first):** Land all cancellation, Windows process-tree kill, 20s timeout, streaming early-stop, and `ws/do` remaining-budget deadline guardrails across all modes (`queryScan`, `queryPickaxe`, `querySite`).
  - **Phase 2 (merge second):** Build an incremental clone-shared SQLite commit+path cache under `wsstate.CloneProjectDir` (`~/.cache/ws@.../proj/<rootID>/`, shared across all 32 worktrees — matching `do-state.db` in `internal/mcp/do_state.go:94-97,128`), using `modernc.org/sqlite` + `wssqlite.FileURI` + multi-process `WAL` + `synchronous=NORMAL` + `busy_timeout` + `auto_vacuum=INCREMENTAL` + `schema_version` / `ErrNewerSchema` guard (`internal/wsdostate/store.go` & `internal/execjob/hosted_store.go` patterns).
  - Keep existing in-memory BM25 ranking (`internal/wsrationale/bm25.go:35-68`) in Phase 2 to preserve exact ranking parity (do not switch to SQLite FTS5 `bm25()` silently); eliminate the 20,000-commit `scanCap` truncation for cached `queryScan` paths; keep `queryPickaxe` (`-S`) and `querySite` (`-L`) on direct Git behind Phase 1's bound; on ANY SQLite error (corruption, newer schema, lock timeout), automatically fall back to the uncached Phase 1 bounded Git scan so the cache can never break `rationale.query`.
  - Rejected: Splitting into two separate tickets; building the cache before Phase 1's cancellation/streaming guardrails (cold build itself needs the bounded/streaming walker, and pickaxe/site cannot use a commit cache).
- **(3846)=a (delayed post-boot idle 1-time background warm-up):**
  - In hosted daemon mode, after daemon startup and session restoration settle, trigger a **delayed idle (30–60s post-boot) low-priority single-flight background warm-up** — **at most one repository/clone at a time** — ONLY for clones whose rationale SQLite cache is missing or incomplete.
  - Persist cold-backfill commits in **resumable chunks/transactions** (e.g., newest-first batches of ~1,000 commits per WAL transaction) so a daemon shutdown/restart cancels cleanly without losing progress and subsequent restarts incur zero cold work once complete.
  - Queries arriving before warm-up completes (or in standalone agentless mode without a daemon) fall back seamlessly to lazy/uncached bounded execution without blocking daemon startup.
  - Rejected: Immediate startup-time cold build (risks regressing Office PC 9.7s daemon boot time and AhnLab V3 startup I/O); strictly lazy-only build that always forces the first caller to pay the full 34s cold scan.
- **Compatibility tier: T0 transparent.** Both phases change no MCP tool schema, arguments, `/mcp` hello, or tracked store format. The SQLite DB is a purely derived local cache under `wsstate.CloneProjectDir`: old binaries ignore it, deleting it rebuilds cleanly from Git, and newer-schema / error conditions degrade transparently to the uncached Git scan.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/ws-mcp.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Multi-worktree & Windows safety:** Never use `locking_mode=EXCLUSIVE` (multiple MCP processes/worktrees may access during handover; use `wsdostate` WAL + `busy_timeout` + Windows-safe `wssqlite.FileURI`). Handle Windows ~32 KB argv limits when fetching missing OIDs by chunking (~700 OIDs/call).
- **Shallow-clone invalidation:** Record shallow state (`.git/shallow` presence/marker) in cache metadata so unshallowing a clone (same `HEAD`, deeper history) invalidates/backfills rather than assuming tip match means complete history.
- **Honest measurement (`ai-docs/manuals/performance.md`):** Measure before/after on quiet windows (repeated runs) including post-cache in-memory record/BM25 time and `scanTickets` (~1,990 files) cost; leave ticket-file caching and FTS5 ranking out of scope unless follow-up measurements warrant a new ticket.

## Phases

### Phase 1: Bounded Streaming Scan, Cancellation Cause, Process-Tree Kill, and ws/do Budget Deadline

1. **Preserve cancellation cause and cap error output (`internal/wsgit/git.go`, `internal/gitbatch/`):**
   - When a Git subprocess fails with `ctx.Err() != nil`, wrap `ctx.Err()` (`errors.Is(err, context.Canceled)` / `context.DeadlineExceeded`) and omit/cap partial stdout instead of embedding up to 40 MiB into the error string (preserving the non-cancel `git %s: %w: %s` format byte-identical).
   - Adopt `gitbatch.Bound` whole-process-tree termination on Windows for `wsrationale` Git invocations.
2. **Bounded streaming scan & actionable timeout (`internal/wsrationale/commits.go`, `site.go`, `internal/mcp/server_dispatch_git_worktree.go`):**
   - Replace buffered `CombinedOutput` in `scanCommits` with a streaming reader that parses records incrementally, enforces a cap/early-stop, and applies a 20s default internal timeout (matching `git.search` at `internal/mcp/git_search.go:33`) returning an actionable error advising `since` / `paths` narrowing.
   - Propagate `ws/do` `RemainingBudget` into an inner-call `context.WithTimeout` for `handleRationaleQuery` (matching `computerUseTool` at `internal/mcp/server_dispatch.go:372-379`).
3. **Tests and verification (`w5090`):**
   - Regression tests: mid-run ctx cancellation preserves `context.Canceled`/`DeadlineExceeded` and keeps error text bounded (no multi-MB stdout dump); timeout returns actionable `since`/`paths` guidance; `ws/do` inner deadline cancels long scan cleanly; fast repos show zero behavior change.
   - Run `go vet ./...` and `go test -race ./internal/wsgit ./internal/wsrationale ./internal/mcp` on `w5090`.
   - Land and merge Phase 1 before beginning Phase 2.

### Phase 2: Clone-Shared Incremental SQLite Commit Cache and Delayed Post-Boot Warm-Up

1. **Clone-shared SQLite store (`internal/wsrationale/`):**
   - Store derived per-commit immutable data (OID, author date, subject, body, extracted `## AI Context` / `## Ticket Updates` blocks & ticket stems, dictionary-encoded or normalized first-parent changed paths) in `<CloneProjectDir>/rationale-cache.db` via `modernc.org/sqlite` + `wssqlite.FileURI` + WAL + `busy_timeout` + `auto_vacuum=INCREMENTAL` + `schema_version` (`ErrNewerSchema`) + shallow-clone marker.
   - Implement incremental sync against `HEAD` (fast-path `<tip>..HEAD` when stored tip is ancestor; `git rev-list HEAD` set-difference + chunked `--no-walk=sorted` backfill on branch switch/force-push; `INSERT OR REPLACE` idempotency across concurrent worktrees) with chunked/resumable WAL transactions (~1,000 commits/batch).
   - Serve `queryScan` from cached commit+path rows without `scanCap = 20000` truncation while preserving exact existing BM25 ranking parity (`bm25.go`); fall back automatically to Phase 1 uncached bounded scan on any DB error, lock contention timeout, or schema mismatch.
2. **Delayed post-boot idle warm-up (`internal/wsdashboard/` / daemon startup wiring):**
   - Schedule a single-flight, cancellable, 1-clone-at-a-time background warm-up starting 30–60s after daemon boot settles, skipping clones that already hold a complete cache and yielding/stopping cleanly on daemon shutdown.
   - Keep standalone/agentless `ws-mcp` lazy with zero startup overhead.
3. **Tests, benchmarks, and verification (`w5090`):**
   - Unit + `-race` tests covering: cold chunked build + resume after mid-build cancellation; warm incremental delta on new commits; branch switch / force-push / unshallow invalidation; concurrent multi-handle WAL reads/writes; corrupt DB / newer `schema_version` automatic fallback to uncached scan; exact result parity between cached and uncached `queryScan` (including >`scanCap` history); delayed idle warm-up cancellation on shutdown.
   - Measure and report before/after latency (`queryScan`, `scanTickets` split) and cache DB size.
   - Run `go vet ./...` and `go test -race ./internal/wsrationale ./internal/mcp ./internal/wsdashboard` on `w5090`.

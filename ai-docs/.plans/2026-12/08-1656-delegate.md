# Wave A-2: P0 Steady-State V3/DLP I/O Storm, `wsauditstore` Writes & Heap, `rememberInsightsEvidence`, `bufio.Reader` Pool & `wsinbox`

- **Branch:** `impl/develop/perf-wave-a2-io-storm-audit-insights` (base `develop @ 799b4e2d3873210b04cd287ae30f655b31f26e90`)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\clergyman-lushly-election`
- **Compatibility Tier:** T0 (transparent; preserve all wire/storage/revocation semantics)

## Mandatory Manuals to Read Before Editing
- `ai-docs/manuals/performance.md` (memory-first state, delta appends, zero hot-path I/O)
- `ai-docs/manuals/testing.md` (event-driven sync, no wall-clock sleeps)
- `ai-docs/manuals/release-compatibility.md` (T0 transparent)

## Hard File-Boundary Rules (Parallel Wave Safety)
- **DO NOT TOUCH** `wswhiteboard/`, `mcp/whiteboard_*`, `mcp/dashboard_page.go`, `mcp/dashboard_topic_scoped.go`, `mcp/session_layout.go` (reserved for Tier B `d1436e1d09` shared sessionStore!), `wsdevassets/`, `wsdashboard/pages.go`, `wsdashboard/fragment_route.go`, `wsdashboard/page_routes.go`, `wsdashboard/page_regions.go`, `wsdashboard/sse.go`, `wsdashboard/dev_recovery.go`, `wsdashboard/pageview_hud_tier.go`, `wsdashboard/topic_*_route.go`, `wsdashboard/bootstrap_prompt.go` — sibling Wave A-1, Wave A-3, and Tier B branches own those.
- **Keep security-sensitive files stat-always:** Do NOT weaken stat-always revocation checks on `wsdashboard/access.go` (`readSecretState`) or `key.json` gate reads (`mcp/session_layout.go:246`).
- **NO `Co-Authored-By` trailer** in commits (non-Claude worker rule).
- **NEVER run `go test` locally on Windows (AhnLab V3).** Run targeted verification on `w5090`:
  `bash D:/sys_lock.sh remote w5090 parallel-run wave-a2 12 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\clergyman-lushly-election' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
  Always inspect `-v` output (`0 FAIL / 0 SKIP` on target tests) and run `-race` on changed/new tests.

## Concrete P0 Targets (Proven by Live PID 46824 10s Steady-State JSON Delta + Clean pprof + Axis 2 Audit)

### 1. Steady-State File I/O #1 (76.0% of all daemon I/O: `179.7 stat/s` + `7.7 read_file/s` + `6.7/s` + `2.4/s`)
- **Seams:**
  - `agents-plugin-tool/internal/wsstate/read_cache.go:37-67` (`ReadFileCached`)
  - `agents-plugin-tool/internal/wsconfig/` (`config.go:144`, `repo.go:78`, `global.go:58`, `project_scope.go:140,172`, `tier_routing_scope.go:31`, plus in-process writers)
  - `agents-plugin-tool/internal/wsdashboard/endpoint.go:79` (`ReadEndpoint`)
  - `agents-plugin-tool/internal/wsstate/paths.go:296-337` (`gitIdentity` `:305` `.git` stat, `2.4/s`)
  - `agents-plugin-tool/internal/wsdashboard/registry.go:330-385` (`ReadRegistration` `:345` stat, `6.7/s`)
- **Root cause:** `ReadFileCached` executes `wsstate.Stat(path)` on EVERY call (no lease), plus files written within the 2 s racy window are never cached (`read_cache.go:57-64` -> `7.7 read_file/s`). `gitIdentity` stats `.git` before checking its warm cache. `ReadRegistration` stats on every call even though the daemon holds authoritative rows in memory.
- **Fixes (preserving cross-process convergence & security revocation):**
  - Add a scoped short-lease API (e.g., `ReadFileCachedWithLease(path string, lease time.Duration)` + explicit `InvalidateReadCache(path string)` / `InvalidateReadCachePrefix(dir string)` called by in-process writers) and wire it ONLY to **non-security** hot readers:
    * `wsconfig` layers (2s lease + explicit invalidation on every `wsconfig` write so in-process config edits are visible immediately and hand-edits converge within ≤2s).
    * `wsdashboard/endpoint.go:79` (2s lease + explicit invalidation on write/error).
    * Keep `wsdashboard/access.go` (`readSecretState`) and `mcp/session_layout.go` (`key.json`) on stat-always `ReadFileCached`!
    * For in-process writers that know the exact bytes they just wrote (or via `SeedReadCache` / explicit update), avoid penalizing our own writes with repeated racy-window full re-reads where safe (check existing `read_cache_io_test.go` & `access_secret_cache_test.go` so all existing tests stay 100% green!).
  - In `wsstate/paths.go:296-337` (`gitIdentity`): serve warm `gitIdentities` hits under a short lease (e.g., 5s, matching `ParallelWorktreeMode` TTL) with existing invalidation hooks (`ForgetPlainRoot`, `InvalidateParallelWorktreeMode` — also narrow `clearParallelWorktreePaths` to the affected path where safe!).
  - In `wsdashboard/registry.go:330-385` (`ReadRegistration`): serve warm registration cache hits under a short lease (1–2s), forcing revalidation on `WriteRegistration`, `LockRegistration`, takeover, and `RefreshClock` transitions.
  - Add targeted unit tests asserting stat-count drops to 0 on repeated warm reads within the lease and immediate visibility after in-process write/invalidation!

### 2. Steady-State File I/O #2 (`wsauditstore/fileops.go:20:write`: `18.9 writes/s` / `20,722` in 12m) & Heap #1 (`326.7 MB / 969.6 MB`!)
- **Seams:**
  - `agents-plugin-tool/internal/wsauditstore/store_writer.go:34-58`
  - `agents-plugin-tool/internal/wsauditstore/ring_recover.go:388-404` (and `ring.go` / `ring_query.go` / `PinCapture`)
- **Root causes:**
  1. `store_writer.go:34-58` issues 1 `f.Write` per event without batching queued events, emits a separate `{"t":"fin"}` `f.Write` on tiny idles, and writes high-frequency low-value adapter noise (`keep_alive`/`tool_progress`/`usage_update`) synchronously.
  2. `ring_recover.go:388-404` retains full decoded `wsaudit.Envelope` objects (including up to 1 MiB payloads) permanently in RAM (`r.events` + `PinCapture` up to 256 MiB), consuming **326.7 MB** of live heap!
- **Fixes:**
  - **Write batching:** Drain/coalesce all ready queued events into a single `bytes.Buffer` and perform **one `f.Write`** per batch; coalesce idle `{"t":"fin"}` writes cleanly (do not emit redundant empty/duplicate `fin` writes on micro-idles) while preserving durability on flush/close. Check and honor existing audit tests (`wsauditstore` tests) carefully regarding event fidelity!
  - **Offset/metadata-only ring index (Heap #1 fix):** Store lightweight offset + size + compact metadata (`ts`, `kind`, `seq`/session id, etc.) in `r.events` / `ring.index` instead of keeping full decoded `wsaudit.Envelope` bodies permanently in heap, reading/decoding full envelopes on demand from the segment at the indexed offset when queried! Bound `PinCapture` memory safely so steady-state heap drops dramatically without breaking any `wsauditstore` recovery/query tests.

### 3. Alloc #3 (`rememberInsightsEvidence`: `2.99–3.12 GB`) & Startup Waiting-Child Watermark (`insights_backfill.go:45-60`)
- **Seams:**
  - `agents-plugin-tool/internal/wsdashboard/insights_report_llm.go:96-166`
  - `agents-plugin-tool/internal/wsdashboard/insights_backfill.go:45-60`
- **Fixes:**
  - Cap input bytes safely BEFORE running 14-pass `wsredact.Secrets` + `[]rune` conversion (preserving credential-boundary redaction safety — never truncate mid-secret before redacting the retained prefix, e.g., redact a bounded prefix with margin before final excerpt truncation).
  - Replace the per-call full sort + un-sized map rebuild on >4,096 cache entries with a `container/heap` or hysteresis trim (e.g., trim when `len > 4096 + 512` down to `4096`, pre-sized).
  - In `insights_backfill.go:45-60`, allow watermark skipping for parked/idle waiting sessions whose `RingWatermarkFingerprint` has not changed (instead of forcing `isInsightsWatermarkEligible == false` whenever `EndedAt == ""`).

### 4. Alloc #1 Non-Board (`bufio.NewReaderSize`: `3.88 GB`)
- **Seams:**
  - `agents-plugin-tool/internal/mcp/server_fs.go:357,484,605,1179` (`fsGrep` `WalkDir` allocating 64 KiB per file!)
  - `agents-plugin-tool/internal/werk/responses.go:603`
- **Fix:** Pool 64 KiB `*bufio.Reader` instances with `sync.Pool` (`Reset(r)` on get, `Reset(nil)` before `Put`).

### 5. Steady-State File I/O #4 (`wsinbox/inbox_list.go:81:stat` `6.3/s` + `:31:read_dir` `2.5/s` = `8.8/s`)
- **Seams:**
  - `agents-plugin-tool/internal/wsinbox/inbox_list.go:31,81`
  - `agents-plugin-tool/internal/wsinbox/entry_files.go:63,112`
  - `agents-plugin-tool/internal/wsinbox/ack_check.go:275`
- **Fix:** Eliminate unnecessary `maxAge=0` forced uncached `os.Stat`/`ReadDir` calls on warm paths (use bounded short TTL + explicit cache invalidation on every in-process inbox write/ack/consume/delete, preserving exact external delivery freshness!).

## Acceptance & Commit
- Stage and commit ONLY your scoped changes on `impl/develop/perf-wave-a2-io-storm-audit-insights` with `## AI Context` and NO `Co-Authored-By`.
- Run targeted `go test -v` and `-race` on `w5090` for `internal/wsstate`, `internal/wsconfig`, `internal/wsauditstore`, `internal/wsinbox`, `internal/werk`, `internal/mcp` (server_fs / read_cache_io), and `internal/wsdashboard` (registry, endpoint, insights, access_secret_cache).
- Return commit SHA(s), changed files, exact `w5090` test results, and any caveats.

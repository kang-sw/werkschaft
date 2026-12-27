---
title: "Windows fs.* 호출당 고정 오버헤드 측정"
related:
  261225-feat-code-index-warm-refresh-and-win-v3-verify: origin; (8056) Office V3 CPU profile exposed a fixed non-index per-call cost
---

# Measure the fixed per-call overhead of fs.* tools on Windows

## Background

The (8056) no-code Office Windows V3 CPU profile of the warm `fs.grep` symbol benchmark (2026-12-25, `be478a193b`) showed a cost outside the index query on every warm call. It came to roughly 1.5-1.7 s of sampled CPU per 100 calls, and 13.7-25.7 ms per call outside `runQuery` depending on the run. It was dominated by syscalls (`GetFileAttributesEx`, SQLite open/close). The cost may also tax `fs.read`, raw grep and glob on Windows, but that is unproven: part of it comes from the benchmark fixture, not from the hosted daemon.

This research ticket measures before anything changes. Any fix becomes a separate actionable child ticket.

## Outcome Ledger

### Verified Findings

- Sampled stacks on the per-call floor (Office RTM 2026-12-25 15:36Z, section 7; paths under `agents-plugin-tool/internal/`):
  - `callFS -> newFSCacheGuard -> wsdashboard.Dir -> wsstate.CacheRoot -> canonicalCacheHome -> filepath.EvalSymlinks`
  - `callFS -> newFSCacheGuard -> fsGuardResolve -> filepath.EvalSymlinks`
  - `fsGrepSymbol -> fsProtection.CheckPath -> ProviderCredentialProtection.CheckPath -> denySet.identities -> os.Stat`
  - a per-call session SQLite open/close (`withSessionDB` / `loadRecordWithBoard`; `_winOpen`, `_winShmPurge`, `_winClose`)
  - the Windows symbol-only `WatchPrefetch` factory, which resolves lineage synchronously.
- The session DB open/close is a fixture artefact. The timing test provides no `SessionRecords`, so the unbound `sessions.db` is opened and closed per call. The hosted daemon binds a shared registry and reuses the DB (worker trace of `mcp/process_env.go`, `session_record_cache.go` and `cmd/ws-mcp/dashboard.go`, 2026-12-25).
- Guard creation is shared by `fs.read`, raw grep and glob dispatch before the symbol path (`mcp/server_fs.go`, `fs_cache_guard.go`). Resolution is memoised per cleaned path, but duplicate cache inputs can reach `wsdashboard.Dir` first.
- Whether a config home exists at start does not change warm latency or wrapper file_io (A/B/A: p95 75.31 / 76.09 / 73.40 ms; ~39 ops/call).

### Confirmed Decisions

(none yet)

### Proposals

- Measure bound vs unbound session DB fixtures on isolated Windows runs, separately for `fs.read`, raw grep, glob and symbol grep. Keep the current benchmark unchanged for gate continuity.
- If guard resolution is material, investigate de-duplicating path canonicalisation within a single request only. Keep credential identity, handle, alias and revalidation checks unchanged, and never cache authorisation outcomes across requests.

### Open Questions

- How much of the floor remains in the hosted daemon path once the session DB is bound?
- Is the cost Windows-specific (V3/DLP syscall interception) or also visible on macOS and Linux at a smaller scale?
- Does the synchronous `WatchPrefetch` lineage resolution belong on the foreground path?

### Rejected Alternatives

(none yet)

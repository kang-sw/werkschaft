---
title: "모델 파일 쓰기 보호(NewModelFileWriteProtection)와 캐시 읽기 가드 간 루트·서브트리 비대칭 수정"
---

# Close Root-Scope and Subtree Asymmetry Between Model File Write Protection and Cache Read Guard

## Background

Dogfood `#568` surfaced a structural asymmetry between the read-side cache guard (`fs.read` / `fs.grep` / `fs.list` / `fs.glob`) and the write-side model file write protection (`fs.write` / `fs.edit` and `agent.grant`):
- **Read guard (`agents-plugin-tool/internal/mcp/fs_cache_guard.go:98-172`):** `newFSCacheGuard` computes a per-call set of protected cache roots covering `wsstate.CacheRoot(s.stateOptions())` (`:116`, honoring per-connection `WS_CACHE_HOME` via `process_env.go:534-536`), the process-default cache root (`:119`), and `HOME/.cache/ws@kang-sw-devenv` from both `s.getenv("HOME")` and `os.UserHomeDir` (`:122-130`), plus `s.dashboard.stateDir` and `<cache>/dashboard` for every cache root (`:131-137`). It denies the ENTIRE cache root by default except an explicit read allowlist (`fsGuardClassifyCache` `:267-282`: `proj/<key>/{review,report,prompt}-paths`, `proj/<key>/shared/docs`, `scratch/<valid-segment>/**`) and exact state-dir exceptions (`:285+`), evaluating both literal and `EvalSymlinks` spellings (`:153,193`) with Darwin `/System/Volumes/Data` firmlink stripping and Windows drive normalization (`:177-186`).
- **Write protection (`agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go:21-37`):** `NewModelFileWriteProtection()` takes no arguments and calls `Dir("")` (`endpoint.go:69-75` -> `wsstate.CacheRoot(Options{CacheHome: ""})` at `wsstate/paths.go:104-116`), resolving ONLY `<process-default-cache>/dashboard` (plus provider credentials at `:32,53-60,75`). Both `internal/mcp/server_fs_write.go:93` and `:101` invoke it without passing `s.stateOptions()`.

Although live production `<process-default-cache>/dashboard` writes are blocked (characterization confirmed the original test observation came from `internal/mcp` `TestMain` overriding process-global `WS_CACHE_HOME` while `exec_gotmp_guard_wsdev_test.go:94,136` set per-connection `WS_CACHE_HOME`), two real latent write-protection gaps exist:
1. **Per-connection `WS_CACHE_HOME` gap:** Whenever a `Server` connection's `WS_CACHE_HOME` differs from the process environment, `<connection-cache>/dashboard/**` is writable via `fs.write` / `fs.edit`.
2. **Non-dashboard cache subtree gap:** Non-dashboard subtrees under the cache root (such as `<cache>/proj/**`, internal indexes, metadata, or caches) have zero write protection via `fs.write` / `fs.edit`, and `wsagent/owner_grant.go:99` (`ownerGrantDirCheck`) does not refuse owner write grants pointing into `<cache>/proj/**`.

Code grounding also established two critical invariants for closing the gap safely:
- **Scratch check ordering (`internal/wsfs/files.go:220-297`):** `Protection.CheckPath` runs at `:242-246` (lexical path) and `:254-258` (real path) **BEFORE** the scratch exemption at `:262` (`strictlyWithin(scratch, realTarget)` / `checkScratchBoundary`), and `AuthorityFull` / `ExtraWriteRoots` also run after `Protection`. Therefore, widening `Protection` to deny `<cache>/**` would break session/child scratchpad writes for both read-only and workdir agents unless the protection explicitly allows the caller's own scratch directory (`ScratchWriteRoot` / `wsstate.SessionScratchDir` / `ChildScratchDir`).
- **`path.write` isolation (`internal/mcp/generated_path_write.go:165-219`):** `handlePathWrite` (`server_dispatch_tickets_playbook.go:576`) writes directly via one-shot `wsmeta.ConsumeGeneratedPath` tokens and no-follow parent opens without going through `wsfs.Files` or `Protection`, so keeping `<cache>/proj/**` denied in `fs.write`/`fs.edit` does not break `path.write`.

## Open Decision Queue

Last ID: (8494)

- (8490) [open] [announced] Compatibility tier vs `v0.56.2`: T0 — tightens a model-facing write refusal before any write occurs, with unchanged MCP tool names, arguments, schema, and persistent store shapes (`ai-docs/manuals/release-compatibility.md:62,88`); residual risk of newly refusing unintended model writes into non-dashboard cache subtrees is explicitly disclosed.
- (8491) [open] [technical] Widen model file write protection to cover the full per-connection cache root set (mirroring `fs_cache_guard.go:116-137`: `wsstate.CacheRoot(s.stateOptions())`, process-default cache root, and `HOME`-derived cache roots, plus `<cache>/dashboard` and `s.dashboard.stateDir`) via a parameterized constructor while retaining a no-arg wrapper for daemon-side `wsdashboard/curl_files.go:33`, over only passing per-connection `dashboard/` — closes both the per-connection `WS_CACHE_HOME` gap and the unprotected non-dashboard cache subtrees (`proj/`, etc.) under one consistent model.
- (8492) [open] [technical] Explicitly exempt ONLY the caller's own session/child scratch directory (`ScratchWriteRoot` / `wsstate.SessionScratchDir` / `ChildScratchDir`, strictly narrower than read-side's `scratch/<any-valid-segment>`) from the widened cache-root write deny while keeping provider-credential and daemon-state protection unconditional, over allowing writes into arbitrary `<cache>/scratch/<id>` directories — keeps `wsfs/files.go:242-262` safe for read-only and workdir scratchpad writes without letting one session overwrite another session's scratchpad.
- (8493) [open] [technical] Keep `fs.write` / `fs.edit` denied on `<cache>/proj/**` (including `review-paths`/`report-paths`/`prompt-paths` because `path.write` is the sanctioned token-gated writer and bypasses `wsfs.Files`), keep `errModelDaemonState` (`"daemon state is read-only"`) error text compatibility for existing tests (`server_fs_write_test.go:261-300`), and update `wsagent/owner_grant.go:99` to reject grants targeting protected cache subtrees (while verifying `wsdashboard/curl_files.go:33` scratch-target writes if any stay intact), over exempting `proj/` artifact subtrees for `fs.write` — preserves the sanctioned `path.write` boundary and existing test contracts.
- (8494) [open] [announced] Ticket placement: draft as standalone single-phase actionable `bug` ticket `ai-docs/tickets/todo/261226-bug-model-write-protection-cache-root-asymmetry.md` (normal priority) and promote to `ready/` upon Owner approval.

## Constraints

- **Implementation Conventions manuals (read before editing matching paths):**
  - `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
- **All callers of `NewModelFileWriteProtection` must be accounted for:**
  1. `internal/mcp/server_fs_write.go:93` and `:101` (per-connection `Server` for `fs.write` / `fs.edit`)
  2. `internal/wsagent/owner_grant.go:99` (`ownerGrantDirCheck` for `agent.grant`)
  3. `internal/wsdashboard/curl_files.go:33` (`newCurlFileProtection(write=true)` daemon-side curl file writes)
- **Preserved invariants:**
  - Keep fail-closed behavior when the daemon state / cache directory cannot be resolved or is not a local absolute path (`TestModelFileToolsFailClosedWithoutDaemonStateDirectory`, `server_fs_write_test.go:383`).
  - Keep `errProviderCredentialPath` and hard-link / `os.Stat` identity checks (`fs_model_write_protection.go:53-108`) intact across all roots, including symlinked paths and Darwin `/System/Volumes/Data` firmlink / Windows drive-path handling.
  - Keep `errModelDaemonState` (`"daemon state is read-only"`) compatibility (`server_fs_write_test.go:261-300`).
  - Never break `path.write` (`generated_path_write.go:165-219`), daemon-internal writes, or legitimate session/child scratchpad writes (`wsfs/file_intent.go:106-130`, `server_fs_write.go:52-57`).
  - Note: Verify during implementation whether any legitimate workflow writes via `fs.write` into `proj/<key>/shared/docs` (distinct from `path.write` review/report/prompt paths); if a caller requires `shared/docs` via `fs.write`, preserve that exact documented contract and test it explicitly.
- **Test hygiene:** Follow `testing.md` and `policy.worker-race-test-scope` (targeted `go test -run '^...'` / targeted `-race` on touched tests; never unfiltered mega-package `-race` on `internal/mcp` or `internal/wsdashboard` without lead sign-off).

## Phases

### Phase 1: Unify Per-Connection Cache-Root Write Protection While Preserving Caller Scratchpad and path.write Contracts

Extend `ModelFileWriteProtection` so `fs.write`, `fs.edit`, and `agent.grant` protect the same per-connection and process cache roots as `fs_cache_guard.go`, while keeping caller-owned scratchpad writes and `path.write` unaffected.

**Scope:**
1. **Parameterized write protection (`internal/wsdashboard/fs_model_write_protection.go`):**
   - Add a parameterized constructor (e.g. accepting cache roots / `wsstate.Options` + optional explicit allowed scratch roots, keeping no-arg `NewModelFileWriteProtection()` as a wrapper for daemon-side `curl_files.go` and existing callers).
   - Protect both `<cache>/dashboard` (state dir) and the full cache root set (literal + canonical symlink spellings, OS path normalization / case-folding / hard-link checks), exempting ONLY explicitly configured caller-owned scratch directories (never exempting credential paths or daemon state dirs).
   - Preserve fail-closed behavior and `errModelDaemonState` (`"daemon state is read-only"`) error contract.
2. **Wire MCP and agent-grant callers (`internal/mcp/server_fs_write.go`, `internal/wsagent/owner_grant.go`, `internal/wsdashboard/curl_files.go`):**
   - Pass the server's cache roots (`s.stateOptions()`, process default, `HOME`-derived cache roots, `s.dashboard.stateDir`) and the caller's admitted scratch write root (`server_fs_write.go:52-57`) into write protection at both `server_fs_write.go:93` and `:101`.
   - Ensure `wsfs/files.go:220-297` (`classifyWrite`) and write protection cooperate cleanly so caller scratchpad writes succeed for both read-only and workdir sessions, while cross-session `<cache>/scratch/<other>` and `<cache>/proj/**` writes via `fs.write`/`fs.edit` are refused.
   - Update `wsagent/owner_grant.go:99` so `agent.grant` rejects directory grants targeting protected cache subtrees (e.g. `<cache>/proj/**`) in addition to `<cache>/dashboard`.
   - Verify `wsdashboard/curl_files.go:33` behavior (including curl writes targeting legitimate scratch if applicable) remains green.
3. **Tests (`internal/mcp/`, `internal/wsdashboard/`, `internal/wsagent/`):**
   - `internal/mcp/server_fs_write_test.go` / `server_fs_write_outside_test.go`:
     - With a connection `WS_CACHE_HOME=<tmp>` differing from process env: `fs.write` and `fs.edit` refuse `<tmp>/dashboard/**` (red test for the pre-fix gap), refuse `<tmp>/proj/<key>/...`, refuse cross-session `<tmp>/scratch/<other>`, refuse symlinks targeting `<tmp>/proj`, still refuse process-default cache, and still allow the caller's own session scratchpad and `path.write` generated paths (covering both `:93` and `:101` call paths).
   - `internal/wsdashboard/fs_model_write_protection_test.go`: unit tests for parameterized cache roots, non-dashboard cache subtrees, caller-scratch exemption vs other-scratch refusal, case-insensitive/symlinked/hard-linked paths, and fail-closed checks.
   - `internal/wsagent/owner_grant_test.go`: verify `ownerGrantDirCheck` refuses grants into `<cache>/proj` as well as `<cache>/dashboard`.
   - Keep `wsdashboard/credential_comparison_test.go`, `mcp/server_fs_native_credential_test.go`, and curl file write tests green.

**Verification:**
- `go test -run '^TestModelFile|^TestOutsideTools|^TestScopedFile|^TestServerFSNativeCredential' ./internal/mcp`
- `go test -run '^TestModelFileWriteProtection|^TestCredential|^TestCurl' ./internal/wsdashboard`
- `go test -run '^TestOwnerGrant' ./internal/wsagent`
- `go test ./internal/wsfs`
- `go test -tags wsdev -run '^TestExecGoTmpDir' ./internal/mcp` (if applicable)

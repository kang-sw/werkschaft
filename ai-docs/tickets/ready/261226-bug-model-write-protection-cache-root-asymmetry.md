---
title: "모델 파일 쓰기 보호(NewModelFileWriteProtection)와 캐시 읽기 가드 간 루트·서브트리 비대칭 수정"
related:
  261226-feat-code-index-scoped-staging-event-suppression: same-file overlap only (mcp/server_fs_write.go, wsfs/files.go); merge-order collision, no design dependency
  261224-feat-owner-approved-external-dir-write-grant: origin of ownerGrantDirCheck and the canonicalGrantPath cache-root denylist this ticket relies on
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 710da552e109f07d
sage-review-completeness-reviewed: 710da552e109f07d
promoted: 2026-12-26
---

# Close Root-Scope and Subtree Asymmetry Between Model File Write Protection and Cache Read Guard

## Background

Dogfood `#568` surfaced a structural asymmetry between the read-side cache guard (`fs.read` / `fs.grep` / `fs.list` / `fs.glob`) and the write-side model file write protection (`fs.write` / `fs.edit` and `agent.grant`):
- **Read guard (`agents-plugin-tool/internal/mcp/fs_cache_guard.go:98-172`):** `newFSCacheGuard` computes a per-call set of protected cache roots covering `wsstate.CacheRoot(s.stateOptions())` (`:116`, honoring per-connection `WS_CACHE_HOME` via `process_env.go:534-536`), the process-default cache root (`:119`), and `HOME/.cache/ws@kang-sw-devenv` from both `s.getenv("HOME")` and `os.UserHomeDir` (`:122-130`), plus `s.dashboard.stateDir` and `<cache>/dashboard` for every cache root (`:131-137`). It denies the ENTIRE cache root by default except an explicit read allowlist (`fsGuardClassifyCache` `:267-282`: `proj/<key>/{review,report,prompt}-paths`, `proj/<key>/shared/docs`, `scratch/<valid-segment>/**`) and exact state-dir exceptions (`:285+`), evaluating both literal and `EvalSymlinks` spellings (`:153,193`) with Darwin `/System/Volumes/Data` firmlink stripping and Windows drive normalization (`:177-186`).
- **Write protection (`agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go:21-37`):** `NewModelFileWriteProtection()` takes no arguments and calls `Dir("")` (`endpoint.go:69-75` -> `wsstate.CacheRoot(Options{CacheHome: ""})` at `wsstate/paths.go:104-116`), resolving ONLY `<process-default-cache>/dashboard` (plus provider credentials at `:32,53-60,75`). Both `internal/mcp/server_fs_write.go:93` and `:104` invoke it without passing `s.stateOptions()`.

Although live production `<process-default-cache>/dashboard` writes are blocked (characterization confirmed the original test observation came from `internal/mcp` `TestMain` overriding process-global `WS_CACHE_HOME` while `exec_gotmp_guard_wsdev_test.go:94,136` set per-connection `WS_CACHE_HOME`), two real latent write-protection gaps exist:
1. **Per-connection `WS_CACHE_HOME` gap:** Whenever a `Server` connection's `WS_CACHE_HOME` differs from the process environment, `<connection-cache>/dashboard/**` is writable via `fs.write` / `fs.edit`.
2. **Non-dashboard cache subtree gap:** Non-dashboard subtrees under the cache root (such as `<cache>/proj/**`, internal indexes, metadata, or caches) have zero write protection via `fs.write` / `fs.edit`. On the `agent.grant` side, `ownerGrantDirCheck` (`wsagent/owner_grant.go:87-110`) itself only checks the dashboard state dir, but `Runner.canonicalGrantPath` (`wsagent/capability_grant.go:222-261`) already runs first for every grant (`capability_grant_apply.go:70` before `ownerGrantDirCheck` at `:86`; recovery `owner_grant.go:118-119`) and refuses any path within or containing `wsstate.CacheRoot(Options{CacheHome: r.opts.Config.CacheHome})` or `r.opts.Dir` (`capability_grant.go:244-258`, locked by `TestOwnerGrantDirectoryGatesRefuseWithoutACard` `owner_grant_approval_test.go:315` "cache root"/"cache parent" cases). The residual `agent.grant` gap is limited to cache-root spellings outside that single resolution (process-default / `HOME`-derived roots when `CacheHome` differs), mirroring the read guard's root set.

Code grounding also established two critical invariants for closing the gap safely:
- **Scratch check ordering (`internal/wsfs/files.go:220-297`):** `Protection.CheckPath` runs at `:242-246` (lexical path) and `:254-258` (real path) **BEFORE** the scratch exemption at `:262` (`strictlyWithin(scratch, realTarget)` / `checkScratchBoundary`), and `AuthorityFull` / `ExtraWriteRoots` also run after `Protection`. Therefore, widening `Protection` to deny `<cache>/**` would break session/child scratchpad writes for both read-only and workdir agents unless the protection explicitly allows the caller's own scratch directory (`ScratchWriteRoot` / `wsstate.SessionScratchDir` / `ChildScratchDir`).
- **`shared/docs` writer contract (grounded):** `proj/<key>/shared/docs` is allocated only by `path.generate(kind: "clone")` (`wsstate/generated_paths.go:152-153`) and written by `path.write`; the shipped `path.generate` description states "Only the generating session can write cache artifacts using its path.write token. Never use fs.write for those artifacts." (`mcp/tools_generated.go:545`), and the `note.write` large-note hint routes clone docs through `path.generate(kind: "clone")` (`mcp/note_tools.go:364,373`). No Go caller or shipped playbook/skill writes `shared/docs` via `fs.write`/`fs.edit` (empty search for `fs.write`/`fs.edit` with `clone`/`shared`/`cache` in `agents-plugin-wsflow/**/*.md`); the read guard's `shared/docs` allowlist (`fs_cache_guard.go:272-274`) is read-only.
- **Other writers into the cache root (grounded):** per-job `GOTMPDIR` already lives outside the guarded cache root (`261226-bug-ws-exec-gotmpdir-inside-protected-cache`, `TestExecGoTmpDirGuardedFS` `mcp/exec_gotmp_guard_wsdev_test.go:40`); Rig Studio pack roots live under the config home (`wsdashboard/companion_pack_install.go:166-173`), not the cache root; daemon-side curl file writes compose their own `ScratchWriteRoot` (`wsdashboard/curl_files.go:126-138`) and keep the no-arg dashboard-only protection per (8491).
- **`path.write` isolation (`internal/mcp/generated_path_write.go:165-219`):** `handlePathWrite` (`server_dispatch_tickets_playbook.go:576`) writes directly via one-shot `wsmeta.ConsumeGeneratedPath` tokens and no-follow parent opens without going through `wsfs.Files` or `Protection`, so keeping `<cache>/proj/**` denied in `fs.write`/`fs.edit` does not break `path.write`.

## Decisions

- (8490) confirmed (announced, WB 7648=ok): Compatibility tier vs `v0.56.2`: T0 — tightens a model-facing write refusal before any write occurs, with unchanged MCP tool names, arguments, schema, and persistent store shapes (`ai-docs/manuals/release-compatibility.md:62,88`); residual risk of newly refusing unintended model writes into non-dashboard cache subtrees is explicitly disclosed.
- (8491) confirmed (technical, WB 7649=ok): Widen model file write protection to cover the full per-connection cache root set (mirroring `fs_cache_guard.go:116-137`: `wsstate.CacheRoot(s.stateOptions())`, process-default cache root, and `HOME`-derived cache roots, plus `<cache>/dashboard` and `s.dashboard.stateDir`) via a parameterized constructor while retaining a no-arg wrapper for daemon-side `wsdashboard/curl_files.go:33`. Rejected: only passing per-connection `dashboard/` (would leave non-dashboard cache subtrees such as `proj/` unprotected).
- (8492) confirmed (technical, WB 7650=ok): Explicitly exempt ONLY the caller's own session/child scratch directory (`ScratchWriteRoot` / `wsstate.SessionScratchDir` / `ChildScratchDir`, strictly narrower than read-side's `scratch/<any-valid-segment>`) from the widened cache-root write deny while keeping provider-credential and daemon-state protection unconditional. Rejected: allowing writes into arbitrary `<cache>/scratch/<id>` directories (would allow cross-session scratchpad overwrites).
- (8493) confirmed (technical, WB 7651=ok): Keep `fs.write` / `fs.edit` denied on `<cache>/proj/**` (including `review-paths`/`report-paths`/`prompt-paths` because `path.write` is the sanctioned token-gated writer and bypasses `wsfs.Files`), keep `errModelDaemonState` (`"daemon state is read-only"`) error text compatibility for existing tests (`server_fs_write_test.go:261-300`), and update `wsagent/owner_grant.go:99` to reject grants targeting protected cache subtrees (while verifying `wsdashboard/curl_files.go:33` scratch-target writes if any stay intact). Rejected: exempting `proj/` artifact subtrees for `fs.write` (preserves the sanctioned `path.write` boundary and existing test contracts).
- (8520) auto-confirmed (technical, grounding decision gap): Satisfy (8493)'s `agent.grant` clause by giving `ownerGrantDirCheck` the parameterized protection built from the Runner's cache configuration (`wsstate.CacheRoot(Options{CacheHome: r.opts.Config.CacheHome})`, process-default and `HOME`-derived cache roots, `r.opts.Dir`; no scratch exemption, since grants outlive the call and scratch writes are admitted via `ScratchWriteRoot`), threading the roots from its two `Runner` callers (`capability_grant_apply.go:86`, `owner_grant.go:119`), and keep `canonicalGrantPath` (`capability_grant.go:244-258`) as the existing first-line cache refusal. Rejected: a second, independently derived cache-subtree refusal only inside `ownerGrantDirCheck` (duplicates `canonicalGrantPath`, which already refuses `<cache>/proj/**` for the configured cache root).
- (8521) auto-confirmed (technical, design-review autonomous): New non-dashboard cache denials (`<cache>/proj/**`, other sessions' `<cache>/scratch/<id>`, other cache subtrees) return a precise message that wraps the `errModelDaemonState` sentinel (`errors.Is` holds and the `"daemon state is read-only"` substring stays) and names the protected cache area. Rejected: reusing the bare dashboard text for every cache denial (misleading for non-dashboard targets).
- (8522) auto-confirmed (technical, design-review autonomous): Root-resolution failure mirrors the read guard: if the primary per-connection root (`wsstate.CacheRoot(s.stateOptions())` / its `dashboard` state dir) cannot be resolved or is not a local absolute path, the protection fails closed (existing invariant). Secondary roots (process-default, `HOME`-derived) that fail to resolve are skipped, as `fs_cache_guard.go:116-130` skips them (`if ...; err == nil`). Rejected: failing the whole guard closed when only a secondary root is unresolvable (would refuse all writes on hosts without a resolvable `HOME`).
- (8494) confirmed (announced, WB 7652=ok; promotion approved WB 7653=a): Ticket placement as standalone single-phase actionable `bug` ticket `261226-bug-model-write-protection-cache-root-asymmetry` (normal priority), promoted to `ready/`.
- (8311) confirmed by Home Main during implementation. On the new write path, check multiply linked regular destinations against protected cache roots with a bounded lazy identity walk. Skip symlink children and avoid walking worktrees. If verification is incomplete, refuse with guidance to break the hard link or write an independent copy. Large caches can therefore block unrelated hard-linked files such as package-manager dependencies. Revisit the budget or use a platform-specific identity lookup if this affects normal use. Checking only named dashboard files would leave full-authority writes able to truncate other cache files via an alias.
- (8312) confirmed by Home Main. Only full-authority non-dashboard writes to multiply linked regular files require the general identity walk. The operation has a shared 65,536-entry limit and a separate depth limit of 32. Single-link files and scoped replacements skip the walk. Named state-file and credential checks still apply. The Home Mac cache measured about 1.1 million entries. In particular, on hosts whose protected cache roots exceed the walk budget, all multi-link full-authority non-dashboard writes are refused. Incomplete checks report why and advise copying the file to break the hard link before writing again.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **All callers of `NewModelFileWriteProtection` must be accounted for:**
  1. `internal/mcp/server_fs_write.go:93` (Rig Studio / default `files`) and `:104` (`boundary(level)` with `ScratchWriteRoot = binding.Scratch.WriteRoot(level)` at `:108`) (per-connection `Server` for `fs.write` / `fs.edit`)
  2. `internal/wsagent/owner_grant.go:99` (`ownerGrantDirCheck` for `agent.grant`; callers `capability_grant_apply.go:86` and recovery `owner_grant.go:119`, both `Runner` methods)
  3. `internal/wsdashboard/curl_files.go:33` (`newCurlFileProtection(write=true)` daemon-side curl file writes; stays on the no-arg wrapper per (8491))
  - Test-only callers: `mcp/server_fs_native_credential_test.go`, `wsdashboard/fs_model_write_protection_test.go`, `wsdashboard/credential_comparison_test.go`, `wsagent/owner_grant_test.go`.
- **Preserved invariants:**
  - Keep fail-closed behavior when the daemon state / cache directory cannot be resolved or is not a local absolute path (`TestModelFileToolsFailClosedWithoutDaemonStateDirectory`, `server_fs_write_test.go:383`).
  - Keep `errProviderCredentialPath` and hard-link / `os.Stat` identity checks (`fs_model_write_protection.go:53-108`) intact across all roots, including symlinked paths and Darwin `/System/Volumes/Data` firmlink / Windows drive-path handling.
  - Keep `errModelDaemonState` (`"daemon state is read-only"`) compatibility (`server_fs_write_test.go:261-300`).
  - Never break `path.write` (`generated_path_write.go:165-219`), daemon-internal writes, or legitimate session/child scratchpad writes (`wsfs/file_intent.go:97-142`, `server_fs_write.go:52-57`).
  - `proj/<key>/shared/docs` is `path.write`-only (grounded in `## Background`); `fs.write` / `fs.edit` into it is refused like the rest of `<cache>/proj/**`, matching the shipped `path.generate` contract (`mcp/tools_generated.go:545`).
- **Test hygiene:** Follow `testing.md` and `policy.worker-race-test-scope` (targeted `go test -run '^...'` / targeted `-race` on touched tests; never unfiltered mega-package `-race` on `internal/mcp` or `internal/wsdashboard` without lead sign-off).

## Prior Decisions

- 5ae071680b (2026-11-24, commit): "wsdashboard/fs_model_write_protection.go:9–35 and mcp/server_fs_write.go:55 add the sessions directory to write protection. mcp/server_fs.go:167,267,478 keeps the credential guard for reads." — bearing: supports
- cf3b6f5258 (2026-12-24, commit): "Build comparisons before use, including explicit Windows fixtures and the model stateRoot, rather than introducing mutable lazy hot-path initialization." — bearing: constrains
- d8a01037e3 (2026-12-10, commit): "Read-only admission requires the canonical target strictly inside the child scratch folder; preserve existing protection and Git metadata checks and full-authority behavior." — bearing: constrains
- d8a01037e3 (2026-12-10, commit): "Compare the scratch boundary as stored, never re-resolve it; Lstat every existing boundary component below the cache root to refuse links, irregular entries, and Windows reparse points." — bearing: constrains
- 8ec7c3f5e6 (2026-12-11, commit): "Files.ClassifyWrite returns WriteTargetDenied / InBoundary / Outside with writable's exact guard order (.git lexical -> Protection -> realPa" — bearing: constrains
- 261224-feat-owner-approved-external-dir-write-grant (2026-12-24, Decisions): "Preserve canonicalGrantPath hard denylist unchanged (non-absolute paths, ~, NUL, provider credentials, daemon state dir r.opts.Dir, wsstate.CacheRoot and any ancestor containing them)" — bearing: supports
- 261226-bug-ws-exec-gotmpdir-inside-protected-cache (2026-12-26, Decisions): "(8145) Relocate per-job GOTMPDIR outside the guarded daemon state directory" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdashboard/fs_model_write_protection.go, mcp/server_fs_write.go, wsagent/owner_grant.go, wsagent/capability_grant_apply.go plus tests in mcp, wsdashboard, wsagent |
| scope.surface | cross-module | wsdashboard protection constructor consumed by mcp and wsagent; no MCP schema change per (8490) |
| scope.new_public_symbol | yes | new exported parameterized constructor in wsdashboard beside NewModelFileWriteProtection per (8491); name not fixed |
| scope.new_type_contract | unknown | constructor may take wsstate.Options or an options struct of roots plus scratch roots; shape not fixed in phase scope |
| scope.test_surface | existing | server_fs_write_test.go, server_fs_write_outside_test.go, fs_model_write_protection_test.go, owner_grant_approval_test.go:315, owner_grant_test.go |
| complexity.reuse_points | confirmed | fs_cache_guard.go:116-137 root set; denySet in fs_model_write_protection.go:34-35; wsfs ScratchBinding.WriteRoot file_intent.go:130-142; canonicalGrantPath capability_grant.go:244-258 |
| complexity.side_effect_risk | high | widened deny runs before scratch exemption in every fs.write/fs.edit call (wsfs/files.go:242-262); a missed scratch exemption breaks all scratchpad writes |
| risk.correctness | high | symlink, firmlink, case-folding and hard-link identity must match across multiple roots; scratch exemption must not admit other sessions |
| risk.fit | moderate | mirrors existing read guard root set; wsagent side needs roots threaded into a free function |
| risk.test | moderate | Darwin firmlink and Windows path cases plus per-connection WS_CACHE_HOME fixtures; mega-package race limits apply |
| risk.security_or_contract | high | model write boundary and agent.grant refusal surface; errModelDaemonState text compatibility required |

## Phases

### Phase 1: Unify Per-Connection Cache-Root Write Protection While Preserving Caller Scratchpad and path.write Contracts

Extend `ModelFileWriteProtection` so `fs.write`, `fs.edit`, and `agent.grant` protect the same per-connection and process cache roots as `fs_cache_guard.go`, while keeping caller-owned scratchpad writes and `path.write` unaffected.

**Scope:**
1. **Parameterized write protection (`internal/wsdashboard/fs_model_write_protection.go`):**
   - Add a parameterized constructor (e.g. accepting cache roots / `wsstate.Options` + optional explicit allowed scratch roots, keeping no-arg `NewModelFileWriteProtection()` as a wrapper for daemon-side `curl_files.go` and existing callers).
   - Protect both `<cache>/dashboard` (state dir) and the full cache root set (literal + canonical symlink spellings, OS path normalization / case-folding / hard-link checks), exempting ONLY explicitly configured caller-owned scratch directories (never exempting credential paths or daemon state dirs).
   - Preserve fail-closed behavior and `errModelDaemonState` (`"daemon state is read-only"`) error contract; new cache-area denials wrap that sentinel with a precise message per (8521); secondary-root resolution failures are skipped per (8522).
   - The caller-scratch exemption matches `checkScratchBoundary` semantics (prior decision d8a01037e3): exempt a path only when it lies strictly within the scratch root compared as stored (never re-resolved) and `wsfs.CheckScratchBoundary(ScratchBase, scratch)` passes. Because `classifyWrite` checks the lexical path (`files.go:242-246`) and the real path (`:254-258`) separately, a symlink inside the caller's own scratch whose real target is `<cache>/proj/**` or another session's scratch is still refused on the real-path check.
2. **Wire MCP and agent-grant callers (`internal/mcp/server_fs_write.go`, `internal/wsagent/owner_grant.go`, `internal/wsdashboard/curl_files.go`):**
   - Pass the server's cache roots (`s.stateOptions()`, process default, `HOME`-derived cache roots, `s.dashboard.stateDir`) and the caller's admitted scratch write root (`binding.Scratch.WriteRoot(level)`: read-only -> `ChildDir`, workdir-write/full -> `SessionDir`, `wsfs/file_intent.go:126-142`) into write protection at both `server_fs_write.go:93` and `:104`.
   - Ensure `wsfs/files.go:220-297` (`classifyWrite`) and write protection cooperate cleanly so caller scratchpad writes succeed for both read-only and workdir sessions, while cross-session `<cache>/scratch/<other>` and `<cache>/proj/**` writes via `fs.write`/`fs.edit` are refused.
   - Update `wsagent/owner_grant.go:99` per (8520) so `ownerGrantDirCheck` uses the parameterized protection over the Runner's cache root set (threaded from `capability_grant_apply.go:86` and `owner_grant.go:119`); `canonicalGrantPath` (`capability_grant.go:244-258`) already refuses `<cache>/proj/**` for the configured cache root.
   - Verify `wsdashboard/curl_files.go:33` behavior remains green. Curl stays on the no-arg dashboard-only protection per (8491), and that residual is deliberate. Curl write targets are already limited to the worktree root, granted write roots, and the caller's scratch (`curl_files.go:126-138`). Granted roots never include the cache root, because `canonicalGrantPath` (`capability_grant.go:244-258`) refuses it. No change to `curl_files.go` is expected.
3. **Tests (`internal/mcp/`, `internal/wsdashboard/`, `internal/wsagent/`):**
   - `internal/mcp/server_fs_write_test.go` / `server_fs_write_outside_test.go`:
     - With a connection `WS_CACHE_HOME=<tmp>` differing from process env: `fs.write` and `fs.edit` refuse `<tmp>/dashboard/**` (red test for the pre-fix gap), refuse `<tmp>/proj/<key>/...`, refuse cross-session `<tmp>/scratch/<other>`, refuse symlinks targeting `<tmp>/proj`, still refuse process-default cache, and still allow the caller's own session scratchpad and `path.write` generated paths (covering both `:93` and `:104` call paths).
   - `internal/wsdashboard/fs_model_write_protection_test.go`: unit tests for parameterized cache roots, non-dashboard cache subtrees, caller-scratch exemption vs other-scratch refusal, case-insensitive/symlinked/hard-linked paths, and fail-closed checks.
   - `internal/wsagent/owner_grant_approval_test.go` (`TestOwnerGrantDirectoryGatesRefuseWithoutACard`, `:315`) / `owner_grant_test.go`: add `<cache>/proj` (and a `HOME`-derived alternate cache root) cases alongside the existing "cache root"/"cache parent" refusals, and a direct `ownerGrantDirCheck` case.
   - Keep `wsdashboard/credential_comparison_test.go`, `mcp/server_fs_native_credential_test.go`, and curl file write tests green.

**Verification:**
- `go test -run '^(TestModelFile|TestOutsideTools|TestScopedFile|TestFSNative|TestScratchFileWrite|TestScratchNoReadOnlyLeadWrites|TestFileWriteTools|TestBoundFileTools|TestGeneratedPath|TestPathGenerate)' ./internal/mcp`
- `go test -run '^(TestModelFileProtection|TestModelFileWriteProtection|TestModelWriteProtection|TestCredentialComparison|TestCurl)' ./internal/wsdashboard`
- `go test -run '^(TestOwnerGrant)' ./internal/wsagent`
- `go test ./internal/wsfs`
- `go test -tags wsdev -run '^TestExecGoTmpDirGuardedFS$' ./internal/mcp`
- Every `-run` prefix must match at least one test. Existing matches: `TestScopedFileToolsLeaveExternalHardLinkUnchanged`, `TestFileWriteToolsRequireTrustedWriteAuthority`, `TestBoundFileToolsObservePermissionChanges`. New wsdashboard unit tests use the `TestModelFileWriteProtection` prefix.

**Done when:** all Scope items land, every Verification command passes, and the new red test (per-connection `<tmp>/dashboard/**` writable before the fix) fails on the pre-fix tree and passes after it.

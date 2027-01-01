---
title: "MCP 서버별 매니페스트 정규식 검증기 중복 컴파일 공유 캐시화 및 Server.Close 해제"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 09b977d58da849ce
sage-review-completeness-reviewed: 09b977d58da849ce
promoted: 2027-01-01
completed: 2027-01-01
---

# Share Immutable Manifest Validator Regexps and Clear Declarations on Server.Close

## Background

Canary #144 memory profiling on Home Mac (`0.57.3-dev @ eabdff54c418`) showed `regexp` accounting for `35.26 MiB` absolute heap (`+17.98 MiB` flat / `+19.34 MiB`–`+20.94 MiB` cum diff). Source grounding on `develop` (`9f02b3093012`, config_manifest.go, process_env.go, proxy.go, regexcache/cache.go, and dashboard-config-manifest.json byte-identical to `v0.57.1` `60208b08d968`) proved two distinct causes:

1. Every hosted MCP connection accept constructs a fresh `Server` via `NewServerWithOptions` (`agents-plugin-tool/cmd/ws-mcp/proxy.go:258`, retained in `proxyMCPSession` at `:263`), which loads config manifests (`agents-plugin-tool/internal/mcp/process_env.go:404`) and calls `regexp.Compile("^(?:" + raw.Pattern + ")$")` for every manifest key (`agents-plugin-tool/internal/mcp/config_manifest.go:293-297`). The resulting `*regexp.Regexp` (`declaredConfigKey.patternRE` at `:90`) is immutable — runtime validation calls only `MatchString` (`:385`), with no `Longest()` or mutation sites — yet every live server holds its own duplicate compiled state.
2. Substituting the generic `internal/regexcache` directly does **not** fix this: `internal/regexcache/cache.go:34-40` caps pattern length and expanded repeat cost at `2048` (`:85-95`, `:148-204`), causing non-admission and fallback to uncached `regexp.Compile`. Shipped patterns in `agents-plugin-wsflow/dashboard-config-manifest.json:274` and `:282` exceed that `2048` expanded-cost cap and would stay duplicated per server.
3. `Server.Close` (`agents-plugin-tool/internal/mcp/process_env.go:854-890`) does not reset the value-typed `s.declared` (`server.go:136`), whose fields are `keys` and `rejected` (`config_manifest.go:103-106`), allowing a retained closed server wrapper to retain declarations. The documented caller invokes Close after ServeStdio returns (`cmd/ws-mcp/proxy.go:404-405`), but some ServeStdio write-error returns bypass its trailing handler wait (`server.go:459-460,470-471,476-477,492-493` versus `:538`); return alone does not prove handler quiescence.

## Decisions

- **Strict T0 compatibility against `v0.57.1`:** Preserve exact accepted pattern language, anchored `^(?:<pattern>)$` semantics, compile/validation error text and rejection ordering, config scopes/defaults, and all wire/on-disk shapes. No config schema, manifest format, or protocol change.
- **(10956) Confirmed manifest-only exception; supersedes 25d2e61a6e:** Its rejection of dedicated per-caller caches remains in force for existing generic search callers. Manifest validators alone may use a separate process-wide `internal/mcp` cache with `256` entries and a `4 MiB` estimated-byte budget because shipped validators exceed generic admission caps. Leave the generic `128 KiB` singleton and its `2048` limits unchanged.
  - **Rejected:** Retaining one cache for both domains would leave shipped validators uncached or require relaxing untrusted-search admission limits.
- **Dedicated process-wide bounded immutable validator cache (`internal/mcp`):** Add an internal bounded cache keyed by the exact final anchored pattern string `"^(?:" + raw.Pattern + ")$"`, returning a shared immutable `*regexp.Regexp`. Use per-key single-flight for admitted patterns, compiling outside the cache-wide LRU mutex; concurrent misses for a retained admitted pattern compile once and share the resulting pointer. Winner-only publication without compile deduplication does not satisfy this requirement. Evicted or non-admitted patterns may compile again.
  - **Rejected:** Replacing with `internal/regexcache` or raising `internal/regexcache` limits — weakening `regexcache`'s `2048` cap would relax defense-in-depth for untrusted user/agent search input (`regexcache/cache_test.go:171`).
- **Explicit dual bounds and non-rejecting fallback:** Bound the validator cache by both entry count and expanded cost / estimated memory allowance with O(1) tracked counters (no O(N) threshold sweeps per `performance.md`):
  - Max entries: `256` (LRU eviction on overflow).
  - Per-pattern admission cap: max anchored pattern length `16384` bytes (`16 KiB`) and max expanded cost `65536` (sized cleanly above all shipped manifest patterns including `dashboard-config-manifest.json:274,282`).
  - **(10957) Byte-valued accounting:** Aggregate cache budget is `4 MiB` (`4 * 1024 * 1024` estimated bytes), separate from the `65536` expanded-cost admission limit. Define and document a conservative per-entry byte-charge formula covering retained key bytes, estimated compiled instruction/rune storage, and entry overhead; raw expanded-cost units are not bytes. Track the sum incrementally and evict LRU entries until both entry and estimated-byte caps hold. The formula must allow all shipped manifest patterns to remain cached together; verify the combined charge rather than only individual admission.
  - **Never turn cache admission failure into manifest rejection:** valid patterns exceeding per-pattern or aggregate admission caps MUST fall back directly to uncached `regexp.Compile(anchored)` and behave identically to existing code. Invalid patterns are NOT cached and MUST return identical compile error wrapping/diagnostics.
  - **Ownership boundary:** the LRU caps cache-owned retention; evicted entries remain valid for live servers already holding pointers until those servers close, and future accepts recompile/re-admit cleanly.
  - **Rejected:** Unbounded global intern map (violates `performance.md` bounded RAM cache invariant) and refcounted active-set table (unnecessary complexity when realistic unique manifest pattern count is well below 256).
- **No whole-manifest caching:** Keep fresh disk read and full schema/default/enum/min/max/namespace/rejection validation per server load (`config_manifest.go:174`, `:112-130`, `:191-248`); cache only compiled regexps by exact anchored pattern string. Existing servers keep their startup snapshot (`:101`).
  - **Rejected:** Caching parsed manifests by path/mtime — risks stale defaults, descriptions, enums, or rejection diagnostics across reloads.
- **Quiesced `Server.Close` reference release:** Reset the value-typed `s.declared`, including `keys` and `rejected`, inside `Server.Close` (`process_env.go:860-890`) only after in-flight readers have quiesced, without racing handlers or changing active-request config behavior. The call after ServeStdio (`cmd/ws-mcp/proxy.go:404-405`) is the entry point, not an unconditional quiescence guarantee; preserve the existing no-race requirement on early error paths too (`server.go:459-493,538`; existing request accounting at `process_env.go:793-851`).
  - **(10958) Close lifecycle:** Close admission through existing `draining` / `inflightMu` accounting, complete the other resource cleanup, then wait for `inflightDone` and reset `s.declared` under synchronized ownership. Do not invoke `drainCancel` merely to release declarations: active requests retain their existing semantics. Close may wait as long as the slowest handler, matching the normal EOF `wg.Wait` contract; repeated Close and Close after Drain must safely handle an already closed `inflightDone`.
- **(10959) Single-flight acceptance:** Test actual compile invocation counts as well as pointer identity. At-most-once compilation applies to concurrent misses for an admitted pattern while its entry is retained; invalid, bypassed, and later evicted patterns retain the stated uncached/recompile behavior.
- **(10960) Shipped working-set acceptance:** Load all shipped manifests twice through the shared cache; all shipped patterns must fit together, the second load must cause zero additional compiles and zero evictions, and total byte charge must stay within `4 MiB`. Include `dashboard.voice_model` and `dashboard.voice_openrouter_model` (`dashboard-config-manifest.json:383,391`) as well as the patterns at `:274,282`.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep incident/canary IDs and repo ticket refs out of emitted diagnostics/shipped text.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`); no breaking wire/store/manifest changes.
  - `ai-docs/manuals/performance.md` — dual byte+entry bounded RAM cache, O(1) tracked accounting (no O(N) threshold sweeps), no unbounded caches.
  - `ai-docs/manuals/testing.md` — `wstestutil.Wait*` / causal sync only, no raw sleeps, targeted `-race` on concurrent shared cache.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **File-disjointness with parallel Track C tickets:** Confine edits to `agents-plugin-tool/internal/mcp/config_manifest.go`, `agents-plugin-tool/internal/mcp/process_env.go`, a new internal cache helper file (e.g., `config_manifest_pattern_cache.go`), and new/updated tests under `agents-plugin-tool/internal/mcp/`. Do **not** touch `dashboard_topic_history.go`, `internal/regexcache/`, `internal/wsmailbox/`, `internal/wslive/`, `internal/wsagent/`, `internal/wslock/`, `internal/wslockview/`, `internal/wsostelemetry/`, `internal/wsdashboard/`, or any manifest JSON files.
- **Immutability invariant:** Never call `(*regexp.Regexp).Longest()` or mutate any `*regexp.Regexp` returned by the shared cache.

## Prior Decisions

- 89fb2a4f24 (2026-12-25, commit): "declaredConfigKey.entry() now sets RequiresLeadAuthority = wsconfig.GlobalOnly(k.Key), matching every hand-written GlobalOnly configRegistry row" — bearing: constrains
- 25d2e61a6e (2026-12-23, commit): "Rejected a dedicated per-caller caches: one process singleton bounds total residency across mcp/textreader/execjob." — bearing: constrains; manifest-only exception confirmed in (10956), supersedes 25d2e61a6e for that domain only
- b4ed8bca75 (2026-12-21, commit): "validateManifestKey now runs before isRetiredConfigKey skip so foreign-namespace retired-looking keys still fail validation instead of being silently discarded" — bearing: constrains
- 1e4a693425 (2026-12-25, commit): "one daemon-owned manager injected via ServerOptions, standalone lazy ownership, owner-only close in (*Server).Close" — bearing: constrains
- 1ff2e25ad4 (2026-10-02, commit): "A rejected manifest is rejected whole, logged to stderr, and listed by config.list (text trailer + JSON manifest_errors)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names config_manifest.go, process_env.go, a new internal cache helper, and cache tests under agents-plugin-tool/internal/mcp/. |
| scope.surface | internal | config_manifest.go#L83-L106 and process_env.go#L860-L890; Decisions preserve all wire, on-disk, and manifest shapes. |
| scope.new_public_symbol | no | Decisions constrain the helper to internal/mcp; no new public API is named. |
| scope.new_type_contract | yes | Phase 1 introduces shared immutable regexp cache state with entry, cost, eviction, and concurrent-publication invariants. |
| scope.test_surface | new-files | Phase 1 names config_manifest_pattern_cache_test.go; config_manifest_test.go#L38-L65 and #L561-L600 provide existing manifest coverage. |
| complexity.reuse_points | confirmed | regexcache/cache.go#L43-L75 and #L128-L157 expose an existing bounded LRU/accounting reference; process_env.go#L793-L851 exposes request accounting. Decisions exclude changes to regexcache. |
| complexity.side_effect_risk | moderate | Shared regexp ownership and Close reference release affect concurrent requests; config_manifest.go#L385-L386, server_dispatch_config.go#L40-L68, process_env.go#L793-L851. |
| risk.correctness | moderate | Anchored matching, exact compile diagnostics, LRU fallback, and error-path quiescence must preserve behavior; config_manifest.go#L292-L297, server.go#L459-L493 and #L538. |
| risk.fit | moderate | Existing regexcache admission caps are 2048; this ticket prescribes a distinct validator cache with larger admission bounds and unchanged generic-search limits; regexcache/cache.go#L34-L40. |
| risk.test | moderate | Phase 1 requires concurrent miss, eviction, reload, and Close tests; current server_close_test.go#L15-L51 checks sequential repeated Close only. |
| risk.security_or_contract | moderate | Declared config validates executable-path and other settings; entry authority at config_manifest.go#L444-L470 must remain intact, and cache non-admission must not reject valid manifests. |

## Phases

### Phase 1: Add bounded manifest validator regexp cache and release declarations in Server.Close

- **Goals:**
  1. Introduce an internal bounded LRU + single-flight immutable `*regexp.Regexp` cache in `agents-plugin-tool/internal/mcp/` keyed by the exact anchored expression `"^(?:" + raw.Pattern + ")$"`, with explicit limits (`256` entries, `16 KiB` anchored length, `65536` per-pattern expanded cost, `4 MiB` aggregate estimated-byte budget), O(1) tracked byte accounting using the documented charge formula, per-key compile deduplication outside the LRU mutex, non-rejecting fallback to `regexp.Compile` for valid over-budget patterns, and uncached error pass-through for invalid patterns.
  2. Wire `config_manifest.go:293-297` to obtain compiled `patternRE` through the new cache while keeping all manifest reading, schema/namespace/default/enum/min/max validation, and rejection reporting completely fresh per server load.
  3. Reset `s.declared` to its zero value, releasing its `keys` and `rejected` fields in `Server.Close` (`process_env.go:860-890`), by closing request admission without drain cancellation, completing other cleanup, waiting for in-flight readers, and resetting under synchronized ownership. Cover early ServeStdio write-error returns as well as normal EOF; those returns can precede `wg.Wait` (`server.go:459-493,538`).
- **Verification:**
  1. New tests in `agents-plugin-tool/internal/mcp/config_manifest_pattern_cache_test.go` covering:
     - Pointer identity and admission for every shipped pattern across multiple servers loading all three shipped manifests, including `agents-plugin-wsflow/dashboard-config-manifest.json:274,282,383,391`. After loading the full set twice, assert zero additional compiles and zero evictions on the second load, with the full set retained within the estimated-byte budget. Existing `TestShippedAdapterManifestsLoad` covers Claude and Agy only (`config_manifest_test.go:561-600`); include dashboard explicitly.
     - Concurrent admitted misses compile exactly once per retained pattern and converge on one pointer under `-race`; count compile invocations, and verify unrelated cache hits are not blocked by a compile holding the LRU mutex.
     - Dual entry (`256`) and estimated-byte budget (`4 MiB`) LRU eviction with O(1) accounting accuracy, documented per-entry byte charges, separate expanded-cost admission accounting, and retained-pointer validity after eviction.
     - Valid over-budget pattern bypasses cache and validates identically without rejecting the manifest; invalid pattern preserves exact compile error/rejection diagnostics and ordering.
     - Fresh reload invariance: modifying defaults/enums/min/max/description/pattern in a temp manifest file takes effect on the next server load while an earlier server keeps its startup snapshot.
     - `Server.Close` clears `declared.keys` and `declared.rejected` after readers quiesce, including an early ServeStdio write-error path with an in-flight config reader; verify admission closes without cancelling active requests, other cleanup precedes the final wait, and repeated Close / Close after Drain remain safe (`server_close_test.go:15-51`).
  2. Existing `agents-plugin-tool/internal/mcp/config_manifest_test.go` passes unchanged (and `internal/regexcache` tests remain untouched/passing).
  3. Run targeted `-race` tests on `./internal/mcp` and full package suite via `exec.locked` (remote `wsl-build` with `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow", "ai-docs/manuals"]` or local `exec.locked`).

### Result (74bfd3f4521a) - 2027-01-01

The manifest loader shares immutable validators by exact anchored expression. The LRU retains up to 256 entries and 4 MiB of estimated storage. The cache separately limits pending entries and bytes, coalesces admitted misses per key and compiles outside its mutex. Invalid or over-budget expressions take the original compiler path. Each server still reads and validates the manifests afresh. This preserves T0 compatibility with `v0.57.1` and leaves the generic search cache unchanged.

`Server.Close` stops request admission without cancelling active work, finishes resource cleanup, then waits for admitted readers before clearing both declaration fields. Tests cover normal EOF, early write failure, concurrent and repeated close, and close after drain.

The capacity test now holds the first two compilers together to verify the peak and reserved bytes, then releases later compilers individually. Waiters can all choose the same replacement flight, so waiting for another pair could stall the test. The injected failure still has to release its reservation and allow a retry.

#### Verification

- Across three shipped manifests, the first load retained 10 distinct validators charged at 1,778,778 of 4,194,304 estimated bytes. A second server reused every pointer with zero additional compilations or evictions.
- The capacity test passed 50 race repetitions. With `GOMAXPROCS=2`, five targeted race repetitions passed 120 top-level cases and 265 subtests with no skips or races.
- All 12 generic cache tests passed. The initial MCP run hit the 20-minute package deadline, which clamped the last router waits to 100 ms or less. The three router cases passed separately and the full package passed unchanged with `-timeout 60m` in 1,188.746 s. MCP passed 4,163 tests and 6,668 subtests. The 16 test and two subtest skips covered platform requirements, optional fixtures and unavailable TypeScript tooling.
- `go vet ./...` passed on Linux/amd64, Darwin/arm64 and Windows/amd64 targets. `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` and `TestConvRecStaticGuard` passed. Go emitted no warnings. Three remote runs each reported one SSH transport warning. Formatting, whitespace and added-line PII checks passed.
- Full independent correctness, fit, test and performance review covered `55930e1f48f2da70d57e5f5b8e3a8e74d9603046..74bfd3f4521ac337abbb4ca62c36e8ae4d38e70b`. All four reviewers recorded clean receipts. Fit noted four optional improvements to test overlap, helper reuse and code comments. No Critical or Important findings remained.

---
title: "대시보드 토픽 히스토리 메모 캐시 실보유 바이트 산정 및 초대형 항목 우회 적용"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f7eeeb86f7627ec4
sage-review-completeness-reviewed: f7eeeb86f7627ec4
promoted: 2027-01-01
---

# Enforce Conservative Retained-Byte Cap and Oversized-Entry Bypass in Dashboard Topic History Memo Cache

## Background

Lead-supplied Canary #144 memory profiling on Home Mac (`0.57.3-dev @ eabdff54c418`) flagged retained heap across dashboard whiteboard topic-history memoization (original measurement artifact not independently re-run during ticket authoring). Source grounding at worktree HEAD `7058f239d9f7` (based on `develop` `c76c29309745`; comparison baseline `v0.57.1` `60208b08d968`) confirmed two bounding gaps in `agents-plugin-tool/internal/mcp/dashboard_topic_history.go`:

1. **HTML-only byte measurement:** `measure` (`dashboard_topic_history.go:265`) accounts only for `len(e.html)` while ignoring the remaining retained payload on `topicHistoryView` and its nested `topicHistoryEntry` records (memo key, board key, agent IDs/stamp, ticket keys/statuses, known/topic map keys, fragment revisions/HTML, image dependency path/src strings, and Go slice/map/struct container overhead; `dashboard_topic_history.go#L132-L171`). As a result, real retained Go heap per cached entry can substantially exceed the recorded budget.
2. **O(N) bound sweep and pinned oversized current-generation entry:** `bound` (`dashboard_topic_history.go:275-304`) recomputes/scans cache residency linearly instead of maintaining O(1) incremental byte tracking under lock, and unconditionally retains an oversized current-generation entry (`dashboard_topic_history.go:297`) even when that single entry exceeds the aggregate cache byte cap. Meanwhile, `agents-plugin-tool/internal/mcp/dashboard_topic_scoped.go:352-356` already consumes the rendered result directly via `f.view` / `out`, allowing oversized renders to bypass cache admission cleanly without failing the request.

Current source facts: the cache owns at most 64 views and a nominal 48 MiB HTML budget (`dashboard_topic_history.go#L51-L56`). The whole file is **not** byte-identical to the release: `git diff 60208b08d968 HEAD -- agents-plugin-tool/internal/mcp/dashboard_topic_history.go` shows the already-landed rubber-stamp board-key changes (`#L67-L114`), while the memo/accounting body is unchanged. `dashboard_topic_scoped.go` also has pre-existing stamped/fold/stub changes; this ticket preserves those current behaviors while adding no compatibility surface. `measure` traverses `topicHistoryView.topics`; there is no `topicHistoryMemoEntry` type. `store` copies the previous topics and publishes a new view; `bound` sums all view charges, scans for LRU victims, then trims only old-generation fragments of an oversized current view (`#L239-L304`). `current()` is a locked map lookup (`dashboard_topic_scoped.go#L221-L224`). The separate `f.view` and `out` already serve flight waiters and the rendering caller (`#L139-L163`, `#L352-L356`). Range/entry requests store marshaled JSON in the same `html` field (`dashboard_topic_scoped.go#L308-L324`). In-flight view snapshots (`topicFlightSet`), `ticketDirCache`, and `imageStatCache` have separate lifetimes and are outside the retained `views` budget (`dashboard_topic_scoped.go#L24-L31`, `dashboard_topic_history.go#L346-L356`, `#L431-L440`). No production reset/clear method exists on this memo in the two source files; reset/clear verification applies to any reset introduced by implementation, without expanding the file scope.

## Decisions

- **Strict T0 compatibility against `v0.57.1` (`60208b08d968`):** Pure internal memory-bounding refactor within `agents-plugin-tool/internal/mcp/dashboard_topic_history.go`. Preserve all HTTP/SSE/HTML/JSON wire responses, immutable snapshot guarantees, language/mode cache key isolation, `current()` cache-only lookup semantics, and `forget()` invalidation semantics. Zero config, protocol, or on-disk schema changes.
- **Explicit conservative retained-byte estimator:** Replace `len(e.html)`-only accounting in `measure` (`dashboard_topic_history.go:265`) with a documented, deterministic conservative byte-charge formula covering the memo key and all retained fields on `topicHistoryView` and nested `topicHistoryEntry` records (HTML, revisions, keys, board/topic metadata, stamps, agents, tickets, image path/src dependencies and rendered attachment markup, plus explicit per-slice/map/struct container allowances).
  - **Rejected:** Retaining `len(e.html)`-only sizing (under-accounts real retained heap) or using runtime reflection / GC stats on the hot path (slow and non-deterministic).
- **O(1) incrementally tracked aggregate byte counter under `mu`:** Maintain an aggregate retained-byte counter on the cache struct under `mu`, updated incrementally in O(1) on every insert, same-key replace, LRU eviction, cap trim, oversized bypass, `forget`, and reset/clear, removing O(N) total-size sweeps per `ai-docs/manuals/performance.md`. Evict LRU entries until both entry-count and aggregate retained-byte caps hold.
  - **Rejected:** Linear O(N) scanning over cached entries to recompute aggregate residency on mutations.
- **Oversized current-generation admission bypass:** When a newly rendered entry's conservative byte charge alone exceeds the aggregate cache byte cap, bypass cache insertion instead of pinning it in the cache (`dashboard_topic_history.go:297`). Evict/remove any prior cached entry for that same cache key (updating the O(1) byte counter accordingly) so `current()` never serves stale content after an oversized render, and return the newly rendered snapshot unchanged to the caller (preserving `dashboard_topic_scoped.go:352-356` delivery).
  - **Rejected:** Keeping an oversized current-generation entry pinned indefinitely above cap (allows one large topic to defeat the cache ceiling) or rejecting/truncating the caller's rendered view (breaks T0 functional equivalence).
- **Invariant preservation:** Keep returned snapshots immutable, preserve language/mode key isolation, keep `current()` strictly cache-only (no side-effect rendering), and ensure `forget()` removes matching entries and decrements tracked bytes accurately to zero when empty.

- **(10988) Whole-view charge, trim, then admission (auto-confirmed technical design review clarification):** "Entry" for admission means the keyed `topicHistoryView`, including all carried topics and metadata. Charge the assembled view; if it exceeds the byte cap, trim old-generation fragments and re-charge it. If the current-generation view still exceeds the cap, remove the same-key resident view and bypass admission before considering unrelated LRU victims. Otherwise admit the trimmed or complete view and enforce both aggregate caps. This makes the existing cap-trim and oversized-bypass decisions explicit. **Rejected:** Evicting unrelated views before learning that the candidate will be trimmed or bypassed; interpreting the cap as applying only to one `topicHistoryEntry`.
- **(10989) Isolated small-cap test seam (auto-confirmed technical design review clarification):** Add an unexported byte-limit field on `topicHistoryMemo`, with zero selecting the unchanged production `topicHistoryMaxBytes` default. Use instance-local small limits in budget tests, including the real request/flight path, without changing package constants or global mutable state. **Rejected:** Allocating a render above 48 MiB for each oversized-path test or mutating shared package limits under `-race`.
- **(10990) Incremental LRU ordering (auto-confirmed technical design review clarification):** Maintain cache-owned linked LRU metadata under `mu` so recency updates and victim selection are O(1); remove the per-victim `m.views` scan in `bound` as well as the aggregate-size sweep (`performance.md` Rule 9). Keep published response/dependency payloads immutable. **Rejected:** Keeping the victim scan merely because the view count is currently capped at 64.
- **(10991) Capacity-aware conservative formula (auto-confirmed technical design review clarification):** Charge retained `agents` and image-dependency backing arrays by capacity, including unused slots; charge live nested strings and document explicit per-map-entry/container allowances in the estimator comment. Count cache-owned LRU metadata in the conservative container allowance. **Rejected:** Using slice length for backing-array storage, which can undercount append capacity.
- **(10992) Bypass cost stays internal (auto-confirmed technical design review clarification):** Document that a persistently oversized key rebuilds and re-renders on later requests because no memo view is admitted; existing flight coalescing remains intact. This ticket adds no new diagnostic wire/log surface. **Rejected:** Expanding scope to new externally visible diagnostics; the advisory memo-local counter is not required for the byte-cap contract.

- **(10993) LRU ownership and fitting trim fixture (auto-confirmed technical design re-review clarification):** Preserve `views` as `map[string]*topicHistoryView` for read-only `current()` and `built()` callers. Keep linked LRU nodes in a memo-owned side structure, release their key/view references on every removal, and avoid copying LRU links when trimming a view. Returned or flight-held snapshots must not retain former resident neighbours through cache links. In the trim-and-admit survival fixture, choose charges such that the trimmed candidate plus unrelated resident views fit both caps; if they do not fit, ordinary LRU eviction remains required. **Rejected:** Changing the map value contract, retaining removed-node neighbour chains, or asserting unrelated survival when the accepted aggregate still exceeds the cap.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep canary/incident IDs and repo ticket refs out of emitted diagnostics/shipped strings.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — bounded RAM cache with O(1) tracked byte accounting (no O(N) threshold sweeps) and oversized-entry admission guard.
  - `ai-docs/manuals/testing.md` — deterministic tests, `wstestutil.Wait*` / causal sync only, zero raw sleeps, `-race` coverage.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **File-disjointness with parallel Track C tickets:** Confine edits to `agents-plugin-tool/internal/mcp/dashboard_topic_history.go` and new/focused tests in `agents-plugin-tool/internal/mcp/dashboard_topic_history_budget_test.go` (`dashboard_topic_scoped.go` is strictly read-only context, per lead correction on 2027-01-01). Do **not** touch `config_manifest.go`, `process_env.go`, `internal/wslive/`, `internal/wsmailbox/`, `internal/wsagent/`, `internal/wslock/`, `internal/wslockview/`, `internal/wsostelemetry/`, or `internal/wsdashboard/`.

- **Parallel Track C manifest (lead-confirmed 2027-01-01 20:35 KST):** #1 `270101-bug-mcp-shared-manifest-validator-regexp-cache` owns MCP `config_manifest.go`, `process_env.go`, new pattern-cache helper/tests; #2 `270101-bug-wslive-resident-idle-append-fd-expiry` owns `internal/wslive/` and specified `internal/wsagent/` writer/throttle/parking files; #3 `270101-bug-wslockview-projector-removed-lane-observer-cleanup` owns `internal/wslockview/projector.go` and tests; #4 `270101-feat-self-metrics-runtime-footprint-and-inventory-gauges` owns `internal/wsostelemetry/`, `internal/wsdashboard/`, `cmd/ws-mcp/dashboard.go`, and minimal counters in `internal/wsauditstore/` / `internal/execjob/`; #6 `270101-refactor-wsmailbox-ring-encode-buffer-release` owns `internal/wsmailbox/ring.go` and tests; #7 `270101-refactor-wsagent-spawn-events-prealloc-scratch` owns spawn scratch files in `internal/wsagent/`; #8 `270101-refactor-wslock-darwin-sysctl-kinfo-buffer-reuse` owns Darwin files in `internal/wslock/`. All paths are under `agents-plugin-tool/`. This ticket's two writable paths are disjoint from every listed sibling surface. Siblings are parallel context, not hard prerequisites. Point-resolution at HEAD `7058f239d9f7` found no sibling ticket files because this checkout predates their branches/landings; lead reports #1-#3 ready, #4/#6/#7 todo, #8 queued without a ticket branch.

## Prior Decisions

- 8bc95ccd8e58 (2026-12-28, commit): "Stamp writes move no board revision." — bearing: constrains
- 261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp (2026-12-15, commit d651e6597360): "Keep src.keysFor calls unchanged here because DashboardSessionSource.keysFor cutover belongs to dashboard_sessions.go." — bearing: constrains
- 261206-feat-whiteboard-units-first-tail-projection-and-range-history (2026-12-07, commit 72338d96c462): "Keep immutable flight dependencies separate from the replaceable memo so waiters validate the answer they actually joined; release every flight with recover/rethrow on panic." — bearing: constrains
- d697d2929323 (2026-12-01, commit): "Capture only rendered badge fields for cache validation, and advance the generation on badge changes so unrequested fragments cannot become valid with stale status." — bearing: constrains
- 261126-feat-ws-board-topic-header-hold-counts-and-rail-dot (2026-11-26, commit 0d89ef5d87f3): "Fold sorted boardHeld into boardMemoBase (not boardMemoSharedBase) and topicHistoryBoard" — bearing: constrains
- e0a2d8976f25 (2026-11-26, commit): "Records are immutable once published (readers use them outside the lock); the memo is bounded to 64 records / 48 MB, LRU by session, and ForgetSession drops a session's records." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Implementation whitelist: agents-plugin-tool/internal/mcp/dashboard_topic_history.go and new dashboard_topic_history_budget_test.go; dashboard_topic_scoped.go is read-only. |
| scope.surface | internal | topicHistoryMemo and topicHistoryView are package-private; callers in dashboard_topic_scoped.go#L193-L224 and #L350-L356 retain existing responses. |
| scope.new_public_symbol | no | Decisions restrict work to internal byte accounting and admission; no exported symbol or wire addition. |
| scope.new_type_contract | no | Existing internal topicHistoryMemo/topicHistoryView accounting fields change; no new shared type, protocol, config or durable schema. |
| scope.test_surface | new-files | New dashboard_topic_history_budget_test.go is absent at HEAD 7058f239d9; existing dashboard_topic_history_cache_test.go and dashboard_topic_scoped_test.go provide fixture/caller coverage. |
| complexity.reuse_points | confirmed | dashboard_topic_history.go#L239-L315 store/measure/bound/forget; dashboard_topic_scoped.go#L139-L163 flightAnswer and #L352-L356 independent rendered output. |
| complexity.side_effect_risk | moderate | Cache admission, same-key replacement, eviction and forget share mu; readers retain immutable snapshots outside the lock, dashboard_topic_history.go#L143-L155 and #L176-L216. |
| risk.correctness | moderate | Counter conservation and oversized same-key removal must hold across all mutations without stale current() or changed caller bytes, dashboard_topic_history.go#L239-L315; dashboard_topic_scoped.go#L221-L224 and #L352-L356. |
| risk.fit | moderate | Strict T0 and a two-file implementation whitelist constrain a conservative estimator across nested strings/maps/slices; dashboard_topic_history.go#L132-L171. |
| risk.test | moderate | New budget tests must cover non-HTML residency, replacement, eviction, bypass and concurrency; existing TestDashboardTopicHistoryMemoConcurrent covers concurrent board mutations, dashboard_topic_history_cache_test.go#L246-L295. |
| risk.security_or_contract | moderate | Package-internal cache changes serve existing HTTP consumers; dependency freshness, language/mode isolation and immutable flight answers are preserved, dashboard_topic_scoped.go#L139-L163 and #L193-L218. |

## Phases

### Phase 1: Enforce O(1) conservative retained-byte accounting and oversized bypass in topicHistoryMemo

- **Goals:**
  1. Replace `len(e.html)`-only sizing in `dashboard_topic_history.go` with a documented conservative retained-byte estimator covering all retained fields and container overhead on `topicHistoryView` and its nested `topicHistoryEntry` records.
  2. Maintain an O(1) aggregate tracked byte counter under `mu` across insert, same-key replace, LRU eviction, cap trim, oversized bypass, `forget`, and clear/reset, removing O(N) residency sweeps.
  3. Implement oversized current-generation admission bypass: do not admit entries exceeding the aggregate cache byte cap, remove any existing cached entry for that key so `current()` never returns stale data, and return the rendered snapshot unchanged to callers (`dashboard_topic_scoped.go:352-356`).
  4. Preserve immutable snapshots, language/mode key isolation, `current()` cache-only lookup semantics, and `forget()` invalidation accuracy.
- **Verification:**
  1. New unit and `-race` tests in `agents-plugin-tool/internal/mcp/dashboard_topic_history_budget_test.go` covering:
     - Non-HTML retained structures (revisions, keys, board/stamps/agents/tickets/images, containers) contribute to byte charge and drive LRU eviction even when `html` is tiny.
     - O(1) tracked aggregate byte counter matches exact sum of retained entries across insert, same-key replace (grow and shrink), LRU eviction, `forget`, and oversized bypass, returning to `0` when emptied.
     - Oversized current-generation render returns exact rendered view to the caller, is NOT retained in the cache, deletes any previous stale cached entry for the same key so `current()` misses instead of serving stale data, and keeps unrelated entries within cap.
     - Old-generation carry-over alone exceeding the small cap is trimmed and the current-generation view admitted; a still-oversized current generation is bypassed. For trim-and-admit, size the small-cap fixture so the trimmed view and unrelated residents fit both caps; assert those residents survive. For still-oversized bypass, assert unrelated residents survive without eviction for the rejected candidate. Verify exact aggregate counters in each case.
     - Instance-local small byte limits exercise `ReadTopicHistory` and flight waiter output without allocating a 48 MiB render or changing global state.
     - Slice capacity above length increases charge; test explicit map/container allowances and exact charge conservation across LRU-node removal/replacement.
     - LRU recency and victim order after hits, replacement, trimming, bypass and forget remain correct without whole-map victim selection; removed nodes release references, and a caller/flight-held snapshot retains no former-neighbour chain.
     - Language/mode key isolation, immutable snapshot preservation, and concurrent read/write/forget under `-race`.
  2. Existing dashboard topic history tests in `./internal/mcp` pass unchanged under targeted `-race` via `exec.locked` (`wsl-build` with `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow", "ai-docs/manuals"]` or local `exec.locked`).

     Use an anchored `-run` selection covering `TestDashboardReadTopicHistory`, `TestDashboardTopicHistoryMemo`, `TestDashboardTopicHistoryMemoFileIO`, `TestDashboardTopicHistoryMemoConcurrent`, `TestDashboardTopicFlight*`, `TestDashboardTopicHydration*`, and `TestDashboardTopicRange*`, plus the new budget test names. Do not run unfiltered full-package `-race`; `TestDashboardTopicHistoryMemoTiming` is measurement context rather than a required timing run.

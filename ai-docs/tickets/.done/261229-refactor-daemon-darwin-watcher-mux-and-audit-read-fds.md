---
title: 데몬 macOS 워처 공유·StartFile 전환 및 audit 읽기 FD 다이어트
related:
  261229-refactor-daemon-whiteboard-slots-and-cache-residency: "sibling T0 Canary #116 memory/whiteboard/cache diet ticket (independent)"
  261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc: separate Darwin wsdevassets live-source watcher (9480) — linked, not merged
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 441b3efddc24f92e
sage-review-completeness-reviewed: 441b3efddc24f92e
promoted: 2026-12-29
completed: 2026-12-30
---

# Daemon macOS Watcher Multiplexing, StartFile Switch, and Audit Read-FD Diet

## Background

During Home Mac Canary #116 (`2026-12-29`, daemon PID `37202 @ 26ebac8fe03d`, `+12h03m` uptime, all 6 implementation slots idle) and Step A post-drain measurement (`22:43 KST`), numeric daemon FDs remained elevated at `877` -> `884` (vs `#112` baseline `714` / raw numeric `701`, failing to retreat below `821.1`). Post-reload Canary `#117`/`#118` (`+4m`/`+12m` on `PID 87258 @ fd2e1bb5cef8`) immediately settled back at `KQUEUE 180`, `ancestor dirs 130`, `audit 36 -> 55`, and `.ws-worktrees 16`. Source inspection at `HEAD fd2e1bb5cef8` (`0` non-test `.go` changes since `26ebac8fe03d`) isolated two high-leverage internal FD retention mechanisms:

1. **Unshared Darwin directory watchers and sibling-file fallback opens (`wsdirwatch` + `wsconfig`):**
   - `agents-plugin-tool/internal/wsdirwatch/watch.go:55-155` (`startWithNamespace`) arms one ancestor namespace watch (`DELETE|RENAME|REVOKE`, depth cap 64) per ancestor up to `/` plus a leaf watch. On macOS (`watch_darwin.go`), `startDarwinDirectory` opens an unshared dir FD + dedicated kqueue + goroutine for every ancestor (`2 * ancestors + 2 + files` FDs per `Start` call), unlike Linux which shares a single inotify instance via `watch_linux_mux.go:21-46`.
   - `wsdirwatch/watch_darwin.go:20,126-205` (`syncFilesAttempt`) opens every non-directory entry in a watched leaf directory (up to `defaultMaxDarwinFileHandles = 128`, returning `ErrUnsupported` above 128 and dropping to 2 s revalidation).
   - `wsconfig/ram_snapshot.go:79-106,118` is the only production caller of `wsdirwatch.Start`. When a config directory (such as `.ws-workflow/` or `~/.ws`) is absent, it walks up to the nearest existing parent (repo root or `$HOME`) and calls `Start` on it, opening every non-directory entry in that parent directory even though the callback (`:118-125`) only cares about a single target name (`next` on fallback or `config.json` directly). Existing `wsdirwatch.StartFile` (`watch_file.go:40-59`, `watch_file_darwin.go:28-75`, `watch_file_linux.go:9-13`, `watch_file_windows.go:11-15`) already watches a parent directory plus at most one target file without enumerating siblings.
2. **Eager persistent audit segment read FDs and pinned append FDs (`wsauditstore`):**
   - `wsauditstore/ring_recover.go:205-212` and `ring_write.go:247-259` open and pin a read handle for every segment with events on ring load and segment rotation, holding `1 + N` FDs per resident ring (`ring_index.go:36-54`) until `detachSegment` (`ring_archive.go:8-43`) or ring unload (`ring_write.go:324-335`, 15 min idle / 128-ring LRU, pinned rings exempt at `store_evict.go:294,317,347,370`).
   - Live harness processes pin their capture ring (`wsagent/audit_capture.go:300-303`, unpinned on exit at `:550-551`), keeping both append and read FDs open across idle periods even though `write()` (`ring_write.go:201-207`) already reopens a `nil` append handle without rotating.

## Decisions

- **Two-ticket split (Home WB `(10480)=a`, `daemon-rss-audit-fd-creep-261229`, 2026-12-29):** Remediate Canary #116 FD/watcher retention and memory/cache residency as two independent T0 tickets so each can land, verify, and be measured cleanly. This ticket owns Darwin `wsdirwatch`/`wsconfig` FD reduction and `wsauditstore` ring handle lifetime; resident whiteboard slots and memory caches live in sibling `261229-refactor-daemon-whiteboard-slots-and-cache-residency`.
- **Compatibility Tier:** T0 transparent (internal Darwin watcher backend, internal config-watch caller switch, and internal audit ring handle lifecycle; zero wire, store-format, manifest, or MCP tool changes).
- **Ticket placement and scope boundaries (Home WB `(10489)=ok`, 2026-12-29):** Standalone `refactor` ticket `261229-refactor-daemon-darwin-watcher-mux-and-audit-read-fds`, independent of sibling `261229-refactor-daemon-whiteboard-slots-and-cache-residency` and separate from the `wsdevassets` live-source recursive watcher (`(9480)` in `261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc`). Keep the existing `wsdirwatch.Start` directory-enumeration contract intact for test compatibility, and keep existing `wsconfig/ram_snapshot.go` 64-dir LRU (`:30`) / 256-file (`:23`) / `ForgetRoot` bounds unchanged.
  - *Rejected:* Removing `wsdirwatch.Start`, adding a new config-snapshot idle TTL, merging with `wsdevassets` recursive watching, or changing `wsagent` capture ring pin/unpin ownership.
- **Darwin watcher sharing and fallback diet (Home WB `(10490)=ok`, 2026-12-29):** Switch `wsconfig/ram_snapshot.go` from `wsdirwatch.Start` to existing `wsdirwatch.StartFile` (passing explicit target name `next` on missing-dir fallback or `config.json` on direct watch; accept the minor trade-off that `StartFile`'s Darwin dir mask omits `ATTRIB`/`EXTEND` so standalone directory `chmod` no longer signals) AND add a process-wide refcounted Darwin mux (`agents-plugin-tool/internal/wsdirwatch/watch_darwin_mux.go`, mirroring `watch_linux_mux.go`) sharing a kqueue + goroutine across path-keyed `O_EVTONLY` dir FDs for ancestor namespace guards and leaf directory watches (extending to leaf file FDs too if simple), with either an `EVFILT_USER` mux-owned command queue or per-registration generation tokens to prevent concurrent FD-reuse races.
  - *Rejected:* Keeping unshared per-ancestor Darwin kqueues/goroutines or leaving missing-dir config fallback enumerating up to 128 sibling files in repo roots/`$HOME`.
- **Audit ring read-handle and pinned append-handle policy (Home WB `(10491)=ok`, 2026-12-29):** Stop eagerly holding a persistent read FD per segment on ring load/rotation (`ring_recover.go:205-212`, `ring_write.go:247-259`) and open read handles lazily at borrow time behind a small store-wide LRU of idle read handles (matching `performance.md` Rule 4, preserving Windows `FILE_SHARE_DELETE` via `openSegmentReader` and bounded stale-snapshot retry on `ENOENT` across `dropOldest`/`archive_freeze`), AND release idle append handles on pinned rings from the writer tick without invalidating the view cache (`write()` already reopens a `nil` append handle without rotating).
  - *Rejected:* Closing read handles immediately on every unborrow (risks hot-path open churn during active queries) or leaving pinned capture rings holding idle append FDs indefinitely.

- (10514) **Reviewer-autonomous concurrency and verification clarifications (2026-12-29):** Keep shared-directory descriptors alive for active StartFile Openat/Fstatat users after path retirement, and place bounded stale-snapshot retry ahead of ReadPage's exact-fence error return. Planning chooses and records the internal idle-reader capacity/expiry and append-idle threshold, together with whether leaf file FDs are shared. Record controlled before/after FD measurements and the chosen scaling formula in the Phase 1 Result.
  - Rejected: Immediate shared dirFD close while borrowers remain; relying only on outer pageConsistency retry; treating the historical Canary 821.1 figure as a phase acceptance threshold.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Compatibility Tier:** T0 transparent; no MCP tool, `/mcp` hello, store on-disk format, tracker event, or config/rsrc manifest changes.
- **Darwin watcher safety invariants:**
  - Preserve `wsconfig/ram_snapshot.go:86-116,143-159` symlink-ancestor refusal, canonical path checks, and post-arm recheck (`wsdirwatch/watch.go:126-140`).
  - `stop` is called under `snapshots.Lock` (`ram_snapshot.go` `stopConfigDirectoryLocked`, `ForgetRoot`, `CloseWatchers`); the Darwin mux MUST NEVER invoke callbacks or paths that acquire `snapshots.Lock` while holding mux locks.
  - On `DELETE|RENAME|REVOKE`, invalidate and retire the path and all descendants before any new admission can reuse them (matching Linux `invalidateTree`), and ensure pending rename/delete events invalidate late joiners on stale FDs.
  - Eliminate concurrent FD-reuse hazards between fetched kqueue batches and unsubscribe/close/reopen.
  - `wsdashboard/fs_watch_hub.go:61` (`StartFile`, max 32 paths) must continue working cleanly with the shared Darwin mux.
- **Audit store safety invariants:**
  - Preserve borrowed-snapshot survival across unlink (`ring_index.go:82-107`, `window_read.go:220-253`, `event_page.go:384-390`) and steady-append zero-open guarantees (`store_test.go:587`).
  - Handle the `dropOldest` (`ring_write.go:293-306`) / `archive_freeze` unlink-before-detach `ENOENT` race via bounded stale-snapshot retry rather than reordering unlink after detach.
  - Keep `ring.go:140-141` writer lock discipline (do not hold `view.Lock` across writer disk I/O), preserve view invalidation on append when removing eager reader registration (`ring_write.go:255-258`), and preserve Windows `FILE_SHARE_DELETE` (`read_handle_windows.go:11-26`).
  - Leave `wsauditstore/index.go` single append FD unchanged and do not change `wsagent` capture pin/unpin ownership (`wsagent/audit_capture.go`). If any `wsagent/` file is touched, `TestCommonCodeHasNoHarnessNameBranch` must pass.
- **Testing rules:** Use `CanonicalTempDir` on macOS, `wstestutil.Wait*` / injected clocks / `ShortTimeout*` (no raw sleeps or new ratchet baselines), targeted `-race` runs, and `TestWindowsTestStaticGuards`.
- **Performance verification (`performance.md`):** Measure before/after daemon or test-harness `/dev/fd` counts across shared-ancestor watchers, >128-file fallback dirs, and loaded idle/pinned audit rings.

## Prior Decisions

- 66eaac2ed5 (2026-12-26, commit): "stop() runs under the snapshots lock exactly like CloseWatchers/evictConfigSnapshotLocked per decision (8500); no new lock added; callbacks still only touch configDirectory atomics." — bearing: constrains
- a542d6e52e (2026-12-08, commit): "500 contiguous-event regression: prior loop required 500 ReadAt calls; new cold view requires 1, and five unchanged cached polls require 0." — bearing: constrains
- d0830e194b (2026-12-09, commit): "Freeze ordering is archive rename, coverage checkpoint, then RAW unlink. An index failure retains RAW; reconciliation retries the same path." — bearing: constrains
- 261229-refactor-daemon-whiteboard-slots-and-cache-residency (2026-12-29, Decisions): "FD/watcher retention and memory/cache residency as two independent T0 tickets so each can land, verify, and be measured cleanly." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdirwatch/, internal/wsconfig/ram_snapshot.go, internal/wsauditstore/ring_recover.go and ring_write.go |
| scope.surface | cross-module | wsconfig.startConfigWatch uses wsdirwatch; audit readers span ring_index.go, window_read.go, event_page.go |
| scope.new_public_symbol | no | Existing wsdirwatch.StartFile and wsconfig.SetWatchProbeForTest; Phase 1 specifies internal mux and handle ownership |
| scope.new_type_contract | yes | Phase 1 introduces shared Darwin registration/refcount lifecycle and store-wide idle reader ownership |
| scope.test_surface | existing | wsdirwatch/watch_darwin_test.go, watch_file_darwin_test.go; wsconfig/ram_snapshot*_test.go; wsauditstore/page_cache_test.go and idle_unload_test.go |
| complexity.reuse_points | confirmed | wsdirwatch/watch_linux_mux.go#L18-L48; watch_file.go#L40-L59; wsauditstore/ring_index.go#L36-L54; read_handle_windows.go#L11-L26 |
| complexity.side_effect_risk | high | Watch invalidation, stop under snapshots.Lock, writer-tick FD release and concurrent borrowed-reader retirement change shared lifetimes |
| risk.correctness | high | Phase 1 requires FD-reuse race exclusion, rename invalidation, post-arm checks and borrowed-snapshot survival across unlink |
| risk.fit | moderate | Existing Start contract and 64-directory/256-file config bounds remain; platform-specific StartFile paths and reader callers must stay aligned |
| risk.test | high | Darwin kqueue and Linux/Windows parity, targeted race tests and FD-count scaling are required in Phase 1 |
| risk.security_or_contract | moderate | T0 preserves durable formats and FILE_SHARE_DELETE; stale or unreadable segment errors must remain explicit |

## Phases

### Phase 1: Shared Darwin Watcher Mux, Config StartFile Switch, and Lazy Audit Ring Handles

1. **Darwin `wsdirwatch` shared mux (`agents-plugin-tool/internal/wsdirwatch/`):**
   - Implement `watch_darwin_mux.go` mirroring `watch_linux_mux.go` semantics (path-keyed refcounted `O_EVTONLY` handles, fflag union upgrade/downgrade on re-`EV_ADD`, subtree invalidation on `DELETE|RENAME|REVOKE`, zero FD-reuse race via `EVFILT_USER` mux-owned command queue or per-registration generation tokens, and lock-order safety with `snapshots.Lock`). Retire the path-map entry immediately on invalidation, but keep its shared dirFD alive until active StartFile borrowers/subscribers detach or serialize their Openat/Fstatat operations with close (`watch_file_darwin.go:78-127`).
   - Wire Darwin namespace ancestor watches and leaf dir watches (and leaf file watches if kept clean) through the mux while keeping `wsdirwatch.Start` contract behavior intact for existing tests.
   - Add Darwin unit/race tests covering shared-ancestor `/dev/fd` scaling (unique shared-directory paths, plus per-target leaf file FDs if those remain unshared), rapid unsubscribe/resubscribe FD reuse, shared-parent invalidation racing StartFile Openat/Fstatat, subtree rename invalidation, and re-`EV_ADD` pending-fflag behavior. Record the optional leaf-file sharing choice and resulting FD formula in the Result.
2. **Switch `wsconfig/ram_snapshot.go` to `wsdirwatch.StartFile` (`agents-plugin-tool/internal/wsconfig/`):**
   - Pass `filepath.Join(watched, target)` to `StartFile(path, changed func(), failed)` with `target = next` on missing-directory fallback or `config.json` directly; adapt `startConfigWatch` (`ram_snapshot.go:69,118-127`), `notify.go:165-195` (`SetWatchProbeForTest`), and test fakes (`ram_snapshot{,_alias,_forget,_windows}_test.go`) to the nameless callback. This caller change applies on all platforms (`watch_file_linux.go:9-13`, `watch_file_windows.go:11-15`); the missing-directory `next` target is a directory component (`ram_snapshot.go:102-106`).
   - Verify every `configSnapshot` path asserts its target name (`next` for missing-dir fallback, `config.json` for direct watch) while preserving symlink-ancestor refusal, post-arm recheck, and `ForgetRoot`.
   - Add acceptance test verifying a missing-config fallback parent directory with `>128` sibling files arms cleanly via `StartFile`, opens no sibling file FDs, and observes child creation.
3. **Lazy borrow-time audit read handles and idle pinned append-handle release (`agents-plugin-tool/internal/wsauditstore/`):**
   - Remove eager per-segment read FD opens in `ring_recover.go:205-212` and `ring_write.go:247-259`; open read handles lazily at borrow time behind a small store-wide LRU of idle read handles (`(10491)`), preserving `openSegmentReader` (`FILE_SHARE_DELETE`), bounded stale-snapshot retry on `ENOENT` against `dropOldest`/`archive_freeze`, view invalidation on append, and explicit read-time error handling if a segment file becomes unreadable after load. Place the bounded borrow/read retry or its retry signal before ReadPage's exact-fence return (`event_page.go:159-162`): an unlink-before-detach ENOENT can occur while ring/session revision fences still compare exact.
   - Release idle append FDs on pinned rings from the writer tick without invalidating the view cache (`ring_write.go:201-208` reopens on a fitting non-forced write; otherwise it rotates). Existing `r.close()` invalidates the view (`ring_write.go:339-347`), and the current idle ticker only calls `evictIdleRings` (`store_writer.go:40-41,67-71`), which exempts pinned rings.
   - Update production reader lookup/retirement sites (`ring_index.go:82-107`, `window_read.go:220-253`, `event_page.go:384-390`, `ring_archive.go:8-43`, `ring_write.go:324-335`) and tests inspecting internal `r.readers` (`page_cache_test.go:604`, `retention_header_warm_mutation_test.go:116-126`); keep standalone `segmentReader` selection accounting covered (`call_selection_test.go:220-224`) and add regression tests for loaded-idle 0 read FDs, pinned-ring idle append release, held-reader-vs-unlink race, and ENOENT before detach while ReadPage's revision fences are still exact. Planning chooses and records the internal idle-reader LRU capacity/expiry and append-idle threshold before implementation; preserve the steady-append zero-open guarantee.
4. **Verification:**
   - Record a controlled before/after FD report in the Phase 1 Result for identical shared-ancestor watcher counts, a >128-sibling config fallback, and cold/loaded-idle/pinned audit rings after their configured idle checks. Include the selected capacities/idle thresholds and leaf-file FD formula. Acceptance is the stated count/lifetime invariants (shared-directory scaling, zero sibling file opens, zero read FDs before any borrow on freshly loaded idle rings, idle pinned append release, safe live borrows), with explicit bounded idle-reader-cache residency after reads. The historical Canary `821.1` number is context, not a whole-daemon phase gate; post-landing Canary measurements are follow-up evidence.
   - Darwin local: `go test -count=1 ./internal/wsdirwatch ./internal/wsconfig ./internal/wsauditstore`, targeted `go test -race -count=1 -run '^(...)$'` on new and touched tests, `go test ./internal/wsdashboard -run '^(TestDaemonCloseUnregistersNotifySuppressionAndClosesWatchers|TestFSWatch.*)$'`, `go test ./internal/mcp -run '^(TestWorktree.*Forget.*|TestRemoveOrphanPoolDirectoryForgetsConfigWatchersBeforeRename)$'`.
   - Cross-OS parity: `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`, `GOOS=windows go vet ./...`, `GOOS=linux go vet ./...`, plus Linux `./internal/wsdirwatch ./internal/wsauditstore` on `wsl-build`.

### Result (ac3d179efe) - 2026-12-30

All active Darwin watches share one kqueue. Each distinct absolute directory path uses a single directory descriptor. The event loop resolves each fetched batch before descriptor reuse, retires renamed subtrees before notification, and serializes relative opens and stats with close. Leaf descriptors stay private so each subscription re-arms independently. With active watches the steady descriptor increase is `1 + D + F`, where D counts distinct watched directory paths including ancestors and F counts open leaf vnodes across subscriptions. The last stop releases the queue.

Config snapshots now use `StartFile` on the next missing component or `config.json`. The start and stop probes still report the watched directory. The existing limits, symlink checks, and `ForgetRoot` remain in force. On Darwin, changing only directory permissions no longer guarantees a config notification.

Resident audit reads now acquire the selected RAW handles before the first span read, outside the view lock. Active borrowers retain their handles through unlink. The store caches up to eight idle readers across rings, eligible for expiry one minute after final release. If a RAW file disappears between unlink and detach, the reader retries up to four times. `ReadPage` retries even when the revision fence still matches. The underlying file error survives exhaustion. Pinned append handles become eligible after two minutes without opening or writing. Existing writer idle checks (one minute by default) inspect up to 32 append entries per turn and resume on later turns. Releasing a handle preserves the view and page caches and a fitting append reopens the tail. Capture pin ownership and the audit index are unchanged. T0, no compatibility ledger row.

**Controlled Darwin descriptor counts.** The same test overlay on base `e63e6e360d` and on the changed packages (`212951bd28` for watchers and config, `11834238ae` for audit) sampled `/dev/fd` after warming the runtime. All totals include the listing descriptor. Every fixture started at six and returned to six on cleanup.

| Fixture | Before | After |
| --- | --- | --- |
| 12 existing targets, 3 leaf directories, 13 distinct directory paths | 282 (132 queues, 132 directories, 12 files above baseline) | 32 (1 queue, 13 directories, 12 files above baseline) |
| Missing config, 140 siblings | 6, watch unsupported | 17, armed, zero sibling files |
| Missing config, 100 siblings | 126, armed, 100 sibling files | 17, armed, zero sibling files |
| 10 pinned rings × 3 segments, cold | 6 | 6 |
| Loaded before first borrow | 46 (30 readers, 10 append handles) | 16 (0 readers, 10 append handles) |
| After 3 minutes idle | 46 | 6 |
| After reading all views | 46 | 14 (8 readers) |
| After another 3 minutes idle | 46 | 6 |

Both missing-config parents had depth nine and the new path performed zero directory enumerations. Fresh and reopened audit stores produced identical results using a fake clock and explicit `UnloadIdle` checks. Whole-daemon Canary measurements remain a post-landing follow-up.

**Verification.** Full Darwin and Linux `go test -count=1` passed for `wsdirwatch`, `wsconfig` and `wsauditstore`. Darwin passed 24, 387 and 368 top-level tests respectively and skipped the basename and Linux watch-budget cases. Linux passed 773 tests and skipped the case-insensitive filesystem case. Focused Darwin race checks passed in all three packages, including five repeats of contention and lifetime cases with `GOMAXPROCS=2`. Dashboard watch and config tests (20), MCP cleanup tests (3) and agent capture pin tests (2) passed normally and under the race detector. `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `git diff --check` and `go vet ./...` for Darwin, Linux and Windows passed. Zero Go warnings. Remote transport emitted three SSH key-exchange warnings.

Four independent read-only reviewers cleared `e63e6e360d..ac3d179efe` for correctness, fit, tests and performance. Two minor observations remain. Local `close` variables shadow the built-in name in `ring_readers.go`. The concurrent resubscription stress test checks cleanup and late callbacks but does not require a live delivery during churn. Separate tests verify delivery after descriptor reuse and subtree replacement.

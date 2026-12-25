---
title: "macOS wslock kern.proc.all 할당 급증 수정 및 카나리 #79 힙·고루틴 유지 원인 진단"
related:
  261221-bug-win-wslock-peers-handle-cache-deadlock: sibling Lock.peers caching behavior on Windows (keep Lock.peers lifecycle decoupled)
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: elastic/QoS lock monitoring whose Lease.qosRank loads peer domains (monitor active only for Windows elasticQoSDomain)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 38bf2b3f65557a4b
sage-review-completeness-reviewed: 38bf2b3f65557a4b
completed: 2026-12-25
---

# Fix Darwin wslock kern.proc.all Allocation Churn and Diagnose Canary #79 Heap & Goroutine Retention

## Background

Home Mac Canary `#79` (2026-12-25 10:30 KST, `RELOAD_HOLD + WATCH_MEM_CREEP`, daemon PID `64402`, binary SHA `bc5afdeeeab3782570366d87c259799016e939bf4affa9c6ba034048998607cd`, built from `29068b82e0cf`, ~8 active worker lanes plus review/test `exec.locked` jobs, 0 errors, 0 holder identity mismatches, Row 63 `2/3`) recorded substantial memory, allocation, goroutine, FD, and file I/O growth over ~3 hours compared with the fresh-process Canary `#78` baseline:

- `RSS`: `1.86 GiB -> 3.59 GiB (+93%)`
- `HeapAlloc`: `1.06 GB -> 1.76 GB (+66%)`
- `goroutines`: `462 -> 732`
- `numeric FDs`: `644 -> 943`
- `file_io/s`: `~100 -> 1016`
- Cumulative allocations: `1.10 TB` over ~3 hours (`canary79/` pprof artifacts captured by Home Main)

Source investigation against `develop` (`29068b82e0cf` / `18858d7ea04f`) separates one confirmed allocation hotspot from two diagnosis-first retention questions and one ruled-out bounded cache:

1. **Confirmed root cause — Darwin `wslock` `kern.proc.all` allocation churn (`0.31 TB` cumulative / `28.5%`, `SysctlKinfoProcSlice` `0.27 TB` flat / `25%`, ~`29 MB/s`):**
   - `darwinDomain.descendantWatchLoop` ticks every `darwinSnapshotInterval = 250ms` (`agents-plugin-tool/internal/wslock/domain_darwin.go:23,305-319`), invoking `snapshotDescendants` (`:324-419`), which calls `unix.SysctlKinfoProcSlice("kern.proc.all")` (`:325`) and allocates fresh `children` and `liveStart` maps over the entire host process table (`:329-330`, filled `:352-354`) with no process-wide shared snapshot, TTL, or coalescing. Other `kern.proc.all` reads in the file are the uncached `scanWindow` path (`:544`) and the `darwinSessionWindow` default snapshot (`:772`).
   - A watcher goroutine is started via `startDescendantWatcher` (`:292-296`, `go d.descendantWatchLoop()` at `:295`) both for owned domains (`startDomainWithOptions` `:165`, call at `:218` when the supervisor is not a zombie) and for every peer domain opened via `openDomain` (`:223`, call at `:288`). On Darwin, peers are loaded through `Lock.loadPeer` (`internal/wslock/lock.go:372-425`, `openDomain` + `l.peers` cache at `:409-415`) by `wslockview.Projector` (`internal/wslockview/projector.go:483,498` -> `Lock.Snapshot` -> `internal/wslock/snapshot.go:57`), `Lock.inspect` (`lock.go:485`), acquisition (`:900,1005`), `Lock.Fence` (`:1215`), and `ReapIfDead` (`internal/wslock/reap.go:23`), caching one peer `darwinDomain` per live lock entry until `discardPeer` (`:426-436`) or `reconcilePeers` (`:437-460`). The 2-second elastic QoS monitor (`internal/wslock/elastic_monitor.go:20-47`, `loadPeer` at `:35`) is inactive on Darwin: `keepSamplerWhileHeld` (`internal/wslock/elastic_window.go:95-98`) requires an `elasticQoSDomain`, and only `windowsDomain` implements `applyElasticQoS` (`internal/wslock/qos_windows.go:443`). Total polling cost scales as `N_domains * 4 Hz` full process-table copies and full-table map allocations.
   - Peer domains **do** read `d.tracked` during `Fence` (`lock.go:495,1227`) and `Empty` (`lock.go:1230`) via `scanWindow` -> `scanWindowWith` -> `scanInputsCopy` (`domain_darwin.go:537-561`) to retain `setsid`-escape tracking (`:139-143`). `Probe` uses kqueue/waiter (`:495-535`) and does not read `tracked`.
   - Existing test seams include `scan` (`domain_darwin.go:134`, nil for `openDomain` peers per `:136`), `scanWindowWith` (`:551-558`, injectable `now`/`backoff`), `darwinSessionWindow` (`:810`, injectable `snapshot`/`getsid`/`backoff`/`now`), `TestDarwinDescendantWatcherTracksAndJoinsOnClose` (`domain_darwin_test.go:80`, `watchDone` join at `:140`), and peer `openDomain` coverage (`:294` inside `TestDarwinProbeKqueueFirstStableDead` at `:247`). However, `darwinSnapshotInterval` is a `const` (`:23`), `descendantWatchLoop` uses a raw `time.NewTicker(darwinSnapshotInterval)`, and `snapshotDescendants` calls `unix.SysctlKinfoProcSlice` directly (`:325`) with no injectable snapshot/clock seam. `internal/wstestutil` exports no fake clock; the repo pattern is a per-package test `fakeClock` (for example `internal/cpubudget/cpubudget_test.go:62`, `internal/wscomputeruse/manager_test.go:403-409`).

2. **Diagnosis-first — `ws/do` heap `inuse_space` (`wsdo` `literalStore` `113 MB`, cumulative `handleDo`/`wsdo.Run` ~`250 MB`) plus `stringslite.Clone` (`62 MB`) and `io.ReadAll` (`47 MB`):**
   - `literalStore` is not a repository symbol (likely internal to `github.com/dop251/goja`, pinned in `go.mod`).
   - `wsdo.Run` builds a fresh `goja.New()` per call (`internal/wsdo/run.go:113`, `goja` pinned at `go.mod:8` `v0.0.0-20260603125802-cfe4039cb6d7`), compiles/runs (`goja.CompileAST` `:138`, `vm.RunProgram` `:143`), and defers `s.close()` (`:125`) with no cross-call script/AST cache observed; `handleDo` (`internal/mcp/do_tool.go:358`) holds per-call `blobs` (`:369-380`) and `schemaCache` (`:394-400`) locals for the invocation and calls `wsdo.Run` (`:409`); the `doCallState` struct (`:51-55`: `id`, `script`, `approved`, `refusal`) carries the script.
   - Remaining retention seams to verify via deterministic heap/pprof testing and source audit: `goja` `literalStore` retention, `s.doStateStores()` (`internal/mcp/do_state.go:18-30,128`), `doCall *doCallState` in `internal/mcp/server_dispatch.go:27`, `heapConfirmGC = runtime.GC` (`internal/wsdo/run.go:120-123`, after `opts.confirmHeapGC`), and `stringslite.Clone` / `io.ReadAll` attribution (`worker_forward.go:101` 16 MiB `LimitReader`, `wsagent` router, `wscompact`, `wsclaudeimport/headcache.go`). Profiles under load alone do not prove whether ~`250 MB` is bounded concurrent in-flight calls or cross-call retention.

3. **Diagnosis-first — goroutine growth (`conv.loop` 79, `mailbox.wakeLoop` 76, plus `dirwatch` 39 / `holderhub.deliver` 32 sanity check):**
   - `conv.loop` (`internal/wsagent/runner_conversation.go:602`) calls `c.stopMailWatch()` from its deferred cleanup (`runner_conv.go:1079`; `stopMailWatch` at `:1446-1457`) and exits on park via `maybePark` (`runner_park.go:849-910`, `return true` at `:909`, called from `runner_conv.go:1380`; enabled in daemon via `ParkIdleChildren: true` at `cmd/ws-mcp/dashboard_runner.go:150`). Parked children hand off to shared goroutine-free `WatchParked` (`runner_park.go:24-31,151-177`; `internal/mcp/lead_mail_parked.go:31`).
   - Resident `LeadMailbox.watch` (`mailbox.wakeLoop`, `internal/wsmailbox/wait.go:250`, `internal/mcp/lead_mail.go:139,259`) is 1 per resident mail-watched conv, so `79 / 76` is not a skipped `stopMailWatch` on parked convs. Remaining diagnosis: verify whether waiting children are legitimately non-parkable under `parkEligibleLocked` (`runner_park.go:820-845`: `canPark`, `startupReady`, `publicationReady`, `recordParkable`, open children, `execLive`, timers/busy flags) or whether a clause stays stuck and blocks parking under load.

4. **Already verified bounded (out of scope):**
   - `rationale.readTicketFiles` (`45 MB`, `internal/wsrationale/tickets.go:82-117`, `rationale.go:520`) resides in a single daemon-wide LRU cache (`cmd/ws-mcp/dashboard.go:183` injected via `proxy.go:829`, `hosted_cli.go:92`, `internal/mcp/process_env.go:351`; `internal/mcp/rationale_cache.go:47` reuses the injected instance) capped at `4` entries / `256 MiB` (`internal/wsrationale/corpus_cache.go:20-21,238,284`).
   - Canary `#79`'s separate log warning (native subagent under exec cutover, agent `dugoutconfounddatebookreversing`) is tracked independently as dogfood `#425` and is out of scope.

## Decisions

- `(7860)` **[technical, auto-confirmed]** Fix Hotspot 1 (`darwinDomain.snapshotDescendants` `kern.proc.all` churn) using a **process-wide shared short-TTL coalesced `kern.proc.all` snapshot cache with a pre-built read-only parent->children and start-time index** (default TTL = `darwinSnapshotInterval`, `250ms`), consumed by `snapshotDescendants` (`domain_darwin.go:324-419`). K concurrent `darwinDomain` watchers share at most one `SysctlKinfoProcSlice("kern.proc.all")` call and one full-table map build per TTL window, and each domain only walks its own supervisor subtree in the shared read-only index. Add injectable snapshot-provider, clock, and TTL seams for deterministic unit tests.
  - `Rejected:` dropping peer watchers in `openDomain` (`domain_darwin.go:288`) — peers invoke `Fence` and `Empty` (`lock.go:495,1227,1230`), which read `d.tracked` via `scanInputsCopy` (`domain_darwin.go:537-561`) to preserve `setsid`-escape tracking (`:139-143`); dropping peer watchers would silently narrow peer fencing without a separate design proof.
  - `Rejected:` sharing the TTL cache with `scanWindow` (`Fence`/`Empty`) — `Fence` and `Empty` (`requireStableEmpty`) require fresh uncached process-table visibility; keep `scanWindow` uncached.
  - `Rejected:` altering `Lock.peers` handle caching or eviction lifecycle — kept decoupled from sibling Windows ticket `261221-bug-win-wslock-peers-handle-cache-deadlock`.
- `(7861)` **[technical, auto-confirmed]** Concurrency, error, and idle-resource rules for the Darwin snapshot cache: coalesce concurrent misses (mutex/singleflight refresh so simultaneous 250ms ticks do not stampede N sysctls), publish an immutable/read-only snapshot struct safe for lock-free concurrent reads under `-race`, never cache `SysctlKinfoProcSlice` errors (propagate immediately so the next call retries), and run **zero** background goroutines inside the cache (pure on-demand refresh; zero polling when all domains are closed).
  - `Rejected:` a permanent daemon-wide 4 Hz ticker goroutine — wastes CPU/allocations when zero lock domains are active.
- `(7862)` **[technical, auto-confirmed]** Handle Hotspot 2 (`ws/do` `literalStore` / `handleDo` / `stringslite.Clone` / `io.ReadAll`) and Hotspot 3 (`conv.loop` / `mailbox.wakeLoop` park eligibility) as **diagnosis-first inside Phase 1**: audit the code seams and run deterministic Go `-memprofile` / `runtime.ReadMemStats` / goroutine tests (plus any lead-supplied `canary79` pprof extracts; workers must not rely on direct access to daemon-protected `~/.cache/ws*` scratch files). Fix any **contained T0 internal leak or unintended park-unwatch bug** directly in Phase 1 with regression tests; if diagnosis uncovers a structural, cross-package, or policy/contract change (such as `goja` VM pooling, `ws/do` concurrency caps, or `parkEligibleLocked` policy changes), document exact evidence and open a concrete follow-up note in `### Result` instead of expanding Phase 1 scope.
  - `Rejected:` speculative `goja` VM pooling across calls or loosening `parkEligibleLocked` before proving whether Canary `#79` reflects a leak versus bounded active load.
- `(7863)` **[technical, auto-confirmed]** Keep `wsrationale` `corpusCache` (`45 MB`) **out of scope** — already verified as a single daemon-wide `4`-entry / `256 MiB` bounded LRU (`dashboard.go:183` -> `rationale_cache.go:47`).
- `(7864)` **[announced, auto-confirmed]** All new/modified Go tests must comply with `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: `wstestutil.Wait*`, fake clocks, causal barriers; zero new raw `time.Sleep`, `time.After`, `time.NewTimer`/`NewTicker`, or `time.Now().Add` deadline loops; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green). Any full `./internal/wsagent/...` `-race` invocation uses `-timeout 45m` in its own `exec.locked` job; keep `exec.locked` runs unchained, preserve `GOCACHE`/`GOMODCACHE`, and anchor `-run` patterns without trailing `|.`.
- `(7865)` **[announced, auto-confirmed]** Compatibility tier is **T0** (transparent internal runtime/test change: no MCP tool/argument, `/mcp` hello, shared store on-disk shape, tracker event, or config/rsrc manifest change; no `release-compatibility.md` scenario row needed, leaving Row 92 unallocated). If diagnosis uncovers a cross-version surface change, stop and escalate before editing.
- `(7870)` **[technical, auto-confirmed]** Shared-snapshot freshness invariant: a `darwinDomain` may only consume a shared snapshot whose capture **began** at or after that domain's creation. The cache records its capture timestamp **before** calling `SysctlKinfoProcSlice`, each domain stores its creation time (from the same injectable clock) taken only once the supervisor is confirmed to exist, i.e. when the `darwinDomain` struct is built after `cmd.Start`/`queryDarwinProc` succeed in `startDomainWithOptions` (`domain_darwin.go:176-201`) and after the identity/zombie checks in `openDomain` (`:267-285`), never at function entry, and a cached or joined in-flight snapshot that predates the domain forces a fresh coalesced refresh for that caller (such extra refreshes are bounded by the domain creation rate and still coalesce with concurrent callers; the `(7860)` one-call-per-TTL ceiling holds for steady-state watchers). This prevents `descendantWatchLoop` from exiting permanently on its first tick (`domain_darwin.go:313-315`, `snapshotDescendants` returns `leaderAlive=false` at `:398` when the supervisor is absent), which would leave `tracked` empty and silently narrow `Fence`/`Empty` `setsid`-escape coverage.
  - `Rejected:` stamping the cache timestamp after the syscall returns — the captured process data can predate a just-started supervisor.
  - `Rejected:` treating any leader-absent result as inconclusive without a freshness check — it would mask a genuinely dead supervisor until another refresh and still lets a pre-creation snapshot drive the watcher.
- `(7871)` **[technical, auto-confirmed]** Cache shape and test isolation: implement the cache as a struct instance (snapshot provider, clock, TTL) with a package-level default used in production, injected into `darwinDomain` and its watcher so tests use a per-test instance rather than the package-global cache shared with real-sysctl `TestDarwin*` tests under `t.Parallel`/`-count=10`. Use a local `fakeClock` in `domain_darwin_test.go` (no exported fake clock exists in `internal/wstestutil`) and an injectable tick source for `descendantWatchLoop` so tests drive ticks without the raw ticker or sleeps. Document that per-watcher staleness up to one TTL widens the worst-case unobserved `fork`+`setsid` window from about `250ms` to about `500ms`, both in the inherent-limitation comment (`domain_darwin.go:139-143`) and in `### Result`.
- `(7872)` **[technical, auto-confirmed]** Diagnosis stop criteria and regression-test semantics for Hotspots 2 and 3: a leak is **contained** when the fix stays inside the package that owns the retaining reference, changes no exported symbol, MCP surface, or park/concurrency policy, and is provable with a deterministic test; anything else (for example `goja` VM pooling, `ws/do` concurrency caps, `parkEligibleLocked` policy changes, cross-package ownership changes) is **structural** and becomes a concrete follow-up note in `### Result`. **Bounded** is proven by a reachability probe (`weak.Pointer` or a finalizer on a per-call sentinel/VM object, checked with `wstestutil.Wait` after `runtime.GC()`) showing per-call state becomes unreachable after completion, plus goroutine counts returning to baseline; `runtime.ReadMemStats` heap deltas and `-memprofile` numbers are diagnostic data for `### Result` only, never assertions. The non-retention regression tests land as invariants whether or not a leak is found. For Hotspot 3, extend existing `TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark` (`internal/wsagent/park_race_regression_test.go:1094`, `fakeParkedMailWatcher` `:323`) and `TestIdleChildParksAndRehydratesOnSend` (`park_test.go:99`) only where the clause audit finds a gap, rather than duplicating them; `LeadMailbox.watch` lives in `internal/mcp`, so `wsagent` tests observe it through the `ParkedMailWatcher` fake. If no lead-supplied `canary79` pprof extract is available, diagnosis proceeds from source audit and synthetic tests alone and `### Result` records that.
- `(7866)` **[announced, auto-confirmed]** Ticket placement and live measurement seam: `261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis` (priority normal, T0) promoted to `ready/` on `ticket/develop/261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis` for `linear_docs` landing onto `develop` and `/lead-run` dispatch. Post-merge live acceptance compares the next Home Mac Canary rows (`#80+`) against Canary `#78`/`#79` (`SysctlKinfoProcSlice` allocation share, `RSS`, `HeapAlloc`, `goroutines`, `FDs`, `file_io/s`, Row 63 `<= 3`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- **Preserve `wslock` fencing & peer lifecycle:** `scanWindow` (`Fence`/`Empty` / `requireStableEmpty`) must remain uncached, peer `d.tracked` `setsid`-escape coverage must remain intact, and `Lock.peers` lifecycle must stay unchanged (decoupled from `261221-bug-win-wslock-peers-handle-cache-deadlock`).
- **Idle-resource & process-budget discipline:** Zero background goroutines added to the snapshot cache when idle; preserve `performance.md` Rule 6 (max 3 resident `ws-mcp` processes).
- **Cross-platform build parity:** Darwin-specific cache code stays isolated in `*_darwin.go` / `*_darwin_test.go`; `linux` and `windows` builds of `./internal/wslock/...` must remain green.
- **Bounded scope:** Do not redesign `wsrationale` `corpusCache`; do not include dogfood `#425` (native subagent under exec cutover); do not require direct worker reads of daemon-protected `~/.cache/ws*` scratch paths.
- **Unified Go test wait criteria:** `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with zero new baseline entries.

## Prior Decisions

- 1adb03b263 (2026-12-08, commit): "Darwin session emptiness uses two atomic kern.proc.all snapshots and getsid validation. Sixteen immediate retries can all occur during the same process-exit burst." — bearing: supports
- f082ad4c41 (2026-12-10, commit): "Capability-based activation keeps static lanes and Unix domains free of monitor, sampler and extra Job calls while allowing Linux fake-domain tests" — bearing: constrains
- 261209-feat-exec-lock-resource-telemetry-backend (2026-12-09, commit e96e827f6a): "Copy attempt/domain references under peersMu and cached lane Locks under Projector.mu, then release those mutexes before sampling." — bearing: constrains
- 261212-bug-wslock-domain-proc-churn-and-payload-result-isolation (2026-12-12, Result): "Asset generation, go build ./... and go vet (Linux, GOOS=darwin, GOOS=windows) over the touched packages all passed with 0 warnings." — bearing: supports
- 248d744b2f (2026-12-07, commit): "R1-R7/G1-G3 protocol behavior remains identical to the verified prototype." — bearing: constrains
- 835cf1a181 (2026-12-22, commit): "(6532) Outer do registration no longer runs in callToolInternal; handleDo registers only after a successful wsdo.Run." — bearing: constrains
- 6d0cb8b64b (2026-11-30, commit): "Added loop-owned trailing-edge streamTimer to liveWriter (snapshot_throttle.go, record.go) wired into conv.loop() (runner_conv.go) and parkEligibleLocked (runner_park.go)" — bearing: constrains
- 261222-bug-worktree-release-granter-wake-and-codex-turn-probe (2026-12-22, Decisions): "Compatibility tier: T0 transparent. Pure internal Go state-machine, close-ordering, and RPC-response-parsing fixes inside agents-plugin-tool/internal/wsagent/." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/domain_darwin.go and domain_darwin_test.go for the fix; diagnostic regression tests in internal/wsdo/run_test.go and internal/wsagent park tests such as park_test.go; contained fixes may touch internal/mcp do_tool.go or lead_mail.go |
| scope.surface | internal | darwinDomain and snapshotDescendants are unexported in package wslock; no MCP tool, store shape, or manifest change per decision 7865 |
| scope.new_public_symbol | no | new snapshot cache, provider, clock, and TTL seams are unexported Darwin-only package internals |
| scope.new_type_contract | no | only an unexported immutable Darwin snapshot index struct inside internal/wslock; no cross-package or persisted type |
| scope.test_surface | existing | internal/wslock/domain_darwin_test.go TestDarwinDescendantWatcherTracksAndJoinsOnClose L80; internal/wsdo/run_test.go TestRunHeapSamplerInjectedAndReal L412; internal/wsagent/park_test.go TestIdleChildParksAndRehydratesOnSend L99 |
| complexity.reuse_points | confirmed | scan seam domain_darwin.go L134; scanWindowWith now and backoff params L551-L558; darwinSessionWindow injectable snapshot L810; per-package fakeClock pattern internal/cpubudget/cpubudget_test.go L62; wstestutil has no exported fake clock |
| complexity.side_effect_risk | moderate | one process-wide cache feeds every owned and peer darwinDomain watcher; tracked descendants feed setsid-escape fencing in Fence and Empty via scanInputsCopy domain_darwin.go L426 and L559 |
| risk.correctness | moderate | coalesced snapshot changes when each watcher observes descendants and must keep tracked start-time matching; scanWindow at domain_darwin.go L537-L544 must stay uncached per decision 7860 |
| risk.fit | low | approach settled in decisions 7860-7862; existing scan, scanWindowWith, and darwinSessionWindow injection seams follow the same pattern |
| risk.test | moderate | descendantWatchLoop uses raw time.NewTicker and snapshotDescendants calls unix.SysctlKinfoProcSlice directly at L325 so new seams are required; heap and goroutine diagnostics must satisfy unified wait criteria and TestTestwaitRatchet |
| risk.security_or_contract | low | T0 per decision 7865; Lock.peers lifecycle and fencing preserved per Constraints; no release-compatibility scenario row |

## Phases

### Phase 1: Coalesce Darwin wslock kern.proc.all snapshots and diagnose Canary #79 ws/do & goroutine retention

**1. Fix Hotspot 1 — Darwin `wslock` shared short-TTL `kern.proc.all` snapshot (`agents-plugin-tool/internal/wslock/domain_darwin.go`):**
- Add a process-wide shared short-TTL (`darwinSnapshotInterval`, `250ms`) `kern.proc.all` snapshot cache consumed by `darwinDomain.snapshotDescendants` (`domain_darwin.go:324-419`).
- Pre-build an immutable/read-only snapshot representation containing the parent->children adjacency index and process start-time lookup once per refresh so each live `darwinDomain` walks only its own supervisor subtree without reallocating full-table `children`/`liveStart` maps on every domain tick.
- Coalesce concurrent misses within the TTL window so simultaneous 250ms ticks issue a single `unix.SysctlKinfoProcSlice("kern.proc.all")` call; propagate errors without caching them; spawn zero background goroutines in the cache.
- Keep `scanWindow` / `scanWindowWith` (`Fence`/`Empty`) reading fresh uncached snapshots directly, and keep `openDomain` watcher startup and `Lock.peers` lifecycle intact.
- Enforce the `(7870)` freshness invariant (capture timestamp taken before the syscall; a snapshot whose capture began before the domain's creation is never used by that domain) and build the cache per `(7871)` as an injectable struct instance with a package-level production default; update the `domain_darwin.go:139-143` limitation comment for the ~`500ms` worst-case window.
- Add injectable snapshot-provider, clock, TTL, and watcher tick-source test seams (local `fakeClock`, per-test cache instance) and deterministic unit + `-race` tests in `internal/wslock/domain_darwin_test.go` proving:
  - K concurrent `darwinDomain` watchers ticking within one TTL window invoke the snapshot provider once and share the indexed snapshot safely under `-race`.
  - Advancing the fake clock past TTL triggers exactly one refresh.
  - Provider errors are not cached and subsequent calls retry.
  - `scanWindow` (`Fence`/`Empty`) bypasses the TTL cache and observes fresh process state.
  - A domain created inside an existing TTL window, or while a refresh is in flight (fake refresh started just before the domain's creation timestamp is taken), does not consume the older snapshot and its watcher keeps tracking its supervisor subtree (no first-tick exit).
  - Existing `TestDarwinDescendantWatcherTracksAndJoinsOnClose` and peer `openDomain` tests remain green.

**2. Diagnose Hotspot 2 — `ws/do` `literalStore` / `handleDo` heap retention & `stringslite.Clone` / `io.ReadAll`:**
- Inspect `github.com/dop251/goja` `literalStore` (via `go list`/`go doc` or module cache if accessible, and `-memprofile` stack traces from a Go test calling `wsdo.Run`), `internal/wsdo/run.go` (`:113-143`, `heapConfirmGC` at `:120-123`), `internal/mcp/do_tool.go` (`doCallState` `:51-55`, `handleDo` `:358-409`), `internal/mcp/do_state.go` (`:18-30,128`, `s.doStateStores()` growth/eviction bounds), `internal/mcp/server_dispatch.go:27` (`doCall *doCallState` lifetime), and key `stringslite.Clone` / `io.ReadAll` retainers (`worker_forward.go:101`, `wsagent`, `wscompact`, `wsclaudeimport/headcache.go`), supplemented by any lead-provided `canary79` pprof extracts.
- Run a deterministic Go memory/pprof diagnostic test (repeated `wsdo.Run` / `handleDo` invocations with large string literals/blobs, checking `runtime.GC()` + `runtime.ReadMemStats` / `-memprofile` `-inuse_space` `-inuse_objects`) to separate bounded concurrent in-flight script memory from cross-call retention.
- Per `(7862)`/`(7872)`: fix any contained T0 internal leak directly with regression coverage, or record the boundedness proof (and any structural follow-up) in `### Result`. Land a deterministic reachability-probe regression test (per `(7872)`, whether or not a leak is found) asserting completed `wsdo.Run` / `handleDo` calls release per-call VM/script/blob/dispatch state without cross-call retention.

**3. Diagnose Hotspot 3 — `conv.loop` (79) / `mailbox.wakeLoop` (76) park eligibility & goroutine teardown:**
- Audit `parkEligibleLocked` (`internal/wsagent/runner_park.go:820-845`), `maybePark` (`:849-910`, called from `runner_conv.go:1380`), `conv.loop` (`runner_conv.go:1053` onward), `stopMailWatch` (`:1079,1446-1457`), `WatchParked` (`runner_park.go:24-31,151-177`; `internal/mcp/lead_mail_parked.go:31`), and `LeadMailbox.watch` (`internal/mcp/lead_mail.go:122-143`, `watch` at `:152`, wait loop `:255-259`) to determine whether waiting children fail any `parkEligibleLocked` clause unexpectedly under load or leak resident `LeadMailbox.watch` goroutines on park/exit. Perform a bounded teardown sanity check on `dirwatch` (`wsdirwatch/watch.go:139-152`, `wsconfig/ram_snapshot.go:62`, `wsdashboard/fs_watch_hub.go:61`) and `holderhub.deliver` (`holderhub/core_shard_recovery.go:159-167`, `events.go:709-736`).
- Per `(7862)`/`(7872)`: fix any contained T0 park-unwatch or stuck-eligibility bug directly with regression coverage, or record the verified clause breakdown (and any policy/structural follow-up) in `### Result`. Ensure deterministic coverage proves an idle park-eligible child exits `conv.loop`, stops its resident mail watch (observed via the `ParkedMailWatcher` fake), and hands off to `WatchParked` by extending `TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark` / `TestIdleChildParksAndRehydratesOnSend` where the audit finds a gap instead of duplicating them.

**Verification:**
- `go test -race ./internal/wslock/...` (via `exec.locked` in `agents-plugin-tool/`).
- `go test -race -count=10 -run '^TestDarwin' ./internal/wslock/` (verify coalesced TTL snapshot, expiry, error non-caching, uncached `Fence`/`Empty`, and race safety).
- `go test -race ./internal/wsdo/...`, plus anchored targeted `-race` runs for the new or extended `./internal/mcp/` reachability tests and `go test -race -run '^(TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark|TestIdleChildParksAndRehydratesOnSend)$' ./internal/wsagent/` (plus any newly added park test names), with `-memprofile` used only for diagnostic data (if full `./internal/wsagent/... -race` is run, invoke in its own `exec.locked` job with `-timeout 45m`).
- `go test -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil/` in `agents-plugin-tool/`.
- `go vet ./internal/wslock/... ./internal/wsdo/... ./internal/mcp/... ./internal/wsagent/...` plus `GOOS=linux go build ./internal/wslock/...` and `GOOS=windows go build ./internal/wslock/...`.
- **Post-merge measurement seam (next Home Mac Canary `#80+`, not a Phase 1 completion gate):** Compare `SysctlKinfoProcSlice` allocation rate/share (expect drop from ~`29 MB/s` / `25-28.5%` to at most one shared `kern.proc.all` watcher snapshot per `250ms` TTL process-wide for steady-state watchers, independent of the number of live domains, plus `(7870)` creation-forced refreshes), `RSS`, `HeapAlloc`, `goroutines`, `FDs`, `file_io/s`, and Row 63 `<= 3` against Canary `#78`/`#79`.

**Completion:** Phase 1 is complete when the Darwin `wslock` shared snapshot fix and regression tests pass, the Canary `#79` `ws/do` and `conv.loop`/`mailbox.wakeLoop` diagnostic verdicts (plus any contained T0 fix or concrete follow-up note) are recorded in `### Result`, and all verification commands above pass.

### Result (048993e27f) - 2026-12-25

Commits `fd3f6f1d2e..048993e27f`: `2ad0758613` (shared snapshot cache), `b41ef29a61` (ws/do retention guards), `6ffa4ad8c6` (Round-1 repairs), `048993e27f` (Round-2 comment wording).

**Hotspot 1: fixed.**
- `internal/wslock/proc_snapshot_darwin.go` adds `darwinSnapshotCache`, an injectable struct with a package default `darwinWatchSnapshots`.
- Each refresh takes one coalesced `kern.proc.all` capture and builds an immutable `darwinProcIndex` (live/zombie start times plus the parent->children map). Each `darwinDomain` watcher walks only its own subtree in that index (`domain_darwin.go` `snapshotDescendants`).
- Errors are never cached. A provider panic hands joined waiters `errDarwinSnapshotAborted`, never a nil snapshot. The cache runs no goroutines. `scanWindow` (Fence/Empty) stays uncached.
- (7870) freshness: `created` is stamped from the cache clock after `startDomain`/`openDomain` confirm the supervisor exists. `get(notBefore)` never returns a capture that began before `created`, and waits out a predating in-flight refresh before refreshing.
- **Deviation from (7860)/(7871):** the production TTL is `darwinSnapshotTTL = 250ms - 50ms = 200ms`, not 250ms. Correctness review found that a TTL equal to the tick makes a lone watcher re-consume its own capture on about half of its ticks because of wake jitter. That averages ~375ms between distinct observations instead of 250ms. The lead's decision (7948) allowed bounding this.
  - Steady-state watcher sysctl rate is now at most 5 Hz process-wide, independent of the number of watchers N. Before, it was 4·N Hz. For example, N=16 gave 64 calls/s with an O(P) index rebuild per watcher. Creation-forced refreshes and post-error retries can exceed the cap.
  - A lone watcher observes a fresh capture every tick.
- **Accepted residual for (7871)/(7948c):** the worst-case unobserved fork+setsid window for a watcher sharing snapshots is about one tick plus one TTL (~450ms), previously ~250ms.
  - A descendant whose ppid chain stays intact only for (250ms, 450ms] before it daemonizes can now escape `tracked`. The old scan always caught it.
  - The uncached Fence/Empty scan re-verifies only pids already in `tracked`, so it cannot recover a descendant the watcher never saw. This corrects the `2ad0758613` AI Context, which overstated fence coverage.
  - Descendants that daemonize in under 250ms escaped before as well. This is documented in the `darwinDomain.tracked` comment.
- Tests are in `proc_snapshot_darwin_test.go`, next to the new file, rather than in the ticket-named `domain_darwin_test.go`. All use a fake clock and an injected tick channel:
  - `TestDarwinSnapshotCacheCoalescesConcurrentWatchers`, `TTLExpiryRefreshesOnce`, `ErrorsAreNotCached`, `ErrorKeepsWatcherAlive`, `ProviderPanicAbortsWaiters`
  - `TestDarwinWatcherCreatedInsideTTLWindowRefreshes`, `CreatedDuringInflightRefreshRefreshes`
  - `TestDarwinScanWindowBypassesWatcherCache`, `TestDarwinDomainConstructorsWireSharedSnapshotCache`

**Hotspot 2: diagnosed. No ws/do cross-call retention, no contained fix.**
- **Ticket premise corrected:** `literalStore` is `encoding/json.(*decodeState).literalStore` from the Go standard library, not goja.
- In the canary #79 inuse profile, `literalStore` totals 113MB, spread across long-lived daemon stores:
  - whiteboard BoardDB/WhiteboardNudges ~37MB
  - wsauditstore metadata 22.5MB
  - wslive ring 15.6MB
  - mailbox OpenPersistent ~13-15MB
  - only ~10.5MB under `handleDo`
- `handleDo`'s cumulative 250MB is allocation-site attribution:
  - 207MB is `wsrationale.Query`, which fills the bounded corpus LRU (out of scope, (7863)).
  - 26MB is transcript search going into wsauditstore `cacheSegment`/`readAuditCursor`.
- `stringslite.Clone` 62MB: 55.5MB is wsrationale `snapshotRawCommits`/`cloneStrings`, 3MB is wsdoc `detachTicketInfo`, 2MB is `panelDiffCache`.
- `io.ReadAll` 47MB: 46.8MB is wsdashboard `readCompanionLocalFile` (`companion_pack_store.go:272`).
- Regression guards for (7872):
  - `wsdo` `TestRunReleasesPerCallStateAfterCompletion` and `mcp` `TestDoCompletedCallReleasesPerCallState` use finalizer probes and a goroutine baseline.
  - A mutation check that leaked `opts` failed 8/8 probes.
  - Probe coverage is the per-call VM, host bridge and callback graph. It does not cover a standalone blob string or a code-keyed program cache.

**Hotspot 3: diagnosed. Load-proportional, no leak, no change.**
- `conv.loop` counts: canary #78=64, #79=79, #80=66; live pre-reload=64; post-reload +1min=67, +20min=76.
- `mailbox.wakeLoop` tracks `conv.loop` 1:1 (79/79, 76/76), with no orphan wakeLoop and no monotonic growth.
- `parkEligibleLocked` (`runner_park.go:820-845`) requires `proc==nil`. Children with live harness processes are never parked, by policy.
- The existing `park_race_regression_test.go:1153-1232` subtest already covers park -> `conv.loop` exit (`stopMailWatch`) -> `WatchParked` handoff. No gap was found, so no test was added.
- dirwatch kevent goroutines (154-265), `holderhub.deliver` (9-32) and `startWithNamespace.func4` (28-39) fluctuate with load.

**Verification (exit 0):**
- `go test -race ./internal/wslock/...` (56s)
- `-race -count=10 -run '^TestDarwin(SnapshotCache|Watcher|ScanWindow|DomainConstructors)' ./internal/wslock/`
- `go test -race ./internal/wsdo/...`
- anchored `-race` runs of both retention tests and the wsagent park tests
- `./internal/wstestutil ^Test(TestwaitRatchet|WindowsTestStaticGuards)$`, with no new baseline rows
- `go vet` on wslock/wsdo/mcp/wsagent; `GOOS=linux` and `GOOS=windows` builds of wslock

**Review:** full scope (lead decision 7948).
- Round 1: four large lenses (correctness, fit, test, performance) over `fd3f6f1d2e..b41ef29a61`. All were clean, with Minor findings only.
- Round 2: correctness:large over the repair range `b41ef29a61..6ffa4ad8c6`. Clean; all six Round 1 repairs closed. Its one Minor (comment wording) was fixed in `048993e27f`.
- Deferred Minors:
  - The idle cache keeps the last index (~100-300KB, bounded by the process count) by design, since no background goroutine is allowed.
  - The `snapshotCache()` nil fallback is redundant but harmless.
  - The `waiting` counter exists only for test observability.

**follow_ups** (for ticket drafting):
- Audit the wsauditstore `cacheSegment` bound (~37.5MB inuse).
- Check `wsdashboard.readCompanionLocalFile` retention (~47MB `io.ReadAll`, `companion_pack_store.go:272`).
- Look at whiteboard BoardDB decoded entries (~40MB via `queryEntriesLocked`).
- Out-of-scope note: about 207MB of `handleDo` cumulative allocation is wsrationale's bounded corpus LRU (4 entries / 256MiB, `rationale_cache.go:47`). That is allocation-site attribution, not a leak.
- Post-merge: compare Canary #80+ against #78/#79 on `SysctlKinfoProcSlice` share, RSS, HeapAlloc, goroutines, FDs, file_io/s and Row 63 <= 3.

---
title: "wsdashboard 테스트 기동 후 f.d.config 변경 데이터 레이스 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4b41e9fb8897409c
sage-review-completeness-reviewed: 4b41e9fb8897409c
completed: 2026-12-15
---

# Fix Post-Start f.d.config Data Race in wsdashboard Tests

## Background

`Daemon.config` (`agents-plugin-tool/internal/wsdashboard/daemon.go:431`) is designed to be immutable after startup (`startDaemonWithPricing` initializes `config: opts.Config` at `daemon_start.go:204` before any listener or background goroutine starts), so production callers read `d.config` without synchronization.

However, `startDaemonWithPricing` wraps its TCP listener in `servingListener` (`daemon_start.go:574-577, 646-655`) and starts `go d.server.Serve(serving)` (`daemon_start.go:606-611`). On `Serve`'s first `Accept()` call, `servingListener.Accept()` executes `l.once.Do(l.first)` (`daemon_start.go:652-655`), spawning `go d.reloadAgentGlobalConfig()` (`daemon_start.go:576`). That goroutine calls `d.loadLockProfiles()` (`companion_config.go:125`), which reads `d.config` and `d.config.Options` (`lock_history.go:146-147`) without a lock.

Tests that call `startPageFixture(t, ...)` (`pages_test.go:160-188` -> `startIndexedDaemon` at `index_test.go:475-496`) and then assign `f.d.config = &ConfigBackend{...}` on the test goroutine race with `go d.reloadAgentGlobalConfig()` under `go test -race ./internal/wsdashboard/...`.

### Verified Race Sites (11 sites across 6 test files, verified at `5ab32868197d`)

1. `agents-plugin-tool/internal/wsdashboard/companion_brain_activity_test.go`
   - `:254` in `TestCompanionBrainActivityRailSSEInitialHydrationLiveAndHandoffClear` (`:244`)
   - `:416` in `TestCompanionBrainActivityTracksMessengerLevelWithoutPuppeteer` (`:403`)
   - `:525` in `TestCompanionBrainActivityStaleUpdatesNeverResurrectAfterClearHandoffOrABA` (`:517`)
2. `agents-plugin-tool/internal/wsdashboard/companion_brain_mail_test.go`
   - `:90` in `TestCompanionBrainMailAndSubagentSSEWithoutLLM` (`:76`)
   - `:183` in `TestCompanionBrainMailViaNotifyAndMultiEntryFirstAppend` (`:177`)
3. `agents-plugin-tool/internal/wsdashboard/companion_brain_unread_test.go`
   - `:190` in `TestCompanionBrainUnreadRailSSE` (`:185`)
4. `agents-plugin-tool/internal/wsdashboard/companion_director_test.go`
   - `:502` in `TestCompanionDirectorPublishes` (`:492`)
   - `:585` in `TestCompanionDirectorNoOneShotChargesNothing` (`:574`)
   - `:707` in `TestCompanionDirector20ConsecutiveBoundedRotationZeroPollution` (`:689`)
5. `agents-plugin-tool/internal/wsdashboard/companion_puppeteer_test.go`
   - `:32` in `TestCompanionDirectorBrainPuppeteerBusAndTriggers` (`:18`)
6. `agents-plugin-tool/internal/wsdashboard/pages_routes_test.go`
   - `:444` in `TestCompactMessengerThemeFirstPaint` (`:441`, inside the `for _, value := range []string{"mint", "future", ""}` loop before `f.d.refreshCompanion()` at `:445`)

### Whole-Package Audit & Adjacent Post-Start Field Writes

- **Other `.config =` sites in `agents-plugin-tool/internal/wsdashboard/*_test.go`:** Every other `.config =` assignment in the package operates on an unstarted `&Daemon{}` fixture (`authFixture` at `localhost_auth_test.go:20`, `lockHistoryFixture` at `lock_history_test.go:23`, or `seedEditorialHost`), which starts no HTTP server or `reloadAgentGlobalConfig` goroutine. Zero additional `.config =` race sites exist.
- **Adjacent `f.d.director.*` post-start writes (safe — no race):**
  - `f.d.director.coalesceWindow` (`companion_brain_mail_test.go:91`, `companion_puppeteer_test.go:33`): read only at `companion_puppeteer.go:487` inside `directorEnqueueBrain` while holding `c.mu.Lock()`, which only runs after Brain session registration (`SetCompanionBrainReplyID`) and a hosted slot or Brain ring/idle event exist. Both tests assign it before `setCompanionConfig`, `openSSE`, `SetCompanionBrainReplyID`, and `OpenHostedSlot`.
  - `f.d.director.idleAfter` (`companion_puppeteer_test.go:34`): read only under `c.mu.Lock()` in `directorActivityLocked` (`companion_director.go:406`) and `directorBrainActivityLocked` (`companion_puppeteer.go:429`), neither of which is reached by any daemon startup goroutine before a stream/slot is active.
  - `f.d.director.now` (`companion_director_test.go:717`): read via `c.clock()` (`companion_director.go:233-238`) only by stream, focus, away, and hosted-slot hooks (`openStream`, `closeStream`, `directorObserveSnapshot`, `directorObserveRing`, `directorCall`, `companion_away.go`, `companion_lead_nudge.go`, `companion_puppeteer.go`). No daemon startup goroutine calls `c.clock()`, and `TestCompanionDirector20ConsecutiveBoundedRotationZeroPollution` assigns `f.d.director.now` (backed by its own `clockMu`) before `OpenHostedSlot` (`:723`) and `openStream` (`:728`).

## Decisions

- **Pure test-side fix (zero production code changes):** Keep `Daemon.config` immutable after `startDaemonWithPricing` and unsynchronized in production. Fix all 11 test sites by injecting `*ConfigBackend` at startup via `DaemonOptions.Config` (`daemon.go:111`).
- **10 single-assignment sites (`companion_brain_activity_test.go`, `companion_brain_mail_test.go`, `companion_brain_unread_test.go`, `companion_director_test.go`, `companion_puppeteer_test.go`):** Set `o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}` inside the `startPageFixture` `func(o *DaemonOptions)` option callback and remove the post-start `f.d.config = ...` assignment:
  ```go
  f := startPageFixture(t, func(o *DaemonOptions) {
  	o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
  })
  ```
- **`TestCompactMessengerThemeFirstPaint` (`pages_routes_test.go:441-447`):** Pass a single immutable `*ConfigBackend` via `o.Config` in `startPageFixture`, with `Options: wsconfig.Options{ConfigHome: t.TempDir()}` (isolating `loadLockProfiles` from host `~/.ws/` config) and a `LoadCompanion` callback reading an `atomic.Value` theme string; each loop iteration updates `theme.Store(value)` and calls `f.d.refreshCompanion()` instead of reassigning `f.d.config`:
  ```go
  var theme atomic.Value
  theme.Store("")
  f := startPageFixture(t, func(o *DaemonOptions) {
  	o.Config = &ConfigBackend{
  		Options: wsconfig.Options{ConfigHome: t.TempDir()},
  		LoadCompanion: func() (CompanionConfig, error) {
  			return CompanionConfig{MessengerTheme: theme.Load().(string)}, nil
  		},
  	}
  })
  for _, value := range []string{"mint", "future", ""} {
  	theme.Store(value)
  	if err := f.d.refreshCompanion(); err != nil {
  		t.Fatal(err)
  	}
  	...
  }
  ```

### Rejected Alternatives

- *Guarding `Daemon.config` with a `sync.RWMutex` or `atomic.Pointer` in production (`daemon.go`, `lock_history.go`, and all production `d.config` readers):* rejected because `Daemon.config` is intentionally immutable after `startDaemonWithPricing`, production never mutates it, and adding synchronization across dozens of production call sites to mask 11 invalid test mutations hides the invariant.
- *Synchronizing `servingListener.first` (`go d.reloadAgentGlobalConfig()`) before `startDaemonWithPricing` returns:* rejected because `TestCompactMessengerThemeFirstPaint` (`pages_routes_test.go:444`) mutates `f.d.config` across loop iterations after startup, and delaying startup acceptance for a test-only bug alters production startup behavior.
- *Reading an unsynchronized plain `string` local variable inside `TestCompactMessengerThemeFirstPaint`'s `LoadCompanion` closure:* rejected because `/config/changed` or background `refreshCompanion()` calls could invoke `LoadCompanion` off the test goroutine; `atomic.Value` keeps reads and writes race-free.

## Compatibility

- **Tier: T0 transparent (test-only).** Only `*_test.go` files in `agents-plugin-tool/internal/wsdashboard/` change. Zero changes to production binaries, wire protocols, MCP tools/arguments, on-disk stores, or config/resource manifests.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`): test-only change; no shipped text or downstream-boundary changes.
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`): preserve T0 test-only scope with zero production changes.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`): no production file I/O or hot-path changes.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`, `rule.unified-test-wait-criteria`):
  - Any modified or new test waits must follow the unified `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline` contract; introduce zero new `time.Sleep`, `time.After`, raw timers, or `internal/wstestutil/testdata/testwait-baseline/*.tsv` entries.
  - Leave existing baseline wait calls in `companion_brain_activity_test.go`, `companion_brain_mail_test.go`, `companion_director_test.go`, and `companion_puppeteer_test.go` intact so `TestTestwaitRatchet` stays green.
  - Keep tests OS/CI-portable (`TestWindowsTestStaticGuards` and `GOOS=windows go vet`).
- **Host-neutral verification (`(3909)=a`):** Never hardcode machine-local `exec.lock_profiles` names in verification or code, and configure `Options: wsconfig.Options{ConfigHome: t.TempDir()}` on every injected `ConfigBackend` so `loadLockProfiles` never reads host `~/.ws` configuration.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/companion_lead_nudge_test.go:532, 750`: injects `o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}` inside `startPageFixture(t, func(o *DaemonOptions) { ... })`.
- `agents-plugin-tool/internal/wsdashboard/companion_config_test.go:221-232`: dynamically drives `CompanionConfig.MessengerTheme` via a `LoadCompanion` closure across `d.refreshCompanion()` calls.
- `agents-plugin-tool/internal/wsdashboard/daemon.go:111` & `daemon_start.go:204`: `DaemonOptions.Config` initializes `Daemon.config` before listener startup.
- `agents-plugin-tool/internal/wsdashboard/pages_test.go:160-188` & `index_test.go:475-496`: `startPageFixture` forwards all `...func(*DaemonOptions)` options to `startIndexedDaemon` / `startDaemonWithPricing`.

## Prior Decisions

- 261212-feat-exec-hud-incremental-updates (2026-12-13, commit): "The wsdashboard race pair: a test writes f.d.config after start while the daemon_start.go:556 first-accept goroutine runs reloadAgentGlobalConfig -> loadLockProfiles (lock_history.go:146)." — bearing: supports
- 9fe67a7079 (2026-12-13, commit): "Home Mac T0 test-only race fix (Round 1 code-review-lite CLEAN 0/0/0) moving post-start f.d.config writes into pre-start DaemonOptions.Config closures." — bearing: supports
- 261210-feat-exec-locks-7d-history-and-retired-slot-fold (2026-12-10, Decisions): "when d.lockProfiles is nil (never loaded, or loadLockProfiles returned early on a parse error, lock_history.go:83-97), no remote host is retired" — bearing: constrains
- 6d8d8b3015 (2026-12-06, commit): "T0 additive JSON fields at companion_brain_route.go:39-68 and initial SSE at sse.go:749-767; existing events/calls retained, no persisted shape changed." — bearing: supports
- c2ed31f416 (2026-12-04, commit): "Compact frames need the daemon companion snapshot in sessionPageData; shell JSON receives messenger_theme through the struct tag." — bearing: constrains
- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-29, commit): "Implements Phase 3 of 261128-feat-ws-companion-puppeteer-and-full-lead-messenger: Lightweight Puppeteer Event Bus observing Brain directly via brainWatch" — bearing: supports
- 261123-bug-ws-audit-search-empty-budget-page (2026-11-23, Result): "-race: the audit-view browser tests pass the fixture through a new unexported DaemonOptions.auditRead test seam set before the daemon serves; -race reports no data race." — bearing: supports
- 261122-feat-ws-companion-director (2026-11-22, commit): "directorActive() is the first check in every hook: one in-memory config load, so off/rules modes build no digest, keep no watch state, arm no timer, and spawn nothing" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/companion_brain_activity_test.go, companion_brain_mail_test.go, companion_brain_unread_test.go, companion_director_test.go, companion_puppeteer_test.go, pages_routes_test.go |
| scope.surface | internal | none; test-only edits inside internal/wsdashboard/*_test.go with zero production code changes |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | 6 existing *_test.go files in agents-plugin-tool/internal/wsdashboard/ (11 race sites) |
| complexity.reuse_points | confirmed | DaemonOptions.Config (daemon.go:111) via startPageFixture (pages_test.go:160-188), matching companion_lead_nudge_test.go:532,750 and companion_config_test.go:221-232 |
| complexity.side_effect_risk | low | test-only changes isolated per test with ConfigHome: t.TempDir(); production Daemon.config initialization unchanged |
| risk.correctness | low | DaemonOptions.Config assigns d.config before servingListener starts; TestCompactMessengerThemeFirstPaint uses atomic.Value for LoadCompanion reads |
| risk.fit | low | follows established startPageFixture o.Config and LoadCompanion closure patterns already present in internal/wsdashboard |
| risk.test | moderate | 4 modified files carry frozen testwait-baseline rows in internal-wsdashboard-01.tsv and internal-wsdashboard-2612-01.tsv, and -race verification must pass without tripping TestTestwaitRatchet |
| risk.security_or_contract | low | T0 test-only change with zero wire, store, config manifest, or production binary changes |

## Phases

### Phase 1: Inject ConfigBackend via DaemonOptions.Config at startup in all 11 race sites

#### Goals

1. Move `f.d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}` into `startPageFixture(t, func(o *DaemonOptions) { o.Config = ... })` at all 10 single-assignment sites:
   - `companion_brain_activity_test.go` (`TestCompanionBrainActivityRailSSEInitialHydrationLiveAndHandoffClear`, `TestCompanionBrainActivityTracksMessengerLevelWithoutPuppeteer`, `TestCompanionBrainActivityStaleUpdatesNeverResurrectAfterClearHandoffOrABA`)
   - `companion_brain_mail_test.go` (`TestCompanionBrainMailAndSubagentSSEWithoutLLM`, `TestCompanionBrainMailViaNotifyAndMultiEntryFirstAppend`)
   - `companion_brain_unread_test.go` (`TestCompanionBrainUnreadRailSSE`)
   - `companion_director_test.go` (`TestCompanionDirectorPublishes`, `TestCompanionDirectorNoOneShotChargesNothing`, `TestCompanionDirector20ConsecutiveBoundedRotationZeroPollution`)
   - `companion_puppeteer_test.go` (`TestCompanionDirectorBrainPuppeteerBusAndTriggers`)
2. Update `TestCompactMessengerThemeFirstPaint` in `pages_routes_test.go` to inject a single `o.Config` via `startPageFixture` with `Options: wsconfig.Options{ConfigHome: t.TempDir()}` and an `atomic.Value`-backed `LoadCompanion` callback updated before each `f.d.refreshCompanion()` call.
3. Make zero changes to production `.go` files.

#### Verification

Run host-neutral verification from `agents-plugin-tool/` (no hardcoded machine-local `exec.lock_profiles` names):

```sh
cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'TestCompanion|TestCompactMessengerThemeFirstPaint' ./internal/wsdashboard/...
cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil
cd agents-plugin-tool && GOOS=windows go vet ./internal/wsdashboard/...
```

### Result (0424c980a6) - 2026-12-15

- Moved all 11 post-start `f.d.config` assignments into `startPageFixture` `o.Config` option callbacks (`ConfigHome: t.TempDir()`) across the 6 listed test files; the two `func(*DaemonOptions) {}` callbacks became `func(o *DaemonOptions)`.
- `TestCompactMessengerThemeFirstPaint` now injects one `ConfigBackend` whose `LoadCompanion` reads an `atomic.Value` theme updated before each `refreshCompanion()`.
- Zero production files and zero testwait-baseline rows changed (baseline rows are keyed by function/call, so line shifts are inert).
- Verification (all exit 0, no warnings): `go test -race -count=1 -run 'TestCompanion|TestCompactMessengerThemeFirstPaint' ./internal/wsdashboard/...` ok (200.5s); `go test -count=1 -short ./internal/wstestutil` ok; `GOOS=windows go vet ./internal/wsdashboard/...` clean.
- Review: code-review-lite CLEAN (0 findings).

---
summary: Frontend contract - TypeScript authoring, scheduling, bounded residency, lifecycle, gates
---

# Frontend Authoring & Runtime Contract

## 1. Scope & Ownership

This is the authoritative frontend authoring and runtime contract for:

- `agents-plugin-tool/frontend/`
- `agents-plugin-tool/internal/wsdashboard/assets/`
- `agents-plugin-tool/internal/wswhiteboard/assets/`
- `agents-plugin-tool/internal/wsdashboard/generated_assets.go`

Standalone `site/remote/` and Go-literal static viewers are outside this binding
unless explicitly added; the standalone build commands below describe delivery
only.

Read [dashboard-style.md](dashboard-style.md) for CSS tokens and visual design,
[live-ui-workflow.md](live-ui-workflow.md) for live-source swap and EMS,
[performance.md](performance.md) for native Go/daemon storage and I/O, and
[testing.md](testing.md) for test conventions.

## 2. Authoring, TypeScript & Module Boundaries

### TypeScript

Author new independent frontend modules and new pure frontend logic in
TypeScript (ESM, `strict: true`) under `agents-plugin-tool/frontend/src/`. They
compile into the git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`,
which the daemon embeds.

This rule does not migrate existing `.js` assets (the classic-script fragments
the dashboard and whiteboard concatenate, and their `vm` tests). Do not convert
one as a side effect; a conversion is its own change.

### Module layout

| Path | Role |
| --- | --- |
| `frontend/src/<name>.ts` | One entry per top-level non-test file; becomes `generated/<name>.mjs`. |
| `frontend/src/**/*.test.ts` | `node:test` unit tests, run on the `.ts` directly (Node type stripping). |
| `frontend/build.mjs` | esbuild bundle (ESM, es2022) of every entry. |
| `frontend/tsconfig.json`, `tsconfig.test.json` | `tsc` only; browser modules get no Node globals, tests do. esbuild strips types and reports none. |
| `internal/wsdashboard/assets/generated/` | Build output, git-ignored. Only `PLACEHOLDER` is tracked. |
| `internal/wsdashboard/generated_assets.go` | `generatedAsset(name)`: the dev root when dev assets are on, else the embedded copy. |

Shared bridge types live in `frontend/src/lib/`. Keep shared code in
subdirectories of `src/` so it is not mistaken for an entry. Spell relative imports with the `.ts` extension; the
tsconfig enables `erasableSyntaxOnly`, so no enums or parameter properties.

### Commands

Run from `agents-plugin-tool/frontend/`:

| Command | Does |
| --- | --- |
| `npm ci` | Install the pinned toolchain (esbuild, typescript, @types/node). |
| `npm run typecheck` | Typecheck browser modules and tests with their separate tsconfigs. |
| `npm test` | Run `node --test "src/**/*.test.ts" "../internal/wstestutil/js/testwait.test.cjs" "../internal/wstestutil/js/testwait.test.mjs" test-node-suites.test.mjs` (`test-node-suites.test.mjs` holds 7 runner unit tests). |
| `npm run test:node` | Run discovered `*.test.js` / `*.test.cjs` pure-Node suites under `internal/{wsdashboard,wswhiteboard}` (root + `testdata/`) via `test-node-suites.mjs`, enforcing orphan, stale-entry, and runtime vacuity guards without Chromium (`-- --list` runs the selection/orphan/stale audit once without executing suites). |
| `npm run verify` | Run `typecheck`, `test`, `test:node`, and `contract` (`internal/frontendcontract`) in order. CI and release run it. |
| `node build.mjs [--install]` | Build once; `--install` runs `npm ci` first unless a content stamp (package files, OS, CPU) matches. |
| `node build.mjs --watch` | Rebuild on save; with dev assets on, the next request serves it. |
| `node build.mjs --check` | Compile in memory, write nothing, never installs. |
| `node build.mjs --target=site` | Build the standalone remote-chat PWA into git-ignored `site/remote/app.mjs`. |
| `node build.mjs --target=site --check` | Check the standalone PWA compilation in memory without writing output. |

A full build takes tens of milliseconds.

### Build and no-Node delivery

Node is a build-time dependency only; the daemon and the shipped binary need
none. `go build` and `go test` never invoke Node, so the build must already
have run when a binary embeds modules:

- `scripts/dev.py` (`rerun daemon`) builds the frontend before either go build.
  With no `node` on PATH it warns, saying whether any generated module is present.
- `build-release-assets.sh` and the Windows smoke jobs build it before go build
  and assert the seed and companion stage modules exist and are non-empty.
- `ws-mcp-CI` builds it, runs `verify`, and sets `WS_REQUIRE_FRONTEND_BUILD=1`
  so the Go smoke test fails, instead of skipping, if a module is missing.
- A clean checkout that skips the build still compiles and passes `go test`:
  `PLACEHOLDER` keeps the embed valid and the build-dependent smoke test skips.
- When `frontend/build.mjs` is present, the launcher's local source-build repair
  runs the frontend build before `go build`. It stops, leaving any existing
  runtime files unchanged, if `node` is not on `PATH` or the frontend build
  fails or times out.

### Consuming a module

Read it with `generatedAsset("<name>.mjs")`. With dev assets on it reads only
the dev root: a module missing there is an error, with no embedded fallback.
Each call returns a fresh copy of the bytes; cache them. Serve it like other
lazy-loaded ES modules (content-hashed name, behind the access guard; see
`companion_vrm_asset.go`). Add a tracked Go test reading it through
`generatedAssetFrom` with a temp dev root (as `generated_assets_test.go` does),
so it does not depend on a build having run.

### Delivery prohibitions

Do not:

- Commit anything under `assets/generated/` except `PLACEHOLDER`.
- Add a runtime Node dependency, or load TypeScript in the browser.
- Name a ticket, commit, or this repository's layout in text a module emits to
  an agent; [shipped-surface-boundary.md](shipped-surface-boundary.md) governs that.

## 3. Enforced Single Read/Write Frame Scheduler Contract

The canonical order is **Read -> Compute -> Write**. This supersedes the old
reversed statement in `performance.md`.

Use one scheduler instance per document (`wsReadPhase` / `wsWritePhase`, typed
TS `LayoutScheduler` bridge); standalone whiteboard installs the same scheduler
with no immediate-execution fallback.

Read callbacks MUST be read-only: no DOM, style, or attribute writes, including
inserting measurement probes. Split probes into creation in a write phase,
measurement in the next frame's read phase, and cleanup in a write phase.
Write callbacks and raw scroll, pointer, and mutation listeners MUST NOT query
layout geometry, including `getBoundingClientRect`, `getComputedStyle`,
`scrollTop`, `clientHeight`, and `offsetHeight`. Listeners record intent and
queue scheduler work; compute uses the shared read snapshot.

Work queued by writes runs on the next frame. Jobs carry owner, key,
generation, and cancellation; coalesce by owner/key, reject stale generations,
and cancel on owner teardown. Bound draining by job count and frame budget so
recursive queuing cannot monopolize a frame. Raw capturing `scroll` listeners
and standalone `requestAnimationFrame` loops are prohibited outside designated
scheduler/rendering adapters.

## 4. DOM & Retention Ceilings (Preventing Long-Lived Accumulation)

Account per document for connected DOM, detached retained nodes, cached data
bytes, and active protection leases. Board, conversation, whiteboard history,
probes, and embedded frames share the residency ceiling; separate component
caps must not hide aggregate growth. Define finite measured ceilings in the
budget fixture and count embedded-document residency in the composite total.

Collapsed topics retain scalar rehydration state (`key`, `revision`, `height`,
`cursor`, `disclosureState`, `draftState`), never detached DOM trees in JS caches.
Moving nodes into `<template>` or `DocumentFragment` still counts as retention.

**Bidirectional rolling eviction (owner `(3743)=a`):** Whiteboard history
streams and conversation timelines, including unpinned and scrolled-up views,
evict off-screen items farthest from the reading anchor in either direction.
Preserve the reading anchor, scroll stability, and gap/cursor recovery.
Full-history search uses application search rather than mounting all historical
DOM.

**Bounded reasoned protection leases (owner `(3744)=a`):** Protect active
focus/IME, text selection, unsaved drafts, live asks, active terminals, and
docked views through explicit leases with lifecycle release events. Record the
owner and reason; release on completion, save, selection/focus end, undock, or
owner disposal as applicable. Never silently destroy active edits, IME,
selection, or asks. When protected residency fills the ceiling, pause automatic
expansion of new optional content and expose a manual load affordance.

**No O(N) threshold sweeps (owner `(3791)=a`):** Never check a residency,
list, or state ceiling (`count > cap`) by walking, re-measuring, or re-sorting
all N items or nodes on every frame, SSE event, or mutation. Maintain O(1)
counters, dirty keys, or bounded queues, perform bounded eviction only when
crossing a threshold, and keep paginated/Load More history updates append-only
with keyed patching (no O(N) full-list re-render).

## 5. Visibility, Activity Lifecycle & Opt-In Cosmetic Policy

**Hidden/closed/off-screen zero-work invariant:** Hidden documents, closed
drawers/overlays (including the tracker drawer and scenery overlay), and
off-screen/disposed components MUST cancel frames/timers, short-circuit scroll
work immediately, and suspend expensive observers and geometry synchronization.
Preserve semantic state and urgent notifications; resume visual work only when
active and visible.

**Opt-in cosmetic 3D companion policy (owners `(3741)=b`, `(3742)=b`):** The VRM
companion is opt-in cosmetic content. Visible low-FPS idle breathing and
scroll-time animation stay alive while opted-in and visible. Stop completely
when opted-out, hidden, or rail-invisible. Route scroll-velocity reads through
`wsReadPhase`; skip redundant character layout DOM reads when layout is clean.
Separate prompt semantic relay events from dirty-only geometry snapshots so
pure scroll does not re-serialize full context. This visible animation budget
is the explicit exception to otherwise frame-free settled screens.

## 6. Minimal Rendering & Interaction Preservation

Patch DOM by key; do not recreate unaffected subtrees. Share measurement
snapshots per frame/read pass and probe key, reusing `ResizeObserver`
`borderBoxSize` / `contentRect` instead of measuring again. Use CSS containment
where clipping is safe and `content-visibility` where useful: it skips painting,
NOT DOM node retention, and does not satisfy the residency ceiling.

Use compositor-only `transform` / `opacity` animation for DOM motion; keep
gradients, filters, and shadows static. Preserve drafts, IME, selection, asks,
focus, and reading anchors through updates, eviction, switches, and teardown.
Count DOM operations and forced layouts on frequent message/frame paths.

## 7. Mandatory Regression Gates

These are required acceptance gates, not claims that current runtime code or
test coverage satisfies them. Record missing or unrun coverage honestly under
`omitted:` as an explicit gap; never report it as a passing gate.

**Routine `develop` fast-verification-first policy (owner `(3807)=a`, 2026-12-13):**
For routine frontend changes targeting `develop` (where UI rollback/refresh is
cheap and live dogfooding supplies traces for visual/UX anomalies), prioritize
the fast quantitative gates (~2–5 min):

1. Frontend build (`node frontend/build.mjs --install`) and TypeScript + unit
   + Node-suite + contract gate (`npm run --prefix frontend verify`, which runs
   `typecheck`, `npm test` including
   `internal/wstestutil/js/testwait.test.{cjs,mjs}` and
   `test-node-suites.test.mjs` [7 tests], `npm run test:node` via
   `frontend/test-node-suites.mjs` with `WS_REQUIRE_FRONTEND_BUILD=1` forced so
   missing generated bundles fail globally, and `npm run contract` executing
   both `TestFrontendSourceContract*` and `TestJSTestwaitRatchet` in that
   order). Run `node frontend/build.mjs --install` first whenever
   `package.json`, `package-lock.json`, OS, or CPU changes `.ws-install-stamp`,
   so `npm ci` refreshes `node_modules` (otherwise `src/build.test.ts` reports
   `node_modules` out of sync).
2. Generated package asset parity (`python3 scripts/generate-package-assets.py`).
3. Static source contract gate. Step 1's `npm run --prefix frontend verify`
   already runs `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`, so do
   not rerun the whole package; when the change touches post-write reads or
   source parsing, run only the remaining tests
   (`go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract`).
4. Fast untagged Go tests (`go test` without `-tags browser`) and/or targeted
   fast unit/VM tests for the changed module.
5. Live-source visual peek/look gate ([live-ui-workflow.md](live-ui-workflow.md))
   for visual or interactive changes.

**Pure-Node dashboard & whiteboard suites (`npm run test:node`)**
`frontend/test-node-suites.mjs` discovers every regular `*.test.js` and
`*.test.cjs` file (so `*.browser.cjs` is ignored) directly inside
`internal/wsdashboard`, `internal/wswhiteboard`, and each package's
`testdata/` directory (snapshot at `66b6a5a25b`: 404 discovered — 393
dashboard [163 root + 230 `testdata/`] and 11 whiteboard [1 root + 10
`testdata/`]; 401 runnable). Future suites need no manual registration; add an
entry only for a reasoned `EXCLUDED` file or a standalone `TOP_LEVEL_SCRIPTS`
assert script. `wswhiteboard/testdata/status-badges.test.cjs` runs directly
with no `--test-name-pattern` filter.

- **Exclusions (`EXCLUDED`, 3 entries):**
  - `internal/wsdashboard/testdata/composer-bang.test.cjs` — browser-only: every test needs Playwright and Chromium.
  - `internal/wsdashboard/testdata/files-workspace-picker.test.cjs` — source fragment without entry points: `TestFilesExplorerInstances` embeds and runs it.
  - `internal/wswhiteboard/testdata/dogfood-browser.test.cjs` — browser-only: every test needs Playwright and Chromium.
- **Orphan, stale-entry, and runtime vacuity guards:** An independent recursive
  `walk()` scans both package trees without sharing `discover()`'s directory
  list, failing on any `*.test.js` / `*.test.cjs` orphan outside `<pkg>/` or
  `<pkg>/testdata/` (or non-regular file), empty runnable packages, stale or
  reason-less `EXCLUDED` entries, and stale `TOP_LEVEL_SCRIPTS` entries (19
  standalone top-level-assert scripts with no `node:test` calls). `-- --list`
  runs this audit once and prints each runnable path sorted and exactly once
  without executing suites. Vacuity is assessed from runtime per-file
  `node:test` `test:summary` counts and bare `test:pass` events (not `--list`
  or source text): files registering tests (including via aliases, loops, or
  required helpers) must not appear in `TOP_LEVEL_SCRIPTS`; files whose tests
  are all skipped or todo fail; bare files registering no tests fail unless in
  `TOP_LEVEL_SCRIPTS`; and selected files unreported on success fail.
- **Isolation & child environment:** Runs via `node:test`
  `run({ files, concurrency: true, isolation: "process" })` — one child process
  per file with each package as `cwd` (keep isolation on; top-level scripts
  rely on it). Strips `WS_PLAYWRIGHT_MODULE` and `WS_REQUIRE_FRONTEND_BUILD`
  case-insensitively and forces `WS_REQUIRE_FRONTEND_BUILD=1`, so mixed suites
  (such as `composer-usercmd-compact.test.cjs`) run only their VM cases without
  Chromium and missing generated bundles fail globally instead of skipping.
- **Precondition & budgets:** Run `node build.mjs --install` (from `frontend/`)
  first whenever `package.json`, `package-lock.json`, OS, or CPU changes
  `.ws-install-stamp` so `npm ci` refreshes `node_modules`. Loaded-Mac
  wall-clock caps: `npm run test:node` <= 60 s and `npm run verify` <= 240 s
  (measured 29 s / 111 s at `66b6a5a25b`).

**Static source contract:** A fail-closed Go test (`go test ./internal/frontendcontract/...`)
scans all three frontend trees in Section 1 without Node or Playwright. Reject
raw scroll-time geometry reads, read-phase DOM writes, and unsanctioned rAF
loops outside a shrinking symbol-level allowlist of designated adapters. No
file-wide exemptions; entries name their symbol, reason, and removal condition.
A `scroll-listener-read` row also covers geometry reads in same-file helpers
that the named function calls synchronously on the scroll path, so extracting a
helper needs no new row. `(top)` rows match only their exact site and never
cover helpers. Read-phase `.add(...)` on a provable `Set`/`WeakSet` and
`.replace(...)` on a provable string are not DOM writes. A receiver is
provable only when every write to its binding is a plain `=` or initializer
of that kind. Parameters and other unknown receivers stay writes.
Unclassifiable changed code fails closed. The gate lives in
`internal/frontendcontract` and runs from `npm run verify`.

**Shared JS/TS/Playwright wait helper & `TestJSTestwaitRatchet`:**
Every JS/TS/Playwright test uses the zero-dependency helper in
`internal/wstestutil/js/` (`testwait.cjs` CommonJS canonical implementation,
`testwait.mjs` ESM wrapper, `testwait.d.mts` strict TypeScript declarations;
unit tests `testwait.test.cjs` and `testwait.test.mjs` wired into
`frontend/package.json` `test` and `verify`):

- `waitBudgetMs(env?)`: `60_000` local / `180_000` CI / `WS_TEST_WAIT_TIMEOUT`
  override (supports Go durations such as `2m`, `90s`, `500ms` or positive
  integer ms; invalid or `<= 0` throws immediately). Matches Go `CI` truthiness
  (`CI` unset, `""`, `"0"`, or `"false"` case-insensitively -> local; any other
  non-empty -> CI).
- `suiteBudgetMs(env?)`: `240_000` (`4m`) local / `480_000` (`8m`) CI,
  overridden directly by `WS_TEST_WAIT_TIMEOUT` (for multi-minute
  whole-process acceptance or multi-cycle scenarios).
- `waitMode(env?)`: `'local' | 'ci' | 'override'`.
- `applyDefaultTimeouts(target, env?)`: sets `setDefaultTimeout` and
  `setDefaultNavigationTimeout` when present to `waitBudgetMs(env)`.
- `shortTimeoutMs(ms)`: requires `0 < ms <= 2000`, throwing otherwise (mirrors
  Go `ShortTimeout*` for intentional timeout-error tests).
- `waitUntil(condition, predicate, opts?)`: async causal poller using
  `waitBudgetMs()` with `30s` stall-progress diagnostic logs (`condition` string
  label; `predicate` returns boolean or `{ ok: boolean; detail?: string }`,
  sync or `Promise`).

**Automated static guard (`TestJSTestwaitRatchet`):** Lives in
`internal/frontendcontract` (pure-Go `goja` + `esbuild` AST parser), runs in
default Go CI and in `frontend`'s `npm run contract` / `npm run verify`:

- **Scan surface:** `frontend/src/**/*.test.ts`, `internal/**/*.test.{js,mjs,cjs}`,
  `internal/**/*.browser.cjs`, `internal/**/testdata/*.cjs`,
  `desktop/test/**/*.{cjs,js,mjs}`, `desktop/scripts/*.test.{js,cjs}` +
  `test-*.cjs` + `smoke-*.cjs` + `runtime-manifest-e2e.cjs`, `scripts/test-*.mjs`,
  and inline Playwright JS across all `internal/` and `cmd/` `*_browser_test.go`
  plus `internal/wswhiteboard/wref_appearance_test.go`.
- **Guarded timeout APIs & compliant forms:** `setDefaultTimeout`,
  `setDefaultNavigationTimeout`, Playwright action/locator/expect `{ timeout }`,
  `node:test` (`test`/`describe`/`it`) `{ timeout }`, and child-process
  `spawnSync`/`execFileSync`/`execSync`/`execFile`/`exec` `{ timeout }`. Allow
  **only** omitted/inherited defaults (omit per-test `{ timeout }` on in-memory
  `node:test` unit tests; pass `waitBudgetMs()` or `suiteBudgetMs()` on
  multi-process/OS integration tests) or sanctioned helpers (`waitBudgetMs`,
  `suiteBudgetMs`, `shortTimeoutMs`). Numeric literals of any size, local
  numeric constants (`const T = 5000`), and `CI ? A : B` ternaries are rejected.
- **Guarded fixed waits & exemptions:** Rejects `page.waitForTimeout(...)` and
  non-zero `setTimeout(..., >0)`. Exempts `vm.runInNewContext` / `vm.Script`
  CPU-loop safety `{ timeout }`, literal `0`-delay yields (`setTimeout(fn, 0)`),
  and object/class method declarations named `setTimeout` (fake clocks).
- **Escape hatches (matched against pre-esbuild raw source; empty reasons and
  unused markers fail the scan):**
  - `// testwait:allow-negative <reason>` with a shared named constant (never a
    numeric literal) for irreducible negative/quiescence waits on both
    `page.waitForTimeout(...)` and Node `setTimeout(..., >0)`.
  - `// testwait:allow <reason>` for real-timer-mechanism fixture tests (for
    example, `desktop/test/runtime-harness.test.cjs`).
- **Frozen legacy baseline:** `internal/frontendcontract/testdata/jstestwait-baseline.tsv`
  (zero stale-row tolerance; never add baseline rows for new code).

**Composite long-lived accumulation browser budget & targeted `-tags browser` policy:**
When exercising heavy history traversal, bidirectional scrolling, companion
opted-in and opted-out, scenery, a docked panel, and an A -> B -> A switch
together, gate connected DOM plateau, detached body DOM = 0 after settle,
pure-scroll forced layouts = 0 on `#bcol`, `#convo`, and every measured document
(outside the bounded scheduler read-pass allowance below), a layout duration
cap, and idle quiescence; require 0 cosmetic callbacks when hidden/opted-out and
a bounded visible opted-in budget, recording fixture sizes, settle interval,
numeric caps, and observed values so repeated traversal cannot conceal
accumulation behind a short trace.

The gate is `TestCompositeAccumulationBudgetBrowser`
(`internal/wsdashboard/composite_budget_browser_test.go`, driver
`testdata/composite-budget.browser.cjs`). Its frozen ceilings, fixture sizes,
settle interval, and calibration observations live in
`testdata/composite-budget.json`; they are never derived per run. Run it from
the module root through `ws/exec.locked` with `exclusive: true` (duration
ceilings must not be measured under shared-pool noise). If
`ws/config.get(key: "exec.lock_profiles")` lists a calibration host, pass
that profile. Otherwise omit `profile` and run locally:

```sh
WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright module dir> \
  go test -tags browser -count=1 -v -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard
```

A full run outlasts Go's 10-minute default test timeout, so always pass
`-timeout 25m` (see [testing.md](testing.md)).

Busy-host frame time ((4435)=a, (4436)=a): when the 1-minute load average
sampled around the opted-in idle window exceeds `cores *
measurement.busyLoadPerCore` (`0.5`, frozen), an `optedInFrameMsPerWindow`
breach that is the run's only failure becomes a `report.warnings` entry and a
`COMPOSITE-BUDGET WARN` line, re-logged as `busy-host caveat:`; `-v` keeps it
visible on a passing run. Quiet hosts (including Windows and unavailable load
averages) stay strict, and every other check fails regardless of load. The
report records `host.loadavg`, `optedIn.idle.load`, and `idle.rafMsPerFrame`.

`WS_REQUIRE_BROWSER_GATE=1` makes a missing Playwright module, missing
`node`, or `-short` a failure instead of a skip. On failure, the gate prints the
full observed report. The report carries the deployed identity: checkout
`HEAD`, dirty state, live source, and a sha256 for every served script and
stylesheet, so each trace location resolves to exact source.
`WS_COMPOSITE_CALIBRATE=1` prints the report without enforcing it, for
recalibration only, and the gate refuses it under
`WS_REQUIRE_BROWSER_GATE=1`. To recalibrate, fix every offender first, then
raise a ceiling only with its observed value and the reason recorded in
`calibration`. `WS_COMPOSITE_INJECT=forced-layout`, `dom-leak`, or
`detached-leak` injects a deliberate offender and must fail the gate.

The gate measures under these rules:

- **Settle:** a document is settled when, in every frame, flushing the frame
  scheduler leaves `wsLayoutScheduler.pending()` empty (no queued steps, no
  scheduled frame, no holds, no flush in progress), the residency ledger holds
  0 transition nodes, the cosmetic activity-lease owners hold no rAF or timer
  (the companion stage owners are exempt only while opted in and visible), and
  the mutation counter stays unchanged across `settleStablePolls` polls taken
  `settlePollMs` apart. The wait uses the testwait budget; the one negative
  window is `quiescenceWindowMs`.
- **Pure-scroll forced layouts:** each script-forced layout is attributed by
  its top stack frame. Served bundles are verbatim concatenations of source
  fragments, so the frame's line resolves to exactly one asset file or is
  unattributable. Non-ambient scheduler read-pass flushes may run at most
  `optedOutConvoSchedulerReadPassFlush` (`6`) times per trace on `#convo` under
  the `optedOut` profile (`(5995)=a`), at most `schedulerReadPassFlush` (`1`)
  time on `optedIn` `#convo` and every other surface, and at most
  `bcolSchedulerFlush` (`<= 1`) on `#bcol`, with at most one forced layout per
  flush (`schedulerMaxPerFlush <= 1`) on every surface. Following the board/rail
  scheduler migration, the `#bcol` ceilings are frozen at `boardRailForced=0`
  (`dashboard-board-gesture.js` including nested `flush`/`frame`,
  `dashboard-board-scroll.js`, and `wswhiteboard/assets/rail.js`),
  `bcolNonDeferredForced=0` (`wswhiteboard/assets/stream-navigation.js` history
  height, `wswhiteboard/assets/stream.js` `readyHeight`, and `about:srcdoc`
  card init), and `ambientRefitFlush=0` (flushes made solely of shell
  `wsdashboard/assets/rail.js` `botOver` refits; mixed flushes count toward the
  surface flush limit). On `#convo`, `convoScrollForced=0` forbids unscheduled
  forced layouts anywhere in `dashboard-convo-scroll.js`. Every other forced
  layout, including unattributable ones, is a hard `0`, and `maxLayoutMs` /
  `scrollLayoutMs` duration caps are unchanged.
- **DOM counters:** site isolation stays at the browser default and frame
  sandboxing is never weakened. After a full GC, the gate reads
  `Memory.getDOMCounters` from every renderer target (the page plus each
  out-of-process frame). It counts identical per-process tuples once.
- **Layout duration:** `maxLayoutMs` and `scrollLayoutMs` are one absolute
  ceiling on every host that runs the designated command.
  `calibration.host` records the calibration host (OS, CPU model, logical
  cores, Chromium version), and the report prints the current host next to
  it.
- **Data caches:** the report lists the droppable board topic cache and
  conversation-entry cache separately, with bytes, entries, peaks, and entry
  drops. The ledger evicts only under its cache-byte pressure, so a fixture
  below it records 0 drops. The non-droppable whiteboard row cache must stay
  bounded and flat across cycles; it is not required to evict.
- **A -> B -> A:** saved draft text comes back losslessly and the composer
  selection is restored. Live IME composition and live selection are checked
  only within one session (eviction-driven scrolling, hide/reveal).

The settled-transition 0 and the hard forced-layout 0 are never relaxed.

Under `(3807)=a`, running targeted
`go test -tags browser -run <specific>` checks (including this composite budget
or a specific browser bug repro) is **opt-in ONLY** when a ticket explicitly
verifies a quantitative runtime/protocol/budget contract or reproduces a
specific browser bug. Do **not** run unfiltered per-ticket
`go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard`
sweeps (45–60 min runtime, pre-existing env-broken baseline tests, heavy
shared exec-pool contention), never spend retry loops babysitting unrelated flaky
browser tests, and do not modify `scripts/ci-test-shard.sh` or
`ci_contract_test.go` shard contracts for routine frontend tickets.

## 8. Definition of Done for Frontend Changes

- Read this contract and the applicable linked manuals.
- Run the fast quantitative gates for routine `develop` changes:
  Section 7 steps 1–3.
- Run Section 7 step 4, including interaction tests; verify lifecycle teardown.
- Pass Section 7 step 5 for visual or interactive changes.
- Run opt-in targeted browser gates, including the composite budget, only under
  Section 7's opt-in conditions; never run unfiltered per-ticket `-tags browser`
  sweeps.
- Record commands, observed evidence, and any unrun broad/opt-in browser gates
  transparently under `omitted:` in the commit or handoff; never label an unrun
  gate as passed.

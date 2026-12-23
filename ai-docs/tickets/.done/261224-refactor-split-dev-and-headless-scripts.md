---
title: "scripts/ 대형 CLI·헤드리스 스크립트 3종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 5b (scripts)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4bbfd860872fe4cb
sage-review-design-reviewed: 4bbfd860872fe4cb
completed: 2026-12-24
---

# Split Oversized scripts/ CLI and Headless Scripts Under 30 KiB

## Background

Three developer/QA scripts under `scripts/` exceed 60 KiB and combine argument parsing, fixture/lifecycle setup, and scenario or orchestration logic in single files:

- `scripts/board-headless.mjs` (`78,989 B` / `1,235 L`)
- `scripts/webcard-headless.mjs` (`65,448 B` / `1,169 L`)
- `scripts/dev.py` (`64,326 B` / `1,304 L`)

Under Owner decisions `(6927)=a`, `(6928)=a`, and the 2026-12-24 04:34 KST overnight autonomy directive (Wave 1 parallel lane 5b of `261127-refactor-split-oversized-multi-responsibility-files`), split these 3 scripts mechanically into cohesive sibling modules, each `<= 30 KiB` (`30,720 B`), with zero behavior change.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change splits preserving all CLI flags, direct invocations (`dev.bat:2`, `ws-mcp-launcher.py:2599`, `history_unified_browser_test.go:129`, CI workflows), and test module contracts.
- `(6934)` Grounding technical correction: preserve the entry-level `scenarioHistory` orchestrator and its original self-reexecution path while extracting statement-complete helper units, rather than cutting its body at line 1000. That boundary falls inside `page.evaluate`; the complete function is 32,537 B, above the cap. Preserve other `import.meta.url` / `__file__` lookups relative to their original entry paths. This retains the entry-location constraint recorded by `9126ca830e`.
- **Exact split plans** (line ranges and byte counts reflect the pre-split source as evidence):
  1. `scripts/board-headless.mjs` (`78,989 B` / `1,235 L`) -> 4 files `<= 30 KiB` using the existing `scripts/board-headless/` directory:
     - Keep `scripts/board-headless.mjs` (`L1–429`, `25,249 B` before extracting movable helpers): preserve the CLI entry and exports, Playwright discovery behavior, entry-level `scenarioHistory` orchestrator/self-reexecution, and `SCENARIOS`/`main`; keep `async function serve(args) { ... }` verbatim in `scripts/board-headless.mjs` (preceding a `// --- page helpers` marker so `scripts/board-headless/serve.test.cjs:9-13` keeps passing with zero churn), and preserve all exports imported by `scripts/board-headless/history.mjs:4` and `scripts/board-headless/motion.mjs:1`.
     - Extract page helpers (`L430–712`, `17,858 B`) and cohesive helpers from `scenarioHistory` into three sibling `.mjs` files under `scripts/board-headless/`, keeping the entry as the fourth file. `scenarioHistory` spans `L713–1171` (`32,537 B`); the former `L1000/L1001` slice bisects `page.evaluate` and cannot be a module boundary. Keep its entry orchestrator and `fileURLToPath(import.meta.url)` self-reexecution (`L718`) in `scripts/board-headless.mjs`; retain `SCENARIOS`/`main` (`L1172–1235`, `3,345 B`) there. Pre-split spans are size evidence; use complete syntactic units, not literal mid-function cuts. `L1–429` plus `SCENARIOS`/`main` total `28,594 B`, leaving `2,126 B` before wiring under the 30 KiB cap; non-pinned helpers from `L1–429` may move into the same three extracted siblings, while retaining exported bindings and entry-relative lookup behavior.
  2. `scripts/webcard-headless.mjs` (`65,448 B` / `1,169 L`) -> 4 files `<= 21 KiB` (thin CLI entrypoint `scripts/webcard-headless.mjs` + sibling modules under `scripts/webcard-headless/`):
     - CLI/fixture server (`L1–250`, `14,217 B`).
     - Daemon/browser lifecycle (`L251–518`, `13,372 B`).
     - Scenarios part 1 (`L519–860`, `20,117 B`).
     - Scenarios part 2 + `main` (`L861–1169`, `17,742 B`); line 861 opens the sandbox scenario object.
  3. `scripts/dev.py` (`64,326 B` / `1,304 L`) -> 5 modules `<= 20 KiB` (entrypoint `scripts/dev.py` + helper modules under `scripts/dev_lib/`):
     - Constants/build (`L1–329`, `13,824 B`).
     - Windows out-of-job launcher and package seeding (`L330–619`, `14,809 B`).
     - Replacement/confirmation/rollback (`L620–757`, `6,272 B`).
     - Reload perf tracking (`L758–967`, `10,519 B`).
     - Daemon orchestration and CLI (`L968–1304`, `18,902 B`).
     - **Monkeypatch & dynamic-import compatibility:** `scripts/test_dev.py:13`, `scripts/test_dev_frontend.py:11`, and `agents-plugin-tool/internal/wsdashboard/dev_swap_test.go:424-451` (`spec_from_file_location("dev", ...)`) patch 33 top-level `dev.<attr>` bindings across 123 `mock.patch.object` calls, with additional nested `patch.multiple`/`patch.dict` targets (including `dev.os`, `dev.subprocess`, `dev.time`, `dev.shutil`, `dev.load_launcher`, etc.) directly on module `dev`. Extracted helpers MUST resolve patched bindings through the `dev` module (e.g., passing the live entry namespace/proxy explicitly). Do not require `sys.modules["dev"]`: direct CLI execution uses `__main__`, and `dev_swap_test.go:435-437` calls `exec_module(dev)` without registering it in `sys.modules`, and `scripts/dev.py` MUST ensure `Path(__file__).resolve().parent` is on `sys.path` before importing `dev_lib` so direct `python3 scripts/dev.py ...`, `dev.bat`, and `spec_from_file_location` all work identically on macOS and Windows. Preserve the original entry-relative `REPO` (`dev.py:55`) and `go-build-cache-prune.py` lookup (`dev.py:259`), webcard `HERE`/`REPO`/`TOOL` (`webcard-headless.mjs:57-59`), and `from __future__ import annotations` for Python 3.9 (`dev.py:32`).
- **Rejected alternative:** Copying `serve()` into `scripts/board-headless/` or importing `os`/`subprocess` directly inside `dev_lib/*` modules was rejected because the former breaks `serve.test.cjs` source slicing and the latter silently bypasses `unittest.mock.patch` targets on `dev.*`.

## Constraints

- **Compatibility:** `T0 transparent`; preserve Windows `dev.bat` and out-of-job launcher semantics verbatim.
- **Test contracts:** Keep `scripts/board-headless/serve.test.cjs` and `scripts/board-headless/split.test.mjs` green, plus all `scripts/test_dev*.py` monkeypatch tests and `dev_swap_test.go`.
- **Authority record:** Commit `5be2c6455fff` records the confirmed production-first Wave 1 scope `(6927)=a` and bounded package-lane decomposition `(6928)=a`; this ticket restates its full mechanical scope.
- **CI discovery fact:** `.github/workflows/ws-mcp-ci.yml:29-30` names `scripts/dev.py` and `scripts/test_dev*.py`, but currently has no `scripts/dev_lib/**` path filter. CI workflow edits remain outside this ticket.
- **Repository hygiene:** Do not edit `.gitattributes`; keep CLI entrypoints at their exact existing paths.
- **Required manuals** (read before editing covered paths):
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/internal/wsdashboard/dev_swap_test.go)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/wsdashboard/dev_swap_test.go)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/internal/wsdashboard/dev_swap_test.go)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/internal/wsdashboard/dev_swap_test.go)

## Prior Decisions

- 9028a22cbcecdbc74c60bbb4fbfb04798774ceb1 (2026-12-11, commit): "Use postponed annotations so supported typing syntax remains unchanged and dev.py --help works on macOS /usr/bin/python3 3.9." — bearing: constrains
- e6c6a022554317702772c127d420d87d79ccb93a (2026-11-17, commit): "move INIT and IN_PAGE verbatim, including their comments; retain the entry path and location-dependent code." — bearing: constrains
- 9126ca830e615cb2b7ac25cfd91d37252c5f911b (2026-11-17, commit): "Keep scenarioHistory and its import.meta.url self-reexecution in the entry, along with REPO, TOOL_DIR, openBoard and main; extend only the approved import/export scaffolding." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three original scripts become 13 files across board-headless, webcard-headless and dev_lib. |
| scope.surface | internal | Repo-local developer/QA CLI entries retain paths and flags; board-headless.mjs#L187 exports preserved. |
| scope.new_public_symbol | no | Existing script exports and dev module monkeypatch targets retained. |
| scope.new_type_contract | no | CLI, HTTP and test-module contracts remain unchanged. |
| scope.test_surface | existing | serve.test.cjs; split.test.mjs; test_dev.py; test_dev_frontend.py; dev_swap_test.go. |
| complexity.reuse_points | confirmed | Existing board-headless ESM siblings and dev.load_launcher seam. |
| complexity.side_effect_risk | moderate | dev.py launches/replaces daemon processes and preserves Windows out-of-job behavior; board-headless.mjs#L718 self-reexecutes. |
| risk.correctness | moderate | dev.py#L55 and #L259 depend on entry location; 33 patched top-level bindings must remain effective. |
| risk.fit | low | Existing scripts/board-headless modules demonstrate the same repository-local split pattern; entry locations preserved. |
| risk.test | moderate | Dynamic import and monkeypatch suites exist; split.test.mjs#L15-L52 reconstruction is opt-in. |
| risk.security_or_contract | moderate | dev_swap_test.go#L413-L451 covers live-source status authentication; process-launch and patched-binding contracts retained. |

## Phases

### Phase 1: Split board-headless.mjs, webcard-headless.mjs, and dev.py <= 30 KiB

Split `scripts/board-headless.mjs` (4 files keeping `serve()` verbatim, exports intact, and the `scenarioHistory` entry/self-reexecution path in the entry module; extract statement-complete helpers rather than slicing through the function), `scripts/webcard-headless.mjs` (4 files with siblings under `scripts/webcard-headless/`), and `scripts/dev.py` (5 modules with helpers under `scripts/dev_lib/` resolving patched bindings via the `dev` module and ensuring `scripts/` is on `sys.path`).

Deferred scope: no CLI flag, scenario behavior, Windows launcher, or CI workflow changes; other oversized files remain in sibling Wave 1 tickets referenced under `261127-refactor-split-oversized-multi-responsibility-files`.

Verification:
- `node --check scripts/board-headless.mjs && node --check scripts/webcard-headless.mjs && node scripts/webcard-headless.mjs --list`
- `node --test scripts/board-headless/serve.test.cjs scripts/board-headless/split.test.mjs`
- Run `node --check <file>` for every explicitly enumerated new or changed `.mjs` file, and `node scripts/board-headless.mjs` with no arguments: require the existing usage message and exit status 2, with no import/link errors. The entry statically imports history.mjs and motion.mjs (`:183-184`), validating their named imports before usage without starting a browser; `main()` is unconditional (`:1235`).
- `python3 -m unittest discover -s scripts -p 'test_dev*.py' -v`
- `python3 scripts/dev.py --help`; repeat with the supported Python 3.9 interpreter (`python3.9 scripts/dev.py --help` or the host's equivalent) and record its version. Count any `dev_lib/__init__.py` within the five-module budget rather than adding an uncounted sixth module.
- `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^Test(DevSwap|DevLiveSource|DaemonCurlDevSwap)')` (verify `>0` tests execute and pass, including `TestDevLiveSourceCLIStatusAuthentication`)
- Enumerate the 13 produced files explicitly (4 board-headless, 4 webcard-headless, 5 dev modules) and confirm each `wc -c <= 30,720 B`. Do not glob all existing `scripts/board-headless/*`: out-of-scope `history.mjs`, `motion.mjs`, and `overview-flow.mjs` already exceed that cap.
- `split.test.mjs` reconstruction is opt-in through `BOARD_SPLIT_BASELINE`; the unconfigured command above runs its other cases and skips that historical reconstruction. Preserve existing reconstruction semantics; do not claim it ran when skipped.

### Result (20455b4070) - 2026-12-24

- **Landed commits (`de03c5242109..20455b407014` on `impl/develop/groom-rare-guide`):**
  1. `90efcb3e8700` — `refactor(scripts): split board-headless.mjs into 4 modules <= 30 KiB`
     - `scripts/board-headless.mjs` (`29,011 B`): retains full top doc comment, `serve()` byte-for-byte verbatim (`5,051 B`) immediately before `// --- page helpers`, all 14 named exports (`Failure`, `assert`, `assertChanged`, `growFrame`, `log`, `openBoard`, `qa`, `scrollToMiddle`, `segments`, `sleep`, `trace`, `waitQuiet`, `HISTORY_PAGE`, `LOGIC_ONLY`), `REPO`/`TOOL_DIR`/`LOGIC_ONLY`/`BROWSERS`/`openBoard`/`SCENARIOS`/`main`, and entry-level `scenarioHistory` orchestrator with `fileURLToPath(import.meta.url)` self-reexecution.
     - `scripts/board-headless/helpers.mjs` (`13,288 B`): CLI arg parser, Playwright discovery, `run`/`topicCommands`/`seedSession`/`waitFor`, and page helpers (`waitQuiet`, `scrollToMiddle`, `growFrame`, `segments`, `assertChanged`, `trace`).
     - `scripts/board-headless/history-cards.mjs` (`18,077 B`): `HISTORY_PAGE`, `growEntry`, `runHistoryCards`, and `runPinnedSetup`.
     - `scripts/board-headless/history-navigation.mjs` (`19,891 B`): `arrivalChecks` and `runHistoryNavigation`.
  2. `c753e66d2421` — `refactor(scripts): split webcard-headless.mjs into 4 modules under 21 KiB`
     - `scripts/webcard-headless.mjs` (`16,941 B`): entry-relative `HERE`/`REPO`/`TOOL`, CLI options, fixture server (`STYLE`/`PAGES`/`startFixture`/`seedProject`), and `main()`.
     - `scripts/webcard-headless/lifecycle.mjs` (`14,609 B`): shared utilities, daemon lifecycle (`inst`/`killDaemon`/`build`/`startDaemon`/`stopDaemon`/`seedSession`/`beat`), Playwright launch, `makeContext`, and `openDev`.
     - `scripts/webcard-headless/scenarios-core.mjs` (`20,013 B`): first 10 scenarios verbatim in order.
     - `scripts/webcard-headless/scenarios-advanced.mjs` (`15,048 B`): remaining 6 scenarios verbatim in order.
  3. `20455b407014` — `refactor(scripts): split dev.py into 5 modules under 20 KiB`
     - `scripts/dev.py` (`18,754 B`): `from __future__ import annotations`, `sys.path` insertion for `scripts/`, `_ModuleProxy(globals())` (`_DEV`) with no `sys.modules["dev"]` dependency, per-load `_WindowsLaunchJob`/`PerfWatch` subclasses, top-level imports/constants/exceptions, exact forwarding wrappers, `rerun_daemon`, `live_source_request`, `live_source`, and `main`.
     - `scripts/dev_lib/build.py` (`10,384 B`), `scripts/dev_lib/launch.py` (`15,111 B`), `scripts/dev_lib/rollback.py` (`18,688 B`), `scripts/dev_lib/perf.py` (`9,600 B`): PEP 420 namespace package (no `dev_lib/__init__.py`, strictly 5 modules total), all resolving patched bindings through `dev.<attr>` / `self._dev.<attr>` and resolving `go-build-cache-prune.py` via `dev.Path(dev.__file__)`.
- **Verification:**
  - Explicit 13-file byte check (`wc -c`): all 13 files `<= 30,720 B` (board-headless max `29,011 B`, webcard-headless max `20,013 B`, dev max `18,754 B`); `scripts/dev_lib/` has only the 4 helper modules (no `__init__.py`).
  - `node --check` on all 8 `.mjs` files: pass.
  - `node scripts/webcard-headless.mjs --list`: pass (exit 0, 16 scenarios byte-identical to pre-split).
  - `node scripts/board-headless.mjs` (no args): exit 2 with usage message and zero import/link errors (validates static `history.mjs` and `motion.mjs` imports).
  - `serve()` slice byte-for-byte parity vs base HEAD `de03c5242109`: pass (`5,051 B` identical).
  - `node --test scripts/board-headless/split.test.mjs`: 4 pass, 0 fail, 1 skipped (opt-in `BOARD_SPLIT_BASELINE`).
  - `node --test scripts/board-headless/serve.test.cjs`: pre-existing base-HEAD (`de03c5242109`) failure introduced in `c6c05821f6ef` (`board-headless serve: scratchEnv is not defined`, 0/5 pass), reproduced identically before and after the split with zero extraction/parse regressions; left untouched per lead ruling option (a).
  - `python3 scripts/dev.py --help` (`Python 3.15.2`) and `/usr/bin/python3 scripts/dev.py --help` (`Python 3.9.6`): pass (exit 0).
  - `python3 -B -m unittest discover -s scripts -p 'test_dev*.py' -v`: 89 pass, 0 fail, 2 skipped (Windows-only).
  - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^Test(DevSwap|DevLiveSource|DaemonCurlDevSwap)' -v)`: 10/10 pass including `TestDevLiveSourceCLIStatusAuthentication`.
  - Live Home Mac daemon was never restarted, swapped, killed, or toggled; `.github/workflows/ws-mcp-ci.yml` untouched.
- **Review:** `full` (4 uncapped `:large` read-only lenses over `de03c5242109..20455b407014`): `correctness` clean, `fit` clean (2 minor noted), `test` clean, `performance` clean; authenticated read-only `ws/review.receipt` entries recorded.
- **Decisions:**
  - Kept `scripts/board-headless/serve.test.cjs` untouched per lead ruling option (a), verifying byte-exact `5,051 B` `serve()` parity and documenting the pre-existing `c6c05821f6ef` VM fixture breakage for follow-up.
  - Used PEP 420 namespace package `scripts/dev_lib/` (no `__init__.py`) to stay strictly within the 5-module budget, and `_ModuleProxy(globals())` so `spec_from_file_location` without `sys.modules["dev"]` preserves all `dev.*` monkeypatch seams.

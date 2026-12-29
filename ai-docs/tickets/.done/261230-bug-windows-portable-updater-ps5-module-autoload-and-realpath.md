---
title: Windows 포터블 업데이터 PS5.1 명시적 모듈 임포트 하드닝 및 8.3 단축 경로 realpath 수정
sage-review-design: completed
sage-review-completeness: completed
related:
  261228-bug-windows-portable-auto-updater-launch-and-swap-safety: completed two-stage portable updater predecessor
sage-review-design-reviewed: 1d03cd47b5348c25
sage-review-completeness-reviewed: 1d03cd47b5348c25
promoted: 2026-12-30
completed: 2026-12-30
---

# Windows Portable Updater PS5.1 Explicit Module Import Hardening and 8.3 Realpath Fix

## Background

Home Main reported four Windows desktop portable-updater test failures in the `v0.57.2` release CI run `52625657268` (`desktop tests (windows-latest)` job `162851366992`). Its explore:xlarge audit `id:defensehangnailaflutteratonable` and controlled ThinkPad native Windows reproduction `id:giddilyunabashedguacamoletasty` used `release/0.57.2 @ 4b341d7412b2`. That hash identifies the checkout used for reproduction, not a repro-log commit; its subject is release notes. The two-stage updater landed after `v0.57.1` in `fc964a2b14bc`. The lead confirmed that runtime observations below are relayed peer reports without durable logs available in this session; native Windows verification is required during implementation.

1. **Reported PowerShell 5.1 cold module-cache Bootstrap timeout (Failures #1–#3, approximately 49–55 seconds):** Home Main attributed these failures to implicit module scanning with a cold `PSModuleAnalysisCachePath` and a large `PSModulePath` on Windows Server 2025 CI runners. The checkout has no explicit imports or autoload preference in `agents-plugin-tool/desktop/electron/portable-swap.ps1`; `ConvertFrom-Json`, `ConvertTo-Json`, and `Start-Process` are used at script entry and Bootstrap (`#L10-L32`, `#L56-L65`). The 30-second Bootstrap limit is defined in `agents-plugin-tool/desktop/electron/portable-handoff.cjs#L22-L25` and passed at `#L118-L121`; `agents-plugin-tool/desktop/electron/portable-process.cjs#L33-L55` enforces the supplied `limitMs`. Runtime scanning duration and host module inventory remain reported observations.
2. **Reported 8.3 short-path realpath mismatch (Failure #4, 101 milliseconds):** Home Main reported deterministic reproduction under an 8.3 `TMP`/`TEMP` alias. The checkout's `agents-plugin-tool/desktop/test/shell-updater.test.cjs#L21-L25` uses non-native `fs.realpathSync`, while production `agents-plugin-tool/desktop/electron/portable-ownership.cjs#L175-L177` uses `fs.promises.realpath`. Commit `45adf1c21682` previously changed the comparable `update-portable.test.cjs` expectations to native canonicalization for the same RUNNER~1 class of failure. The reported timing and reproduction rate are not newly verified here.

## Decisions

- **Compatibility Tier: T0.** Internal script-local PowerShell 5.1 module loading hardening and desktop test fixes only; zero changes to HTTP/IPC/CLI APIs, update manifests/feeds, signing flows, config keys, or durable stores.
- **Script-local explicit module imports in `portable-swap.ps1`:** In `agents-plugin-tool/desktop/electron/portable-swap.ps1#L10-L19`, set `$PSModuleAutoLoadingPreference = 'None'` and explicitly `Import-Module` by absolute path `$PSHOME\Modules\<name>\<name>.psd1` (without calling `Join-Path` before the modules are imported) for `Microsoft.PowerShell.Utility` and `Microsoft.PowerShell.Management`. Inside the Apply phase's Crashpad holder check only, explicitly guard-import `CimCmdlets` by absolute `$PSHOME\Modules\CimCmdlets\CimCmdlets.psd1` (or equivalent guarded absolute path) while preserving conservative unknown-holder blocking whenever `CimCmdlets` import or CIM inspection fails. This protects Bootstrap, Apply, and Recover without introducing environment mutation.
- **Rejected: JS-side `PSModulePath` pinning in `electron/portable-process.cjs`.** Home Main reports that PowerShell 5.1 re-inserts AllUsers and CurrentUser module roots on startup. Mutating `PSModulePath` would change the environment inherited by the relaunched desktop application (`portable-swap.ps1#L442-L451`), would not protect standalone `recover.cmd` (`portable-handoff.cjs#L29-L35`), and conflicts with the exact Bootstrap environment assertion in `agents-plugin-tool/desktop/test/update-portable.test.cjs#L159-L170`.
- **Rejected: Weakening or raising the 30-second Bootstrap timeout.** Keeping the existing strict timeout protects real users from genuinely stuck updaters; removing implicit module-scan overhead addresses the reported cause.
- **Native realpath in `shell-updater.test.cjs`:** Replace `fs.realpathSync` with `fs.realpathSync.native` at `agents-plugin-tool/desktop/test/shell-updater.test.cjs#L21-L25` to match production `fs.promises.realpath`.
- **Cold-cache + extra module root regression coverage:** Extend `agents-plugin-tool/desktop/test/portable-windows.test.cjs` with native Windows regression coverage using an isolated cold `PSModuleAnalysisCachePath` and an extra disposable module root on `PSModulePath`, verifying that every caller-supplied entry and the disposable extra root survive success and rollback relaunches while allowing PowerShell startup additions without updater-side environment rewrites and that `ready`, `commit`, `cancel`, success/rollback relaunch, recovery, and holder checks pass under strict timeouts. The existing `world()` already supplies an isolated module-cache path (`#L130-L164`); reuse that harness rather than treating cache isolation as absent.

- **(10532) [technical, auto-confirmed from design review] — Cover the test harness's own PowerShell entry points within the existing three-file scope.** Harden `STOP`, `HOLD`, and the crashpad AST harness in `portable-windows.test.cjs` against implicit cold-cache module scans. Observe relaunch `PSModulePath` with a temporary wrapper generated inside that test file over extending `test/fixtures/portable-app.cjs`; the fixture currently reports no environment field (`#L69-L81`), and the wrapper preserves the confirmed three-file boundary. Rejected: relying on production to warm the test cache or widening fixture scope without a demonstrated break.
- **(10533) [technical, auto-confirmed from design review] — Keep the guarded CIM check self-contained for its existing AST test.** Construct its absolute module path inside `Test-ExpectedCrashpad`, retain the unqualified `Get-CimInstance` call so the existing function mock applies, and use built-in `Get-Module` when checking loaded modules. Rejected: dependencies on script-top variables absent from the AST harness, qualified calls bypassing its mock, or discovery through `Get-Command` without `-ListImported` that could scan module roots.
- **(10534) [technical, auto-confirmed from design and completeness reviews] — Make existing verification obligations explicit.** Require all listed applicable runs to pass; record baseline reproduction or non-reproduction and available diagnostics without treating a post-change pass alone as proof of the reported CI latency. Exercise CIM import failure and query failure with conservative holder refusal, and verify entry-import failure signals before any file moves. This makes the existing timeout, failure visibility, and holder-safety constraints checkable.

- **(10531) [policy, confirmed by lead] — Preserve caller entries while allowing PowerShell startup additions.** All caller-supplied `PSModulePath` entries and the disposable extra root must survive success and rollback relaunches; the updater never rewrites the variable. Verify actual normalization on native Windows. Rejected: literal string equality across PowerShell startup, which conflicts with the reported addition of standard module roots.

## Constraints

- **Bounded 3-file scope:** Keep edits strictly within `agents-plugin-tool/desktop/electron/portable-swap.ps1`, `agents-plugin-tool/desktop/test/shell-updater.test.cjs`, and `agents-plugin-tool/desktop/test/portable-windows.test.cjs` unless verification proves another desktop test fixture breaks. Preserve the Bootstrap limit in `electron/portable-handoff.cjs#L22` and its enforcement in `electron/portable-process.cjs#L33-L55`; do not mutate `PSModulePath` from JS.
- **No cmdlets before explicit imports:** Because `$PSModuleAutoLoadingPreference = 'None'` disables implicit module loading immediately, construct the `$PSHOME\Modules\...` paths using PowerShell string / .NET operations (never `Join-Path`) before importing `Microsoft.PowerShell.Management` and `Microsoft.PowerShell.Utility`. The current helper uses `[IO.Path]::Combine`, not `Join-Path`.
- **Conservative unknown-holder safety:** Guarded `CimCmdlets` import inside Apply's Crashpad holder check must preserve existing conservative unknown-holder blocking if `CimCmdlets` is unavailable or fails to query holders. `Test-ExpectedCrashpad` defaults to false and catches inspection failures (`portable-swap.ps1#L186-L204`); unrecognized holders are refused by `portable-handoff.cjs#L139-L142`.
- **Preserve caller `PSModulePath` across relaunch (10531):** Every caller-supplied entry and the disposable extra module root must survive success and rollback relaunches. PowerShell 5.1 startup additions are allowed; the updater must never rewrite `PSModulePath`. Verify actual startup normalization on native Windows rather than requiring exact string equality.
- **Host execution discipline:** Obey `rule.no-windowed-electron-on-home-mac`. Run native Windows PowerShell and desktop test verification on the ThinkPad Windows host (following the ThinkPad slot request/grant/release protocol and cleaning temporary directories).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 549342300e6b (2026-12-29, commit): "Move-Owned now throws before Add-Journal when the source does not exist." — bearing: constrains
- 0ffa4df64291 (2026-12-29, commit): "Keep one in-memory session failure distinct from durable sweep incidents." — bearing: constrains
- 1431535cf324 (2026-12-28, commit): "PSModuleAnalysisCachePath now points below the test base, outside the install." — bearing: supports
- 8d1e6e2dd1cb (2026-12-28, commit): "Constraints: T0 repair of the existing ZIP updater; Windows PowerShell 5.1; no new executable;" — bearing: constrains
- 45adf1c21682 (2026-12-02, commit): "Production installPortable resolves target and selected data through fs.promises.realpath, which expands the Windows runner's 8.3 temp path." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits portable-swap.ps1 and two existing desktop test files. |
| scope.surface | internal | Script-local imports and test canonicalization; Decisions preserves all APIs, manifests and stores. |
| scope.new_public_symbol | no | Phase 1 adds no exported JS symbol or caller-visible command. |
| scope.new_type_contract | no | Decisions preserves handoff records, update feeds and schemas; portable-handoff.cjs#L108-L129 remains outside implementation scope. |
| scope.test_surface | existing | desktop/test/shell-updater.test.cjs#L21-L25; desktop/test/portable-windows.test.cjs#L130-L164 and #L260-L313, under agents-plugin-tool/. |
| complexity.reuse_points | confirmed | world() and run/hold/recover/prepare/commit helpers at agents-plugin-tool/desktop/test/portable-windows.test.cjs#L130-L242; Test-ExpectedCrashpad at portable-swap.ps1#L186-L204. |
| complexity.side_effect_risk | moderate | Disabling autoload affects Bootstrap, Apply and Recover; portable-swap.ps1#L19-L32, #L56-L65, #L163-L204, #L442-L501. |
| risk.correctness | moderate | Explicit imports must cover every used cmdlet while preserving unknown-holder refusal and rollback; Phase 1.1 and Constraints. |
| risk.fit | low | Bounded three-file repair retains the existing updater and native realpath precedent 45adf1c21682; no replacement or new interface. |
| risk.test | moderate | PowerShell 5.1 and 8.3 alias checks require native Windows; portable-windows.test.cjs#L19 skips those cases elsewhere. |
| risk.security_or_contract | moderate | Import failure must keep unknown holders blocked; portable-swap.ps1#L186-L204 and portable-handoff.cjs#L139-L142; environment preservation is an explicit constraint. |

## Phases

### Phase 1: Script-local PS5.1 explicit module imports, 8.3 realpath fix, and Windows cold-cache regression tests

1. **Harden `agents-plugin-tool/desktop/electron/portable-swap.ps1`:**
   - Set `$PSModuleAutoLoadingPreference = 'None'` near script entry (before any module-provided cmdlet call).
   - Explicitly import `Microsoft.PowerShell.Management` and `Microsoft.PowerShell.Utility` from their absolute `$PSHOME\Modules\<name>\<name>.psd1` paths using string/.NET path construction (no `Join-Path` before import).
   - Audit every cmdlet across Bootstrap, Apply, and Recover to confirm coverage by those explicit imports, built-in Core commands, or .NET calls, with `CimCmdlets` explicitly guard-imported only inside Apply's Crashpad holder check while preserving conservative unknown-holder blocking on failure. Existing calls include JSON conversion (`#L19-L23`, `#L235-L249`), `Start-Process` (`#L60`), `Get-Item` (`#L99`), `Add-Type` (`#L167`), pipeline filtering/selection (`#L216-L226`), `Sort-Object` (`#L299`), and `Write-Output` (`#L368-L393`); `Get-CimInstance` is at `#L194`.
2. **Fix 8.3 short-path realpath in `agents-plugin-tool/desktop/test/shell-updater.test.cjs`:**
   - Replace `fs.realpathSync` with `fs.realpathSync.native` at the fixture helper (`#L21-L25`).
3. **Add native Windows cold-cache regression tests in `agents-plugin-tool/desktop/test/portable-windows.test.cjs`:**
   - Reuse `world()` and its existing isolated cache (`#L130-L164`), extending coverage with an extra disposable module root on `PSModulePath` and confirmation that all caller entries and the disposable extra root survive success and rollback relaunches. Allow PowerShell startup additions, verify actual normalization natively, and assert no updater-side rewrite rather than exact string equality (10531). Exercise ready, commit, cancel, success/rollback relaunch, recovery, and holder checks while keeping existing strict timeouts intact.
   - Existing coverage anchors: holder predicate `#L260-L313`; success `#L316-L344`; quit/cancel/give-up `#L346-L397`; blocker refusal `#L399-L421`; rollback `#L423-L460`; recovery `#L464-L499`. The holder predicate test extracts only `Test-ExpectedCrashpad` via AST and mocks `Get-CimInstance` (`#L283-L309`); `holdReady()` also depends on the ready-publication anchor (`#L252-L258`).

   - Harden the test file's own PowerShell scripts: `STOP` (`#L90-L113`) calls `Get-CimInstance` during teardown; `HOLD` (`#L78-L83`) calls `Start-Sleep`; the AST harness (`#L283-L309`) uses JSON cmdlets. Use explicit absolute imports with implicit autoload disabled, or module-free .NET equivalents for polling, so none depends on production warming the isolated cache. Keep their teardown/failure signals intact.
   - Generate a temporary relaunch wrapper within `portable-windows.test.cjs` to observe the inherited environment alongside the existing fixture. Do not require a new field in `test/fixtures/portable-app.cjs`; its current report at `#L69-L81` omits `PSModulePath`.
4. **Verification:**
   - Run the desktop test suite on Mac/Linux from `agents-plugin-tool/desktop/` with `npm test` (`package.json#L9`), including `shell-updater.test.cjs`, `update-portable.test.cjs`, and other non-Windows desktop tests. Record native-Windows skips explicitly.
   - Run native Windows verification on ThinkPad with `node --test test/shell-updater.test.cjs test/portable-windows.test.cjs test/update-portable.test.cjs`, including the shell-updater file under an 8.3 `TMP`/`TEMP` alias and the new cold-cache + extra module root regression. Verify module availability and absolute imports on PowerShell 5.1; preserve production timeouts.
   - Record the exact tested commit, commands, results, environment-isolation checks, and cleanup. Re-test the peer-reported failures; promotion itself does not certify the reported runtime timings or host module-path behavior.

   - Completion requires all listed applicable runs to pass; only the declared native-Windows cases may skip on Mac/Linux. Record whether the peer scenarios reproduce before the change and after it under the same native setup. If they do not reproduce, record that limitation and the achieved regression coverage without claiming the reported CI timing is reproduced or proven fixed.
   - Explicitly exercise `CimCmdlets` import failure and CIM query failure: an unknown holder stays blocked and is surfaced by the existing refusal. Check entry-import failure separately: Bootstrap must fail before file moves with stderr/nonzero status, and Recover must surface the error before its existing pause. Record that an early import failure precedes helper-log initialization; do not add a new logging or protocol contract.
   - Keep new guards bounded and local. The guarded CIM failure may refuse an update while a Crashpad holder remains; it must never exempt an unknown holder or log its command line. Existing Bootstrap failure cancellation may retain work when no helper identity can be established (`portable-handoff.cjs#L66-L91`, `#L118-L123`).

### Result (350569bc04) - 2026-12-30

Bootstrap, Apply and Recover now disable module autoloading before loading Utility and Management from absolute inbox manifests. Utility supplies JSON conversion, Add-Type, Select-Object, Sort-Object, Write-Output and Start-Sleep. Management supplies Start-Process and Get-Item. Core provides module commands and pipeline filtering. Only pre-commit Crashpad inspection imports CimCmdlets. The predicate caches a negative result on either import or query failure and never logs the command line. The 30-second Bootstrap limit and production environment handling are unchanged. The shell test now uses native realpath to match the updater. T0 against v0.57.1 with no new compatibility ledger row.

**Windows verification.** From `agents-plugin-tool/desktop`, ran `node --test test/shell-updater.test.cjs test/portable-windows.test.cjs test/update-portable.test.cjs` on Windows PowerShell 5.1.26100.10248 and Node v24.15.0. Transferred `COPYFILE_DISABLE=1 git archive` tar files with scp, checked `git get-tar-commit-id` before extraction and read native `$LASTEXITCODE` directly. Each run used an isolated profile, a cold module cache, an additional caller module directory and the `LONGNA~1` alias for TMP and TEMP. The one skip on each Windows run requires macOS bundle symlinks.

The baseline (`exec_umpire-plating-pacifier`) reproduced the 8.3 shell log assertion. All 12 baseline native Windows tests passed, so this host did not reproduce the reported CI Bootstrap delay. The durations below cover entire tests. Bootstrap latency was not measured separately. The initial partial archive omitted desktop scripts and was replaced with a full desktop archive before collecting these results. At `32d7480596b4250f2fbfec2c3ee974554e8c1f89`, 12 teardown hooks failed because the CimCmdlets initializer calls Set-Alias. The shared test setup now imports Utility before STOP, HOLD and the AST harness run.

```text
base oid=86ce7126dfaf983826d11382a3a2cd8957463c5c
✔ native Windows: two updates in a row replace only owned files, and only the confirmed one gives up its backup (24441.959ms)
✖ a portable helper that never answers keeps the app open with a fixed reason (89.8516ms)
✔ native Windows: the app exits, only owned files are swapped, and recovery restores them (10434.7628ms)
✔ native Windows: a new version that fails at once is rolled back and the old one starts (7077.0974ms)
ℹ pass 66
ℹ fail 1
ℹ skipped 1
✖ failing tests:
✖ a portable helper that never answers keeps the app open with a fixed reason (89.8516ms)
  AssertionError [ERR_ASSERTION]: the log has the raw problem and the kept folder
END base exit=1
```

The final run (`exec_playable-satchel-clubbing`) passed all applicable tests, including ready, commit, cancellation, rollback, holder refusal and interrupted recovery. The temporary Node preload observed all five caller roots on both success and rollback, including the test's disposable root. The observed root count stayed at five in this setup. Import failure precedes helper logging and leaves the cancelled work directory when no helper identity is available. Recover surfaced the same error before its pause.

```text
import OK C:\Windows\System32\WindowsPowerShell\v1.0\Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1
import OK C:\Windows\System32\WindowsPowerShell\v1.0\Modules\Microsoft.PowerShell.Management\Microsoft.PowerShell.Management.psd1
import OK C:\Windows\System32\WindowsPowerShell\v1.0\Modules\CimCmdlets\CimCmdlets.psd1
candidate oid=350569bc0449b49130fa42c35c409ffc7a17a1ed
8.3 TEMP leaf=LONGNA~1
✔ native Windows: only the authenticated direct crashpad holder is expected before commit (889.8943ms)
✔ native Windows: entry import failure surfaces in Bootstrap and recover.cmd before any moves (16821.9479ms)
ℹ Bootstrap exit 1, import error on Bootstrap and Recover stderr, no moves or helper.log
✔ native Windows: CIM import failure keeps an unknown holder blocked (12730.6564ms)
✔ native Windows: CIM query failure keeps an unknown holder blocked (12756.3773ms)
✔ native Windows: two updates in a row replace only owned files, and only the confirmed one gives up its backup (17188.5299ms)
ℹ 1.1.0 relaunch preserved 5 caller roots, received 5
ℹ 1.2.0 relaunch preserved 5 caller roots, received 5
✔ native Windows: a failure at the last of many moves undoes them all and the old version reports it (5163.0917ms)
ℹ 1.0.0 relaunch preserved 5 caller roots, received 5
✔ a portable helper that never answers keeps the app open with a fixed reason (95.0709ms)
✔ native Windows: the app exits, only owned files are swapped, and recovery restores them (7932.5632ms)
✔ native Windows: a new version that fails at once is rolled back and the old one starts (5470.1915ms)
ℹ pass 70
ℹ fail 0
ℹ skipped 1
END candidate exit=0
```

Both Windows slots ended with `remaining node/powershell/desktop=0`. Cleanup verified `exists=False alias=False base.tar=False candidate.tar=False` for both temporary trees (`exec_situated-basket-barstool`, `exec_playable-satchel-clubbing`). The SSH client emitted seven key-exchange warnings across the two slots. Tests emitted zero warnings.

**Local verification.** Headless macOS desktop `npm test` passed 1,613 tests with 18 native Windows skips. `go test -count=1 -v -run '^TestJSTestwaitRatchet$' ./internal/frontendcontract` passed with 1,387 frozen rows and no additions. Both edited test files passed `node --check`, and `git diff --check` passed.

**Review.** Four independent read-only large-tier reviewers checked `86ce7126dfaf983826d11382a3a2cd8957463c5c..350569bc0449b49130fa42c35c409ffc7a17a1ed`. Correctness, test and performance reported no findings. Fit noted one minor preference for passing the fault marker as a per-call environment override. Each test owns its fixture environment, so the marker remains local to that test. No reviewer requested escalation.

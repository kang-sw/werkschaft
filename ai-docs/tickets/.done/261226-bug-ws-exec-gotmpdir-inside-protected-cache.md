---
title: "ws exec의 작업별 GOTMPDIR이 보호된 데몬 캐시 안에 생겨 테스트가 실패하는 문제"
related:
  261225-feat-dev-build-local-gocache-trimpath-gotmpdir: "predecessor (.done): introduced the wsdev-only per-job GOTMPDIR at <ExitDir>/gotmp/<id> ((7931)); this ticket relocates it and keeps its cleanup/sweep/identity semantics"
  261204-bug-go-test-orphan-holders-and-tmpdir-leak: "adjacent $TMPDIR hygiene (named test-home prefixes and ws-notes-locks only); no shared edit surface, its sweeps must not match the relocated root name"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 3423abaf7dbcf3b6
sage-review-design-reviewed: 3423abaf7dbcf3b6
promoted: 2026-12-26
completed: 2026-12-26
---

# ws exec per-job GOTMPDIR lands inside the protected daemon cache

## Background

Sweep S4 (range `9f70507466..ec0942a779`, review ledger commit `153fb9c563`)
ran the declared full-suite (`ai-docs/manuals/testing.md`) through ws exec.
The `internal/mcp` lite shards (5a/5b/5c) failed on the first run with
"protected location" errors in fs, attachment and Werk tests. Rerunning the
same shards at the same SHA with `GOTMPDIR` unset passed
(`TestFSBraceBasenameGlobs`: failed 2/2 with the injected `GOTMPDIR`, passed
2/2 with it under scratch).

Cause reported by the sweep's review-handler: ws exec injects a per-job
`GOTMPDIR` under `<cache>/dashboard/exec-exits/gotmp`
(`agents-plugin-tool/internal/execjob/dev_go_wsdev.go:144`, introduced before
the range in `431eb8fa5b`). That directory sits inside the daemon state
directory that the fs cache guard protects, and guarded fs operations in
those tests are refused when the go toolchain's temp/work paths fall under
it.

Grounded 2026-12-26 at `29c6b2ed79` (wsdev dev daemon on the Home Mac):

- Both `ws/exec.locked` and unlocked `ws/exec.shell` jobs receive
  `GOTMPDIR=/Users/<user>/.cache/ws@kang-sw-devenv/dashboard/exec-exits/gotmp/<exec id>`
  (observed in job env), i.e. under the default cache root
  `~/.cache/ws@kang-sw-devenv` (`internal/wsstate/paths.go:24`
  `DefaultCacheDirName`), which `newFSCacheGuard` always adds as a guarded
  cache root via the process home (`internal/mcp/fs_cache_guard.go:122-130`);
  `fsGuardClassifyCache` denies everything there except `proj/<key>/…`
  artifacts and `scratch/<id>/**` (`fs_cache_guard.go:267-282`).
- `go test -count=1 -run '^TestFSBraceBasenameGlobs$' ./internal/mcp`
  through ws exec fails with `fs.grep: the ws cache and daemon state
  directories are protected; only workflow artifacts are readable`
  (`errFSCacheProtected`, `fs_cache_guard.go:42`;
  `server_fs_test.go:445`).
- Discriminating run: a test binary built outside `GOTMPDIR` still fails
  when run with the injected `GOTMPDIR` set, passes with `GOTMPDIR` unset,
  and a binary copied *inside* the gotmp dir passes with `GOTMPDIR` unset.
  So the runtime `GOTMPDIR` value, not the binary location, triggers the
  refusal. No untagged Go source under `agents-plugin-tool/internal` or
  `agents-plugin-tool/cmd` reads `GOTMPDIR` (empty search outside
  `internal/execjob/dev_go_wsdev*.go`). The exact consumer that turns the
  value into a guarded path is still not grounded (Phase 1 grounds it).

Impact: every worker or sweep that runs Go tests through `ws/exec.locked` or
`ws/exec.shell` can hit spurious failures and must know to unset
`GOTMPDIR`, which is a hidden trap (recorded as dogfood #564 and as an
important review follow-up on `153fb9c563`).

## Decisions

- **(8145) Relocate per-job `GOTMPDIR` outside the guarded daemon state directory (`(7617)=ok`):** Confirmed by Owner. Place the per-job `GOTMPDIR` in a per-job directory under the OS temp or the job's scratch root, preserving removal on job exit. *Rejected:* exempting the `gotmp` subtree from the fs cache guard (the guard is a protection boundary for daemon state; widening it to keep a convenience path would weaken it).
- **(8146) Add a dedicated ws-exec `go test` guarded-fs regression test (`(7618)=ok`):** Confirmed by Owner. Add a regression test that runs a guarded fs write from a `go test` binary launched with the ws exec environment. *Rejected:* relying on the full-suite to catch it (the full-suite only caught this by chance through a specific shard path).
- **(8210) [technical, auto-confirmed] OS temp root, deterministic per daemon, owner-checked:** Within (8145), put the gotmp root under `os.TempDir()` with a name derived deterministically from the cleaned `ExitDir` (e.g. `ws-gotmp-<short hash>`), per-job directories as its direct children `<root>/<exec id>`. `devLegacyLaunchEnv` must recognize the same root from `wsstate.CacheRoot(st.State)` + `dashboard/exec-exits` (`dev_go_wsdev.go:27-30,177-185`). Keep the existing `devInit` plain-dir / eager `LstatIdentity` / `removeDevGoTmp` identity checks; on Unix additionally refuse (disable per-job `GOTMPDIR`, log once) a root not owned by the effective uid or with group/other permission bits, since Linux `/tmp` is shared across users. *Rejected:* the job's scratch root — `execjob.Hosted` has no per-job scratch root (`scratch` appears only in `reach.go`, `readonly_confine.go`, `readonly_policy.go`, `hosted_ring_cold.go`), and the session scratchpad sits inside the guarded cache root, passing the guard only via the `scratch/<id>/**` artifact allow-list (`fs_cache_guard.go:278-280`) with an idle-expiry lifetime unrelated to job exit.
- **(8211) [technical, auto-confirmed] Transition from the old `<ExitDir>/gotmp` root:** Keep the old root recognized as ws-owned in `devGoTmpOwned` callers (an inherited value is replaced on Hosted launch and unset on legacy launch), and let the `Hosted.Start` sweep and terminal cleanup accept direct children of either root under the same plain-dir/identity checks, so dirs left by pre-fix jobs are reclaimed with the `(7932)` predicate and the emptied old root is removed. *Rejected:* leaving the old tree (killed pre-fix jobs' compiled binaries would never be reclaimed, and a pre-fix running job's terminal cleanup would be abandoned as foreign by `removeDevGoTmp`, `dev_go_wsdev.go:280-294`).

- **(8212) [policy] Run wsdev-tagged tests in the review-sweep full suite (`(7625)=a`):** Confirmed by Owner. Add one focused step `env -u WS_MCP_NAMESPACE go test -tags wsdev -count=1 ./internal/execjob` to the `ai-docs/manuals/testing.md` review-sweep full suite (`testing.md:234-245`), so the existing `dev_go_wsdev_test.go` tests and the (8146) regression test run on every sweep; if the regression test lands outside `./internal/execjob`, the same step lists its package too. CI shard scripts and CI stay unchanged. *Rejected:* (b) adding a wsdev selector to `scripts/ci-test-shard.sh` and CI (lockstep with `internal/wsrsrc/ci_contract_test.go`); (c) no lane, implementer runs it once (no shard lane applies `-tags wsdev`, `testing.md:276-278`, so the test would rot).
- **(8213) [technical, auto-confirmed] Refusal cases fail closed with a visible signal:** Besides the (8210) owner/mode check, also refuse a gotmp root that resolves beneath the daemon cache root (the `<cache>` above `ExitDir`'s `dashboard/exec-exits`) or the default-home cache root `~/.cache/ws@kang-sw-devenv` (e.g. a `TMPDIR` override pointing into the cache), compared on symlink-resolved spellings with the guard's darwin firmlink and Windows case folding (`fs_cache_guard.go:177-221`). Every refusal disables per-job `GOTMPDIR`, which inherits the Go default temp location, unsets a ws-owned inherited value, and logs once to the daemon log through `h.logf`, the existing pattern at `dev_go_wsdev.go:69-73,91,153-155`. Tests cover each refusal: owner, mode, and root under a cache root. *Rejected:* a silent fallback, because it would hide a recurrence of this failure mode.

## Constraints

- Keep job-exit cleanup of the temporary directory; do not leak per-job
  build temp across runs.
- Supersedes the location of `261225-feat-dev-build-local-gocache-trimpath-gotmpdir`
  `(7931)` (`<ExitDir>/gotmp/<id>`) per (8145); its `(7535)` wsdev-only
  rule, `(7913)` terminal cleanup, `(7932)` Start-sweep predicate and
  `(7939)` single-owner cleanup token stay in force.
- Exec paths (grounded): local Hosted payloads on all OSes, Windows included,
  take the injection through `launchForPlatform`
  (`internal/execjob/hosted_launch.go:515`, `devPrepareLaunch` only when
  `!remotePayload`), and `devInit` derives the root from `ExitDir` on every
  OS (`dev_go_wsdev.go:58-95`; Windows ownership comparison folds case,
  `:262-274`). Legacy `Store.Launch` only unsets a ws-owned value
  (`internal/execjob/execjob.go:245`). Remote `wsl-build` payloads are not
  passed to `devPrepareLaunch`, and `remoteEnv`
  (`cmd/ws-mcp/lock_remote_worker_layout.go`) sets no `GOTMPDIR` (empty
  search in `agents-plugin-tool/cmd`), so the remote path is unaffected.
- Compatibility: T0 against v0.56.2. The mechanism is `//go:build wsdev`
  only; release builds compile the no-op hooks in
  `internal/execjob/dev_go_nodev.go:1-34`, so no shipped MCP, store, env or
  manifest surface changes.
- End-to-end verification through ws exec needs a dev daemon built from the
  fix; restage it with `scripts/dev.py rerun daemon --staged <bin>` via
  unlocked `exec.shell`, never inside `exec.locked`
  (`gotcha.no-daemon-rerun-in-exec-locked`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261225-feat-dev-build-local-gocache-trimpath-gotmpdir (2026-12-25, Decisions): "(7931) Place per-job directories at filepath.Join(h.opts.ExitDir, \"gotmp\", id) (ExitDir = <dashboard dir>/exec-exits ...), a sibling of the scripts/ spill directory" — bearing: contradiction-candidate
- 261225-feat-dev-build-local-gocache-trimpath-gotmpdir (2026-12-25, Decisions): "(7535) ... production ws-mcp release binaries MUST carry zero code or runtime behavior for this mechanism." — bearing: constrains
- 261225-feat-dev-build-local-gocache-trimpath-gotmpdir (2026-12-25, Decisions): "(7913) Remove <dir> best-effort in the same terminal cleanup path as scriptPath (normal exit, stop, cancel, kill, or launch failure)." — bearing: constrains
- 261225-feat-dev-build-local-gocache-trimpath-gotmpdir (2026-12-25, Decisions): "(7932) The Hosted.Start orphan sweep uses the sweepScripts predicate ... no h.jobs[id] entry → remove; terminal job → claim cleanup ...; non-terminal job → keep." — bearing: constrains
- 431eb8fa5b (2026-12-25, commit): "Ownership safety: setup happens once in NewHosted (MkdirAll + Lstat of <ExitDir>/gotmp, which must be a plain dir; empty or relative ExitDir disables it), so fields are immutable and lock-free." — bearing: constrains
- 431eb8fa5b (2026-12-25, commit): "Legacy root: resolved lazily via wsstate.CacheRoot(st.State)/dashboard/exec-exits/gotmp, only when GOTMPDIR is set." — bearing: constrains
- 7fa2eef217 (2026-12-25, commit): "The eagerly captured ID is the only valid comparison after a Windows path replacement." — bearing: constrains
- 153fb9c563 (2026-12-26, commit): "Full-suite (testing.md) passed at ec0942a779 after rerunning lite shards 5a/5b/5c with GOTMPDIR unset: ws exec injects a per-job GOTMPDIR under <cache>/dashboard/exec-exits/gotmp" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/dev_go_wsdev.go, dev_go_wsdev_test.go, new (8146) regression test file, ai-docs/manuals/testing.md full-suite step per (8212) |
| scope.surface | internal | wsdev-only execjob env and temp-root handling; release builds compile dev_go_nodev.go no-ops |
| scope.new_public_symbol | no | changes stay in unexported wsdev-tagged helpers (devInit, devGoEnv, devLegacyLaunchEnv, removeDevGoTmp) |
| scope.new_type_contract | no | devHostedState fields may change but are unexported and wsdev-only |
| scope.test_surface | new-files | (8146) dedicated regression test; existing dev_go_wsdev_test.go TestDevGo* cases assert the old <ExitDir>/gotmp layout |
| complexity.reuse_points | confirmed | devInit/devPrepareLaunch/sweepDevGoTmp/removeDevGoTmp, wsgocache.LstatIdentity/SameIdentity, claimScriptLocked/finishScriptCleanup token |
| complexity.side_effect_risk | moderate | RemoveAll moves into the shared OS temp dir; Start sweep and cleanup must stay confined to the owned root's direct children across two roots during transition |
| risk.correctness | moderate | root must be derivable identically by Hosted (ExitDir) and legacy Store.Launch (state options) and recognized as ws-owned; exact GOTMPDIR consumer not yet grounded |
| risk.fit | low | relocation changes only the root computed in devInit and devLegacyLaunchEnv; launch, cleanup and retention hooks stay as wired by 431eb8fa5b |
| risk.test | high | regression must launch a go test binary with the real ws exec env and hit the fs guard; the wsdev lane is new per (8212) and is not in CI |
| risk.security_or_contract | moderate | shared Linux /tmp allows a foreign pre-created root; per (8210) owner and mode checks gate use, and symlink or replaced roots stay foreign |

## Phases

### Phase 1: Relocate the per-job GOTMPDIR and add a regression test

Ground why `431eb8fa5b` placed `GOTMPDIR` under the daemon cache (rationale
query and commit AI Context), then apply the settled (8145) location with
unchanged cleanup semantics, and add the (8146) regression test. Verify the
`internal/mcp` fs/attachment/Werk tests pass when run through ws exec without
unsetting `GOTMPDIR`.

Grounding already done: `431eb8fa5b` placed the root under `ExitDir` by
`(7931)` (a sibling of the `scripts/` spill dir) without considering the fs
cache guard. Still to ground first: which consumer turns the runtime
`GOTMPDIR` value into a path the guard judges (see Background). If that
grounding shows the guarded path does not derive from `GOTMPDIR`'s location
(so relocating it would not fix the refusal), stop before coding and report
back to the lead: the (8145) premise is then broken.

Implementation notes:

- Apply (8210) for the root location and owner checks, and (8211) for the
  old-root transition, in `internal/execjob/dev_go_wsdev.go` only (no
  mechanism code in untagged files, `(7535)`).
- Update `dev_go_wsdev_test.go` cases that assert `<ExitDir>/gotmp` and add
  coverage for the owner/mode refusal and the old-root sweep.
- (8146) regression test: `//go:build wsdev`, launches a `go test` helper
  with the env produced by the real Hosted launch path (`devPrepareLaunch`)
  and performs a guarded fs operation; it must fail against the pre-fix
  root layout and pass after. Name its file once the consumer is grounded.
  The fs guard lives in `internal/mcp`, which imports `internal/execjob`
  (`fs_cache_guard.go:13`), so an in-package `execjob` test cannot call it.
  Place the test either in `./internal/mcp` (wsdev-tagged) or in an external
  `execjob_test` package. It must take `GOTMPDIR` from a real Hosted launch,
  never a hand-set value, and the package goes into the (8212) sweep step.
- (8212): add the `env -u WS_MCP_NAMESPACE go test -tags wsdev -count=1 ./internal/execjob`
  step (plus the regression test's package if it lives elsewhere) to the
  `ai-docs/manuals/testing.md` review-sweep full-suite block and its notes;
  leave `scripts/ci-test-shard.sh` and CI unchanged.

Verification:

- `go vet ./internal/execjob` and `go vet -tags wsdev ./internal/execjob`;
  `GOOS=windows go vet -tags wsdev ./internal/execjob`.
- `env -u WS_MCP_NAMESPACE go test -tags wsdev -count=1 ./internal/execjob`
  (the new (8212) full-suite step) passes, including the new regression test.
- After restaging a dev daemon built from the fix: through ws exec, without
  unsetting `GOTMPDIR`,
  `go test -count=1 -run '^TestFSBraceBasenameGlobs$' ./internal/mcp`
  (fails at `29c6b2ed79`) and the `lite mcp 0 2` / `lite mcp 1 2` shards
  from `testing.md` pass; the job env shows `GOTMPDIR` under the OS temp
  root, and the per-job dir is gone after the job exits.
- If a dev daemon cannot be restaged, run the same targeted
  `TestFSBraceBasenameGlobs` with `GOTMPDIR` set to the per-job path the
  regression test obtains from the new Hosted launch. Record in `### Result`
  that the restaged end-to-end check was not run.

### Result (fa3c3da63f) - 2026-12-26

Grounded consumer: the Go 1.26 `testing` package. `t.TempDir()` creates its
directory under `$GOTMPDIR` when set. A probe showed `t.TempDir()` landing
under the injected GOTMPDIR while `os.TempDir()` stayed at `$TMPDIR`. So
internal/mcp fixtures rooted at `t.TempDir()` landed inside the guarded
cache, and the (8145) premise holds.

Landed (range `60d755abb8..fa3c3da63f`, incl. merge of develop `4b63f7b8e3`, mockup-only):

- `c36390f902` (`internal/execjob/dev_go_wsdev*.go`, wsdev-only):
  - Per-job GOTMPDIR is now `<os.TempDir()>/ws-gotmp-<sha256(Clean(ExitDir))[:12]>/<exec id>`.
  - `devGoTmpRoots` is shared by `devInit` (ExitDir) and `devLegacyLaunchEnv`
    (CacheRoot + `dashboard/exec-exits`), so both derive the same root.
  - (8211) The old `<ExitDir>/gotmp` stays ws-owned. Its children go through
    the same identity-checked sweep and claim, and the emptied old root is
    removed.
  - (8210)/(8213) These refusals fail closed with one log line:
    - a root beneath ExitDir, the cache above it, the default cache root or
      the home default cache, checked before mkdir and on the resolved
      spelling;
    - Unix only: a root not owned by the euid or with group/other mode bits.
  - A wsdev TestMain isolates the temp-dir seam, so no `ws-gotmp-*` roots leak.
- `cd37c49e32` (8146) `TestExecGoTmpDirGuardedFS` (`internal/mcp/exec_gotmp_guard_wsdev_test.go`):
  - A real Hosted `exec.run` launches the test binary as a helper.
  - The helper calls `t.TempDir()` and runs fs.write/read/grep against the
    guarded cache.
  - Red against the pre-fix execjob files (protected refusal); green at HEAD.
- `bba06548eb`, `fa3c3da63f` (8212): adds testing.md review-sweep step 6, the
  wsdev lane (`./internal/execjob` plus the focused mcp regression test). CI
  and the shard scripts are unchanged.

Verification:

- go vet passes untagged, with wsdev, and with GOOS=windows wsdev (execjob,
  mcp). GOOS=windows go build -tags wsdev passes.
- `go test -tags wsdev -count=1 ./internal/execjob` ok (55s).
- Targeted `-race` over the TestDevGo* sweep/cleanup/refusal tests ok.
- `TestExecGoTmpDirGuardedFS` passes.
- `TestFSBraceBasenameGlobs` passes with GOTMPDIR at a `$TMPDIR` path outside
  the cache and fails with the live pre-fix daemon's cache GOTMPDIR.
- `TestWindowsTestStaticGuards` and `./internal/wstestutil` ok.
- 0 `ws-gotmp-*` entries left in `$TMPDIR`.

Not run: the restaged-daemon end-to-end check through ws exec. The lead owns
daemon reloads after landing.

Review: full, four large lenses (correctness, fit, test, performance), round
1 clean with Minor only. The fit Minor on testing.md wording was fixed in
`fa3c3da63f`. Remaining Minors are left as follow-up candidates:

- ownership recognition depends on the checking process's TMPDIR;
- a contrived re-created-root race on multi-user Linux;
- the Windows shared TEMP assumption;
- `ws-gotmp-*` roots from other packages' Hosted tests under `-tags wsdev`;
- duplicated guard and fixture helpers.

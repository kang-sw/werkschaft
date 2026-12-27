---
title: "개발 빌드 전용 로컬 GOCACHE -trimpath 공유 · 주기 프루너 · 작업별 GOTMPDIR 격리"
related:
  261209-feat-w5090-remote-gocache-trimpath-and-prune: "prior art for remote exec.locked GOCACHE -trimpath injection and mtime-LRU pruning"
  261204-bug-go-test-orphan-holders-and-tmpdir-leak: "adjacent TMPDIR leak from Go test TestMain homes and orphan holders; distinct mechanism, no shared edit surface"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c9aadd4866bba393
sage-review-completeness-reviewed: c9aadd4866bba393
completed: 2026-12-25
---

# Dev-Build-Only Local GOCACHE -trimpath Sharing, Periodic Pruner, and Per-Job GOTMPDIR Isolation

## Background

During sustained multi-worktree development on the Home Mac, local Go build and temp artifacts grew to nearly 90 GiB (WB `gocache-disk-bloat-mitigation`, panel `p369`):

- Local `GOCACHE` reached `47.25 GiB` (`44,399` of `44,400` files younger than 24h; `GOFLAGS` empty), while `GOMODCACHE` was only `2.45 GiB`.
- OS `TMPDIR` accumulated `41.89 GiB` across `827` orphaned `go-build*` directories (`196` non-empty) left behind by killed or timed-out test runs.

Code inspection confirmed three structural causes:

1. **No local `-trimpath` sharing across pooled worktrees:** Remote `exec.locked` profiles already inject `-trimpath` and prune their shared `GOCACHE` (`261209-feat-w5090-remote-gocache-trimpath-and-prune`, `cmd/ws-mcp/lock_remote_worker_layout.go:65-189`, `lock_remote_prune_gocache.go:19-212`). Local `exec.run`, `exec.shell`, and `exec.locked` launches (`internal/execjob/hosted_launch.go:437` and legacy `internal/execjob/execjob.go:244`, reachable from `internal/mcp/server_exec_hosted.go:397-408` only when hosted exec is off) perform no Go env injection, so each pooled worktree's unique absolute path (`~/.ws-worktrees/devenv/<slug>`) enters Go build action IDs and defeats cross-worktree cache reuse. All six `runtime.Caller` sites in `agents-plugin-tool/` and the `runtime.GOROOT()` CI-parity guard (`internal/wstestutil/ciparity_guard_test.go:169,226`) are already `-trimpath`-safe.
2. **No daemon-side local `GOCACHE` pruning for continuous agent test load:** `scripts/dev_lib/build.py:162-188` invokes `scripts/go-build-cache-prune.py` (15 GiB cap, 6h cooldown) only before manual/dev builds, leaving continuous agent-run `go test` cache growth unpruned while the daemon stays up.
3. **No per-job `GOTMPDIR` lifecycle:** Local exec launches leave `GOTMPDIR` unset, so Go writes large compiled test binaries into the shared OS `TMPDIR` and orphans them whenever a job is cancelled, stopped, or killed.

The Owner settled `(7535)=a` with a strict production-isolation directive: because `ws-mcp` ships to production downstream users, this 3-part mitigation must live **in development builds only**, with zero such logic compiled into production release binaries.

## Decisions

- `(7535)` **[policy, owner-confirmed: `'7535=a^ws-mcp는 프로덕션이라 그런데 개발 빌드에만 해당 매커니즘 넣어두기로 하죠.'` on WB `gocache-disk-bloat-mitigation`]** Implement the 3-part local Go build/temp cache mitigation (local `-trimpath` injection, daemon periodic mtime-LRU `GOCACHE` pruner, and per-job `GOTMPDIR` lifecycle + orphan sweep) exclusively in development builds; production `ws-mcp` release binaries MUST carry zero code or runtime behavior for this mechanism.
- `(7910)` **[technical, auto-confirmed]** Gate all three mechanisms behind a compile-time Go build tag `//go:build wsdev` (`*_wsdev.go` implementation files paired with zero-cost `//go:build !wsdev` no-op stubs `*_nodev.go`), and add `-tags wsdev` to dev build entrypoints in `scripts/dev_lib/build.py` (local build `:47`, which already passes `-trimpath`, and remote dev build `:102`, which passes neither). No `//go:build wsdev` tag exists in the tree yet (empty search over `agents-plugin-tool`). Release CI workflows (`.github/workflows/ws-canary.yml:361-366` Windows build, plus `ws-canary.yml:272` and `ws-mcp-release.yml:328-332` both calling `agents-plugin-tool/scripts/build-release-assets.sh:56-60`; none pass `-tags` today) MUST NOT pass `-tags wsdev`, ensuring production binaries compile out all local-pruner, `GOFLAGS`-injection, and `GOTMPDIR` code and symbols.
  - `Rejected:` Runtime-only gating via `isDevBuild(version)` (`internal/mcp/tool_visibility.go:6-7`, `cmd/ws-mcp/main.go:18-19`) — still compiles and ships the pruning and env-mutation code inside production `ws-mcp` binaries, contradicting `(7535)`.
- `(7911)` **[technical, auto-confirmed]** **Part 1 — Local `-trimpath` injection:** Add a dev-tagged env helper (e.g., `devGoEnv`) called at the local exec launch boundary (`internal/execjob/hosted_launch.go:437` before `environMap(req.Environ)`, covering `exec.run`, `exec.shell`, and local `exec.locked`; and `internal/execjob/execjob.go:244` if the legacy sync path remains reachable) without touching remote profile env (the remote worker computes its own env via `remoteEnv` in `cmd/ws-mcp/lock_remote_worker.go:251,361` and `lock_remote_probe_worker.go:115`; see `(7930)` for the local-side guard). Append `-trimpath` to `GOFLAGS` unless `-trimpath` is already present in any form, matching `remoteGoFlagsTrimpath` semantics (`cmd/ws-mcp/lock_remote_worker_layout.go:65-189`: case-insensitive env key matching, last value wins). Honor env-only opt-out `WS_LOCK_DISABLE_TRIMPATH=1` (`lock_remote_worker_layout.go:105`). Never read or mutate `GOENV` files (`261209-feat-w5090-remote-gocache-trimpath-and-prune`). Preserve `-trimpath` safety across all six `runtime.Caller` sites (`wsholdertest/host.go`, `wstestutil/testwait_scan_test.go`, `wswhiteboard/board_popup_composer_test.go`, `frontendcontract/checker_test.go`, `frontendcontract/jstestwait_test.go`, `wsstate/file_io_counts.go`) and `ciparity_guard_test.go`.
  - `Rejected:` Mutating global `go env -w GOFLAGS=-trimpath` (leaks outside ws-managed dev sessions) or overwriting caller-explicit `GOFLAGS` (breaks tests intentionally setting custom `GOFLAGS`).
- `(7912)` **[technical, auto-confirmed]** **Part 2 — Dev-daemon periodic local `GOCACHE` mtime-LRU pruner:** Start a dev-tagged background goroutine next to `go d.cacheGCLoop(*gcCfg)` in `internal/wsdashboard/daemon_start.go:797-799`, modeled on `cacheGCLoop` (`internal/wsdashboard/cache_gc.go:618-635`: initial start delay, periodic interval e.g. 1h, clean exit on `d.stop`, done channel initialized before `Serve` and awaited in `Close`). Extract or share the safe mtime-LRU prune core with `cmd/ws-mcp/lock_remote_prune_gocache.go:19-212` (settled as extraction by `(7934)`) while keeping untagged production builds free of any local-pruner wiring:
  - Resolve effective local `GOCACHE` (respecting `GOCACHE` env / Go default user cache `go-build` directory); skip safely if empty, `"off"`, missing, or failing Go-cache sentinel validation (`README` / `trim.txt` / hex bucket structure, matching `scripts/go-build-cache-prune.py:37-61`).
  - Enforce a `>= 6h` mtime protect window so entries touched by active builds are never evicted; when total size exceeds the cap (default `15 GiB`), trim oldest-first down to `80%` of cap (`12 GiB`).
  - Never delete `README`, `trim.txt`, or cooldown/stamp sentinel files; re-`Lstat` and re-check mtime immediately before each removal; ignore `ENOENT` and tolerate concurrent/Windows lock errors; **never run `go clean -cache`**.
  - Run strictly off hot interactive request paths, with injectable clock / tick channel for deterministic unit tests (`ai-docs/manuals/testing.md`).
  - `Rejected:` Invoking `go clean -cache` periodically (breaks active builds and triggers full cold rebuilds) or shelling out to `scripts/go-build-cache-prune.py` from the Go daemon (adds Python subprocess overhead and external script dependency).
- `(7913)` **[technical, auto-confirmed]** **Part 3 — Per-job `GOTMPDIR` isolation, terminal cleanup, and startup orphan sweep:** Modeled on `internal/execjob/windows_exec.go:58-62` (`scriptPath`/`sweepScripts`) + `hosted.go:533-535` + `hosted_ops.go:47-48` (`claimScriptLocked`/`finishScriptCleanup`). In `wsdev` builds only, for each local exec launch whose effective env does not already specify a non-empty `GOTMPDIR` (case-insensitive last-value-wins check — never override caller-set `GOTMPDIR`):
  - Create `<ws state dir>/gotmp/<execID>` (single directory creation under `<ws state dir>/gotmp` to keep launch I/O minimal per `performance.md`) and inject `GOTMPDIR=<dir>` into the child env.
  - Remove `<dir>` best-effort in the same terminal cleanup path as `scriptPath` (normal exit, stop, cancel, kill, or launch failure).
  - Sweep orphaned `<ws state dir>/gotmp/*` entries on `Hosted.Start` (next to `sweepScripts`) whenever the directory's `execID` is not an active running job (predicate refined by `(7932)`; the cited `!active.Load(...) && !processAlive(rec.PID)` at `execjob.go:600` is the legacy `Store.reconcile` check, not the Hosted job table).
  - Directory location refined by `(7931)`; Hosted-only scope refined by `(7933)`.
  - `Rejected:` Scanning or deleting `go-build*` directories directly inside the shared OS `TMPDIR` — risks deleting active temp directories belonging to non-ws external Go builds or IDEs.
- `(7914)` **[announced, auto-confirmed]** Add no config-manifest or dashboard settings key (env-only opt-out `WS_LOCK_DISABLE_TRIMPATH=1`), so `ai-docs/manuals/config-settings-ui.md` is not triggered and production config schemas stay untouched.
- `(7915)` **[announced, auto-confirmed]** Compatibility tier is **T0** (`ai-docs/manuals/release-compatibility.md`): internal dev-build-only local exec env and background cache hygiene; zero MCP tool/argument, `/mcp` hello, shared on-disk store, tracker event, or config/rsrc manifest change; production release builds compile out all three mechanisms via `!wsdev` stubs; no `release-compatibility.md` scenario row needed (Row 93 remains unallocated).
- `(7916)` **[announced, auto-confirmed]** Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`): emit zero `-dev`-only or `wsdev`-only wording into MCP tool descriptions, playbooks, skills, or downstream-shipped agent text.
- `(7917)` **[technical, auto-confirmed]** Preserve caller-explicit `GOTMPDIR` and caller-explicit `GOFLAGS` flags (only appending `-trimpath` if absent unless `WS_LOCK_DISABLE_TRIMPATH=1`), and keep both untagged `go test` and tagged `go test -tags wsdev` green across affected packages.
- `(7930)` **[technical, auto-confirmed]** Apply Part 1 and Part 3 env injection only to non-`remotePayload` jobs: skip when `remotePayload` (`hosted_launch.go:97`: `req.Probe != nil || remote && req.Lock.Mode != wslockremote.ModeHold`). Remote-payload and probe jobs also reach `Holders.Spawn` at `hosted_launch.go:437` with a local controller argv, while the remote worker owns its env through `remoteEnv` (`cmd/ws-mcp/lock_remote_worker_layout.go:65`). Hold-mode locked jobs (`remote` true, `remotePayload` false; `hosted_lock.go:205-208` only adds `--hold`) run their payload locally and do receive injection.
  - `Rejected:` Gating on `remote` (`:96`), which would also skip hold-mode jobs whose Go builds run locally. Injecting into the local controller env of remote-payload jobs — the remote worker recomputes env, so the `-trimpath` is redundant and the local `GOTMPDIR` directory would be created and never used.
- `(7931)` **[technical, auto-confirmed]** Place per-job directories at `filepath.Join(h.opts.ExitDir, "gotmp", id)` (`ExitDir` = `<dashboard dir>/exec-exits`, `cmd/ws-mcp/exec_hosted.go:130`; `hostedExecExitsName` at `:25`), a sibling of the `scripts/` spill directory (`windows_exec.go:58-60`).
  - `Rejected:` An unspecified "<ws state dir>" root — the Hosted-owned `ExitDir` is already the directory `Hosted.Start` sweeps and needs no new state-dir plumbing.
- `(7932)` **[technical, auto-confirmed]** The `Hosted.Start` orphan sweep uses the `sweepScripts` predicate (`windows_exec.go:62-86`): no `h.jobs[id]` entry → remove; terminal job → claim cleanup through the same single-owner token path; non-terminal job → keep. A job owning a `gotmp` directory stays retention-guarded until its cleanup is claimed, like `scriptPath`/`scriptCleaning` in `hosted_retention.go:250`.
  - `Rejected:` The legacy `Store.reconcile` predicate `!active.Load(...) && !processAlive(rec.PID)` (`execjob.go:600`) — it reads legacy store records, not the Hosted job table.
- `(7933)` **[technical, auto-confirmed]** The legacy sync path (`execjob.Store.Launch`, `execjob.go:191-318`; reached from `internal/mcp/server_exec_hosted.go:397-408` only when hosted exec is off) gets Part 1 (`-trimpath`) only; Part 3 (`GOTMPDIR`) applies to Hosted launches only.
  - `Rejected:` Per-job `GOTMPDIR` on the legacy path — it has no `Hosted.Start` sweep or claim/cleanup token lifecycle (`execjob.go:533` `finalize`), so killed jobs would still orphan directories.
- `(7934)` **[technical, auto-confirmed]** Share the trim core by extracting it from `cmd/ws-mcp/lock_remote_prune_gocache.go:19-212` into a new untagged internal package (for example `internal/wsgocache`) that takes a resolved cache root, size cap, protect window, clock, and `RemoveFile`; `cmd/ws-mcp` keeps its remote-layout wrappers (`remoteGoCacheDir` `lock_remote_worker_layout.go:62`, `remotePruneSafeRoot`/`remotePruneProtected` `lock_remote_prune_paths.go:18-23`, `remotePruneLstatIdentity` `lock_remote_prune_identity_{other,windows}.go`) with unchanged remote behavior, and only the local caller (cache resolution, Go-cache sentinel validation, daemon loop) is `wsdev`-tagged.
  - `Rejected:` Importing from `cmd/ws-mcp` (`package main`, not importable) or duplicating the eviction core (two safety-reviewed deletion paths that can drift).
- `(7935)` **[technical, auto-confirmed]** The production symbol check names the dev-only symbols exactly (`devGoEnv`, the local pruner loop, `gotmp` helpers) and asserts their absence from the untagged binary; it must not grep the bare substring `wsdev`, which matches the existing production package `internal/wsdevassets` (`internal/mcp/dashboard_page.go:14`). The extracted shared trim core from `(7934)` is remote-pruner code already shipped and is excluded from the check.
- `(7936)` **[technical, lead-confirmed (b)]** Scope `-tags wsdev` strictly to the repo-internal dev build entrypoints in `scripts/dev_lib/build.py` (`:47` local, `:102` remote) and leave the shipped launcher `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`build_local_devenv_runtime`, `:709-727`) untagged and untouched. Update the `build_remote` docstring (`build.py:86-88`, which currently claims flag parity with "the launcher's own source build") to state the intentional divergence: dev builds add `-tags wsdev`, launcher-repaired daemons do not carry the mitigation until the next `scripts/dev.py rerun daemon`.
  - `Rejected:` (a) Tagging the launcher local-devenv build too — the launcher ships in the downstream plugin package (`shipped-surface-boundary.md`, `wsflow-mirroring.md`), and `(7535)` keeps shipped surfaces free of dev-only build mechanisms.
- `(7937)` **[technical, lead-confirmed (a)]** Add a fast lite-lane CI step to `.github/workflows/ws-mcp-ci.yml` (lite job near `:479-497`) running `go vet -tags wsdev ./...` plus `go test -tags wsdev` on the new tagged tests in `internal/execjob` and `internal/wsdashboard`, so refactors cannot silently break `*_wsdev.go` files or tagged tests (CI today runs only untagged or `heavy`/`browser` tags, `agents-plugin-tool/scripts/ci-test-shard.sh:1092-1161`).
  - `Rejected:` (b) Compile-only `go build -tags wsdev ./...` — no test coverage of the deletion and env-mutation logic. (c) No CI change — tagged code would rot without signal.
- `(7938)` **[technical, auto-confirmed]** Stale inherited `GOTMPDIR` guard (two layers). (1) `devGoEnv` treats any `GOTMPDIR` whose cleaned value lies under its own `<ExitDir>/gotmp/` root as ws-owned and replaces it with the current job's directory; only values outside that root count as caller-set under `(7913)`/`(7917)`. (2) The dev-only `run_daemon_start` (`scripts/dev_lib/launch.py:181-202`, which copies `os.environ` into the detached daemon and its launchd plist and pops only `WS_*` identity keys) also pops `GOTMPDIR` when its value contains an `exec-exits/gotmp/` path segment, keeping the `dev.*` mock indirection. Both layers compare normalized paths: `devGoEnv` uses `filepath.Clean`, with `strings.EqualFold` on Windows, and `launch.py` uses `os.path.normcase` and accepts both `/` and `\` separators, so the Windows dev daemon is covered. On the legacy `Store.Launch` path, which has no per-job directory (`(7933)`), layer (1) unsets an inherited ws-owned `GOTMPDIR` instead of replacing it. The daemon's own env then never names a job directory that terminal cleanup will delete, including for harnesses and the legacy path that inherit it (`internal/mcp/process_env.go:500-505`). An inherited `GOFLAGS=-trimpath` from a daemon restarted inside a job is accepted: `WS_LOCK_DISABLE_TRIMPATH=1` only stops the append, and an inherited `-trimpath` matches dev-build flags.
  - `Rejected:` Layer (1) alone, because native harness shells the daemon spawns would still inherit the stale path. Layer (2) alone, because launches by any other parent that inherited a ws-owned path would still keep it.
- `(7939)` **[technical, auto-confirmed]** The Part 3 cleanup reuses the existing single-owner token via compile-time hooks, with no gotmp state in untagged code. `scriptCleanup` (`windows_exec.go:111-116`) gains a `dev devArtifact` field, and `hostedJob` gains a `dev devJobState` field. Both are an empty `struct{}` in `*_nodev.go`; in `*_wsdev.go` they hold the gotmp directory. `claimScriptLocked` (`:119-126`) claims when `j.scriptPath != "" || devPendingLocked(j)`. `finishScriptCleanup` (`:136-153`) calls `finishDevArtifact(c)`, which in tagged builds runs `os.RemoveAll` on the directory and hands it back on failure. `retentionGuardedLocked` (`hosted_retention.go:250`) ORs `devPendingLocked(j)`. Untagged stubs return `false`/no-op, so production behavior is unchanged. The existing `scriptCleaning` flag covers both artifacts of a job: one claim owns the script unlink and the directory removal. Every terminal cleanup site already funnels through `claimScriptLocked`, either directly (`hosted.go:828,1076,1094`, `hosted_ops.go:48`, `windows_exec.go:77,163`) or via `endLocked`/`endAtLocked` (`hosted.go:1198-1222`). The only site that pre-gates on `j.scriptPath != ""` is `hosted_ops.go:47`, which switches to the same `|| devPendingLocked(j)` predicate. No other per-site edits are needed.
  - `Rejected:` A mechanism-neutral multi-artifact path field in untagged code. It would put gotmp-capable state and `RemoveAll` into production binaries, against `(7535)`.
- `(7950)` **[technical, auto-confirmed]** The production symbol check from `(7935)` is a `//go:build heavy` Go test in `cmd/ws-mcp`. It runs in the existing heavy CI lanes (`ci-test-shard.sh:1092`, `-tags=heavy,browser`), not the `(7937)` lite step. It builds untagged and `-tags wsdev` binaries into `t.TempDir()`, using `exec.LookPath("go")` per `testing.md` OS parity, and runs `go tool nm`. It asserts only on non-inlinable entry points marked `//go:noinline`: `devGoEnv`, the local pruner loop, and the gotmp sweep. Each must be absent from the untagged binary and present in the tagged one.
- `(7951)` **[technical, auto-confirmed]** Diagnostics, all off hot paths. The pruner writes one daemon log line per pass that removed entries or hit errors (bytes before/after, entries removed, error count), plus one line when its skip reason changes (empty, `off`, missing, or sentinel failure). A failed gotmp removal logs and hands back, like `windows_exec.go:149-152`. No per-launch log line is written when a caller-set `GOTMPDIR` suppresses injection.
- `(7952)` **[technical, auto-confirmed]** The local pruner uses fixed constants with no env or config override (`(7914)`): start delay 5m, interval 1h, cap 15 GiB, trim target 80% (`remoteGoCacheTarget` semantics), protect window 6h. Tests inject clock, tick channel and limits through package-internal options.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation Conventions manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (no dev-only wording in shipped text or MCP tool strings)
  - `ai-docs/manuals/release-compatibility.md` (strict T0; verify release workflows `.github/workflows/ws-canary.yml` and `ws-mcp-release.yml` / release build scripts never pass `-tags wsdev`)
  - `ai-docs/manuals/performance.md` (pruner strictly off hot interactive paths; per-job `GOTMPDIR` limited to single launch mkdir + deferred best-effort terminal remove; no `go clean -cache`)
  - `ai-docs/manuals/testing.md` (unified wait criteria `wstestutil.Wait*`, injectable clock/tick channel, no `time.Sleep` or raw timers, OS/CI parity guards, no `runtime.GOROOT()` without LookPath fallback)
- **Out of scope:**
  - Compiling any part of this mitigation into production release binaries.
  - Deleting `go-build*` directories from the host OS `TMPDIR`.
  - Adding dashboard settings UI or config-manifest keys.
  - Altering remote `exec.locked` profile behavior beyond optional extraction/sharing of the pure mtime-LRU trim helper.

## Prior Art

- `261209-feat-w5090-remote-gocache-trimpath-and-prune` (`.done/`): remote `exec.locked` `-trimpath` injection (`cmd/ws-mcp/lock_remote_worker_layout.go:65-189`) and mtime-LRU `GOCACHE` pruner (`cmd/ws-mcp/lock_remote_prune_gocache.go:19-212`).
- `scripts/go-build-cache-prune.py` and `scripts/dev_lib/build.py:162-188`: existing dev-build pre-prune script and Go-cache directory validation heuristics.
- `internal/execjob/windows_exec.go:58-62`, `hosted.go:533-535`, `hosted_ops.go:47-48`: per-job artifact lifecycle (`scriptPath`, terminal cleanup, and `Hosted.Start` orphan sweep).
- `internal/wsdashboard/cache_gc.go:618-635` and `daemon_start.go:747-761,797-799`: daemon background GC goroutine lifecycle and clean `Close` shutdown (`daemon_runtime.go:463-465` waits on `gcDone`).
- `scripts/go-build-cache-prune.py:76-99,215-217`: optional macOS launchd agent (`--install-launchd`, every 2h) pruning the same local `GOCACHE`; the daemon pruner coexists with it (both are idempotent mtime-LRU trims).

## Prior Decisions

- 261209-feat-w5090-remote-gocache-trimpath-and-prune (2026-12-09, Resolution): "Implemented shared <RemoteRoot>/.ws-go-build Go build cache, default GOFLAGS=-trimpath injection with WS_LOCK_DISABLE_TRIMPATH=1 opt-out, additive T0 prune_gocache_max_bytes/prune_gocache_protect_hour" — bearing: supports
- 1a3c9fa024 (2026-11-29, commit): "Implements (1734)=a Go build cache hygiene: macOS launchd 2h/15GB pruner (scripts/go-cache-prune.py), 6h-cooldown zero-spawn hook in scripts/dev.py, and -trimpath in local dev builds to stop multi-wor" — bearing: constrains
- c8b1976451 (2026-12-13, commit): "Cleanup tokens make exit, stop, holder-gone, retirement, startup sweep and retention retries single-owner. scriptCleaning prevents eviction before failure handback" — bearing: constrains
- 20455b4070 (2026-12-24, commit): "Rejected alternative: importing stdlib modules (os, subprocess, time, shutil, Path, etc.) directly inside dev_lib/* would bypass mock.patch.object(dev, ...) targets in test_dev.py" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/execjob hosted_launch.go execjob.go windows_exec.go-adjacent new wsdev/nodev pairs; internal/wsdashboard daemon_start.go plus new pruner files; new internal trim-core package; cmd/ws-mcp/lock_remote_prune_gocache.go extraction; scripts/dev_lib/build.py and launch.py; .github/workflows/ws-mcp-ci.yml lite-lane step (7937); launcher untouched (7936) |
| scope.surface | cross-module | execjob launch boundary, wsdashboard daemon lifecycle, cmd/ws-mcp remote pruner, dev build scripts |
| scope.new_public_symbol | yes | exported trim-core API in the new internal package from (7934); no MCP or CLI symbol |
| scope.new_type_contract | no | no MCP tool, hello, store, tracker or config shape change per (7914) and (7915); options struct is package-internal |
| scope.test_surface | new-files | new tagged tests in internal/execjob and internal/wsdashboard, new untagged trim-core tests; existing cmd/ws-mcp/lock_remote_prune_gocache_test.go and scripts/test_dev.py:170-221 |
| complexity.reuse_points | confirmed | remotePruneGoCache lock_remote_prune_gocache.go:19-212; remoteGoFlagsTrimpath lock_remote_worker_layout.go:146-189; sweepScripts and claimScriptLocked windows_exec.go:58-86 hosted_ops.go:47-48; cacheGCLoop cache_gc.go:618-635 with gcDone daemon_runtime.go:463-465 |
| complexity.side_effect_risk | high | deletes files in the user GOCACHE and per-job directories, and mutates child env for every local exec launch in dev builds |
| risk.correctness | high | concurrent eviction against active builds, cleanup ownership under Hosted.mu with retention guard hosted_retention.go:250, case-insensitive env merge environMap hosted_launch.go:815-830 |
| risk.fit | moderate | first wsdev build tag in the tree (empty search); intentional build-flag divergence from the untagged launcher documented in build.py:86-88 per (7936) |
| risk.test | high | tagged tests absent from current CI ci-test-shard.sh:1092-1161 until the (7937) lite-lane step lands; dual tagged and untagged builds; fake clock required by testing.md |
| risk.security_or_contract | moderate | production-isolation contract (7535) checked by exact-symbol nm test (7935); deletion safety in a user-owned cache directory; no MCP contract change |

## Phases

### Phase 1: Compile-Time `wsdev` Gate, Local `-trimpath` Injection, Periodic `GOCACHE` Pruner, and Per-Job `GOTMPDIR`

Implement the dev-build-only 3-part Go cache/temp mitigation under `//go:build wsdev` with zero-cost `//go:build !wsdev` no-op stubs and wire `-tags wsdev` into `scripts/dev_lib/build.py`:

1. **Build-tag boundary & dev build wiring:**
   - Implement `*_wsdev.go` (`//go:build wsdev`) and no-op `*_nodev.go` (`//go:build !wsdev`) stubs for: (a) local exec Go env injection + per-job `GOTMPDIR` lifecycle in `internal/execjob/`, and (b) periodic local `GOCACHE` pruner goroutine in `internal/wsdashboard/`.
   - Update `scripts/dev_lib/build.py` (`:47`, `:102`) to pass `-tags wsdev` on dev builds, keeping the `dev.*` module-proxy indirection that `scripts/test_dev.py` patches.
   - Leave the shipped launcher local-devenv build (`agents-plugin-wsflow/bin/ws-mcp-launcher.py:709-727`) untagged and untouched, and document the divergence in the `build_remote` docstring (`build.py:86-88`) per `(7936)`.
   - Add the lite-lane CI step in `.github/workflows/ws-mcp-ci.yml` running `go vet -tags wsdev ./...` and `go test -tags wsdev` on the new tagged tests in `internal/execjob` and `internal/wsdashboard` per `(7937)`.
   - Other deliverables specified in later steps: the `scripts/dev_lib/launch.py` `run_daemon_start` `GOTMPDIR` drop (step 4, `(7938)`) and the `//go:build heavy` symbol test in `cmd/ws-mcp` (Verification, `(7950)`).
   - Audit release build workflows/scripts (`.github/workflows/ws-canary.yml`, `ws-mcp-release.yml`, and any invoked release build scripts) to confirm none pass `-tags wsdev`.
2. **Part 1 — Local `-trimpath` injection:**
   - Wire `devGoEnv` into `internal/execjob/hosted_launch.go` (before `environMap(req.Environ)`) for non-`remotePayload` jobs only, including hold-mode locked jobs (`(7930)`), and into the legacy sync path `internal/execjob/execjob.go:244` (`-trimpath` only, `(7933)`), leaving remote profile env untouched.
   - Append `-trimpath` to `GOFLAGS` if not already present (case-insensitive last-value-wins env handling), honoring `WS_LOCK_DISABLE_TRIMPATH=1`.
3. **Part 2 — Dev-daemon periodic local `GOCACHE` pruner:**
   - Extract the safe mtime-LRU trim core from `cmd/ws-mcp/lock_remote_prune_gocache.go` into an untagged internal package used by both the remote pruner (unchanged behavior) and the `wsdev` local pruner (`(7934)`), with Go-cache sentinel validation, `>= 6h` protect window, oldest-first trim from `15 GiB` cap down to `80%` (`12 GiB`), `README`/`trim.txt`/stamp preservation, pre-unlink `Lstat` + mtime re-check, `ENOENT`/lock-error tolerance, and zero `go clean -cache`.
   - Use the `(7952)` constants and the `(7951)` log lines.
   - Wire the dev-tagged background loop next to `d.cacheGCLoop(*gcCfg)` in `internal/wsdashboard/daemon_start.go` with done-channel synchronization in `Close` and injectable clock/tick channel for tests.
4. **Part 3 — Per-job `GOTMPDIR` lifecycle & orphan sweep:**
   - In `wsdev` builds, when a local-payload (non-`remotePayload`) Hosted launch's effective env has no non-empty `GOTMPDIR`, create `<ExitDir>/gotmp/<execID>` (`(7931)`) and inject `GOTMPDIR`.
   - Remove `<ExitDir>/gotmp/<execID>` on terminal completion (exit, stop, cancel, kill, or launch error) using the same single-owner claim/cleanup token discipline as `scriptPath` (`hosted_ops.go:47-48`, `hosted.go:798,828,883,1047,1076,1094,1222`), keeping the job retention-guarded until cleanup is claimed (`hosted_retention.go:250`).
   - Hook cleanup into the existing token through the `(7939)` compile-time fields and stubs (`devPendingLocked`, `finishDevArtifact`), with no gotmp state in untagged code.
   - Replace an inherited ws-owned `GOTMPDIR` under `<ExitDir>/gotmp/` and drop it in `scripts/dev_lib/launch.py` `run_daemon_start` (`(7938)`).
   - Sweep orphaned `<ExitDir>/gotmp/*` directories at `Hosted.Start` next to `sweepScripts` with the `sweepScripts` predicate (`(7932)`): unknown job → remove, terminal job → claimed cleanup, non-terminal job → keep.

#### Verification

- **Tagged (`-tags wsdev`) unit tests:**
  - `devGoEnv`: `-trimpath` appended to empty/existing `GOFLAGS`, idempotent when `-trimpath` already present in any form, `WS_LOCK_DISABLE_TRIMPATH=1` opt-out, case-insensitive last-value-wins handling, caller-explicit `GOTMPDIR` (outside `<ExitDir>/gotmp/`) preserved, unset `GOTMPDIR` assigned `<ExitDir>/gotmp/<execID>`, inherited ws-owned `GOTMPDIR` under `<ExitDir>/gotmp/` replaced (`(7938)`).
  - Local `GOCACHE` pruner: skips empty/`"off"`/missing/non-Go-cache dirs; fake clock enforces `>= 6h` protect window; oldest-first trim stops at `80%` target; preserves `README`/`trim.txt`/stamp; pre-unlink `Lstat` re-check and `ENOENT` tolerance; clean shutdown via `d.stop` + done channel; zero `time.Sleep`/raw timers.
  - Per-job `GOTMPDIR`: directory created on launch and removed on normal exit, stop, cancel, kill, and launch error; `Hosted.Start` orphan sweep removes unknown-job and terminal-job dirs while preserving non-terminal job dirs.
  - Cleanup hooks: a job holding both a spilled script and a gotmp directory is claimed once and both artifacts are removed; a failed `RemoveAll` hands the directory back and keeps the job retention-guarded (`(7939)`).
  - Remote guard: remote-payload and probe launches (`remotePayload` true) receive neither `-trimpath` nor `GOTMPDIR` and create no `gotmp` directory; hold-mode locked launches do receive both.
  - Path matching: ws-owned `GOTMPDIR` detection handles Windows separators and case; the legacy path unsets an inherited ws-owned `GOTMPDIR` (`(7938)`).
- **Shared trim core:** existing untagged `cmd/ws-mcp/lock_remote_prune_gocache_test.go` stays green after extraction (remote behavior unchanged), plus untagged unit tests on the extracted package.
- **Dev build wiring:** `scripts/test_dev.py` asserts `-tags wsdev` in the `build_local` argv and the `build_remote` remote command (existing coverage at `scripts/test_dev.py:170-221`), and that `run_daemon_start` drops a `GOTMPDIR` under `exec-exits/gotmp/` while keeping other values (`(7938)`); `agents-plugin-wsflow/bin/ws-mcp-launcher.py` has no diff.
- **CI:** the new `ws-mcp-ci.yml` lite-lane step runs `go vet -tags wsdev ./...` and the tagged `internal/execjob` and `internal/wsdashboard` tests (`(7937)`).
- **Untagged (`!wsdev`) production-clean verification:**
  - Default untagged `go test` on `internal/execjob`, `internal/wsdashboard`, `internal/mcp`, and `cmd/ws-mcp` passes with no-op stubs (no `-trimpath`/`GOTMPDIR` injection, no local `GOCACHE` pruner loop).
  - `//go:build heavy` test in `cmd/ws-mcp` builds untagged `cmd/ws-mcp` vs `-tags wsdev` and verifies via `go tool nm` that the `//go:noinline` dev-only entry points (`devGoEnv`, the local pruner loop, the gotmp sweep) are absent from the untagged binary and present in the tagged one, without a bare `wsdev` substring match (`(7935)`, `(7950)`).
- **Static & parity guards:** `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass on all added/modified tests.

### Result (529e2d3126) - 2026-12-25

Development builds now share Go build cache entries through `-trimpath`, isolate local Hosted jobs in `<ExitDir>/gotmp/<execID>`, and prune the local Go cache in the background. Both dev build entrypoints select `wsdev`. The shipped launcher and release paths remain untagged. T0 against v0.56.2, with no public schema or store change.

- Hosted cleanup uses the existing script claim, handback and retention guards. The launch boundary preserves caller values, replaces stale job paths and excludes remote payloads and probes. Legacy launches only adjust flags and clear stale job paths. The dev restart helper filters inherited job directories from the daemon environment.
- The shared trim core preserves remote behavior. Local eviction checks cache sentinels, file and directory identities and a six-hour protection window. Cached executables use the later of file and parent mtime because Go touches the directory on reuse. Eviction removes files only and can leave empty `-d` directories for Go's own cleanup.
- The separately approved Darwin test correction in `05650e1103` accounts for the persistent publisher lock introduced by `20933b5e0c`. Production launcher and publishing code stayed unchanged.

**Verification**

- Full untagged Go tests passed for `internal/execjob`, `internal/wsdashboard`, `internal/mcp` and `cmd/ws-mcp`. Full tagged tests passed for execjob and wsdashboard. Focused tagged race runs passed five repetitions for Hosted launch, cleanup and sweep and for dashboard loop startup and shutdown.
- On Darwin, the watcher test needs a physical temp root because wsconfig declines symlinked ancestors. Using `pwd -P` for the temporary directory resolved the failure in isolation and in the full dashboard suite. Linux MCP tests included the manuals in the remote checkout.
- Four independent full reviews of `cdb516b296..81184b39ea` returned clean receipts with nine minor observations and no required fixes. Merging `develop` at `f2a6c8c1fe` into the implementation branch produced an identical code diff without conflicts.
- On the integrated head, regenerated 99 frontend bundles and package assets, checked asset parity, and passed tagged and untagged builds of `cmd/ws-mcp` and `go vet ./...` in both modes. All 33 selected MCP schema, budget and golden tests, nine Darwin launcher and remote cache tests and both static guards passed. Python dev tests passed with 90 successes and two Windows-only skips.
- Linux passed the lite CI selector `^TestDevGo`, shared trim tests and the heavy binary isolation check. `go tool nm` found `devGoEnv`, `devGoCacheLoop` and `sweepDevGoTmp` only in the tagged executable. The release and canary audit found no dev tag. No live daemon or configuration changes were made.

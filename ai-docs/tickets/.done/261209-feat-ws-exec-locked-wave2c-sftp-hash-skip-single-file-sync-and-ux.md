---
title: "ws/exec.locked Wave 2c — sftp_push (Size, Mtime) 해시 스킵 · 단일 파일 sync_dirs · hold 노이즈 억제 · CLI/job_breakaway 문서화"
related:
  261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune: "Wave 2b prerequisite (done; ControlTransport/SyncDriver, remote hold, sftp_push, excludes)"
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: "Wave 2a prerequisite (done; lane --profile-file job_breakaway precedence and --priority user CLI)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a5737b50134e50e6
sage-review-completeness-reviewed: a5737b50134e50e6
completed: 2026-12-09
---

# ws/exec.locked Wave 2c — sftp_push (Size, Mtime) Hash-Skip, Single-File sync_dirs, Hold Noise Suppression, and CLI/job_breakaway Docs

## Background

Wave 2b (`261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune`, landed at `4f4b0e167a`) moved remote batch workflows onto `ws/exec.locked`, adding remote `hold`, SFTP push, `exec.lock_sync_excludes`, and isolated workspace auto-`prune`. Code inspection on `develop @ 4f21b07a9` identified four high-value, cross-project T0 improvements for Wave 2c:

1. **Unconditional SHA-256 reads on 2nd+ incremental `sftp_push`:**
   - `serveSftpPush` (`agents-plugin-tool/internal/wslockremote/sync_sftp.go:570,590-601`) runs `scanTree` and computes `fileHash` (SHA-256) for **every** remote regular file before streaming the manifest back.
   - `pushSftp` (`sync_sftp.go:379-388`) hashes every same-size local file via `fileHash` unconditionally—unlike `serveTarPush` (`sync_tar.go:257`), which skips hashing when `e.Size == old.Size && e.Mtime == old.Mtime && !header.ContentCheck`. For capable peers, `muxSyncDriver.Push` sets `ContentCheck` when `FeatureSyncV2` is present, disabling that tar shortcut (`agents-plugin-tool/internal/wslockremote/syncdriver.go#L42-L46`). On Windows under AV/DLP (AhnLab V3), opening every unchanged file for SHA-256 is the suspected dominant sync I/O cost (not yet measured; `(2997)` gates Design A on a post-change measurement). Manifest `Mtime` is Unix seconds (`manifest.go:22`, "same fast path as rsync -a").
   - Meanwhile, `scanTree` (`manifest.go:159-164`) already returns `filepath.SkipDir` before `d.Info()` on directories matching `exec.lock_sync_excludes` + `Profile.SyncExcludes` (`node_modules/`, `target/`, etc.), so excluded subtrees already incur zero interior `stat` syscalls.
2. **Single-file `sync_dirs` rejected by directory-only assumptions:**
   - Validation rejects non-directories at `cmd/ws-mcp/lock_remote_controller_options.go:181-189`, `internal/wslockremote/sync_sftp.go:203-205`, `sync_tar.go:74-76`, and `sync_direct.go:102-104`.
   - Traversal, remote directory preparation, metadata application, and trailing-`/` formatting assume directory targets at `manifest.go:144-153`, `serve.go:95,140`, `sync_sftp.go:333,558,717`, `sync_tar.go:113,186,322`, `sync_direct.go:134`, and `sync_rsync.go:48`. Projects cannot sync root-level single files (such as `pyproject.toml` or `go.mod`) without syncing the entire repo root.
3. **`mode: "hold"` emits a spurious `fetch=` JSON line with state `skipped` on stderr (`agents-plugin-tool/internal/wslock/outcome.go#L97-L111`):**
   - `cmd/ws-mcp/lock_remote_controller.go:65,79` initializes `fetchStatus := wslock.FetchStatus{State: wslock.FetchSkipped}` and always passes `&fetchStatus` to `wslock.FormatResult`, even though `mode: "hold"` never fetches. Local runs (`cmd/ws-mcp/lock.go:281`) pass `nil` so `FormatResult` (`internal/wslock/outcome.go:97-113`) omits the `fetch=` line.
4. **Already-implemented human CLI & lane-profile `job_breakaway` precedence lack concise docs:**
   - `ws-mcp lock --priority user -- ...` (`cmd/ws-mcp/lock.go:39-178`) and `~/.werkschaft/sys_lock_profile.json` (`--profile-file`) `job_breakaway` profile-wins precedence (`cmd/ws-mcp/lock.go:314-322`, `internal/wslock/profile.go:34-64`) are already implemented, whereas SSH `exec.lock_profiles` (`internal/wslockremote/profile.go:20-40,125-137`) has no `job_breakaway` field; reads are lenient and only writes enforce `DisallowUnknownFields()` (`agents-plugin-tool/internal/wslockremote/profile.go#L98-L103`, `agents-plugin-tool/internal/wslockremote/profile.go#L137-L140`).

## Decisions

- **(2988)=a (Owner, 2026-12-08):** Scope Wave 2c to general, cross-project improvements (sync optimization, single-file `sync_dirs`, `hold` stderr cleanup, and CLI/`job_breakaway` docs). Keep factory-line Windows remote features (`line_guard_processes`, SMB/tar streaming fetch, directory junctions, remote env/`max_cpu_count`) separated as a later follow-up. (`ws/exec.probe` removal and `ws/exec.shell`/`ws/exec.run` optional `profile` integration per `(2985)=a` are handled independently per `(2989)=a`.)
  - *Rejected:* Bundling factory-line Windows remote features into Wave 2c (violates the `(2829)` core boundary).
- **(2997)=a (Owner, 2026-12-09):** Optimize `sftp_push` incremental sync with **Design B**: `(Size, Mtime)` hash-skip on both sides (`pushSftp` matching `serveTarPush`'s `(Size, Mtime)` skip + T0 `ControlHello.Features`-negotiated lazy/on-demand remote hashing in `serveSftpPush`), preserving statelessness (`sync_tar.go:3-4`, `lock_remote_worker_layout.go:16-17`), zero `.gitignore` blind spots, and full deletion/remote-mutation accuracy. Defer Design A (Git baseline-delta fast-path) unless post-change Windows V3 `WalkDir` `stat` measurement shows it is still needed.
  - *Rejected:* Implementing a persistent Git baseline-delta fast-path (Design A) now or alone (adds persistent sync index state, `.gitignore` artifact blind spots, and a delta-only deletion protocol before measuring remaining `stat`-only cost once SHA-256 reads are removed).
- **(2998)=a (Owner, 2026-12-09):** Keep SSH `exec.lock_profiles` JSON schema unchanged (T0, avoiding `DisallowUnknownFields()` failures on older binaries) and document the already-implemented `ws-mcp lock --priority user -- ...` CLI and `~/.werkschaft/sys_lock_profile.json` (`--profile-file`) `job_breakaway` profile-wins precedence in downstream-first docs/CLI help.
  - *Rejected:* Adding `job_breakaway` to `exec.lock_profiles` now (triggers `DisallowUnknownFields()` compatibility risk on older binaries while current remote targets are Linux) or omitting the CLI/`job_breakaway` docs.
- **(2999)=ok (Owner, 2026-12-09):**
  - Extend the existing `sync_dirs` parameter (T0) to accept both directories and regular files across all three sync drivers (`sftp_push`, `tar_push`, `rsync`), updating `sync_dirs` / `--sync` descriptions in `toolsot/02_execution.d.ts`, `tools_generated.go`, and `cmd/ws-mcp/lock.go`.
    - *Rejected:* Adding a separate `sync_files` parameter (unnecessary MCP schema duplication).
  - Suppress `mode: "hold"` stderr `fetch=skipped` by passing `nil` for `fetch` to `wslock.FormatResult` when `opts.Remote.Hold` is true, preserving `&fetchStatus` (`FetchSkipped`) on `mode: "run"` stop/disconnect paths.
- **(3002)=a (Owner, 2026-12-09):** `sftp_push` treats `(Size, Mtime-seconds)` equality as unchanged (`rsync -a` semantics, `manifest.go:22`) plus a stateless racy-timestamp guard: a file whose local mtime is within ~2 s of the local scan is hashed on that sync and left re-checkable by the next one (e.g. its remote mtime set one second ahead, so a remote build never sees it as older). `ContentCheck` and `forceContentCheck` (sftp->tar fallback, `syncdriver.go:46,113`) keep forcing full content hashing, so `0514e3cfe`'s content-checked tar and fallback paths are untouched. This bounds `(2997)`'s "full remote-mutation accuracy": a local same-size edit within the same second as the previous sync is caught; a remote same-size rewrite whose mtime was restored (`cp -p`, tar extract) is an accepted blind spot.
  - *Rejected:* Pure `(Size, Mtime)` skip with no racy guard (misses same-second same-size local edits). Full content check by default with an opt-in skip (keeps `0514e3cfe` accuracy but forfeits most of the Windows V3 win by default).
- **(3006) (technical, auto-confirmed from design review):** The `external` sync driver rejects regular-file `sync_dirs` entries before running its hook, over passing file paths through in `WS_SYNC_DIRS` — user hooks are written against a directory-only contract, (2999) names only `sftp_push`/`tar_push`/`rsync`, and rejection keeps the hook contract T0.
  - *Rejected:* Passing file entries through to the external hook (silently breaks hooks that assume directories).
- **(3007) (technical, auto-confirmed from design review):** Render `ws-mcp lock` flag help on `-h`/`--help` or a missing `--` (usage line + flag defaults on stderr, exit 2 unchanged), over documenting the CLI only in the manual — `(2998)` asks for CLI help, and the flag descriptions are currently discarded (`lock.go:45`).
  - *Rejected:* Manual-only docs (leaves `(2998)`'s CLI-help clause unmet).
- **Compatibility Tier — T0 transparent (`AGENTS.md` `### Compatibility Tiers`, `ai-docs/manuals/release-compatibility.md`):**
  - `ControlHello.Features` (`cmd/ws-mcp/lock_remote_worker.go:85`, `internal/wslockremote/control.go:12-21`) advertises additive feature tokens for (a) `sftp_push` lazy/on-demand remote hashing and (b) single-file sync support, paired with additive JSON fields on `syncMessage`.
  - *New controller + old remote worker:* Old worker omits the new feature tokens (and ignores unknown fields); controller falls back transparently to existing `sftp_push` upfront-hash behavior for directories, and returns a clear actionable error (never calling `ensureDir` on a file path) if a caller passes a single regular file to an older remote worker that lacks the single-file feature token.
  - *Old controller + new remote worker:* Old controller omits the opt-in lazy-hash / single-file request fields, so the new worker preserves legacy `serveSftpPush` upfront hashing and directory-only handling verbatim.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Convention emphasis:** `shipped-surface-boundary.md` — downstream-first, zero repo-specific wrapper names (`devcli.ps1`) or machine names (`w5090`) in shipped CLI help, `toolsot`, supplemental i18n, or docs. `performance.md` — stateless sync, zero persistent index files, minimal local file opens under Windows V3.
- **No schema break on `exec.lock_profiles`:** Do not add fields to `wslockremote.Profile` (`internal/wslockremote/profile.go:20-40`).
- **Keep `mode: "run"` `FetchSkipped` contracts intact:** Do not weaken `cmd/ws-mcp/lock_remote_controller_stop_test.go:78,206` or `internal/wslock/outcome_test.go:82-84`.
- **Keep `ws/exec.shell` / `ws/exec.run` untouched:** Out of scope. `(2985)=a` already landed on `develop` at `d7229a300` (`ws/exec.probe` removed; optional `profile`/`lane`/`timeout_sec` on `ws/exec.shell`/`ws/exec.run`), rewriting `toolsot/02_execution.d.ts`, `tools_generated.go`, `testdata/tools_golden.json`, and `exec_lock_profiles.json`; branch from a base containing it.
- **Symlink preservation:** Preserve Wave 2b excluded-directory symlink preservation (`4f4b0e167a`) and reject symlinks escaping workspace root.
- **Verification environment:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` (never run routine `go test` locally under Windows V3).

## Prior Art

- `agents-plugin-tool/internal/wslockremote/sync_tar.go:257` — existing `(Size, Mtime)` hash-skip check (`e.Size == old.Size && e.Mtime == old.Mtime && !header.ContentCheck`) used by `serveTarPush`.
- `agents-plugin-tool/cmd/ws-mcp/lock.go:281` — local `wslock.FormatResult` passing `nil` for `fetch` to omit the `fetch=` stderr line.
- `agents-plugin-tool/cmd/ws-mcp/lock_remote_worker.go:85` & `internal/wslockremote/control.go:12-21` — `ControlHello.Features` T0 capability negotiation.

## Prior Decisions

- 0514e3cfe (2026-12-09, commit): "Content-check mux tar for sync_v2 and fallback so equal-size/equal-mtime stale files are replaced." — bearing: contradiction-candidate, reconciled by `(3002)` (tar/fallback content checks untouched; sftp blind spot bounded)
- a6f0c86fe (2026-12-08, commit): "Keep manifests in bounded per-operation memory and archives in removable temporary blobs; do not add an index." — bearing: constrains
- dc0a24847 (2026-12-08, commit): "Keep defaults compatible with older remote workers; require wave2a_options before sending non-default requests and report a clear upgrade hint." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockremote/, agents-plugin-tool/cmd/ws-mcp/lock.go, agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts, ai-docs/manuals/ws-mcp.md |
| scope.surface | public-interface | sync_dirs MCP/CLI semantics and worker negotiation |
| scope.new_public_symbol | unknown | Feature constants planned; names and export status unspecified. |
| scope.new_type_contract | yes | Additive syncMessage fields and ControlHello.Features tokens |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/lock_remote_hold_test.go; agents-plugin-tool/internal/mcp/tool_catalog_test.go TestToolsGeneratedFreshness; existing sync tests |
| complexity.reuse_points | confirmed | Read scanTree, pushSftp/serveSftpPush, serveTarPush, and FormatResult in develop source. |
| complexity.side_effect_risk | high | Sync deletes remote entries and replaces path types. |
| risk.correctness | high | Metadata skip can miss equal-size/equal-mtime content mutations across drivers. |
| risk.fit | moderate | Must preserve stateless sync, excluded symlinks, hold cleanup, and owner scope. |
| risk.test | high | Zero-hash counts and mixed-version guards require integration coverage. |
| risk.security_or_contract | high | Path confinement, destructive replacement, and old-worker fallback affect safety and compatibility. |

## Phases

### Phase 1: `sftp_push` `(Size, Mtime)` Hash-Skip & Lazy Remote Hashing, Single-File `sync_dirs`, `hold` Noise Suppression, and CLI/`job_breakaway` Docs

1. **`sftp_push` `(Size, Mtime)` hash-skip + T0 lazy/on-demand remote hashing (`internal/wslockremote/`):**
   - Advertise an additive T0 feature token in `ControlHello.Features` (`cmd/ws-mcp/lock_remote_worker.go:85`, `internal/wslockremote/control.go`) indicating that `serveSftpPush` supports skipping upfront SHA-256 hashing when requested (`lazy_hash` / `stat_skip` flag in the `sftp_push` open/init message) and computing remote SHA-256 only on demand for candidate paths the controller names (same `Size` with differing `Mtime`, or racy per `(3002)`).
   - Update `pushSftp` (`internal/wslockremote/sync_sftp.go:371-408`):
     - When `remote.Type == "file"` and `local.Size == remote.Size && local.Mtime == remote.Mtime` (matching `sync_tar.go:257` semantics; preserving `Mode` check at `:385`), skip local `fileHash` completely (zero local file opens on unchanged files) — unless the file is racy per `(3002)`.
     - Content-check routing: `ContentCheck` is a mux-tar field only. `sftpSyncDriver.Push` (`sync_sftp.go:176`) never receives it; `muxSyncDriver.Push` sets it for `FeatureSyncV2` peers and `forceContentCheck` for the tar driver after an sftp fallback (`syncdriver.go:46,113`). Leave that tar routing exactly as is, and do not route `ContentCheck` into `sftp_push`, so ordinary incremental `sftp_push` runs take the `(Size, Mtime)` fast path by default.
     - Racy-timestamp guard (`(3002)`): a local file whose mtime is within ~2 s of the local scan time is a hash candidate regardless of `(Size, Mtime)` equality (so it joins the lazy remote-hash candidate set even when `(Size, Mtime)` already equals the remote), and is applied so that the next sync re-checks it (remote mtime = local mtime + 1 s); a later non-racy sync whose hash matches restores the exact local mtime. Keep the guard stateless (no index file, per `a6f0c86fe`).
       - The +1 s is a wire-side adjustment: apply it identically to the desired manifest entry and to the upload/metadata stream (the worker requires desired and needed entries to match, `sync_sftp.go:620`), while the controller's "source changed during sync" re-stat checks (`sync_sftp.go:469-475`, `writeTar`'s `describe` check in `sync_archive.go`) keep comparing the on-disk stat against the unadjusted local entry.
       - When the next sync finds the content changed, upload it with the local mtime as today (today's mtime-preservation semantics; a remote mtime-based build may then see it as older than outputs built after the previous sync — a pre-existing property of preserving local mtimes, not introduced by the guard).
     - When `local.Size == remote.Size && local.Mtime != remote.Mtime`: if remote manifest omitted upfront hashes (lazy mode), request remote SHA-256 only for that small candidate set (batch request/response over the existing `sftp_push` control channel) and compute local `fileHash` only for those candidates; if hashes match, skip upload and sync metadata (`Mtime`/`Mode`) so the next run hits the `(Size, Mtime)` fast path.
     - When talking to an older remote worker (feature token absent), the worker still hashes every remote file upfront exactly as today; the controller-side change alone still applies (skip local `fileHash` when `Size == remote.Size && Mtime == remote.Mtime`, compare the worker-supplied SHA-256 for the rest).
   - Add unit tests proving: (a) 2nd incremental `sftp_push` opens/hashes **0** unchanged local and remote regular files, (b) same-size changed-mtime files still compare SHA-256 and upload when content differs (or touch metadata without re-upload when content matches), (b2) a same-size edit made within the same second as the previous sync is detected on the next sync via the racy guard, while mux tar with `ContentCheck` (`sync_v2` peer, or after an sftp->tar fallback) still replaces an equal-size/equal-mtime stale file (regression guard for `0514e3cfe`), (c) deletions, mode changes, symlinks, and `.gitignore`d non-excluded files remain 100% accurate, and (d) T0 fallback works cleanly when the remote feature token is absent.
2. **Single-file `sync_dirs` support across `sftp_push`, `tar_push`, and `rsync` (T0):**
   - Update local path validation (`cmd/ws-mcp/lock_remote_controller_options.go:181-189`, `internal/wslockremote/sync_sftp.go:203-205`, `sync_tar.go:74-76`, `sync_direct.go:102-104`) to accept both directories and regular files (rejecting non-existent paths, workspace-escaping symlinks, and unsupported special file types cleanly).
   - Advertise an additive T0 feature token in `ControlHello.Features` for single-file sync support; if a caller specifies a regular file in `sync_dirs` against an older remote worker without that token, return a clear version-mismatch error before touching the remote workspace (never invoking `ensureDir(root, rel)` on a file path).
   - Update `internal/wslockremote/` (`manifest.go`, `serve.go`, `sync_sftp.go`, `sync_tar.go`, `sync_direct.go`, `sync_rsync.go`) so regular-file `sync_dirs` entries:
     - Ensure only the remote parent directory (`filepath.Dir(rel)`), never creating a directory at `rel`, and cleanly handle type replacement if an older remote entry at `rel` was a different type.
     - Sync the single file's content, mode, and mtime accurately across `sftp_push` (including `(Size, Mtime)` skip), `tar_push`, and `rsync` (omitting trailing `/` on file operands).
     - Leave directory `sync_dirs` behavior and excluded-directory symlink preservation unchanged.
   - Other drivers: the `external` driver rejects a regular-file `sync_dirs` entry with a clear error during controller option validation (where `p.EffectiveSyncDriver()` is already known, `lock_remote_controller_options.go:181-217`), before SSH starts or a remote slot is taken, so the `WS_SYNC_DIRS` hook contract (`syncdriver.go:144,176`) stays directory-only; `none` is unaffected; the legacy mux-rsync path (`serve.go:140`, workers without `sync_v2`) is reached only by workers lacking the single-file token and is covered by the capability guard above.
   - Update `sync_dirs` / `--sync` descriptions in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` and update `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` (`TestToolsGeneratedFreshness` in `tool_catalog_test.go` and `tool_golden_test.go` both compare), and update `cmd/ws-mcp/lock.go:62`.
   - Add unit/integration tests covering single regular files (root-level e.g. `pyproject.toml` and nested e.g. `sub/config.json`) across `sftp_push`, `tar_push`, and `rsync` arg construction, plus the older-worker T0 capability guard and the `external`-driver rejection.
3. **Suppress `mode: "hold"` stderr `fetch=skipped` noise:**
   - In `cmd/ws-mcp/lock_remote_controller.go:65,79`, pass `nil` as the `fetch` argument to `wslock.FormatResult` when `opts.Remote.Hold` is true (matching local `cmd/ws-mcp/lock.go:281`), while keeping `&fetchStatus` (`wslock.FetchSkipped`) for `mode: "run"` so stop/disconnect reporting and existing tests (`lock_remote_controller_stop_test.go:78,206`, `outcome_test.go:82-84`) stay untouched.
   - Add an assertion in `cmd/ws-mcp/lock_remote_hold_test.go` verifying `mode: "hold"` stderr output does not contain the `ws-mcp lock[<domain>]: fetch=` marker (`agents-plugin-tool/internal/wslock/outcome.go#L90-L111`; the state is JSON, so searching for literal `fetch=skipped` would miss the existing noise).
4. **Downstream-first documentation for `ws-mcp lock --priority user` and lane-profile `job_breakaway` precedence:**
   - Update CLI usage/help text in `cmd/ws-mcp/lock.go` (around `--priority`, `--job-breakaway`, `--profile-file`) and `ai-docs/manuals/ws-mcp.md` (plus `internal/wsi18n/supplemental/exec_lock_profiles.json` — every locale entry together, en/ko/ja/zh-Hans/zh-Hant/de/es/fr/it/pt-BR/ru — only if needed to clarify that `exec.lock_profiles` configures SSH remote connections while lane `job_breakaway` lives in `~/.werkschaft/sys_lock_profile.json` / `--profile-file`) so users clearly see:
     - Human terminal priority invocation: `ws-mcp lock --priority user -- <program> [args...]`
     - Lane profile `~/.werkschaft/sys_lock_profile.json` (`--profile-file`) `"job_breakaway": true` overrides caller `job_breakaway: false` (`effectiveBreakaway := effective.JobBreakaway || opts.JobBreakaway`).
   - Make the CLI help visible: today `lockMain` discards flag output (`fs.SetOutput(io.Discard)`, `lock.go:45`) and only prints `usage: lock [options] -- PROGRAM [ARGS...]` (`lock.go:82`), so flag descriptions are never shown. When `-h`/`--help` appears before `--`, or `--` is missing, print the usage line plus the flag set's defaults (including the `--priority user` and `--profile-file` `job_breakaway` precedence text) to stderr; keep exit code 2 and all other behavior unchanged. Add a `cmd/ws-mcp` test asserting the help output names `--priority` and `--profile-file`.
   - Keep all shipped help/schema/supplemental text strictly downstream-first.
5. **Verification (`w5090`):**
   - Run targeted tests first, then final gate on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")`:
     - `go test -count=1 ./internal/wslock/... ./internal/wslockremote/... ./cmd/ws-mcp/... ./internal/mcp/... ./internal/execjob/... ./internal/wsi18n/...`
     - `go vet ./...`
     - Verify `toolsot` -> `tools_generated.go` freshness and `tools_golden.json` golden tests pass.
   - `(2997)` Design A handoff: measure a second incremental `sftp_push` of a representative tree from Windows before and after the change (wall time and local files opened/hashed), record the numbers in the `### Result`, and state whether the remaining `WalkDir` `stat` cost still warrants Design A; if it does, file a follow-up ticket and name its stem in the Result.

### Result (8c964581a) - 2026-12-09

Landed on `impl/develop/alone-smell-avoid` (`251619b5c..8c964581a`):

- **Spine** `dbb65da7b`: T0 tokens `FeatureSyncLazyHash = "sync_lazy_hash"` / `FeatureSyncFile = "sync_file"` (`internal/wslockremote/control.go`), additive `syncMessage.LazyHash`, test-only `fileHashObserver` seam, and the `timing`-tagged `sync_measure_timing_test.go` (`TestSftpIncrementalMeasurement`).
- **Hash skip + lazy hashing** `5263d9a06`: `pushSftp` skips unchanged `(Size, Mtime)` files with zero local/remote opens; same-size/different-mtime candidates are hashed locally and, with an acked `LazyHash` header, the worker hashes only the controller-named candidates (batched, drained before replies; no upfront remote hashes). The `(3002)` racy guard (`Mtime >= scanStart-2s`) bumps the wire mtime +1 s on the desired manifest, needed set and tar headers, while source-changed re-stats compare the unadjusted entry (`writeTarBumped`). `ContentCheck`/`forceContentCheck` stay mux-tar only. Older workers (no token) keep upfront hashing. The worker hello advertises `sync_lazy_hash`.
- **Single-file `sync_dirs`** `ad01e9a56` + `29930d784`: regular files sync via `sftp_push`, mux `tar_push`/`PushSync` and direct `rsync`, each opened at `path.Dir(rel)` with a one-basename manifest. Sibling scans, deletions and parent metadata writes are avoided; a non-file target is replaced. Direct rsync uses `./<rel>` → `<workdir>/<dir>/` without `--delete`. Capability checks require `sync_file` before any Open and before controller start (exit 3, `upgrade remote_bin_path`). The worker hello advertises `sync_file`. Controller options reject symlinked/special files and regular files under `external`. The external driver's defensive check refuses only existing non-directories and passes everything else to the hook as before (`29930d784`).
- **Hold noise + CLI help + schema** `e8564a88a`: hold mode passes `nil` fetch to `FormatResult` (run mode keeps `FetchSkipped`; protected tests untouched). `ws-mcp lock` prints usage plus public flag defaults on `-h`/`--help` before `--` or a missing `--`, hiding internal flags (exit 2). Flag text documents `--priority user` and the lane-profile `job_breakaway` precedence. The `sync_dirs`/`--sync` text now says "directories or regular files", with toolsot, `tools_generated.go` and the `tools_golden.json` `exec.locked` entry updated.
- **Docs** `6417ff80a` + `813ff6862`: new `## Locked Execution` section in `ai-docs/manuals/ws-mcp.md`, covering priority CLI, lane-profile precedence, SSH-only `exec.lock_profiles`, single-file sync, and the hash-skip/racy/blind-spot semantics.
- **Baselines/tests** `ab9617b0b` + `8c964581a`: refreshed only the `exec.locked` hashes in `internal/mcp/testdata/return-shapes/baseline.json`. `TestNativeLockControllers` now asserts the (3007) help output for `lock true` instead of the old 1–2 line bound.

Verification (macOS host, `WS_*` stripped, `TMPDIR=/private/tmp`; the `w5090` gate was replaced by the lead's macOS host note):

- PASS: `go build ./...`; `GOOS=windows GOARCH=amd64 go vet` and `GOOS=linux GOARCH=amd64 go vet` on `./internal/wslockremote/... ./internal/wslock/... ./internal/mcp/... ./cmd/ws-mcp/...`; `go vet -tags timing ./internal/wslockremote/`.
- PASS: `go test -race -count=1` for `./internal/wslock/...` (32.8s), `./internal/wslockremote/...` (96.9s), `./internal/execjob/...` (53.6s), `./internal/wsi18n/...` (87.3s), and `internal/mcp/toolgen`.
- `./internal/mcp/...` FAIL, baseline/env only:
  - Missing `generated/inventory.json` (tier-routing, config-transfer, settings-catalog and compaction tests).
  - Pre-existing brief/`exec.shell`/`exec.run` return-shape hashes.
  - `TestToolsGeneratedFreshness`: the generator diff is the single `fs.edit` line only.
  - `TestDevOnlyDiscovery`: `exec_locked` schema 1858 B > 1450 B cap; ~1841 B before this branch's +17 B.
  - Unrelated tests: `TestExecAsyncTurnEndContract` (exec.shell), `TestLeadDelegateReadContract`, `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence`.
  - `exec.locked` entries match after `ab9617b0b`.
- `./cmd/ws-mcp/...` (`-skip TestMiniWiringReleasesStartupSnapshot` (nil-fixture panic at `dashboard_mini.go:53`, which aborts the package)) FAIL, baseline/env only:
  - `TestAgentWorkerPlaybookRenderMatchesConnection/hosted` (stale wording).
  - `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild` (missing `generated/inventory.json`).
  - `TestPruneFailureHelperKeepsZeroExit` (missing `.ws-prune-notice`).
  - Real-rsync cases `TestLockBootstrapEndToEnd/false`, `TestLockRemoteControllerSyncRunFetch/rsync`, `TestLockRemoteRsyncDirectRootFiltersAndQuotedSSH` and `TestLockRemoteSftpAutoAndExplicit/auto-stall`: the host's `/usr/bin/rsync` is openrsync (protocol 29), which rejects `-s` (`rsync: invalid option -- s`).
  - The one in-scope failure (`TestNativeLockControllers`) is fixed: `-run '^(TestNativeLockControllers|TestLockCLIHelp)$'` PASS.
- Review (lite): `code-review-lite` clean, `code-review-performance:medium` clean (no findings).
- `(2997)` measurement, macOS loopback, 5000 × 16 KiB unchanged tree, 5 incremental `sftp_push` runs (`go test -tags timing -run '^TestSftpIncrementalMeasurement$' ./internal/wslockremote -args -sftp-measure-files=5000 -sftp-measure-pushes=5`):
  - Before (`dbb65da7b`): 430.9 / 485.9 / 485.8 / 500.2 / 492.9 ms, with 5000 local + 5000 remote hashes per push.
  - After (`8c964581a` tree): 80.9 / 73.6 / 72.7 / 75.6 / 72.9 ms, with 0 local / 0 remote hashes.
  - Design A verdict: not decided. These are macOS loopback numbers; the live Windows V3 before/after (wall time, files opened/hashed, remaining `WalkDir` `stat` cost) is still owed as a post-merge Windows check. No Design A follow-up ticket was filed; file one only if that Windows measurement shows the `stat` walk dominating.

Decisions:

- Integrity fixtures in `sync_clients_test.go` now use distinct old/new mtimes, because equal size+mtime is a legitimate `(3002)` skip.
- The symlink matrix harness canonicalizes temp roots (`/var` → `/private/var`), as production does.
- `exec_lock_profiles.json` i18n is unchanged: it already scopes the setting to SSH remote profiles, and the CLI help plus the manual carry the precedence.
- File operands drop `--delete`, so a file entry never claims ownership of its siblings.

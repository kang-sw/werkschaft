---
title: "원격 실행 락 GOCACHE 공유·-trimpath 기본 주입 및 시간당 pruner 상한 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 520eecdff07b968f
sage-review-completeness-reviewed: 520eecdff07b968f
---

# Remote Exec Lock GOCACHE Sharing, Default `-trimpath`, and Hourly Pruner Cap Hygiene

## Background

During `w5090` remote verification dogfooding, Go's default remote build cache (`~/.cache/go-build`) grew to **316 GiB**, filling `/storage` (`/dev/loop15`, 1007 GiB shared with `$HOME`) to 99% and slowing verification cycles. Source audit established three root causes:

1. **Per-worktree × per-lane path-keyed cache misses:** `remoteLayout` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go:18-23`) maps incremental `(worktree, lane)` pairs to distinct absolute directories (`<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>`); ephemeral mode instead creates a unique directory under `Projects/<Project>/.ws-ephemeral` (agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go#L18-L24; agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go#L56-L58), and `remoteEnv` (`lock_remote_worker_layout.go:59-85`) sets neither `GOCACHE` nor `GOFLAGS=-trimpath`. Without `-trimpath`, identical Go sources compiled from different worktree/lane absolute paths miss the build cache and duplicate cache entries.
2. **Unbounded cache outside the remote pruner's scope:** The existing detached hourly remote pruner (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go:74-75,140-188,221-329`, gated by `.ws-prune-last` and `.ws-prune.lock`) only sweeps `<RemoteRoot>/Projects/<project>/...` (`lock_remote_prune_paths.go:15-20,53-56`). Meanwhile, the repository's existing age+size-cap Go cache pruner (`scripts/go-build-cache-prune.py`, 3h default protect window / 15 GiB cap) is platform-neutral with a macOS launchd installer; `scripts/dev.py` invokes it with a 6h cooldown and 3h protection before builds, but the remote lock worker does not invoke it (scripts/go-build-cache-prune.py#L172-L172; scripts/go-build-cache-prune.py#L201-L211; scripts/dev.py#L238-L264; agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go).
3. **Concurrent-job safety:** Running blunt `go clean -cache` while other `parallel` or `lite` lane jobs compile corrupts or evicts active build artifacts.

Owner decisions `(3121)=a` and `(3137)=a` approved splitting this bounded cache/pruner improvement into its own Track A ticket independent of `wsdashboard` browser test parallelization.

## Decisions

- **(3121) & (3137) Scope split:** Implement remote `GOCACHE` sharing + default `GOFLAGS=-trimpath` injection + detached hourly pruner `GOCACHE` cap/age hygiene in this ticket, keeping `wsdashboard` 226-file browser test `t.Parallel()` refactoring in a separate ticket.
- **Compatibility tier — T0 (transparent):**
  - Additive optional config fields on `exec.lock_profiles` (`Profile.PruneGocacheMaxBytes` / `prune_gocache_max_bytes`, `Profile.PruneGocacheProtectHours` / `prune_gocache_protect_hours` in `agents-plugin-tool/internal/wslockremote/profile.go:20-48`) are ignored by lenient `ParseProfiles` readers, while `ValidateProfilesJSON` rejects unknown fields on writes, so older settings writers cannot re-save profiles containing them (`agents-plugin-tool/internal/wslockremote/profile.go#L98-L101`, `#L136-L143`), matching Wave 2b's existing `prune_ttl_hours` / `prune_max_bytes` contract.
  - Propagating those limits from local controller `Profile` to the remote detached prune helper uses additive T0 `omitempty` fields on the `Control` `start` frame (`Control.PruneGocacheMaxBytes`, `Control.PruneGocacheProtectHours`) and `startRemotePruneWith` JSON argv (`internal/wslockremote/control.go:89-91,150-151`, `cmd/ws-mcp/lock_remote_controller_options.go:241`, `cmd/ws-mcp/lock_remote_prune_worker.go:52-86`), keeping `ProtocolVersion=1`, MCP schemas, and `/mcp` hello unchanged: older remote workers ignore unknown `Control` fields, and omitted fields from older controllers fall back to the remote defaults (`20 GiB` / `6h`).
  - Remote worker default env injection (`GOCACHE`, `GOFLAGS=-trimpath`) runs strictly inside `lock_remote_worker_layout.go` without altering MCP schemas, `/mcp` hello, or `Control.Env` wire semantics.
- **Managed shared Go cache path (`.ws-go-build`):** Place the shared cache at `<RemoteRoot>/.ws-go-build` (alongside `.ws-prune.lock`, `.ws-prune-last`, `.ws-prune-admission.lock`, and `.ws-prune-notice-*`) so `Common` is never traversed (`aaba16b62` stays strictly preserved without exception) and it can never collide with any project directory under `Common/<Project>` or `Projects/<Project>` (`lock_remote_worker_layout.go:19-20`; `wslock.ValidateLane` rejects leading dots at `internal/wslock/lane.go:18`).
  - *Rejected:* `<RemoteRoot>/Common/go-build` (collides with a project named `go-build` and breaches `aaba16b62`) and `<RemoteRoot>/Common/.ws-go-build` (unnecessarily introduces a `Common` traversal exception to `aaba16b62`).
- **No blunt `go clean -cache` in automatic pruning:** Automatic cache cleanup must use a `protect-hours` min-age guard (mirroring `scripts/go-build-cache-prune.py:1-8`) so concurrently running `parallel`/`lite` jobs never have fresh build objects deleted mid-compile.
  - *Rejected:* Invoking `go clean -cache` on a timer or threshold — unsafe under concurrent `parallel=2` + `lite=4` slots.
- **Independent GOCACHE sweep inside hourly prune gate:** Run the `<RemoteRoot>/.ws-go-build` sweep independently of workspace pruning's early returns (admission `TryLock` contention, identity-less lock record abort in `o.Snapshot`, or workspace candidate-scan errors) because `protect-hours` — not the workspace admission gate — protects active compiles. Keep it inside the hourly `.ws-prune.lock`/`.ws-prune-last` gate and behind any `guard_processes` prune skip (`261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard`), joining errors into `.ws-prune-notice-*`.
  - *Rejected:* Chaining GOCACHE pruning only after a successful workspace pass — lets persistent admission contention or a legacy identity-less lock record starve cache trimming indefinitely.
- **Caller override, `-trimpath` opt-out, and `GOENV` precedence:** Inject `GOCACHE=<RemoteRoot>/.ws-go-build` only when `GOCACHE` is not explicitly set in `Control.Env` or remote base env; append `-trimpath` to `GOFLAGS` only when `-trimpath` is not already present (never clobbering existing `GOFLAGS` tokens), and skip `-trimpath` injection when `WS_LOCK_DISABLE_TRIMPATH=1` is set (`Control.Env` takes precedence over remote base env). Accept that process env injection overrides `go env -w` / `GOENV` file settings rather than reading `GOENV` on launch (preserving `ai-docs/manuals/performance.md`'s zero hot-path file I/O constraint); callers needing custom `GOCACHE`/`GOFLAGS` override via `Control.Env` (or profile `remote_env`) or `WS_LOCK_DISABLE_TRIMPATH=1`, documented in `ai-docs/manuals/ws-mcp.md`.
  - *Rejected:* Leaving `-trimpath` opt-out unspecified, omitting an escape hatch, or parsing `GOENV` files on every job launch.
- **Keep repo tests trimpath-safe:** Audit and fix `runtime.Caller`-based source-path lookups in `agents-plugin-tool/` tests (`internal/wstestutil/testwait_scan_test.go:54-66`, `internal/wsholdertest/host.go:52-57`, `internal/wsholdertest/host_test.go:22-25`, `internal/wswhiteboard/board_popup_composer_test.go:84-90`, plus any others found by grep) to resolve via `os.Getwd()` / `go.mod` walk when `runtime.Caller` returns a trimmed module-relative path, so default `-trimpath` works across all `w5090` test gates.
  - *Rejected:* Exempting repo tests via `WS_LOCK_DISABLE_TRIMPATH=1` — would leave repo builds missing the shared cache and leave `runtime.Caller` brittle under `-trimpath`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions (read before editing):**
  - `ai-docs/manuals/performance.md` — zero additional hot-path file I/O on job launch/completion; cache pruning runs strictly inside the existing detached hourly flock-gated remote prune worker (`.ws-prune-last` / `.ws-prune.lock`).
  - `ai-docs/manuals/release-compatibility.md` — T0 transparent boundary; verify older remote workers/controllers ignore new optional `exec.lock_profiles` fields cleanly.
  - `ai-docs/manuals/testing.md` — event-driven synchronization, no real-time sleeps in unit tests.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped behavior and config defaults project-neutral (never hardcode `w5090` or `/storage/ws-lock`).
- **Path confinement safety (`lock_remote_prune_paths.go:15-20,44-71`):** Keep `/storage` and direct children unprunable, keep `remotePruneConfined` (`Projects/<project>/...`) and `Common` untouched (`aaba16b62`), and allow Go build cache pruning **strictly** inside the dedicated managed cache subdirectory `<RemoteRoot>/.ws-go-build` (canonical Lstat/realpath checked, symlink-safe, never touching `<RemoteRoot>/Common` or user `$HOME` paths).
- **Non-Go remote jobs:** Setting `GOCACHE` and `GOFLAGS=-trimpath` is harmless for non-Go workloads (Rust/Node/Python); pruning skips cleanly when `<RemoteRoot>/.ws-go-build` does not exist.
- **Operational rollout — legacy `$HOME/.cache/go-build`:** Switching default `GOCACHE` to `<RemoteRoot>/.ws-go-build` leaves any pre-existing `$HOME/.cache/go-build` (such as the 316 GiB cache on `w5090`) untouched because the remote pruner never accesses `$HOME`. Reclaiming prior disk usage requires a one-time manual cleanup (e.g., removing `~/.cache/go-build` or running `GOCACHE=~/.cache/go-build go clean -cache` once when idle) after rollout; document this in `ai-docs/manuals/ws-mcp.md`.
- **i18n & docs surface:** Update `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` across all 11 locales for `prune_gocache_max_bytes` and `prune_gocache_protect_hours`, and update `ai-docs/manuals/ws-mcp.md` for the new profile fields, default `GOCACHE`/`GOFLAGS=-trimpath` injection, `WS_LOCK_DISABLE_TRIMPATH=1`, `GOENV` precedence, and legacy cache cleanup note.

## Prior Decisions

- fde610c96 (2026-12-09, commit): "Restore parents before nested staging paths." — bearing: constrains
- aaba16b62 (2026-12-09, commit): "Candidates stay strictly under Projects/<project>; Common is never traversed." — bearing: constrains
- 0514e3cfe (2026-12-09, commit): "T0: optional omitempty sync fields are ignored by older workers and absent fields retain legacy behavior; no MCP argument or protocol-version changes." — bearing: constrains
- 0c47656be (2026-12-09, commit): "Follow-up to fafb4906: review finding that the regression tests were invisible to GOOS=windows" — bearing: constrains
- b9e569ab0 (2026-12-07, commit): "Keep ProtocolVersion=1 and existing envelope members intact (T0 additive contract): add Control.Shell plus ControlRun, ControlFinish and ControlSnapshot." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go, lock_remote_controller_options.go, lock_remote_prune*.go; agents-plugin-tool/internal/wslockremote/profile.go, control.go, start.go; agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json; runtime.Caller test sites (wstestutil, wsholdertest, wswhiteboard); ai-docs/manuals/ws-mcp.md |
| scope.surface | cross-module | remote worker env, wslockremote.Profile/Control JSON config, detached prune helper, i18n profile docs, and trimpath-safe test helpers |
| scope.new_public_symbol | yes | new exported Profile/Control fields PruneGocacheMaxBytes and PruneGocacheProtectHours plus default constants |
| scope.new_type_contract | yes | additive Profile/Control JSON fields and env precedence contract |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_test.go; agents-plugin-tool/internal/wslockremote/profile_test.go, prune_start_test.go; internal/wsi18n; internal/wstestutil, wsholdertest, wswhiteboard |
| complexity.reuse_points | confirmed | read remoteEnv, remotePrune, remotePruneConfined, startRemotePruneWith and scripts/go-build-cache-prune.py |
| complexity.side_effect_risk | high | deletes shared cache files while jobs may compile; changes every Go job's environment |
| risk.correctness | high | age protection alone requires validating concurrency guarantees, env precedence, and trimpath-safe runtime.Caller tests |
| risk.fit | moderate | managed <RemoteRoot>/.ws-go-build cache keeps Common untouched (preserving aaba16b62) and avoids Project collisions |
| risk.test | high | existing prune tests do not cover shared cache deletion or trimpath behavior; mixed-version and concurrent jobs need coverage |
| risk.security_or_contract | high | symlink-safe deletion boundary and config/control compatibility affect shared remote storage |

## Phases

### Phase 1: Remote `GOCACHE` + `-trimpath` Defaults and Hourly Protect-Hours Pruner

1. **Remote worker default env (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go`):**
   - Define the managed shared Go cache path at `<RemoteRoot>/.ws-go-build` (created lazily or ensured symlink-safely before payload launch without touching `<RemoteRoot>/Projects` or `<RemoteRoot>/Common`).
   - In `remoteEnv` (`lock_remote_worker_layout.go:59-85`), set `GOCACHE=<RemoteRoot>/.ws-go-build` if `GOCACHE` is unset/empty in the caller env overlay (`Control.Env`, `internal/wslockremote/control.go:115`) and remote base env, and ensure `GOFLAGS` includes `-trimpath` (preserving any existing `GOFLAGS` entries without duplication; skip `-trimpath` injection when `WS_LOCK_DISABLE_TRIMPATH=1` is set in caller `Control.Env` or remote base env, with `Control.Env` taking precedence over base env).
2. **Profile schema, control propagation & independent prune pass (`agents-plugin-tool/internal/wslockremote/profile.go`, `control.go`, `start.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`, `lock_remote_prune*.go`):**
   - Add optional T0 fields to `Profile` (`agents-plugin-tool/internal/wslockremote/profile.go#L20-L40`) and `Control` (`agents-plugin-tool/internal/wslockremote/control.go#L150-L152`): `PruneGocacheMaxBytes int64` (`json:"prune_gocache_max_bytes,omitempty"`, default `DefaultPruneGocacheMaxBytes = 20 << 30` = 20 GiB when `0`, negative disables Go cache pruning) and `PruneGocacheProtectHours int` (`json:"prune_gocache_protect_hours,omitempty"`, default `DefaultPruneGocacheProtectHours = 6` when `0`, `< 0` or `> 87600` rejected; the Python pruner currently defaults to `3` hours, so this selects a longer window: `scripts/go-build-cache-prune.py#L172-L172`, `#L205-L205`). Update `Profile.validate()` and `start.go` validation to allow negative `PruneGocacheMaxBytes` (disable sentinel) while rejecting invalid `PruneGocacheProtectHours`.
   - Forward `PruneGocacheMaxBytes` and `PruneGocacheProtectHours` from `Profile` into the `Control` `start` frame in `lock_remote_controller_options.go` and into the detached prune helper's JSON argv in `lock_remote_prune_worker.go` (`startRemotePruneWith` / `lockRemotePruneWith`), matching `PruneTTLHours` and `PruneMaxBytes`.
   - Extend `lock_remote_prune.go` + `lock_remote_prune_paths.go` so the existing detached hourly flock-gated prune run (`.ws-prune-last` / `.ws-prune.lock`) runs a dedicated Go cache sweep on `<RemoteRoot>/.ws-go-build` **independently of workspace-prune early returns** (admission `TryLock` contention, identity-less `o.Snapshot` abort, or workspace candidate-scan error), combining errors via `errors.Join` into the existing `.ws-prune-notice-*` diagnostic (and sitting behind Wave 2d's `guard_processes` prune skip if present):
     - Add a dedicated confinement helper (e.g., `remotePruneGoCacheConfined`) enforcing `remotePruneSafeRoot(root)`, `!remotePruneProtected(path)`, and strict Lstat-verified ancestry inside `<RemoteRoot>/.ws-go-build`, leaving `remotePruneConfined` (`Projects/<project>/...`) and `<RemoteRoot>/Common` completely untouched.
     - When `PruneGocacheMaxBytes >= 0` and total size exceeds the effective cap, collect cache files strictly inside `<RemoteRoot>/.ws-go-build` older than `now - protect_hours`, sort oldest-first by mtime, and unlink oldest entries until total size is at or below a hysteresis target (80% of cap) or no eligible aged entries remain.
     - Preserve Go build cache metadata files (`trim.txt`, `README`) and never follow symlinks or delete outside the verified `<RemoteRoot>/.ws-go-build` root.
     - Keep all pruning errors non-fatal to lock jobs and logged concisely in prune diagnostics.
3. **Trimpath-safe repo tests & settings/manual docs:**
   - Update `runtime.Caller`-based source-tree lookups in `agents-plugin-tool/` tests (`internal/wstestutil/testwait_scan_test.go:54-66`, `internal/wsholdertest/host.go:52-57`, `internal/wsholdertest/host_test.go:22-25`, `internal/wswhiteboard/board_popup_composer_test.go:84-90`, plus any other test call sites found by `grep -rn 'runtime.Caller' agents-plugin-tool/`) to fall back to `os.Getwd()` / `go.mod` walk when `runtime.Caller` returns a trimmed non-absolute path; specifically for shared helper `internal/wsholdertest/host.go:52-57` (`StageScript`), walk up from `os.Getwd()` to `go.mod` and join `internal/wsholder/holder.py` rather than resolving `../wsholder/holder.py` from the caller package's cwd.
   - Document `prune_gocache_max_bytes` and `prune_gocache_protect_hours` in `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` (all 11 locales) and in `ai-docs/manuals/ws-mcp.md` alongside the default `GOCACHE` / `GOFLAGS=-trimpath` injection, `WS_LOCK_DISABLE_TRIMPATH=1` opt-out, `GOENV` precedence, and one-time manual cleanup note for pre-existing `$HOME/.cache/go-build`.
4. **Tests & verification:**
   - Unit tests in `cmd/ws-mcp/lock_remote_*_test.go` and `internal/wslockremote/`:
     - `remoteEnv` sets `GOCACHE=<RemoteRoot>/.ws-go-build` and appends `-trimpath` without duplicating or clobbering existing `GOFLAGS`, respects explicit caller `GOCACHE`, and honors `WS_LOCK_DISABLE_TRIMPATH=1` (with `Control.Env` overriding remote base env).
     - Managed Go cache pruner enforces confinement (rejects symlinks/escapes and never touches `<RemoteRoot>/Common` or `Projects`), protects files newer than `protect_hours`, trims oldest aged entries down to the 80% hysteresis target, leaves `trim.txt`/`README` intact, skips cleanly when disabled (`PruneGocacheMaxBytes < 0`) or when `<RemoteRoot>/.ws-go-build` is absent or below cap, and still executes when workspace pruning returns early due to admission lock contention or an identity-less snapshot error.
     - Profile and Control `start` JSON round-trip, validation (`PruneGocacheMaxBytes < 0` allowed, invalid `PruneGocacheProtectHours` rejected), controller-to-prune-worker propagation, and T0 unknown-field tolerance tests.
   - Run on `w5090`:
     - `go test -race -count=1 ./internal/wslockremote/... ./internal/wsi18n/...`
     - `go test -race -count=1 ./cmd/ws-mcp -run 'TestLockRemote|TestPrune|TestRemoteEnv'`
     - `GOFLAGS=-trimpath go test -count=1 ./internal/wstestutil/... ./internal/wsholdertest/... ./internal/wswhiteboard/...` and one full-module non-heavy `GOFLAGS=-trimpath go test -count=1 ./...` pass confirming zero `-trimpath` regressions across the repo.
     - `GOOS=windows GOARCH=amd64 go vet ./internal/wslockremote/... ./cmd/ws-mcp/...`

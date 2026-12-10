---
title: "ws/exec.locked 원격 프로파일 스토리지 워터마크 LRU 축출 및 진입 df 여유 경고 가드"
related:
  261209-feat-w5090-remote-gocache-trimpath-and-prune: owns <RemoteRoot>/.ws-go-build Go build cache trimming (landed in .done; remotePruneGoCache runs inside remotePrune)
  261209-feat-exec-locked-ga-schema-polish-and-prompt-promotion: companion GA graduation and schema/output polish for ws/exec.locked
  261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard: sibling Wave 2d remote guard_processes and profile schema work
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 02e6bb1069fc18f4
sage-review-completeness-reviewed: 02e6bb1069fc18f4
---

# ws/exec.locked Remote Profile Storage Watermark LRU Eviction and Entry df Warning Guard

## Background

`wslockremote` already implements `prune_max_bytes` (workspace-total LRU eviction cap, default `0` = disabled) in `agents-plugin-tool/internal/wslockremote/profile.go:41`, `control.go:203`, and `cmd/ws-mcp/lock_remote_prune.go:400-409`, using remote `wslock` lane records, `.ws-prune-admission.lock`, and `.ws-prune` sidecars for active-workspace protection. However, container and SSH remote hosts without `cron`/`systemd` still suffer disk exhaustion from large multi-language build artifacts (Rust `target/`, Go, C++, Node) or external disk consumers. This ticket adds a filesystem free-space watermark (`prune_min_free_bytes`), a cheap job-entry free-space warning (`warn_free_bytes`), and optional per-workspace build-cache subpath trimming (`prune_cache_subpaths`, `prune_cache_max_bytes`).

## Decisions

Settled owner decision: `(3141)=a`.

**Compatibility tier: T0 (transparent).**

- All new `Profile` and `Control` fields are additive `omitempty` fields defaulting to `0` or empty.
- Older remote workers ignore unknown JSON fields (`agents-plugin-tool/internal/wslockremote/mux.go#L233-L236`).
- Existing controllers surface ControlNotice text through wakes and stderr rather than ignoring it (agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go#L637-L642).

1. **Build on existing `prune_max_bytes` (do not duplicate it):**
   - Reuse the existing remote `wslock` lane records, `.ws-prune-admission.lock`, and `.ws-prune` sidecar active-workspace protection in `cmd/ws-mcp/lock_remote_prune.go` rather than introducing a parallel eviction mechanism.
2. **Phase 1 — Filesystem free-space watermark (`prune_min_free_bytes`) + job-entry free-space warning (`warn_free_bytes`):**
   - Add additive T0 `omitempty` fields to `wslockremote.Profile` (`profile.go`, including the null-rejection whitelist at `profile.go:206-208`, preserving lenient `ParseProfiles` and strict `ValidateProfilesJSON` at `profile.go:180-183`) and `Control` start frame (`control.go`) plus `startRemotePruneWith` JSON argv (`remotePrunePayload` marshal/decode in `cmd/ws-mcp/lock_remote_prune_worker.go:49-82`, `:106`):
     - `prune_min_free_bytes` (`int64` bytes, `>= 0`, default `0` = disabled)
     - `warn_free_bytes` (`int64` bytes, `>= 0`, default `0` = disabled)
   - In the remote prune worker (`cmd/ws-mcp/lock_remote_prune.go`), precompute candidate sizes whenever `MaxBytes > 0 || MinFreeBytes > 0 || CacheMaxBytes > 0` (today gated on `o.MaxBytes > 0 && (!aux || c.staging)` at `lock_remote_prune.go:118`)—extending size precomputation to **every** candidate (including auxiliary/ephemeral workspaces) and pre-existing `.ws-prune-trash` directories whenever `MinFreeBytes > 0` so already-reclaimable bytes are never undercounted. Inside `.ws-prune.lock`/`.ws-prune-last` (and behind the landed Wave 2d `guard_processes` prune skip at `lock_remote_prune.go:205-213`), execute the landed sibling `261209-feat-w5090-remote-gocache-trimpath-and-prune`'s `.ws-go-build` unlink sweep (`remotePruneGoCache`, `lock_remote_prune_gocache.go:19`) **before** taking the watermark `statfs` snapshot so space reclaimed by Go build-cache trimming is already reflected in available bytes; `remotePrune` currently calls `remotePruneWorkspaces` before `remotePruneGoCache` (`lock_remote_prune.go:281-283`), so the snapshot must not be taken until that Go-cache sweep has completed.
   - **(3501) (technical, auto-confirmed) — Go-cache-first call order:** Call `remotePruneGoCache` before `remotePruneWorkspaces` in `remotePrune` (still under `.ws-prune.lock`/`.ws-prune-last` and after the guard skip), over splitting the watermark pass out of `remotePruneWorkspaces` behind a second `.ws-prune-admission.lock` acquisition - one call swap keeps a single short admission window per `aaba16b62` and leaves the watermark pass inside the existing quarantine/settle/restore flow. A Go-cache error must not skip the workspace, cache-subpath, `prune_max_bytes`, or watermark passes; both errors stay combined with `errors.Join`, and existing tests asserting `.ws-prune-notice` error order are updated for the new order. Then, after TTL, idle cache-subpath, and `prune_max_bytes` passes, query filesystem available bytes on `<RemoteRoot>` once via a portable, unit-testable `statfs` helper (no subprocess `df` spawn on the hot path, honoring `ai-docs/manuals/performance.md`).
   - **(3146) (technical, auto-confirmed) — Rename-safe watermark accounting & aggregate idle cache-subpath budget:** Because `quarantine` only moves directories into `.ws-prune-trash` via `os.Rename` during the short `.ws-prune-admission.lock` window (`aaba16b62`) and does not reclaim filesystem bytes until post-admission `os.RemoveAll`, track `reclaimable` bytes from pre-existing `.ws-prune-trash` plus all entries already quarantined by TTL (including ephemeral workspaces), cache-subpath, and `prune_max_bytes` passes, plus each newly quarantined idle workspace (`sizes[id]`), and quarantine oldest idle non-active non-protected workspace directories by LRU until `availBytes + reclaimable >= prune_min_free_bytes` or no eligible idle workspaces remain. NEVER evict active/in-use workspaces. After `admission.Close()`, legacy-worker settle/restore, and `os.RemoveAll` complete, verify free bytes via `statfs` (or evaluate the unsatisfied deficit when no trash was removed); if available bytes remain `< prune_min_free_bytes` (for example, active workspaces or external data hold the disk), record a clear diagnostic in `.ws-prune-notice` (temporary `.ws-prune-notice-*` is renamed to this bounded diagnostic: `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_worker.go#L85-L102`).
   - **(3145) (technical, auto-confirmed) — Fail-safe / fail-open `statfs` error handling & probe-safe entry check:** If `statfs` fails in the remote pruner when `prune_min_free_bytes > 0`, fail safe by skipping the watermark eviction pass (never blindly evicting workspaces without a free-space reading), preserving earlier TTL/cache/`prune_max_bytes` results, and appending the error via `errors.Join` so it is recorded in `.ws-prune-notice`. At remote worker entry (`cmd/ws-mcp/lock_remote_worker.go`, placed inside the `ControlStart` branch right after `ValidateStart` at `:142-147`, ahead of the Wave 2d entry guard check at `:148-163` and the `ModeProbe` return at `:164-166`, so `ModeProbe`, `ModeHold`, and `ModeRun` are all covered; the existing `sendNotice` helper at `:136-140` already emits `ControlNotice`), when `warn_free_bytes > 0`, run a single cheap `statfs` check against `<RemoteRoot>` or its nearest existing ancestor directory (skipping silently if no ancestor exists / `ENOENT` on a fresh host before `MkdirAll`, with zero subprocess spawn): if available bytes `< warn_free_bytes`, emit a non-blocking `wslockremote.Control{Type: wslockremote.ControlNotice, Text: ...}` warning (which `lock_remote_controller.go#L637-L642` surfaces to wakes/`lock_notice` and stderr without corrupting JSON control frames or blocking execution); if `statfs` returns a non-`ENOENT` error at entry, fail open by emitting a concise non-blocking `ControlNotice` diagnostic and continuing execution.
3. **Phase 2 — Optional idle-workspace build-cache subpath budget (`prune_cache_subpaths`, `prune_cache_max_bytes`) + Settings schema/i18n/docs:**
   - **(3144) (announced, auto-confirmed) — Idle non-active workspaces only:** Correct the draft heading (`idle/active` -> `idle-workspace`): build-cache subpath trimming strictly operates on idle non-active workspaces only, honoring Decision 2, Phase 2, and `aaba16b62` active-workspace protection; active/in-use workspaces are never mutated.
   - Add optional additive profile fields `prune_cache_subpaths` (validated relative subpath list such as `["target", ".cache"]`, rejecting absolute paths, `..`, control chars, or symlink escapes via `ValidateRelPath` + `remotePruneConfined` + `Lstat`, and added to the `profile.go:206-208` null-rejection whitelist) and `prune_cache_max_bytes` (`int64`, `>= 0`, default `0` = disabled) so the remote pruner can trim large build-cache subtrees inside idle non-active workspaces while keeping `<RemoteRoot>/.ws-go-build` exclusively owned by `261209-feat-w5090-remote-gocache-trimpath-and-prune`.
   - Per `(3146)`, `prune_cache_max_bytes` is a profile-wide aggregate budget across all configured `prune_cache_subpaths` in eligible idle non-active workspaces (matching `prune_max_bytes`'s profile-wide aggregate semantics). The cache-subpath pass runs after TTL cleanup and before `prune_max_bytes` and `prune_min_free_bytes`, ordered oldest-workspace-first by workspace last-use timestamp (`c.used`, tie-breaking by `prune_cache_subpaths` index then path). Each matched non-symlink/non-junction subpath root is quarantined into `.ws-prune-trash` via `os.Rename` inside the short `.ws-prune-admission.lock` window (obeying `aaba16b62`, never following symlinks/junctions so Wave 2d `remote_links` targets remain untouched, and participating in legacy-worker settle/restore), deducting trimmed bytes from both the workspace's `sizes[id]` and `total` before `prune_max_bytes` and `prune_min_free_bytes` evaluate. Because `remoteWorkspaceLastUse` falls back to workspace directory mtime when `Projects/<p>/.ws-prune/<name>` is absent (`lock_remote_prune_paths.go:130-148`) and renaming a top-level subpath updates that mtime, preserve the pre-trim `c.used` timestamp on marker-less legacy workspaces (restoring workspace dir mtime via `os.Chtimes` or writing the marker with pre-trim `c.used`) so subpath trimming never resets their TTL age.
   - Update `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` schema/help across all 11 locales, `wsi18n` tests, `ai-docs/manuals/ws-mcp.md`, and the shipped agent-facing optional runtime field list in `agents-plugin-wsflow/rsrc/exec-locked-setup.md:22` (host-neutral per `shipped-surface-boundary.md`, mirrored per `wsflow-mirroring.md`) (coordinating with Wave 2d and `261209-feat-w5090-remote-gocache-trimpath-and-prune`).
4. **Rejected alternatives:**
   - Folding generic multi-language storage watermarks into `261209-feat-w5090-remote-gocache-trimpath-and-prune` (rejected in `(3141)=a` to keep Go-cache work isolated and immediately shippable).
   - Relying on host `cron`/`systemd` (absent in container remote hosts).
   - Splitting the watermark pass out of `remotePruneWorkspaces` behind a second admission-lock acquisition (rejected in `(3501)`: a second admission window adds start-up contention and duplicates quarantine/settle/restore handling for no ordering benefit over the call swap).
   - Spawning `df` subprocesses per job (violates `ai-docs/manuals/performance.md` hot-path cost discipline).
   - Re-querying `statfs` after each in-filesystem `os.Rename` quarantine or running recursive deletion inside `.ws-prune-admission.lock` (rejected in `(3146)` because `os.Rename` does not free disk blocks until post-admission `os.RemoveAll`, and holding the admission lock across recursive deletion violates `aaba16b62`).
   - Per-workspace `prune_cache_max_bytes` caps instead of profile-wide aggregation (rejected in `(3146)` because N idle worktrees share one disk budget and per-workspace caps allow unbounded N×cap growth, inconsistent with `prune_max_bytes`).
   - Trimming cache subpaths inside active/in-use workspaces (rejected in `(3144)` because active builds would suffer data races and violate active-workspace protection).
   - Failing jobs or blindly evicting workspaces on `statfs` errors (rejected in `(3145)` because entry checks must be non-blocking and pruning must fail safe).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): Zero subprocess `df` spawns on job-entry or prune hot paths; use a portable `statfs` syscall helper.
- `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): Additive `omitempty` JSON fields only (T0); preserve JSON control-frame framing and old-worker compatibility.
- `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): Provide a unit-testable `statfs` abstraction; keep tests deterministic and compliant with the AST timer ratchet.
- `ai-docs/manuals/config-settings-ui.md` (`exec_lock_profiles.json`, `wsi18n`): Keep schema, help text, and all 11 locale tables aligned so `Settings|Manifest` drift checks pass.
- `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`): Never name repo-local hosts or profile names (`w5090`, `libhbs`, `devenv`) in shipped help text, schema descriptions, or notices.
- `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`): Document new `exec.lock_profiles` fields and prune/warning semantics.

## Prior Decisions

- aaba16b62 (2026-12-09, commit): "Startup can wait only on the metadata/snapshot/rename window, never recursive deletion; deterministic tests cover both interleavings." — bearing: constrains
- 1bcecaa17 (2026-12-09, commit): "Settled owner decisions (3120)=b, (3142)=a, and (3141)=a captured in ## Decisions with T0 compatibility grading and rejected alternatives." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockremote/profile.go, control.go; agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go, lock_remote_prune_worker.go, lock_remote_worker.go, lock_remote_controller_options.go; locale strings, agents-plugin-wsflow/rsrc/exec-locked-setup.md, and ai-docs/manuals/ws-mcp.md |
| scope.surface | cross-module | exported Profile/Control fields cross configuration, controller, remote worker, and detached pruner boundaries |
| scope.new_public_symbol | yes | additive exported Profile/Control fields for prune_min_free_bytes, warn_free_bytes, prune_cache_subpaths, prune_cache_max_bytes |
| scope.new_type_contract | yes | additive JSON profile and Control start fields with byte limits and relative-path validation |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_test.go, lock_remote_prune_integration_test.go; agents-plugin-tool/internal/wslockremote/prune_start_test.go; internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | read remotePrune, remotePruneConfined, startRemotePruneWith, ControlNotice handling and supplemental locale loader |
| complexity.side_effect_risk | high | destructive remote workspace/cache eviction shares admission and legacy-worker protection mechanisms |
| risk.correctness | high | renames do not reclaim filesystem space until recursive deletion; concurrent admission and mixed-version snapshots must remain safe |
| risk.fit | moderate | preserve existing bounded diagnostics, metadata-only admission window, and sibling Go-cache ownership |
| risk.test | high | existing LRU tests lack filesystem-watermark and entry-warning coverage; portable failure and concurrency cases require additions |
| risk.security_or_contract | high | relative subpath and symlink confinement govern deletion; exported JSON fields require mixed-version checks |

## Phases

### Phase 1: Filesystem Watermark LRU Eviction (`prune_min_free_bytes`) and Entry `statfs` Warning (`warn_free_bytes`)

1. Add `prune_min_free_bytes` and `warn_free_bytes` (validated `>= 0`, `omitempty`, plus null-rejection whitelist entries in `profile.go:206-208`, preserving lenient `ParseProfiles` / strict `ValidateProfilesJSON`) to `wslockremote.Profile`, `Control` start frames, `lock_remote_controller_options.go`, and `startRemotePruneWith` argv.
2. Implement a portable, unit-testable `statfs` available-bytes helper (no `df` subprocess).
3. Extend `cmd/ws-mcp/lock_remote_prune.go` to precompute sizes for all candidates (including auxiliary/ephemeral workspaces) and pre-existing `.ws-prune-trash` when `MinFreeBytes > 0`, move the landed sibling's `.ws-go-build` sweep (`remotePruneGoCache`, today invoked after `remotePruneWorkspaces` at `lock_remote_prune.go:281-283`) ahead of `remotePruneWorkspaces` per `(3501)` so it completes before the watermark `statfs` snapshot, quarantine oldest eligible idle non-active workspaces using precomputed `reclaimable` accounting inside `.ws-prune-admission.lock` until `availBytes + reclaimable >= prune_min_free_bytes` or none remain (skipping watermark eviction fail-safely with `.ws-prune-notice` if `statfs` errors), and verify post-deletion free space to record `.ws-prune-notice` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_worker.go#L85-L102`) when active/external usage prevents meeting the watermark.
4. Add the non-blocking `warn_free_bytes` entry `statfs` check in `cmd/ws-mcp/lock_remote_worker.go` right after `ValidateStart` (`:142-147`, before the Wave 2d guard check at `:148-163`, covering `ModeProbe`/`ModeHold`/`ModeRun`), querying `<RemoteRoot>` or its nearest existing ancestor (silently skipping `ENOENT` on fresh hosts, emitting `wslockremote.Control{Type: wslockremote.ControlNotice, Text: ...}` on low free space or non-`ENOENT` `statfs` errors without blocking execution or corrupting JSON control frames), plus unit tests covering watermark eviction, Go-cache-first ordering with joined errors, ephemeral/trash reclaimable accounting, active-workspace protection, `statfs` errors, unsatisfied-watermark notice, and entry warning across modes.

### Phase 2: Build-Cache Subpath Budget (`prune_cache_subpaths`, `prune_cache_max_bytes`), Settings Schema, i18n, and Docs

1. Add validated `prune_cache_subpaths` (rejecting absolute paths, `..`, control chars, and symlink/junction escapes; added to the `profile.go:206-208` null-rejection whitelist) and `prune_cache_max_bytes` (`>= 0`, `omitempty`) to `wslockremote.Profile`, `Control`, `startRemotePruneWith`, and `cmd/ws-mcp/lock_remote_prune.go` to trim configured cache subpath roots across idle non-active workspaces under a profile-wide aggregate cap in oldest-workspace-first LRU order (quarantining via `os.Rename` into `.ws-prune-trash` inside `.ws-prune-admission.lock`, preserving pre-trim `c.used` on marker-less legacy workspaces so TTL age is not reset, deducting trimmed bytes before `prune_max_bytes`/`prune_min_free_bytes`, never following symlinks/junctions, and leaving `<RemoteRoot>/.ws-go-build` to `261209-feat-w5090-remote-gocache-trimpath-and-prune`).
2. Update `exec_lock_profiles.json` schema/help across all 11 locales in `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json`, embedded directly by `agents-plugin-tool/internal/wsi18n/i18n.go#L34-L35`; `generate-package-assets.py` packages wsflow inputs rather than these locale strings (agents-plugin-tool/scripts/generate-package-assets.py#L15-L18).
3. Update `ai-docs/manuals/ws-mcp.md` and the optional runtime field list in `agents-plugin-wsflow/rsrc/exec-locked-setup.md:22` (host-neutral; the gitignored packaged assets are regenerated by the Verification jobs before the `./internal/wspackage` and `./internal/mcp` tests), and run `Settings|Manifest` and `wsi18n` parity tests.

## Verification

Run verification on `w5090` via `ws/exec.locked` (never local `go test`). `exec.locked` no longer accepts a `lane` argument (retired by `261210-feat-exec-locked-adaptive-elastic-pool`, develop `b728e9d091`; one adaptive default pool). The `w5090` job runs under dash with a 1024 soft FD limit, so each command exports the toolchain paths, raises the FD limit, rebuilds frontend/package assets in the same job, then runs `generate-package-assets.py --check` as a determinism guard (CI order, `.github/workflows/ws-mcp-ci.yml:154-155`; generated package outputs are gitignored, so the shipped `exec-locked-setup.md` edit is gated by the `./internal/wspackage` and `./internal/mcp` tests) before the full suites:

1. **Phase 1 & 2 targeted unit/i18n/settings tests:**
   ```text
   ws/exec.locked(
     profile: "w5090",
     sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow", "scripts", ".github", ".agents", ".claude-plugin"],
     sync_mode: "incremental",
     cmd: "export PATH=\"$HOME/.local/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH\"; export LD_LIBRARY_PATH=\"$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\"; ulimit -n 65536 2>/dev/null || true; cd agents-plugin-tool && node frontend/build.mjs --install && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wslockremote ./cmd/ws-mcp ./internal/wsi18n ./internal/mcp ./internal/wspackage"
   )
   ```
2. **Final `-race` verification gate:**
   ```text
   ws/exec.locked(
     profile: "w5090",
     sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow", "scripts", ".github", ".agents", ".claude-plugin"],
     sync_mode: "incremental",
     cmd: "export PATH=\"$HOME/.local/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH\"; export LD_LIBRARY_PATH=\"$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\"; ulimit -n 65536 2>/dev/null || true; cd agents-plugin-tool && node frontend/build.mjs --install && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check && env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wslockremote ./cmd/ws-mcp ./internal/wsi18n ./internal/mcp ./internal/wspackage"
   )
   ```

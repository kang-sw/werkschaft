---
title: "wsconfig RAM 스냅샷 별칭 경로(8.3·심볼릭 링크) 동기 갱신·무효화 보강"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: companion fixture fix that surfaced this latent production cache weakness
---

# Alias-Aware Sync Publish and Invalidation in wsconfig RAM Snapshot Cache

## Background

During `claude.xlarge` adversarial verification (`id:frisbeebobbedmutinywaking`) of CI soak Run 1 Cluster B (`TestCompanionBrainPersonaDriftPropagatesWithoutHandoff`), source inspection revealed a latent, bounded weakness in `agents-plugin-tool/internal/wsconfig/ram_snapshot.go`:

- RAM config snapshots are keyed by `filepath.Clean(path)` (`ram_snapshot.go:122-127`).
- When a reader opens a repo-scope config via a canonical path (e.g., `EvalSymlinks`-resolved path from `canonicalSetupRoot` / `PlainRoot`), the native directory watch is marked healthy and trusted until an OS file event arrives (`ram_snapshot.go:157-162`).
- Synchronous writes (`publishConfigPath` at `ram_snapshot.go:323-337`) and explicit invalidations (`InvalidatePath` at `:213-223`) only touch the snapshot key matching the writer's exact spelling; if `previous == nil`, `publishConfigPath` returns early without updating an alias entry pointing to the same canonical directory. Cross-process notifications (`config.go:966-967` -> `notify.go:147-160` -> `wsdashboard/config_changed.go:103-111`) likewise transmit the raw spelling.
- Primary production config writers (`config.tune` via `mcp/server_config.go:85-93`, dashboard `wsdashboard/config_routes.go:255-263`) already share canonical key-store/registry roots, and non-canonical alias entries are deliberately capped at 2s staleness (`ram_snapshot.go:86-96`), so this never causes permanent split-brain. However, callers that pass non-canonical roots (`cmd/ws-mcp/hosted_cli.go:53-63`, `wsagent/tier_bundle.go:26`) or external alias writers can experience up to 2s or watch-latency staleness.

## Constraints

- **Compatibility tier:** T0 transparent (internal in-process RAM cache key fan-out and/or caller root canonicalization; no wire, config file, or on-disk schema change).
- **Performance guardrail (`ai-docs/manuals/performance.md`):** Hot read paths must **not** call `filepath.EvalSymlinks` on every read. Any alias matching must reuse bounded, leased canonical-directory metadata (such as the existing `canonicalNotifyKey` cache) so steady-state read I/O remains zero-stat / zero-symlink-resolution.
- **Required implementation manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/release-compatibility.md`

## Open Decision Queue

Last ID: (4587)

- (4587) [open] [technical] Strategy for alias-aware config snapshot updates and caller canonicalization
  - Fan out `publishConfigPath` and `InvalidatePath` across every known snapshot entry sharing the same canonical directory using the leased `canonicalNotifyKey` cache (zero per-read `EvalSymlinks`), AND canonicalize `RepoRoot` at the two non-canonical callers (`cmd/ws-mcp/hosted_cli.go:53-63`, `wsagent/tier_bundle.go:26`), over adding `EvalSymlinks` on every cache read or canonicalizing callers alone - protects both in-process alias callers and cross-process raw-spelling notifications with zero hot-read I/O overhead.

## Phases

### Phase 1: Make `wsconfig` RAM snapshot publish/invalidation alias-aware without hot-read symlink I/O

Once `(4587)` is confirmed:
- Extend `publishConfigPath` and `InvalidatePath` in `agents-plugin-tool/internal/wsconfig/ram_snapshot.go` to match and update/invalidate every active snapshot key sharing the same canonical directory via cached canonical key metadata.
- Canonicalize `RepoRoot` in `cmd/ws-mcp/hosted_cli.go` and `wsagent/tier_bundle.go` where appropriate.
- Add unit tests proving synchronous visibility when a writer uses a symlinked (or alias) path and a reader holds a healthy watch on the canonical path (and vice versa), plus a file-operation / `EvalSymlinks` guard confirming zero extra symlink resolutions on steady-state hot reads.

#### Verification
- `go test -race -count=1 ./internal/wsconfig ./internal/wsagent ./cmd/ws-mcp` (targeted alias-invalidation and hot-read tests).
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

---
title: "상단 바 Git 상태 배지 워크트리 단위 유휴 캐시 유지 및 동일 워크트리 전환 깜빡임 방지"
---

# Topbar Git badge worktree retention and no-flicker on same-worktree switch

## Background

The dashboard topbar git badge (`.tph-gdiff`, fed by the hidden `#gitdata`
carrier) disappears and reappears on session switches, and the server
re-reads git more often than necessary when a page disconnects and reconnects
to the same worktree.

Verified current behavior:

- `agents-plugin-tool/internal/wsdashboard/gitbadge.go`: `gitWatcher`
  (`gitbadge.go:297`) keeps one `gitRoot` per watched root and runs one
  goroutine per root (`run`, `gitbadge.go:456`). `viewed` (`gitbadge.go:527`)
  deletes the root from `g.roots` once `viewers` reaches 0, and `badge`
  (`gitbadge.go:440`) then returns `gitPending` until a new viewer triggers a
  fresh read. So a disconnect → swap → reconnect cycle discards the last
  read and the metadata gate (`gitReadGate`, `git_metadata.go:22`) and
  re-spawns `git` even when nothing changed.
- The current map key is only `gitKey` (`gitbadge.go:348`):
  `filepath.Clean(root)`. It does not canonicalize symlinks, case, separators,
  or subdirectory spellings of the same worktree, and it does not use
  `resolveGitDirs` (`git_metadata.go:71`), which already resolves a root's
  admin/common git directories and fingerprints per-worktree metadata.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:484`
  (`r-git`): `#gitdata` carries `data-state`, counts, branch, upstream, and
  `data-at`, but **no worktree identity**. The only root-ish identity on
  `<html>` is `data-project`, rendered only when
  `{{if and .SysOpen .Project}}` (`dashboard.tmpl:50`), so non-`SysOpen`
  sessions have no reliable identity for the client to compare. The
  unconditional `data-worktree` on `<html>` is the session's worktree name,
  not a canonical root key.
- `agents-plugin-tool/frontend/src/lib/topbar-git-diff.ts`: `readGitData`
  returns `null` for any `data-state` other than `ok`, and `mount`'s `sync`
  removes the `.tph-gdiff` element whenever there is no data. A
  `data-state="pending"` swap therefore removes the indicator even when the
  new session is in the same worktree and the previous counts are still
  valid — the flicker. `dashboard-session-swap.js:227` also rewrites region
  `innerHTML` unconditionally on swap.
- `agents-plugin-tool/internal/wsdashboard/fragment_switch_read.go:46` calls
  `d.git.badge(view.Project)` for switch reads, and `sse.go` documents that
  region swaps are hash-gated on the wire; the flicker is a client-side
  interpretation of `pending`, not a wire duplication.

Goal: retain the last badge (and its metadata gate) per canonical worktree
in a bounded, passive RAM cache after viewers hit 0, and make the client
hold the previous indicator only while the pending carrier is provably the
same worktree — so same-worktree switches do not flicker, different-worktree
switches never show stale counts, and no redundant `git` spawns occur within
the retention window.

## Decisions

### (6503) — Confirmed `a`: server retention + client no-flicker, targeting v0.56.1

Implement both layers:

1. **Server:** bounded idle badge retention plus a canonical per-worktree
   cache key in `gitbadge.go` / `git_metadata.go`. When the last viewer of a
   root leaves, keep the last `GitBadge` and its `gitReadGate` in a bounded
   RAM cache (TTL + entry cap, O(1) eviction) instead of dropping the root
   outright; a reconnect within TTL reuses the retained read and gate, so no
   redundant `git` spawn occurs when the metadata stamp is unchanged.
2. **Client:** same-worktree stale-while-revalidate (SWR) no-flicker
   protection in `frontend/src/lib/topbar-git-diff.ts`. While
   `data-state="pending"`, keep the previous `.tph-gdiff` only when the
   incoming carrier's worktree identity matches the identity that produced
   the displayed indicator; clear it immediately on any identity mismatch or
   missing identity.

Target release: `v0.56.1`, post-`v0.56.0` cut.

Rejected:

- `(6503)=b` — server-only retention without client defense-in-depth: the
  first render after a cold start or a swap that still yields `pending`
  would still flicker, and a stale indicator could survive a worktree change
  if the server path regressed.
- `(6503)=c` — defer / no-op: leaves both the redundant `git` spawns on
  Windows (AV-amplified syscall cost) and the visible flicker in place.

### (6508) — Confirmed `ok` `[announced]`: T0 compatibility and standalone placement

This work is T0 transparent: an internal daemon RAM cache plus a dashboard
topbar DOM attribute/sync change only, with no MCP, store, or cross-version
wire break. It is a standalone `todo/` ticket under
`261222-feat-topbar-git-badge-worktree-retention-and-no-flicker`, scoped to
`v0.56.1`.

Citation: `AGENTS.md` Compatibility Tiers (T0 transparent) &
`ai-docs/manuals/release-compatibility.md`; standalone ticket required by
`AGENTS.md` Surgical-only Delegation Gate (`>2` files across Go +
TypeScript + tests).

### (6509) — Confirmed `ok` `[technical]`: bounded retention keyed by canonical worktree identity; identity-gated client SWR

Retain the last git badge and metadata gate per canonical worktree identity
in a bounded RAM cache (TTL + entry cap, O(1) eviction) after viewers hit 0
in `gitbadge.go`, keeping the canonical per-worktree key distinct across
linked worktrees via `resolveGitDirs` + `Abs`/`EvalSymlinks`/case-folding on
Windows. Gate client-side stale-while-revalidate on `data-state="pending"`
in `frontend/src/lib/topbar-git-diff.ts` strictly by matching worktree
identity (plus skipping redundant git region `innerHTML` rewrites when hash
unchanged if safe). Bounded passive RAM retention obeys `performance.md`
Rules 1/5/6/9 without goroutine/RAM leaks, and worktree-keyed client SWR
prevents cross-worktree count bleed.

Rejected:

- Keeping watcher goroutines permanently alive for idle worktrees: leaks
goroutines (and their periodic reads) for every worktree ever visited,
violating the bounded/passive retention rule.
- Blindly holding `.tph-gdiff` across any `pending` state: shows the previous
worktree's diff counts next to the new worktree's branch on cross-worktree
switches.

## Constraints

- `ai-docs/manuals/performance.md` — Rules 1, 5, 6, 9: bounded hot RAM cache
  with TTL + entry cap and O(1) expiry/eviction; passive retention only (no
  goroutine kept alive per idle worktree); minimize redundant `git` spawns,
  which cost 10–100x on Windows under AV. The retained cache must not grow
  without bound as distinct worktrees are visited.
- `ai-docs/manuals/frontend-authoring.md` — client changes stay in the
  existing module/lifecycle shape (`mount` observer + keyed patching); no
  polling, no new timers for the SWR hold.
- `ai-docs/manuals/dashboard-style.md` — no visual redesign; only the
  retention/hold behavior of the existing `.tph-gdiff` indicator changes.
- `ai-docs/manuals/testing.md` — unified wait criteria (`wstestutil.Wait*`,
  global 1m local / 3m CI budget); no raw sleeps or per-test timeout
  literals in new or modified tests.
- `ai-docs/manuals/release-compatibility.md` — T0 only: internal daemon RAM
  cache plus a dashboard DOM attribute/sync change. No MCP tool, store
  shape, or cross-version wire change; old binaries ignore the new
  attribute and behave as before.
- `ai-docs/manuals/shipped-surface-boundary.md` — no user-facing copy is
  added; any new strings are internal identifiers only.
- Invariant — linked-worktree separation: distinct linked worktrees sharing
  one `.git` common dir MUST keep separate badge cache entries, because
  `HEAD`, index, and working-tree status differ per linked worktree. The
  canonical key must therefore be derived from the worktree's own admin
  directory (via `resolveGitDirs`), not from the common dir alone.
- Invariant — same-worktree deduplication: different path spellings,
  separators, symlinks, case variants (Windows), and subdirectory roots of
  the SAME worktree MUST map to one canonical key (Abs + EvalSymlinks +
  case-folding on Windows, after `resolveGitDirs` resolution).
- Invariant — cross-worktree safety: switching sessions across DIFFERENT
  worktrees MUST clear stale `.tph-gdiff` immediately on `pending`; the
  previous worktree's `?N`/`*N` counts must never be shown next to the new
  worktree's branch.
- Invariant — freshness: explicit refresh (`POST /s/<reply-id>/git`),
  `watchFresh`, a metadata stamp change, and the 5-minute safety deadline
  (`gitSafetyInterval`) continue to force fresh reads; retention never locks
  in stale data.
- NEVER hardcode remote profile names (e.g. `w5090`) in tracked tickets.

## Phases

### Phase 1: Server canonical per-worktree key and bounded idle retention

Goals:

- Replace the `filepath.Clean`-only `gitKey` with a canonical per-worktree
  key built on `resolveGitDirs` + `filepath.Abs` + `EvalSymlinks` +
  Windows case-folding, keyed by the worktree's own admin directory so
  linked worktrees stay distinct while spellings of one worktree dedupe.
- On the last viewer leaving (`viewed` path), retain the last `GitBadge`
  and its `gitReadGate` in a bounded RAM cache with a TTL and an entry cap
  with O(1) eviction; stop the per-root goroutine as today (passive
  retention, no idle goroutines). Reconnect within TTL reuses the retained
  badge/gate and re-reads only when the metadata stamp changed, the safety
  deadline passed, or the read was forced.
- `badge()` returns the retained badge instead of `gitPending` when a
  retained entry for the canonical key is within TTL; expired or evicted
  entries fall back to today's `pending` behavior.
- Explicit invalidation: a forced refresh, `watchFresh`, stamp change, or
  safety deadline discards/refreshes the retained entry exactly as a live
  watcher would.

Deferred scope: no change to `readGitBadgeWith`'s porcelain read, the
`gitReadInterval`/`gitRefreshGap` pacing, or the rail worktree-list exception.

Verification: `agents-plugin-tool/internal/wsdashboard/gitbadge_test.go`
and `git_visible_resume_test.go` (existing files) prove zero redundant
`git` spawns across disconnect → swap → reconnect within TTL (counting
runner invocations), canonical path deduplication (symlink / case /
separator / subdirectory spellings), linked-worktree separation (two
worktrees sharing a common dir keep distinct badges), TTL/cap eviction,
and explicit invalidation via refresh / stamp change / safety deadline.
Use the existing fake-clock / injected `after`/`now`/`probe` seams and
`wstestutil.Wait*`; no raw sleeps.

### Phase 2: Client same-worktree SWR no-flicker

Goals:

- Propagate a canonical worktree identity to the client on `#gitdata`
  (`r-git` in `dashboard.tmpl`), rendered for **all** sessions — not gated
  on `SysOpen` like `<html data-project>` — so `topbar-git-diff.ts` can
  compare identities regardless of viewer. (If the server-side canonical
  key from Phase 1 is reused, emit it as a `data-worktree-key` attribute on
  `#gitdata`; record the exact attribute name in the phase Result.)
- In `frontend/src/lib/topbar-git-diff.ts`, hold the previous `.tph-gdiff`
  across `data-state="pending"` only when the incoming carrier's worktree
  identity matches the identity that produced the displayed indicator.
  Mismatched or missing identity clears the indicator immediately. An `ok`
  carrier always replaces the indicator by key as today.
- If safe, skip redundant git-region `innerHTML` rewrites in
  `dashboard-session-swap.js` when the region hash is unchanged; keep this
  optional and do not regress the existing hash-gated SSE path.

Deferred scope: no change to `diffParts`/`diffTitle` content, the branch
pill, or the Git page/drawer.

Verification: unit tests in `frontend/src/topbar-git-diff.test.ts` (the
actual existing test file location) covering same-worktree pending hold,
different-worktree pending clear, missing-identity clear, and `ok`
replacement; then `node frontend/build.mjs --install`,
`npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`,
and `go test ./internal/frontendcontract ./internal/wsdashboard` (run from
`agents-plugin-tool/`), plus the Phase 1 Go tests.

Dependencies: Phase 2's identity attribute should reuse Phase 1's
canonical key when both land together; if Phase 1 is not yet landed, Phase 2
must define the attribute from the same canonicalization rules and the
Phase 1 Result must confirm the two agree.

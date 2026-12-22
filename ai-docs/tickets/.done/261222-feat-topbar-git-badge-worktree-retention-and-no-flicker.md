---
title: "상단 바 Git 상태 배지 워크트리 단위 유휴 캐시 유지 및 동일 워크트리 전환 깜빡임 방지"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: bd303b86fa5643af
sage-review-design-reviewed: bd303b86fa5643af
completed: 2026-12-22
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
  `filepath.Clean(root)`. It performs host-native lexical cleaning, but does not canonicalize
  symlinks, Windows case, or subdirectory spellings of the same worktree
  (`agents-plugin-tool/internal/wsdashboard/gitbadge.go#L347-L348`), and it does not use
  `resolveGitDirs` (`git_metadata.go:71`), which already resolves a root's
  admin/common git directories and fingerprints per-worktree metadata.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:484`
  (`r-git`): `#gitdata` carries `data-state`, counts, branch, upstream, and
  `data-at`, but **no worktree identity**. The only root-ish identity on
  `<html>` is `data-project`, rendered only when
  `{{if and .SysOpen .Project}}` (`dashboard.tmpl:50`), so non-`SysOpen`
  sessions have no reliable identity for the client to compare. The
  `data-worktree` on `<html>` is conditional on nonempty `.Worktree`
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L50`), and is the session's worktree name,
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

(6522) — Confirmed `ok` `[announced]` acknowledgement:

supersedes 6a68404cebb336e0e6ae5a3517e3f9dfb836ce2e: replace last-viewer badge disposal with bounded passive badge/gate retention to avoid redundant Git spawns and same-worktree flicker, while preserving forced refresh and safety deadlines.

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

### (6520) — Auto-confirmed `[technical]`: separate identity from operational paths

Use the canonical admin-directory key only for identity and cache ownership;
retain the operational worktree root separately for probe/read/changed calls.
Keep complete metadata fingerprinting out of hot identity lookups. This follows
the design reviewer's autonomous safeguard and preserves existing read semantics.

Rejected: passing the canonical admin-directory key as the Git working directory;
that directory is not the worktree whose status the badge represents.

### (6521) — Auto-confirmed `[technical]`: ordinary restore is not forced refresh

Restore an ordinary watch with a non-forced initial probe so the retained gate
can suppress unchanged reads. Preserve forced reads for `watchFresh` and explicit
refresh. This follows the design reviewer's autonomous safeguard and keeps the
confirmed no-redundant-spawn and freshness requirements compatible.

Rejected: treating every restored worker wake as forced; it bypasses the retained
gate and reintroduces redundant Git spawns.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- `ai-docs/manuals/performance.md` — Rules 1, 5, 6, 9: bounded hot RAM cache
  with TTL + entry cap and O(1) expiry/eviction; passive retention only (no
  goroutine kept alive per idle worktree); minimize redundant `git` spawns,
  because file syscalls cost 10–100x on Windows under AV
  (`ai-docs/manuals/performance.md#L7-L10`). The retained cache must not grow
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
- NEVER hardcode remote profile names in tracked tickets.

## Prior Decisions

- 76c3fbec8f (2026-11-29, commit): "T0 transparent compatibility: zero schema, wire, MCP tool, /mcp hello, or on-disk format changes; existing readers/writers and direct gitMetadataStamp(root) keep identical contracts." — bearing: constrains
- 60347cacc9 (2026-12-03, commit): "Unmerged entries still count in Modified (Git page parity) and additionally in Conflicted." — bearing: constrains
- 261116-feat-ws-daemon-hub-first-polling (2026-11-16, commit): "Phase 3 of 261116-feat-ws-daemon-hub-first-polling, based on owner-assigned develop 9da24fcbb." — bearing: supports
- 6a68404cebb336e0e6ae5a3517e3f9dfb836ce2e (2026-11-08, commit): "One goroutine per watched root owns every read, keyed by the cleaned root: shared roots share reads and no two git runs of a root overlap." — bearing: constrains
- 261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui (2026-12-18, Decisions): "**(5541) Non-git fallback badge (derived strictly from resolved mode metadata):" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/gitbadge.go, git_metadata.go, assets/dashboard.tmpl; agents-plugin-tool/frontend/src/lib/topbar-git-diff.ts and existing tests |
| scope.surface | cross-module | Server GitBadge and r-git carrier feed frontend readGitData and mount; optional dashboard-session-swap.js change |
| scope.new_public_symbol | unknown | No new exported symbol named; canonical key helper visibility is unspecified |
| scope.new_type_contract | yes | Phase 2 adds canonical worktree identity to the r-git DOM carrier consumed by the client |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/gitbadge_test.go, git_visible_resume_test.go; agents-plugin-tool/frontend/src/topbar-git-diff.test.ts |
| complexity.reuse_points | confirmed | resolveGitDirs, gitReadGate, gitWatcher after/now/probe seams, mount MutationObserver and keyed patching |
| complexity.side_effect_risk | moderate | Cache lifecycle changes goroutine termination, reconnect admission and forced refresh behavior |
| risk.correctness | high | Canonical aliases must dedupe without merging linked worktrees; gate ownership must survive worker termination safely |
| risk.fit | moderate | Existing watcher and client observer support the route; canonical admin identity must remain distinct from the worktree path used to read git |
| risk.test | high | Fake-clock TTL/cap and concurrency tests plus Windows aliases, linked worktrees and client swap coverage are required |
| risk.security_or_contract | moderate | Additive T0 DOM identity contract must never retain counts across mismatched or missing worktree identities |

## Phases

### Phase 1: Server canonical per-worktree key and bounded idle retention

Goals:

- Replace the `filepath.Clean`-only `gitKey` with a canonical per-worktree
  key built on `resolveGitDirs` + `filepath.Abs` + `EvalSymlinks` +
  Windows case-folding, keyed by the worktree's own admin directory so
  linked worktrees stay distinct while spellings of one worktree dedupe.
  Keep an operational worktree root separate from that identity for
  `probe`/read/`changed` calls; avoid full metadata fingerprinting on hot
  identity lookups.
- On the last viewer leaving (`viewed` path), retain the last `GitBadge`
  and its `gitReadGate` in a bounded RAM cache with a TTL and an entry cap
  with O(1) eviction; stop the per-root goroutine as today (passive
  retention, no idle goroutines). Reconnect within TTL reuses the retained
  badge/gate and re-reads only when the metadata stamp changed, the safety
  deadline passed, or the read was forced. An ordinary restored watch uses a
  non-forced initial probe; `watchFresh` and explicit refresh still force reads.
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
Also verify operational reads use the worktree root rather than the admin
identity, alias watchers receive wake delivery, and ordinary restored watches
suppress unchanged reads while `watchFresh` remains forced.
Use the existing fake-clock / injected `after`/`now`/`probe` seams and
`wstestutil.Wait*`; no raw sleeps.

### Result (8106e419d6) - 2026-12-22

The badge watcher identifies each worktree by its canonical Git admin
directory, keeping the working directory for Git operations and the existing
lexical `gitKey` for other caches and wake tokens. The server supplies an
opaque SHA-256 digest in `GitBadge.WorktreeKey`. Unresolved identities get
an empty key and no idle retention. A bounded map and list retain up to 64
badges and read gates for ten minutes without idle workers.

The initial visible session WebSocket watch now uses the ordinary gate.
Visibility resume and explicit refresh still force reads. The review fixes
in `2a3ce5214f` wake a returning alias with the current badge, cache identity
per page source to avoid filesystem work on repeated hidden renders, and
check linked worktree paths independently of the lookup helper.

Verification on macOS passed 62 focused dashboard tests under `-race` plus
`TestTestwaitRatchet` and `TestWindowsTestStaticGuards`, with zero skips or
warnings. Coverage includes a counting Git runner with zero extra commands
on unchanged reconnect, a WebSocket fragment switch, alias and linked
worktree behavior, expiry, eviction, forced reads and the safety deadline.
`go vet ./internal/wsdashboard` passed. Native Windows path variants remain
for Windows CI. The new alias registration test now uses the shared wait
budget (`e99bc2df82`). Its isolated race run and both static guards passed
again after the wait change. All four full review lenses cleared the server
repairs through `2a3ce5214f`. The integrated review will include the
subsequent test-only wait correction.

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

### Result (379fb9c109) - 2026-12-22

`#gitdata` carries the server's opaque `data-worktree-key` for every
resolved worktree, regardless of `SysOpen`. Unresolved identities omit the
attribute. The observer reattaches the same indicator and children before
paint on a matching pending swap. Missing or mismatched keys on pending,
errors, missing elements and clean results clear the hold. Each successful
render updates identity even when the displayed counts stay the same.
The optional session-swap rewrite optimization was unnecessary. The observer
handles replacement directly and keeps the existing stream hash behavior.

T0 compatibility follows from the optional attribute in `dashboard.tmpl:484`.
The older reader (`9d31591914`, `topbar-git-diff.ts:37-51`) reads only named
fields and ignores it. The new observer (`topbar-git-diff.ts:121-137`) still
shows successful counts from older pages and clears on pending without a key.
`gitbadge.go:89` excludes the digest from JSON. No persistent data changes
or recovery steps are needed.

From `agents-plugin-tool/`, `node frontend/build.mjs --install` built 95
bundles with one existing size warning for the unrelated `remote-chat.mjs`.
`npm run --prefix frontend verify` passed 7,395 tests with six opt-in
Chromium skips. Package asset generation and `--check` passed. The untagged
`frontendcontract` and `wsdashboard` suites plus the two wait and Windows
guards passed 4,087 top-level tests with eight fixture or opt-in skips. Neither
suite emitted warnings. In isolated Chromium the worktree bundle and CSS
passed 14 before-paint checks including matching and mismatched swaps,
in-place updates, older carriers, and invalidation. No shared daemon swap
or broad browser sweep was run.

Full independent correctness, fit, test and performance review cleared
`9d31591914..379fb9c109` with four clean receipts and no open findings.

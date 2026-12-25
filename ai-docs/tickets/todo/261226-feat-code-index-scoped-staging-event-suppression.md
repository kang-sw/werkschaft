---
title: "Windows 코드 인덱스: 범위 지정 쓰기 임시 파일 이벤트 억제"
related:
  261225-feat-code-index-warm-refresh-and-win-v3-verify: origin; Office V3 verification of (8045) and (8050)
---

# Suppress code index refresh work caused by scoped write staging files on Windows

## Background

On Office Windows V3 at `be478a193b`, the first `fs.grep` after an in-place `AuthorityFull` edit took 55.34 ms p95, but after a scoped (`AuthorityWorkdirWrite`) replacement edit it took 557.60 ms p95 (n=40 each; companion rerun 56.87 ms vs 433.33 ms). Every edit stayed visible. The root watcher generation rose by +3 per in-place edit and +8 per scoped edit. The scoped figure misses the advisory <100 ms target recorded under (8045) in the origin ticket.

A changed scoped target takes the replacement path: on Windows it exclusive-creates a random sibling `.ws-write-<32hex>` under the pinned parent and renames it into place. The delivered sibling name currently enters the watcher hints. It has no grammar, so targeted refresh rejects it as an unknown path and falls back to an ordinary `git status`. A foreground search can also wait behind a prefetch running that status. The fallback counters only count watcher and HEAD failures, so an empty fallback map does not exclude these normal Git scans. A code trace (origin ticket worker, 2026-12-25) is consistent with this explanation but did not prove it end to end. Phase 1 step 1 confirms event names, the status initiator and wait time before implementation.

Evidence: Office RTM packet 2026-12-25 14:52Z, section 5 (`slice4-office-v3-rtm-1452Z.md` in the Home Main scratch; summarised here).

## Decisions

- **(8133) Compatibility tier T0 against `v0.56.2` (`(7605)=ok`):** Confirmed by Owner. Citation: `AGENTS.md` `### Compatibility Tiers`. The hook and registration live in process only, with no wire, store, manifest, configuration, or durable intent change.
- **(8134) First-implementation scope: Windows MCP `fs.write` and `fs.edit` only (`(7606)=a`):** Confirmed by Owner. Suppress proven staging events for Windows MCP `fs.write` and `fs.edit` only, leaving other callers unchanged. *Rejected:* `(8134)` (b) also streamed writers and other platforms (only Windows has the subtree watcher delivering these events, and on Darwin the private ACL staging directory may be created before the proposed hook could register it).
- **(8135) Synchronous registration with drain-then-retire outside write authority (`(7607)=ok`):** Confirmed by Owner. Register synchronously at staging-name selection, with MCP finishing (drain, then retire) outside write authority on every exit path (exact ownership and lock order to be confirmed during design review before coding). *Rejected:* a hook returning a release function with a success/failure disposition (synchronous registration with explicit MCP finish keeps lock order explicit and lets failure paths restore conservative invalidation).
- **(8136) Acceptance gate: scoped p95 <100 ms as Office target (`(7608)=a`):** Confirmed by Owner. Record scoped p95 <100 ms as this ticket's Office target, keeping the original in-place (<100 ms) and idle (<50 ms) gates hard, and require zero status scans attributable solely to proven staging names in the controlled case. *Rejected:* `(8136)` (b) making scoped p95 <100 ms a hard Office acceptance gate.
- **(8137) Placement (`(7609)=ok`):** Confirmed by Owner. Standalone `todo/` backlog ticket, stem `261226-feat-code-index-scoped-staging-event-suppression`, related to `261225-feat-code-index-warm-refresh-and-win-v3-verify` (not a child, because the origin's Phase 2 closes independently).

## Constraints

- Preserve the pinned-parent replacement, original permissions, destination checks, write authority, scratch accounting and final-target notifications.
- Keep the (8050) background watcher status budget and the (67) unknown-path rule of the origin ticket. Suppressed staging events must not consume the status allowance.
- A filename prefix alone never proves ownership. Suppress only a proven internal exact relative name for the registered root and watcher arm. Never suppress the destination. No prefix, glob, subtree or blanket case-fold exclusion; similarly named user dotfiles stay visible. Ambiguity, capacity exhaustion or late delivery falls back to ordinary processing.
- Keep active registrations bounded per watched root. Coordinate release with watcher failure, re-arm, eviction and shutdown. No timers, sleeps, per-event Git operations or new persistent state. Do not retain a server, session or open file in a registration. Writes never start a manager or index a cold root.
- Read before editing: `ai-docs/manuals/shipped-surface-boundary.md`, `release-compatibility.md`, `performance.md`, `testing.md`, `windows-dogfood.md`. The cross-module hook and lifetime need independent review.

## Prior Art

Paths are relative to `agents-plugin-tool/internal/` at `be478a193b` (claim evidence, not edit targets):

- `wsfs/file_intent.go` (scoped replacement via `commitReplacementStream`), `mutation_staging_sibling.go`, `file_intent_windows.go` (`openMutationTemp`, rename), `stream.go` (shared stream path), `mutation_staging_darwin.go` (private staging directory).
- `mcp/server_fs_write.go`: scratch and write hints, authority release, existing code-index manager lookup.
- `wscodeindex/watch.go` (`watchChanged`), `dirty.go`, `targeted.go` (`classifyHint`), `snapshot.go`: watcher hints into targeted refresh or status.
- `wsdirwatch/watch_subtree_windows.go`: bounded `Drain`.

## Phases

### Phase 1: Register and release only the exact staging name

1. Reproduce a tracked scoped edit with the real watcher on a disposable Office checkout. Attribute events and Git calls to watcher prefetch, write prefetch or foreground refresh. Capture generation deltas, end-to-end edit-plus-search time and search time alone.
2. Thread an optional hook through the scoped replacement call chain. Register the generated sibling under the pinned parent after name selection and before exclusive creation, matching only already healthy watched roots. Bind a unique release token to the record and arm sequence. On uncertainty, keep or restore normal dirty handling.
3. In the watcher callback, suppress only a verified active registration before marking dirty, preserving every unrelated event in a mixed batch. Keep the normal final-target hint after authority release.
4. Keep the registration active through publication or discard and handle close. Drain already-completed notifications outside the manager mutex and write authority, then retire the matching token. A stale release must never clear a newer registration. Detach tokens on watcher failure, eviction and Close.
5. Verify success, cancellation, write and publication errors, exclusive-create collision, orphaned temp, same-prefix user file, destination rename, mixed and late events, registration cap, concurrent writes, watcher loss, re-arm and Close, plus protected paths, idle cold roots, scratch occupancy and (8050) churn. Use causal barriers and targeted `-race` for changed concurrency paths.
6. Repeat the Office V3 refresh timing cohorts on the same checkout and grammar pack. Record p50/p95, edit duration, first-search content, actual status counts, generation deltas, watcher health, fallback reasons, file activity and lock errors against the gate chosen in (8136).

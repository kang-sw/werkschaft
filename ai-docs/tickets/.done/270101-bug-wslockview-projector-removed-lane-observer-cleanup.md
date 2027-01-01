---
title: "wslockview Projector 제거된 레인 DIR observer 정리(FD 누수 수정)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e14f07a585bc7b2a
sage-review-completeness-reviewed: e14f07a585bc7b2a
promoted: 2027-01-01
completed: 2027-01-01
---

# Close and Remove Obsolete Lane Observers in wslockview Projector

## Background

Canary #144 FD telemetry on Home Mac (`0.57.3-dev @ eabdff54c418`) showed `+10 DIR` FDs alongside `ws-cache` growth. Source grounding on `develop` (`9f02b3093012`, `agents-plugin-tool/internal/wslockview/projector.go` byte-identical to `v0.57.1` `60208b08d968`) proved a concrete directory-FD leak in `wslockview`:

1. `Projector.refresh` (`agents-plugin-tool/internal/wslockview/projector.go:455`) seeks and reads the held root directory handle (`:459-466`), filters and sorts current valid lane directories (`:467-473`), and caches per-lane `wslock` observers in `p.lanes` (`:477-483`), then commits projection state through `:601`.
2. Each real `wslock.New` observer opens and retains a directory FD on its lane directory (`agents-plugin-tool/internal/wslock/lock.go:269`), released only by `Lock.Close` (`:279-298`).
3. `Projector.refresh` never removes or closes `p.lanes` entries whose lane directory has been removed from the root listing; obsolete observers and their directory FDs leak until global `Projector.Close` (`projector.go:150-176`). The source blob is `994eb910ea00cf3fbc496b34677433c61fd73597` at all three grounded revisions: this ticket's draft HEAD, `9f02b3093012`, and `60208b08d968`.

## Decisions

- **Strict T0 compatibility against `v0.57.1`:** Preserve exact queue format, lock acquisition/fencing, process-liveness behavior, public state/HUD projection schema, revision semantics, and protocol behavior. Only obsolete observer lifecycle and DIR-FD release change.
- **Authoritative-listing-only removal sweep under `Projector.mu`:**
  - After a **successful** authoritative root directory listing inside `Projector.refresh` (`projector.go:467-473`), identify every lane name present in `p.lanes` that is absent from the current valid lane listing, delete it from `p.lanes`, and close its observer (`Close()`).
  - **Fail-closed on listing errors:** NEVER treat a failed root listing as an empty directory; if enumerating the root fails, leave existing `p.lanes` entries untouched so transient filesystem errors never churn or close live observers.
  - **Isolated close-error handling:** Closing an obsolete observer must not abort closing other obsolete observers or abort updating state/HUD for healthy retained lanes; continue through all obsolete observers as `Projector.Close` (`projector.go:150-176`) does, and ensure removed entries stay detached from `p.lanes` (no double-close on `Projector.Close`). The refresh error-return rule is clarified below in (10972).
  - **Recreate safety:** If a previously removed lane name reappears in a later listing, `Projector.refresh` constructs a fresh observer cleanly rather than reusing a closed handle.
  - **Explicit non-goal:** Same-name directory replacement happening completely between two scans (never absent on any scan) is out of scope for missing-name cleanup and would require separate inode/identity tracking only if observed later.
  - **Rejected:** Sweeping `p.lanes` on failed root listings (causes spurious observer teardown/re-open churn) and closing all observers on every refresh (breaks retained-lane zero-reopen invariant tested at `projector_test.go:159`).
- **(10972) Obsolete-observer close errors are best-effort cleanup failures:** Discard these errors after detaching and attempting each obsolete observer's `Close()`. They do not enter `refresh`'s return value or `p.lastErr`; a refresh whose listing and retained-lane processing succeed returns nil. Do not add a new diagnostic or error surface for this cleanup. This preserves the confirmed healthy-lane/T0 contract: `Refresh` and `State` assign `p.lastErr` (`projector.go:310-325`), which gates cached host totals (`hosts.go:105-107`) and local queue observation (`queue.go:84-85`). **Rejected:** Joining cleanup-only errors into the refresh result, which would mark healthy retained-lane observations unavailable despite committing their state.
- **(10973) Sweep before retained-lane processing:** Place the detach-and-close sweep immediately after the successful valid-name collection and `sort.Strings(names)` (`projector.go:467-473`), before the loop at `:476`. This fulfills the authoritative-listing trigger even if later observer creation, `Snapshot`, or `ReapIfDead` fails (`:479-503`). **Rejected:** Sweeping only after the lane loop, which skips obsolete-handle cleanup on those early returns.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/internal/wslockview/projector.go and agents-plugin-tool/internal/wslockview/projector_test.go)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/wslockview/projector.go and agents-plugin-tool/internal/wslockview/projector_test.go)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/internal/wslockview/projector.go and agents-plugin-tool/internal/wslockview/projector_test.go)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/internal/wslockview/projector.go and agents-plugin-tool/internal/wslockview/projector_test.go)
- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep incident/canary IDs and repo ticket refs out of emitted diagnostics.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — preserve retained-lane observer reuse (no redundant `wslock.New`/open I/O for unchanged lanes) and zero background goroutine additions.
  - `ai-docs/manuals/testing.md` — deterministic tests without sleeps (`rule.unified-test-wait-criteria`), targeted `-race` verification.
- **File-disjointness with parallel Track C tickets:** Confine edits strictly to `agents-plugin-tool/internal/wslockview/projector.go` and `agents-plugin-tool/internal/wslockview/projector_test.go` (calling existing `wslock.Lock.Close` through the observer interface). Do **not** touch `internal/wslock/`, `internal/mcp/`, `internal/wslive/`, `internal/wsagent/`, `internal/wsmailbox/`, `internal/wsostelemetry/`, or `internal/wsdashboard/`.

## Prior Decisions

- 3ecb849e3b3f (2026-12-27, commit): "The Hosted callback avoids disk and network reads on the reply path." — bearing: constrains
- cffc6d3737ae (2026-12-19, commit): "Consolidation: TestActivePeerCachingAndDeadReap duplicate inline fixture removed in favor of shared realViewDomain (same wslockview test package)" — bearing: supports
- 45e4b7c13e12 (2026-12-17, commit): "preserve wire/API, suppression, admission, terminal/stop semantics, and internal T0 compatibility for retained snapshots." — bearing: constrains
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, Decisions): "directory listing; identities already cached are not reopened" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names only agents-plugin-tool/internal/wslockview/projector.go and agents-plugin-tool/internal/wslockview/projector_test.go. |
| scope.surface | internal | agents-plugin-tool/internal/wslockview/projector.go#L73-L78 and #L455-L483; existing private observer interface and refresh method. |
| scope.new_public_symbol | no | Phase 1 changes the existing Projector.refresh lifecycle and extends existing projector_test.go coverage. |
| scope.new_type_contract | no | Existing observer.Close contract at agents-plugin-tool/internal/wslockview/projector.go#L73-L78; Decisions preserve public State and protocol shapes. |
| scope.test_surface | existing | agents-plugin-tool/internal/wslockview/projector_test.go#L16-L62 and #L159-L195; extend counting-close coverage in this file. |
| complexity.reuse_points | confirmed | Reuse observer.Close at agents-plugin-tool/internal/wslockview/projector.go#L73-L78, cached p.lanes at #L477-L483, and wslock.Lock.Close at agents-plugin-tool/internal/wslock/lock.go#L279-L298. |
| complexity.side_effect_risk | moderate | Cleanup changes directory-handle lifetime under Projector.mu; root listing and cached observer ownership are at agents-plugin-tool/internal/wslockview/projector.go#L103-L107 and #L459-L483. |
| risk.correctness | moderate | Successful listing must distinguish absent names from listing failure; close failures must not interrupt retained-lane state updates. Decisions and Phase 1 specify these cases. |
| risk.fit | low | Existing Projector owns observer handles and closes them under its mutex at agents-plugin-tool/internal/wslockview/projector.go#L150-L176; Phase 1 stays within this lifecycle. |
| risk.test | moderate | Current fake Close is a no-op at agents-plugin-tool/internal/wslockview/projector_test.go#L43; Phase 1 requires deterministic close counts, recreation, listing failure, and close-error coverage. |
| risk.security_or_contract | low | Strict T0 Decisions preserve acquisition, fencing, liveness, schema, revision, and protocol semantics; implementation scope excludes internal/wslock and all public API modules. |

## Phases

### Phase 1: Close and evict obsolete lane observers on authoritative refresh

- **Goals:**
  1. Update `Projector.refresh` (`agents-plugin-tool/internal/wslockview/projector.go`) to detach and `Close()` every `p.lanes` observer absent from a successful authoritative root directory listing while preserving retained-lane observer reuse, state/revision/HUD semantics, and `Projector.Close` idempotence.
  2. Guard against root-listing errors (no eviction when listing fails) and isolate per-observer `Close()` errors so one failing close cannot leak remaining obsolete observers or disrupt retained lanes.
- **Verification:**
  1. Extend `agents-plugin-tool/internal/wslockview/projector_test.go` with an explicit counting-close fake observer (current fake `Close` at `:43` is a no-op) covering:
     - Removed lane observer is evicted from `p.lanes` and `Close()` is called exactly once while retained lanes stay cached with zero re-open I/O (`:159` invariant preserved).
     - Removed-then-recreated lane name constructs a fresh observer on subsequent refresh and closes cleanly on later removal or `Projector.Close`.
     - Root directory listing failure retains all existing `p.lanes` observers with zero spurious `Close()` calls.
     - Error returned from one obsolete observer's `Close()` does not prevent closing other obsolete observers or committing healthy retained-lane state. Assert `Refresh()` returns nil and `p.lastErr` remains nil when the listing and retained-lane processing succeed; healthy cached host/queue observations remain available.
     - After a successful root listing, obsolete observers are already evicted and closed even when a retained observer's subsequent `Snapshot` fails; the retained-lane error still propagates normally.
     - `Projector.Close` does not double-close observers already evicted during `refresh`.
  2. Name the new cleanup regression tests with the `TestRemovedLaneObserver` prefix. From `agents-plugin-tool/`, run `go test -race -count=1 -run '^(TestHeldLaneSteadyStateNoOpensOrReads|TestProjectionJoinsCountsAndRevision|TestRemovedLaneObserver.*)$' ./internal/wslockview` cleanly, following the targeted concurrency-test rule. Run `go test -count=1 ./internal/wslockview` for package regression coverage without broadening the race run.

### Result (8a58787b66) - 2027-01-01

- Implemented authoritative missing-name observer eviction immediately after valid-name sorting. Detach before best-effort Close; cleanup errors do not affect refresh, lastErr, retained lanes, or host/queue availability. Strict T0 against v0.57.1; compatibility manual untouched.
- Added four deterministic regression tests for eviction, recreation, retained observer reuse with zero added opens/reads, Seek/ReadDir failure preservation, close-error isolation, state/revision/HUD publication, cleanup before retained Snapshot failure, and single-close ownership.
- Verification from `agents-plugin-tool/`, all passed with zero compiler/test warnings:
  - `GOOS=darwin go vet ./internal/wslockview`, `GOOS=linux go vet ./internal/wslockview`, `GOOS=windows go vet ./internal/wslockview`.
  - `go test -count=1 -run '^(TestHeldLaneSteadyStateNoOpensOrReads|TestProjectionJoinsCountsAndRevision|TestRemovedLaneObserver.*)$' ./internal/wslockview` on Darwin.
  - `go test -race -count=1 ./internal/wslockview` and `go test -count=1 ./internal/wslockview` on Linux, explicitly requested by the lead for the small package.
  - `GOMAXPROCS=2 go test -race -count=5 -run '^(TestHeldLaneSteadyStateNoOpensOrReads|TestProjectionJoinsCountsAndRevision|TestRemovedLaneObserver.*)$' ./internal/wslockview` on Linux.
  - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` and `go test -count=1 -run '^TestConvRecStaticGuard$' ./internal/wsagent` on Linux.
  - `git diff --check`; added-content local PII scan: zero matches, excluding the Go module import path.
- Full uncapped four-lens review cleared Round 1 over `b1c4f66440610cb763d4c577d55a8312d9f59f1c..8a58787b660bae0044abd30c6cb72c592ef53c71`: correctness, fit, test, performance all clean; zero findings or escalations. Lead dispatched reviewers because this worker's medium tier cannot spawn large reviewers.
- Verification environment: isolated temporary home/config/cache/data roots and preserved Go caches. Congested local locked job was cancelled before execution; remote job completed and its temporary workspace and fetched output were removed after inspection. Transport emitted three OpenSSH warning blocks across verification and cleanup; no compiler/test warnings.
- Dogfood surprise: unlocked cross-platform vet automatically received background priority after 20.7 CPU seconds despite a normal-priority caller command. Reported to lead; verification passed without changing workflow settings.

---
title: "wsmailbox 링 인코드 버퍼 초대형 용량 해제 및 close 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 38a1a3465c83ce88
sage-review-completeness-reviewed: 38a1a3465c83ce88
promoted: 2027-01-01
completed: 2027-01-01
---

# Release Oversized Encode Buffer Capacity After Append, Rotate, Error, and Close in wsmailbox Ring

## Background

Lead-supplied Canary #144 memory profiling on Home Mac (`0.57.3-dev @ eabdff54c418`) flagged persistent `bytes.Buffer` heap retention across long-lived mailbox ring instances; the original measurement artifact and allocation counts were not independently re-run during ticket grounding. At ticket HEAD `7d18248d96e9`, `agents-plugin-tool/internal/wsmailbox/ring.go` is byte-identical to `v0.57.1` (`60208b08d968`; blob `be0094252703f370671c502df124a2f2a2f87a2b`). Its `ring.buf` (`ring.go#L88-L99`) is reset during `encode` (`ring.go#L297-L302`), with no capacity release after append, rotation, or close (`ring.go#L304-L395`). The backing array remains reachable through the ring after a large record.

`encode` constructs a local `json.Encoder` on every call and applies `SetEscapeHTML(false)`; there is no retained `ring.enc` field (`ring.go#L297-L301`). `append` consumes `buf.Bytes()` and accounts using the byte count `n` returned by `Write` (`ring.go#L317-L326`). `rotate` consumes `buf.Bytes()` and later reads `buf.Len()` into `size` and `lastSnapshotBytes` (`ring.go#L343-L373`). Cleanup must follow these consumers and accounting, including every error return.

## Decisions

- **Strict T0 compatibility against `v0.57.1` (`60208b08d968`):** Pure internal memory-residency refactor inside `agents-plugin-tool/internal/wsmailbox/ring.go`. Preserve exact snapshot+delta JSONL on-disk format, `json.Encoder` with `SetEscapeHTML(false)`, trailing newline framing, single write per record, zero fsync, atomic temp+rename rotation, never-drop live state guarantee on persistence errors, and existing caller synchronization (`memstore.go#L180-L194`, `memstore.go#L263-L308`).
- **Bounded steady-state encode-buffer capacity ceiling (`64 KiB`):** Define a named steady-state retention threshold (`64 * 1024` bytes / `64 KiB`).
  - When `buf.Cap() <= 64 KiB`, keep the reusable `bytes.Buffer` backing slice via `Reset()` so steady-state small mailbox appends avoid additional buffer reallocation.
  - When `buf.Cap() > 64 KiB`, release the oversized backing slice by resetting to a zero-value `bytes.Buffer{}`. Keep the current local-per-call encoder construction and `SetEscapeHTML(false)` on each encode; no encoder field needs clearing or rebinding. Dropping the ring's backing-array reference makes it eligible for GC, without a promise of synchronous reclamation.
  - **Rejected:** Allocating a brand-new `bytes.Buffer` on every small append (unnecessary hot-path GC churn) or keeping `Reset()`-only semantics (retains high-water capacity indefinitely).
- **Exact release timing, error-path safety, and `close` cleanup:**
  - Finish all writes/consumers of `buf.Bytes()` BEFORE release. Preserve append's `n`-based `size`/`sinceSnapshot` accounting (`ring.go#L317-L326`); retain rotate's `buf.Len()` until `size` and `lastSnapshotBytes` are captured (`ring.go#L372-L373`).
  - Release oversized buffer capacity on ALL error paths (encode, append descriptor open/write, rotation temp creation/write/close/rename and persistent descriptor reopen) via deterministic cleanup (`ring.go#L305-L379`).
  - In `close` (`ring.go#L382-L395`), unconditionally release the ring-owned encode backing array even below `64 KiB`, including when file close or unlock fails, keeping repeated `close` safe and idempotent. Preserve current resource-error precedence; the encoder is local and is not retained by the ring.
  - **Rejected:** Releasing only on the happy path of `append` (retains peak buffers across `rotate`, failed writes/encodes, and `close`).

- (10996) **Deterministic rotation error tests:** Use small package-private test seams inside `ring.go` for temp-file write/close and persistent descriptor reopen failures, following its existing test-seam pattern (`ring.go#L45-L60`). Production defaults retain the current concrete file operations and error behavior. This implements the design reviewer's autonomous finding without expanding the two-file allowlist. **Rejected:** Replacing these three requested failure tests with structural cleanup reasoning and representative failures only; deterministic coverage remains required.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep canary/incident IDs and repo ticket refs out of emitted diagnostics.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — type-1 append-only JSONL ring; bounded steady-state buffer retention, no additional buffer allocations on warm small appends relative to the baseline, single write/record, no fsync.
  - `ai-docs/manuals/testing.md` — deterministic tests, zero raw sleeps, targeted `-race` verification, causal joins before fixture cleanup.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **File-disjointness with parallel Track C tickets:** Confine implementation edits strictly to `agents-plugin-tool/internal/wsmailbox/ring.go` and new tests in `agents-plugin-tool/internal/wsmailbox/ring_buffer_test.go`. `memstore.go`, `memstore_instance.go`, `active_sessions.go`, `legacy.go`, and existing test files are read-only context. Do not edit `internal/mcp/`, `internal/wslive/`, `internal/wsagent/`, `internal/wslock/`, `internal/wslockview/`, `internal/wsostelemetry/`, `internal/wsdashboard/`, `internal/wsauditstore/`, `internal/execjob/`, or `cmd/ws-mcp/`.
- **Retirement boundary:** Replace the Reset-only post-use retention behavior of `ring.buf` after append/rotate and its untouched backing array at close; retain the existing pre-encode Reset and local encoder. Existing record types, replay, file operations, synchronization, and transaction publication order remain the comparison surface.

## Coordination Facts

The lead's 2027-01-01 11:35:04Z mailbox reply supplied the Track C scope manifest below. All seven sibling stems are absent from this checkout's ticket index after full pagination and individual stem queries; states here are lead-reported, not independently observed local ticket states. These are parallel coordination references, not blockers or landing prerequisites. The two-file allowlist above has no intersection with any reported sibling edit surface.

| Track C | stem | lead-reported state | authorized edit surface under agents-plugin-tool |
|---|---|---|---|
| 1 | 270101-bug-mcp-shared-manifest-validator-regexp-cache | ready; implementation running | internal/mcp/config_manifest.go, process_env.go, new pattern cache and tests |
| 2 | 270101-bug-wslive-resident-idle-append-fd-expiry | ready; implementation running | internal/wslive/ and internal/wsagent/runner_park.go, snapshot_throttle.go, optional live_writer.go and record_live.go |
| 3 | 270101-bug-wslockview-projector-removed-lane-observer-cleanup | ready; handed to Home Main | internal/wslockview/projector.go and tests |
| 4 | 270101-feat-self-metrics-runtime-footprint-and-inventory-gauges | todo; re-review | internal/wsostelemetry/, internal/wsdashboard/, cmd/ws-mcp/dashboard.go, internal/wsauditstore/ and internal/execjob/ |
| 5 | 270101-refactor-topic-history-memo-real-byte-cap | todo; promotion | internal/mcp/dashboard_topic_history.go and new dashboard_topic_history_budget_test.go |
| 7 | 270101-refactor-wsagent-spawn-events-prealloc-scratch | todo; promotion | internal/wsagent/spawn_live.go, optional spawn_seed.go and new scratch/test files |
| 8 | 270101-refactor-wslock-darwin-sysctl-kinfo-buffer-reuse | queued; not yet branched | internal/wslock/proc_snapshot_darwin.go, domain_darwin.go, new proc_sysctl_darwin.go and tests |

## Prior Decisions

- 261208-feat-wsmailbox-adaptive-rotation-and-history-byte-cap (2026-12-08, commit 9ac025f7d9e6): "Track A Phase 1: retain the type-1 snapshot-plus-delta JSONL wire format (T0) while scaling delta replay threshold from 1 MiB to 16 MiB; seed threshold from opening snapshot on reopen." — bearing: constrains
- 261117-feat-ws-mailbox-memory-first-store (2026-11-17, Result): "The encode buffer is one `bytes.Buffer` per instance, reused. Each record goes out in one `write()` through a descriptor the daemon keeps open." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Implementation allowlist: agents-plugin-tool/internal/wsmailbox/ring.go and new ring_buffer_test.go; Phase 1. |
| scope.surface | internal | ring, encode, append, rotate and close are package-private; agents-plugin-tool/internal/wsmailbox/ring.go#L88-L99 and #L297-L395. |
| scope.new_public_symbol | no | Phase 1 adds only a private retention threshold/helper and test seams; existing exported store APIs are read-only context. |
| scope.new_type_contract | no | No record/state/delta shape change; ring.go#L64-L82; memstore_instance.go#L43-L62, #L318-L321, #L379-L382, #L430-L433. |
| scope.test_surface | new-files | New agents-plugin-tool/internal/wsmailbox/ring_buffer_test.go does not exist at ticket HEAD; existing memstore_test.go and rotation_cap_test.go stay read-only. |
| complexity.reuse_points | confirmed | Existing test seams at ring.go#L45-L60; bytes.Buffer Reset at #L297-L301; existing loadSegment replay at #L235-L270; existing rotation accounting tests at rotation_cap_test.go#L13-L112. |
| complexity.side_effect_risk | moderate | Cleanup follows persistent writes and temp+rename rotation; premature release can alter bytes or counters; ring.go#L305-L379. |
| risk.correctness | high | Append n accounting, rotate snapshot length, all error exits, close resource-error precedence and live transaction publication must survive cleanup; ring.go#L305-L395; memstore_instance.go#L192-L210. |
| risk.fit | low | Work stays within two files in one existing package; ring.go baseline blob be0094252703f370671c502df124a2f2a2f87a2b matches v0.57.1; no sibling surface intersection. |
| risk.test | moderate | New capacity/HTML/error assertions and private rotation-error seams required; existing replay/rotation tests supply fixtures but no capacity assertions were found; memstore_test.go#L148-L298, rotation_cap_test.go#L13-L112, reply_entry_tx_test.go#L151-L235. |
| risk.security_or_contract | moderate | Durable JSONL must remain strictly T0 versus v0.57.1, including escaping, newline framing, atomic rotation and append-before-publication; ring.go#L64-L82, #L235-L270, #L297-L379; memstore_instance.go#L192-L210. |

## Phases

### Phase 1: Release oversized ring encode buffer after append/rotate, on errors, and on close

- **Goals:**
  1. Introduce the `64 KiB` steady-state encode-buffer capacity ceiling and a release helper in `agents-plugin-tool/internal/wsmailbox/ring.go` that resets buffers at or below `64 KiB` in place and drops oversized backing arrays above `64 KiB` (or unconditionally on `close`). Preserve local-per-call encoder creation with `SetEscapeHTML(false)`.
  2. Call release strictly after final `buf.Bytes()` consumption and accounting: append keeps its returned-`n` counters, while rotate retains `buf.Len()` until snapshot accounting is captured. Cover all encode/descriptor/write/rotate error paths and unconditional close cleanup.
  3. Preserve exact snapshot+delta JSONL format, `EscapeHTML(false)`, trailing newline, single write per record, zero fsync, atomic temp+rename rotation, never-drop live state, and existing `memstore.go` synchronization.
- **Verification:**
  1. New unit and targeted `-race` tests in `agents-plugin-tool/internal/wsmailbox/ring_buffer_test.go` covering:
     - Large append that grows capacity above `64 KiB` drops `buf.Cap()` to `0` after writing while preserving accurate `n`-based `size`/`sinceSnapshot` accounting and exact JSONL replay including unescaped `<`, `>`, `&` (`SetEscapeHTML(false)`).
     - Large snapshot during `rotate` releases capacity after atomic rename and snapshot-length accounting; `size`, `lastSnapshotBytes`, and reset `sinceSnapshot` agree with committed bytes and reopen replay.
     - Warm steady-state small appends with retained capacity at or below `64 KiB` reuse the backing array without additional buffer allocations; exact-threshold capacity is retained. The threshold is buffer capacity, not payload length.
     - Error paths (encode, append descriptor open/write, rotation temp creation/write/close/rename/reopen) release any oversized retained capacity and preserve existing state/error semantics. A seeded oversized buffer may establish pre-existing capacity on an encode-error path. Use the private seams in Decision (10996) to deterministically trigger rotation temp write/close and persistent descriptor reopen failures; use fixture filesystem/descriptor failures for append open/write, temp creation and rename. Failed append does not install staged changes (`memstore_instance.go#L192-L205`); failed rotation keeps the committed live state.
     - `close()` releases all retained buffer capacity, including small buffers and resource-error exits, and stays idempotent on repeated calls.
     - Store-level concurrent append/rotate/close tests exercise the existing synchronization under targeted `-race`; join work before fixture cleanup.
  2. Run from `agents-plugin-tool/` through `exec.locked`: `go test -count=1 ./internal/wsmailbox`, plus `go test -race -count=1 -run '^TestRingBuffer' ./internal/wsmailbox` for the new focused tests (name all new tests with that prefix). Existing crash/reopen, torn-tail, rotation/oversize-state and rollback tests remain unchanged.

### Result (3c86f24c1c) - 2027-01-01

- Implemented in `e1a3497843`, repaired in `3c86f24c1c`: retain reusable encode-buffer capacity through 64 KiB, release larger backing arrays after append/rotation on every exit, and release all scratch on close. Deferred cleanup follows byte consumers and accounting; JSONL, HTML escaping, newline framing, one-write operations, atomic rotation, rollback, close-error precedence, and caller synchronization remain strict T0 versus `v0.57.1`.
- Added deterministic tests only in `ring_buffer_test.go`: persistent/transient append and snapshot replay, exact JSONL and counters, threshold/backing-array reuse, zero warm buffer allocations, every specified error exit, transaction rollback, rotation recovery, close/unlock precedence and idempotence, and joined concurrent append/rotate/close.
- Private rotation file seams follow the approved pattern. An additional nil-default encode-error hook and unlock method seam make otherwise unreachable error paths deterministic. Round 1 performance review caught an encoder heap escape from an initial method-variable seam; the repair restores direct `enc.Encode`. Compiler comparison confirmed the original escape, and final `go build -gcflags=-m=2 ./internal/wsmailbox` confirms the local encoder does not escape.
- Allocation measurement isolates buffer operations (Reset-only: 0 allocations; cleanup: 0), complemented by real warm-append backing-array identity. Whole-append allocation sampling was replaced after race-instrumented `sync.Pool` random drops made the JSON encoder allocation totals unstable; no production behavior was changed to satisfy that harness issue.
- Final verification from `agents-plugin-tool/`, through `exec.locked` with isolated HOME/XDG/TMPDIR and preserved Go caches: compiler/build PASS; `go test -count=1 ./internal/wsmailbox` PASS (42.497s); `go test -race -count=1 -run '^TestRingBuffer' ./internal/wsmailbox` PASS (1.616s); `GOMAXPROCS=2 go test -race -count=5 -run '^TestRingBuffer' ./internal/wsmailbox` PASS (2.952s); `go test -count=1 -run '^(TestWindowsTestStaticGuards|TestTestwaitRatchet)$' ./internal/wstestutil` PASS (7.467s). Final batch exit 0; warnings: 1 existing SSH transport warning, 0 Go warnings. No new ratchet rows. `git diff --check` PASS.
- Completed lead-selected full independent four-lens large review in two rounds. Final reviewed code range: `3ba55e6d5aa3bfd164862cda688466fa94d69f93..3c86f24c1cf1aa866ab1d46d151979611403f0d5`; clean same-daemon read-only receipts recorded for every final lens. Final findings artifact filenames under the clone-local review-paths store: correctness `594c8275-01-findings.md`, fit `35603839-01-findings.md`, test `5d8cb3d4-01-findings.md`, performance `81310a95-01-findings.md`. No Critical/Important findings remain and no escalation was emitted. One optional fit minor remains: `ringOpenAppend` names a seam used only by rotation reopen; unchanged to keep the final reviewed code stable.
- Broader integration/browser/backend race suites omitted: this bounded mailbox leaf uses its package suite, targeted concurrency checks, and required static guards. No visual surface or document build applies. Retain the implementation branch for lead integration; no merge or push performed.

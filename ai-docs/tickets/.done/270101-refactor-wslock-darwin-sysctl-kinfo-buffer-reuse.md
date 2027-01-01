---
title: "Darwin wslock sysctl kern.proc.all KinfoProc 버퍼 재사용(S1/S2 최신 증명 유지)"
related:
  261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis: completed watcher cache and freshness contract; no landing dependency
  261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc: independent held backlog; untouched
  270101-feat-remote-lock-disk-guard-and-prune-observability: active sibling; disjoint Darwin-only file scope
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 808d237dfa1c58df
sage-review-design-reviewed: 808d237dfa1c58df
promoted: 2027-01-01
completed: 2027-01-01
---

# Reuse Bounded Exclusive Raw Buffer for Darwin wslock kern.proc.all Sysctl Captures

## Background

Lead-supplied Canary #144 memory profiling on Home Mac (`0.57.3-dev @ eabdff54c418`) highlighted recurring transient allocations from Darwin process-table sysctl captures (`unix.SysctlKinfoProcSlice("kern.proc.all")`; original pprof measurement artifact not independently re-run during ticket authoring).

Source grounding at worktree HEAD `bcb0af9dcd71` located three direct `unix.SysctlKinfoProcSlice("kern.proc.all")` call sites in Darwin-only `internal/wslock` files:

1. `agents-plugin-tool/internal/wslock/proc_snapshot_darwin.go:77-160` (call site at `:101`)
2. `agents-plugin-tool/internal/wslock/domain_darwin.go:571`
3. `agents-plugin-tool/internal/wslock/domain_darwin.go:799` (alongside S1/S2 fresh proof scans at `:867-898`)

Each successful nonempty capture allocates a fresh typed `[]unix.KinfoProc` backing slice (`golang.org/x/sys/unix@v0.33.0/unix/syscall_darwin.go#L519-L554`, pinned by `agents-plugin-tool/go.mod#L21`). `ENOMEM` retries re-probe and allocate again; upstream uses an unbounded retry loop. Snapshot consumers derive copied scalar/map data from this storage (`proc_snapshot_darwin.go#L30-L53`, `#L155-L160`; `domain_darwin.go#L867-L975`). Meanwhile, `261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc` remains held and untouched; this ticket addresses only Darwin-only raw sysctl capture buffer reuse inside `internal/wslock`. The public `unix.SysctlRaw` also allocates its own output (`unix/syscall_bsd.go#L471-L495`); the upstream destination-buffer `sysctl` wrapper is package-private (`unix/zsyscall_darwin_arm64.go#L791-L804`). Raw-call routing is tracked under (11013).

## Decisions

- **Strict T0 compatibility against `v0.57.1` (`60208b08d968`):** Pure internal Darwin-only (`//go:build darwin`) allocation-reduction refactor within `agents-plugin-tool/internal/wslock/`. Preserve exact lock/lease semantics, process-table parsing, S1/S2 fresh proof guarantees, error propagation, and zero Linux/Windows impact.
- **Internal Darwin-only bounded exclusive reusable raw capture buffer (`proc_sysctl_darwin.go`):**
  - Implement an internal `//go:build darwin` raw `kern.proc.all` sysctl capture helper matching `golang.org/x/sys/unix` (`v0.33.0`, `unix/syscall_darwin.go:519-554`) semantics:
    1. Size probe (`sysctl` with nil buffer to query required byte length).
    2. Return `nil, nil` cleanly if required length is `0`.
    3. Fail closed if probed or returned byte length is not an exact multiple of `sizeof(unix.KinfoProc)`.
    4. **(11012), confirmed by lead on 2027-01-01:** Preserve the exact unbounded re-probe-on-`unix.ENOMEM` loop from `x/sys/unix v0.33.0` (`unix/syscall_darwin.go#L525-L554`): re-probe required size and retry the capture on `ENOMEM`; return any non-`ENOMEM` sysctl error fail-closed without stale contents. **Rejected:** A bounded retry cap or new exhaustion error, which would diverge from upstream and the strict T0 contract.
    5. Slice the decoded `[]unix.KinfoProc` view strictly to the exact returned element count.
    6. Fail closed on any sysctl error without exposing stale or partial contents from a prior capture.
  - **Exclusive lease ownership & release boundary (11014, auto-confirmed technical from design-review autonomous issue):** Preserve the existing `func() ([]unix.KinfoProc, error)` provider/test seams over changing signatures outside the five-file scope. Bind exclusive scratch ownership to a watcher refresh through `buildDarwinProcIndex`, and to each proof window through all S1/S2 derivation. `scanDarwinSnapshot` still calls `getsid` while reading S1; S2 may overwrite S1 storage only after that derivation returns. Release on every normal, error, and panic exit after the last raw read. Never hold `d.mu` or snapshot-cache mutexes across sysctl I/O, and never publish a reusable raw view outside its lease. **Rejected:** Releasing scratch when the provider returns, before its caller derives the index/maps, or changing provider signatures and out-of-scope tests.
  - **Bounded buffer retention ceiling (11015, auto-confirmed technical from design-review autonomous issue):** Retain only a fixed bounded number of reusable buffers with an explicit per-buffer byte-cap ceiling (e.g., `8 MiB`); discard oversized buffers on release. Acquire/release bookkeeping holds its mutex only briefly; when no buffer is free, allocate an exclusively owned temporary buffer rather than wait behind another capture or `getsid` pass. Bound total retained bytes by retained slot count times the per-buffer ceiling. **Rejected:** `sync.Pool` as the deterministic reuse/retention contract, an unbounded free list, or a global lease lock held across I/O that blocks a proof window behind other callers.
  - **Keep S1/S2 fresh proof scans uncached and lock-free during I/O:** Reuse ONLY the raw scratch byte buffer; NEVER cache or reuse previous process-table results across S1/S2 proof scans (`domain_darwin.go:571,799,867-898`), and NEVER hold `d.mu` or snapshot cache locks across sysctl syscalls.
  - **Rejected:** Caching `kern.proc.all` results across S1/S2 proof scans (weakens liveness/proof freshness), sharing a raw `[]unix.KinfoProc` slice across concurrent callers without exclusive lease ownership (data race / silent corruption), holding `d.mu` across sysctl I/O, or leaving reusable raw buffers uncapped.
- **Native raw-call route (11013, corrected and confirmed by lead on 2027-01-01):** Follow the repository-established Darwin cgo-free libSystem trampoline pattern from `internal/wsfs/mutation_acl_darwin.{go,s}`, `internal/cpubudget/sampler_darwin.{go,s}`, `internal/wsostelemetry/host_darwin.{go,s}`, and `internal/wstasks/source_darwin.{go,s}`. Declare a package-local `//go:linkname <localName> syscall.syscall6` bridge with `//go:uintptrescapes`; dynamically import `sysctl` from `"/usr/lib/libSystem.B.dylib"` using `//go:cgo_import_dynamic` and a package-unique symbol such as `wslock_libc_sysctl` so it cannot collide with x/sys's `libc_sysctl`. Add `proc_sysctl_darwin.s` with the existing architecture-independent `NOSPLIT` `JMP` trampoline and an 8-byte `RODATA`/`DATA` address slot, identical for Darwin arm64 and amd64. Preserve pointer liveness with `//go:uintptrescapes` and `runtime.KeepAlive` across the call. **Rejected:** Linking to private `golang.org/x/sys/unix.sysctl` (no repository precedent, no exposing linkname directive, unverified under Go 1.23+/1.26 `-checklinkname`, fragile across x/sys upgrades); direct `unix.Syscall6(unix.SYS___SYSCTL, ...)` (bypasses libSystem and is unsupported on Darwin). `CGO_ENABLED=0` is required for release/CI builds by `agents-plugin-tool/scripts/build-release-assets.sh#L95`, while local development builds do not force that setting.
- **Raw storage and syscall arguments (11016, auto-confirmed technical from design-review autonomous issue):** Reuse typed `[]unix.KinfoProc` storage over an unaligned byte allocation so the decoded records have native alignment. Define local `KERN_PROC = 14` and `KERN_PROC_ALL = 0` with `unix.CTL_KERN` for MIB `{1, 14, 0}`. Pass the freshly probed byte length as input `oldlen` over passing retained capacity, preserving upstream `ENOMEM` behavior; retain both length modulo checks, exact returned count, and fail-closed error handling.
- **Hold isolation:** Leave `261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc` untouched.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep canary/incident IDs and repo ticket refs out of emitted diagnostics.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — bounded reusable scratch capacity ceiling, measurable allocation reduction, no locks held across sysctl I/O.
  - `ai-docs/manuals/testing.md` — deterministic tests (`wstestutil.Wait*`, zero raw sleeps), Darwin-local execution for Darwin-only `wslock` tests (`env.remote-build-wsl-profile` rule 4), plus cross-OS (`GOOS=linux`, `GOOS=windows`) compile/vet parity.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Strict file-disjointness with parallel Track C tickets AND active `wsl-build` disk guard (`270101-feat-remote-lock-disk-guard-and-prune-observability`):**
  - Confine edits strictly to Darwin-only files in `agents-plugin-tool/internal/wslock/`: `proc_snapshot_darwin.go`, `domain_darwin.go`, new `proc_sysctl_darwin.go`, new `proc_sysctl_darwin.s`, and new `proc_sysctl_darwin_test.go` (five files total; Go files use `//go:build darwin`, assembly uses the Darwin filename constraint). Reference the existing trampoline patterns without editing those packages.
  - Do **not** touch any cross-platform/remote/disk-guard/Linux/Windows files in `internal/wslock/`, nor `internal/wslockview/`, `internal/mcp/`, `internal/wsconfig/`, `internal/wslive/`, `internal/wsmailbox/`, `internal/wsagent/`, `internal/wsostelemetry/`, or `internal/wsdashboard/`.

## Prior Decisions

- 6ffa4ad8c6 (2026-12-25, commit): "darwinSnapshotTTL must stay strictly below darwinSnapshotInterval (asserted by TestDarwinDomainConstructorsWireSharedSnapshotCache); equal values reintroduce jitter self-reuse for single watchers." — bearing: constrains
- 2ad0758613 (2026-12-25, commit): "Errors are never cached; a provider panic surfaces as errDarwinSnapshotAborted so waiters never receive a nil snapshot." — bearing: constrains
- 261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis (2026-12-25, Result): "The uncached Fence/Empty scan re-verifies only pids already in tracked, so it cannot recover a descendant the watcher never saw." — bearing: constrains
- 81a1807690 (2026-12-15, commit): "Pass a window-local cache through the production and injected Darwin scans. A later merge can prune by the last S1 without holding the domain mutex during syscalls or retry delays." — bearing: constrains
- f28d0d8b6c (2026-12-15, commit): "Only checkedStarts justifies the extra scan on an already unstable pass. Foreign identities are an optional optimization and must not consume the remaining proof budget by themselves." — bearing: constrains
- 0202382638 (2026-12-15, commit): "An exited replacement can have been classified by getsid after S1, so a checked same-UID PID with a changed zombie start invalidates stable emptiness." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names existing proc_snapshot_darwin.go and domain_darwin.go plus new proc_sysctl_darwin.go, proc_sysctl_darwin.s and proc_sysctl_darwin_test.go under agents-plugin-tool/internal/wslock/. |
| scope.surface | internal | darwinSnapshotCache and darwinSessionWindow are internal Darwin-only implementations; proc_snapshot_darwin.go#L1-L3 and domain_darwin.go#L1-L3. |
| scope.new_public_symbol | no | Phase 1 restricts the new helper to unexported Darwin-only wslock code; exported Lock/Domain behavior remains unchanged. |
| scope.new_type_contract | yes | Decisions require an exclusive raw-buffer lease whose decoded view cannot escape; current snapshot providers return owned []unix.KinfoProc in proc_snapshot_darwin.go#L84-L96 and domain_darwin.go#L578-L588. |
| scope.test_surface | new-files | Phase 1 adds proc_sysctl_darwin_test.go; existing proc_snapshot_darwin_test.go#L102-L463 and domain_darwin_test.go#L403-L1049 provide regression coverage. |
| complexity.reuse_points | confirmed | buildDarwinProcIndex at proc_snapshot_darwin.go#L30-L53; scanDarwinSnapshot and S1/S2 derivation at domain_darwin.go#L867-L975; pinned x/sys v0.33.0 in agents-plugin-tool/go.mod#L21; cgo-free bridge patterns in internal/cpubudget/sampler_darwin.go#L85-L90 and sampler_darwin.s#L3-L6, internal/wsfs/mutation_acl_darwin.go#L51-L69 and mutation_acl_darwin.s#L3-L6. |
| complexity.side_effect_risk | moderate | Shared scratch ownership spans concurrent watchers and fresh proof scans; production currently consumes independently allocated snapshots at proc_snapshot_darwin.go#L155-L160 and domain_darwin.go#L867-L975. |
| risk.correctness | high | Releasing or overwriting raw storage before immutable derivation can corrupt process identity and S1/S2 emptiness evidence; domain_darwin.go#L785-L806 and #L867-L975. |
| risk.fit | moderate | Native-call ABI and pointer liveness follow repository cgo-free libSystem bridge patterns; internal/wstasks/source_darwin.go#L363-L374 and internal/cpubudget/sampler_darwin.go#L85-L90; Decision 11013 requires release/CI compile-link on arm64 and amd64. |
| risk.test | moderate | Darwin-only syscall and race behavior need native Darwin tests plus injected malformed-length/error cases; existing proc_snapshot_darwin_test.go#L323-L463 and domain_darwin_test.go#L627-L776. |
| risk.security_or_contract | high | Lock containment depends on fresh process identity proof and fail-closed errors; domain_darwin.go#L785-L806 and #L867-L975; strict T0 against v0.57.1 is required. |

## Phases

### Phase 1: Add Darwin-only bounded exclusive sysctl KinfoProc buffer reuse across kern.proc.all sites

- **Goals:**
  1. Implement the `//go:build darwin` bounded exclusive reusable raw `kern.proc.all` sysctl capture helper in `agents-plugin-tool/internal/wslock/proc_sysctl_darwin.go` matching `x/sys/unix` probe, `0`-length `nil`, `sizeof(unix.KinfoProc)` alignment check, exact unbounded re-probe-on-`ENOMEM` retry per (11012), exact returned-count slicing, fail-closed error behavior, and steady-state capacity drop ceiling. Use the libSystem bridge and package-unique dynamic sysctl symbol from (11013), with new `proc_sysctl_darwin.s` providing the architecture-independent trampoline and pointer-liveness guards in Go.
  2. Wire `proc_snapshot_darwin.go:101`, `domain_darwin.go:571`, and `domain_darwin.go:799` to capture via exclusive scratch ownership using the existing provider signatures, derive immutable snapshot indices/maps inside the watcher-refresh or proof-window lease, and release on every exit after the final raw read per (11014)-(11016) — never holding `d.mu`/cache locks across sysctl I/O and keeping S1/S2 fresh proof scans strictly uncached.
  3. Preserve zero Linux/Windows impact and leave `261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc` untouched.
- **Verification:**
  1. New Darwin-only unit, concurrency (`-race`), and allocation tests in `agents-plugin-tool/internal/wslock/proc_sysctl_darwin_test.go` (combining an injectable sysctl seam for deterministic edge cases with live Darwin sanity) covering:
     - `0`-byte probe returns `nil, nil`; misaligned probe or returned byte length fails closed; `ENOMEM` growth re-probes and eventually succeeds cleanly with no retry-count cap; non-`ENOMEM` syscall errors fail closed without leaking stale buffer data. Use a finite injected `ENOMEM` sequence followed by success or a non-`ENOMEM` error; do not introduce or test an exhaustion error.
     - Exclusive lease reuse: sequential calls deterministically reuse the explicit retained slot under `-race` (reduced allocations verified); concurrent active leases never alias, and an exhausted free list allocates without waiting for another capture/getsid pass. Verify bounded retained slot count and total retained bytes, oversized-buffer discard, cleanup on error/panic, and that S1-derived maps/returned watcher indexes remain unchanged after scratch overwrite.
     - S1/S2 proof scans continue performing fresh uncached sysctl captures and never hold `d.mu` or snapshot cache locks across sysctl I/O.
     - Release/CI parity: require `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go test -c ./internal/wslock` and `CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go test -c ./internal/wslock` (use distinct temporary output paths) to compile/link the libSystem route with `proc_sysctl_darwin.s` and unchanged dependencies. Verify the package-unique imported symbol does not collide with x/sys and pointer liveness survives GC during capture; run native Darwin live parity against `unix.SysctlKinfoProcSlice`. Local development builds do not force CGO off.
     - Live Darwin parity: captured process inventory matches `unix.SysctlKinfoProcSlice("kern.proc.all")` invariants (including current PID/PPID presence).
  2. Run local Darwin `go test -race ./internal/wslock` via local `exec.locked` (Darwin-only tests stay local) plus `GOOS=linux go vet ./internal/wslock` and `GOOS=windows go vet ./internal/wslock`.

### Result (9c1d142699) - 2027-01-01

- Added a Darwin libSystem sysctl bridge and a nonblocking pool with two idle slots. Each slot retains at most 8 MiB of typed KinfoProc storage. Release clears retained records or drops oversized storage. Active callers can allocate independently.
- Watcher refreshes hold scratch through index construction. Each proof window captures S1 and S2 afresh, reusing storage only after S1 derivation and getsid finish. Provider signatures, cache timing, fail-closed errors and the unbounded read-ENOMEM retry remain unchanged. Strict T0 against v0.57.1.
- Ten new focused Darwin tests passed, including native PID/PPID parity with x/sys under GC. Controlled 64-record captures fell from one allocation to zero after warm-up, including under the race detector.
- Local `go test -race -count=1 ./internal/wslock` passed with 641 test and subtest passes and one Linux-only binfmt skip. Five targeted race repetitions with GOMAXPROCS=2 passed with 195 test and subtest passes. Both CGO-free Darwin test binaries linked (arm64 and amd64) with distinct wslock and x/sys trampolines. Vet passed for Darwin, Linux and Windows. TestTestwaitRatchet, TestWindowsTestStaticGuards and TestConvRecStaticGuard passed. Zero warnings.
- Full independent correctness, fit, test and performance reviews cleared `0e6cd995d9..9c1d142699` with four authenticated read-only receipts and no Critical, Important or escalation findings. One optional fit note remains about documenting that an injected watcher provider takes precedence over the production pool.

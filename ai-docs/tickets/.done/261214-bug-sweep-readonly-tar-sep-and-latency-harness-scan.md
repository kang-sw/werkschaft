---
title: "리뷰 스윕 결함 보수: 비Windows tar 원격 스펙 구분자·대소문자 무시 FS .ZIP 테스트·지연 로그 하네스명 스캔"
related:
  261214-bug-windows-readonly-tar-resolution-and-archive-flag-guard: S1 and C1 introduced by 8fcffd6da3 / 59cd6a7a30 (merged 1409f4fd03)
  261214-feat-latency-log-ui-and-server-ring: S2 introduced by 17745e9976 (merged c0192c24ce)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 834c036a170ffff7
completed: 2026-12-14
---

# Immediate Sweep Repair: Non-Windows tar Remote-Spec Separator, Case-Insensitive `.ZIP` Test, and Latency Middleware Harness-Name Scan

## Background

The immediate watermark review sweep over `2074720339c190d68c1827815ce45dd4911cb498..c0192c24ce06b82f1db6c332b58233f4287f7af3` (`review-paths/d6b22cff-01-findings.md`) returned `outcome: fix` with three blocking findings (2 Critical reproducible suite failures and 1 Important security correctness bug):

1. **S1 (Critical — reproducible suite failure on case-insensitive FS):** `internal/execjob` `TestReadOnlyUnzipSymlinkEscapeLaunch/symlink_.ZIP/{run,shell}` (`agents-plugin-tool/internal/execjob/readonly_archive_test.go:565-583`, exact-match check in `readonly_confine_test.go:89`) fails deterministically on case-insensitive filesystems (default APFS on macOS and NTFS on Windows). `unzipOperands` emits `[a, a.zip, a.ZIP]`; on a case-insensitive FS `a.zip` resolves to the `a.ZIP` symlink first, so the confinement refusal names `a.zip` while the test requires the exact substring `"a.ZIP"`. Production confinement remains safe because the symlink escape is still refused.
2. **S2 (Critical — reproducible suite failure):** `internal/wsagent` `TestCommonCodeHasNoHarnessNameBranch` (`agents-plugin-tool/internal/wsagent/harness_name_scan_test.go:251-256,599-647`) fails deterministically because `agents-plugin-tool/internal/wsdashboard/latency_log_middleware.go:153-154` hardcodes string literals `accountPrefix + "pi/native-login/events"` and `accountPrefix + "pi/login/ws"` in common code.
3. **C1 (Important — security guard bypass on non-Windows):** `parseTarArgs` (`agents-plugin-tool/internal/execjob/readonly_archive.go:215-221`, doc comment `:63-67`) checks `sep := strings.IndexAny(archive, "/\\")` unconditionally across all `goos`. On Linux with GNU `tar` (or macOS with GNU `tar` on `PATH`), `_remdev` treats only `/` as a path separator, so `tar -tf 'x\y@host:a.tar'` passes the grammar guard (backslash precedes colon) and confinement (missing in-root path), allowing a read-only agent granted `tar` to trigger remote `rsh`/`ssh` execution against an arbitrary host, violating the default-deny remote-spec contract from `261214-bug-windows-readonly-tar-resolution-and-archive-flag-guard` Decision `(3845)`.

## Decisions

- **Autonomous immediate-sweep repair contract (`/lead-review` `### Immediate sweep` + Delegation Gate `(3823)=a`):** Repair all three blocking findings (S1, S2, C1) in one bounded ticket executed by `ticket-worker-elevated` (required by Delegation Gate because the repair spans `>2` files across two packages and fixes a cross-OS Windows/Linux security guard), then run targeted repair-diff re-review against `d6b22cff-01-findings.md` and close the claimed review slice `20747203..c0192c24` with `ref: "fix:<M>"`.
- **S1 fix contract (`readonly_archive_test.go` case-insensitive FS handling):**
  - Probe whether the test's `t.TempDir()` filesystem is case-insensitive (e.g., create a probe file and stat its alternate-case path).
  - On case-insensitive filesystems, accept a confinement refusal naming either `a.zip` or `a.ZIP` for the `symlink_.ZIP` subtest (preserving the escape-refusal assertion rather than skipping the test); on case-sensitive filesystems, retain the exact `a.ZIP` refusal check.
- **C1 fix contract (`readonly_archive.go` OS-aware path-separator check for `host:path`):**
  - Restrict backslash-as-separator handling to Windows only:
    ```go
    seps := "/"
    if goos == "windows" {
        seps = "/\\"
    }
    sep := strings.IndexAny(archive, seps)
    ```
  - Update the `parseTarArgs` doc comment (`agents-plugin-tool/internal/execjob/readonly_archive.go:63-67`) to document that only `/` counts as a path separator before `:` on non-Windows while `/` and `\` count on Windows (preserving the Windows drive-letter exception `^[A-Za-z]:[\\/]`).
  - Add unit test coverage in `agents-plugin-tool/internal/execjob/readonly_archive_test.go` asserting non-Windows (`linux`/`darwin`) refusal of `x\y:a.tar` and `x\y@h:a.tar` while preserving Windows relative backslash path behavior.
- **S2 fix contract (`latency_log_middleware.go` harness-neutral account stream exclusion):**
  - Remove the two hardcoded `accountPrefix + "pi/..."` cases from `switch p` in `latencyEligible` (`agents-plugin-tool/internal/wsdashboard/latency_log_middleware.go:153-154`).
  - Replace them with a harness-neutral prefix + suffix exclusion alongside the existing prefix exclusions (`lines 158-162`):
    ```go
    if strings.HasPrefix(p, accountPrefix) && (strings.HasSuffix(p, "/events") || strings.HasSuffix(p, "/ws")) {
        return false
    }
    ```
  - Preserves exact exclusion behavior tested by `TestLatencyExclusionsThroughHandler` (`agents-plugin-tool/internal/wsdashboard/latency_log_test.go:447-448`, which sends plain `GET` requests without `Upgrade` or `Accept: text/event-stream` headers) and satisfies `TestCommonCodeHasNoHarnessNameBranch` without adding allowlist entries.
- **Compatibility tier: T0 transparent.** Tightening read-only `tar` remote-spec validation on non-Windows, replacing hardcoded account-stream exclusion literals with a suffix check, and fixing a test assertion change no MCP tool schema, wire protocol, `/mcp` hello, store format, or config manifest.
- **Rejected:**
  - Adding `pi/native-login/events` or `pi/login/ws` to `harnessNameAllowlist` in `harness_name_scan_test.go` — Decision `(1881)` restricts the allowlist to persisted bytes or external identifiers, and common code should exclude account SSE/WS routes by shape/suffix rather than harness name.
  - Exposing a cross-file route list from `account_pi_routes.go` — adds unnecessary cross-file indirection compared to the `accountPrefix` + `/events`|`/ws` suffix check matching `latencyEligible`'s existing pattern.
  - Skipping `symlink_.ZIP` entirely on macOS/Windows — accepting either `a.zip` or `a.ZIP` in the refusal error keeps verifying that `.ZIP` symlink escapes are blocked on every OS.
  - Handling S1+S2+C1 via un-ticketed `delegate-implementer` — violates Delegation Gate `(3823)=a` for `>2` files and cross-OS security guard changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Keep Minor follow-ups `N1`–`N8` from `d6b22cff-01-findings.md` out of scope for this repair ticket so the repair diff stays tight and directly verifiable against `S1`, `S2`, and `C1`.
- Maintain Go 1.23.0 module compatibility and event-driven deterministic tests per `ai-docs/manuals/testing.md`.

## Prior Decisions

- 261214-bug-windows-readonly-tar-resolution-and-archive-flag-guard (2026-12-14, Decisions (3842)/(3845)): "Path confinement: extract the archive path operand ... blocking out-of-scope paths and remote host:path specs while properly handling Windows drive letters" — bearing: supports
- 261214-bug-windows-readonly-tar-resolution-and-archive-flag-guard (2026-12-14, commit 1409f4fd03): "Pure T0 internal execjob fix: pins Windows bare tar/tar.exe to System32 tar.exe (bsdtar) ... enforces default-deny read-only flag and path-confinement guards for granted tar and unzip." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | execjob/readonly_archive.go, readonly_archive_test.go, wsdashboard/latency_log_middleware.go, latency_log_test.go (under agents-plugin-tool/internal/) |
| scope.surface | cross-module | execjob and wsdashboard; no exported symbol changes |
| scope.new_public_symbol | no | none; internal parseTarArgs and latencyEligible edits only |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | readonly_archive_test.go, latency_log_test.go, harness_name_scan_test.go exist; new cases added in existing files |
| complexity.reuse_points | confirmed | existing parseTarArgs goos parameter, accountPrefix prefix exclusions in latencyEligible |
| complexity.side_effect_risk | moderate | suffix /events or /ws under accountPrefix excludes more routes from latency logging than the two literals |
| risk.correctness | moderate | case-insensitive FS probe in test must keep escape-refusal assertion on both FS kinds |
| risk.fit | low | changes follow existing goos and prefix-exclusion patterns (parseTarArgs readonly_archive.go#L216, latency_log_middleware.go#L153-L154) |
| risk.test | moderate | S1 behavior differs on APFS vs Linux; Windows paths verified only via GOOS=windows vet |
| risk.security_or_contract | high | C1 is a read-only tar host:path guard bypass on non-Windows |

## Phases

### Phase 1: Fix Non-Windows tar Separator Guard (C1), Case-Insensitive `.ZIP` Test (S1), and Latency Harness-Name Scan (S2)

1. **C1 — Fix OS-specific separator handling in `parseTarArgs` (`agents-plugin-tool/internal/execjob/readonly_archive.go`):**
   - Update `parseTarArgs` (`:215-221`) so `seps := "/"` on non-Windows and `seps = "/\\"` only when `goos == "windows"`.
   - Update the doc comment (`:63-67`) to match.
   - Add table rows in `agents-plugin-tool/internal/execjob/readonly_archive_test.go`, passing `goos` explicitly to `parseTarArgs` so every row runs on every host OS: `TestParseTarArgsRefused` gains `linux` and `darwin` rows refusing `x\y:a.tar` and `x\y@h:a.tar` with `"remote host:path"`; `TestParseTarArgsAdmitted` gains a `windows` row admitting `dir\x:y.tar` (colon after `\`), pinning the preserved Windows separator behavior. Existing Windows drive-letter rows stay unchanged.
2. **S1 — Fix `symlink_.ZIP` case-insensitive FS assertion (`agents-plugin-tool/internal/execjob/readonly_archive_test.go`):**
   - Probe case-insensitivity on `t.TempDir()`.
   - In `TestReadOnlyUnzipSymlinkEscapeLaunch/symlink_.ZIP`, accept a confinement refusal referencing either `a.zip` or `a.ZIP` when running on a case-insensitive filesystem, while keeping exact `a.ZIP` matching on case-sensitive filesystems.
3. **S2 — Remove harness literals from `latency_log_middleware.go` (`agents-plugin-tool/internal/wsdashboard/latency_log_middleware.go`):**
   - Replace lines `:153-154` (`accountPrefix + "pi/native-login/events"` and `accountPrefix + "pi/login/ws"`) with `strings.HasPrefix(p, accountPrefix) && (strings.HasSuffix(p, "/events") || strings.HasSuffix(p, "/ws"))`.
   - Verify `TestLatencyExclusionsThroughHandler` (`agents-plugin-tool/internal/wsdashboard/latency_log_test.go`) continues to pass, and add to it a generic `accountPrefix + "other/events"` and `accountPrefix + "other/ws"` exclusion case plus a positive control asserting a non-stream account route (e.g. `accountPrefix + "status"`) is still recorded, so the suffix rule's widened scope is pinned on both sides.
4. **Lead-owned closure (not part of the worker's completion boundary):** after the worker lands Phase 1, the lead runs the targeted repair-diff re-review against `d6b22cff-01-findings.md` (S1, S2, C1) and closes the claimed review slice `20747203..c0192c24` with `ref: "fix:<M>"`, per Decisions.
5. **Verification:**
   - `cd agents-plugin-tool && go vet ./...` and `GOOS=windows go vet ./internal/execjob ./internal/wsdashboard`
   - `go test -race -count=1 ./internal/execjob` (specifically confirming `TestReadOnlyUnzipSymlinkEscapeLaunch` passes on macOS APFS, and `TestParseTarArgsRefused` / `TestParseTarArgsAdmitted` pass including the new `linux`/`darwin` `x\y:a.tar` / `x\y@h:a.tar` refusal rows and the `windows` `dir\x:y.tar` admitted row)
   - `go test -count=1 ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
   - `go test -race -count=1 ./internal/wsdashboard -run TestLatency`
   - Confirm `bash agents-plugin-tool/scripts/ci-test-shard.sh verify` exits 0.

### Result (5ed013a091) - 2026-12-14

- **C1:** `parseTarArgs` (`agents-plugin-tool/internal/execjob/readonly_archive.go`) now treats only `/` as the path separator before a `:` on non-Windows hosts, and both `/` and `\` on Windows. The drive-letter exception is unchanged, and the doc comment was updated to match. New test rows pass `goos` explicitly, so they run on every host OS. `TestParseTarArgsRefused` refuses `x\y:a.tar` and `x\y@h:a.tar` on `linux` and `darwin`. `TestParseTarArgsAdmitted` admits `dir\x:y.tar` on `windows`.
- **S1:** Added the `fsCaseInsensitive(t, dir)` probe, which creates `caseprobe` and lstats `CASEPROBE`. On a case-insensitive filesystem, the `TestReadOnlyUnzipSymlinkEscapeLaunch/symlink_.ZIP` subtest accepts a refusal that names either `"a.zip"` or `"a.ZIP"`. It still checks the result through `wantOperandRefusal`, so the escape-refusal and no-leak assertions are kept. On a case-sensitive filesystem the exact `a.ZIP` check is unchanged, and nothing is skipped.
- **S2:** `latencyEligible` no longer contains the `accountPrefix + "pi/..."` literals. In their place is a harness-neutral rule, `HasPrefix(p, accountPrefix) && (HasSuffix /events || HasSuffix /ws)`. `TestLatencyExclusionsThroughHandler` gained exclusion rows for `other/events` and `other/ws`, plus a self-contained positive-control subtest checking that `accountPrefix+"status"` is still recorded as `accountPrefix+"*"`.
- **Verification:** All of these exited 0 with 0 warnings:
  - `go vet ./...`
  - `GOOS=windows go vet ./internal/execjob ./internal/wsdashboard`
  - `go test -race -count=1 ./internal/execjob`: ok, 150.5s, on macOS APFS. In the named `-v` rerun, `TestReadOnlyUnzipSymlinkEscapeLaunch`, `TestParseTarArgsRefused` and `TestParseTarArgsAdmitted` all passed.
  - `go test -count=1 ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`: ok
  - `go test -race -count=1 ./internal/wsdashboard -run TestLatency`: ok
  - `bash scripts/ci-test-shard.sh verify`: OK for both full and lite (103 packages, zero gaps, zero duplicates).
- **Review:**
  - `code-review-lite` found no Critical or Important issues and 3 optional Minor ones. The S1 relaxation depends on the quoted `%q` form of the refusal message. A future account route ending in `/events` or `/ws` would also be excluded from latency logging, which the ticket accepts. The Windows behavior is covered only by explicit-`goos` unit rows.
  - `code-review-performance:medium` was clean.
  - Findings: `review-paths/60ba09de-01-findings.md` and `review-paths/16f554bb-01-findings.md`.
- **Lead-owned:** Step 4 is still open: the repair-diff re-review against `d6b22cff-01-findings.md` and closing the review slice `20747203..c0192c24`.

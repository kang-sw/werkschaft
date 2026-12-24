---
title: 대시보드 로컬·LAN·엔드포인트 시크릿 파일 Windows 소유자 전용 DACL 보강
related:
  261224-feat-at-rest-secret-envelope-encryption: Track 2 follow-up (0.57.0 T3 at-rest encryption for credentials.json and remote-bridge.sqlite)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2cc4baa4e2fd7881
sage-review-completeness-reviewed: 2cc4baa4e2fd7881
completed: 2026-12-24
---

# Harden Windows Owner-Only DACL for Dashboard Local, LAN, and Endpoint Secret Files

## Background

On Windows, `wsdashboard.writePrivateFile` (`agents-plugin-tool/internal/wsdashboard/endpoint.go:106-131`) writes payload bytes and closes the temp file first (`endpoint.go:114-122`), then only calls `os.Chmod(tmpName, 0o600)` (`endpoint.go:123-126`) before atomically replacing the target file via `wsstate.AtomicReplaceFile` (`endpoint.go:127-130`). Unlike POSIX, `os.Chmod(0o600)` does not restrict NTFS Access Control Lists (ACLs), leaving newly created dashboard secret files inheriting parent directory DACLs. While the default Windows user profile directory normally excludes other standard local users (`internal/wscred/private_file_windows.go:44-46`), cache roots relocated outside the profile (such as `WS_CACHE_HOME`) or loosened profile ACLs leave inherited files exposed; applying an explicit protected owner-only DACL provides defense in depth regardless of directory placement.

The daemon's secret files written through `wsdashboard.writePrivateFile` — `endpoint.json` (`endpoint.go:97-104`), `lan-token` (`access.go:60,85,110`), and `localhost-secret` (`localhost_auth.go:21`, `access.go:110`) — are explicitly classified as denied secret files alongside `auth/credentials.json` (`wsdashboard/fs_denied.go:54-58`). While `wscred` already applies a protected owner-only Windows DACL (`wscred.RestrictPrivateFile` in `internal/wscred/private_file_windows.go:33-42`) to `credentials.json` before writing payload bytes — and `internal/wsdashboard/account_slot_signin.go:842,948` already calls `wscred.RestrictPrivateFile` — `wsdashboard.writePrivateFile` and the secret-file load paths never call it. `endpoint.json` is rewritten on every daemon startup via `writeEndpoint` (`daemon_start.go:715`), so hardening `writePrivateFile` automatically tightens `endpoint.json` on upgrade; by contrast, existing `lan-token` and `localhost-secret` files created by prior `0.56.x` versions persist across restarts and are read without rewriting in `(*Daemon).persistedSecret` (`access.go:97-129`) and `(*Daemon).readSecret` / `readSecretState` (`access.go:140-142`, `access_secret_state.go:22-33`, invoked at startup in `daemon_start.go:534-549` including loopback `!d.lan` passive seeding of an existing `lan-token`), so upgrading Windows hosts retain inherited ACLs on those two files unless they are also tightened in place on load.

## Decisions

- **(7181)** Split secret-storage hardening into two tracks: land Windows owner-only DACL hardening for `lan-token`, `localhost-secret`, and `endpoint.json` immediately as a patch-safe T0 fix (`0.56.x`), and defer at-rest encryption of `credentials.json` and `remote-bridge.sqlite` to a separate `0.57.0` T3 ticket (`261224-feat-at-rest-secret-envelope-encryption`).
  - *Rejected:* Deferring Windows DACL hardening until `0.57.0` — leaves local daemon tokens exposed to other local OS users on relocated/loosened Windows cache roots unnecessarily when a zero-compatibility-risk T0 fix is available immediately.
- **(7200)** Bundle this T0 fix into the final `v0.56.2` maintenance release prior to transitioning to the `0.57` track.
- **(7210)** Tighten existing secret files once per daemon inside `readSecretState` (covering both `persistedSecret` and loopback `readSecret`) with a per-secret guard under `tokenMu` marked **on attempt** after a non-empty disk read, rather than only in `persistedSecret`, on every disk read, or only on success.
  - *Rejected:* Calling `wscred.RestrictPrivateFile` unconditionally inside `persistedSecret` alone — misses legacy `lan-token` in default loopback (`!d.lan`) mode where `daemon_start.go:544-549` calls `readSecret`, and would repeat `SetNamedSecurityInfo` on every 2-second `secretRevalidateWindow` refresh (`access_secret_state.go:5`). Marking the guard only on success would likewise re-run `SetNamedSecurityInfo` and spam warnings every 2 seconds on persistent `WRITE_DAC` failures.
- **(7211)** On existing-file load tightening failure (such as lacking `WRITE_DAC` on a file owned by another principal or created elevated), log a diagnostic warning to `d.log` and continue returning the already-read secret while keeping `writePrivateFile` fail-closed and `readSecretFile` `ERROR_SHARING_VIOLATION` / `ERROR_ACCESS_DENIED` semantics unchanged.
  - *Rejected:* Returning `RestrictPrivateFile` errors from `persistedSecret`/`readSecret` — causes `localhostCookieValue` (`localhost_auth.go:61-64`) and `lanToken` (`access.go:85`) to reject dashboard HTTP auth on legitimate legacy secret files where the caller can read the file but lacks `WRITE_DAC`, breaking T0 upgrade availability.

## Constraints

- **Compatibility tier: T0 (transparent, patch-safe for `0.56.2`).** File formats, filenames, JSON schemas, and token contents are completely unchanged. Same-owner `0.56.x` daemons, `ws-mcp` clients, and Electron desktop helpers continue reading and writing these files identically before and after upgrade or rollback.
- **Zero new external dependencies.** `golang.org/x/sys v0.30.0` is already in `agents-plugin-tool/go.mod:17`, and `wsdashboard` already imports `internal/wscred` (`localhost_auth.go:17`, `fs_denied.go:10`).
- **Performance & corporate AV (`ai-docs/manuals/performance.md`).** Apply Windows DACL restriction only when writing files (`writePrivateFile`) and once per daemon on existing secret-file load (`readSecretState` under `tokenMu`, marked on attempt so 2-second revalidations never repeat `SetNamedSecurityInfo`) — never on per-request HTTP/SSE/WebSocket hot paths.
- **Testing & OS/CI parity (`ai-docs/manuals/testing.md`).** Windows ACL inspection tests must live under `//go:build windows` and check structural ACE ownership/protection (following `wscred/private_file_windows_test.go:93-137` `assertOwnerOnlyProtectedDACL`), never brittle raw SDDL string equality. POSIX `Mode().Perm()` assertions must carry Windows guards. Follow unified test wait criteria (`wstestutil.Wait*`, no raw sleeps).
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`).** Pure T0 file-permission change with no wire, schema, filename, or MCP-input-refusal changes; per `ai-docs/manuals/release-compatibility.md:103-106,261-263`, no Scenario Sheet row or `release-compatibility.md` edit is required.
- **Out of scope:** At-rest file encryption (covered in `261224-feat-at-rest-secret-envelope-encryption`), token rotation of existing `lan-token` or `localhost-secret` values, and `wsremote/bridge_store.go` changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Art

- `agents-plugin-tool/internal/wscred/private_file_windows.go:33-42` (`RestrictPrivateFile`) and `private_file_other.go:27` (POSIX `0600` counterpart; `restrictFile` at `:16`).
- `agents-plugin-tool/internal/wscred/private_file.go:73-135` (`writePrivateFile`): restricts the empty staged temp file *before* writing any payload bytes so no secret bytes ever reside on disk with inherited ACLs.
- `agents-plugin-tool/internal/wscred/private_file_windows_test.go:93-137` (`assertOwnerOnlyProtectedDACL`, unexported; tests at `:151-194`): structural Windows owner-only protected DACL verification helper that tolerates built-in Administrator `"LA"` and `SetNamedSecurityInfo` `"PAI"` flags.
- `agents-plugin-tool/internal/wsdashboard/account_slot_signin.go:842,948`: existing `wscred.RestrictPrivateFile` call sites inside `internal/wsdashboard`.
- `agents-plugin-tool/internal/wsdashboard/access_secret_windows.go` / `access_secret_other.go`: existing `//go:build windows` vs `//go:build !windows` file split convention in `wsdashboard`.
- `agents-plugin-tool/internal/wsstate/replace_file_windows.go:17-39`: `AtomicReplaceFile` uses `windows.MoveFileEx` (`MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH`) with transient `ERROR_SHARING_VIOLATION` / `ERROR_ACCESS_DENIED` retry.

## Prior Decisions

- 7eab537 (2026-12-14, commit): "Shared buildOwnerOnlyDACL helper backs both ownerOnlyDACL() (file DACL) and RestrictPrivateDir (OICI inheritable DACL) so both call sites retain sd across windows.SetNamedSecurityInfo." — bearing: supports
- 261208-feat-daemon-shared-session-store-and-hot-stat-elimination (2026-12-08, commit): "Keep externally readable secrets as type-5 files (Pure T0) while serving guarded requests from daemon RAM for a 2-second window. tokenMu serializes revalidation and minting" — bearing: constrains
- 633ec5a (2026-11-17, commit): "Individual localhost-secret, lan-token and endpoint.json identities also reject hardlinks." — bearing: supports
- 261116-feat-ws-dashboard-localhost-token (2026-11-16, Decisions): "(1226)=a: every localhost browser access needs a secret, not just LAN access... (1229) Its value is derived from a persisted per-install secret" — bearing: supports
- edf30f5 (2026-11-14, commit): "wsstate.AtomicReplaceFile retried only ERROR_SHARING_VIOLATION, but MoveFileEx over an open target returns ERROR_ACCESS_DENIED" — bearing: constrains
- 261113-refactor-ws-dashboard-drop-lan-serving (2026-11-13, Decisions): "Other-local-OS-user protections stay ((492)=a): the endpoint token file at 0600, and the bearer on /shutdown and the proxy." — bearing: supports
- 261106-feat-ws-dashboard-browser-interaction (2026-11-07, commit): "The token file is read on every check so deleting it rotates the token at once, not only at the next daemon start; a mutex serializes mint." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/endpoint.go`, `access.go`, `access_secret_state.go`, plus `//go:build windows` test file(s) in `internal/wsdashboard/` |
| scope.surface | internal | unexported `writePrivateFile` and `(*Daemon).readSecretState`/`persistedSecret` in `internal/wsdashboard`; reuses existing exported `wscred.RestrictPrivateFile` |
| scope.new_public_symbol | no | no new exported Go symbols required; `wscred.RestrictPrivateFile` is already exported at `internal/wscred/private_file_windows.go:33` and `private_file_other.go:27` |
| scope.new_type_contract | no | no new wire, config, schema, or cross-package type contract; file formats and token contents remain unchanged (T0) |
| scope.test_surface | new-files | no DACL test file exists in `internal/wsdashboard/`; new `//go:build windows` test file needed alongside existing `access_secret_windows_test.go` |
| complexity.reuse_points | confirmed | `wscred.RestrictPrivateFile` (`private_file_windows.go:33-42`, `private_file_other.go:27`), `wscred.writePrivateFile` pre-write order (`private_file.go:73-135`), and `assertOwnerOnlyProtectedDACL` pattern (`private_file_windows_test.go:93-137`) |
| complexity.side_effect_risk | moderate | `writePrivateFile` serves 19 production call sites in `wsdashboard` and mutates NTFS DACLs via `SetNamedSecurityInfo`; load-time tightening updates existing secret file ACLs in place |
| risk.correctness | moderate | Windows `MoveFileExW` DACL preservation across `wsstate.AtomicReplaceFile`, 2-second `secretRevalidateWindow` interaction (`access_secret_state.go:5`), loopback `!d.lan` seeding (`daemon_start.go:544-549`), and sharing-violation/error-seam paths |
| risk.fit | low | matches existing `wscred.RestrictPrivateFile` usage at `internal/wsdashboard/account_slot_signin.go:842,948` and `//go:build windows` file split convention |
| risk.test | moderate | structural NTFS DACL tests require `//go:build windows` native Windows execution (cross-compile only on non-Windows hosts); new/modified tests must obey unified wait criteria without copying legacy `time.Sleep` at `access_secret_windows_test.go:67` |
| risk.security_or_contract | high | restricts OS-level ACLs on daemon bearer/cookie secrets (`endpoint.json`, `lan-token`, `localhost-secret`) against local OS users while preserving T0 compatibility and `ERROR_ACCESS_DENIED`/`ERROR_SHARING_VIOLATION` auth boundaries |

## Phases

### Phase 1: Restrict `wsdashboard` Private Writes and Tighten Pre-Existing Secret Files on Load

#### Intended Behavior
1. **Harden `wsdashboard.writePrivateFile` (`internal/wsdashboard/endpoint.go`, find by `func writePrivateFile`):**
   - Apply `wscred.RestrictPrivateFile(tmpName)` to the newly created empty temp file *before* calling `tmp.Write(data)` (matching `wscred.writePrivateFile` so zero secret payload bytes are written while permissive inherited ACLs exist; on POSIX `wscred.RestrictPrivateFile` enforces `0600`, replacing the current post-write `os.Chmod(tmpName, 0o600)` at `endpoint.go:123`).
   - Preserve atomic replacement (`wsstate.AtomicReplaceFile`) and existing cleanup on failure (closing and removing `tmpName` if `RestrictPrivateFile` fails). Because `writePrivateFile` is shared across 19 production call sites in `wsdashboard` (`endpoint.json`, `lan-token`, `localhost-secret`, `last-port`, and non-secret dashboard state files such as `rail-layout.json`, `workspaces.json`, `plan-usage*.json`, `memos/`, `sessions/*/hiring.json`, `sessions/*/visibility.json`), a fail-closed DACL error fails those writes too; wrap any `RestrictPrivateFile` error with the target filename and `"restrict"` step context so failures are immediately diagnosable through caller error surfacing. `endpoint.json` is rewritten via `writeEndpoint` on every daemon startup (`daemon_start.go:715`), so this step also tightens pre-existing `endpoint.json` files on upgrade.
   - Verify on Windows that `wsstate.AtomicReplaceFile` (`MoveFileExW` within the same directory) preserves the staged file's explicit protected DACL on the final target file (including when replacing an existing permissive target); if any edge case alters it, ensure the final target file retains the owner-only protected DACL.
2. **Tighten pre-existing `lan-token` and `localhost-secret` files on load/upgrade (`internal/wsdashboard/access.go` & `access_secret_state.go`, find by `func (d *Daemon) readSecretState` and `func (d *Daemon) persistedSecret`):**
   - Because `readSecretState` (`access_secret_state.go:5,22-33`) revalidates on a 2-second `secretRevalidateWindow` and loopback mode (`!d.lan`) seeds an existing `lan-token` via `readSecret` (`daemon_start.go:544-549`) rather than `persistedSecret`, track a per-secret guard map on `Daemon` under `tokenMu` marked **on attempt** (Decision `(7210)`). On the first successful non-empty disk read of `localhost-secret` or `lan-token` per daemon (covering both `persistedSecret` and loopback `readSecret`), call `wscred.RestrictPrivateFile(path)` once in place to upgrade legacy `0.56.1` files to an owner-only protected DACL without rotating the stored token value and without re-running `SetNamedSecurityInfo` on 2-second cache refreshes or persistent failures.
   - Support an internal `Daemon` test seam function field (defaulting to `wscred.RestrictPrivateFile`, matching the existing `secretRead` / `secretSharing` seams in `access.go:146-156`) so unit tests can deterministically exercise the tightening error path and assert exact call counts across revalidations.
   - If tightening an existing file fails (for example, the caller lacks `WRITE_DAC` on a file owned by another principal or created elevated), log a diagnostic warning to `d.log` and still return the already-read secret without failing `persistedSecret`/`readSecret` (Decision `(7211)`). Keep `writePrivateFile` fail-closed and preserve existing `readSecretFile` `ERROR_SHARING_VIOLATION` fallback/retry and immediate `ERROR_ACCESS_DENIED` refusal (`access.go:130-193`, `access_secret_windows_test.go:13-73`).
3. **Tests & Verification:**
   - Add Windows-only (`//go:build windows`) unit tests in `internal/wsdashboard/` verifying structural owner-only protected DACL (mirroring the unexported `assertOwnerOnlyProtectedDACL` helper pattern from `wscred/private_file_windows_test.go:93-137`) on:
     - Newly written `endpoint.json` (`writeEndpoint`), including overwriting an existing permissive target file
     - Newly generated `lan-token` and `localhost-secret` (`persistedSecret`)
     - Pre-existing permissive `lan-token` and `localhost-secret` files tightened in place upon load via both `persistedSecret` and loopback `readSecret` while preserving exact token contents
   - Add unit tests verifying that:
     - Using the `Daemon` tightening seam (load path only), tightening runs once on initial existing-file load and is not repeated across subsequent 2-second revalidations (both after success and after a failure, verifying marked-on-attempt semantics), and a tightening error logs a diagnostic warning to `d.log` while returning the loaded secret without breaking auth
     - Delegating package-level `writePrivateFile` to an unexported helper taking the restrict function as a parameter (like `publishPrivateFileExclusiveWithOps` at `account_slot_signin.go:847`, without threading `Daemon` through the 19 call sites), a `writePrivateFile` restrict failure cleans up the temp file and wraps the error with the filename and `"restrict"` step
   - Keep all new/modified tests compliant with `ai-docs/manuals/testing.md` unified wait criteria (no new `time.Sleep`, unlike legacy baselined `access_secret_windows_test.go:67`).
   - Verify existing tests (`internal/wsdashboard` including `access_secret_windows_test.go`, `access_secret_cache_test.go`, `daemon_test.go`, `access_test.go`, `localhost_auth_test.go`, and `internal/wscred`) pass on both Linux/macOS and Windows (`GOOS=windows` cross-compile + native Windows test verification).

### Result (afae5b3751) - 2026-12-24

- **Commits:**
  - `8a3a3c0082`: `fix(wsdashboard): restrict secret file DACLs on write and first load` (`agents-plugin-tool/internal/wsdashboard/endpoint.go`, `daemon.go`, `access.go`, `access_secret_state.go`)
  - `afae5b3751`: `test(wsdashboard): add cross-platform and Windows DACL secret tests` (`agents-plugin-tool/internal/wsdashboard/access_secret_dacl_test.go`, `access_secret_dacl_windows_test.go`)
- **What landed:**
  - `wsdashboard.writePrivateFile` delegates to `writePrivateFileWithRestrict` (defaulting to `wscred.RestrictPrivateFile`), applying owner-only permissions/protected Windows DACL to the empty temp file before `tmp.Write(data)`, closing and removing `tmpName` on failure with `fmt.Errorf("restrict %s: %w", name, err)`, and preserving `wsstate.AtomicReplaceFile`.
  - `Daemon` adds `secretRestricted map[string]bool` and `secretRestrict func(string) error` under `tokenMu`. `readSecretState` calls `tightenSecretFileOnceLocked` on the first successful non-empty disk read per daemon (covering both `persistedSecret` and loopback `readSecret`), marking `secretRestricted[name] = true` on attempt (Decision `(7210)`), logging warnings to `d.log` on tightening failure without breaking auth (Decision `(7211)`), and leaving `readSecretFile` `ERROR_SHARING_VIOLATION` / `ERROR_ACCESS_DENIED` semantics unchanged. `persistedSecret` also marks `secretRestricted[name] = true` immediately after a successful `writePrivateFile` mint to avoid redundant load-time tightening on subsequent 2-second revalidations or same-daemon `publishedSecrets` fallback reads.
  - Added cross-platform unit tests (`access_secret_dacl_test.go`) and structural Windows NTFS DACL tests (`access_secret_dacl_windows_test.go`, `//go:build windows`), compliant with `ai-docs/manuals/testing.md` (zero raw sleeps/timers, `runtime.GOOS != "windows"` guards on `.Perm()` assertions, zero baseline edits).
- **Verification (macOS host + Windows cross-check):**
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdashboard -run '^(TestWritePrivateFile|TestReadSecretState|TestAccessGuard|TestPersistedSecret|TestLANMode|TestLANToken|TestPprofRoutes|TestSettingsShowsTheLANToken|TestLocalhostMode|TestLoopbackPeer|TestLocalhostAuth|TestSecondDaemon|TestEndpointFile|TestHealthAnswers|TestShutdownRequires|TestNonLoopbackHost|TestCloseReleases|TestCloseRunsBefore|TestTakenPort|TestEnsure|TestKeepRunning|TestBuildTime)'`: PASS (`122.197s`)
  - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wsdashboard -run '^(TestWritePrivateFile|TestReadSecretState|TestAccessGuard|TestPersistedSecret|TestLocalhostAuthCookiePersistenceAndRotation|TestEndpointFileRoundTripIgnoresUnknownFields)$'`: PASS (`8.389s`)
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wscred`: PASS (`10.347s`)
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: PASS (`5.816s`)
  - `env -u WS_MCP_NAMESPACE GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard ./internal/wscred`: PASS (exit 0)
  - `env -u WS_MCP_NAMESPACE GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wsdashboard && GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wscred`: PASS (exit 0)
- **Verification (native Windows 11 Pro `10.0.26300.10251`, `go1.26.2 windows/amd64`, `WS_MCP_NAMESPACE` unset, isolated `git archive` export of `afae5b3751bf7f73da0ad1e6492461ef531aadde`):**
  - Primary DACL + sharing-violation + secret-state suite (`go test -v -count=1 ./internal/wsdashboard -run '^(TestWriteEndpointWindowsAppliesOwnerOnlyProtectedDACL|TestPersistedSecretWindowsMintAppliesOwnerOnlyProtectedDACL|TestPreExistingSecretFilesWindowsTightenedOnLoad|TestPersistedSecretWindowsSharingViolationAndAccessDenied|TestWritePrivateFileRestrictErrorCleansUpTempAndWrapsError|TestReadSecretStateTightensOncePerDaemonAndSurvivesFailure)$'`): PASS (`0.349s`, `6/6` top-level, `15/15` subtests, 0 fail, 0 skip)
  - Broader affected `wsdashboard` regression suite (`go test -v -count=1 ./internal/wsdashboard -run '^(TestWriteEndpointWindows|TestPersistedSecretWindows|TestPreExistingSecretFilesWindows|TestWritePrivateFile|TestReadSecretState|TestAccessGuard|TestPersistedSecret|TestLocalhostAuth|TestLANMode|TestLANToken|TestEndpointFile)'`): PASS (`7.350s`, `44/44` top-level, `73/73` subtests, 0 fail, 0 skip)
  - Full `./internal/wscred` package (`go test -v -count=1 ./internal/wscred`): PASS (`3.635s`, `130 pass / 0 fail / 1 skip` top-level, `169 pass / 0 fail / 1 skip` subtests; all Windows/DACL tests PASS; 1 unrelated Windows-portability skip in `account_slots_recovery_test.go`)
- **4-lens `:large` independent read-only review (`483976d9d6c9fd79e51e89cce22601ea8c4c2f39..afae5b3751bf7f73da0ad1e6492461ef531aadde`, `escalation: none`):**
  - `code-review-correctness:large` (`recountelderlystashstoning`, `2026-12-24T06:38:43Z`): `clean`
  - `code-review-fit:large` (`whambarricadematuritydisplace`, `2026-12-24T06:35:18Z`): `clean` (2 optional Minor: redundant `strings.TrimSpace` alongside `string(onDisk) != wantRaw` in `access_secret_dacl_windows_test.go:255`; `tokenMu` comment in `daemon.go:759-760`)
  - `code-review-test:large` (`kilogramplutoniumgridgondola`, `2026-12-24T06:34:36Z`): `clean`
  - `code-review-performance:large` (`maybeflankedoutplayedlukewarm`, `2026-12-24T06:38:55Z`): `clean`
- **Deferred / follow-up:** Track 2 at-rest secret envelope encryption for `credentials.json` and `remote-bridge.sqlite` remains parked in `261224-feat-at-rest-secret-envelope-encryption` (`0.57.0` T3).



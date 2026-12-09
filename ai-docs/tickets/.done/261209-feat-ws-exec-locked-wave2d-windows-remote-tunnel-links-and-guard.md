---
title: "ws/exec.locked Wave 2d: Windows 원격 루프백 터널·SFTP 경로 정규화·복수 remote_links·CPU 상한·선언형 프로세스 가드·fetch 제외 필터"
related:
  261209-feat-ws-exec-locked-wave2c-sftp-hash-skip-single-file-sync-and-ux: predecessor Wave 2c remote SFTP hash-skip and UX foundation (completed)
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: Wave 1 contract whose (2829)=a exclusion boundary is explicitly revised by (3085)=a
  261209-feat-exec-lock-resource-telemetry-backend: concurrent remote-worker work touching cmd/ws-mcp/lock_remote_*.go; shares `wslockremote.Conn` transport boundary under (3096)=a (dedicated `#lk-modal` `lock-remote-telemetry` stays outbound `stdio`-only; active-job `ControlTelemetry` piggybacks over an already-established `(3084)=a` tunnel with zero extra listening ports)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7bb304ba003df056
sage-review-completeness-reviewed: 7bb304ba003df056
completed: 2026-12-09
---

# ws/exec.locked Wave 2d: Windows Remote Loopback Tunnel, SFTP Path Normalization, Multi-remote_links, CPU Cap, Declarative Process Guard, and Filtered Fetch

## Background

Wave 2b and Wave 2c delivered remote `ws/exec.locked` over SSH for Linux build hosts, but targeting locked-down Windows OpenSSH hosts (such as endpoints pinned to `OpenSSH_for_Windows_9.5p1` that cannot be upgraded, running either `cmd.exe` or PowerShell as the `sshd` default shell, with antivirus scanning, large host-local static dependency caches, CPU budget ceilings, and active host workloads) hits six concrete blockers confirmed by source inspection and two live smoke tests on 2026-12-09:

1. **SSH `exec` stdin hang on `OpenSSH_for_Windows_9.5p1`:** Multiplexed frames written to SSH `exec` stdin hang after ~3 frames on `OpenSSH_for_Windows_9.5p1`. Operator-reported Live Smoke Test 1 on 2026-12-09 (raw run logs not tracked in-repo; re-verified in Phase 1/2 automated tests and the live acceptance gate) observed that an `ssh -n -N -T -o ExitOnForwardFailure=yes -L` `direct-tcpip` loopback tunnel to an ephemeral remote `127.0.0.1` listener delivered 120/120 bidirectional frames (`4,561,024 B` / `4.350 MiB`, including a 2 MiB burst frame) with 100% SHA-256 integrity, `24.56s` runtime, exit code 0, and zero hangs or orphan processes.
2. **Windows OpenSSH SFTP drive-path format and dual-shell bootstrap:** Operator-reported Live Smoke Test 2 on 2026-12-09 (raw logs not tracked in-repo; re-verified in Phase 1/2) observed that bidirectional `sftp put`/`get` across `.exe`/`.dll`/10 MiB payloads (`11.429 MiB`) passed antivirus with zero blocks (`1.817 MiB/s` put, `3.707 MiB/s` get, 3/3 SHA-256 match) when remote Windows drive paths are formatted with a leading slash (`/E:/...`). Currently `agents-plugin-tool/internal/wslockremote/sync_sftp.go` performs no `E:\...` -> `/E:/...` drive-letter normalization, and `agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap.go:253,271-288` emits `cmd.exe`-only commands (`if not exist ... mkdir`, `del /Q ... >nul 2>nul`, `move /Y`, `%OS%`) that fail if `sshd` uses PowerShell as `DefaultShell`.
3. **Host-local static caches (`remote_links`):** Syncing multi-gigabyte static host-local dependency trees (for example 5+ GB SDK/package caches) over SFTP is slow and unnecessary when the target host already holds them locally. Attaching them via declarative NTFS Directory Junctions (Windows) or POSIX symlinks (Unix) avoids redundant transfer, provided sync delete-diffs and `lock-remote-prune` never follow or delete target data.
4. **Logical CPU caps and declarative remote environment:** Shared Windows build hosts benefit from narrowing build jobs to fewer than all logical CPUs (`max_cpu_count`, e.g., 28 of 32 CPUs) via Windows Job Object affinity (best-effort within `applyJobLimits`'s fail-open ladder) and supplying profile-scoped environment defaults (`remote_env`) without mutating global host state.
5. **Declarative process guard (`exit 75` / `exit 76`):** Shared Windows hosts running critical interactive or production workloads must refuse remote entry/sync/prune when any configured guard process is running (`exit 75`) and immediately terminate an in-flight Job Object tree upon detection by the 30-second guard watcher if a guard process starts mid-run (`exit 76`), unless an explicit override file is present.
6. **Server-side filtered `tar_pull` (`fetch_excludes` / `fetch_includes`) with atomic non-destructive local extraction:** Pulling build output directories must skip bulky debug/intermediate artifacts (`.pdb`, `.lib`, `.ilk`, `.tlog`, etc.) on the remote worker before opening or packing them, and overwrite updated files atomically locally without deleting unrelated files in the destination directory.

## Decisions

- **(3079)=a — Small/changed-file SFTP sync + declarative `remote_links`:** Use SFTP for incremental source/changed-file transfer and attach host-local static dependency directories via declarative `remote_links` (NTFS Directory Junction on Windows, POSIX symlink on Unix).
  - *Rejected:* Syncing multi-GB static caches over SFTP or reintroducing SMB mounts.
- **(3084)=a — Option A `ControlTransport` loopback tunnel reusing `wslockremote.NewConn`:** Work around `OpenSSH_for_Windows_9.5p1` SSH `exec` stdin hangs by launching the remote worker with `ssh -n` in loopback-listen mode (`127.0.0.1:0` + one-time token), forwarding via `ssh -n -N -T -o ExitOnForwardFailure=yes -L 127.0.0.1:<lport>:127.0.0.1:<rport>`, authenticating with the one-time token, and injecting the resulting `net.Conn` into the existing `wslockremote.NewConn(r io.Reader, w io.Writer, nonce, opts)` mux (`agents-plugin-tool/internal/wslockremote/mux.go:99`). Healthy Linux/macOS `sshd` hosts remain on the existing `stdio` exec-mux by default.
  - *Rejected:* Requiring OpenSSH upgrades on locked-down hosts; building a second framing protocol outside `NewConn`; forcing tunnel overhead onto Linux hosts.
- **(3085)=a — Revise Wave 1 `(2829)=a` to add generic declarative process guards (`exit 75` / `exit 76`):** Explicitly amend the exclusion boundary in `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui` (`:88-90,197`) so generic, profile-declarative `guard_processes` + `guard_override_file` + `exit 75`/`exit 76` live in `ws/exec.locked` core with zero project/host/factory-specific names or logic in shipped code, tests, or manuals.
  - *Rejected:* Maintaining permanent project-local shell wrappers (`D:/sys_lock.sh`) for process-guarded hosts.
- **(3086)=a — Formal Wave 2d `ready/` ticket with Dual Sage review and live acceptance gate:** Deliver all six capabilities via this formal two-phase ticket backed by the 2026-12-09 smoke evidence, followed by `/lead-run` implementation and live verification against an idle Windows OpenSSH 9.5p1 host.
- **Compatibility Tier: T0 (Transparent Additive).**
  - *Source-backed verdict:*
    - `agents-plugin-tool/internal/wslockremote/profile.go:99-100` (`ParseProfiles`, lenient decoder called by `internal/mcp/server_exec_locked.go:80,233`, `internal/mcp/server_exec_probe.go:74`, `internal/execjob/hosted_lock_remote.go:40`, `internal/wsdashboard/lock_history.go:87`): older binaries ignore unknown JSON fields on read and continue running existing profiles normally.
    - `agents-plugin-tool/internal/wslockremote/profile.go:102-103,124-140` (`ValidateProfilesJSON` using `DisallowUnknownFields`, wired as registry `Normalize` at `internal/mcp/config_registry.go:625-634`, tested at `internal/mcp/config_lock_profiles_test.go:15-17`): config writers reject unknown keys strictly. Therefore every Wave 2d field must be added to `Profile` (`profile.go:20-40`) and the null-rejection whitelist (`profile.go:124-132`) while keeping `config_lock_profiles_test.go:15-17` rejecting truly unknown keys and preserving `internal/wsconfig/lock_profiles_test.go:11-60` round-trip compatibility.
    - Wire additions (tunnel control transport, `tar_pull` exclude/include filters, `remote_links`, `max_cpu_count`, guard exit codes `75`/`76`, and additive guard reason/detail fields) are strictly opt-in/additive; omitting them preserves exact Wave 2c behavior. When any Wave 2d worker-side capability is requested against an older worker, the controller checks additive `ControlHello.Features` tokens and fails closed with an actionable upgrade error (see `(3098)`).
    - Outcome strings stay strictly within the existing six `wslock.ValidOutcome` values (`OutcomeFail` for pre-flight `exit 75`, `OutcomeFenced` for in-flight `exit 76` + additive guard reason/detail matching `509982d86`, per `(3097)=a`), so older `ParseResult`, `wslockhistory`, and controller readers decode trailers and store history with zero rejections or dropped rows.
    - `ai-docs/manuals/ws-mcp.md:2893` (which currently says the `exec.lock_profiles` JSON schema is unchanged) must be amended to document the Wave 2d additive fields and the lenient-read / strict-write contract.
- **(3096)=a (Owner, 2026-12-09) — Scope zero-listening-port directive to dedicated telemetry channels and allow active-job `ControlTelemetry` piggyback over `(3084)=a` tunnel:** Reconciles `(3084)=a` with `261209-feat-exec-lock-resource-telemetry-backend`. Dedicated `#lk-modal` `lock-remote-telemetry` streams remain strictly outbound `stdio`-only (zero extra listening ports; skip/degrade cleanly on tunnel-only Windows profiles), while active-job `ControlTelemetry` frames piggyback over whichever `wslockremote.Conn` (`stdio` or `(3084)=a` authenticated loopback tunnel) the lock controller already established, adding zero extra listening sockets or ports beyond `(3084)=a`. (A matching clarification note is coordinated on `261209-feat-exec-lock-resource-telemetry-backend`.)
  - *Rejected:* (b) Withholding the `ControlTelemetry` feature token on `"tunnel"` transport (drops active-job remote telemetry in the 24h ring on Windows tunnel hosts); (c) Amending `261209-feat-exec-lock-resource-telemetry-backend` to allow `(3084)`-style loopback tunnels for dedicated Windows `lock-remote-telemetry` streams too (broadens listening-socket exception beyond `lock-remote-worker`).
- **(3097)=a (Owner, 2026-12-09) — Reuse existing outcomes (`OutcomeFail` / `OutcomeFenced`) + additive guard reason/detail for strict T0 compatibility:** Preserve `GuardBlockedExitCode = 75` and `GuardTerminatedExitCode = 76`, emit existing `wslock.OutcomeFail` (rank 1) on pre-flight guard block (`exit 75`) and `wslock.OutcomeFenced` (rank 3, outranking `stopped`/`cancelled`) on in-flight guard termination (`exit 76`), and carry machine-readable guard cause (`"guard_blocked"` / `"guard_terminated"` + matched process name) in an additive guard reason/detail field (and stderr notice / wake / history `Reason`), matching commit `509982d86`'s `cpu_budget_exceeded` precedent so older `ValidOutcome`/`ParseResult`/`wslockhistory` readers experience zero breakage (true T0).
  - *Rejected:* (b) Introducing new `OutcomeGuardBlocked` / `OutcomeGuardTerminated` values, reversing `509982d86`, downgrading compatibility below T0, and accepting dropped history/trailer rows on older daemons.
- **(3098) (announced, confirmed) — Additive `ControlHello.Features` capability gating and fail-closed old-worker rejection:** Per `agents-plugin-tool/internal/wslockremote/control.go:8-28`, commit `dc0a24847`, and commit `0514e3cfe`, the Wave 2d remote worker advertises additive T0 `ControlHello.Features` tokens (`FeatureRemoteLinks`, `FeatureMaxCPU`, `FeatureGuard`, `FeatureFetchFilter`). Before sending `ControlStart` (or opening `tar_pull` with filters), the controller verifies every required token for the active profile's non-empty Wave 2d fields (`remote_links`, `max_cpu_count > 0`, `guard_processes`, `fetch_excludes`/`fetch_includes`) and fails closed with an actionable `upgrade remote_bin_path` error if missing—never silently ignoring guards, links, CPU caps, or filters. For `control_transport == "tunnel"` (or Windows auto-selected tunnel), launching an older remote worker with `--listen-loopback` fails flag parsing (exit 2) before control starts and surfaces an actionable `upgrade remote_bin_path` error; `remote_env` merges into the existing `Control.Env` map on the controller side and needs no wire feature token.
  - *Rejected:* Silently ignoring requested `guard_processes`, `remote_links`, `max_cpu_count`, or `fetch_excludes`/`fetch_includes` against an older remote worker.
- **(3099) (technical, confirmed) — 30-second monotonic guard polling with immediate termination upon detection:** Poll `guard_processes` on a 30-second monotonic ticker while a guarded payload executes and immediately terminate the owned Job Object / process group (no graceful drain) once a guarded process is detected without override (bounded <= 30s detection latency), over OS-level real-time process-start event hooks (ETW/WMI) — real-time hooks add privilege/COM complexity and break cross-platform simplicity (`ai-docs/manuals/performance.md`).
  - *Rejected:* OS-level real-time process-creation hooks (ETW/WMI subscriptions).
- **(3100) (announced, confirmed) — `max_cpu_count` follows `applyJobLimits`'s unified fail-open ladder:** Per `agents-plugin-tool/internal/wslock/qos_windows.go:157-230` and Phase 2 item 3, `max_cpu_count` narrows Job Object CPU affinity as best-effort within the existing fail-open ladder: if Windows rejects the affinity mask (e.g., restricted token or multi-processor-group constraint), emit a clear `ControlNotice` and continue with `BELOW_NORMAL` and mandatory `KILL_ON_JOB_CLOSE` rather than aborting the job.
  - *Rejected:* Turning OS affinity rejection into a hard job failure (breaks `qos_windows.go:157-230`'s established fail-open QoS contract).
- **(3101) (announced, confirmed) — Explicitly supersede Wave 2c's scoped `(2998)=a` schema freeze:** Wave 2c's `(2988)=a` explicitly deferred Windows remote features to a later follow-up and `(2998)=a` kept `exec.lock_profiles` unchanged only for Wave 2c while targets were Linux-only. Owner-confirmed Wave 2d decisions `(3079)=a`, `(3084)=a`, `(3085)=a`, and `(3086)=a` supersede that Wave-2c-only freeze by adding the 8 T0 additive fields (`ParseProfiles` lenient read preserves older-binary compatibility; `ValidateProfilesJSON` strict write validates them on upgraded writers; `ai-docs/manuals/ws-mcp.md:2893` is updated accordingly).
- **(3102) (technical, confirmed) — Advertise `FeatureMaxCPU` only on platforms that enforce `max_cpu_count` (Windows in Wave 2d):** Windows remote workers advertise `FeatureMaxCPU` and enforce `max_cpu_count` via Job Object affinity; non-Windows workers omit `FeatureMaxCPU` so `(3098)`'s fail-closed check rejects profiles that configure `max_cpu_count` against Linux/macOS targets instead of silently ignoring the cap, over adding Linux `sched_setaffinity` in Wave 2d — keeps Wave 2d scoped to Windows while upholding `(3098)`'s no-silent-ignore invariant.
  - *Rejected:* Advertising `FeatureMaxCPU` on Linux/macOS without enforcement (silently ignores configured CPU caps), or expanding Wave 2d scope to implement Linux `sched_setaffinity`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

- **Implementation Conventions (required manuals):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — Zero downstream hostnames, IPs, usernames, or application/project identifiers anywhere in shipped Go code, tests, config manifests, or manuals. All Wave 2d capabilities are generic declarative `exec.lock_profiles` features.
  - `ai-docs/manuals/ws-mcp.md` — Update the Locked Execution section (`:2869+`, specifically `:2893`) with Wave 2d profile fields, transport modes, SFTP normalization, and guard exit codes.
  - `ai-docs/manuals/release-compatibility.md` — Preserve T0 transparent additive compatibility; keep lenient `ParseProfiles` and strict `ValidateProfilesJSON` for unknown keys.
  - `ai-docs/manuals/performance.md` — Zero redundant file I/O on hot interactive paths; the 30s monotonic guard watcher runs only while a guarded remote payload is executing (never when idle); `fetch_excludes`/`fetch_includes` filter server-side before opening or reading excluded files.
  - `ai-docs/manuals/testing.md` — Event-driven synchronization and CI-aware bounded waits; inject clock/ticker and process-lister interfaces for the 30s guard watcher so unit tests never rely on wall-clock sleeps.
- **Security and confinement:**
  - Loopback tunnel listener binds strictly to `127.0.0.1:0`, verifies the cryptographic random one-time token with `crypto/subtle.ConstantTimeCompare`, enforces a bounded idle accept TTL (default 30s), accepts at most one connection before closing the listener, and closes cleanly on worker exit or cancellation.
  - `remote_links` keys must pass workdir-relative validation (`ValidateRelPath` rejects `..` and absolute paths; `checkedPath` separately rejects symlink parents: agents-plugin-tool/internal/wslockremote/paths.go#L15-L18, agents-plugin-tool/internal/wslockremote/paths.go#L248-L277); targets must be validated existing absolute paths; `lock-remote-prune` (`cmd/ws-mcp/lock_remote_prune.go:196`) must unlink junction/symlink entries only and never traverse into or delete target directory contents.
  - `guard_override_file` must be checked via link-free `Lstat` (rejecting symlinks/reparse points and symlinked ancestor components within `remote_root`).
  - Remote Windows bootstrap and SSH commands must avoid shell-injection primitives and work identically whether Windows `sshd` uses `cmd.exe` or PowerShell as `DefaultShell`.
- **Concurrent work coordination:** `261209-feat-exec-lock-resource-telemetry-backend` touches `cmd/ws-mcp/lock_remote_*.go`; keep Wave 2d additions cleanly modularized in focused helper files where practical to minimize merge conflicts.

## Exact Profile & Wire Contracts

### `exec.lock_profiles` Additive Fields (`agents-plugin-tool/internal/wslockremote/profile.go:20-40`)

```go
type Profile struct {
    // ... existing fields preserved unchanged ...
    ControlTransport  string            `json:"control_transport,omitempty"`   // "", "stdio", or "tunnel" ("" => "tunnel" when target OS is windows, else "stdio")
    RemoteLinks       map[string]string `json:"remote_links,omitempty"`        // workdir-relative link path -> host absolute target directory path
    RemoteEnv         map[string]string `json:"remote_env,omitempty"`          // default remote payload env vars (caller env takes precedence)
    MaxCPUCount       int               `json:"max_cpu_count,omitempty"`       // optional logical CPU cap (> 0 narrows affinity mask within fail-open ladder; 0 = unset)
    GuardProcesses    []string          `json:"guard_processes,omitempty"`     // process image names to guard against (case-insensitive, optional .exe)
    GuardOverrideFile string            `json:"guard_override_file,omitempty"` // absolute or remote_root-relative regular file bypassing GuardProcesses
    FetchExcludes     []string          `json:"fetch_excludes,omitempty"`      // server-side tar_pull exclude globs (e.g. "*.pdb", "*.lib")
    FetchIncludes     []string          `json:"fetch_includes,omitempty"`      // optional server-side tar_pull include globs (applied before excludes)
}
```

Validation rules in `profile.go:124-215`:
- Add all 8 JSON keys to the null-rejection whitelist (`profile.go:124-132`).
- `control_transport`: `""`, `"stdio"`, or `"tunnel"` only.
- `remote_links`: each key passes `ValidateRelPath` (rejects leading slash, `..`, and control chars; normalizes empty and `.` segments: agents-plugin-tool/internal/wslockremote/paths.go#L34-L69); each value passes absolute path validation (POSIX `/...` or Windows `X:\...` / `X:/...` without control chars or UNC unless explicitly validated).
- `remote_env`: non-empty valid env var names (no `=`, `\x00`, `\r`, `\n`), values contain no `\x00`.
- `max_cpu_count`: `>= 0` (reject negative values).
- `guard_processes`: non-empty trimmed entries without path separators (`/`, `\`) or control characters.
- `guard_override_file`: when non-empty, no control characters and no `..` traversal when relative.
- `fetch_excludes` / `fetch_includes`: non-empty trimmed glob patterns without control characters, validated with `path.Match` syntax check.

### Additive `ControlStart` Wire Fields (`agents-plugin-tool/internal/wslockremote/control.go:92+`)

Carry profile runtime controls on `ControlStart` as additive `omitempty` fields, each gated by its corresponding `ControlHello.Features` token (`(3098)`):

```go
// Additive fields on wslockremote.Control (used on ControlStart):
RemoteLinks       map[string]string `json:"remote_links,omitempty"`        // gated by FeatureRemoteLinks ("remote_links")
MaxCPUCount       int               `json:"max_cpu_count,omitempty"`       // gated by FeatureMaxCPU ("max_cpu_count"; Windows workers only per (3102))
GuardProcesses    []string          `json:"guard_processes,omitempty"`     // gated by FeatureGuard ("guard_processes")
GuardOverrideFile string            `json:"guard_override_file,omitempty"` // gated by FeatureGuard ("guard_processes")
```

### Option A Loopback Tunnel Handshake (`ControlTransport == "tunnel"`)

```text
1. Controller launches remote worker with `ssh -n` (zero stdin):
   `ws-mcp lock-remote-worker --nonce <nonce> --keepalive <sec> --listen-loopback --accept-ttl 30s ...`
2. Worker binds `127.0.0.1:0`, generates a 32-byte crypto/rand hex token, writes exactly one JSON line to stdout and flushes:
   {"listen_port": <int>, "token": "<64-hex>", "ttl_sec": 30}
3. Controller allocates a free local loopback port `<lport>`, starts:
   `ssh -n -N -T -o ExitOnForwardFailure=yes -L 127.0.0.1:<lport>:127.0.0.1:<listen_port> <ssh-args>`
   If `ssh -L` exits immediately with `ExitOnForwardFailure` due to a local ephemeral-port TOCTOU collision, controller retries with a fresh local port within the remaining accept TTL.
4. Controller dials `127.0.0.1:<lport>` with a bounded short-backoff readiness retry (until the forwarded port accepts or the forwarder exits / accept TTL expires), then sends the single-line token frame:
   `WS-LOCK-TUNNEL-V1 <token>\n`
5. Worker verifies token with `subtle.ConstantTimeCompare` (rejecting/closing on mismatch or deadline expiry), closes the listener immediately after accepting the single authorized client, responds `OK\n`, and passes the `net.Conn` directly to `wslockremote.NewConn(conn, conn, nonce, opts)`.
6. Controller reads `OK\n` and passes its `net.Conn` directly to `wslockremote.NewConn(conn, conn, nonce, opts)`. All existing control frames, keepalives, channels (`sftp_push`, `tar_pull`, etc.), and shutdown semantics run unchanged.
```

*(Note: This shared tunnel launch helper is used at every `lock-remote-worker` launch site — both `lock_remote_controller.go` and `lock_remote_inspect.go` for `RemoteSnapshot` / `RemoteFence`. Active-job `ControlTelemetry` frames from `261209-feat-exec-lock-resource-telemetry-backend` may piggyback over this established `wslockremote.Conn` with zero extra listening ports per `(3096)=a`, while dedicated `#lk-modal` `lock-remote-telemetry` stays outbound `stdio`-only. Windows profiles with an explicit `remote_bin_path` must set `os_hint: "windows"` or `control_transport: "tunnel"` so transport selection does not default to `stdio` before the first platform cache write.)*

### Guard Exit Codes, Existing Outcomes & Additive Guard Reasons (`agents-plugin-tool/internal/wslock/outcome.go`, `cmd/ws-mcp/lock.go:535-557`, `(3097)=a`)

```go
const (
    GuardBlockedExitCode    = 75
    GuardTerminatedExitCode = 76

    // Machine-readable guard reasons carried in additive detail/notice/wake Reason fields
    // while keeping outcome strictly within existing wslock.ValidOutcome values (T0, 509982d86):
    GuardReasonBlocked    = "guard_blocked"
    GuardReasonTerminated = "guard_terminated"
)
```

- **Pre-flight (`exit 75`, `OutcomeFail` + `GuardReasonBlocked`):** Checked across all remote execution modes (`ModeRun`, `ModeProbe`, and `ModeHold`) before any sync, `remote_links` mutation, or payload start. If any `guard_processes` entry is running and `guard_override_file` is absent (checked link-free via `Lstat`), reject immediately with `exit 75`, existing `wslock.OutcomeFail` (rank 1), and additive guard reason `GuardReasonBlocked` + matched process name in stderr notice / wake / history `Reason`. Detached `lock-remote-prune` (`cmd/ws-mcp/lock_remote_prune_worker.go:36-80`) receives `GuardProcesses` and `GuardOverrideFile` in its JSON argv and skips the sweep cleanly (exiting 0 without modifying workspace or `.ws-prune-last`) when the guard trips.
- **In-flight (`exit 76`, `OutcomeFenced` + `GuardReasonTerminated`):** While a remote payload is running (`ModeRun` and `ModeProbe`; `ModeHold` has no payload) with non-empty `guard_processes`, a 30-second monotonic ticker checks the process list and `guard_override_file`; upon detection of a guarded process without override (bounded <= 30s detection latency), immediately terminate the owned Job Object tree (Windows `TerminateJobObject` / Job close; Unix process-group kill) without graceful drain and report `exit 76` with existing `wslock.OutcomeFenced` (rank 3, outranking `stopped`/`cancelled`) and additive guard reason `GuardReasonTerminated` + matched process name in stderr notice / wake / history `Reason` (matching `509982d86`).

### `tar_pull` Filter & Atomic Non-Destructive Local Merge (`internal/wslockremote/fetch.go`, `serve.go`, `control.go`)

- Extend `tar_pull` open metadata (`internal/wslockremote/control.go`) with optional `Excludes []string` and `Includes []string` (omitted when empty for T0 compatibility).
- `serveTarPull` (`internal/wslockremote/fetch.go:89-118`) matches relative file paths (basename and slash-normalized relative path) against `Includes` (if non-empty) and `Excludes` *before* calling `os.Open` or writing tar headers, so excluded files (e.g., `*.pdb`, `*.lib`, `*.ilk`, `*.tlog`) are never read or packed.
- Local `applyTar` (`internal/wslockremote/sync_archive.go#L202-L440`) preserves the non-destructive merge contract (`fetch.go:16-17`: overwrites and adds at the same relative path, never deletes local extras) and already writes each fetched regular file via a temp file in the destination directory followed by `os.Rename` (agents-plugin-tool/internal/wslockremote/sync_archive.go#L379-L420); native Windows atomic replacement still requires verification.

## Prior Decisions

- 509982d86 (2026-12-09, commit): "CPU trips use existing wslock OutcomeFenced (fenced), which ValidOutcome already accepts, without inventing an old-reader-rejected outcome." — bearing: constrains (honored by (3097)=a)
- 9434305b1 (2026-12-09, commit): "Probe symlink targets only for directory-only exclude candidates and never traverse them." — bearing: constrains
- 0514e3cfe (2026-12-09, commit): "Fallback requires a structured pre-mutation acknowledgement; older workers fail closed on unsupported aborts." — bearing: constrains
- 261209-feat-ws-exec-locked-wave2c-sftp-hash-skip-single-file-sync-and-ux (2026-12-09, Decisions): "Keep SSH `exec.lock_profiles` JSON schema unchanged" — bearing: contradiction-candidate, reconciled by (3079)/(3084)/(3085)/(3086)/(3101) (Wave 2c's scoped freeze applied while remote targets were Linux-only; Wave 2d adds 8 T0 additive fields)
- adf5595b9 (2026-12-08, commit): "Profile bounds chosen: prune_ttl_hours 0|1..87600, prune_max_bytes >=0, probe_cpu_percent 0|10..12800, probe_cpu_window_sec 0|2..600" — bearing: constrains
- 0d4f20558 (2026-12-07, commit): "Read parsing ignores future fields while writes reject them; known fields validate before argv construction." — bearing: constrains
- 984172b84 (2026-12-07, commit): "AfterFence runs only after the core has fenced and joined the payload and before release." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockremote/, agents-plugin-tool/internal/wslock/, agents-plugin-tool/cmd/ws-mcp/, ai-docs/manuals/ws-mcp.md |
| scope.surface | public-interface | exec.lock_profiles JSON, worker CLI flags, tar_pull metadata, guard exit codes and additive guard reasons |
| scope.new_public_symbol | yes | GuardBlockedExitCode, GuardTerminatedExitCode, GuardReasonBlocked, GuardReasonTerminated, FeatureRemoteLinks, FeatureMaxCPU, FeatureGuard, FeatureFetchFilter |
| scope.new_type_contract | yes | Eight Profile fields, StartDomainOptions.MaxCPUCount and tar_pull filter metadata |
| scope.test_surface | existing | agents-plugin-tool/internal/wslockremote/profile_test.go, mux_test.go, sync_test.go; agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap_test.go |
| complexity.reuse_points | confirmed | Read NewConn, profile parsing, remoteEnv, applyTar, applyJobLimits and prune confinement helpers |
| complexity.side_effect_risk | high | Remote sync/prune mutate files; guards terminate owned process trees |
| risk.correctness | high | Windows shell quoting, CPU masks, link exclusion and process races cross platform boundaries |
| risk.fit | high | Extends the Wave 1 exclusion boundary and Wave 2c schema-freeze decision |
| risk.test | high | Requires native Windows junction, dual-shell SSH, AV and lifecycle acceptance beyond Linux tests |
| risk.security_or_contract | high | Token authentication, link confinement, guard bypass validation and mixed-version safety need verification |

## Phases

### Phase 1: Profile Schema, Loopback Control Tunnel, Dual-Shell Windows Bootstrap & SFTP Path Normalization

Implement the transport, bootstrap, SFTP path, and profile-schema foundation required to connect to, bootstrap, and sync with Windows OpenSSH hosts (including `OpenSSH_for_Windows_9.5p1` under either `cmd.exe` or PowerShell default shells):

1. **Additive `exec.lock_profiles` schema (`agents-plugin-tool/internal/wslockremote/profile.go:20-40,124-215`):**
   - Add all 8 optional fields (`control_transport`, `remote_links`, `remote_env`, `max_cpu_count`, `guard_processes`, `guard_override_file`, `fetch_excludes`, `fetch_includes`), null-rejection whitelist entries, and strict field validators.
   - Preserve lenient reads (`ParseProfiles`) and strict writes rejecting truly unknown fields (`internal/mcp/config_lock_profiles_test.go:15-17`, `internal/wsconfig/lock_profiles_test.go:11-60`).
   - Update `ai-docs/manuals/ws-mcp.md:2869+` (specifically `:2893`), `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` (all 11 locales, per `ai-docs/manuals/config-settings-ui.md`), and `agents-plugin-tool/internal/mcp/config_registry.go:629` summary if needed to document all 8 fields, the `os_hint`/`control_transport` guidance for Windows profiles with `remote_bin_path`, and the lenient-read / strict-write T0 contract.
2. **Option A `ControlTransport` loopback tunnel (`agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go:152-262`, `lock_remote_inspect.go:82-125`, `lock_remote_worker.go:38-85`, `internal/wslockremote/mux.go:99`):**
   - Add `--listen-loopback` and `--accept-ttl` flags to `lock-remote-worker`, implementing the `127.0.0.1:0` single-accept one-time token listener (`subtle.ConstantTimeCompare`, bounded idle TTL, immediate listener close after accept, clean shutdown) and passing the accepted `net.Conn` into `wslockremote.NewConn`.
   - Implement a shared controller tunnel helper used at **every** `lock-remote-worker` launch site (`lock_remote_controller.go` AND `lock_remote_inspect.go` for `RemoteSnapshot`/`RemoteFence`): `ssh -n` worker launch + parse single-line JSON announcement + `ssh -n -N -T -o ExitOnForwardFailure=yes -L 127.0.0.1:<lport>:127.0.0.1:<rport>` (with bounded retry on local ephemeral-port TOCTOU collision) + bounded readiness dial retry within the 30s accept TTL + `WS-LOCK-TUNNEL-V1 <token>\n` handshake + `NewConn` + guaranteed teardown of both SSH processes on close/error. If an older remote worker rejects `--listen-loopback` (exit 2), surface an actionable `upgrade remote_bin_path` error.
   - Auto-select `"tunnel"` when `control_transport == ""` and target OS is Windows (`os_hint == "windows"` or cached platform file `lockReadPlatform` detects Windows); keep `"stdio"` default for Linux/macOS and explicit `"stdio"` overrides. Document that Windows profiles setting `remote_bin_path` should also set `os_hint: "windows"` or `control_transport: "tunnel"` so initial runs do not default to `stdio`.
3. **Dual `cmd.exe` / PowerShell Windows bootstrap, absolute cache path & SFTP upload (`agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap.go:31-36,253-330`, `lock_remote_controller.go:182`, `lock_remote_inspect.go:62-68`):**
   - Replace `cmd.exe`-only Windows bootstrap commands (`if not exist ... mkdir`, `certutil`, `move /Y ... >nul`, `del /Q ... >nul 2>nul`, `%OS%` probe assumptions) with shell-agnostic invocations (`powershell -NoProfile -NonInteractive -EncodedCommand ...` for Windows targets, keeping POSIX bootstrap unchanged for Unix) so bootstrap succeeds identically whether Windows `sshd` uses `cmd.exe` or PowerShell as `DefaultShell`.
   - Resolve `%LOCALAPPDATA%` to an absolute Windows path during the shell-agnostic probe and cache the resolved Windows binary path (or resolved cache root) as an additive forward-tolerant JSON field in `lockPlatformFile` (so older binaries ignore it cleanly), eliminating raw `%LOCALAPPDATA%` expansion in `lockCachePath("windows")` (`lock_remote_bootstrap.go:31-33`) which breaks under PowerShell `DefaultShell`. Update `resolveLockRemoteBinary` (`lock_remote_controller_options.go:46-54`) and `lock_remote_inspect.go:62-78` so when `os_hint: "windows"` has no cached resolved binary path yet (first run or after cache miss), controller and inspect run the shell-agnostic probe/bootstrap before the first worker launch rather than launching with an unexpanded `%LOCALAPPDATA%` path.
   - Upload `ws-mcp.exe` during Windows bootstrap via **SFTP** using the `/X:/...` drive-letter normalizer instead of legacy `scp -O` (`lock_remote_bootstrap.go:305-324`), which fails PowerShell `%VAR%` expansion and streams over SSH `exec` stdin (which hangs on `OpenSSH_for_Windows_9.5p1`).
   - Audit `profile.SSHArgs` and controller remote invocation quoting for Windows targets (`lock_remote_controller.go:182`).
4. **Windows OpenSSH SFTP drive-letter path normalization (`agents-plugin-tool/internal/wslockremote/sync_sftp.go:267-308,488,516,629`):**
   - Add a dedicated normalizer converting Windows drive-letter paths (`E:\foo\bar` or `E:/foo/bar`) to `/E:/foo/bar` for OpenSSH `sftp-server.exe` batch commands (`put`, `mkdir`, `rm`, staging paths), leaving POSIX paths (`/home/...`) untouched.
5. **Verification (Phase 1):**
   - Unit & race tests on `w5090` (`./internal/wslockremote/...`, `./internal/mcp/...`, `./internal/wsconfig/...`, `./cmd/ws-mcp/...`) covering:
     - All 8 profile fields: valid/invalid validation, null rejection, strict unknown-field rejection, lenient old-decoder round-trip.
     - Loopback tunnel end-to-end over local TCP (controller + inspect launch paths): 120+ bidirectional mux frames + 2 MiB burst payload + SHA-256 verification, bad token rejection, idle accept TTL expiry, single-accept enforcement, dial-readiness retry, local-port TOCTOU retry, and zero leaked listeners/goroutines.
     - Dual-shell Windows bootstrap command generation, resolved absolute cache path (no raw `%LOCALAPPDATA%`), SFTP binary upload, and quoting tests.
     - Settings i18n parity check across all 11 locales in `internal/wsi18n/supplemental/exec_lock_profiles.json`.
     - SFTP Windows path normalization (`E:\a\b`, `E:/a b/c`, `/posix/path`, control-char rejection).
   - `GOOS=windows GOARCH=amd64 go test -c` on affected packages + `GOOS=windows GOARCH=amd64 go vet ./...`.

### Result (0795047d) - 2026-12-09

- **Landed (`4b3d342c`, `0795047d`):**
  - Added the 8 additive T0 `exec.lock_profiles` fields (`control_transport`, `remote_links`, `remote_env`, `max_cpu_count`, `guard_processes`, `guard_override_file`, `fetch_excludes`, `fetch_includes`), null-rejection entries, and validators in `agents-plugin-tool/internal/wslockremote/profile.go` (preserving lenient `ParseProfiles` reads and strict `ValidateProfilesJSON` writes), plus updated `internal/mcp/config_registry.go`, all 11 locales in `internal/wsi18n/supplemental/exec_lock_profiles.json`, and `ai-docs/manuals/ws-mcp.md`.
  - Added Option A loopback control tunnel support (`--listen-loopback` / `--accept-ttl` on `lock-remote-worker`, single-accept `127.0.0.1:0` listener with 32-byte `crypto/rand` token verified via `crypto/subtle.ConstantTimeCompare`, shared `dialLockRemoteWorker` helper in `agents-plugin-tool/cmd/ws-mcp/lock_remote_tunnel.go` reused by both `lock_remote_controller.go` and `lock_remote_inspect.go`, Windows auto-selection, bounded readiness/local-port TOCTOU retry, exit-2 `upgrade remote_bin_path` error, and reaped worker/forwarder cleanup).
  - Replaced `cmd.exe`-only Windows bootstrap invocations with UTF-16LE base64 `powershell -NoProfile -NonInteractive -EncodedCommand` helpers in `agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap_windows_commands.go`, cached additive resolved `CacheRoot` in `lockPlatformHint` (preserving matching `CacheRoot`/`Arch` when `os_hint` matches and triggering probe/bootstrap before the first worker launch when uncached rather than passing raw `%LOCALAPPDATA%`), and switched Windows bootstrap binary upload from `scp -O` to `wslockremote.SFTPUploadFile`.
  - Added host-OS-independent Windows OpenSSH SFTP drive-letter path normalization (`NormalizeSFTPRemotePath`, `sftpJoinRemote`, `sftpQuoteRemote`) in `agents-plugin-tool/internal/wslockremote/sftp_path.go` and applied it to remote targets in `sync_sftp.go`.
- **Deviations / Decisions:**
  - Named cross-platform Windows command builder `lock_remote_bootstrap_windows_commands.go` (avoiding Go's implicit `*_windows.go` GOOS filter so Linux controllers compile).
  - Used `[System.IO.Directory]::CreateDirectory(...) | Out-Null` for `windowsBootstrapMkdir` because Windows PowerShell 5.1 `New-Item` lacks `-LiteralPath` (kept `-LiteralPath` on hash, install, and cleanup).
  - Pre-existing cosmetic drift noted: `internal/wslock/outcome.go` already defines 7 `ValidOutcome` constants (`OutcomeReleased` rank 1 through `OutcomeTimeout`/`OutcomeFenced` rank 4) matching the intended precedence; ticket prose referencing "six"/"rank 1"/"rank 3" was left intact.
- **Verification (`w5090`):**
  - `GOMAXPROCS=4 go test -p 2 -short -race -count=1 ./internal/wslock/... ./internal/wslockremote/... ./internal/wsconfig/... ./internal/wsi18n/...` — PASS (`42.204s`, `97.483s`, `23.585s`, `105.455s`; `exec_sincere-deputy-request`).
  - `python3 scripts/generate-package-assets.py && GOMAXPROCS=4 go test -p 2 -short -race -count=1 -run 'LockProfile|ExecLocked|ExecProbe|Settings|Manifest' ./internal/mcp/...` — PASS (`4.384s`; `exec_mummy-wound-language`).
  - Targeted `cmd/ws-mcp` tunnel/bootstrap/inspect tests (`exec_bankable-monorail-dweeb`: PASS `4.895s`; post-mkdir rerun `exec_nervous-overprice-duller`: PASS `3.243s`).
  - `GOMAXPROCS=4 go test -p 2 -short -count=1 -run '^TestTestwaitRatchet$' ./internal/wstestutil` — PASS (`1.411s`; `exec_mummy-wound-language`).
  - `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wslock ./internal/wslockremote ./internal/mcp ./cmd/ws-mcp` and `GOOS=windows GOARCH=amd64 go vet ./...` — PASS (`exec_sincere-deputy-request`).

### Phase 2: Windows Worker Runtime (`remote_links`, `max_cpu_count`, `remote_env`, `guard_processes`, Filtered `tar_pull`) & Live Acceptance Gate

Build on Phase 1's Windows transport, bootstrap, and profile schema to deliver all runtime capabilities and complete the live Windows acceptance gate:

1. **Additive `ControlHello.Features` & `ControlStart` wiring (`internal/wslockremote/control.go`, `cmd/ws-mcp/lock_remote_worker.go`, `lock_remote_controller.go`):**
   - Add additive `omitempty` fields on `wslockremote.Control` (`RemoteLinks`, `MaxCPUCount`, `GuardProcesses`, `GuardOverrideFile`) for `ControlStart`.
   - Advertise `FeatureRemoteLinks`, `FeatureGuard`, and `FeatureFetchFilter` in `ControlHello.Features` (`(3098)`), and advertise `FeatureMaxCPU` **only** on Windows workers where `max_cpu_count` is enforced (`(3102)`).
   - Controller fails closed with an actionable `upgrade remote_bin_path` / unsupported-platform error before `ControlStart` (or filtered `tar_pull`) whenever the active profile requests any of `remote_links`, `max_cpu_count > 0`, `guard_processes`, or `fetch_excludes`/`fetch_includes` against a remote worker lacking the corresponding token.
2. **Multi-`remote_links` (NTFS Directory Junction / POSIX symlink) and prune/sync protection:**
   - Implement `remote_links` setup in `cmd/ws-mcp/lock_remote_worker_run.go:247-260` `prepare()` (creating parent dirs as needed, verifying target directory exists, creating Windows NTFS Directory Junction via `FSCTL_SET_REPARSE_POINT` or Unix symlink, idempotently verifying existing link target and rejecting non-link collisions).
   - Automatically add every declared `remote_links` workdir-relative root to client `sync_excludes` and remote `sftp_push` delete-diff protection so linked static caches are never uploaded or deleted during incremental sync.
   - Verify `lock-remote-prune` (`cmd/ws-mcp/lock_remote_prune.go:196`, `lock_remote_prune_paths.go:22,44`) unlinks junctions/symlinks without ever traversing into or modifying target contents, backed by a real Windows NTFS junction regression test.
3. **`max_cpu_count` Job Object affinity & declarative `remote_env`:**
   - Wire `MaxCPUCount` into `StartDomainOptions` (`agents-plugin-tool/internal/wslock/domain.go:10-16`) and restructure `applyJobLimits` (`agents-plugin-tool/internal/wslock/qos_windows.go:163-230`) so `MaxCPUCount > 0` applies even on homogeneous CPUs and `cpu_affinity=all` (not only when a P-core mask is present). Compute the capped affinity mask by selecting the first `N` set bits from the effective base mask (P-core mask when active, else the current process/group affinity mask, clamping cleanly on >64-CPU groups; never blindly ANDing with `(1<<n)-1`, which can under-count or yield 0 if P-cores are non-contiguous). Preserve the existing fail-open ladder with notice on OS rejection per `(3100)`.
   - Merge `profile.RemoteEnv` into `remoteEnv` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go:59-85`) ahead of defaults and behind caller-supplied `env` (preserving case-insensitive dedupe on Windows; controller-merged into `Control.Env` so no new wire feature token is required).
4. **Declarative `guard_processes` + `guard_override_file` (`exit 75` / `exit 76`):**
   - Implement process enumeration (Windows Toolhelp/process snapshot, Unix `/proc` or `ps` fallback behind an injectable `ProcessLister` interface) with case-insensitive matching normalized for optional `.exe` suffix.
   - Implement link-free `Lstat` check for `guard_override_file` (absolute path or `remote_root`-relative path, rejecting symlinked override files or symlinked parents inside `remote_root`).
   - Enforce pre-flight guard across all remote modes (`ModeRun`, `ModeProbe`, `ModeHold`) before sync, `remote_links`, or payload launch (`exit 75`), and pass `GuardProcesses`/`GuardOverrideFile` in the detached `lock-remote-prune` JSON argv (`cmd/ws-mcp/lock_remote_prune_worker.go:52-80`) so `lock-remote-prune` skips the sweep cleanly (exit 0) when a guard process is active without override.
   - Enforce 30-second monotonic in-flight guard ticker (injectable clock/ticker for deterministic tests) while a guarded payload executes (`ModeRun` and `ModeProbe`); upon detection without override, immediately terminate the owned Job Object tree / process group and return `exit 76` (`(3099)`).
   - Wire `GuardBlockedExitCode` (`75` -> existing `OutcomeFail` + `GuardReasonBlocked` reason), `GuardTerminatedExitCode` (`76` -> existing `OutcomeFenced` + `GuardReasonTerminated` reason), and additive guard reason/detail propagation (stderr notice / wake / history `Reason`, matching `509982d86` per `(3097)=a`) through `agents-plugin-tool/internal/wslock/outcome.go`, `cmd/ws-mcp/lock.go:535-557`, `cmd/ws-mcp/lock_remote_worker_run.go:156-181`, and `cmd/ws-mcp/lock_remote_controller.go:836-846`.
5. **Server-side `fetch_excludes` / `fetch_includes` & atomic non-destructive local extraction:**
   - Pass profile `fetch_excludes` and `fetch_includes` on `tar_pull` open requests (`internal/wslockremote/control.go`, `fetch.go:31-118`, `serve.go:47-124`) and filter server-side before opening/packing files.
   - Verify/preserve local `applyTar` (`internal/wslockremote/sync_archive.go#L202-L440`) atomic per-file replacement (temp file in destination dir + `os.Rename`, including native Windows replacement verification) while preserving untouched existing files in the destination directory.
6. **Verification & Live Windows Acceptance Gate (Phase 2):**
   - Automated `w5090` `-race` tests across `./internal/wslock/...`, `./internal/wslockremote/...`, `./internal/mcp/...`, `./cmd/ws-mcp/...` + `GOOS=windows GOARCH=amd64 go test -c` + `GOOS=windows GOARCH=amd64 go vet ./...`, covering:
     - Mixed-version capability gating: old worker without `FeatureRemoteLinks`/`FeatureMaxCPU`/`FeatureGuard`/`FeatureFetchFilter` fails closed with actionable `upgrade remote_bin_path` error when requested; default Wave 2c profiles continue unchanged.
     - `remote_links` idempotency, sync/delete-diff exclusion, and `lock-remote-prune` target-preservation (including native Windows NTFS junction test).
     - `max_cpu_count` non-contiguous mask bit-selection, homogeneous/`cpu_affinity=all` handling, Windows-only `FeatureMaxCPU` fail-closed on non-Windows, and fail-open behavior + `remote_env` precedence and Windows case-insensitive dedupe.
     - `guard_processes` pre-flight `exit 75` (`OutcomeFail` + `GuardReasonBlocked`) across `ModeRun`/`ModeProbe`/`ModeHold`, detached `lock-remote-prune` guard skip, override file bypass, symlinked override rejection, in-flight `exit 76` (`OutcomeFenced` + `GuardReasonTerminated`) termination via injected ticker/lister (zero wall-clock sleeps), and T0 `ParseResult` / `ValidOutcome` / `wslockhistory` round-trip assertions verifying no unknown outcome strings are emitted.
     - `tar_pull` server-side `fetch_excludes`/`fetch_includes` (asserting excluded files are not read/packed) and atomic non-destructive local merge.
   - **Live Windows OpenSSH 9.5p1 acceptance gate** (operator-supervised against an idle Windows remote profile, coordinated with downstream host owner): verify auto-bootstrap of `ws-mcp.exe`, loopback tunnel execution, `remote_links` junction creation + preservation across sync and prune, `max_cpu_count` + `remote_env`, `fetch_paths` with `fetch_excludes` non-destructive local merge, and `guard_processes` `exit 75`/`76` + override bypass. Confirm zero downstream host/project identifiers exist in repository code, tests, or manuals.

### Result (397434ede3) - 2026-12-09

- **Landed (merge `397434ede3` on `develop`):** Wave 2d implementation + Sweep #103 Important 4 & Windows `remote_root` normalization, including delta `a404a1302b` and the `.git`+`.git/` worktree exclude doc note in `ai-docs/manuals/ws-mcp.md`.
- **Live `InspectTGV_AIDriven` (`strata`) `WJ-IC-` 4-step acceptance (`0.55.5-dev`, `66ea017040`, 2026-12-09):**
  - 1-time seed (`D:\ws-lock\seeds\inspecttgv`): 8 dirs, 328 files / 5.21 GiB, 5/5 SHA-256 match (870.2s, 6.43 MB/s).
  - Step 0 (`ws/exec.shell(profile: "wj-ic")`): 2.9s exit 0, `MSYS_NO_PATHCONV=1` propagated, 0 OpenSSH 9.5p1 stdio hangs.
  - Step 1a (root worktree `remote_links` + delta): Call 1 51.4s exit 0 (62.15 MB, 3,243 files, 8/8 NTFS directory junctions); Call 2 delta 3.8s exit 0, 8/8 junctions intact.
  - Step 1b (2nd lightweight `dev` worktree cross-worktree zero-copy): local `worktree.acquire` 0 B `_deps` copy + remote 45.9s exit 0 (61.67 MB, 3,170 files, same 8/8 single-seed NTFS junctions shared).
  - Step 2 (`guard_processes` safety proof with harmless sentinel): pre-flight exit 75 (`guard_blocked`, 1.6s, 0 B stdout) -> normal exit 0 (2.9s) -> 30s in-flight exit 76 (`guard_terminated` / `fenced`, 33s, payload terminated cleanly); cleaned up.
  - Step 3 (real `strata` Debug x64 build · hardlinks · runtime · incremental rebuild): full build 394.4s exit 0 (0 warnings/0 errors), `fsutil hardlink list` proved BOTH root and `dev` worktrees' `x64\Debug\{afcuda.dll,opencv_world4100d.dll}` are direct NTFS hardlinks to the single seed (3 paths sharing 1 physical copy); `StrataStation.exe --check-graphs .` 6.6s exit 0; `InspectTGV_Oracle.exe --test-suite-exclude=slow` 1,423/1,424 PASS (100% GPU/CUDA pass; sole failure is pre-existing `261014-bug-strata-recipe-rpc-intermittent-status`); 2nd incremental rebuild 34.5s exit 0 (0 NVCC, 4 version-stamp CLs, `x64/` preserved across delete-diff).
  - Step 4 (minimal 4-file copy-back `fetch_paths` + `fetch_dest`): 42.4s exit 0, exact 4 files (`StrataStation.exe`, `StrataVision.dll`, `StrataCore.dll`, `InspectTGV_Oracle.exe`, 127,297,536 B / ~121.4 MiB, 0 PDBs/runtime DLLs), 4/4 SHA-256 remote match.
- **Follow-ups noted:** `remote_root` `/` normalization and `.git`+`.git/` worktree exclude doc landed in `397434ede3`; `guard_processes` own-Job-Object exclusion tracked on whiteboard `(3200)`.


## Resolution (2026-12-09)

completed

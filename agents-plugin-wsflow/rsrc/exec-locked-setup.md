### exec.locked Setup

`exec.locked` serializes heavy builds, tests, and contending jobs through a per-host lock pool. Every MCP `exec.locked` call runs in the `default` pool; the tool schema omits `lane`, and any legacy `lane` argument is accepted and ignored. Omit `profile` for local execution under the local host's `default` pool, or pass `profile` (a named SSH target in `exec.lock_profiles`) to sync files, run under the remote host's `default` pool, and optionally fetch artifacts.

Configured profiles can be inspected via `ws/config.get` (`key: "exec.lock_profiles"`) or `ws/config.list`.

## Call Contract

- **Payload and mode:** exactly one non-whitespace `cmd` (Bash on every OS) or `exe`; `args` requires `exe`. `mode: "hold"` reserves the remote slot while its payload runs locally. Scope holds to active work and release promptly; never hold a slot while idle. It requires `profile` and forbids `sync_dirs`, `sync_excludes`, `sync_mode`, `fetch_paths`, `fetch_dest`, and `job_breakaway`.
- **Sync and fetch:** `sync_*` and `fetch_*` require `profile`; `fetch_dest` also requires `fetch_paths`. Paths are root-relative (`sync_dirs: ["."]` syncs the whole worktree). `fetch_dest: "."` and `"./"` normalize to the empty worktree-root prefix; both still require `profile` and `fetch_paths`.
- **Sync mode:** `sync_mode: "incremental"` (default when `sync_dirs` is non-empty) reuses the remote workspace and transfers changes; use it for repeated builds and tests. `"ephemeral"` uses a fresh workspace that is removed after the run; use it for clean, isolated verification. On a remote run-mode call, an explicit `sync_mode` requires at least one `sync_dirs` entry (omitted or `[]` is rejected before queuing). Omitting both `sync_mode` and `sync_dirs` is allowed for slot governance only: nothing is synced, the job runs against the existing remote workspace as-is (which may hold stale files from an earlier lease), and `lock_notice:` reports this.
- **Bounds:** `max_bytes` is an integer preview limit (default `4096`, max `65536`); `timeout_sec` is an integer `0..604800` (`0` disables timeout); `eta` is a Go duration string such as `"1h30m"`.
- **Reason:** always pass optional `reason` (brief explanation of why this job needs the lock; whitespace, control, and format characters collapse to single spaces, capped at 512 UTF-8 bytes). When omitted or blank, it falls back to call summary metadata (`summary`/`toolSummary`/`tool_summary`); if both are empty, the launch reply appends an additive `hint:` line (omitted from `exec.tail`, `exec.stop`, and `exec.list`).
- **Working directory:** Relative `cwd` resolves from the session root. For remote locked runs, it maps into the synced remote workspace and must stay inside the session root (`remote cwd must be inside session root`). Unlocked remote probes (`exec.shell`/`exec.run` with `profile`) use the existing remote workspace without syncing or creating it; if that workspace is missing, an omitted `cwd` falls back to the remote root, while a supplied subdirectory `cwd` errors.
- **Reply lines:** base execution lines are followed by `lock_state`, queued-only `queue_position`, hold-only `mode`, and applicable `profile`, non-normal `priority`, true `exclusive`/`job_breakaway`, `eta`, and positive `timeout_sec` lines. Ended jobs add `lock_outcome`, `fetch_status`, and `fetch_error:` when fetch fails. `fetch_error:` is T0 additive. A non-empty `lock_notice:` remains alongside output (including when a fetch error occurs) and also appears in async `[ws exec]` completion notices.

#### Remote SSH Profiles (`exec.lock_profiles`)

Configure SSH targets via `ws/config.tune` with `key: "exec.lock_profiles"`, `scope: "global"` (global-only, lead `session_key` required), and `value` as a JSON-encoded string. Profile names match `^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$` (`"local"` is reserved). Writes reject unknown fields and `null` values.

| Field | Default / Bounds | Notes |
|---|---|---|
| `host` | required | SSH host or `~/.ssh/config` alias (cannot start with `-`). |
| `remote_root` | required | Absolute POSIX (`/srv/ws`) or Windows drive (`C:/ws`) path without `..`; workspaces and `.ws-go-build` live here. |
| `user`, `port`, `identity_file` | SSH defaults / `1..65535` | Passed as `-l`, `-p`, `-i` to `ssh`. |
| `keepalive_sec` | `60` (`5..3600`) | Sets `ServerAliveInterval = keepalive_sec / 3` (`ServerAliveCountMax=3`). |
| `default_timeout_sec` | `0` (`0..604800`) | `0` disables timeout; per-call `timeout_sec` overrides. |
| `remote_bin_path` | auto on release | Absolute path to target `ws-mcp`; required for unreleased dev builds. |
| `os_hint` | `""` (`windows`, `linux`, `darwin`) | Required `"windows"` (or `control_transport: "tunnel"`) when setting `remote_bin_path` on Windows before first run. |
| `sync_driver`, `symlink_policy` | `"auto"`, `"preserve"` | Drivers: `auto`, `rsync`, `sftp`, `tar`, `none`, `external` (`sync_external_cmd`); runs hosted by the dashboard always use the tar transport (emitting a CLI-only notice when another driver is configured), while the configured driver applies to CLI `ws-mcp lock` runs. Symlinks: `preserve`, `skip`, `error`. |
| `sync_excludes` | `[]` (max `128`) | Profile-level sync exclude globs. |
| `probe_cpu_percent`, `probe_cpu_window_sec` | `150` (`10..12800`), `10` (`2..600`) | Unlocked `exec.shell`/`exec.run` remote probe CPU breaker. |

Optional runtime fields: `control_transport` (`""` auto-selects `"tunnel"` on Windows and `"stdio"` elsewhere), `remote_links` (map of workdir-relative paths to absolute host dirs; junctions on Windows, symlinks on Unix, auto-excluded from sync), `remote_env` (default env map; caller `env` overrides), `max_cpu_count` (Windows-only logical CPU cap; non-Windows workers fail closed), `guard_processes` / `guard_process_globs` / `guard_override_file` (literal and opt-in wildcard process guards: pre-flight exit `75`, in-flight termination exit `76`, and detached prune skip unless the link-free override file exists; see Process Guards below), `fetch_includes` / `fetch_excludes` (server-side `tar_pull` globs), `prune_ttl_hours` (`168`, `1..87600`), `prune_max_bytes` (`0` = TTL only), `prune_gocache_max_bytes` (`20 GiB`, `< 0` disables Go cache pruning), `prune_gocache_protect_hours` (`6`, `1..87600`), `prune_min_free_bytes` (`0` = off; evicts idle persistent workspaces oldest-first until available bytes reach it), `warn_free_bytes` (`0` = off; non-blocking entry free-space warning), and `prune_cache_subpaths` / `prune_cache_max_bytes` (workspace-relative cache dirs, max `64` entries / `256` bytes each, trimmed oldest-first across idle workspaces when their aggregate total exceeds the cap; `0` = off).

```javascript
// via ws/do (lead session)
await ws.config.tune({
  key: "exec.lock_profiles",
  scope: "global",
  session_key: sessionKey,
  value: JSON.stringify({
    "build-box": {
      host: "<host>",
      user: "builder",
      remote_root: "<remote_root>",
      os_hint: "linux",
      sync_driver: "auto",
      keepalive_sec: 60,
      default_timeout_sec: 1800,
      sync_excludes: ["target/"]
    }
  })
});
```

#### Process Guards (`guard_processes`, `guard_process_globs`, `guard_override_file`)

Process guards block entry (`exit 75`), terminate an active `run` or `probe` payload (`exit 76` via the 30-second watcher), and cause hourly remote pruning to exit `0` without modifying workspaces or `.ws-prune-last` whenever a matching process is running and `guard_override_file` is absent.

- **Literal vs. opt-in wildcard lists (coexistence):** `guard_processes` matches trimmed, case-insensitive process image names (trailing `.exe` stripped; running names take their basename first) by exact normalized equality—including literal metacharacters such as `*`, `?`, `[`, or `inspect*`. Existing `guard_processes` entries are never reinterpreted as globs or automatically migrated. `guard_process_globs` is an explicit opt-in list using Go `path.Match` syntax (`*`, `?`, `[...]`) with the same normalization. Both lists can coexist on the same profile (for example, `guard_processes: ["msbuild", "inspect*"]` alongside `guard_process_globs: ["inspect*", "tgv-*.exe", "app-?"]`); literals are checked first in configured order, then globs in configured order, returning the first matched entry.
- **Bounds and validation:** Combined `guard_processes` + `guard_process_globs` entries are capped at `128` (`<= 256` UTF-8 bytes each, non-empty, trimmed, no control characters or `/` / `\` separators; `guard_process_globs` rejects `null`, non-string items, and wrong types). Opt-in globs are validated after lowercase + trailing-`.exe` normalization at config save/read, start, and pre-flight: malformed patterns (such as `"inspect["`), empty normalized patterns (such as `".exe"`), and universal catch-alls composed solely of `*` and `?` with at least one `*` and at most one `?` (`*`, `**`, `*.exe`, `?*`, `*?`) are rejected, while literal-star classes such as `[*]` remain allowed. During execution, transient process-lister or matcher errors emit a notice and keep polling; only a real matched process terminates the job.
- **Upgrade and mixed-version behavior:** Using `guard_process_globs` requires upgrading **both** the local controller (`ws-mcp` / daemon) and the remote worker (`ws-mcp` / `remote_bin_path`). A new controller refuses any nonempty `guard_process_globs` list before start (and before deferred pruning) if the remote worker lacks `guard_wildcards`, while literal-only `guard_processes` profiles keep requiring only `guard_processes`. An older local controller ignores `guard_process_globs` on read and silently provides no wildcard protection; an older strict `ws/config.tune` writer rejects the entire `exec.lock_profiles` map if any profile in it contains `guard_process_globs` (even when editing another profile), leaving stored config unchanged. Unrelated config-key writes preserve the stored `exec.lock_profiles` JSON string intact for later reopening on an upgraded binary.
- **Linux `/proc/<pid>/comm` limit:** When `/proc/<pid>/exe` is unreadable on Linux (kernel threads, permission boundaries, or short-lived races), process enumeration falls back to `/proc/<pid>/comm`, which the kernel truncates to 15 characters; longer unreadable process names may miss exact literals or suffix-sensitive globs unless a shorter prefix glob matches.

#### Remote Sync Excludes (`exec.lock_sync_excludes`)

`exec.lock_sync_excludes` skips matching paths during remote upload and protects them from remote delete-diffs. Set it via `ws/config.tune` at `global`, `repo`, or `project` scope (`session` is rejected) as a JSON string array. Global, repo, and project layers union with the profile's `sync_excludes` and any per-call `sync_excludes` on `exec.locked` (sorted and deduplicated; an empty `[]` at a narrower scope keeps inherited patterns; max `128` entries per array and `256` bytes per pattern).

- Basename `*` and `?` globs (`"*.tmp"`), or slash-separated globs rooted at the sync dir; leading `/` anchors a basename (`"/.git"`).
- A whole `**` segment matches zero or more directories (`"**/cache/"`, `"**/node_modules/"`); partial `**` inside a segment and `[...]` classes are rejected.
- Trailing `/` matches directories only. Include both `".git"` and `".git/"` so Git worktree `.git` pointer files and standard `.git/` dirs are both excluded.

```javascript
await ws.config.tune({
  key: "exec.lock_sync_excludes",
  scope: "repo",
  value: JSON.stringify([".git", ".git/", "**/node_modules/", "dist/"])
});
// Per-call additions combine with configured excludes:
await ws.exec.locked({ profile: "build-box", sync_dirs: ["."], sync_excludes: ["tmp/"], cmd: "make test", reason: "Run remote test suite", session_key: sessionKey });
```

#### SSH & Remote Binary Prerequisites

- **Key-based non-interactive auth:** The controller invokes `ssh -T -o BatchMode=yes ...`. Password or uncached-passphrase prompts fail immediately; verify `ssh -T -o BatchMode=yes <user>@<host> true` exits `0`.
- **Non-login `PATH`:** Remote commands run in a non-login shell (`sh -c` on Unix) that skips `~/.profile` and `~/.bash_profile`. Either ensure toolchain binaries are on the default SSH `PATH`, set `PATH` in `remote_env`, or prefix commands explicitly:
  `export PATH=/usr/local/go/bin:$HOME/.cargo/bin:$PATH && cargo test`
- **Remote `ws-mcp` binary:** When `remote_bin_path` is set, the controller executes that binary. When omitted on a released build, the controller probes remote OS/arch, downloads the matching release binary and `SHA256SUMS`, verifies SHA-256, uploads via `scp -O` (`~/.cache/werkschaft/ws-mcp/<version>/ws-mcp` on Unix) or SFTP (`%LOCALAPPDATA%\werkschaft\ws-mcp\<version>\ws-mcp.exe` on Windows), re-verifies SHA-256 remotely, and caches the host hint. Unreleased controller builds cannot auto-bootstrap and require `remote_bin_path` to point to a matching target-native `ws-mcp`.

#### Per-Host Lock Profile (`~/.werkschaft/sys_lock_profile.json`)

Each host (local and every remote worker host) reads `~/.werkschaft/sys_lock_profile.json` from its OS-anchored home directory (`user.Current()` on Unix, `FOLDERID_Profile` on Windows; `HOME`/`USERPROFILE` overrides do not move it).

If the file is missing or omits `"default"` under `"lanes"`, all MCP `exec.locked` jobs on that host serialize through a single 1-slot `default` pool (`max_concurrent: 1`). Declare `"default"` with `max_concurrent` (and optional `elastic`) to restore parallelism:

```json
{
  "lanes": {
    "default": {
      "max_concurrent": 2,
      "nice": 5,
      "cpu_affinity": "auto",
      "job_breakaway": false,
      "elastic": {
        "max_slots": 6,
        "min_free_cpu_pct": 40,
        "min_free_ram_gb": 16,
        "sample_window_sec": 10,
        "cooldown_sec": 20,
        "nice_step": 2,
        "win_base_cpu_weight": 8,
        "win_elastic_cpu_weight": 2,
        "win_burst_cpu_pct": 85,
        "win_burst_hard_cap_pct": 25
      }
    }
  }
}
```

Lane fields: `max_concurrent` (`1..64`, guaranteed base slots), `nice` (`0..19`, Unix base entry priority, default `0`; Windows ignores `nice`), `cpu_affinity` (Windows-only: `"auto"` default P-core confinement on hybrid CPUs, `"p_cores"`, or `"all"`), and `job_breakaway` (Windows-only `CREATE_BREAKAWAY_FROM_JOB`, default `false`; lane `true` overrides caller `false`). Other lane keys apply only to the terminal CLI `ws-mcp lock --lane`.

| `elastic` Field | Default | Clamped Bounds | Behavior |
|---|---|---|---|
| `max_slots` | `0` (required) | `[max_concurrent, 64]` | Total slots (`base + elastic`). Elastic is ignored if `max_slots <= max_concurrent`. |
| `min_free_cpu_pct` | `40` | `[0, 100]` | Required rolling-average host free CPU %. |
| `min_free_ram_gb` | `16` | `[0, +inf)` | Required rolling-average host free RAM (GiB). |
| `sample_window_sec` | `10` | `[1, 86400]` for positive values | Rolling window; positive values below `1` clamp to `1`, values above `86400` clamp to `86400`, and `<= 0` resets to `10`. |
| `cooldown_sec` | `20` | `[0, 86400]` | Minimum seconds since last active slot acquisition (capped at `86400`). |
| `nice_step` | `2` | `[0, 19]` | Unix (Linux/macOS) entry `nice = min(19, nice + slot * nice_step)` (`0` disables). |
| `win_base_cpu_weight` | `8` | `[1, 9]` | Windows `WEIGHT_BASED` CPU rate for top `max_concurrent` FIFO jobs. |
| `win_elastic_cpu_weight` | `2` | `[1, 9]` | Windows `WEIGHT_BASED` CPU rate for elastic-ranked FIFO jobs. |
| `win_burst_cpu_pct` | `85` | `[1, 100]` | Host CPU % for 2 consecutive 2s ticks before hard-capping elastic jobs. |
| `win_burst_hard_cap_pct` | `25` | `[1, 100]` | Windows `HARD_CAP` % until CPU drops to `<= max(0, win_burst_cpu_pct - 15)` for 3 ticks. |

Admission and scheduling rules:
- **Base vs. elastic admission:** Slots below `max_concurrent` admit by FIFO immediately (`active + ahead < max_concurrent`). Slots up to `max_slots` open only for the queue head (`ahead == 0`) when the host sampler is warm (`>= 2` valid samples spanning `>= 500ms` after the discarded baseline sample), `now - max(active.acquired_at) >= cooldown_sec`, and rolling free CPU/RAM meet thresholds. Telemetry errors fail closed to `max_concurrent`; `exclusive: true` claims all `0..max_slots-1` slots and never uses elastic admission.
- **OS priority & QoS:** On Linux and macOS, entry-time `nice` is set once from the lowest free slot (`min(19, nice + slot * nice_step)`, never lowered, fail-open on `EPERM`/`EACCES`). On Windows, a 2s monitor ranks active jobs by `acquired_at` ascending: top `max_concurrent` get `BELOW_NORMAL` + `win_base_cpu_weight` (promoted automatically when earlier jobs exit, clearing any hard cap); higher ranks get `IDLE` + `win_elastic_cpu_weight` and burst `HARD_CAP` hysteresis.
- **Compatibility & clamping:** Invalid values never abort lock acquisition; out-of-range fields clamp to their nearest bound and emit a `wslock:` notice. For `sample_window_sec`, positive values below `1` clamp to `1`, values above `86400` clamp to `86400`, and non-positive values reset to the default `10`. Older binaries ignore `elastic` and enforce `max_concurrent`.

#### Holds

An `exec.locked` call nested inside an active `mode: "hold"` on the same `host` and `remote_root` (both share the `default` pool) is refused pre-flight with `hold_nesting`. Run nested remote work unlocked inside the hold (for example, `exec.shell` or `exec.run` with the same `profile`), or release the hold first.

#### Verification & Troubleshooting

Run a quick local and remote smoke test via `ws/do`:

```javascript
await ws.exec.locked({ cmd: "echo ok", reason: "Verify local lock pool", session_key: sessionKey });
await ws.exec.locked({ profile: "build-box", sync_dirs: ["."], cmd: "echo ok", reason: "Verify remote lock profile", session_key: sessionKey });
```

Confirm replies report `lock_state: done`, `lock_outcome: pass`, and no unexpected `lock_notice` warnings (CLI runs emit notices as `ws-mcp lock: notice: wslock: ...` on stderr). In the dashboard Locks view, active elastic lanes display `base <N> · max <M>` and an `elastic` badge on slots acquired above `max_concurrent`.

| Symptom | Cause / Fix |
|---|---|
| SSH fails before worker start | Non-interactive `BatchMode=yes` auth failed; verify `ssh -T -o BatchMode=yes ...` with keys/agent. |
| `command not found` on remote | Non-login shell `PATH` missing toolchains; prefix `export PATH=...:$PATH && ` or set `remote_env`. |
| `unreleased controller build` error | Dev controller will not auto-bootstrap; install `ws-mcp` remotely and set `remote_bin_path`. |
| Windows initial remote dial hangs/fails | `remote_bin_path` set without `os_hint: "windows"` or `control_transport: "tunnel"`. |
| `lock_notice: wslock: ... clamping` | Out-of-range `sys_lock_profile.json` field or `max_slots <= max_concurrent`; fix values to bounds. |
| Elastic slots never open | Missing `max_slots`, `max_slots <= max_concurrent`, `ahead > 0`, sampler not warm (`< 2` samples / `< 500ms`), `cooldown_sec` active, or free CPU/RAM below threshold. |
| `hold_nesting` refusal | `exec.locked` called inside `mode: "hold"` for same `host` + `remote_root`; use `exec.shell` unlocked or release hold. |
| Remote lacks `guard_wildcards` or old strict writer rejects map | Upgrade both local and remote `ws-mcp` (`remote_bin_path`) before using `guard_process_globs`; older strict writers reject the whole `exec.lock_profiles` map when any profile sets it. |
| Hosted job reports `lost` after interruption | A daemon restart can reattach to a surviving holder and replay output and exit status. Losing the holder without an exit record (for example, after a client reboot) leaves no trustworthy exit status. Inspect `exec.list` and `exec.tail`; output may be partial or absent. Before retrying a remote command, check independent job-specific evidence or effects: `lost` alone establishes neither success, failure, nor remote cleanup. |

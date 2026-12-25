---
summary: Install/diagnose optional gotto-hando desktop control on Windows, incl. security review
---

# gotto-hando on Windows

Computer Use is an optional, per-lead desktop-control capability. Enable it in
the lead permission menu, or enter `/computer-use <message>` in the dashboard.
A bare `/computer-use` enables access without sending a message. Child workers
cannot enable it. A read-only lead may change the toggle, but its Computer Use
calls remain unavailable until its permission level allows them.

Turning the toggle off cancels that lead's running or queued Computer Use
operation. Normal cancellation asks gotto-hando to release held input; a forced
kill can leave keys held. Read the tool result for cancellation and held-key
diagnostics.

## Installation and status

Open Settings → Execution in Global scope. The gotto-hando local path row
shows installation status, resolved path, and version, with Refresh status and
Install gotto-hando actions. Managed downloads use a pinned release and verify
its embedded SHA-256 digest and release SHA256SUMS over HTTPS. The executable
is stored in the tool cache, separate from the default Werkschaft installer.

For an approved executable already on the machine, set
`computer_use.gotto_hando_path` to its absolute path. This global-only setting
takes precedence over the managed cache and the daemon's PATH. While set, the
Settings install action is disabled; clear the override to use managed
installation. The executable must satisfy the minimum supported version,
currently gotto-hando 0.2.1.

Corporate environments can set the global-only
`computer_use.gotto_hando_mirror_url` to an HTTPS base URL serving the pinned
platform executable and SHA256SUMS under their official filenames. Mirror
downloads must still match the embedded release digest. An air-gapped machine
can use the approved local-path override instead.

## SmartScreen and endpoint protection

Corporate Windows validation with SmartScreen and AhnLab V3 has **not been
performed** for this integration. These are operational troubleshooting steps,
not recorded dogfood results or a claim that either product accepts the binary.

If Windows or endpoint protection blocks download or execution, keep the
reported detection, binary path, version, and digest for your organization's
security administrator. Follow the organization's approved software review and
allowlisting process. Keep endpoint protection enabled. When approval is
granted, place the reviewed executable in its approved location and configure
the local-path override; installing another cached copy does not establish
security approval.

If Settings reports a missing executable after an installation attempt, inspect
the displayed error and the protection product's quarantine history with your
administrator. Refresh status after resolving the issue. A blocked or invalid
local override remains authoritative until changed or cleared.

## Desktop-session diagnosis

Run Werkschaft in the interactive Windows desktop session whose applications
you want to control. A Windows service in Session 0 cannot provide the intended
desktop access. Werkschaft does not start a gotto-hando bridge.

Ask the enabled lead to read `ws/computer_use(args: ["--help-windows"])` and
`ws/computer_use(args: ["--help"])` for the installed binary's platform and input
guidance. Session or permission failures include a cached `local qinfo`
diagnostic. Report its output when investigating a failure; it describes that
machine at the time of the request.

## Remote desktop control over SSH

Remote Computer Use runs `gotto-hando local` on an approved SSH profile host
so a hosted top-level lead can control a remote desktop (for example a Windows
GUI host from a macOS Werkschaft host) without exposing the local screen.

### Permissions and target semantics

- Local and remote control are separate top-level-lead opt-ins:
  - **Allow local control** (`computer_use_access` / `로컬 제어 허용`) controls
    this machine's desktop.
  - **Allow remote control** (`computer_use_remote_access` / `원격 제어 허용`)
    controls the desktop of the bound `exec.lock_profiles` entry
    (`computer_use_remote_profile`).
- The `/computer-use` composer command and its toggle remain **local-only**
  (`computer_use_access`). They never enable, disable, or select remote
  control. Configure remote control only in New Session and Live Session
  Controls.
- `ws/computer_use({ args, target? })` resolves targets strictly with zero
  substitution between local and remote:
  - Both OFF: omitted from discovery; direct calls are refused.
  - Local-only ON: omitting `target` defaults to `"local"`; `target: "remote"`
    is refused.
  - Remote-only ON: omitting `target` defaults to `"remote"` (bound to
    `computer_use_remote_profile`); `target: "local"` is refused. Remote-only
    sessions never resolve a local `gotto-hando` binary or probe local `qinfo`.
  - Both ON: omitting `target` fails closed; every call must pass
    `target: "local"` or `target: "remote"`.
  - `args[0]` is always `"local"` for both targets; hostnames are never
    accepted in `args[0]`.
- If a server rejects `target` as an unknown argument, it predates remote
  control. Do **not** retry without `target` to reach a remote desktop:
  omitting `target` runs on the local desktop instead.
- Remote calls are serialized per remote profile connection, separately from
  the shared local desktop queue. Turning **Allow remote control** OFF, or
  changing or unbinding its profile, cancels only that session's queued and
  running remote calls; local calls keep running.

### Approved SSH profile, login home, and `PATH`

- Reuse an approved global-only `exec.lock_profiles` entry
  (`NoAgentVisible`). The `exec.lock_profiles` JSON schema is unchanged (its
  strict decoder rejects unknown fields). The dashboard receives only
  non-secret `{ name, host, os }` summaries (`os` comes from optional
  `os_hint`), never `identity_file`, `remote_env`, `sync_external_cmd`, or
  private keys. When no profiles are configured, the remote toggle is disabled
  with a setup hint pointing to `exec.lock_profiles` in Settings.
- Configure the profile for the same user account that owns the remote GUI
  session, using non-interactive key authentication (`BatchMode=yes`, `-T`).
  Remote desktop runs pass a copy of the profile with `KeepaliveSec` capped at
  15 s so OpenSSH uses `ServerAliveInterval <= 5` and `ServerAliveCountMax=3`.
- Each remote call uses a login-home-relative directory
  `.ws-computer-use/<utc-unix-seconds>-<32-hex>`. OpenSSH `ssh` and batch
  `sftp` both start in the login home on Windows and POSIX hosts, so no remote
  OS probe or shell `mktemp` is needed.
- Install `gotto-hando` >= `0.2.1` on the remote host's `PATH` as seen by
  non-interactive SSH so `gotto-hando --version` succeeds over SSH. On Windows,
  open a new SSH session after updating `PATH` so the SSH account sees the
  change. Version probes run with a 15 s budget and are cached per connection
  for 30 s (transport failures and cancellations are not cached). Keep
  endpoint protection enabled and apply the same SmartScreen/quarantine review
  process above on remote Windows hosts.

### User-run GUI bridge

Werkschaft never starts, stops, registers, or supervises
`gotto-hando --bridge`. The flags `--bridge`, `--remote-bin`,
`--expect-version`, `--inline-captures`, `--out`, and `--cancel-on-stdin-eof`
are unconditionally rejected locally before SSH is spawned. Running the bridge
is the user's explicit consent to remote control; stopping it is an instant
kill switch.

An SSH-started `gotto-hando local` detects `SSH_CONNECTION`/`SSH_TTY` (and
Session 0 on Windows) and forwards the run to the bridge over a current-user
named pipe or Unix socket. Without a running bridge in the logged-on GUI
session, `gotto-hando` aborts with `E_SESSION` (exit 4) and injects nothing.
On macOS, TCC desktop permissions also belong to the bridge process.

- **Windows (Task Scheduler logon task):** create a task launching
  `gotto-hando --bridge` with trigger **At log on** and security option **Run
  only when user is logged on**. Do not use Session 0 ("Run whether user is
  logged on or not").
- **macOS (Terminal or LaunchAgent):** run `gotto-hando --bridge` inside a
  Terminal in the logged-on GUI session, or load a user LaunchAgent into that
  GUI session so TCC grants apply to the bridge.

### Transport security

- Caller sequence text never reaches the remote command line. Validated
  positional lines or `-f`/`--file` contents (confined to the session work
  directory after symlink resolution, regular file, max 256 KiB, no NUL bytes)
  are uploaded over batch `sftp` as `<dir>/seq.txt`. File references inside
  sequence lines resolve on the remote host.
- SSH runs only fixed tokens: `gotto-hando local`, allowlisted canonical
  boolean flags (`--keep-going`, `--quiet`, `--jsonl`, `--check`, `--ir`,
  `--cap-on-error`, `--ping`, `--request-perms`), normalized `--delay <N>ms`
  (malformed values are rejected locally before spawn), optional
  `-f <dir>/seq.txt`, `--out <dir>`, `--cancel-on-stdin-eof`, and
  `--timeout <N>ms`.
- Configured `identity_file` paths (full path, both slash forms, and basename
  of length >= 3) are masked as `<identity>` in SSH output.
- Standalone `--help`, `--help-macos`, `--help-windows`, `--help-remote`, and
  `--version` calls execute on the resolved target host.

### Watchdog, no replay, and cleanup

- Default `--timeout` is 300 s (cap 540 s). Under `ws/do`, the timeout clamps
  to the remaining script budget minus a 15 s cleanup reserve and refuses
  budgets below 5 s. SFTP setup (30 s), capture fetch (60 s), and cleanup
  (20 s) run on separate bounded budgets outside the `gotto-hando` deadline.
- The local SSH process deadline is the effective deadline plus 10 s host
  grace. On cancellation or deadline, stdin closes (`--cancel-on-stdin-eof`);
  after 5 s grace, SSH is hard-killed without sending `SIGINT` (which would
  bypass upstream held-key cleanup).
- Never auto-replay after SSH exit 255, hard kill, timeout, cancellation, SSH
  signal, or remote `E_TIMEOUT`/`E_CANCELED`. Results carry
  `[held-key warning]` advising read-only inspection
  (`args: ["local", "qinfo"]` or a capture, `target: "remote"`) before
  retrying.
- When SSH completes cleanly without transport loss, hard kill, or signal
  (including remote CLI errors, timeouts, or cancellations), batch `sftp`
  fetches up to 4 regular `.png` files (<= 10 MiB each, `image/png` sniffed)
  into the local call directory.
- A deferred cleanup deletes the remote per-call directory via OS-neutral
  batch `sftp` (`-rm <dir>/*` and `rmdir <dir>`, never shell `rm -rf` or
  `rmdir /s`) under a 20 s context that survives caller cancellation. If
  cleanup fails, the result appends `[remote cleanup warning]` naming the
  profile and directory, and the next healthy remote call on that profile runs
  a best-effort sweep removing up to 32 `.ws-computer-use/*` directories older
  than 24 h.

### Remote diagnostics

- **SSH exit 255:** transport loss; the call was not replayed and carries
  `[held-key warning]`.
- **Exit 127, or `command not found` / `is not recognized` before stdout:**
  `[remote diagnostic]` naming the profile, `os_hint` (or `unknown`), and
  minimum version `0.2.1`.
- **Exit 4 with `E_SESSION`:** `[remote bridge diagnostic]` explaining that a
  user-started GUI-session `gotto-hando --bridge` is required and nothing was
  injected, followed by cached remote `qinfo` (30 s TTL).
- **Exit 4 with `E_PERMISSION`:** `[remote permission diagnostic]` plus cached
  remote `qinfo` (on macOS, request permissions with
  `ws/computer_use(args: ["local", "--request-perms"], target: "remote")`).

### Real-host acceptance procedure (not executed)

These steps are **instructions only**; no real-host Windows run has been
executed for this documentation change.

1. On the macOS Werkschaft host, configure an approved `exec.lock_profiles`
   entry for the Windows host and enable only **Allow remote control**
   (`computer_use_remote_access`). On the Windows host, confirm `gotto-hando`
   >= `0.2.1` is on the SSH account's `PATH` and start `gotto-hando --bridge`
   inside the logged-on GUI session (logon task or interactive terminal).
2. Call `ws/computer_use(target: "remote", args: ["local", "qinfo"])` and
   verify the output reports `session=bridge`.
3. Run a remote capture call, verify validated PNG attachment(s) are returned
   (at most 4 PNGs, <= 10 MiB each), and confirm no `.ws-computer-use/<id>`
   directory remains in the remote login home.
4. Stop `gotto-hando --bridge`, repeat a remote desktop call, and confirm
   `[remote bridge diagnostic]` (`E_SESSION`, exit 4) with remote `qinfo`
   appended and nothing injected on the remote desktop.

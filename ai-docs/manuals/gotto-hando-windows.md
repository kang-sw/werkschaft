---
summary: Install/diagnose optional gotto-hando desktop control (local and remote SSH) on Windows, incl. security review
---

# gotto-hando on Windows

Computer Use is an optional, per-lead desktop-control capability with separate
**Allow local control** and **Allow remote control** toggles. Enable local
control via the lead permission menu, or `/computer-use <message>` in the
dashboard (bare `/computer-use` enables local control without sending a
message). Child workers cannot enable either toggle. A read-only lead may change
the toggle, but its Computer Use calls stay unavailable until its permission
level allows them.

For remote-only sessions, skip local installation and desktop setup. See
[Remote desktop control over SSH](#remote-desktop-control-over-ssh).

Turning off local or remote control cancels only that target's running or
queued operations. Normal cancellation asks gotto-hando to release held
input. A forced kill can leave keys held. Check the tool result for
cancellation and held-key diagnostics.

## Installation and status

Settings → Execution, Global scope. The gotto-hando local path row shows install
status, resolved path, version, with Refresh status and Install gotto-hando
actions. Managed downloads use a pinned release and verify its embedded SHA-256
digest and release SHA256SUMS over HTTPS. The executable lives in the tool cache,
separate from the default Werkschaft installer.

For an approved executable already on the machine, set
`computer_use.gotto_hando_path` (global-only) to its absolute path. It takes
precedence over the managed cache and the daemon's PATH; while set, the Settings
install action is disabled (clear the override to use managed install). Minimum
supported local version: gotto-hando 0.2.1 (remote SSH hosts require `>= 0.2.2`).

Corporate environments can set global-only `computer_use.gotto_hando_mirror_url`
to an HTTPS base URL serving the pinned platform executable and SHA256SUMS under
official filenames. Mirror downloads must still match the embedded release
digest. Air-gapped machines use the approved local-path override.

## SmartScreen and endpoint protection

Corporate Windows validation with SmartScreen and AhnLab V3 has **not been
performed** for this integration. Steps below are operational troubleshooting, not
recorded dogfood results or a claim either product accepts the binary.

If Windows or endpoint protection blocks download/execution, keep the reported
detection, binary path, version, and digest for your security administrator.
Follow the organization's approved software review and allowlisting process; keep
endpoint protection enabled. When approved, place the reviewed executable in its
approved location and configure the local-path override; installing another cached
copy does not establish approval.

If Settings reports a missing executable after an install attempt, inspect the
displayed error and the protection product's quarantine history with your
administrator, then Refresh status. A blocked or invalid local override remains
authoritative until changed or cleared.

## Desktop-session diagnosis

Run Werkschaft in the interactive Windows desktop session whose applications you
want to control. A Windows service in Session 0 cannot provide desktop access.
Werkschaft does not start a gotto-hando bridge.

Ask the enabled lead to read `ws/computer_use(args: ["--help-windows"])` and
`ws/computer_use(args: ["--help"])` for the installed binary's platform and input
guidance. Session or permission failures include a cached `local qinfo`
diagnostic; report its output when investigating (it describes that machine at
request time).

## Remote desktop control over SSH

Local desktop control uses this machine's desktop, `/computer-use` (local-only),
local cancellation, and `local qinfo` on local failures. Remote desktop control
is a separate opt-in that runs `gotto-hando local` on an approved SSH profile
host without exposing the local screen.

### Permissions and target rules

Configure **Allow local control** (`computer_use_access` / `로컬 제어 허용`)
for this machine and **Allow remote control** (`computer_use_remote_access` /
`원격 제어 허용`) with an `exec.lock_profiles` entry
(`computer_use_remote_profile`) for the remote host. `/computer-use` controls
only the local toggle. Set remote control only in New Session or Live Session
Controls.

`ws/computer_use({ args, target? })` never substitutes between targets.
When both toggles are off, the tool is omitted from discovery and direct calls
are refused. With only local on, omitting `target` selects `"local"` and
`"remote"` is refused. With only remote on, omitting `target` selects
`"remote"`, `"local"` is refused, and Werkschaft never resolves a local
`gotto-hando` binary or probes local `qinfo`. With both on, omitting `target`
fails closed and every call must pass `"local"` or `"remote"`.

Action calls pass `"local"` as `args[0]` for both targets, and hostnames are
never accepted there. Standalone `--help`, `--help-macos`, `--help-windows`,
`--help-remote`, and `--version` run on the resolved target host without
creating a per-call directory.

If a server rejects `target` as an unknown argument, it predates remote
control. Do not retry without `target` to reach a remote desktop, because
omitting `target` runs on the local desktop.

Remote calls serialize per profile, separate from the local queue. Turning
**Allow remote control** off or changing or unbinding its profile cancels only
that session's queued and running remote calls. Local calls keep running.

### SSH profile, login home, and `PATH`

Reuse an approved global-only `exec.lock_profiles` entry (`NoAgentVisible`).
The schema is unchanged, and the dashboard sees only `{ name, host, os }`
(`os` comes from optional `os_hint`), never `identity_file`, `remote_env`,
`sync_external_cmd`, or private keys. With no profiles configured, the remote
toggle stays disabled with a hint pointing to `exec.lock_profiles` in Settings.

Target the user account owning the remote GUI session with non-interactive key
auth (`BatchMode=yes`, `-T`). Remote runs cap `KeepaliveSec` at 15 s
(`ServerAliveInterval <= 5`, `ServerAliveCountMax=3`). OpenSSH `ssh` and batch
`sftp` both start in the login home, so action calls create
`.ws-computer-use/<utc-unix-seconds>-<32-hex>` under the login home without an
OS probe or `mktemp`.

Keep the remote login home private regardless of OS. This design trusts other
processes running under the same account and does not guard against concurrent
same-account swaps. Before creating any per-call directory, batch `sftp` checks
`.ws-computer-use` without following symlinks (`ls -lan .`, reading `lstat`
attributes) and refuses a symlink, non-directory, group- or other-writable
directory, unrecognized mode, or ambiguous, malformed, or overflowing (> 256 KiB)
listing. If `.ws-computer-use` is missing, `mkdir` and `chmod 700` create it in
the same batch, failing immediately on any existing entry so nothing existing is
modified, and the fresh directory must then pass the same no-follow check.
Refusal for a group- or other-writable parent names `remote ~/.ws-computer-use`
and the mode. On POSIX hosts, run `chmod 700 ~/.ws-computer-use`. If refused on
Windows (where `chmod` may leave inherited ACL write grants), restrict the
directory ACL by disabling inheritance as needed, removing write ACEs for
`Everyone`, `Users`, and `Authenticated Users`, and granting access only to your
account and `SYSTEM` before retrying.

Install `gotto-hando` >= `0.2.2` on the remote host's non-interactive SSH
`PATH` so `gotto-hando --version` succeeds over SSH (`0.2.2` fixes `--bridge`
relay decoding inline captures to `--out`, whereas `0.2.1` omits `--out` files).
On Windows, open a new SSH session after editing `PATH`. Version probes use a
15 s budget and cache per connection for 30 s (transport errors and
cancellations are uncached). Apply the same endpoint protection, SmartScreen,
and quarantine review on remote Windows hosts.

### User-run GUI bridge

Werkschaft never starts, stops, registers, or supervises `gotto-hando --bridge`.
The flags `--bridge`, `--remote-bin`, `--expect-version`, `--inline-captures`,
`--out`, and `--cancel-on-stdin-eof` are rejected locally before SSH starts.
Start the bridge manually in the logged-on GUI session to allow remote control.
Stopping the bridge blocks further forwarded commands, though it does not
guarantee releasing keys already held on the desktop.

An SSH-started `gotto-hando local` detects `SSH_CONNECTION` or `SSH_TTY` (and
Session 0 on Windows) and forwards to the bridge over a current-user named pipe
or Unix socket. On macOS, TCC desktop permissions belong to the bridge process.
Without a running bridge in the logged-on GUI session, `gotto-hando` exits 4
with `E_SESSION` and injects nothing.

On Windows, create a Task Scheduler task running `gotto-hando --bridge` with
trigger **At log on** and security option **Run only when user is logged on**.
Never use Session 0. On macOS, run `gotto-hando --bridge` in a Terminal inside
the logged-on GUI session or load a GUI-session user LaunchAgent.

### Transport, watchdog, and diagnostics

Caller sequence text never appears on the remote command line. Validated lines
or `-f`/`--file` contents (symlink-resolved inside the session work directory,
regular file, max 256 KiB, no NUL bytes) upload via batch `sftp` as
`<dir>/seq.txt`, and file references inside sequence lines resolve remotely.
SSH runs only fixed tokens (`gotto-hando local`, allowlisted canonical boolean
flags `--keep-going`, `--quiet`, `--jsonl`, `--check`, `--ir`, `--cap-on-error`,
`--ping`, `--request-perms`, normalized `--delay <N>ms`, optional
`-f <dir>/seq.txt`, `--out <dir>`, `--cancel-on-stdin-eof`, and
`--timeout <N>ms`). Configured `identity_file` paths and basenames of length
>= 3 are masked as `<identity>` in SSH output.

Default `--timeout` is 300 s (cap 540 s). Under `ws/do`, it clamps to remaining
budget minus a 15 s cleanup reserve and refuses budgets below 5 s. SFTP setup
(30 s), capture fetch (60 s), and cleanup (20 s) use separate bounded budgets.
The local SSH deadline adds 10 s host grace. Cancellation or deadline closes
stdin (`--cancel-on-stdin-eof`), then hard-kills SSH after 5 s without sending
`SIGINT`.

Never auto-replay after SSH exit 255, hard kill, timeout, cancellation, SSH
signal, `E_TIMEOUT`, or `E_CANCELED`. Those results append `[held-key warning]`
advising read-only inspection before retrying. After clean SSH completion
without transport loss, hard kill, or signal, batch `sftp` fetches up to 4
regular `.png` files (<= 10 MiB each, `image/png` sniffed). Deferred batch
`sftp` cleanup runs `-rm <dir>/*` and `rmdir <dir>` (never `rm -rf` or
`rmdir /s`) under a 20 s budget. Failed cleanup appends
`[remote cleanup warning]`, and the next healthy call on that profile sweeps
up to 32 `.ws-computer-use/*` directories older than 24 h.

- Exit 255 appends `[held-key warning]` with no replay.
- Exit 127 or `command not found` / `is not recognized` before stdout appends
  `[remote diagnostic]` with the profile, `os_hint` (or `unknown`), and minimum
  version `0.2.2`.
- Exit 4 with `E_SESSION` appends `[remote bridge diagnostic]` and cached
  remote `qinfo` (30 s TTL), confirming nothing was injected.
- Exit 4 with `E_PERMISSION` appends `[remote permission diagnostic]` and cached
  remote `qinfo`. On macOS, call
  `ws/computer_use({ target: "remote", args: ["local", "--request-perms"] })`.

### Acceptance procedure

Run these steps manually to verify a Windows host from macOS.

1. Configure an `exec.lock_profiles` entry for the Windows host, enable only
   **Allow remote control**, confirm `gotto-hando` >= `0.2.2` is on the SSH
   account's `PATH`, and start `gotto-hando --bridge` in the logged-on GUI
   session.
2. Call `ws/computer_use({ target: "remote", args: ["local", "qinfo"] })` and
   expect `session=bridge`.
3. Call `ws/computer_use({ target: "remote", args: ["local", "cap"] })` and
   expect 1 to 4 validated PNG attachments (<= 10 MiB each).
4. In PowerShell on the remote host, check that no per-call directory remains
   under the login home. Check that relative paths (`.ws-computer-use/<id>`)
   resolve from the SSH login home, even when the bridge runs from a scheduled
   task with a different working directory.
   ```powershell
   Get-ChildItem -Path "$HOME\.ws-computer-use" -Force -ErrorAction SilentlyContinue
   ```
5. Stop `gotto-hando --bridge`, repeat
   `ws/computer_use({ target: "remote", args: ["local", "qinfo"] })`, and expect
   `[remote bridge diagnostic]` (`E_SESSION`, exit 4) with remote `qinfo`
   appended and nothing injected.

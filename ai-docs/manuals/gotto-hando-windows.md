---
summary: Install/diagnose optional gotto-hando desktop control on Windows, incl. security review
---

# gotto-hando on Windows

Computer Use is an optional, per-lead desktop-control capability. Enable via the
lead permission menu, or `/computer-use <message>` in the dashboard (bare
`/computer-use` enables without sending a message). Child workers cannot enable
it. A read-only lead may change the toggle, but its Computer Use calls stay
unavailable until its permission level allows them.

Toggling off cancels that lead's running or queued Computer Use operation. Normal
cancellation asks gotto-hando to release held input; a forced kill can leave keys
held. Read the tool result for cancellation and held-key diagnostics.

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
supported version: gotto-hando 0.2.1.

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

---
summary: Install and diagnose optional gotto-hando desktop control on Windows, including managed downloads and corporate security review.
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

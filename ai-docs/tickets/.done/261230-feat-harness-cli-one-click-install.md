---
title: 하네스 CLI 원클릭 설치 모달 및 원격 로그인 경계 지원
related:
  261229-refactor-desktop-hosted-zero-python: prerequisite (Workstream A landed)
  261206-feat-harness-cli-binary-heuristic-lookup-and-settings-picker: extends binary discovery and preserves Settings Account Binaries picker
  261226-feat-unified-updates-popover-shell-and-harness-helper: shares /api/harness/ route gate and harnessOpGate serialization
blocked-by: 261229-refactor-desktop-hosted-zero-python
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4b758990c26aecd8
sage-review-completeness-reviewed: 4b758990c26aecd8
promoted: 2026-12-30
completed: 2026-12-30
---

# Harness CLI One-Click Install Modal and Remote Login Boundary

## Background

With Desktop Zero-Python (`261229-refactor-desktop-hosted-zero-python`) landed, new users no longer hit a Python 3 prerequisite gate on startup, leaving missing agent harness CLIs (`claude`, `codex`, `agy`) as the main onboarding friction. Today, Home onboarding cards (`dashboard-onboarding-harness.js`) only show a manual hint and a Rescan button when a CLI is missing, and Settings > Account only exposes binary override selection and rescan. Meanwhile, authenticated remote (LAN-token) browser viewers receive `404` on all `/api/account/*` endpoints, and Home onboarding does not mount for them at all: `boot()` in `dashboard-onboarding-render.js` returns unless the page root carries `data-sysopen`, and `testdata/onboarding.test.cjs` pins "a LAN viewer makes no request". They therefore cannot start login for already-installed CLIs from Home.

This ticket implements Workstream B from `onboarding-python-cli-install-261229`: a local-only one-click CLI installation experience using Pattern B (center compact modal) with sequential single-install execution, paired with a scoped remote-viewer onboarding boundary that keeps installation strictly local-only while permitting login initiation for already-installed CLIs.

Approved visual reference: `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (Pattern B selected via `(10541)=b`).

## Decisions

- **(10541) Pattern B — Center compact modal (`b`, confirmed 2026-12-30; Home `(10506)`):** Keep the existing Home onboarding and Settings > Account card grid intact; open a centered compact modal for install confirmation (OS/shell/command preview), live installation progress/log tail, cancellation, and failure recovery. Closing the modal (`✕`, "창 닫기 (설치는 계속)", or `Esc`) leaves the installation running in the background while the card shows an active installing state and a "진행 보기" trigger to reopen the modal.
  - *Rejected:* Pattern A (inline full-width card expansion drawer) — shifts the card grid geometry.
- **(10542) Sequential single-install concurrency policy (`a`, confirmed 2026-12-30; Home `(10507)`):** Allow at most one active harness CLI installation at a time across the daemon to prevent package-manager/PATH lock contention and interleaved installer logs.
  - *Rejected:* Parallel multi-harness installs — introduces lock contention and partial-failure recovery complexity.
- **(10543) Local-only install, remote-allowed login for installed CLIs (`a`, confirmed 2026-12-30; Home `(10508)`):** Restrict one-click CLI installation strictly to local viewers (remote browser viewers see host-OS manual command copy + rescan guidance), while allowing authenticated remote browser viewers to initiate login for already-installed CLIs.
  - *Rejected:* Blocking both installation and login initiation for remote browser viewers.

- **(10544) Official standalone installers (`confirmed 2026-12-30`):** Use the vendor-owned standalone installers for all three harnesses on Windows and Unix-like hosts; these require no Node.js/npm prerequisite and cover `claude`, `codex`, and `agy`. The six verified HTTP 200 installer URLs and server-owned commands are:
  - `claude`: Windows `irm https://claude.ai/install.ps1 | iex`; Unix `curl -fsSL https://claude.ai/install.sh | bash`.
  - `codex`: Windows `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"`; Unix `curl -fsSL https://chatgpt.com/codex/install.sh | sh`.
  - `agy`: Windows `irm https://antigravity.google/cli/install.ps1 | iex`; Unix `curl -fsSL https://antigravity.google/cli/install.sh | bash`.
  Execution invariants are a server-owned command allowlist (the client names the harness only in the URL path and sends an empty JSON body, never a command string), closed stdin (non-interactive, no TTY), hidden windows and process-group tree kill (`execjob.ConfigureCommand` + `KillTree` on Windows; `Setpgid` + `-pgid` kill on Unix), a 5-minute timeout, and a bounded 64 KiB redacted + ANSI-stripped log tail.
  - **Rejected:** Windows-only installers and npm-only installation; the approved `p1202` mockup covers Windows and macOS, `agy` has no npm package, and the standalone endpoints avoid adding a Node.js/npm prerequisite.
- **(10545) Scoped remote-viewer onboarding and login boundary (`confirmed 2026-12-30`):** Keep installation and account mutation local-only. `localViewer` + `sameOrigin` + non-agent authorization is required for `POST /api/harness/{name}/install` and `POST /api/harness/{name}/install/cancel`, `POST /api/account/harness-binary/select`, account keys/slots/secrets, and `/settings`; `daemonCurlKey` is blocked. Authenticated remote LAN-token browser viewers may use only this Home onboarding route allowlist: read-only `GET /api/account/harness-auth/status`, augmented with `install: { can_run: false, host_os, shell, command }` and no secret/override mutation; `POST /api/account/harness-binary/rescan`; and `POST /api/account/harness-auth/{start,complete,cancel,reverify}`. Remote `start` must force `copy_only: true`, returning `authorize_url`/`verify_url` and `user_code` rather than having the daemon open a browser on the unattended host; `(10561)` covers vendor CLIs that open one themselves. Remote Home onboarding hides one-click install and shows host-OS manual command copy plus rescan guidance, while login initiation remains available for installed CLIs.
  - **Rejected:** Relaxing all `/api/account/*` or `/settings` for remote viewers, or letting the daemon open a browser window on the host for a remote login; both would expand account mutation or unattended-host behavior beyond the scoped onboarding boundary.
- **(10546) Local install API, rescan lifecycle, mockup fixes, and T0 compatibility (`confirmed 2026-12-30`):** Implement local-only `POST /api/harness/{name}/install` and `POST /api/harness/{name}/install/cancel` behind the existing `updatesLocal` + `updatesAllowed` + `daemonCurlKey` guard and `harnessOpGate`, with a daemon-wide single-install lock returning `409 install_in_progress`. Surface active/recent `install_attempt` through visible-only 400–900ms status polling without a new WS event; on exit 0 run server-side `Rescan` + `refreshSupportChoices` + `accountChanged` so state survives page reloads. Older daemons returning `404` must degrade to the existing manual-install hint.
  - The Pattern B implementation must fix all six audited mockup edge cases: (1) gate install/cancel and live-log visibility strictly on `localViewer`; (2) disable Retry while the install lock is active and show `409`/rescan errors inside the modal; (3) replace the post-install rescan spinner with an explicit recovery view when the binary remains undetected or a broken `missing_override` blocks Auto discovery; (4) preserve the full shipped `261206` Settings Account Binaries picker, including candidates, source/version, and missing-override warning; (5) add generic `install_failed` alongside `network` and `prompt_required`; and (6) fall back gracefully to the manual command hint on older-daemon `404` (`T0` additive, with a Scenario Sheet row at merge time).
  - **Rejected:** Moving the install API under `/api/account/harness-install/*`; the existing `/api/harness/` local-only guard and `harnessOpGate` are the compatibility-preserving boundary. The approved mockup's `mock-api.js` still uses that rejected path; follow this decision, not the mock route.
- **(10547) Placement and execution workflow (`confirmed 2026-12-30`):** Keep this work as standalone `feat` ticket `261230-feat-harness-cli-one-click-install` with `T0` compatibility, related to Zero-Python, `261206` binary picker, and `261226` updates helper. Author and promote it locally to `ready/` on Office PC under the standing hub-role boundary, then push the ticket branch and RTM to Home Mac Main for implementation.
- **(10561) Vendor CLIs that open the host browser themselves (`a`, confirmed 2026-12-30):** `copy_only` clears only the daemon's own opener, which covers `agy` and Codex `device_auth`. For a remote `start`, the server also forces Codex to `device_auth` whatever mode the client sends, and sets `BROWSER=/usr/bin/false` for Claude on Unix hosts. A Claude login may still open a browser window on a Windows host; this is accepted, and the remote viewer completes login with the shown URL. Local login behavior is unchanged.
  - **Rejected:** Refusing remote Claude login on Windows hosts - it removes remote login for one of the three CLIs on a main platform. Keeping `copy_only` alone - it accepts host windows for Codex and for Claude on Unix that can be avoided.
- **(10562) Remote Home mounts the harness chapter only (follows `(10545)`):** A remote viewer's Home shows the harness onboarding cards and no other Tutorial Hub chapter, Page 0 selector, tour, or config write, because the other chapters use `/api/config/*` and `/settings`, which are outside the `(10545)` allowlist. This supersedes the earlier "LAN viewers keep plain Home" behavior and its test for the harness cards only.
- **(10563) Remote responses stay in the `harness-auth/status` shape (follows `(10545)`):** Remote Home reads and polls `GET /api/account/harness-auth/status`, not `/api/account/status`. For a remote viewer `POST /api/account/harness-binary/rescan` answers with that same shape, because today it answers through `handleAccountStatus`, which carries key status, account slots, and conversations. Both the outer `localViewer` 404 in `handleAccount` and the inner `loopbackPeer` 403 `loopback_required` checks open for the allowlisted actions only; `harness-binary/select` keeps both.
- **(10564) Vendor prompts are disabled through the installer's own switch:** Run the Codex installer with `CODEX_NON_INTERACTIVE=1` as well as closed stdin.
  - **Rejected:** Closed stdin alone - the Unix Codex installer prompts through `/dev/tty`, which `Setpgid` does not detach when the daemon was started from a terminal, so the install would hang until its timeout.
- **(10565) Remote cards offer sign-in without a known auth state (technical, auto-confirmed 2026-12-30):** Claude and Codex report no auth state today; only the `agy` probe sets `auth_required`, so the Home card shows them as ready with no login button. A remote card offers Sign in for every installed harness that supports it and labels an unreported state as unknown, not ready. The post-install success state in the local modal offers the same action. Other local cards keep their current behavior.
  - **Rejected:** Adding Claude and Codex auth probes - a new subprocess and credential surface that this goal does not need.

## Constraints

- **Compatibility (T0):** Additive local-only routes, additive JSON fields on harness status snapshots, and 11-locale `wsi18n` keys only. No store schema, config schema, MCP tool, or `/mcp` hello change. Older daemons returning `404` on the new install endpoint must cause the UI to degrade cleanly to the existing manual-install hint. Add the next free Scenario Sheet row in `ai-docs/manuals/release-compatibility.md` at implementation/merge time; row 152 is in use on a parallel branch, so re-read the ledger then instead of assuming a number here.
- **Security & Process Hygiene:** Never accept client-supplied install commands or shell arguments. Block agent self-requests (`daemonCurlKey`). Redact credentials/tokens and strip ANSI escape sequences before buffering/returning log tails (bounded 64 KiB tail, last lines surfaced in UI). Give installer children an environment allowlist, never the full daemon environment: the existing Windows set, and a Unix set with at least `HOME`, `PATH`, temp, proxy, and CA variables; redact proxy values from output. Use `CREATE_NO_WINDOW` + job/process-group tree kill on cancel or timeout; never leave orphan installer processes. Keep global-only binary override keys (`dashboard.harness_binary_{claude,codex,agy}`) and `/settings` strictly local-only.
- **Frontend & i18n Contracts:** Follow `ai-docs/manuals/frontend-authoring.md` (no unmanaged timers/polling while hidden; condition-based waits only in tests), `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/config-settings-ui.md` (keep settings catalog/adapters/translations in sync), and `ai-docs/manuals/performance.md`. Add all new UI strings across all 11 locales in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Testing & Windows Parity:** Follow `ai-docs/manuals/testing.md` (`wstestutil.Wait*`, no raw sleeps), `TestWindowsTestStaticGuards`. Never execute live network vendor installers inside automated tests; stub command execution with deterministic fake runners covering success, cancel, timeout, `network`, `prompt_required`, generic failure, `409 install_in_progress`, and local vs remote viewer authorization.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Art

- `agents-plugin-tool/internal/wsharnessupdate/` — existing Windows-only one-click updater (`execute.go`, `execute_windows.go`, `execjob.ConfigureCommand` / `KillTree`, redacted 64 KiB `outputTail`, `launchFunc` test seam). It refuses non-Windows hosts, stops at 120 seconds, and does not strip ANSI, so the Unix path, 5-minute limit, and ANSI stripping are new work.
- `agents-plugin-tool/internal/wsdashboard/updates_routes.go` — `updatesLocal`, `updatesAllowed`, `updatesOriginOK`, and `harnessOpGate` serialization under `/api/harness/{name}/`. The gate is keyed by harness name, so the daemon-wide install lock is separate new state. `handleAccount` itself has no `daemonCurlKey` check today; `isDaemonCurlForbiddenPath` refuses agent requests to `/api/account/*` before they reach it.
- `agents-plugin-tool/internal/wsdashboard/account_harness_auth.go` & `account_harness_binary.go` — harness status snapshots, single-flight login state (`409 sign_in_in_progress`), `Rescan` + `refreshSupportChoices` + `accountChanged` cache invalidation.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-harness.js` & `dashboard-settings-account-binary.js` — Home onboarding cards and Settings > Account Binaries picker. Both are authored classic scripts; the picker model is `frontend/src/harness-binary-picker.ts`.
- `agents-plugin-tool/internal/wsdashboard/assets/confirm.js` - `window.wsConfirm`, the existing native `<dialog>` with `showModal`, Escape handling, and focus return.
- `agents-plugin-tool/internal/wsagent/{claude,codex,agy}.go` and `internal/wsexec/harnesspath_probe.go` - discovery directories already cover the official installers' default targets (`~/.local/bin`, `%LOCALAPPDATA%/Programs/OpenAI/Codex/bin`, `%LOCALAPPDATA%/agy/bin`).

## Prior Decisions

- 0a32765707 (2026-12-26, commit): "localViewer-only consent surface; no implicit updates from GET or agent self-curl; no hardcoded harness branches" — bearing: supports
- 0a32765707 (2026-12-26, commit): "Per-harness harnessOpGate: concurrent /update calls join the in-flight operation (singleflight); stop or update during a different in-flight op -> 409 harness_busy" — bearing: constrains
- 77397b0a84 (2026-12-26, commit): "Child env is an allowlist (Windows system/profile dirs, proxies, NODE_EXTRA_CA_CERTS; CLAUDE_CONFIG_DIR only for native)" — bearing: constrains
- 261226-feat-unified-updates-popover-shell-and-harness-helper (2026-12-26, Constraints): "All new `/api/updates*` and `/api/harness/*` routes MUST enforce `Cache-Control: no-store`, `localViewer`" — bearing: supports
- 261206-feat-harness-cli-binary-heuristic-lookup-and-settings-picker (2026-12-06, Decisions): "All five lookup surfaces share the same discovery/override resolver" — bearing: constrains
- f61421544c (2026-12-23, commit, comment in `dashboard-onboarding.js`): "LAN viewers keep plain Home." — bearing: contradiction-candidate

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsharnessupdate or a new installer package, wsdashboard routes and assets, wsi18n tables, tests |
| scope.surface | public-interface | new POST /api/harness/{name}/install and install/cancel; remote access to six /api/account/ actions |
| scope.new_public_symbol | yes | exported installer entry point used by wsdashboard |
| scope.new_type_contract | yes | install and install_attempt fields on harness status snapshots |
| scope.test_surface | new-files | no install tests exist; extends updates_routes_test.go, account_routes_test.go, testdata/onboarding.test.cjs |
| complexity.reuse_points | confirmed | execjob.ConfigureCommand, execjob.KillTree, outputTail, updatesLocal, updatesAllowed, wsConfirm |
| complexity.side_effect_risk | high | runs vendor installers that change the user's files and PATH |
| risk.correctness | high | daemon-wide lock, cancel, timeout, rescan, and page-reload state must agree |
| risk.fit | moderate | reverses LAN-viewer Home behavior and adds a Unix execution path |
| risk.test | moderate | needs fake runners on two platforms plus browser and visual checks |
| risk.security_or_contract | high | remote code download and execution plus a relaxed remote account boundary |

## Phases

### Phase 1: Backend One-Click Installer, Scoped Remote Onboarding Boundary, and Pattern B Modal UI

With `(10544)`–`(10547)` and `(10561)`–`(10565)` settled on 2026-12-30, this phase implements the settled API, command, authorization-boundary, and execution-workflow contract:

1. **Backend installer runner & routes:** Implement server-owned official installer execution for `claude`, `codex`, and `agy` with global sequential lock (`(10542)=a`), `harnessOpGate` serialization, cancellation with process-group tree kill, bounded redacted/ANSI-stripped log tailing, and server-side post-install binary rescan + cache refresh. Enforce strict local-only authorization for install start/cancel and log visibility (`(10543)=a`).
   - Run Windows installers through `powershell.exe` with `-NoProfile -NonInteractive -ExecutionPolicy Bypass` and `$ErrorActionPreference = 'Stop'`. On Unix, propagate a download failure (`bash -o pipefail`, or download and then run): a plain `curl | bash` exits 0 when `curl` fails, which would report success instead of `network`. The UI still shows the `(10544)` commands.
   - `install_attempt` carries `attempt`, `state` (`starting`, `running`, `cancelling`, `succeeded`, `failed`, `cancelled`), `reason`, `elapsed_ms`, and `log_tail`. The daemon keeps the last attempt per harness in memory until that harness's next install starts or the daemon stops.
2. **Scoped remote onboarding & login boundary:** Realize `(10543)=a` so authenticated remote (LAN-token) browser viewers on Home onboarding see missing-CLI host-OS manual command copy + rescan guidance (with one-click install hidden/forbidden) and can initiate/complete/cancel/reverify login for already-installed CLIs under the `(10561)`-`(10563)` and `(10565)` rules, while keeping binary override selection, secrets, install execution, and `/settings` strictly local-only.
   - Remote snapshot fields, for `status`, `rescan`, and `reverify` alike: `harness`, `label`, `available`, `probed`, `probing`, `auth_required`, `status`, `sign_in`, `binary_source`, `version`, and `install`. Omit `install_attempt`, `configured_override`, `binary_path`, `binary_error`, and `discovered_binaries`. Local responses keep every current field. The remote card offers `reverify` for `agy` only, because it answers `503 cli_unavailable` for Claude and Codex.
   - The remote card has no tier toggle, Pi row, or link to `/settings`. For `missing_override` it shows text telling the user to fix the path on the host. It reads the `providers` key of `harness-auth/status`; the current card reads `harness_auth` from `/api/account/status`.
   - In Codex `device_auth` mode the card shows `verify_url` and `user_code`, redraws when either arrives, and shows no paste form, because `complete` answers `409 callback_not_ready` outside browser mode. `dashboard-settings-account-shared.js` already renders both fields.
   - Agent self-requests stay refused on every `/api/account/*` action: `isDaemonCurlForbiddenPath` in `daemon_curl.go` already rejects the whole prefix. Opening the six remote actions must not relax it, and `handleAccount` also answers `403` to a request carrying `daemonCurlKey`.
3. **Pattern B compact modal UI (Home onboarding & Settings > Account):** Implement Pattern B (`(10541)=b`) matching `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (confirm preview, running spinner/timer/log tail/cancel/close-keep-running, background "진행 보기" re-entry on cards, sequential lock feedback, failure/cancel/post-install-not-found recovery states, 11-locale `wsi18n` translations) while preserving the full `261206` Settings Account Binaries picker.
4. **Verification:**
   - Go unit & HTTP authorization tests for installer runner (fake runner), sequential `409 install_in_progress` lock, cancel tree-kill, log redaction/ANSI stripping, server-side rescan, and local-vs-remote matrix (`404`/`403` vs allowed remote onboarding/login), including forced `copy_only`, forced Codex `device_auth`, the Claude Unix `BROWSER` value, and a remote rescan response without key, slot, or conversation data. Assert that remote `status`, `rescan`, and `reverify` responses omit `install_attempt`, `slot_id`, and host paths.
   - Installer child tests: `CODEX_NON_INTERACTIVE=1`, the environment allowlist, Unix process-group kill, and the real command wrapper run against a failing local stub to prove a download failure is not success.
   - Frontend tests: remote sign-in for each of the three harnesses, Codex device-code display, fallback to the manual hint on an older daemon's `404`, the not-detected and `missing_override` recovery views, and an unchanged `261206` picker.
   - Frontend build & fast quantitative gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py --check`, `internal/frontendcontract`, targeted Go/browser tests).
   - Visual verification: side-by-side capture comparison of the implemented Pattern B modal and Home/Settings card states against `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (local + remote viewer modes).

### Result (c9885a6871) - 2026-12-30

Home and Settings > Account now offer a shared Pattern B dialog for the official Claude, Codex and Antigravity installers. A local viewer confirms the host command before starting it. A daemon-wide reservation and the existing per-harness gate cover execution through rescan and cache refresh. Closing the dialog keeps the job running. Reopening or reloading recovers the in-memory attempt and its sanitized 64 KiB log tail. Older daemons retain manual installation guidance. Settings can render without the optional installer module.

Authenticated remote Home exposes the harness chapter and six account actions only. Its responses project provider and sign-in data without local paths, overrides, slots or install logs. Remote starts require an installed CLI and force copy-only sign-in, Codex device auth and Unix Claude browser suppression. As accepted in (10561), Windows Claude may still launch its own browser. The shipped Settings picker and local Home model controls remain available. Compatibility is T0 against `v0.57.1`, Scenario Sheet row 153.

- Verified the complete installer package on Linux (164 passes including subtests), targeted Linux installer race checks (115), focused macOS installer tests and Windows amd64 test compilation. Offline stubs exercise the actual Unix command wrapper and child cleanup. No live vendor installs or native Windows runs.
- Verified 268 targeted dashboard race checks, 93 related tests, 62 locale checks, `TestWindowsTestStaticGuards` and `TestTestwaitRatchet`. No new wait exceptions. Offline opener probes used Claude 2.1.358 with PATH and BROWSER shims, then `BROWSER=/usr/bin/false`, and Codex 0.180.0 device auth against a loopback fixture. The suppressed runs emitted sign-in information without opening a browser.
- Built 111 frontend bundles. Package asset parity, 213 frontend contract checks and `npm run --prefix frontend verify` passed (11,842 tests plus three runner-gated Chromium checks passed separately). The existing gallery-scenery and remote-chat bundles triggered two size notices. Remote jobs emitted one OpenSSH transport warning each.
- All three headless browser tests passed for the installer, picker and onboarding. Side-by-side comparisons of confirmation, running, Home, background, Settings and remote captures against the approved Pattern B reference matched the intended layout. The first comparison caught a duplicate active status badge and changing card height. The corrected card grid remains stable on background re-entry.
- Round 1 raised two Important findings. `d9b9e05088` keeps the Unix group leader unreaped until cleanup and preserves the installer's status independently of pipe draining. `c9885a6871` guards the optional Settings bundle. Both have regression tests. All four independent large reviewers recorded clean receipts for `8e2b2174de405c6bc1346fb57e2e2e5f99b046ff..c9885a687191b3b0b9b9ddbae5081b7c0344bb12` after the second round.

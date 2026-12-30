---
title: 하네스 CLI 원클릭 설치 모달 및 원격 로그인 경계 지원
related:
  261229-refactor-desktop-hosted-zero-python: prerequisite (Workstream A landed)
  261206-feat-harness-cli-binary-heuristic-lookup-and-settings-picker: extends binary discovery and preserves Settings Account Binaries picker
  261226-feat-unified-updates-popover-shell-and-harness-helper: shares /api/harness/ route gate and harnessOpGate serialization
---

# Harness CLI One-Click Install Modal and Remote Login Boundary

## Background

With Desktop Zero-Python (`261229-refactor-desktop-hosted-zero-python`) landed, new users no longer hit a Python 3 prerequisite gate on startup, leaving missing agent harness CLIs (`claude`, `codex`, `agy`) as the main onboarding friction. Today, Home onboarding cards (`dashboard-onboarding-harness.js`) only show a manual hint and a Rescan button when a CLI is missing, and Settings > Account only exposes binary override selection and rescan. Meanwhile, authenticated remote (LAN-token) browser viewers receive `404` on all `/api/account/*` endpoints and cannot start login for already-installed CLIs from Home onboarding.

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
  Execution invariants are a server-owned command allowlist (the client submits `{harness}` only, never a command string), closed stdin (non-interactive, no TTY), hidden windows and process-group tree kill (`execjob.ConfigureCommand` + `KillTree` on Windows; `Setpgid` + `-pgid` kill on Unix), a 5-minute timeout, and a bounded 64 KiB redacted + ANSI-stripped log tail.
  - **Rejected:** Windows-only installers and npm-only installation; the approved `p1202` mockup covers Windows and macOS, `agy` has no npm package, and the standalone endpoints avoid adding a Node.js/npm prerequisite.
- **(10545) Scoped remote-viewer onboarding and login boundary (`confirmed 2026-12-30`):** Keep installation and account mutation local-only. `localViewer` + `sameOrigin` + non-agent authorization is required for `POST /api/harness/{name}/install` and `POST /api/harness/{name}/install/cancel`, `POST /api/account/harness-binary/select`, account keys/slots/secrets, and `/settings`; `daemonCurlKey` is blocked. Authenticated remote LAN-token browser viewers may use only this Home onboarding route allowlist: read-only `GET /api/account/harness-auth/status`, augmented with `install: { can_run: false, host_os, shell, command }` and no secret/override mutation; `POST /api/account/harness-binary/rescan`; and `POST /api/account/harness-auth/{start,complete,cancel,reverify}`. Remote `start` must force `copy_only: true`, returning `authorize_url`/`verify_url` and `user_code` rather than opening a browser on the unattended host. Remote Home onboarding hides one-click install and shows host-OS manual command copy plus rescan guidance, while login initiation remains available for installed CLIs.
  - **Rejected:** Relaxing all `/api/account/*` or `/settings` for remote viewers, or allowing remote login to pop a browser window on the host; both would expand account mutation or unattended-host behavior beyond the scoped onboarding boundary.
- **(10546) Local install API, rescan lifecycle, mockup fixes, and T0 compatibility (`confirmed 2026-12-30`):** Implement local-only `POST /api/harness/{name}/install` and `POST /api/harness/{name}/install/cancel` behind the existing `updatesLocal` + `updatesAllowed` + `daemonCurlKey` guard and `harnessOpGate`, with a daemon-wide single-install lock returning `409 install_in_progress`. Surface active/recent `install_attempt` through visible-only 400–900ms status polling without a new WS event; on exit 0 run server-side `Rescan` + `refreshSupportChoices` + `accountChanged` so state survives page reloads. Older daemons returning `404` must degrade to the existing manual-install hint.
  - The Pattern B implementation must fix all six audited mockup edge cases: (1) gate install/cancel and live-log visibility strictly on `localViewer`; (2) disable Retry while the install lock is active and show `409`/rescan errors inside the modal; (3) replace the post-install rescan spinner with an explicit recovery view when the binary remains undetected or a broken `missing_override` blocks Auto discovery; (4) preserve the full shipped `261206` Settings Account Binaries picker, including candidates, source/version, and missing-override warning; (5) add generic `install_failed` alongside `network` and `prompt_required`; and (6) fall back gracefully to the manual command hint on older-daemon `404` (`T0` additive, with a Scenario Sheet row at merge time).
  - **Rejected:** Moving the install API under `/api/account/harness-install/*`; the existing `/api/harness/` local-only guard and `harnessOpGate` are the compatibility-preserving boundary.
- **(10547) Placement and execution workflow (`confirmed 2026-12-30`):** Keep this work as standalone `feat` ticket `261230-feat-harness-cli-one-click-install` with `T0` compatibility, related to Zero-Python, `261206` binary picker, and `261226` updates helper. Author and promote it locally to `ready/` on Office PC under the standing hub-role boundary, then push the ticket branch and RTM to Home Mac Main for implementation.

## Constraints

- **Compatibility (T0):** Additive local-only routes, additive JSON fields on harness status snapshots, and 11-locale `wsi18n` keys only. No store schema, config schema, MCP tool, or `/mcp` hello change. Older daemons returning `404` on the new install endpoint must cause the UI to degrade cleanly to the existing manual-install hint. Add the next free Scenario Sheet row in `ai-docs/manuals/release-compatibility.md` at implementation/merge time.
- **Security & Process Hygiene:** Never accept client-supplied install commands or shell arguments. Block agent self-requests (`daemonCurlKey`). Redact credentials/tokens and strip ANSI escape sequences before buffering/returning log tails (bounded 64 KiB tail, last lines surfaced in UI). Use `CREATE_NO_WINDOW` + job/process-group tree kill on cancel or timeout; never leave orphan installer processes. Keep global-only binary override keys (`dashboard.harness_binary_{claude,codex,agy}`) and `/settings` strictly local-only.
- **Frontend & i18n Contracts:** Follow `ai-docs/manuals/frontend-authoring.md` (no unmanaged timers/polling while hidden; condition-based waits only in tests), `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/config-settings-ui.md` (keep settings catalog/adapters/translations in sync), and `ai-docs/manuals/performance.md`. Add all new UI strings across all 11 locales in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Testing & Windows Parity:** Follow `ai-docs/manuals/testing.md` (`wstestutil.Wait*`, no raw sleeps), `TestWindowsTestStaticGuards`. Never execute live network vendor installers inside automated tests; stub command execution with deterministic fake runners covering success, cancel, timeout, `network`, `prompt_required`, generic failure, `409 install_in_progress`, and local vs remote viewer authorization.

## Prior Art

- `agents-plugin-tool/internal/wsharnessupdate/` — existing Windows-only one-click updater (`execute.go`, `execute_windows.go`, `execjob.ConfigureCommand` / `KillTree`, redacted 64 KiB `outputTail`).
- `agents-plugin-tool/internal/wsdashboard/updates_routes.go` — `updatesLocal`, `updatesAllowed`, `updatesOriginOK`, and `harnessOpGate` serialization under `/api/harness/{name}/`.
- `agents-plugin-tool/internal/wsdashboard/account_harness_auth.go` & `account_harness_binary.go` — harness status snapshots, single-flight login state (`409 sign_in_in_progress`), `Rescan` + `refreshSupportChoices` + `accountChanged` cache invalidation.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-harness.js` & `dashboard-settings-account-binary.js` — Home onboarding cards and Settings > Account Binaries picker.

## Phases

### Phase 1: Backend One-Click Installer, Scoped Remote Onboarding Boundary, and Pattern B Modal UI

With `(10544)`–`(10547)` confirmed on 2026-12-30, this phase implements the settled API, command, authorization-boundary, and execution-workflow contract:

1. **Backend installer runner & routes:** Implement server-owned official installer execution for `claude`, `codex`, and `agy` with global sequential lock (`(10542)=a`), `harnessOpGate` serialization, cancellation with process-group tree kill, bounded redacted/ANSI-stripped log tailing, and server-side post-install binary rescan + cache refresh. Enforce strict local-only authorization for install start/cancel and log visibility (`(10543)=a`).
2. **Scoped remote onboarding & login boundary:** Realize `(10543)=a` so authenticated remote (LAN-token) browser viewers on Home onboarding see missing-CLI host-OS manual command copy + rescan guidance (with one-click install hidden/forbidden) and can initiate/complete/cancel login for already-installed CLIs safely, while keeping binary override selection, secrets, install execution, and `/settings` strictly local-only.
3. **Pattern B compact modal UI (Home onboarding & Settings > Account):** Implement Pattern B (`(10541)=b`) matching `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (confirm preview, running spinner/timer/log tail/cancel/close-keep-running, background "진행 보기" re-entry on cards, sequential lock feedback, failure/cancel/post-install-not-found recovery states, 11-locale `wsi18n` translations) while preserving the full `261206` Settings Account Binaries picker.
4. **Verification:**
   - Go unit & HTTP authorization tests for installer runner (fake runner), sequential `409 install_in_progress` lock, cancel tree-kill, log redaction/ANSI stripping, server-side rescan, and local-vs-remote matrix (`404`/`403` vs allowed remote onboarding/login).
   - Frontend build & fast quantitative gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py --check`, `internal/frontendcontract`, targeted Go/browser tests).
   - Visual verification: side-by-side capture comparison of the implemented Pattern B modal and Home/Settings card states against `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (local + remote viewer modes).

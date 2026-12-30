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

## Open Decision Queue

Last ID: (10547)

- (10544) [open] [technical] Official standalone installers across Windows, macOS, and Linux for `claude`, `codex`, and `agy` over Windows-only or npm-only — the approved `p1202` mockup covers both Windows and macOS, official standalone installers require no Node.js/npm prerequisite (consistent with Zero-Python), `agy` has no npm package, and all six official installer endpoints were live-verified HTTP 200:
  - `claude`: Windows `irm https://claude.ai/install.ps1 | iex` / Unix `curl -fsSL https://claude.ai/install.sh | bash`
  - `codex`: Windows `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"` / Unix `curl -fsSL https://chatgpt.com/codex/install.sh | sh`
  - `agy`: Windows `irm https://antigravity.google/cli/install.ps1 | iex` / Unix `curl -fsSL https://antigravity.google/cli/install.sh | bash`
  Execution invariants: server-owned command allowlist (client submits `{harness}` only, never a command string), stdin closed (non-interactive, no TTY), hidden window / process-group tree kill (`execjob.ConfigureCommand` + `KillTree` on Windows, `Setpgid` + `-pgid` kill on Unix), 5-minute timeout, and bounded 64 KiB redacted + ANSI-stripped log tail.
- (10545) [open] [technical] Scoped remote-viewer access boundary for `(10543)=a` over relaxing all of `/api/account/*` or `/settings` — today all `/api/account/*` returns `404` (`localViewer`) and `/settings` returns `403` (`localBrowseViewer`). Keep `/api/harness/{name}/install{,/cancel}`, `/api/account/harness-binary/select`, account keys/slots/secrets, and `/settings` strictly `localViewer` + `sameOrigin` + non-agent (`daemonCurlKey` blocked). Open ONLY the Home onboarding subset to authenticated remote (LAN-token) viewers (with `sameOrigin` on writes and `daemonCurlKey` still blocked): read-only `GET /api/account/harness-auth/status` (augmented with safe `install: { can_run: false, host_os, shell, command }` and no secret/override mutation), `POST /api/account/harness-binary/rescan`, and `POST /api/account/harness-auth/{start,complete,cancel,reverify}` with remote `start` forcing `copy_only: true` so the daemon never pops a browser window on an unattended host PC and instead surfaces `authorize_url`/`verify_url` + `user_code` in the remote browser.
- (10546) [open] [technical] Local `/api/harness/{name}/install` & `install/cancel` API shape, server-side auto-rescan, mockup defect fixes, and `T0` compatibility over `/api/account/harness-install/*` — reuse existing `/api/harness/` local-only guard (`updatesLocal` + `updatesAllowed` + `daemonCurlKey` block) and `harnessOpGate` (plus daemon-wide single-install lock returning `409 install_in_progress`), surface active/recent `install_attempt` in status polling (400-900ms visible-only poll, zero new WS event), run server-side `Rescan` + `refreshSupportChoices` + `accountChanged` automatically on exit 0 (surviving page reloads), and fix all six audit defects from the mockup: (1) gate `install/cancel` and live log visibility strictly on `localViewer`, (2) disable Retry under active install lock and surface `409`/rescan errors inside the modal, (3) exit the post-install rescan spinner into an explicit recovery view if binary still is not detected or a broken `missing_override` blocks Auto discovery, (4) preserve the full shipped `261206` Settings Account Binaries picker (candidates, source/version, missing-override warning), (5) add a generic `install_failed` state alongside `network` and `prompt_required`, and (6) degrade gracefully to manual command hint on `404` from older daemons (`T0` additive; add Scenario Sheet row at merge time).
- (10547) [open] [announced] Placement and execution workflow — track as standalone `feat` ticket `261230-feat-harness-cli-one-click-install` (`T0`, `related:` Zero-Python, `261206` binary picker, `261226` updates helper), author and promote to `ready/` locally on Office PC per standing hub-role boundary, then push ticket branch + RTM to Home Mac Main for implementation.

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

Pending settlement of `(10544)–(10547)` in `## Open Decision Queue` (literal API/command/boundary contract will be finalized into `## Decisions` and this phase upon confirmation before `ready/` promotion):

1. **Backend installer runner & routes:** Implement server-owned official installer execution for `claude`, `codex`, and `agy` with global sequential lock (`(10542)=a`), `harnessOpGate` serialization, cancellation with process-group tree kill, bounded redacted/ANSI-stripped log tailing, and server-side post-install binary rescan + cache refresh. Enforce strict local-only authorization for install start/cancel and log visibility (`(10543)=a`).
2. **Scoped remote onboarding & login boundary:** Realize `(10543)=a` so authenticated remote (LAN-token) browser viewers on Home onboarding see missing-CLI host-OS manual command copy + rescan guidance (with one-click install hidden/forbidden) and can initiate/complete/cancel login for already-installed CLIs safely, while keeping binary override selection, secrets, install execution, and `/settings` strictly local-only.
3. **Pattern B compact modal UI (Home onboarding & Settings > Account):** Implement Pattern B (`(10541)=b`) matching `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (confirm preview, running spinner/timer/log tail/cancel/close-keep-running, background "진행 보기" re-entry on cards, sequential lock feedback, failure/cancel/post-install-not-found recovery states, 11-locale `wsi18n` translations) while preserving the full `261206` Settings Account Binaries picker.
4. **Verification:**
   - Go unit & HTTP authorization tests for installer runner (fake runner), sequential `409 install_in_progress` lock, cancel tree-kill, log redaction/ANSI stripping, server-side rescan, and local-vs-remote matrix (`404`/`403` vs allowed remote onboarding/login).
   - Frontend build & fast quantitative gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py --check`, `internal/frontendcontract`, targeted Go/browser tests).
   - Visual verification: side-by-side capture comparison of the implemented Pattern B modal and Home/Settings card states against `ai-docs/assets/mockups/261229/harness-cli-install/index.html` (local + remote viewer modes).

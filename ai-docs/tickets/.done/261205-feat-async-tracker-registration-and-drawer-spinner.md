---
title: "비동기 트래커 초기 등록·우상단 드로어 준비 중 스피너 UI 및 느린 PC 병목 제거"
related:
  261130-bug-ws-tracker-join-git-log-exit1: "prior synchronous 180s join hardening (completed); this ticket replaces the blocking 180s synchronous registration model with an isolated async job + drawer spinner and removes remaining Windows EDR bottlenecks"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1fe6735bd73eb64b
sage-review-completeness-reviewed: 1fe6735bd73eb64b
completed: 2026-12-06
---

# Asynchronous Tracker Registration, Top-Right Drawer Preparing Spinner UI, and Slow-PC Bottleneck Removal

## Background

A full end-to-end audit of Tracker registration on `develop` (`0a241d19d`, 2026-12-05) confirmed that previous timeout fixes (`c130ba524`, `b37b72f1d`, `3977f0a36`) are landed, yet initial registration on slow corporate Windows PCs (high antivirus/EDR file-open and subprocess overhead, slow disk/network) still suffers from two structural flaws:

1. **Blocking synchronous UI + hard 180-second cumulative ceiling:**
   - `tracker-forms.js:404-429` disables the dialog submit button while leaving Escape dismissal available (agents-plugin-tool/internal/wsdashboard/assets/tracker-forms.js#L414-L424), while `dashboard-tracker.js:564-569` performs an un-timed asynchronous browser request to the synchronous daemon `POST /tracker/register` followed by a full all-store `tkReload` before closing the dialog.
   - `tracker_routes.go:227-262` runs `Tracker.Register` synchronously under `context.WithoutCancel(r.Context())`, while `cmd/ws-mcp/tracker_host.go:25,564` and `internal/wstrackerhost/host_register.go:64,75` impose a single cumulative **180-second** deadline covering tool/key prep, `bare git init`, 3 sequential fetches (attachment, tracker, wiki), ref absorption, history/signature verification, genesis/claim push, post-push re-fetch/re-refresh, domain replay, and registry persistence.
   - Any slow corporate machine exceeding 180 s fails the entire registration with HTTP 422 (triggering slow recursive cleanup under EDR and potentially stranding remote membership if failure happens after publication), while leaving submission disabled until the response, with a static waiting message and Escape dismissal available (agents-plugin-tool/internal/wsdashboard/assets/tracker-forms.js#L412-L424).
2. **Remaining non-clone inefficiencies amplified by Windows EDR:**
   - Per-ref `update-ref` / known-ref writes / ancestry checks (`internal/wsledger/remote.go:357-443, 264`), per-attachment-ref history loops (`internal/wsledger/attach.go:194`), repeated `git version` / `ssh-keygen` PATH/spawn lookups (`internal/wsledger/store.go:230,661`), loose-ref stat walks (`internal/wsledger/stamp.go:38-73`), and temporary-file churn (`internal/wsledger/gitio.go:150`).
   - Redundant synchronous re-fetch + re-refresh immediately after a successful registration push (`agents-plugin-tool/internal/wsledger/remote.go#L799-L803`).
   - Late 5-second shared root-lock timeout (`internal/wstrackerhost/registry.go:29,175`) that can fail registration *after* remote membership publication already succeeded.
   - Cached `Host.store` calling filesystem-backed `Entry` on a cache miss while holding global `h.mu` (agents-plugin-tool/internal/wstrackerhost/host.go#L228-L243) (`internal/wstrackerhost/host.go:228`).

## Decisions

1. **Isolate initial registration as an asynchronous daemon job with immediate modal close (Owner `(2444)` note, `(2445)` note, `(2447)=a`):**
   - `POST /tracker/register` performs fast synchronous input/ID/profile validation only, creates a tracked daemon registration job, starts the registration pipeline in a background goroutine, and immediately returns `202 Accepted` with the job descriptor (`job_id`, `store_id`, `label`, `state`, `stage`, `started_at`).
   - The registration modal (`tracker-forms.js:404-429`) closes immediately upon `202 Accepted` without waiting for `tkReload` or remote fetch completion.
   - Rejected: keeping registration synchronous with a larger HTTP timeout or a generic detached toast (locks the modal or disconnects progress from the tracker entry itself).
   - (2449) `POST /tracker/register` always answers `202` with the job envelope (validation failures keep their synchronous `400`/`409`/`422` error answers); there is no synchronous opt-in. The only in-tree caller is the dashboard adapter (`dashboard-tracker.js:566`, `register:` accepts only `200` today), served by the same daemon binary, and no MCP tool calls this route. Rejected: a synchronous negotiation/opt-in mode - it would keep an unused blocking path alive with the 180 s ceiling question attached.
   - (2450) Cancellation boundary: Cancel is accepted while the job is in a stage before `publish`; it kills the active Git process tree, removes the partial local store directory, and ends in `cancelled`. From `publish` onward the job is non-cancellable (the Cancel action is hidden; the cancel endpoint answers `409`) because remote membership cannot be undone; the job runs to `finalize`. A failure after publication ends in `failed` carrying the `wsledger.PushedError` reason, and Retry re-runs registration with the same key so same-key reconciliation finishes it without a new join. Rejected: cancel at any stage - it strands published remote membership with no local store.
   - (2454) The transition into `publish` and Cancel acceptance exclude each other: under one job lock the job moves to `publish`, stops honoring Cancel, and detaches user cancellation from the push context (`context.WithoutCancel` of the job context, still carrying the network stall guards of Decision 3) before `pushAll` starts. A Cancel that wins the lock first ends the job `cancelled` before any push; one that loses answers `409`.
   - (2455) Daemon shutdown and restart: on graceful shutdown the job manager cancels every pre-`publish` job (process-tree kill + partial-directory cleanup) and lets in-flight post-`publish` jobs end as interrupted. The registration job holds the store directory's `write.lock` (`host_dispatch.go:143`) for its whole run, so on a later `Host.Register` of the same id a directory that has no registry entry and whose `write.lock` can be taken (`TryLock`) is an interrupted leftover. To close the gap between `os.Mkdir` and taking `write.lock` (a second process sharing the root could otherwise see a fresh claim's lock free), the claim (`Mkdir` + `write.lock` acquisition) and the reclaim check both run under the root `.lock` (`registry.go` `rootLockFile`, `withRootLockContext`), and the reclaimer re-checks that the registry still has no entry while holding both locks: Register reclaims it (removes and re-claims the directory) instead of failing with "already exists" (`host_register.go:115-121`); a directory whose lock is held is a live registration and keeps the existing refusal. Retry after a post-`publish` interruption therefore re-runs with the same key and reconciles. Rejected: persisting jobs across restarts - jobs stay transient (Decision 5).
   - (2456) The MCP `tk:register` path (`internal/mcp/tracker_update.go:138-140`, `trackerRegisterTimeout = 3*time.Minute` in `internal/mcp/tracker_tools.go:29`) is out of scope: it stays synchronous with its 3-minute cap and does not appear in the drawer. A `tk:register` racing a dashboard job for the same id is rejected by the directory claim (`os.Mkdir` in `host_register.go:115-121`, plus the held `write.lock` of (2455)), not only by the job manager's `409`.
   - Supersedes 261130-bug-ws-tracker-join-git-log-exit1: its decision "No acceptance-only response or background registration operation is needed" and its three-minute registration deadline are reversed for dashboard registration by owner directives (2444)/(2445)/(2447)=a, because slow corporate Windows PCs exceed the cap and the synchronous modal hides progress. Its atomic claim+member-stream push and same-key reconciliation stay (Prior Decisions).
2. **Render "Preparing" spinner state directly on the top-right Tracker drawer button row (Owner `(2445)` note, `(2447)=a`):**
   - In the top-right tracker drawer handle row (`tracker-mount.js:62-64`, `tracker.css:230-247`, `tracker-render.js:40-57, 186-195`), an in-progress registration appears immediately as a pending tracker drawer button (alongside existing store handles and `+ store` `#tkadd`), displaying the 8-frame digital spinner to indicate preparation in progress. (2448) The 8-frame spinner reuses the existing 8-step pattern `background: var(--ws-sp8)` + `animation: ws-step-rot var(--T8) steps(8, end)` (`dashboard-exec-hud.css:87` `.xp-dot[data-st="running"]`). (2453) `--ws-sp8` is defined today only in `dashboard-companion-rig-studio.css:735`, which the dashboard page does not load (style lists in `pages.go`), so `tracker.css` defines `--ws-sp8` scoped to the tracker root `.tk` (the handle row `.tk .tk-handles` sits inside it, `tracker.css:230`), leaving Rig Studio's definition untouched. Rejected: a global `:root` definition in `dashboard-motion.css` - it would also start painting about ten existing dashboard surfaces that use `var(--ws-sp8)` and render transparent today (`dashboard.css:306`, `dashboard-exec-hud.css:87`, `dashboard-gitpage.css:95,126`, `dashboard-onboarding.css:123,231`, `dashboard-voice.css:21,47,83`, `dashboard-settings-tiers.css:132`), a visual change outside this ticket. The new spinner selector joins the shared animation-pause selectors in `dashboard-motion.css`, the motion-pause list in `dashboard-rail-popovers.js:613`, `tracker.css`'s own pause/reduced-motion rules (`tracker.css:159,342`), the phase seeding in `dashboard-animation.js`, and `css_animation_invariant_test.go`. Rejected: copying the `.xp-dot` rule without the token - the masked element renders transparent on the dashboard. Rejected: `ws-spin-blocks` (3-block, `--T4`, `wswhiteboard/assets/page.css:474-477`) and `.spin` / `.tk .tk-qspin` (6-step, `dashboard-motion.css:19`, `tracker.css:109`) - the owner directive names an 8-frame spinner.
   - Hovering/clicking the pending drawer button shows live stage progress (e.g. initializing, fetching remote, verifying history/signatures, publishing membership, finalizing), elapsed time, and explicit Cancel; on failure, the button enters an error state with diagnostic message, Retry (reusing same-key reconciliation where applicable), and Dismiss actions.
   - When registration completes, the pending drawer button transitions seamlessly into the normal clickable tracker handle button without blocking other UI interactions.
   - Broadcast job state updates over the existing WebSocket/SSE `tracker` stream (`dashboard-stream.js:1164-1168`, `dashboard-tracker-palette.js:323-338`, `dashboard-tracker.js:364-383`) and include active/failed registration jobs in the tracker status/list snapshot so browser refresh preserves the drawer spinner state.
   - Rejected: floating top-right toast notifications unrelated to the drawer handle row.
3. **Remove the cumulative 180-second wall-clock registration ceiling; use per-network stall protection instead (Owner `(2444)` note, `(2447)=a`):**
   - Remove the blanket 180-second cumulative registration timeout in `cmd/ws-mcp/tracker_host.go:25,564` and `internal/wstrackerhost/host_register.go:64,75` so slow corporate Windows PCs can finish multi-minute or multi-hour registrations cleanly as long as work is progressing.
   - Retain explicit user cancellation (`POST /tracker/register/jobs/{id}/cancel` or equivalent job cancel endpoint) and per-network-call stall protection (OpenSSH connect timeout + Git low-speed / per-remote-command idle guard, not a total wall-clock cap) so genuinely dead network connections fail cleanly and offer Retry instead of hanging forever.
   - (2452) Stall guard per transport: Git's `http.lowSpeedLimit`/`http.lowSpeedTime` cover only HTTP(S) remotes, and `ConnectTimeout=5` (`gitbatch/gitbatch.go:81`) covers only connection setup, so the OpenSSH batch command also carries `-o ServerAliveInterval=15 -o ServerAliveCountMax=4` (a dead established connection fails in about a minute while a slow but live transfer keeps running); HTTP(S) remotes get `http.lowSpeedLimit=1` / `http.lowSpeedTime=600` on registration network calls (below 1 byte/s for 10 minutes; generous because Git counts a server that is silently computing a pack as low speed). The guards apply in every stage, including `publish` and the post-push fetch, so a stall after publication ends the job `failed` with same-key Retry rather than hanging non-cancellable. PuTTY `plink` (`-batch`, no dead-peer timeout option) is a known limitation: a plink stall before `publish` is ended by Cancel; one after `publish` is recorded in Constraints as out of scope. Rejected: an output-idle watchdog per remote command - Git push/fetch can stay silent while the server works, so it would kill healthy slow registrations.
   - Protect late post-push finalization: after remote publication succeeds, retry `stores.json` (agents-plugin-tool/internal/wstrackerhost/registry.go#L22-L29) root-lock acquisition with bounded backoff rather than aborting registration on a single 5-second contention window.
4. **Eliminate non-clone slow-PC inefficiencies in Phase 2 (Owner `(2447)=a`):**
   - Batch ref updates via `git update-ref --stdin` and batch known-ref writes (`internal/wsledger/remote.go:264,357-443`), batch attachment-history reads (`internal/wsledger/attach.go:194`), eliminate the redundant synchronous post-push re-fetch/re-refresh (`agents-plugin-tool/internal/wsledger/remote.go#L799-L803`) when push already proved remote parity ((2451) guarded: today that fetch + `refresh` is what detects `pendingLocked().IDTaken` and reconciles a lost claim, so removal is allowed only when the landed atomic claim+member-stream push provably excludes a competing same-id claim, demonstrated by failure-injection tests for a concurrent same-id claim and a lost push acknowledgement; otherwise the fetch stays and only redundant work inside it is trimmed. Rejected: unconditional removal - it would silently drop `ErrIDTaken` detection), cache `git version`/`ssh-keygen` discovery per host lifetime, remove `h.mu`-held filesystem `Entry` reads in `Host.store` (`internal/wstrackerhost/host.go:228`), and record per-stage registration timing + Git subprocess spawn counters.
5. **Compatibility tier: `T0` (transparent):**
   - Dashboard frontend and HTTP/WebSocket handlers are served by the same daemon binary. No MCP tool signature, `/mcp` hello, persisted tracker ledger event type, or on-disk `stores.json` (agents-plugin-tool/internal/wstrackerhost/registry.go#L22-L29) schema breaks old binaries (registration jobs are daemon-managed transient state; `POST /tracker/register` changes from `200` to `202` + job envelope per (2449), and its only caller, the dashboard adapter, ships in the same binary).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **i18n completeness:** Every new user-facing stage/status/cancel/retry string MUST be added across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` and pass `go test ./internal/wsi18n/...`.
- **Safe cancellation & same-key idempotency:** Cancelling a registration job must kill the active Git process tree cleanly (including Windows process-tree termination delegated to `execjob.KillTree` in `internal/gitbatch/proc_windows.go` (agents-plugin-tool/internal/gitbatch/proc_windows.go#L17-L25)) and clean up partial local state without corrupting existing stores, within the pre-`publish` cancellation boundary of Decision 1 (2450); retrying after an uncertain post-push failure must preserve same-key reconciliation (`261130-bug-ws-tracker-join-git-log-exit1`).
- **Signed ancestry integrity:** Phase 2 optimizations must NOT introduce shallow/truncated fetches that bypass signed genesis or causal ancestry verification.
- **Windows verification:** Run `GOOS=windows go vet ./...` and verify subprocess/file-open reductions in unit tests (`ai-docs/manuals/performance.md`).
- **Out of scope:** the MCP `tk:register` path keeps its synchronous 3-minute cap (Decision 1 (2456)); a dead-peer stall on a PuTTY `plink` remote after `publish` has no transport guard (Decision 3 (2452)).

## Prior Decisions

- 261130-bug-ws-tracker-join-git-log-exit1 (2026-12-01, Decisions): "No acceptance-only response or background registration operation is needed" and the three-minute registration deadline — bearing: superseded for dashboard registration (see Decision 1, Supersedes line)
- 3aadd18c3 (2026-12-04, commit): "Snapshots live only within an uninterrupted store lock; successful update-ref commands update the map." — bearing: constrains
- 261130-bug-ws-tracker-join-git-log-exit1 (2026-12-01, commit cf9b444a1): "Send the unpublished claim with the member stream in one atomic push so a lost acknowledgement can be reconciled by retrying with the same key." — bearing: constrains
- 7e3ed3e56 (2026-12-02, commit): "Preserve Tracker-owned handle slots, the universal add button and the original AD.register flow." — bearing: constrains
- 0db1f2b0e (2026-11-18, commit): "All four drawers share one read-only maximum so panels, git, search and tracker cannot reopen at stale or tiny persisted heights" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/tracker_host.go, internal/wstrackerhost/host_register.go, internal/wsledger/remote.go, internal/wsdashboard/assets/tracker-forms.js (internal paths relative to agents-plugin-tool/) |
| scope.surface | cross-module | Host.Register, TrackerHost adapter, dashboard HTTP registration and tracker stream |
| scope.new_public_symbol | yes | new HTTP registration-job cancel/dismiss/retry endpoints |
| scope.new_type_contract | yes | 202 job descriptor and active/failed job snapshot contract in Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/wstrackerhost/host_register_test.go, agents-plugin-tool/internal/wsledger/remote_test.go, agents-plugin-tool/internal/wsdashboard/tracker_routes_test.go; new browser scenarios planned, filenames unspecified |
| complexity.reuse_points | confirmed | existing tracker revision nudge, tkReload, per-store handles, batchRunner and gitbatch process-tree cancellation read in tree |
| complexity.side_effect_risk | high | cancellation and retries cross remote membership publication and local registry persistence |
| risk.correctness | high | batched ref absorption and removal of post-push reconciliation must preserve signed ancestry and lost-claim handling |
| risk.fit | high | job ownership crosses host, daemon adapter, HTTP, stream snapshots and shared drawer renderer |
| risk.test | high | needs deterministic stall/cancel/post-push fault injection plus Windows and browser acceptance |
| risk.security_or_contract | high | changes synchronous HTTP completion contract and touches signature verification, claim integrity and diagnostic exposure |

## Phases

### Phase 1: Asynchronous Registration Protocol, Unlimited-Progress Execution, and Top-Right Drawer Spinner UI

- Add a daemon-side registration job manager in `internal/wstrackerhost` / `cmd/ws-mcp/tracker_host.go` tracking per-job `id`, `store_id`, `label`, `state` (`running`/`succeeded`/`failed`/`cancelled`), `stage` (`init`/`fetch`/`absorb`/`verify`/`publish`/`finalize`), `started_at`, `updated_at`, `error`, and cancel func; expose job snapshots via tracker status/list HTTP response and push state transitions over the existing `tracker` WebSocket/SSE stream (`tracker_helpers.go`, `dashboard-stream.js:1164-1168`), plus a cancel/dismiss/retry endpoint (cancel answers `409` once the job reached `publish`, per Decision 1 (2450); the `publish` transition and Cancel acceptance are serialized under one job lock with user cancellation detached from the push context, (2454)). On graceful shutdown, cancel and clean up pre-`publish` jobs; the registration holds the store directory's `write.lock` for its run, and `Host.Register` reclaims a leftover directory with no registry entry whose `write.lock` is free, with claim and reclaim both under the root `.lock` (Decision 1 (2455)).
- Update `POST /tracker/register` (`tracker_routes.go:227-262`) to validate inputs synchronously, register the background job, and return `202 Accepted` immediately (always; no synchronous mode, Decision 1 (2449)); reject duplicate concurrent registrations for the same `store_id`/remote cleanly with `409 Conflict`.
- Remove the cumulative 180-second deadline on initial registration (`cmd/ws-mcp/tracker_host.go:25,564`, `internal/wstrackerhost/host_register.go:64,75`), retaining explicit cancel propagation, per-network stall guards (OpenSSH `ConnectTimeout` + `ServerAliveInterval=15`/`ServerAliveCountMax=4` on the batch SSH command in `gitbatch/gitbatch.go`, `http.lowSpeedLimit=1`/`http.lowSpeedTime=600` for HTTP(S) remotes, active in every stage including `publish`; Decision 3 (2452)), and bounded retry on post-push `stores.json` (agents-plugin-tool/internal/wstrackerhost/registry.go#L22-L29) root-lock contention (`registry.go:29,175`).
- Update `tracker-forms.js:404-429` and `dashboard-tracker.js:564-569` so clicking Confirm closes the modal immediately on `202 Accepted` without waiting for `tkReload`, and does not lock the UI.
- Update `tracker-render.js:40-57, 186-195` and `tracker.css:230-247` so each active/failed registration job renders directly in the top-right tracker drawer handle row as a button carrying the 8-frame digital spinner (`--ws-sp8` + `ws-step-rot var(--T8) steps(8, end)`, Decision 2 (2448); define `--ws-sp8` scoped to `.tk` in `tracker.css` per (2453) and add the new selector to the pause/reduced-motion lists in `dashboard-motion.css`, `dashboard-rail-popovers.js:613`, `tracker.css:159,342`, and `css_animation_invariant_test.go`), stage + elapsed tooltip/popover, Cancel action while running, and Retry/Dismiss actions on failure; transition cleanly into the ready store handle on completion and survive page reloads via daemon snapshot.
- Add all new i18n keys across all 11 locale tables (`wsi18n/tables/*.json`) and add Go unit + Chromium browser tests covering immediate modal close, drawer spinner rendering (computed spinner background is non-transparent on the dashboard page), live stage updates, reload persistence, cancel, Cancel racing the `publish` transition, an SSH stall after publication ending `failed` with same-key Retry, daemon restart mid-registration followed by a successful same-id Retry, a concurrent same-id claim that the reclaim check must not remove, an HTTP(S) server that stays silent for minutes before sending a pack and still succeeds, failure+retry, and transition to ready store handle.

### Result (da725cc6d) - 2026-12-06

Implemented the daemon job protocol, dashboard adapter/routes, and drawer UI in
`da725cc6dddc0abc9ca9e0bc672bc62a80deca13`.

- Admission validates local inputs and returns a 202 descriptor immediately.
  Jobs use host lifetime, publish and Cancel share one mutex, and shutdown joins
  jobs before closing ledgers. Registry-root locking protects directory claim,
  interrupted-directory reclaim, and write-lock cleanup. Post-publication
  persistence retries root-lock contention with bounded backoff.
- The modal closes on acceptance. Keyed job handles show an accessible stage,
  original-start elapsed time, diagnostic and Cancel/Retry/Dismiss actions.
  Snapshot epochs and conditional-cache invalidation prevent stale responses
  from losing accepted jobs. Existing external handles and the add button stay
  intact. Spinner styling is scoped to the tracker, seeded and motion-aware;
  all 11 locale tables include the new strings.
- Removed dashboard/host cumulative deadlines; the synchronous MCP caller keeps
  its three-minute cap. OpenSSH receives 15/4 keepalive guards and registration
  HTTP commands receive low-speed 1/600 guards, including publication.
- Decisions: T0; no persisted schema or ledger format changes. Existing large
  classic fragments and range tests were split with assembly readers updated.
  Locale tables and generated mockup lookup remain data, exempt from the
  authored-source size limit. Contrary to the ticket's historical premise,
  page.css now also defines a global spinner token: the Chromium fixture
  disables it and verifies the tracker-scoped spinner still paints.

Verification:
- `env -u WS_MCP_NAMESPACE go test ./internal/wstrackerhost -count=1 -timeout 8m`:
  PASS, 189.450s.
- `env -u WS_MCP_NAMESPACE go test ./internal/wsdashboard ./cmd/ws-mcp -run 'Tracker|CSSAnimation|Frontend.*Tracker' -count=1 -timeout 5m`:
  PASS, 9.683s / 12.370s.
- `env -u WS_MCP_NAMESPACE go test -race ./internal/wstrackerhost -run TestRegistration -count=1 -timeout 3m`
  (host package in combined command): PASS, 5.642s; cancellation/publication,
  duplicate/MCP claim races, post-publication retry, shutdown/reopen,
  live-claim refusal and interrupted reclaim are covered with real Git.
- `go test -tags timing -run '^TestRegistrationHTTPSilentServerPastFormerCeiling$' -count=1 -timeout 6m -v ./internal/wstrackerhost`:
  PASS, 182.883s. Real HTTP server sent no headers for 181s, then served one
  actual pack; fetch metric 181.174604875s, job succeeded, verified membership
  and registry intact. Fetch-only fixture uses same-key reconciliation.
- `node --test tracker_registration_frontend.test.js`: PASS, 8/8.
  `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright node testdata/tracker-registration.browser.cjs`:
  PASS on Chromium 159.0.8154.6 with production assets/adapter and controlled
  HTTP fixtures, including computed spinner paint, hover/keyboard actions,
  reload, publish/cancel conflict, retry, ready transition and motion rules.
- `npm run verify` in frontend: 1,149 passed, 2 skipped; both typechecks PASS.
  `go test -count=1 ./internal/wsi18n/...`: PASS. Targeted CSS/assembly,
  drawer/readers and range/mockup checks PASS; regenerated mockup comparison
  also passes without regeneration. Palette seed consumes 202 and awaits ready
  state; VM ordering test and `node --check scripts/palette-headless.mjs` PASS.
- Independent `code-review-lite` inspected exact
  `25bec9327ea333358f767b38d9e2929519fd5698..da725cc6dddc0abc9ca9e0bc672bc62a80deca13`:
  no Critical/Important findings. Artifact:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/67359b7b-01-findings.md`.
  Review omitted runtime reruns, exhaustive extraction equivalence and locale
  translation-quality review; implementation verification supplies runtime
  evidence.

Limits / pre-existing failures:
- Five broad classic-suite failures reproduced at the exact fork: idle CSS
  drop-shadow and retired ws-led-blink assertions; perf compact and
  resolveVisibleAnchor fixtures; usage railPopBox fixture. Baseline logs:
  `/private/tmp/tracker-idle-baseline-m69vwepm/`. No added failure remains.
- TestTestwaitRatchet reports three stale wsawake legacy entries, and
  TestWindowsTestStaticGuards reports two pre-existing raw EvalSymlinks uses.
  Both reproduce unchanged at the exact fork; baseline log:
  `/private/tmp/tracker-static-baseline-28k3rweo/result.log`.
- Post-publication transport failure is injected at the runner boundary; a
  real established SSH dead-peer outage was not staged. PuTTY post-publication
  stall remains the declared limitation. Full live-daemon palette harness and
  screenshot comparison were not run; no approved visual reference is linked.

### Phase 2: Eliminate Slow-PC Registration Bottlenecks and Add Stage Instrumentation

- Add structured per-stage registration timing and Git/helper subprocess launch counters (`init`, `tool_key_prep`, `fetch`, `ref_absorb`, `history_verify`, `sig_verify`, `publish`, `replay`, `registry_persist`, `cleanup`) emitted to diagnostic logs and job metadata.
- Batch ref absorption in `internal/wsledger/remote.go:264,357-443` using `git update-ref --stdin` and batched known-ref persistence instead of per-ref subprocess spawns. Per Prior Decision 3aadd18c3, a successful batch applies each of its updates to the ref snapshot map, which today is maintained only by parsing single `update-ref` arguments (`wsledger/gitio.go:60-72`); the parser must not treat `--stdin`/`-z` as ref names. A test asserts the snapshot after a batch equals the snapshot the equivalent single calls produce.
- Batch attachment-history reads in `internal/wsledger/attach.go:194` instead of per-changed-attachment-ref loops.
- Eliminate the redundant synchronous post-push re-fetch and full re-refresh in `agents-plugin-tool/internal/wsledger/remote.go#L799-L803` when registration publication already verified local/remote state parity, under the Decision 4 (2451) guard: removal only with failure-injection tests proving `ErrIDTaken` and lost-acknowledgement handling survive; otherwise keep the fetch and trim only redundant work.
- Cache `git version` and `ssh-keygen` resolution per host lifetime (`internal/wsledger/store.go:230,661`) and remove `h.mu`-held filesystem `Entry` reads from `Host.store` (`internal/wstrackerhost/host.go:228`) to prevent cross-store convoy stalls.
- Add benchmark/regression tests measuring before-vs-after Git subprocess counts and file-open counts on populated multi-ref/attachment tracker joins, verifying signed genesis/ancestry checks remain intact and `GOOS=windows go vet ./...` passes.

### Result (da725cc6d) - 2026-12-06

Implemented ledger batching, successful tool-discovery caching, host lock
narrowing and registration instrumentation in the same implementation commit.

- Ref absorption writes local and known refs in one optional stdin transaction.
  Snapshot maps advance only after success, and --stdin/-z cannot be parsed as
  ref names. Legacy runners without stdin capability keep single-ref fallback.
- Attachment histories share full ancestry planning and batched raw reads.
  Cold/warm/rewound chains and injected read failures preserve first-parent
  history and cache integrity; no shallow fetch is introduced.
- A host-lifetime cache retains successful git-version/ssh-keygen discovery by
  effective environment; failed/cancelled discovery can retry. Host.store reads
  filesystem Entry outside h.mu and double-checks before installing a handle.
- Stage observers report timing plus Git/helper command counts in diagnostics
  and job metadata. Registration reuses the held-lock ref snapshot and avoids
  loose-ref stamp walks.
- Decision: retain the post-push fetch/refresh, because it reconciles lost
  claims/acknowledgements and IDTaken. No unproved parity optimization was used.

Verification:
- `go test ./internal/wsledger ./internal/gitbatch`: PASS; wsledger 378.139s.
  New targeted registration/cache/batch/history tests PASS, 7.295s.
- Eight absorbed refs use one stdin transaction and no individual update-ref
  calls; successful snapshot equals equivalent single writes. Conflicting
  transaction changes neither on-disk refs nor snapshot.
- Eight attachment refs use two history commands versus eight former per-ref
  log calls; unchanged refs launch zero Git commands. Cold/warm/rewind results
  equal complete first-parent traversal, and injected failure does not advance
  the cache. Registration wrapper retains stdin capability under observation.
- Fifty job-snapshot reads add zero wsstate file operations and return owned
  copies. Populated-join native OS file-open/EDR latency measurements were not
  available on this Mac; command counts and memory-read counters are the
  measured evidence, not Windows syscall measurements.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: PASS, final run 19.7s.
  Focused transport expectations across host/index/dashboard PASS after adding
  keepalive options; go.mod remains exactly `go 1.23.0`.
- Final source scan: LF-only, zero time.Sleep in authored touched Go files,
  all authored source files below 40,960 B (locale/generated lookup data
  exempt), and `git diff --check` PASS. Temporary frontend/node_modules and all
  30 untracked generated .mjs bundles were removed before the implementation
  commit.
- Same independent Lite review/range as Phase 1: no Critical/Important findings.

Omitted: native Windows EDR/file-open measurements; real SSH outage and live
palette harness as described in Phase 1. No push, merge or worktree release.

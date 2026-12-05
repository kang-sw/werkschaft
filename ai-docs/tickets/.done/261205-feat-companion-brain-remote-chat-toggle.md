---
title: "컴패니언(Brain) 원격 채팅 노출 및 좌하단 토글 버튼"
related:
  261205-feat-remote-chat-tablet-mobile-ux-and-pwa-onboarding: "remote chat UX and PWA foundation"
  261205-feat-compact-agent-shutdown-and-auto-stop: prerequisite
blocked-by: 261205-feat-compact-agent-shutdown-and-auto-stop
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d1214fbeda273783
sage-review-completeness-reviewed: d1214fbeda273783
completed: 2026-12-05
---

# Companion Brain (`companion-work`) Remote Chat Exposure & Bottom-Left Toggle

## Background

Werkschaft's Remote Chat PWA currently excludes the persistent Companion Brain (`companion-work`) because every Companion lead is registered with `Unlisted = true` (agents-plugin-tool/internal/wsagent/record.go#L923-L929) and the remote directory rejects `Hidden`, `Unlisted`, archived/pending-deletion, and child sessions (agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go#L61-L71). Because the active Companion Brain is the persistent personal assistant Brain, lazily attached or launched by its endpoint (agents-plugin-tool/internal/wsdashboard/companion_brain_route.go#L10-L17), the owner wants a direct one-click way to expose or withdraw it from Remote Chat right from the bottom-left Companion dock controls, using the existing 1:1 `remote-owner` mailbox path.

## Decisions

1. **Expose ONLY the active persistent Companion Brain (`companion-work`)** (owner `(2335)=a`, `(2337)=b`):
   - `companion-body` is legacy (closed at startup in agents-plugin-tool/cmd/ws-mcp/companion_runtime.go#L131-L152 and #L256-L268) and MUST stay `Ineligible`.
   - `rig-studio` MUST be explicitly denied in BOTH remote directory listing/lookup (`remote_chat_routes.go`) AND remote admission classification (`wsagent/remote_mail.go:73`) rather than relying only on `Unlisted` filtering.
   - Generic `Hidden`, `Unlisted`, archived/pending-deletion, and child sessions MUST remain excluded.
   - *Rejected alternative:* Globally relaxing `Unlisted` filtering (would accidentally expose `rig-studio` and other daemon-managed unlisted sessions).
   - **(2340) While `dashboard.companion_level = off`, the Brain is `Ineligible`** (owner `(2340)=a`): prerequisite `261205-feat-compact-agent-shutdown-and-auto-stop` (2424) auto-stops `companion-work` with history-preserving `Runner.Stop`, which leaves the conversation open, so `Runner.RemoteSessionClass` would otherwise return `AutoWake` and a remote message would silently restart Brain while Companion is disabled. While `off`, the Brain is hidden from the remote directory/lookup and refused at remote admission (no auto-wake). Its stored `remote_bound` binding is preserved untouched and takes effect again automatically when Companion is re-enabled (`messenger`/`avatar`). Each `off` ↔ on transition emits a directory delta. The eligibility check reads the live Companion config (`CompanionConfig()`), not a cached copy.
     - *Rejected:* letting the remote binding override `off` (remote mail waking Brain while Companion is disabled); resetting the binding to `unbound` on `off` (silently discards the owner's opt-in).

2. **Use the existing 1:1 `remote-owner` `mailbox.send` mail path** (owner `(2337)=b`):
   - Remote messages arrive at the active `companion-work` Brain through the existing remote ingress (agents-plugin-tool/internal/wsremote/ingress.go#L66-L70), with `[relation: remote-owner]` added by the daemon mailbox integration (agents-plugin-tool/internal/mcp/mailbox_remote.go#L10-L22; agents-plugin-tool/cmd/ws-mcp/remote_mail.go#L162-L173), and Brain replies via `mailbox.send(to: <handle>)` (Brain's prompt and allowlist already permit `mailbox.*`, `companion_brain_prompt.go:47`).
   - Add a concise guideline to `companion_brain_prompt.go` instructing Brain that when replying to `[relation: remote-owner]` mail, it should reply via `mailbox.send` to the supplied handle using concise plain text / lightweight Markdown suitable for Remote Chat (avoiding `<ws:view>` / `<ws:act>` markup noise).
   - *Rejected alternative:* Building a Companion Messenger conversation-stream bridge that mirrors desktop Messenger turns and projects `<ws:act>`/`<ws:view>` (explicitly rejected by owner `(2337)=b` in favor of the simpler, existing `mailbox.send` mail path).

3. **Explicit opt-in via a bottom-left Companion Remote toggle button, wherever the Companion gear appears** (owner `(2338)=a`, `(2342)=b`):
   - Default binding state for Companion Brain is `unbound` (NOT auto-exposed on Serve).
   - Add a Remote Chat toggle button inside the bottom-left Companion dock container (`.ws-companion-dock`, alongside the existing Companion gear button near the resize grip, `dashboard-companion-stage.js:157-179`, `dashboard-companion.css:76-139`).
   - **(2342) Twin toggle on the messenger entry:** `.ws-companion-dock` shows only in `companion_level = avatar` with a VRM loaded, the rail expanded, and a docked-wide viewport (`dashboard-companion-stage-layout.js` `railDocked`/`setOverlayVisible`). Everywhere else (messenger mode, narrow viewport, collapsed rail, no VRM) Companion shows `.ws-companion-entry` (`dashboard-companion-messenger-host.js`/`.css`). Add a twin Remote toggle beside `.ws-companion-entry-gear` in the entry's `rail` placement (bottom-left), hidden exactly where that gear is hidden (the `top` placement and `hidden`). Both buttons use the same shared binding observer/setter and the same confirm-on-enable / instant-disable flow below; they are two views of one state, not two implementations.
     - *Rejected:* dock-only placement (leaves messenger, narrow, collapsed-rail, and non-VRM users with no Companion-side toggle).
   - **Enable flow (currently OFF / `unbound` or `local_only`):**
     - Ensure active Brain identity is resolved (call `GET /api/companion/brain` lazily if not yet cached in `brainInfo`).
     - Open the existing dashboard confirmation modal `window.wsConfirm(message, { tone: "primary", ... })` (`assets/confirm.js:12-38`) asking a localized confirmation ("컴패니언 원격을 활성화할까요?" / "Enable Remote Chat for Companion?").
     - On Cancel / Escape: make no API call and leave state unchanged.
     - On Confirm: call `PUT /api/remote/sessions/<replyID>/binding` with `{"binding_mode":"remote_bound"}`. Do NOT reuse the rail's `local_only` toggle branch.
     - If Remote Serve is currently disconnected or has 0 paired devices, the binding write still succeeds (agents-plugin-tool/internal/wsremote/store.go#L233-L263; SetBinding has no Serve or paired-device prerequisite), and the UI displays a concise localized non-blocking hint (e.g. toast/status note) pointing to Remote Chat Serve / pairing rather than failing.
   - **Disable flow (currently ON / `remote_bound`):**
     - Clicking the button again immediately calls `PUT /api/remote/sessions/<replyID>/binding` with `{"binding_mode":"unbound"}` with **no confirmation modal** ("다시 누르면 그냥 꺼지게").
   - **Bidirectional live state sync:**
     - Expose a shared binding observer/setter from `dashboard-remote-chat.js` (`remoteBindingByRid` / `rcDirectory` / mutation responses) so toggling Companion's remote binding from ANY of the dock button, the messenger-entry twin, or the Remote Chat drawer immediately updates every mounted UI surface (`aria-pressed`, active visual state, tooltip/title) without reloading.
     - Subscribe to `ws-companion-brain-state` handoff events (agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js#L989, agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js#L88-L97) so the button tracks the replacement Brain `replyId` seamlessly.
   - *Rejected alternatives:* Putting the toggle only inside Companion Settings modal, or auto-exposing Companion whenever Serve is running (both rejected by owner `(2338)=a`).

4. **Brain handoff binding continuity (atomic backend migration)**:
   - In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`, between replacement creation/ring seeding and `SetCompanionBrainReplyID`), atomically transfer the `remote_bound` binding from the prior Brain `replyID` to the replacement Brain `replyID` via an internal backend migration method (not the public HTTP binding route, since the replacement is not yet published as active Brain).
   - Guard against a concurrent user OFF (`unbound`) toggle during handoff so a stale handoff cannot re-enable Remote after the owner disabled it (verify binding state under lock/atomic check-and-transfer, and remove the superseded Brain's stale binding entry so the old dead session does not linger in remote rosters).
   - Broadcast directory delta updates so connected Remote Chat clients immediately observe the replacement Brain entry (and remove the closed prior Brain entry) without stale duplicates.
   - **(2341) Carry-over across explicit Reset/Close** (owner `(2341)=a`): prerequisite `261205-feat-compact-agent-shutdown-and-auto-stop` (2421) makes `POST /agents/<id>/close` on the Brain clear `workReplyID`/`workPrevID` and `ClearCompanionBrainReplyIDIf(id)`, so the next Brain launches fresh with no handoff source. Close leaves the closed ID's `remote_bound` binding in place only as a pending carry-over source. It is already ineligible because it is no longer the active Brain, so it never appears in the directory. The next fresh Brain launch migrates that binding with the same atomic migration and concurrent-OFF guard as a handoff, then deletes the closed ID's entry, so the Remote toggle stays ON across Reset.
     - The carry-over source must survive a daemon restart between close and the next launch, because (2341) requires the toggle to stay ON across Reset. Derive it from persisted state (e.g. the most recently closed `companion-work` ID whose binding is still `remote_bound`), not only from an in-memory runtime field. The implementer picks the mechanism; the requirement is that no restart silently flips the toggle OFF or leaves an orphaned closed-ID binding.
     - Between close and the next launch there is no active Brain: the toggles keep their last known state (ON) rather than flipping OFF when the active Brain ID clears. A toggle click in that window first resolves the Brain lazily (`GET /api/companion/brain`, which performs the migration) and then applies its normal flow to the new ID.
     - *Rejected:* unbinding on close (makes close the only Brain transition that silently flips the toggle OFF; crash and spec handoffs already carry the binding).
   - **Index/directory publication ordering** (reviewer-raised, autonomous): `CreateLead` schedules `d.Index().Reread(st.ID)` asynchronously (`internal/wsdashboard/index.go`), and `SetCompanionBrainReplyID` (`internal/wsdashboard/companion_brain_route.go`) does not signal the remote bridge. So (a) call `d.Index().RefreshSession(<new Brain id>)` synchronously before the binding migration and before `SetCompanionBrainReplyID` in `launchWorkLocked` (and in the lazy `GET /api/companion/brain` launch path) so an immediate `PUT /api/remote/sessions/<id>/binding` never returns `unknown_session`; (b) signal `Bridge.NotifyDirectoryChanged()` whenever the active Brain reply ID changes (set, replace, or clear), wired through the daemon rather than per call site; (c) the startup `reattachWorkLocked -> SetCompanionBrainReplyID` path, which runs concurrently with `startRemoteMailAfterRefresh` in `cmd/ws-mcp/dashboard.go`, must still yield a directory publication that includes the reattached active Brain once remote reconciliation finishes (satisfied by (b) plus the bridge's post-start directory publish; add a test rather than a sleep).

5. **Compatibility Tier — T0 (transparent)**:
   - Wire protocol version (`1`), directory entry schema, binding mode enum (`unbound` / `local_only` / `remote_bound`), delivery mode enum, and SQLite schemas (`remote-mailbox.sqlite`, `remote-bridge.sqlite`) remain 100% unchanged.
   - Older Remote Chat PWA clients and older daemons ignore/handle standard directory entries with zero schema breaks (`frontend/src/remote-chat/adapters.ts:79-92`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Applicable manuals** (read before editing matching paths per `AGENTS.md`):
  - `ai-docs/manuals/dashboard-style.md` (`.ws-companion-dock` button styling, borderless Material tonal surface, zero arbitrary hairlines, accessible focus ring and `aria-pressed` active state)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/performance.md` (no extra polling or disk reads on idle dashboard load; reuse existing `GET /api/remote/sessions` & SSE/broker updates)
  - `ai-docs/manuals/testing.md` (event-driven sync, no fixed sleeps)
  - `ai-docs/manuals/frontend-typescript.md` (if any TS module is touched)
- **Authority & safety preservation**:
  - Brain's high-impact MCP confirmation gate (agents-plugin-tool/internal/mcp/server_inventory.go#L254-L273) MUST remain fail-closed when no desktop confirmation host is present; remote enablement MUST NOT weaken or bypass it.
  - `companion-body`, `rig-studio`, child sessions, and unrelated `Hidden`/`Unlisted` sessions MUST remain strictly ineligible for both directory visibility and `Store.AdmitInbound` (agents-plugin-tool/internal/wsremote/ingress.go).
- **File size & formatting**:
  - Keep every edited non-exempt source file under 40,960 bytes, LF line endings, and do NOT modify `.gitattributes`.
- **11-locale i18n completeness**:
  - Add all new UI strings (button aria-label/tooltip for ON & OFF, confirm modal title/body/confirm/cancel, Serve-disconnected/no-paired-device hint, error fallback) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `internal/wsi18n` completeness tests.

## Prior Art

- Companion bottom-left dock & gear control: `dashboard-companion-stage.js` (`.ws-companion-dock`), `dashboard-companion.css`, `dashboard-companion-stage-layout.js` (`setOverlayVisible`).
- Dashboard confirmation modal: `assets/confirm.js` (`window.wsConfirm(message, { tone: "primary", ... })`).
- Remote binding API & local cache: `internal/wsdashboard/remote_chat_routes.go` (`PUT /api/remote/sessions/<rid>/binding`), `assets/dashboard-remote-chat.js` (`remoteBindingByRid`, `rcDirectory`).
- Brain lifecycle & handoff: `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), `internal/wsdashboard/companion_brain_route.go` (`SetCompanionBrainReplyID`), `assets/dashboard-stream.js` (`ws-companion-brain-state`).

## Prior Decisions

- 0e96ab54d (2026-12-05, commit): "Capture pairing credentials in memory and scrub before network work; retries retain the payload without URL or localStorage persistence." — bearing: constrains
- 03fd4f982 (2026-12-05, commit): "Split client implementation into dashboard-edge-badges.js and dashboard-edge-badges-pop.js so every dashboard asset module remains well under the 40 KiB cap, with 11-locale wsi18n parity." — bearing: constrains
- f7f78709d (2026-12-02, commit): "Enforced strict fail-closed ttl_sec validation in handleDaemonBridgeReply before deleting pending entries" — bearing: constrains
- 53d7aae80 (2026-12-01, commit): "Keep normal lead guidance to one short sentence. Companion Messenger uses the companion-work Full Lead MCP profile" — bearing: constrains
- 746b02163 (2026-11-30, commit): "The Brain common head owns the streaming syntax, while presets contribute character-specific traits without control tags. Changing tiers keeps the head fingerprint equal." — bearing: constrains
- 80860f602 (2026-11-29, commit): "Roster (companion_live_context.go) and ConvPeekTarget already had no git gating: listed non-Git leads appear and peek normally, and companion sessions stay excluded because they register Unlisted." — bearing: constrains
- fb4dc9609 (2026-11-29, commit): "Lead tools line limited to the Brain's own workspace tools; high-impact tools stay behind 1-click approval." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/companion_runtime.go, internal/wsagent/remote_mail.go, internal/wsdashboard/remote_chat_routes.go, dashboard assets (companion stage, messenger host, remote chat) and 11 locale tables |
| scope.surface | cross-module | Runner admission, daemon directory, wsremote persistence and dashboard shared binding state |
| scope.new_public_symbol | unknown | Internal migration method and shared observer/setter are required but their names and export boundaries are not specified |
| scope.new_type_contract | unknown | Shared observer/setter and migration signatures are unspecified; existing HTTP and wire schemas must remain unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/remote_chat_routes_test.go, remote_chat_e2e_browser_test.go, internal/wsagent/remote_mail_test.go, internal/wsremote/store_test.go, internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | Store.SetBinding, remoteSessionDirectory.eligible, launchWorkLocked, wsConfirm, rcDirectory and Brain handoff events read in tree |
| complexity.side_effect_risk | high | Persistent binding transfer races with OFF writes and changes remote admission across Brain replacement |
| risk.correctness | high | Transfer must preserve concurrent OFF intent, remove stale IDs and publish replacement directory state in order |
| risk.fit | moderate | Reuses existing mailbox and dock controls but adds shared state across shell and Companion lifecycle modules |
| risk.test | high | Requires concurrency verification, admission exclusions and Chromium interaction coverage across two themes |
| risk.security_or_contract | high | Exposes a privileged Brain to authenticated remote input while preserving fail-closed desktop approval and T0 contracts |

## Phases

### Phase 1: Companion Brain Remote Eligibility, Handoff Migration & Bottom-Left Dock Toggle

Depends on `261205-feat-compact-agent-shutdown-and-auto-stop` (prerequisite, (2343)): implement after it lands, because items 1 and 2 build on its `companion_level = off` auto-stop (2424) and explicit-close freshness (2421) semantics in `companion_runtime.go`.

Implement the end-to-end Companion Brain remote-chat opt-in across Go backend, Companion prompt, dashboard bottom-left Companion toggles, and all 11 i18n locales:

1. **Narrow Active-Brain Eligibility & Explicit Rig Studio Denial**:
   - Allow ONLY the currently active `companion-work` Brain (verified by active Brain reply ID AND role `CompanionRoleWork`) in remote directory listing/lookup (`internal/wsdashboard/remote_chat_routes.go`) and remote admission classification (`internal/wsagent/remote_mail.go`, `cmd/ws-mcp/remote_mail.go`).
   - Add an explicit denial for `CompanionRoleRigStudio` (`rig-studio`) alongside `CompanionRoleBody` (`companion-body`) in remote mail classification and directory filtering so Rig Studio never depends solely on `Unlisted`.
   - Keep `Hidden`, other `Unlisted`, archived, pending-deletion, and child sessions excluded.
   - (2340) Treat the Brain as `Ineligible` (directory and admission, no auto-wake) while `dashboard.companion_level = off`, keeping its stored binding; emit a directory delta on each `off` ↔ on transition.
2. **Atomic Binding Transfer on Brain Handoff and Reset/Close Carry-Over**:
   - In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), migrate `remote_bound` binding from the outgoing Brain ID to the replacement Brain ID before publishing `SetCompanionBrainReplyID`, clearing the old Brain ID's binding and emitting directory delta updates.
   - Serialize/guard against a concurrent OFF (`unbound`) toggle during handoff so disabling Remote is never overwritten by an in-flight handoff.
   - (2341) On explicit Brain close, keep the closed ID's `remote_bound` as a restart-durable carry-over source; the next fresh Brain launch migrates it with the same atomic migration and concurrent-OFF guard, then deletes the closed ID's entry.
   - Apply Decision 4's index/directory publication ordering: synchronous `Index.RefreshSession` for the new Brain ID before migration/publication, `NotifyDirectoryChanged()` on every active-Brain-ID change, and a startup-reattach directory publication that includes the active Brain.
3. **Brain Remote-Owner Reply Guidance**:
   - Add a brief instruction in `internal/wsdashboard/companion_brain_prompt.go` clarifying that `[relation: remote-owner]` mail must be answered via `mailbox.send` to the supplied handle using clean plain text / lightweight Markdown without `<ws:view>` / `<ws:act>` markup.
4. **Bottom-Left Companion Dock Remote Toggle & Shared Binding Sync**:
   - Add the Remote toggle button inside `.ws-companion-dock` next to the Companion gear button (`dashboard-companion-stage.js`, `dashboard-companion.css`), wired through the stage's `AbortController` and respecting `setOverlayVisible`.
   - (2342) Add the twin toggle beside `.ws-companion-entry-gear` in `.ws-companion-entry`'s `rail` placement (`dashboard-companion-messenger-host.js`/`.css`), hidden wherever that gear is hidden, driven by the same shared observer/setter and flow.
   - Implement OFF → `window.wsConfirm(..., { tone: "primary" })` → `PUT /api/remote/sessions/<replyID>/binding` (`remote_bound`), lazily resolving `/api/companion/brain` if needed, with a non-blocking hint if Serve is disconnected or paired devices = 0; implement ON → immediate `PUT ...` (`unbound`) with no modal.
   - Export a shared binding observer/setter in `dashboard-remote-chat.js` so the dock button and Remote Chat drawer stay bidirectionally synchronized, and react to `ws-companion-brain-state` handoff events.
   - Add localized strings across all 11 `internal/wsi18n/tables/*.json` files.
5. **Verification**:
   - **Go unit/integration tests**:
     - Active `companion-work` Brain eligible in remote directory & admission; inactive/superseded Brain, `companion-body`, `rig-studio`, child sessions, and unrelated `Hidden`/`Unlisted` sessions strictly denied.
     - `PUT /api/remote/sessions/<brain-rid>/binding` toggles `remote_bound` ↔ `unbound` and propagates directory deltas + admits authenticated remote-owner mail.
     - Brain handoff transfers `remote_bound` to replacement Brain, removes old binding, preserves OFF when Remote is disabled, and respects a concurrent OFF toggle during handoff.
     - (2340) With `companion_level = off` (Brain stopped via `Runner.Stop`), the Brain is absent from the directory and remote admission is refused without waking it; the stored `remote_bound` survives, and re-enabling Companion restores directory visibility and admission; each transition emits a directory delta.
     - (2341) Explicit Brain close followed by a fresh launch migrates `remote_bound` to the new ID and deletes the closed ID's entry; the same holds across a daemon restart between close and launch; an OFF applied before the migration is not re-enabled; the closed ID never appears in the directory.
     - Binding `PUT` immediately after a fresh/lazy Brain launch succeeds (no `unknown_session`); an active-Brain-ID change emits a directory delta; startup reattach publishes a directory including the active Brain (event-driven waits only).
     - `go test ./internal/wsi18n/... ./internal/wsremote/... ./internal/wsagent/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` (targeted suites + `GOOS=windows go vet ./...`).
   - **Frontend / Browser tests**:
     - Chromium browser test verifying `.ws-companion-dock` renders the Remote toggle beside the gear (both dark & light themes, clean alignment with no overlap on resize grip), OFF click shows `wsConfirm` (Cancel leaves OFF; Confirm sets `remote_bound` + `aria-pressed="true"`), ON click immediately sets `unbound` with NO modal, drawer ↔ dock button stay bidirectionally synced, (2342) with the rail docked (>= 1600px expanded, or Home) in messenger mode or without VRM, the entry takes the `rail` placement and the twin toggle renders beside `.ws-companion-entry-gear` and stays synced with the drawer; on a narrow viewport or collapsed rail the entry takes the `top` placement (`dashboard-companion-messenger-host.js` `want()`/`railDocked()`) and the twin toggle is hidden along with the gear, Serve-off / 0-paired-device hint renders cleanly, and Brain handoff event updates the active target seamlessly.

### Result (31b3a28a7) - 2026-12-05

Implemented across checkpoint `0b076cad8` and follow-up fix `31b3a28a7`:

1. **Narrow Active-Brain Eligibility & Explicit Denial (`agents-plugin-tool/internal/wsdashboard/companion_remote.go`, `remote_chat_routes.go`, `internal/wsagent/remote_mail.go`, `cmd/ws-mcp/remote_mail.go`)**:
   - Exposed only the active `companion-work` Brain (verified against active Brain reply ID, `CompanionConfig().MessengerActive()`, `Lead`, no parent, and open `ClosedAt`/`HandedOffAt`) in both remote directory filtering (`remoteSessionDirectory.eligible`) and remote admission (`Daemon.RemoteSessionAdmissionAllowed`, `Runner.RemoteSessionClass`).
   - Explicitly denied `companion-body`, `rig-studio`, inactive/superseded/disabled `companion-work`, child sessions, `Hidden`, `SessionArchived`, and unrelated `Unlisted` sessions in both layers.
   - Kept `SessionPendingDeletion` in `remoteSessionDirectory.eligible` (directory exclusion) while excluding only identity/visibility denials in `admissible`, so ended/stale listed sessions remain hidden from the directory and classify as `wsremote.Stopped` (`SessionStopped`) rather than `SessionIneligible`; `classifyRemoteSession` also returns `Stopped` for indexed `SessionPendingDeletion` before consulting runner ownership.
   - While `dashboard.companion_level = off`, Brain is ineligible (hidden from directory, refused at admission without waking), preserves its stored `remote_bound` binding, and emits a directory delta on every `off` ↔ on transition (`companion_config.go`).
2. **Atomic Binding Handoff, Reset Carry-Over & Publication Ordering (`agents-plugin-tool/internal/wsremote/binding_transfer.go`, `store.go`, `internal/wsdashboard/companion_remote.go`, `companion_brain_route.go`, `cmd/ws-mcp/companion_runtime.go`)**:
   - Added `Store.TransferRemoteBinding` and `Store.BindingTarget` with in-memory alias resolution so a concurrent/late `unbound` write targeting a retired Brain ID revokes the replacement instead of letting handoff re-enable Remote.
   - Serialized replacement index refresh (`d.index.RefreshSession`), durable binding migration (including restart-durable carry-over from the newest closed `companion-work` `remote_bound` record after explicit Reset/Close), and `SetCompanionBrainReplyID` publication under `companionRemoteMu`.
   - Wired `notifyRemoteDirectory()` on every active Brain ID set/replace/clear and published an empty-ID `handoff` event on clear so UI controls track reset/reattach transitions.
3. **Brain Remote-Owner Reply Guidance (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go`)**:
   - Added concise guidance instructing Brain to reply to `[relation: remote-owner]` mail via `mailbox.send` to the supplied handle using concise plain text / lightweight Markdown and omitting `<ws:view>` and `<ws:act>`.
4. **Bottom-Left Dock & Messenger-Entry Twin Remote Toggles (`agents-plugin-tool/frontend/src/companion-remote-toggle.ts`, `internal/wsdashboard/assets/dashboard-companion-stage.js`, `dashboard-companion-messenger-host.js`, `dashboard-companion.css`, `dashboard-remote-chat.js`, `pages.go`, `internal/wsi18n/tables/*.json`)**:
   - Added the Companion Remote toggle inside `.ws-companion-dock` beside the gear and its twin beside `.ws-companion-entry-gear` in `.ws-companion-entry`'s `rail` placement, backed by one shared binding observer/setter from `dashboard-remote-chat.js` and `ws-companion-brain-state` handoff tracking.
   - Implemented OFF → lazy `/api/companion/brain` resolution → `window.wsConfirm(..., { tone: "primary" })` → `PUT /api/remote/sessions/<replyID>/binding` (`remote_bound`) with non-blocking hint when Serve is disconnected or paired devices = 0, and ON → immediate `unbound` with no confirmation modal.
   - Added localized strings across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json`.
5. **Verification**:
   - `env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -race -count=1 ./cmd/ws-mcp ./internal/wsdashboard -run 'TestRemote|TestCompanion|TestClearCompanionBrainReplyIDIf' -skip Browser` — PASS (`cmd/ws-mcp` 32.57s, `internal/wsdashboard` 69.38s).
   - `go -C agents-plugin-tool test -race -count=1 ./internal/wsremote ./internal/wsi18n` — PASS (`wsremote` 35.06s, `wsi18n` 75.46s).
   - `env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -race -count=1 ./internal/wsagent -run 'TestRemote|TestCompanion'` — PASS (11.93s).
   - `GOOS=windows go -C agents-plugin-tool vet ./...` — PASS.
   - `npm --prefix agents-plugin-tool/frontend ci && npm --prefix agents-plugin-tool/frontend run build && npm --prefix agents-plugin-tool/frontend test` — PASS (933 pass, 0 fail, 2 skipped).
   - `WS_PLAYWRIGHT_MODULE=... WS_REQUIRE_FRONTEND_BUILD=1 env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -v -count=1 ./internal/wsdashboard -run 'TestCompanionRemoteToggleBrowser|TestCSSInfiniteAnimationBudget'` — PASS (dark & light Chromium acceptance + CSS animation budget).
   - Removed generated `.mjs` bundles (preserving `PLACEHOLDER`) and `frontend/node_modules`; verified `git diff --check`, LF-only line endings, and < 40 KiB cap on all non-exempt source files.

#### Edition (9451b25f6) - 2026-12-05

- Fixed review finding (`d3155dc4-01-findings.md`): reload hydration with Messenger unopened now passively restores active Brain identity and `remote_bound` state (including post-reset carry-over) without launching Brain via RAM-only `Daemon.CompanionRemoteInit()` (`window.wsCompanionRemoteInit` on local shell render), `ws-companion-brain-unread`, and deduplicated `wsRemoteBinding.refresh()`.
- Moved toggle action planning (`companionRemotePlanAction` in `frontend/src/lib/companion-remote-state.ts`) strictly after resolving `replyId` and synchronizing authoritative binding state so an already-`remote_bound` Brain always performs immediate, confirmation-free ON→OFF disable.
- Verified with `npm run verify` (`tsc` + `node:test`, including new `companion-remote-state.test.ts`), `npm run build`, dark+light Chromium reload coverage in `TestCompanionRemoteToggleBrowser` (`passive-sse`, `shell-init`, `click-before-sse`), `TestCompanionRemoteInitAndShellHydration`, `TestCSSInfiniteAnimationBudget`, Go race suites (`cmd/ws-mcp`, `internal/wsdashboard`, `internal/wsi18n`), and `GOOS=windows go vet ./...`.

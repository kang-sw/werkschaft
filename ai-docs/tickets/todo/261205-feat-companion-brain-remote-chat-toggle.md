---
title: "컴패니언(Brain) 원격 채팅 노출 및 좌하단 토글 버튼"
related:
  261205-feat-remote-chat-tablet-mobile-ux-and-pwa-onboarding: "remote chat UX and PWA foundation"
---

# Companion Brain (`companion-work`) Remote Chat Exposure & Bottom-Left Toggle

## Background

Werkschaft's Remote Chat PWA currently excludes the persistent Companion Brain (`companion-work`) because every Companion lead is registered with `Unlisted = true` (`agents-plugin-tool/internal/wsagent/record.go:928`) and the remote directory rejects `Hidden`, `Unlisted`, archived/pending-deletion, and child sessions (`agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go:39-62`). Because the active Companion Brain is the one persistent, always-on personal assistant session on the host, the owner wants a direct one-click way to expose or withdraw it from Remote Chat right from the bottom-left Companion dock controls, using the existing 1:1 `remote-owner` mailbox path.

## Decisions

1. **Expose ONLY the active persistent Companion Brain (`companion-work`)** (owner `(2335)=a`, `(2337)=b`):
   - `companion-body` is legacy (closed at startup in `cmd/ws-mcp/companion_runtime.go:185,256,325`) and MUST stay `Ineligible`.
   - `rig-studio` MUST be explicitly denied in BOTH remote directory listing/lookup (`remote_chat_routes.go`) AND remote admission classification (`wsagent/remote_mail.go:73`) rather than relying only on `Unlisted` filtering.
   - Generic `Hidden`, `Unlisted`, archived/pending-deletion, and child sessions MUST remain excluded.
   - *Rejected alternative:* Globally relaxing `Unlisted` filtering (would accidentally expose `rig-studio` and other daemon-managed unlisted sessions).

2. **Use the existing 1:1 `remote-owner` `mailbox.send` mail path** (owner `(2337)=b`):
   - Remote messages arrive at the active `companion-work` Brain through the existing authenticated remote ingress (`internal/wsremote/ingress.go:56`) with `[relation: remote-owner]`, and Brain replies via `mailbox.send(to: <handle>)` (Brain's prompt and allowlist already permit `mailbox.*`, `companion_brain_prompt.go:47`).
   - Add a concise guideline to `companion_brain_prompt.go` instructing Brain that when replying to `[relation: remote-owner]` mail, it should reply via `mailbox.send` to the supplied handle using concise plain text / lightweight Markdown suitable for Remote Chat (avoiding `<ws:view>` / `<ws:act>` markup noise).
   - *Rejected alternative:* Building a Companion Messenger conversation-stream bridge that mirrors desktop Messenger turns and projects `<ws:act>`/`<ws:view>` (explicitly rejected by owner `(2337)=b` in favor of the simpler, existing `mailbox.send` mail path).

3. **Explicit opt-in via a bottom-left Companion dock Remote toggle button** (owner `(2338)=a`):
   - Default binding state for Companion Brain is `unbound` (NOT auto-exposed on Serve).
   - Add a Remote Chat toggle button inside the bottom-left Companion dock container (`.ws-companion-dock`, alongside the existing Companion gear button near the resize grip, `dashboard-companion-stage.js:157-179`, `dashboard-companion.css:76-139`).
   - **Enable flow (currently OFF / `unbound` or `local_only`):**
     - Ensure active Brain identity is resolved (call `GET /api/companion/brain` lazily if not yet cached in `brainInfo`).
     - Open the existing dashboard confirmation modal `window.wsConfirm(message, { tone: "primary", ... })` (`assets/confirm.js:12-38`) asking a localized confirmation ("컴패니언 원격을 활성화할까요?" / "Enable Remote Chat for Companion?").
     - On Cancel / Escape: make no API call and leave state unchanged.
     - On Confirm: call `PUT /api/remote/sessions/<replyID>/binding` with `{"binding_mode":"remote_bound"}`. Do NOT reuse the rail's `local_only` toggle branch.
     - If Remote Serve is currently disconnected or has 0 paired devices, the binding write still succeeds (`internal/wsremote/store.go:233-248`), and the UI displays a concise localized non-blocking hint (e.g. toast/status note) pointing to Remote Chat Serve / pairing rather than failing.
   - **Disable flow (currently ON / `remote_bound`):**
     - Clicking the button again immediately calls `PUT /api/remote/sessions/<replyID>/binding` with `{"binding_mode":"unbound"}` with **no confirmation modal** ("다시 누르면 그냥 꺼지게").
   - **Bidirectional live state sync:**
     - Expose a shared binding observer/setter from `dashboard-remote-chat.js` (`remoteBindingByRid` / `rcDirectory` / mutation responses) so toggling Companion's remote binding from EITHER the bottom-left dock button OR the Remote Chat drawer immediately updates both UI surfaces (`aria-pressed`, active visual state, tooltip/title) without reloading.
     - Subscribe to `ws-companion-brain-state` handoff events (`dashboard-stream.js:987`, `dashboard-lifecycle.js:88-97`) so the button tracks the replacement Brain `replyId` seamlessly.
   - *Rejected alternatives:* Putting the toggle only inside Companion Settings modal, or auto-exposing Companion whenever Serve is running (both rejected by owner `(2338)=a`).

4. **Brain handoff binding continuity (atomic backend migration)**:
   - In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`, between replacement creation/ring seeding and `SetCompanionBrainReplyID`), atomically transfer the `remote_bound` binding from the prior Brain `replyID` to the replacement Brain `replyID` via an internal backend migration method (not the public HTTP binding route, since the replacement is not yet published as active Brain).
   - Guard against a concurrent user OFF (`unbound`) toggle during handoff so a stale handoff cannot re-enable Remote after the owner disabled it (verify binding state under lock/atomic check-and-transfer, and remove the superseded Brain's stale binding entry so the old dead session does not linger in remote rosters).
   - Broadcast directory delta updates so connected Remote Chat clients immediately observe the replacement Brain entry (and remove the closed prior Brain entry) without stale duplicates.

5. **Compatibility Tier — T0 (transparent)**:
   - Wire protocol version (`1`), directory entry schema, binding mode enum (`unbound` / `local_only` / `remote_bound`), delivery mode enum, and SQLite schemas (`remote-mailbox.sqlite`, `remote-bridge.sqlite`) remain 100% unchanged.
   - Older Remote Chat PWA clients and older daemons ignore/handle standard directory entries with zero schema breaks (`frontend/src/remote-chat/adapters.ts:79-92`).

## Constraints

- **Applicable manuals** (read before editing matching paths per `AGENTS.md`):
  - `ai-docs/manuals/dashboard-style.md` (`.ws-companion-dock` button styling, borderless Material tonal surface, zero arbitrary hairlines, accessible focus ring and `aria-pressed` active state)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/performance.md` (no extra polling or disk reads on idle dashboard load; reuse existing `GET /api/remote/sessions` & SSE/broker updates)
  - `ai-docs/manuals/testing.md` (event-driven sync, no fixed sleeps)
  - `ai-docs/manuals/frontend-typescript.md` (if any TS module is touched)
- **Authority & safety preservation**:
  - Brain's high-impact MCP confirmation gate (`internal/mcp/server_inventory.go:254,272`) MUST remain fail-closed when no desktop confirmation host is present; remote enablement MUST NOT weaken or bypass it.
  - `companion-body`, `rig-studio`, child sessions, and unrelated `Hidden`/`Unlisted` sessions MUST remain strictly ineligible for both directory visibility and `Mailbox.AdmitInbound`.
- **File size & formatting**:
  - Keep every edited non-exempt source file under 40,960 bytes, LF line endings, and do NOT modify `.gitattributes`.
- **11-locale i18n completeness**:
  - Add all new UI strings (button aria-label/tooltip for ON & OFF, confirm modal title/body/confirm/cancel, Serve-disconnected/no-paired-device hint, error fallback) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `internal/wsi18n` completeness tests.

## Prior Art

- Companion bottom-left dock & gear control: `dashboard-companion-stage.js` (`.ws-companion-dock`), `dashboard-companion.css`, `dashboard-companion-stage-layout.js` (`setOverlayVisible`).
- Dashboard confirmation modal: `assets/confirm.js` (`window.wsConfirm(message, { tone: "primary", ... })`).
- Remote binding API & local cache: `internal/wsdashboard/remote_chat_routes.go` (`PUT /api/remote/sessions/<rid>/binding`), `assets/dashboard-remote-chat.js` (`remoteBindingByRid`, `rcDirectory`).
- Brain lifecycle & handoff: `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), `internal/wsdashboard/companion_brain_route.go` (`SetCompanionBrainReplyID`), `assets/dashboard-stream.js` (`ws-companion-brain-state`).

## Phases

### Phase 1: Companion Brain Remote Eligibility, Handoff Migration & Bottom-Left Dock Toggle

Implement the end-to-end Companion Brain remote-chat opt-in across Go backend, Companion prompt, dashboard bottom-left dock UI, and all 11 i18n locales:

1. **Narrow Active-Brain Eligibility & Explicit Rig Studio Denial**:
   - Allow ONLY the currently active `companion-work` Brain (verified by active Brain reply ID AND role `CompanionRoleWork`) in remote directory listing/lookup (`internal/wsdashboard/remote_chat_routes.go`) and remote admission classification (`internal/wsagent/remote_mail.go`, `cmd/ws-mcp/remote_mail.go`).
   - Add an explicit denial for `CompanionRoleRigStudio` (`rig-studio`) alongside `CompanionRoleBody` (`companion-body`) in remote mail classification and directory filtering so Rig Studio never depends solely on `Unlisted`.
   - Keep `Hidden`, other `Unlisted`, archived, pending-deletion, and child sessions excluded.
2. **Atomic Binding Transfer on Brain Handoff**:
   - In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), migrate `remote_bound` binding from the outgoing Brain ID to the replacement Brain ID before publishing `SetCompanionBrainReplyID`, clearing the old Brain ID's binding and emitting directory delta updates.
   - Serialize/guard against a concurrent OFF (`unbound`) toggle during handoff so disabling Remote is never overwritten by an in-flight handoff.
3. **Brain Remote-Owner Reply Guidance**:
   - Add a brief instruction in `internal/wsdashboard/companion_brain_prompt.go` clarifying that `[relation: remote-owner]` mail must be answered via `mailbox.send` to the supplied handle using clean plain text / lightweight Markdown without `<ws:view>` / `<ws:act>` markup.
4. **Bottom-Left Companion Dock Remote Toggle & Shared Binding Sync**:
   - Add the Remote toggle button inside `.ws-companion-dock` next to the Companion gear button (`dashboard-companion-stage.js`, `dashboard-companion.css`), wired through the stage's `AbortController` and respecting `setOverlayVisible`.
   - Implement OFF → `window.wsConfirm(..., { tone: "primary" })` → `PUT /api/remote/sessions/<replyID>/binding` (`remote_bound`), lazily resolving `/api/companion/brain` if needed, with a non-blocking hint if Serve is disconnected or paired devices = 0; implement ON → immediate `PUT ...` (`unbound`) with no modal.
   - Export a shared binding observer/setter in `dashboard-remote-chat.js` so the dock button and Remote Chat drawer stay bidirectionally synchronized, and react to `ws-companion-brain-state` handoff events.
   - Add localized strings across all 11 `internal/wsi18n/tables/*.json` files.
5. **Verification**:
   - **Go unit/integration tests**:
     - Active `companion-work` Brain eligible in remote directory & admission; inactive/superseded Brain, `companion-body`, `rig-studio`, child sessions, and unrelated `Hidden`/`Unlisted` sessions strictly denied.
     - `PUT /api/remote/sessions/<brain-rid>/binding` toggles `remote_bound` ↔ `unbound` and propagates directory deltas + admits authenticated remote-owner mail.
     - Brain handoff transfers `remote_bound` to replacement Brain, removes old binding, preserves OFF when Remote is disabled, and respects a concurrent OFF toggle during handoff.
     - `go test ./internal/wsi18n/... ./internal/wsremote/... ./internal/wsagent/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` (targeted suites + `GOOS=windows go vet ./...`).
   - **Frontend / Browser tests**:
     - Chromium browser test verifying `.ws-companion-dock` renders the Remote toggle beside the gear (both dark & light themes, clean alignment with no overlap on resize grip), OFF click shows `wsConfirm` (Cancel leaves OFF; Confirm sets `remote_bound` + `aria-pressed="true"`), ON click immediately sets `unbound` with NO modal, drawer ↔ dock button stay bidirectionally synced, Serve-off / 0-paired-device hint renders cleanly, and Brain handoff event updates the active target seamlessly.

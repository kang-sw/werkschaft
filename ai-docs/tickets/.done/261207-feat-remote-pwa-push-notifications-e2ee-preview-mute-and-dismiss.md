---
title: 원격 PWA 푸시 알람 세부 제어 (E2EE 미리보기 · 방별 음소거 · 확인 시 자동 해제 · 배지 · 쿨다운)
related:
  261207-feat-remote-daemon-group-room-fanout-and-owner-sync: optional synergy for daemon-driven group room push metadata and mute
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: optional synergy for transfer approval request push notifications
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 976eaf3439c195b7
sage-review-completeness-reviewed: 976eaf3439c195b7
completed: 2026-12-08
---

# Remote PWA Push Notification Controls (E2EE Preview, Per-Room Mute, Auto-Dismiss on Read, App Badge, and Cooldown)

## Background

Today, the daemon's Web Push pipeline (`internal/wsremote/webpush.go:57-73,188-235`) already authenticates with VAPID ES256 and encrypts payloads end-to-end using RFC 8291 `aes128gcm` (4,096-byte record), but the encrypted plaintext is a static metadata-free wake signal (`{"v":1,"kind":"remote_activity"}`). Meanwhile, `site/remote/sw.js:36-53` parses and discards the push payload, renders a single static banner (`Werkschaft Remote` / `New remote activity. Open Werkschaft to view it.`) under one fixed tag (`ws-remote-activity`), and routes clicks only to `./?focus=latest`.

On the daemon side (`internal/wsremote/bridge.go:979-992`), `queuePush` suppresses notifications when a device is online, lacks a push subscription, or a sequence was already pushed, and admits only replies or turn_status with turn_ended_no_reply (agents-plugin-tool/internal/wsremote/bridge.go#L979-L992); it has no per-room push mute awareness (existing `ConversationRecord.muted` only affects PWA client-side forwarding in `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L581-L604`) and no burst cooldown. On the PWA side (`ui-shell.ts:58-60`, `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L213-L221`), opening or focusing a conversation clears the in-app unread counter but never calls `registration.getNotifications()` to dismiss OS notifications for that conversation or `navigator.setAppBadge()` to reflect total unread count.

This ticket upgrades Remote PWA Web Push to deliver rich E2EE metadata (sender, room/conversation title, host label, and truncated message preview) with a privacy mode setting, per-room push mute synced to the daemon, conversation-scoped notification grouping and direct click routing, automatic same-device notification dismissal and OS app badging when conversations are read, and an in-memory per-conversation push cooldown.

## Decisions

1. **Extend Existing RFC 8291 `aes128gcm` Web Push Plaintext over Nested Pairwise SW Decryption (Technical):**
   - Carry additive metadata `{v: 1, kind, conv_id?, room_title?, sender_label?, host_label?, preview?, quiet?, ts?}` directly inside the daemon's existing RFC 8291 `aes128gcm` Web Push plaintext (`webpush.go:188-235`). Push providers (FCM, APNs, browser push relays) receive only opaque `aes128gcm` ciphertext and never see plaintext message previews, room titles, or sender labels.
   - Enforce a strict UTF-8 byte-size guard on the serialized JSON payload (target ceiling `<= 2,048` bytes, safely within the 4,096-byte RFC 8291 single-record frame), truncating preview text cleanly on Unicode rune boundaries after collapsing excessive whitespace and stripping raw inline control/HTML tags. The sanitizer removes `<ws:attach .../>` tags explicitly (replacing each with a neutral attachment marker) so a local file path never reaches a lock screen, whether or not the attachments ticket's placeholder rewrite has already run on the outbox row.
   - No `unread_hint` field: a daemon sees only its own outbox and cannot know the device's cross-host unread total, and per-host values cannot be summed in the Service Worker. Badging is derived on the device (Decision 5).
   - Rejected: Wrapping a second pairwise X25519 + XChaCha20-Poly1305 envelope inside Web Push and adding IndexedDB + crypto bundles to the classic `site/remote/sw.js`, which adds significant SW complexity without improving protection against push services that already cannot decrypt `aes128gcm`.

2. **Message Preview Default ON with Per-Device Privacy Mode Toggle (Confirmed Policy `(2566)=a`):**
   - Default to `preview_mode: "full"` so lock-screen notifications immediately show sender/room title and a concise truncated message preview.
   - Expose a per-device push privacy setting in Remote PWA Settings with three modes:
     - `full` (default): room/sender title + truncated message preview.
     - `sender_only`: room/sender title + generic body ("New message" / localized equivalent), omitting message text.
     - `generic`: neutral title and body ("Werkschaft Remote" / "New remote activity"), omitting sender, room, and preview.
   - Sync the device's push preferences to each connected daemon via an additive device→host `push_prefs_upsert` envelope so the daemon redacts `preview` (and `sender_label`/`room_title`/`host_label` in `generic` mode) **before** constructing and encrypting the Web Push payload—guaranteeing restricted content never enters the push transport at all.
   - Redacted payload shape `(2567)`: `sender_only` drops `preview`; `generic` drops `preview`, `sender_label`, `room_title`, and `host_label`. Both modes keep `v`, `kind`, `conv_id`, `quiet`, and `ts`, because `conv_id` is an opaque identifier the Service Worker never displays and it drives `ws-conv:<conv_id>` grouping (Decision 4), read dismissal (Decision 5), and deep-link routing. Rejected: collapsing `generic` to the bare legacy `{"v":1,"kind":"remote_activity"}` payload, which discloses nothing extra on the lock screen yet breaks per-conversation grouping, dismissal, and click routing for privacy-mode devices.
   - Supersedes the fixed `remote_activity` payload rationale of 560f3ce9c ("cannot accidentally disclose session, workspace, or message data") by owner decision `(2566)=a`; the disclosure guard moves to daemon-side redaction before encryption, and `generic` mode restores the neutral lock-screen display.
   - Rejected: Defaulting to sender-only with opt-in message preview (`(2566)=b`).

3. **Per-Room Push Mute Independent of Forwarding Mute, Synced to Daemon (Confirmed Owner Requirement + Technical):**
   - Add an explicit per-conversation `push_muted` toggle (distinct from `ConversationRecord.muted`, which controls client-side group-room reply forwarding in `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L581-L604`) accessible from the conversation header/menu in both 1:1 and group rooms.
   - Sync the device's `muted_conv_ids` list (alongside `preview_mode`) to connected daemons inside `push_prefs_upsert`, stored per device slot in an additive SQLite table (`remote_push_prefs` in `remote-bridge.sqlite`) and cached in memory on `wsremote.Bridge`.
   - `queuePush` checks the slot's in-memory push preferences before dispatching Web Push: muted `conv_id`s suppress OS push while preserving normal E2EE message delivery and in-app unread counts on reconnect.

4. **Conversation-Scoped Notification Tagging (`ws-conv:<conv_id>`) & Direct Deep-Link Routing (Technical):**
   - In `site/remote/sw.js`, set `tag: conv_id ? "ws-conv:" + conv_id : "ws-remote-activity"` with `renotify: true`, grouping repeated alerts from the same conversation cleanly instead of collapsing all conversations into one global tag.
   - Store `{ conv_id, url }` in `notification.data`. On `notificationclick`, close the clicked notification, focus an existing in-scope PWA window and post the existing message type with an additive field, `{ type: "remote_focus_latest", conv_id? }`, or open `./?conv=<encodeURIComponent(conv_id)>` (`./?focus=latest` when `conv_id` is absent).
   - Update `remote-chat.ts` / `ui-shell.ts` to handle both `?conv=<id>` initial query navigation and a `remote_focus_latest` message carrying `conv_id` by selecting that conversation and marking it read; without `conv_id` the current focus-latest behavior is unchanged.
   - Rejected: a new `remote_focus_conv` message type. `sw.js` calls `skipWaiting()` / `clients.claim()`, so a new worker can control an old `app.mjs` window that handles only `remote_focus_latest` (`remote-chat.ts` `onMessage`); reusing that type with an additive `conv_id` keeps old windows focusing the latest conversation, and one message avoids the ordering race of posting two.

5. **Same-Device Auto-Dismiss on Read & App Icon Badging + Documented iOS Cross-Device Platform Limit (Announced — Web Push / iOS Safari constraint):**
   - Whenever a conversation becomes read on the current device (`markConversationRead` in `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L213-L221` / `ui-shell.ts:58-60`), or when the PWA regains visibility/focus on the currently active conversation, query `registration.getNotifications({ tag: "ws-conv:" + conv_id })` and call `n.close()` on every matching notification.
   - Stale-notification sweep runs only on authoritative unread state: broker unread counts are memory-only (`broker.ts` `private unread = new Map`) and start empty on every cold start, so a sweep at app open would close notifications the user has not read. After a host's adapter emits `flush_complete` (retained replay finished), close notifications for that host's conversations whose unread count is `0`. Rejected: sweeping on open/visibility/focus before replay (closes unread notifications on iOS cold start); persisting unread counts (new storage contract for no extra benefit once the sweep is replay-gated).
   - App badge unit is the number of conversations with unread activity, maintained from two sides with feature detection (`setAppBadge` / `clearAppBadge` on `navigator` in the page and in the Service Worker): (a) the Service Worker, after each `showNotification`, sets the badge to the count of displayed `ws-conv:` notifications (`registration.getNotifications()`), so the badge moves while the PWA is closed; (b) the page, once every connected host has reached `flush_complete`, and on each later unread change or read dismissal, sets the badge to the number of conversations with unread count `> 0` (clearing at `0`). Before replay completes the page leaves the badge untouched. The Service Worker count is a deliberate lower bound: conversations that became unread while the app was open, or whose notifications the user swiped away, have no displayed notification, so a background push may lower the page-set badge until the next app open recomputes it; this is expected, not a bug. Rejected: a page-only badge (frozen while the PWA is closed) and a summed message total (not computable in the Service Worker across hosts).
   - **Platform constraint (explicitly documented, not worked around with silent pushes):** WebKit Web Push requires every `push` event to display a user-visible notification via `self.registration.showNotification()`; Safari revokes the push subscription after repeated silent pushes (historically reported as 3). The exact threshold is not relied upon. Therefore, cross-device silent push dismissal (erasing a notification on a locked iPhone when the user reads on another PC) is intentionally **not** attempted; notifications on iOS dismiss automatically as soon as the user opens the PWA or conversation on that device.

6. **In-Memory Short Burst Cooldown per `(device_slot_id, conv_id)` (Technical):**
   - Add a memory-only per-`(device_slot_id, conv_id)` cooldown (default `10s`, with an injectable clock for deterministic tests) in `wsremote.Bridge` so rapid back-to-back replies or group-room bursts do not spam lock-screen chimes/vibrations.
   - A push inside the cooldown is still sent, marked `quiet: true`; the Service Worker shows it under the same `ws-conv:<conv_id>` tag with `renotify: false` and `silent: true`, replacing the earlier preview with the newest message without a new alert. Every push therefore still calls `showNotification` (Decision 5 WebKit constraint), and the latest reply is never dropped. Rejected: leading-edge suppression (the lock screen keeps the stale first preview and hides the usually more important later reply) and a trailing-edge timer flush (adds timer state and a delayed push for no gain over a quiet replace). An old Service Worker ignores `quiet` and alerts as today.
   - Urgent pushes bypass the cooldown so time-sensitive prompts are never delayed `(2568)`: the queued push carries a caller-set `urgent` flag rather than a hard-coded kind list. This ticket adds no new push source: it wires only the existing `reply` and `turn_status`/`turn_ended_no_reply` sources (both non-urgent). Pushes later added by the related sibling tickets (`transfer_approval_request` from `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers` as urgent; `room_sync_event` from `261207-feat-remote-daemon-group-room-fanout-and-owner-sync` as non-urgent) reuse this payload, preference, mute, and cooldown path. Rejected: naming a nonexistent `approval_request` kind or routing `session.call_user` alarms (which have no `internal/wsremote` push source today) into Web Push in this ticket.
   - Whichever of this ticket and a sibling push source lands second wires the sibling source through this payload, redaction, mute, and cooldown path: `room_sync_event` pushes (group-room ticket) carry the room `conv_id` and are non-urgent; `transfer_approval_request` pushes (attachments ticket) are `urgent`. If a sibling has already landed when this ticket is implemented, Phase 1 routes its existing push call through the new path with matching tests; otherwise the sibling implements the routing.
   - Zero file I/O on the cooldown path; entries are pruned lazily once older than the cooldown and dropped when the slot comes online or is unpaired.

7. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Daemon → Old PWA (`site/remote/sw.js`):** Existing `sw.js:36-37` parses incoming JSON and ignores all fields, showing the static default notification. Adding additive fields (`conv_id`, `room_title`, `sender_label`, `host_label`, `preview`, `quiet`, `ts`) inside the existing `aes128gcm` JSON payload is 100% transparent to older Service Workers.
   - **New PWA → Old Daemon (`internal/wsremote/bridge.go`):** `push_prefs_upsert` is a new additive device→host envelope type; existing daemon `admitRemote` safely ACKs and ignores unknown device→host types without error.
   - **SQLite (`remote-bridge.sqlite`):** Store per-slot push preferences in an isolated additive table (`remote_push_prefs(slot_id PRIMARY KEY, prefs_json, updated_at)`) rather than modifying `bridge_devices` columns; old binaries ignore unknown tables and preserve `push_json`.
   - **PWA IndexedDB (`frontend/src/remote-chat/storage.ts`):** Keep IndexedDB schema version `1`; persist optional `push_muted?: boolean` on existing `ConversationRecord` objects and device push preferences in client preference storage to be added (agents-plugin-tool/frontend/src/remote-chat/storage.ts#L15-L43 exposes no generic push-settings accessor) so older PWAs reopen cleanly.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)

- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md` (T0 verification across old/new daemon and Service Worker combinations)
  - `ai-docs/manuals/performance.md` (memory-first push preference lookups and cooldown tracking, zero file I/O on push evaluation hot paths)
  - `ai-docs/manuals/testing.md` (event-driven synchronization and injectable clock/timer hooks; zero new `time.Sleep` / `time.After` in Go tests)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring under `agents-plugin-tool/frontend/src/remote-chat/`; never commit generated `assets/generated/*.mjs` or `site/remote/app.mjs`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral strings and documentation)
- **No Cloudflare Relay Worker edits:** Web Push runs directly daemon → push service endpoint via VAPID + RFC 8291 `aes128gcm`; keep `agents-plugin-tool/deploy/cf-remote-relay/` untouched.
- **RFC 8291 Record Safety:** Encrypted Web Push payloads must strictly fit within the single 4,096-byte record (`webpush.go:228-235`), truncating preview text cleanly on UTF-8 rune boundaries without ever dropping valid notifications due to length.
- **Locale completeness & Hygiene:** Populate all new UI strings across all 11 locales in `frontend/src/remote-chat/ui-strings.ts`. Every newly authored or modified source/test file must remain LF-only and strictly `< 40,960 B` (UTF-8 bytes).

## Prior Art

- Daemon Web Push encryption, VAPID auth, and delivery: `agents-plugin-tool/internal/wsremote/webpush.go:40-73,188-235`, `webpush_test.go:156-198`.
- Daemon push subscription storage and queueing: `agents-plugin-tool/internal/wsremote/bridge_store.go:69-75,275-291,686-741`, `bridge.go:23-34,152-154,658-668,856-864,901-905,979-992`, `hooks.go:204-233,248-297`.
- PWA Service Worker push & click handlers: `site/remote/sw.js:1-54`, `site/remote/index.html:73-92`.
- PWA read state, mute toggle, focus routing, and storage: `agents-plugin-tool/frontend/src/remote-chat.ts#L95-L113`, `ui-shell.ts:58-60,277-278,391-394`, `ui-chat.ts:104-108,135-145`, `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L213-L221`, `agents-plugin-tool/frontend/src/remote-chat/broker.ts#L581-L604`, `agents-plugin-tool/frontend/src/remote-chat/types.ts#L231-L242`, `agents-plugin-tool/frontend/src/remote-chat/storage.ts#L110-L119`.

## Prior Decisions

- 560f3ce9c (2026-12-03, commit): "Keep the payload fixed to remote_activity so the API cannot accidentally disclose session, workspace, or message data." — bearing: superseded by Decision 2 (owner `(2566)=a`; disclosure guard moves to daemon-side redaction)
- 134609002 (2026-12-03, commit): "Keep oversized/invalid outbound rows durable until the relay accepts a compact system_notice under the original wire ID" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/, agents-plugin-tool/frontend/src/remote-chat/, site/remote/sw.js |
| scope.surface | cross-module | Daemon Web Push sender, device preference wire and PWA Service Worker share payload contracts. |
| scope.new_public_symbol | yes | Proposed exported WebPushPayload and changed WebPushDelivery.Send. |
| scope.new_type_contract | yes | push_prefs_upsert, WebPushPayload and optional ConversationRecord.push_muted. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsremote/webpush_test.go; agents-plugin-tool/frontend/src/remote-chat/broker.test.ts, storage.test.ts, pwa-shell.test.ts |
| complexity.reuse_points | confirmed | Read webpush.go Send/webPushBody, bridge.go queuePush/admitRemote, storage.ts and site/remote/sw.js. |
| complexity.side_effect_risk | high | Persists per-slot privacy preferences and changes externally delivered lock-screen content. |
| risk.correctness | high | Redaction, byte limits, cooldown, reconnect and read dismissal span asynchronous daemon and browser state. |
| risk.fit | moderate | Reuses encrypted Web Push but adds preference state and notification lifecycle wiring across modules. |
| risk.test | high | Mixed-version, fake-clock, crypto, Unicode and browser-platform behavior need combined coverage. |
| risk.security_or_contract | high | Message previews reach lock screens; preference redaction and additive wire/storage compatibility require verification. |

## Phases

### Phase 1: Daemon Rich E2EE Web Push Payload, Per-Slot Push Preferences, Room Mute & Cooldown

Extend `agents-plugin-tool/internal/wsremote/` (and `internal/wsdashboard/` capability/metadata wiring if needed). `bridge.go` is already 36,484 B and both related tickets grow it, so place push payload building, preference ingestion/cache, and cooldown in a new `bridge_push.go`, leaving only call-site hooks in `bridge.go`:

1. **Rich Payload & Record-Size Guard (`webpush.go`, `bridge.go`):**
   - Evolve `WebPushDelivery.Send` and `webPushBody` to accept a structured `WebPushPayload` (`v`, `kind`, `conv_id`, `room_title`, `sender_label`, `host_label`, `preview`, `quiet`, `ts`) while preserving the backward-compatible default (`{"v":1,"kind":"remote_activity"}` when no metadata is supplied); `generic` mode still carries `conv_id`, `quiet`, and `ts` (Decision 2, `(2567)`).
   - Add a UTF-8 rune-safe preview sanitizer/truncator (stripping `<ws:attach .../>` tags explicitly, Decision 1) and serialized byte-length guard (`<= 2,048` B JSON, well inside the 4,096 B RFC 8291 record).
   - Populate push metadata when queueing pushes for the existing `reply` and `turn_status`/`turn_ended_no_reply` sources; expose the payload/preference/cooldown path so the sibling tickets' push sources reuse it (Decision 6, `(2568)`). If either sibling has already landed its push source (`room_sync_event` or `transfer_approval_request`), route it through this path now (Decision 6 land-second rule).
2. **Per-Slot Push Preferences Store & Wire Ingestion (`bridge_store.go`, `bridge.go`):**
   - Add isolated additive SQLite table `remote_push_prefs(slot_id PRIMARY KEY, prefs_json, updated_at)` in `remote-bridge.sqlite` with in-memory map cache on `Bridge` (zero file I/O on push evaluation).
   - Handle additive device→host `push_prefs_upsert` envelope (`{v: 1, type: "push_prefs_upsert", preview_mode: "full"|"sender_only"|"generic", muted_conv_ids: string[]}`) in `admitRemote`, persisting and updating the in-memory slot cache.
   - Apply `preview_mode` redaction (`full` / `sender_only` / `generic`) before encrypting the push payload, and suppress pushes in `queuePush` when `conv_id` is in the slot's `muted_conv_ids`.
3. **In-Memory Burst Cooldown (`bridge.go`):**
   - Track per-`(device_slot_id, conv_id)` last-alert timestamp in memory with a default `10s` cooldown (injectable clock for tests); a push inside the window is sent with `quiet: true` instead of being dropped, and pushes queued with the caller-set `urgent` flag always alert (Decision 6, `(2568)`).
4. **Verification:**
   - Go unit/race tests (`go test -race ./internal/wsremote/... ./internal/wsdashboard/...`) covering: RFC 8291 `aes128gcm` decrypt parity for `full` / `sender_only` / `generic` payloads, rune-safe truncation under 4,096 B record limit (including multibyte Korean/emoji previews), per-slot `push_prefs_upsert` persistence across store reopen, per-room `muted_conv_ids` suppression without blocking message delivery, `generic`-mode payload still carrying `conv_id` without `preview`/`sender_label`/`room_title`/`host_label`, `<ws:attach>` tags never appearing in `preview`, per-`(slot, conv_id)` cooldown marking in-window pushes `quiet: true` (still delivered, newest preview) + `urgent`-flag bypass (exercised by a test-queued urgent push) with fake clock, any already-landed sibling push source honoring mute/redaction/cooldown (zero `time.Sleep`/`time.After`), and `GOOS=windows go vet`.

### Result (f9cdcb08f) - 2026-12-08

- Landed in c5b331b42, b7a6f9519 and 2f41b62fa.
- `webpush.go`:
  - Adds `WebPushPayload` (`v`, `kind`, `conv_id`, `room_title`, `sender_label`, `host_label`, `preview`, `quiet`, `ts`).
  - `WebPushDelivery.Send` now takes it.
  - A zero payload still serializes to the exact `{"v":1,"kind":"remote_activity"}`.
- `push_payload.go`:
  - **Sanitizer:** replaces `<ws:attach>` tags with `[attachment]`. Tag matching understands quoted attribute values. Unterminated attachment markup is redacted through the end of the text.
  - **Cleanup and limits:** strips markup, control and bidi characters, and collapses whitespace. Previews are cut to 160 runes and labels to 80, on rune boundaries. The serialized JSON is capped at 2,048 B.
  - **`Redacted(mode)`:** `sender_only` drops the preview. `generic` drops the preview, sender, room title and host label but keeps `kind`, `conv_id`, `quiet` and `ts`. An unknown mode is redacted as `generic`.
- `bridge_store_push.go`:
  - New `remote_push_prefs` table, restored into a RAM cache with O(1) mute lookup.
  - Writes go through to SQLite before the cache updates.
  - The slot's row is deleted inside the `DeleteDevice` transaction.
- `bridge_push.go`:
  - `push_prefs_upsert` is admitted only when valid: v1, a known mode, at most 1,024 ids, each non-empty and at most 256 B. Invalid envelopes are ACKed and ignored. A storage failure keeps the relay cursor.
  - `enqueueWebPush` is the single push path. It skips pushes for muted conversations and marks them handled, so unmuting never fires a stale push. Pushes inside the 10 s per-`(slot, conv_id)` cooldown are sent with `quiet: true` (`BridgeOptions.PushCooldown`, using the injectable `Now`). A caller-set `urgent` push always alerts. Redaction is applied last.
  - Cooldown entries are dropped when the device comes online and when it is unpaired.
- **Push sources:**
  - `reply` carries the session label, a cached-only room title, the host name and a preview.
  - `turn_ended_no_reply` carries no preview.
  - The sibling ticket's `room_sync_event` (already landed) carries the manifest title, the origin host label and the message text. It goes through the same mute, redaction and cooldown path.
- Decisions:
  - **Default preview mode:** a device that has never sent `push_prefs_upsert` is treated as `full` with no mutes (Decision 2). The legacy bytes are kept only for a zero payload.
  - **Moved tests:** the two offline push tests whose exact legacy-payload assertions had to change moved out of `bridge_test.go` into `bridge_push_offline_test.go`, with rich-payload assertions. `bridge_test.go` shrinks from 77,429 to 71,194 B. The lead approved this exception to the < 40,960 B rule.
  - **Reply room title:** replies use a cached-only room-title accessor so that push evaluation never touches SQLite.
  - **Prefs cache location:** the prefs cache lives in `BridgeStore`, following the capabilities pattern. This is a cosmetic deviation from "on `Bridge`".
- Verification, on f9cdcb08f:
  - `go build ./...`: passed.
  - `GOOS=windows go vet ./...`: passed.
  - `go test -race ./internal/wsremote/... -count=1`: `ok  	github.com/kang-sw/devenv/internal/wsremote	68.573s`.
  - `go test -race ./internal/wsdashboard/ -run Remote -count=1`: `ok  	github.com/kang-sw/devenv/internal/wsdashboard	10.784s`.
  - `go test ./internal/wstestutil/... -short`: `ok  	github.com/kang-sw/devenv/internal/wstestutil	2.991s`.
  - No new `time.Sleep` or `time.After` in the Go tests.
- Lite review (one pass) found two Important issues. The attachment-redaction leak with a quoted `>` was fixed in 2f41b62fa.

### Phase 2: Service Worker Rich Grouping & Deep-Link, Same-Device Auto-Dismiss & App Badging, and PWA Settings/Mute UI

Upgrade `site/remote/sw.js` and `agents-plugin-tool/frontend/src/remote-chat/`:

1. **Service Worker Rich Parsing, Tag Grouping & Click Routing (`site/remote/sw.js`):**
   - Parse incoming push JSON defensively (preserving fallback to `"Werkschaft Remote"` / generic body if empty or malformed).
   - Compose notification title/body cleanly from `room_title`, `sender_label`, `host_label`, and `preview` (respecting `sender_only` / `generic` redacted payloads without leaking empty punctuation).
   - Use conversation-scoped `tag: conv_id ? "ws-conv:" + conv_id : "ws-remote-activity"` with `renotify: true` (or `renotify: false` + `silent: true` when `quiet` is set, Decision 6), and store `{ conv_id, url }` in `data`.
   - After `showNotification`, feature-detect `navigator.setAppBadge` in the worker and set it to the count of displayed `ws-conv:` notifications (Decision 5).
   - On `notificationclick`, close the notification and focus an existing client posting `{ type: "remote_focus_latest", conv_id? }` (Decision 4), or open `./?conv=<encodeURIComponent(conv_id)>` (`./?focus=latest` when absent).
   - Bump `CACHE` version cleanly so updated `sw.js` activates reliably.
2. **Same-Device Auto-Dismiss on Read & App Icon Badging (`remote-chat.ts`, `broker.ts`, `ui-shell.ts`, `notifications.ts`):**
   - Add a small focused helper module (e.g., `notifications.ts`) encapsulating:
     - `dismissConversationNotifications(convId)`: calls `navigator.serviceWorker.ready` → `reg.getNotifications({ tag: "ws-conv:" + convId })` → `n.close()` (gracefully no-op when SW or Notifications API is unavailable).
     - `syncAppBadge(unreadConversations)`: calls `navigator.setAppBadge(n)` / `navigator.clearAppBadge()` with feature detection, where `n` is the number of conversations with unread count `> 0` (Decision 5).
     - `sweepReadNotifications(conversations)`: closes OS notifications for the given conversations whose unread count is `0`.
   - Hook dismissal into `markConversationRead`, `visibilitychange` / `focus` (active conversation only), `?conv=<id>` startup routing, and `remote_focus_latest` messages carrying `conv_id`. Run `sweepReadNotifications` for a host's conversations only after that host's `flush_complete`, and update the badge only once every connected host has reached `flush_complete`, then on each later unread change (Decision 5).
   - `broker.ts` has about 725 B of headroom under the 40,960 B limit: keep it to event hooks and place notification, badge, and push-preference logic in `notifications.ts` and a new `push-prefs.ts`.
3. **PWA Push Privacy Settings & Per-Room Push Mute Sync (`types.ts`, `storage.ts`, `adapters.ts`, `broker.ts`, `ui-chat.ts`, `ui-modals.ts`, `ui-shell.ts`, `ui-strings.ts`):**
   - Persist optional `push_muted?: boolean` on `ConversationRecord` (keeping IndexedDB version `1`) and per-device `preview_mode` (`"full"` default | `"sender_only"` | `"generic"`).
   - Add a clear per-room push mute toggle in the conversation header/actions (separate from forwarding mute, with visual muted bell indicator) and a push preview mode selector in Remote PWA Settings.
   - Sync `push_prefs_upsert` to every connected host on connect/reconnect and immediately whenever `preview_mode` or any room's `push_muted` changes.
   - Populate all new labels, tooltips, and privacy mode descriptions across all 11 locales in `ui-strings.ts`.
4. **Verification:**
   - Frontend unit/DOM tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering: SW `push` & `notificationclick` payload parsing/tagging/deep-linking (for `full`, `sender_only`, `generic`, and malformed fallback), `quiet` payloads replacing same-tag notifications silently, SW-side badge from displayed notifications (including the page-to-SW handoff where the SW lower-bound count replaces a higher page-set badge), `dismissConversationNotifications` on `markConversationRead` & focus, no sweep or page badge update before `flush_complete` (cold-start with empty unread map keeps unread notifications), `setAppBadge` / `clearAppBadge` transitions after replay, `?conv=` routing and `remote_focus_latest` with and without `conv_id`, per-room `push_muted` + `preview_mode` persistence (IndexedDB v1) and `push_prefs_upsert` emission on connect & toggle, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.

### Result (f9cdcb08f) - 2026-12-08

- Landed in 768bd19c3, bc7b5c2e8, 3c11de050, 06ce478b2 and f9cdcb08f.
- `site/remote/sw.js` (cache `ws-remote-shell-v3`):
  - **Parsing:** the push JSON is parsed defensively.
  - **Title:** `room_title || sender_label`, joined with `host_label` by ` · `, falling back to `Werkschaft Remote`. Empty parts never leave a dangling separator.
  - **Body:** the preview, prefixed with `sender: ` in group rooms, when present. Otherwise a localized "New message" or "Finished without a reply", or the exact legacy generic body for generic and legacy payloads.
  - **Tag:** `ws-conv:<conv_id>` or `ws-remote-activity`.
  - **Quiet:** `quiet` pushes use `renotify: false` and `silent: true`.
  - **Data:** `{conv_id, url}`.
  - **Badge:** after each notification, set to the count of displayed `ws-conv:` notifications, with feature detection.
  - **Click:** posts `{type: "remote_focus_latest", conv_id?}`, or opens `./?conv=<id>` or `./?focus=latest`.
- **Push preferences:**
  - IndexedDB stays at v1. `ConversationRecord.push_muted` is stored atomically and preserved through merges and backup. The device `preview_mode` is stored in the vapid store under `prefs:push`.
  - `broker.ts` only gains tiny hooks and stays at 40,533 B.
  - New `push-prefs.ts` sends `push_prefs_upsert` to every non-local host on connect, reconnect and every change.
  - The serialized prefs JSON is capped at 32,768 B. The sealed envelope is then at most ceil((32,768 + 40) × 4/3) = 43,744 B, under the 65,536 B transport cap. A mute that would exceed the budget is refused before it is persisted. A send failure on a connected host rejects the call so the UI shows an error. Disconnected hosts are resynced on reconnect.
- New `notifications.ts`:
  - **Dismiss on read:** closes a conversation's notifications on `markConversationRead`, and on window focus or visibility regain for the active conversation.
  - **Sweep:** after a host's `flush_complete`, closes notifications for that host's read conversations. Conversations with a member host still replaying are skipped.
  - **Page badge:** the count of conversations with unread messages, updated only after replay completes and suspended while a host reconnects. Cold start never sweeps or badges before replay.
- **Routing:**
  - `MountedRemoteChat.focusConversation` selects a listed conversation.
  - `?conv=` routing falls back to focus-latest when the conversation is unknown.
  - `remote_focus_latest` with `conv_id` routes to that conversation. Without `conv_id`, behavior is unchanged.
- **UI:**
  - A per-room notification mute toggle (`bellOff`) in the header and in the mobile chat-options modal, separate from the forwarding mute.
  - A muted indicator in the conversation list.
  - A preview-mode radio group (Full / Sender only / Hidden) in the Settings push card.
  - New strings live in `ui-strings-push.ts` across all 11 locales, registered in the translator, with a completeness test. The three notification bodies `sw.js` shows are translated inside `sw.js` itself, because the classic worker cannot import `ui-strings`.
- Verification, on f9cdcb08f:
  - `npm run typecheck`: passed.
  - `npm test`: `ℹ tests 2670 / ℹ pass 2667 / ℹ fail 0 / ℹ skipped 3`.
  - `npm run build -- --target=site`: passed.
  - Every modified file is LF-only and under 40,960 B, except the approved `bridge_test.go`.
  - No `assets/generated/*.mjs`, `site/remote/app.mjs` or `deploy/cf-remote-relay/` changes are in the range.
- Lite review (one pass) found two Important issues. The silent push-prefs sync failure on oversized lists was fixed in f9cdcb08f, which adds the byte budget and surfaces connected-host failures.
- Not done: the Playwright-gated `remote-chat-e2e.browser.cjs` was updated (cache v3) and syntax-checked but not run. No visual check was done because the remote-chat UI has no screenshot harness. The existing forwarding control still reads "Mute"; relabeling it is a possible follow-up.


## Resolution (2026-12-08)

Phase 1 (daemon rich E2EE push payload, per-slot prefs, mute, cooldown, sources) and Phase 2 (SW grouping/deep-link/badge, same-device dismiss, PWA prefs/mute UI, 11 locales) landed on impl/develop/slurp-grew-blimp through f9cdcb08f.

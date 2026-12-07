---
title: 원격 PWA 푸시 알람 세부 제어 (E2EE 미리보기 · 방별 음소거 · 확인 시 자동 해제 · 배지 · 쿨다운)
related:
  261207-feat-remote-daemon-group-room-fanout-and-owner-sync: optional synergy for daemon-driven group room push metadata and mute
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: optional synergy for transfer approval request push notifications
---

# Remote PWA Push Notification Controls (E2EE Preview, Per-Room Mute, Auto-Dismiss on Read, App Badge, and Cooldown)

## Background

Today, the daemon's Web Push pipeline (`internal/wsremote/webpush.go:57-73,188-235`) already authenticates with VAPID ES256 and encrypts payloads end-to-end using RFC 8291 `aes128gcm` (4,096-byte record), but the encrypted plaintext is a static metadata-free wake signal (`{"v":1,"kind":"remote_activity"}`). Meanwhile, `site/remote/sw.js:36-53` parses and discards the push payload, renders a single static banner (`Werkschaft Remote` / `New remote activity. Open Werkschaft to view it.`) under one fixed tag (`ws-remote-activity`), and routes clicks only to `./?focus=latest`.

On the daemon side (`internal/wsremote/bridge.go:979-992`), `queuePush` suppresses notifications only when a device is online or a sequence was already pushed; it has no per-room push mute awareness (existing `ConversationRecord.muted` only affects PWA client-side forwarding in `broker.ts:299-305`) and no burst cooldown. On the PWA side (`ui-shell.ts:58-60`, `broker.ts:184-193`), opening or focusing a conversation clears the in-app unread counter but never calls `registration.getNotifications()` to dismiss OS notifications for that conversation or `navigator.setAppBadge()` to reflect total unread count.

This ticket upgrades Remote PWA Web Push to deliver rich E2EE metadata (sender, room/conversation title, host label, and truncated message preview) with a privacy mode setting, per-room push mute synced to the daemon, conversation-scoped notification grouping and direct click routing, automatic same-device notification dismissal and OS app badging when conversations are read, and an in-memory per-conversation push cooldown.

## Decisions

1. **Extend Existing RFC 8291 `aes128gcm` Web Push Plaintext over Nested Pairwise SW Decryption (Technical):**
   - Carry additive metadata `{v: 1, kind, conv_id?, room_title?, sender_label?, host_label?, preview?, unread_hint?, ts?}` directly inside the daemon's existing RFC 8291 `aes128gcm` Web Push plaintext (`webpush.go:188-235`). Push providers (FCM, APNs, browser push relays) receive only opaque `aes128gcm` ciphertext and never see plaintext message previews, room titles, or sender labels.
   - Enforce a strict UTF-8 byte-size guard on the serialized JSON payload (target ceiling `<= 2,048` bytes, safely within the 4,096-byte RFC 8291 single-record frame), truncating preview text cleanly on Unicode rune boundaries after collapsing excessive whitespace and stripping raw inline control/HTML tags.
   - Rejected: Wrapping a second pairwise X25519 + XChaCha20-Poly1305 envelope inside Web Push and adding IndexedDB + crypto bundles to the classic `site/remote/sw.js`, which adds significant SW complexity without improving protection against push services that already cannot decrypt `aes128gcm`.

2. **Message Preview Default ON with Per-Device Privacy Mode Toggle (Confirmed Policy `(2566)=a`):**
   - Default to `preview_mode: "full"` so lock-screen notifications immediately show sender/room title and a concise truncated message preview.
   - Expose a per-device push privacy setting in Remote PWA Settings with three modes:
     - `full` (default): room/sender title + truncated message preview.
     - `sender_only`: room/sender title + generic body ("New message" / localized equivalent), omitting message text.
     - `generic`: neutral title and body ("Werkschaft Remote" / "New remote activity"), omitting sender, room, and preview.
   - Sync the device's push preferences to each connected daemon via an additive device→host `push_prefs_upsert` envelope so the daemon redacts `preview` (and `sender_label`/`room_title` in `generic` mode) **before** constructing and encrypting the Web Push payload—guaranteeing restricted content never enters the push transport at all.
   - Rejected: Defaulting to sender-only with opt-in message preview (`(2566)=b`).

3. **Per-Room Push Mute Independent of Forwarding Mute, Synced to Daemon (Confirmed Owner Requirement + Technical):**
   - Add an explicit per-conversation `push_muted` toggle (distinct from `ConversationRecord.muted`, which controls client-side group-room reply forwarding in `broker.ts:299-305`) accessible from the conversation header/menu in both 1:1 and group rooms.
   - Sync the device's `muted_conv_ids` list (alongside `preview_mode` and optional notification-category toggles) to connected daemons inside `push_prefs_upsert`, stored per device slot in an additive SQLite table (`remote_push_prefs` in `remote-bridge.sqlite`) and cached in memory on `wsremote.Bridge`.
   - `queuePush` checks the slot's in-memory push preferences before dispatching Web Push: muted `conv_id`s suppress OS push while preserving normal E2EE message delivery and in-app unread counts on reconnect.

4. **Conversation-Scoped Notification Tagging (`ws-conv:<conv_id>`) & Direct Deep-Link Routing (Technical):**
   - In `site/remote/sw.js`, set `tag: conv_id ? "ws-conv:" + conv_id : "ws-remote-activity"` with `renotify: true`, grouping repeated alerts from the same conversation cleanly instead of collapsing all conversations into one global tag.
   - Store `{ conv_id, url }` in `notification.data`. On `notificationclick`, close the clicked notification, focus an existing in-scope PWA window and post `{ type: "remote_focus_conv", conv_id }` (falling back to `remote_focus_latest` when `conv_id` is absent), or open `./?conv=<encodeURIComponent(conv_id)>`.
   - Update `remote-chat.ts` / `ui-shell.ts` to handle both `?conv=<id>` initial query navigation and `remote_focus_conv` SW messages by selecting that conversation and marking it read.

5. **Same-Device Auto-Dismiss on Read & App Icon Badging + Documented iOS Cross-Device Platform Limit (Announced — Web Push / iOS Safari constraint):**
   - Whenever a conversation becomes read on the current device (`markConversationRead` in `broker.ts:184-193` / `ui-shell.ts:58-60`), or when the PWA regains visibility/focus on the currently active conversation, query `registration.getNotifications({ tag: "ws-conv:" + conv_id })` and call `n.close()` on every matching notification, then update the OS app badge via feature-detected `navigator.setAppBadge(totalUnread)` (or `navigator.clearAppBadge()` when `totalUnread === 0`).
   - Also clear stale notifications for any conversation whose unread count is `0` on app open/reconnect sync.
   - **Platform constraint (explicitly documented, not worked around with silent pushes):** iOS Safari Web Push revokes a device's push subscription after 3 `push` events that do not call `self.registration.showNotification()`. Therefore, cross-device silent push dismissal (erasing a notification on a locked iPhone when the user reads on another PC) is intentionally **not** attempted; notifications on iOS dismiss automatically as soon as the user opens the PWA or conversation on that device.

6. **In-Memory Short Burst Cooldown per `(device_slot_id, conv_id)` (Technical):**
   - Add a memory-only per-`(device_slot_id, conv_id)` cooldown (default `10s`, with injectable clock/timer hooks for deterministic tests) in `wsremote.Bridge` so rapid back-to-back replies or group-room bursts do not spam lock-screen chimes/vibrations.
   - High-priority attention alerts (`approval_request`, `call_user` urgency `alarm`) bypass the cooldown so time-sensitive prompts are never delayed.
   - Zero file I/O on the cooldown path (in-memory map cleaned up on delivery/disconnect).

7. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Daemon → Old PWA (`site/remote/sw.js`):** Existing `sw.js:36-37` parses incoming JSON and ignores all fields, showing the static default notification. Adding additive fields (`conv_id`, `room_title`, `sender_label`, `host_label`, `preview`, `unread_hint`, `ts`) inside the existing `aes128gcm` JSON payload is 100% transparent to older Service Workers.
   - **New PWA → Old Daemon (`internal/wsremote/bridge.go`):** `push_prefs_upsert` is a new additive device→host envelope type; existing daemon `admitRemote` safely ACKs and ignores unknown device→host types without error.
   - **SQLite (`remote-bridge.sqlite`):** Store per-slot push preferences in an isolated additive table (`remote_push_prefs(slot_id PRIMARY KEY, prefs_json, updated_at)`) rather than modifying `bridge_devices` columns; old binaries ignore unknown tables and preserve `push_json`.
   - **PWA IndexedDB (`frontend/src/remote-chat/storage.ts`):** Keep IndexedDB schema version `1`; persist optional `push_muted?: boolean` on existing `ConversationRecord` objects and device push preferences in existing client settings storage (`localStorage` / preference key) so older PWAs reopen cleanly.

## Constraints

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
- PWA read state, mute toggle, focus routing, and storage: `agents-plugin-tool/frontend/src/remote-chat/remote-chat.ts:101-113`, `ui-shell.ts:58-60,277-278,391-394`, `ui-chat.ts:104-108,135-145`, `broker.ts:184-193,299-305,609-615`, `types.ts:203-240`, `storage.ts:90-108`.

## Phases

### Phase 1: Daemon Rich E2EE Web Push Payload, Per-Slot Push Preferences, Room Mute & Cooldown

Extend `agents-plugin-tool/internal/wsremote/` (and `internal/wsdashboard/` capability/metadata wiring if needed):

1. **Rich Payload & Record-Size Guard (`webpush.go`, `bridge.go`):**
   - Evolve `WebPushDelivery.Send` and `webPushBody` to accept a structured `WebPushPayload` (`v`, `kind`, `conv_id`, `room_title`, `sender_label`, `host_label`, `preview`, `unread_hint`, `ts`) while preserving backward-compatible defaults (`{"v":1,"kind":"remote_activity"}` when fields are omitted or `preview_mode == "generic"`).
   - Add a UTF-8 rune-safe preview sanitizer/truncator and serialized byte-length guard (`<= 2,048` B JSON, well inside the 4,096 B RFC 8291 record).
   - Populate push metadata when queueing pushes for `reply`, `turn_ended_no_reply` (and optional `room_sync_event` / `approval_request` / `call_user` hooks where present).
2. **Per-Slot Push Preferences Store & Wire Ingestion (`bridge_store.go`, `bridge.go`):**
   - Add isolated additive SQLite table `remote_push_prefs(slot_id PRIMARY KEY, prefs_json, updated_at)` in `remote-bridge.sqlite` with in-memory map cache on `Bridge` (zero file I/O on push evaluation).
   - Handle additive device→host `push_prefs_upsert` envelope (`{v: 1, type: "push_prefs_upsert", preview_mode: "full"|"sender_only"|"generic", muted_conv_ids: string[]}`) in `admitRemote`, persisting and updating the in-memory slot cache.
   - Apply `preview_mode` redaction (`full` / `sender_only` / `generic`) before encrypting the push payload, and suppress pushes in `queuePush` when `conv_id` is in the slot's `muted_conv_ids`.
3. **In-Memory Burst Cooldown (`bridge.go`):**
   - Track per-`(device_slot_id, conv_id)` last-push timestamp in memory with a default `10s` cooldown (using injectable clock/timer hooks for tests), bypassing cooldown for urgent alerts (`approval_request`, `call_user` alarm).
4. **Verification:**
   - Go unit/race tests (`go test -race ./internal/wsremote/... ./internal/wsdashboard/...`) covering: RFC 8291 `aes128gcm` decrypt parity for `full` / `sender_only` / `generic` payloads, rune-safe truncation under 4,096 B record limit (including multibyte Korean/emoji previews), per-slot `push_prefs_upsert` persistence across store reopen, per-room `muted_conv_ids` suppression without blocking message delivery, per-`(slot, conv_id)` cooldown suppression + urgent bypass with fake clock (zero `time.Sleep`/`time.After`), and `GOOS=windows go vet`.

### Phase 2: Service Worker Rich Grouping & Deep-Link, Same-Device Auto-Dismiss & App Badging, and PWA Settings/Mute UI

Upgrade `site/remote/sw.js` and `agents-plugin-tool/frontend/src/remote-chat/`:

1. **Service Worker Rich Parsing, Tag Grouping & Click Routing (`site/remote/sw.js`):**
   - Parse incoming push JSON defensively (preserving fallback to `"Werkschaft Remote"` / generic body if empty or malformed).
   - Compose notification title/body cleanly from `room_title`, `sender_label`, `host_label`, and `preview` (respecting `sender_only` / `generic` redacted payloads without leaking empty punctuation).
   - Use conversation-scoped `tag: conv_id ? "ws-conv:" + conv_id : "ws-remote-activity"` with `renotify: true`, and store `{ conv_id, url }` in `data`.
   - On `notificationclick`, close the notification and focus an existing client posting `{ type: "remote_focus_conv", conv_id }` (or `remote_focus_latest` if absent), or open `./?conv=<encodeURIComponent(conv_id)>`.
   - Bump `CACHE` version cleanly so updated `sw.js` activates reliably.
2. **Same-Device Auto-Dismiss on Read & App Icon Badging (`remote-chat.ts`, `broker.ts`, `ui-shell.ts`, `notifications.ts`):**
   - Add a small focused helper module (e.g., `notifications.ts`) encapsulating:
     - `dismissConversationNotifications(convId)`: calls `navigator.serviceWorker.ready` → `reg.getNotifications({ tag: "ws-conv:" + convId })` → `n.close()` (gracefully no-op when SW or Notifications API is unavailable).
     - `syncAppBadge(totalUnread)`: calls `navigator.setAppBadge(totalUnread)` / `navigator.clearAppBadge()` with feature detection.
     - `syncAllReadNotifications(conversations)`: sweeps stale OS notifications for any conversation with `unread === 0` on visibility/focus/reconnect.
   - Hook into `markConversationRead`, unread count changes, `visibilitychange` / `focus`, `?conv=<id>` startup routing, and `remote_focus_conv` SW messages.
3. **PWA Push Privacy Settings & Per-Room Push Mute Sync (`types.ts`, `storage.ts`, `adapters.ts`, `broker.ts`, `ui-chat.ts`, `ui-modals.ts`, `ui-shell.ts`, `ui-strings.ts`):**
   - Persist optional `push_muted?: boolean` on `ConversationRecord` (keeping IndexedDB version `1`) and per-device `preview_mode` (`"full"` default | `"sender_only"` | `"generic"`).
   - Add a clear per-room push mute toggle in the conversation header/actions (separate from forwarding mute, with visual muted bell indicator) and a push preview mode selector in Remote PWA Settings.
   - Sync `push_prefs_upsert` to every connected host on connect/reconnect and immediately whenever `preview_mode` or any room's `push_muted` changes.
   - Populate all new labels, tooltips, and privacy mode descriptions across all 11 locales in `ui-strings.ts`.
4. **Verification:**
   - Frontend unit/DOM tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering: SW `push` & `notificationclick` payload parsing/tagging/deep-linking (for `full`, `sender_only`, `generic`, and malformed fallback), `dismissConversationNotifications` on `markConversationRead` & focus, `setAppBadge` / `clearAppBadge` transitions, `?conv=` and `remote_focus_conv` routing, per-room `push_muted` + `preview_mode` persistence (IndexedDB v1) and `push_prefs_upsert` emission on connect & toggle, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.

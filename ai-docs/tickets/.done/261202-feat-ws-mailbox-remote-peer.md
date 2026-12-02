---
title: "데몬 ws/mailbox 원격 가상 피어(id:remote-*) · Type 3 아웃박스/중복제거 · 수신 영수증"
parent: 261201-epic-ws-companion-remote
related:
  261202-feat-ws-remote-relay-v1: sibling independent relay protocol ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a0a8e0d5c0619e8e
sage-review-completeness-reviewed: a0a8e0d5c0619e8e
completed: 2026-12-02
---

# Daemon `ws/mailbox` Remote Virtual Peer (`id:remote-*`), Type 3 Outbox/Dedupe & Receipts

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) routes every remote 1:1 DM and client-brokered group room through Werkschaft's internal `ws/mailbox`. Sessions receive curated remote messages in their mailbox and reply explicitly via `mailbox.send(to: "id:remote-<conv-token>")`, keeping internal tool logs and whiteboard chatter separate from curated human-facing replies.

Codebase investigation against `develop` established four structural gaps that this ticket resolves cleanly before the E2E transport bridge (`261202-feat-ws-remote-bridge-engine`) wires in:
1. `internal/wsmailbox/address.go` currently accepts only 1–36 lowercase ASCII letters after `id:` (`^[a-z]{1,36}$`), rejecting `id:remote-<token>` (hyphen/digits).
2. `wsmailbox` has no virtual-peer sink registry or remote outbox implementation (`QueueHold` callbacks run under the store lock and must not read mail, `agents-plugin-tool/internal/wsmailbox/queue_holds.go#L5-L12`), so outbound replies require a **Type 3 durable SQLite outbox** committed outside the mailbox mutex with ACK-based deletion and `event_id` deduplication.
3. Unknown `id:` senders default to `relation: peer` (peer lead authority) in `agents-plugin-tool/internal/wsagent/agent_delivery.go#L112-L123`; inbound remote mail must carry distinct sanitized daemon-authored provenance notes (`1:1 DM` vs `group room` with silence-allowed rule).
4. Current code wakes mailbox waiters through `wswake.Mailbox` (`agents-plugin-tool/internal/wswake/wake.go#L24-L27`) and parked-mail watches (`agents-plugin-tool/internal/mcp/lead_mail_parked.go#L20-L24`), but session eligibility, manual-poll CLI receipts (`delivered_to_mailbox` → `consumed_by_cli`), and 1:1 turn-end status nudges (`turn_ended_no_reply` at `runner_events.go` `endTurn`) are not yet implemented.

## Decisions

- **Virtual peer address grammar & T0 gating (owner decisions `(1553)=c`, `(1563)=a`):**
  - Extend `internal/wsmailbox/address.go` to parse `id:remote-<token>` (`[a-z0-9]{8,24}`, total handle length ≤ 34 chars, single hyphen after `remote`) as a typed `RemotePeer` address, supporting both scalar `mailbox.send` and fan-out (`to[]`, `cc`, `bcc`) through the common delivery seam.
  - **Concrete T0 gate (no `/mcp` hello or manifest schema change):** Only the daemon mints `id:remote-*` handles, and only while an active binding exists; `mailbox.send` rejects any `id:remote-*` destination that is absent from or revoked in the daemon's live `remote_peers` registry. Existing local `id:<1-36 letters>` and `name@scope` validation and unconfigured daemons behave identically (strict T0).
  - Rejected: overloading named `name@scope` addresses; adding a cross-version feature field to `/mcp` hello; routing via `wsinbox` + `wslive` SSE HTML (`261118` legacy approach).
- **Per-(client, conversation, session) handle isolation & group-room fan-out dedupe (owner decision `(1563)=a`):**
  - Map `(client_id, conv_id, session_reply_id) <-> id:remote-<token>` in `remote_peers`. A single local session participating simultaneously in a 1:1 DM and multiple group rooms receives distinct `id:remote-<token>` reply handles so `mailbox.send` replies never mix conversations.
  - Key `inbound_dedupe` on **`UNIQUE(client_id, conv_id, event_id, session_reply_id)`** so a client-brokered group-room message carrying one `event_id` fanned out to two sessions on the same PC admits to both sessions, while retrying the same `(client_id, conv_id, event_id, session_reply_id)` is an idempotent no-op across restarts.
  - Rejected: `UNIQUE(client_id, event_id)` (would silently drop group-room fan-out to the second session on the same PC).
- **Sanitized daemon-authored provenance notes (owner decisions `(1553)=c`, `(1556)=a`, `(1563)=a`):**
  - Never let inbound remote mail inherit `relation: peer` lead authority or Companion Brain advisory notes.
  - Sanitize all client-supplied fields before interpolation: strip control characters (`\r`, `\n`, `\t`), escape `[` and `]` (or quote via `strconv.Quote`), and cap lengths (`title ≤ 80`, `sender ≤ 64`, `members ≤ 256` runes) so untrusted remote/cross-PC strings cannot forge a `[ws note: ...]` header.
  - **1:1 DM:** `[ws note: message from paired remote owner (1:1 remote chat). Reply with mailbox.send(to: "id:remote-<token>"). Ordinary assistant replies and whiteboard updates are not delivered there.]`
  - **Group room:** `[ws note: group room <quoted-title> (members: <sanitized-members>). Sender: <quoted-sender>. Reply to the room with mailbox.send(to: "id:remote-<token>"). Ordinary assistant replies and whiteboard updates are not posted to the room. You may choose not to reply — staying silent is completely fine if you have nothing new to add.]`
- **Strict explicit reply + multi-mail-safe 1:1 turn-end nudge (owner decision `(1556)=a`):**
  - Ordinary assistant text and whiteboard updates never route to remote clients.
  - Track a per-session active-turn set of `1:1 DM` remote handles starting at **model turn submission** (when a steer injection is accepted into the active turn, or when held/wake mail is submitted as input to a new turn — NOT on initial mailbox delivery, so mail queued behind a running non-steerable turn never triggers a false nudge on the earlier turn). When `endTurn` fires, emit one neutral `turn_ended_no_reply` outbox row (`kind: "turn_status"`) for each `1:1 DM` handle in that set that received zero `mailbox.send` calls during that turn, then clear the set. Group-room handles are never added to this set and emit no silence warning.
- **Unified binding model, session eligibility & manual-poll receipts (owner decisions `(1559)=a`, `(1561)=a`, `(1564)=a`):**
  - Represent bindings with one canonical enum `BindingMode`: `'unbound' | 'local_only' | 'remote_bound'` in `remote_bindings(session_reply_id PRIMARY KEY, mode TEXT NOT NULL CHECK(mode IN ('unbound','local_only','remote_bound')), updated_at TEXT NOT NULL)` (absence of a row equals `'unbound'`).
  - Admission checks & reserved `local-drawer` namespace: `"local-drawer"` is reserved exclusively for the localhost desktop drawer (paired-device `client_id`s use a distinct prefix such as `dev-<random>` and can never take `"local-drawer"`); `"local-drawer"` requires `mode IN ('local_only', 'remote_bound')`, while any remote paired device requires `mode == 'remote_bound'`.
  - Classify local sessions into `auto-wake` (`hosted-lead`, `companion-brain`, `daemon-worker`, parked workers) and `manual-poll` (`external-cli`), rejecting ineligible/hidden/stopped sessions visibly with typed error codes (`session_not_bound`, `session_stopped`, `session_ineligible`).
  - For `manual-poll` sessions, enqueue `delivered_to_mailbox` on admission and emit `consumed_by_cli` (payload carrying `event_id`, `handle`, and `session_reply_id`) into `outbound_outbox` when the session claims that envelope via `mailbox.recv`.
- **Type 3 SQLite sidecar store & single outbox event pipeline (`ai-docs/manuals/performance.md`):**
  - Keep all remote peer registrations, bindings, inbound dedupe records, and outbound outbox rows in an isolated Type 3 SQLite sidecar under `internal/wsremote/` (`modernc.org/sqlite`, single held connection, WAL mode, delta writes only).
  - Route ALL outbound remote events (`reply`, `receipt`, `turn_status`, `system_notice`) through `outbound_outbox` and `OutboxConsumer` — no separate `ReceiptObserver` interface.
  - Release the `wsmailbox` mutex before committing outbox rows to the sidecar and signaling the asynchronous consumer channel.
  - Bound un-ACKed outbox growth at `2,000` pending rows per `client_id` (evicting oldest with a `gap` marker when exceeded) and sweep ACKed rows older than `24h` during write maintenance so an unconfigured/offline consumer cannot grow SQLite unboundedly.
  - Rejected: `internal/wsremotemail/` (downstream `261202-feat-ws-remote-bridge-engine` targets `internal/wsremote/`); separate `ReceiptObserver` interface (redundant with `OutboxConsumer`); holding the `wsmailbox` mutex across sidecar SQLite writes.
- **T0 release compatibility (`ai-docs/manuals/release-compatibility.md`):** Existing `wsmailbox` store/history/inbox/registry/manifest schemas gain zero new fields; rollback to an older daemon preserves local mailbox operation and reopening the new daemon recovers pending outbox and dedupe state from the sidecar.

## Constraints

- Manuals to read and follow before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md` (T0 proof & compatibility test coverage)
  - `ai-docs/manuals/performance.md` (Type 3 SQLite storage, held handle, zero file I/O on read/hot paths, no I/O under mailbox lock)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, no `time.Sleep` polling)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Do not modify `ws/mailbox.send` external MCP argument names or break existing `id:<1-36 letters>` and `name@scope` validation tests.
- Remote inbound messages must never trigger slash commands, whiteboard mutations, local file references, or tool/permission approvals directly; they enter strictly as authenticated `ws/mailbox` messages.
- Do not open any new HTTP/WebSocket listeners in this ticket. Export exactly three bridge-facing Go interfaces in `internal/wsremote/`: `BindingManager`, `RemoteIngress`, and `OutboxConsumer` (plus lightweight internal hook interfaces owned by `internal/wsremote/` for `mcp`/`wsagent` wiring without import cycles).

## Prior Decisions

- c0e0816 (2026-09-13, commit): "from:/reply-to: stamping and the piggyback badge are both gated by caller==owner" — bearing: supports
- f3f8ed0 (2026-12-02, commit): "Absorbed 261118-feat-ws-remote-chat-bridge security, T0, and dedupe invariants into the epic and new child tickets" — bearing: supports
- 261202-feat-ws-remote-bridge-engine (2026-12-02, Decisions): "Drains 261202-feat-ws-mailbox-remote-peer outbox rows ... and calls AckOutbox only upon relay/device acknowledgement" — bearing: constrains
- 261112-feat-ws-mailbox-undelivered-notice (2026-11-13, commit): "Persist successful markers and leave failed destinations eligible for retry" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmailbox/address.go, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/agent_delivery.go, agents-plugin-tool/internal/wsagent/runner_events.go, agents-plugin-tool/internal/wsremote/ |
| scope.surface | cross-module | The phase spans wsmailbox, mcp, wsagent, and a new internal/wsremote package; no external public package is named. |
| scope.new_public_symbol | yes | BindingManager, RemoteIngress, and OutboxConsumer are exported Go interfaces in internal/wsremote/; searches returned no existing definitions. |
| scope.new_type_contract | yes | The phase names BindingManager, RemoteIngress, OutboxConsumer, AckOutbox, and the remote_bindings, remote_peers, inbound_dedupe, and outbound_outbox tables. |
| scope.test_surface | new-files | Remote tests are required under internal/wsremote/; existing coverage is in wsmailbox/address_test.go, wsagent/*_test.go, and mcp/mailbox_*_test.go. |
| complexity.reuse_points | confirmed | The phase reuses the common mailbox.send seam, existing fan-out path, wswake.Mailbox, QueueHold/ClaimQueue, and runner_events.go endTurn. |
| complexity.side_effect_risk | high | It adds durable SQLite outbox/dedupe state, asynchronous wake and ACK deletion, and session turn receipts. |
| risk.correctness | high | Address isolation, per-target fan-out event dedupe, ACK-only deletion, provenance sanitization, and multi-mail turn-end behavior must remain exact across restart paths. |
| risk.fit | moderate | The work spans existing wsmailbox, mcp, and wsagent packages plus a new internal/wsremote package (hook interfaces owned by wsremote prevent wsagent import cycles). |
| risk.test | high | The ticket requires race/integration tests across wsmailbox, wsremote, wsagent, and mcp, SQLite reopen/restart coverage, group fan-out dedupe cases, and GOOS=windows go vet. |
| risk.security_or_contract | high | Remote inbound is authenticated, provenance-sanitized, and gated on live registered handles while existing mailbox arguments, local address validation, and T0 compatibility remain unchanged. |

## Phases

### Phase 1: `id:remote-*` mailbox grammar, Type 3 SQLite sidecar (bindings/peers/dedupe/outbox), sanitized provenance injection, wake/receipts, and turn-end status nudge

1. **Address grammar & delivery seam (`internal/wsmailbox/` & `internal/mcp/`):**
   - Extend `internal/wsmailbox/address.go` to parse and distinguish `id:remote-<token>` (`[a-z0-9]{8,24}`) while preserving all existing local `id:` and `name@scope` rules and rejections.
   - Add a daemon-internal remote sink hook on the common `mailbox.send` delivery seam (covering scalar and fan-out sends) that validates registered, non-revoked `id:remote-<token>` handles, rejects unknown/revoked remote handles with a clear error (keeping unconfigured daemons strict T0), records normal sent history, releases the `wsmailbox` mutex, commits the outbox row to the Type 3 SQLite sidecar, and signals the async `OutboxConsumer` channel.
   - Ensure `mailbox.lookup_peers` and `agents-plugin-tool/internal/wsagent/agent_delivery.go` classify `id:remote-*` explicitly as remote owner/room peers (never `relation: peer` lead authority and never requiring a fake session key).

2. **Isolated Type 3 SQLite sidecar & interfaces (`internal/wsremote/`):**
   - Schema & store (`modernc.org/sqlite`, single held connection, WAL mode):
     - `remote_bindings(session_reply_id PRIMARY KEY, mode TEXT NOT NULL CHECK(mode IN ('unbound','local_only','remote_bound')), updated_at TEXT NOT NULL)`.
     - `remote_peers(handle PRIMARY KEY, client_id, conv_id, conv_kind, room_title, session_reply_id, created_at, revoked_at)` with unique active index on `(client_id, conv_id, session_reply_id)`.
     - `inbound_dedupe(client_id, conv_id, event_id, session_reply_id, status, created_at)` with `UNIQUE(client_id, conv_id, event_id, session_reply_id)`.
     - `outbound_outbox(seq INTEGER PRIMARY KEY AUTOINCREMENT, event_id, client_id, conv_id, handle, kind, payload_json, created_at, acked_at)` (`kind`: `reply | receipt | turn_status | system_notice`), capped at `2,000` un-ACKed rows per `client_id` (evicting oldest with a `gap` marker) and sweeping ACKed rows older than `24h`.
   - Export clean Go interfaces for `261202-feat-ws-remote-bridge-engine`:
     - `BindingManager`: `SetBinding(sessionReplyID string, mode BindingMode) error`, `GetBinding(sessionReplyID string) (BindingMode, error)`, `ListBindings() ([]BindingRecord, error)`.
     - `RemoteIngress`: `AdmitInbound(ctx context.Context, req InboundRequest) (AdmitResult, error)`.
     - `OutboxConsumer`: `SubscribeOutbox() <-chan struct{}`, `ListPendingOutbox(clientID string, limit int) ([]OutboxRow, error)`, `AckOutbox(seq int64) error`.
   - Define lightweight hook interfaces owned by `internal/wsremote/` for `mcp` (`claimMail` receipt hook) and `wsagent` (`endTurn` tracker hook) to avoid circular imports.

3. **Inbound admission, sanitized provenance, eligibility, receipts, and turn-end nudge:**
   - Implement `AdmitInbound`: enforces `BindingMode` (reserved `"local-drawer"` `client_id` requires `local_only|remote_bound`; paired devices must never use `"local-drawer"` and require `remote_bound`) and live session eligibility (`auto-wake` vs `manual-poll`, returning typed `session_not_bound`, `session_stopped`, `session_ineligible`), checks `inbound_dedupe` on `(client_id, conv_id, event_id, session_reply_id)` (idempotent return on replay), resolves/registers the virtual handle, formats sanitized DM or Group provenance note (control-char stripped, bracket-escaped/quoted, length-capped), enqueues into the target's reply-ID queue, signals `wswake.Mailbox`, and writes `delivered_to_mailbox` (carrying `event_id`, `handle`, `session_reply_id`) to `outbound_outbox`.
   - Hook `mailbox.recv` / `claimMail` so when a `manual-poll` session claims a remote-origin envelope, the daemon writes a `consumed_by_cli` receipt (carrying `event_id`, `handle`, `session_reply_id`) to `outbound_outbox`.
   - Hook hosted/worker model-input submission (steer-accepted or held/wake turn submission, NOT raw mailbox arrival) and `runner_events.go` `endTurn` to track per-session active-turn `1:1 DM` remote handles and emit one `turn_ended_no_reply` (`kind: "turn_status"`) outbox row per unanswered `1:1 DM` handle on `endTurn` (clearing the set after; never tracking or nudging `group` rooms).
   - Route system refusal notices (e.g., session closed/wake refused) for remote handles back into `outbound_outbox` as `system_notice`.

4. **Verification expectations:**
   - Unit & integration tests (`go test -race ./internal/wsmailbox/... ./internal/wsremote/... ./internal/wsagent/... ./internal/mcp/...`):
     - `id:remote-<token>` valid/invalid grammar tests (scalar + fan-out + rejection of malformed/unregistered/revoked handles + unchanged local `id:` validation).
     - Dedupe & group fan-out: one `event_id` fanned out to two different local sessions on the same PC admits both (2 deliveries), while retrying either `(client_id, conv_id, event_id, session_reply_id)` across store reopen produces zero duplicate enqueues or wakes.
     - Provenance & sanitization verification: `1:1 DM` vs `group` room provenance notes stamped accurately; embedded `]` and newline injection payloads in `<title>`/`<sender>`/`<members>` are escaped/stripped; `agent_delivery` never assigns `relation: peer` lead authority to `id:remote-*`.
     - Auto-wake hosted/worker round-trip: inbound admit → `mailbox.send(to: "id:remote-...")` → outbox row persisted across SQLite reopen → cleared only on `AckOutbox`; un-ACKed cap eviction emits `gap` marker.
     - Multi-mail & non-steerable turn-end nudge: turn receiving two `1:1 DM` handles that replies to one emits `turn_ended_no_reply` only for the unanswered handle; a `1:1 DM` arriving during a non-steerable active turn (held for the next turn) does NOT trigger a false `turn_ended_no_reply` on the in-progress turn; group room turn ending silently emits no nudge.
     - Manual-poll CLI flow: admit emits `delivered_to_mailbox` and explicit `mailbox.recv` emits `consumed_by_cli` with matching `event_id`, `handle`, and `session_reply_id`.
     - Binding mode & T0 check: `local_only` admits `local-drawer` and rejects remote clients; existing `internal/wsmailbox`, `internal/wsagent`, and `internal/mcp` mailbox tests pass without regression when no remote bindings are active.
   - `GOOS=windows go vet ./...` passes cleanly.


### Result (e393acb34) - 2026-12-02

Implemented in `fb0b81d54`, `118ac2f5a`, and `e393acb34`; the lite-review corrections are in `447f553a0`.

- Added typed remote addresses and a daemon-owned Type 3 SQLite sidecar for bindings, isolated conversation handles, durable per-target admission dedupe, and the unified reply/receipt/status/notice outbox. Scalar and fan-out delivery share ownership/revocation validation; existing local arguments and address grammar remain unchanged.
- Wired the same immutable remote facade into connection MCP servers, the separate CLI server, LeadMailbox, and runner hooks. Admission classifies hosted leads, Brain, resident/parked workers, and external CLI sessions from memory. Hidden/body/stopped sessions fail closed. Refusal notices return through the outbox.
- Preserved model-submission semantics: confirmed steering and successful held/wake submission establish the active DM set; queued/refused input does not. Groups remain silent. Durable attribution is staged by generated input ID in the isolated sidecar before the existing atomic consumption of Mail/Reports, avoiding changes to legacy records or parsing mixed prompt text. Successful central turn settlement emits unanswered-DM status before successor work.
- Open/close and startup-error cleanup run under the daemon singleton. Startup restores exact trusted envelope attribution for both prepared and completed admissions before the runner can claim mail.

Implementation decisions:

- The canonical dedupe record stays in SQLite. The mailbox transaction atomically enqueues the target envelope and a temporary senderless witness in the existing queue map, at `!remote-admission:<delivery-key>`. Retrying prepared admission checks that witness inside the same mailbox transaction, including after claim, bounded-history eviction, ring rotation, and reopen. Finalization removes it only after sidecar delivery/receipt commit. All sidecar callbacks run after mailbox unlock.
- A fresh admission hard-wakes once before sidecar completion; witnessed replay does not hard-wake. Startup watchers inspect restored queues. A claim racing prepared admission is recorded and produces ordered delivered/consumed receipts once. This covers daemon-crash recovery within the existing mailbox ring's durability model; its unsynced power-loss boundary is unchanged.
- The cap's gap marker uses the permitted `system_notice` kind with `status=gap`; the 2,000-row bound includes markers. ACKed rows expire on subsequent write maintenance after 24 hours.
- Sent history and the remote outbox are independent commits in the required order. An outbox failure can leave sent history while returning a send error. Claim-hook failures are logged after the committed claim; the already-claimed batch still returns.
- Necessary composition extended into `cmd/ws-mcp/`, central `wsagent/spawn.go` settlement, and the existing dashboard startup-failure cleanup hook. The three bridge-facing interfaces remain exactly `BindingManager`, `RemoteIngress`, and `OutboxConsumer`; attribution/recovery methods are lightweight internal hooks or concrete store methods.

Independent lite review found no Critical and two Important issues. Both were fixed once in `447f553a0`: remote senders are skipped by local unread-mail deadline/notice maintenance, and prepared admissions seed trusted attribution before runner startup. Regressions cover all mailbox scopes, ordinary local notices, real mailbox/sidecar reopen with a committed target and prepared admission, claim before Reconcile, exact-text forgery rejection, and repeated reconciliation without duplicate queue entries, status, receipts, or hard wakes. The one-pass lite policy required no re-review; no finding remains unresolved.

Verification (commands run from `agents-plugin-tool`; complete outputs read):

- The required `go test -race -count=1 -timeout 45m ./internal/wsmailbox/... ./internal/wsremote/... ./internal/wsagent/... ./internal/mcp/...` ran to completion in 27m1.6s. Mailbox and sidecar passed (16.100s/20.549s). The command exited 1: wsagent hit `TestEphemeralPoolShutdownJoinsRecoveryAndWaiter`; MCP hit missing generated package assets and the two unrelated ticket-tool tests below. No mailbox/remote feature test failed.
- `python3 scripts/generate-package-assets.py` and `--check` passed after diagnosing the missing-asset setup error. The focused MCP race rerun covering mailbox/remote and every failing asset-dependent catalog family passed (36.224s).
- `go test -race -count=1 -timeout 45m -skip '^TestEphemeralPoolShutdownJoinsRecoveryAndWaiter$' ./internal/wsagent/...` passed (390.304s) before the review fixes.
- Final `go test -race -count=1 -timeout 45m ./internal/wsmailbox/... ./internal/wsremote/...` passed (11.722s/22.651s).
- Final `go test -race -count=1 -timeout 45m -run 'Test(Mailbox|Remote|DurableRemoteInput|FormatMailBatch|SystemMailRoundTrip|MailRelationTag)' ./internal/wsagent/... ./internal/mcp/... ./cmd/ws-mcp` passed (6.657s/44.211s/27.869s).
- Final `GOOS=windows go vet ./...` passed with no output (30.1s). Leaf builds, focused startup/settlement/CLI races, and the testwait guard passed; the review-fix build and guard also passed. `git diff --check` was clean.

Baseline exceptions accepted by the lead:

- `TestEphemeralPoolShutdownJoinsRecoveryAndWaiter` is pre-existing on base `255d951a1`, fixed on develop in `1b4be32f6`. The lead explicitly directed the single-test exclusion and will verify the full package after merge.
- `TestLiveCloseLeavesLeaseAcquiredAfterGuardRead` and `TestListedToolSchemasFitByteCap` (`tickets.close` 1508 B and `tickets.move` 1466 B exceeding 1450 B) are untouched, unrelated failures on the same base. The lead explicitly directed focused MCP/catalog verification after asset generation instead of repeating the 27-minute suite. No unrelated ticket-tool or pool files were edited.
- Accordingly, the full required command is recorded as failed with these baseline/setup exceptions; the subsequent affected checks above are passing evidence for their stated scopes.

T0 evidence: legacy Envelope/StoreFile (`wsmailbox/store.go:90-113`) and ReplyStore (`replyid.go:111-117`) retain their existing fields; the existing generic queue-map export/reconciliation preserves the temporary witness. Older daemons do not open `remote-mailbox.sqlite` (`wsremote/store.go:19,52-65`), so rollback continues local operation. New reopen restores bindings, peers, dedupe, pending outbox, and attribution from that isolated file (`store.go:98-103,111-132`; `durable_inputs.go:17-34`). No hello, manifest, MCP argument, legacy history, registry, or runner-record schema changed. Rotation/reopen and simulated legacy whole-map rewrite tests passed; historical released binaries were not executed.

Performance evidence is structural and counter-based: one held SQLite connection, memory-only eligibility/registry/outbox/delivery snapshots (including tests with the connection disabled), no SQLite work under the mailbox mutex, and delta writes. A native Windows antivirus syscall/latency trace was unavailable; no Windows performance measurement is claimed. Crash-boundary regressions use fault injection and real persistent stores with reopen rather than an OS-kill/power-loss test.

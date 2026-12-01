---
title: "Werkschaft Companion Remote — 모바일 PWA 및 E2E 원격 대화 브리지"
related:
  261118-feat-ws-remote-chat-bridge: phase-1 outbound remote conversation & file-push foundation
  261112-research-ws-daemon-extension-protocol-chat-adapter: phase-2 ws-ext/v1 external persistent transport alignment
---

# Werkschaft Companion Remote — Mobile PWA & E2E Remote Conversation Bridge

## Scope

Provide a dedicated remote conversation interface for driving live Werkschaft lead sessions away from the desk, split cleanly from remote physical workspace access per owner decision `(134)=a` (2026-12-01):

- Official-site-hosted **Mobile PWA** (installable Web App Manifest + Service Worker + Web Push across iOS 16.4+ and Android without App Store / Apple developer gate).
- Zero-Knowledge end-to-end encrypted (`QR` + master-password) text conversation streaming and explicit file push.
- Daemon-initiated outbound-only bridge reusing `261118-feat-ws-remote-chat-bridge` security/intake foundations and aligning transport with `261112-research-ws-daemon-extension-protocol-chat-adapter` Phase 2 (`ws-ext/v1` over external persistent WebSocket/HTTP).

## Non-Scope

- Remote physical workspace execution, remote file exploration, or SSH PTY access (owned by `261201-epic-ws-ssh-remote-workspace` per `(134)=a`).
- Commercialization, billing, accounts, or paid subscriptions in Phase 1 (personal and self-hostable deployment comes first; any optional hosted relay tier is deferred).
- Exposing full dashboard surfaces (whiteboard, file explorer, terminals, merge/release controls, or tool/permission approvals) inside the mobile client.
- Opening any new inbound HTTP/WebSocket listener on the dashboard daemon or sharing browser-local, LAN, hosted-MCP, or provider-auth privileges with the remote bridge.
- App Store / Google Play native wrapper distribution in Phase 1 (deferred to an optional later phase only if background push or OS UX limits warrant it).

## Child Tickets

- Existing reference (`todo/`): `261118-feat-ws-remote-chat-bridge` — outbound remote chat bridge & typed `wslive` cursor foundation (to be reconciled once `(132)` / `(1549)` transport settles).
- Existing reference (`todo/`): `261112-research-ws-daemon-extension-protocol-chat-adapter` — Phase 2 `ws-ext/v1` external persistent WebSocket/HTTP adapter transport specification.
- Planned: Network & relay architecture research/decision resolving `(132)` / `261118` `(1549)` and mobile Web Push gateway design.
- Planned: Zero-Knowledge E2E pairing & cryptography specification (`QR` provisioning payload + master-password KDF / X25519 key agreement + encrypted file-push attachment envelope).
- Planned: Mobile PWA client hosted on the official Werkschaft site (installable PWA manifest, Service Worker + Web Push receiver, conversation stream + explicit file-push UI, multi-PC / enrolled-lead switcher; evaluate mounting as a reusable component across mobile full-page and desktop top-right drawer).
- Planned: Daemon outbound bridge (`261118` update) aligned with `261112` Phase 2 external `ws-ext/v1` transport.

## Cross-Child Decisions

- **Separate track (`(134)=a`, 2026-12-01):** Companion Remote and SSH Remote (`261201-epic-ws-ssh-remote-workspace`) stay separate epics and independent implementation tracks.
- **Mobile PWA first (owner confirmed 2026-12-01):** Build and distribute our own **Mobile PWA** from the official Werkschaft site, leveraging iOS 16.4+ and Android installed-PWA Web Push support without an App Store gate; keep native wrapping optional for a later phase if background push or OS UX constraints require it.
- **Defer network/relay choice to next-session research (`(132)=d`, 2026-12-01):** Defer locking the network/relay topology until dedicated comparative research evaluates stateless E2E ciphertext relay vs personal tunnel vs Matrix vs Web Push gateway / NAT-traversal trade-offs.
- **No Phase 1 commercialization:** Keep Phase 1 personal and self-hostable; leave billing or optional hosted relay tiers out of scope until core flows stabilize.
- **Preserve `261118-feat-ws-remote-chat-bridge` security & runtime invariants:**
  - **Outbound-only daemon connection:** The daemon connects outward only; zero new daemon HTTP listeners and zero reuse of dashboard HTTP/auth privileges.
  - **Constrained inbound admission:** Inbound remote messages enter via internal admission + `wsinbox` behind a locally enrolled, live-eligible lead mapping; remote text never executes slash commands, board mutations, local file references, or tool approvals, and arrives with a daemon-authored remote-provenance notice so the lead answers in chat.
  - **Typed replay-safe outbound stream:** Outbound replies read typed turn/reply data (`agents-plugin-tool/internal/wslive/ring.go`, `agents-plugin-tool/internal/wslive/state.go`) with durable replay-safe cursors and stable event IDs — never rendered SSE HTML.
  - **Neutral lock-screen / push copy:** Relay-visible metadata and Web Push payloads stay neutral (no session labels, board titles, tool arguments, or attachment filenames).
  - **Conversation-only + explicit file push:** The mobile client exposes chat and explicit file push only; whiteboard and dashboard panes remain desktop-only.
  - **T0 compatibility (`ai-docs/manuals/release-compatibility.md` & `ai-docs/manuals/performance.md`):** Disabled-by-default capability backed by an isolated bridge-owned sidecar store; existing inbox, registry, tracker, and manifest schemas remain untouched.
- **External transport alignment (`261112` Phase 2):** Align external persistent adapter connectivity with `ws-ext/v1` JSON-RPC 2.0 over external WebSocket/HTTP rather than inventing an incompatible side protocol.

## Candidate Architecture Ideas (Next-Session Exploration, Non-Binding)

Owner architectural direction captured during `(132)=d` triage (`2026-12-01`) for evaluation in next session's research/design pass (not yet finalized as cross-child invariants):

1. **Reusable Mobile PWA component across PC and Mobile:**
   - Build the Mobile PWA UI as a **reusable component** so that on **Mobile** it runs as the standalone full-page PWA (installed from the official Werkschaft website), while on **PC (`ws dashboard`)** the exact same component mounts inside a **top-right drawer panel**.
2. **Local Companion ↔ Embedded PWA Remote-Session Mailbox Relay:**
   - Because the PWA component is embedded inside the local PC dashboard, the **local Companion** can connect to it and **relay mailbox messages for remote sessions** as well, bridging local companion workflows with remote sessions through one shared surface (subject to `261118` admission, trust-boundary, and provenance constraints).

## Open Decision Queue

- (132) architecture (deferred per `(132)=d` pending next-session research): Network and relay topology for Companion Remote (linked to `261118` `(1549)`): compare stateless E2E ciphertext relay (Cloudflare Workers / self-hosted VPS), Cloudflare Tunnel direct, Matrix Olm/Megolm, and Tailscale / NAT-traversal or WebRTC-assisted transports, alongside mobile Web Push delivery gateway implications and the reusable embedded-PWA + local Companion mailbox-relay topology above.

## Completion Criteria

- Done: Child tickets for `(132)` network/relay decision, E2E pairing/crypto spec, Mobile PWA client, and daemon `ws-ext/v1` outbound bridge are completed and closed in `.done/`.
- Dropped: Owner retires the Companion Remote / Mobile PWA initiative in favor of another remote access model.
- Deferred: Commercial hosted-relay subscriptions, optional native mobile wrapper apps, and non-chat dashboard surfaces on mobile.

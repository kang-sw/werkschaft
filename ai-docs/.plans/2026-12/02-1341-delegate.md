# Whiteboard in-board causality audit and refresh

Implement approved wb-item-refresh-curator on impl/develop/wb-board-audit-refresh.

- Add a memory-only, per-session deduplicated board audit controller and POST /s/<rid>/board/audit; snapshot BoardDB memory, run small EphemeralPool whiteboard-audit role, validate strict JSON, notify lead only for actionable proposals, invalidate on board mutation, hydrate and push SSE transitions.
- Match approved Option A mockup: expanding topbar pill, read-only proposal popover, per-topic refresh left of pencil, client elapsed timer, responsive toolbar fit and all 11 locales.
- Compatibility T0: additive HTTP/SSE/UI only, no stored schema changes. Live audit state is ephemeral RAM; audit trigger, snapshot and state reads add zero file operations. Existing pool/mail logging retains its own storage behavior.
- Read path-matched manuals before editing. Keep prompt board-only and lead as sole writer.
- Verify local JS/TS and pure Node tests; no local Go tests. Freeze tree during remote w5090 sync, generate assets with python3 and build frontend before targeted race tests, vet and build. No polling or sleep for remote job.
- Commit plan unchanged with implementation; report exact commits/checks/residuals. No branch switch, merge or push.

export const serveCSS = `
.rc-serve-side-group {
  background: var(--wb-surface-1);
  border-radius: 10px;
  padding: 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.rc-serve-side-group + .rc-serve-side-group {
  margin-top: 8px;
}

.rc-serve-side-title {
  font-size: 11px;
  font-weight: 800;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--wb-muted-fg);
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.rc-switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 8px;
  background: var(--wb-surface-2);
}

.rc-switch-meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rc-switch-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 700;
  color: var(--wb-fg);
}

.rc-switch-sub {
  font-size: 10px;
  font-family: var(--wb-mono);
  color: var(--wb-muted-fg);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Custom Material tonal toggle switch */
.rc-switch {
  position: relative;
  width: 34px;
  height: 20px;
  border-radius: 999px;
  background: var(--wb-surface-4);
  flex: none;
  transition: background 0.16s ease;
}

.rc-switch::after {
  content: "";
  position: absolute;
  top: 2px;
  left: 2px;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--wb-fg);
  transition: transform 0.16s ease, background 0.16s ease;
}

.rc-switch:checked {
  background: color-mix(in srgb, var(--wb-ok) 32%, var(--wb-surface-1));
}

.rc-switch:checked::after {
  transform: translateX(14px);
  background: var(--wb-ok);
}

.rc-device-row {
  padding: 8px;
  border-radius: 8px;
  background: var(--wb-surface-2);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.rc-device-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.rc-device-name {
  font-size: 12px;
  font-weight: 700;
  color: var(--wb-fg);
}

.rc-device-meta {
  font-size: 10.5px;
  color: var(--wb-muted-fg);
}

.rc-serve-header {
  padding-right: 48px;
}

.rc-chat-hd-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.rc-chat-hd-info {
  flex: 1;
  min-width: 0;
}

.rc-chat-title {
  margin: 0;
  font-size: 13.5px;
  font-weight: 800;
  color: var(--wb-fg);
  display: flex;
  align-items: center;
  gap: 6px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rc-chat-sub {
  font-size: 11px;
  color: var(--wb-muted-fg);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rc-chat-hd-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex: none;
}

.rc-member-bar {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
}

.rc-member-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 7px 2px 4px;
  border-radius: 999px;
  background: var(--wb-surface-2);
  font-size: 11px;
  font-weight: 600;
  color: var(--wb-fg);
}

.rc-member-remove {
  width: 15px;
  height: 15px;
  border-radius: 50%;
  display: inline-grid;
  place-items: center;
  color: var(--wb-muted-fg);
  font-size: 11px;
}

.rc-member-remove:hover {
  background: var(--wb-surface-4);
  color: var(--wb-fail);
}

/* Dismissible Retention Gap Inline Banner */
.rc-gap-banner {
  flex: none;
  margin: 10px 14px 0;
  padding: 9px 12px;
  border-radius: 10px;
  background: color-mix(in srgb, var(--wb-warn) 13%, var(--wb-surface-1));
  display: flex;
  align-items: flex-start;
  gap: 9px;
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--wb-fg);
}

.rc-gap-icon {
  color: var(--wb-warn);
  flex: none;
  margin-top: 1px;
}

.rc-gap-text {
  flex: 1;
  min-width: 0;
}

.rc-gap-text strong {
  color: var(--wb-warn);
  font-weight: 700;
}

.rc-gap-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex: none;
}

/* Message Timeline */
.rc-messages {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.rc-msg {
  max-width: 82%;
  display: flex;
  flex-direction: column;
  gap: 3px;
  align-self: flex-start;
}

.rc-msg.is-human {
  align-self: flex-end;
  align-items: flex-end;
}

.rc-msg.is-system {
  align-self: center;
  max-width: 90%;
}

.rc-msg-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10.5px;
  color: var(--wb-subtle-fg);
  padding: 0 4px;
  font-variant-numeric: tabular-nums;
}

.rc-msg-bubble {
  padding: 9px 13px;
  border-radius: 14px;
  border-top-left-radius: 4px;
  background: var(--wb-surface-1);
  color: var(--wb-fg);
  font-size: 12.5px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  box-shadow: var(--wb-shadow);
}

.rc-msg.is-human .rc-msg-bubble {
  border-top-left-radius: 14px;
  border-top-right-radius: 4px;
  background: color-mix(in srgb, var(--wb-primary) 18%, var(--wb-surface-1));
}

.rc-msg.is-system .rc-msg-bubble {
  border-radius: 999px;
  padding: 4px 11px;
  background: var(--wb-surface-2);
  color: var(--wb-muted-fg);
  font-size: 11px;
  box-shadow: none;
}

.rc-msg-receipt {
  font-size: 10px;
  color: var(--wb-muted-fg);
  padding: 0 4px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.rc-msg-receipt.pending {
  color: var(--wb-warn);
}

.rc-msg-receipt.ok {
  color: var(--wb-ok);
}

.rc-typing {
  align-self: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 11px;
  border-radius: 999px;
  background: var(--wb-surface-2);
  color: var(--wb-muted-fg);
  font-size: 11px;
}

/* Composer */
.rc-composer {
  flex: none;
  padding: 10px 14px 12px;
  background: var(--wb-bg);
}

.rc-composer-well {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  padding: 6px 6px 6px 12px;
  border-radius: 12px;
  background: var(--wb-surface-1);
  box-shadow: var(--wb-shadow);
}

.rc-composer-well:focus-within {
  box-shadow: var(--wb-shadow), inset 0 0 0 1.5px color-mix(in srgb, var(--wb-primary) 55%, transparent);
}

.rc-composer-input {
  flex: 1;
  border: 0;
  background: transparent;
  resize: none;
  min-height: 24px;
  max-height: 108px;
  padding: 4px 0;
  font-size: 13px;
  line-height: 1.45;
  color: var(--wb-fg);
}

.rc-composer-input:focus-visible {
  outline: none;
}

.rc-composer-input::placeholder {
  color: var(--wb-subtle-fg);
}

.rc-send-btn {
  width: 34px;
  height: 34px;
  border-radius: 9px;
  background: var(--wb-primary);
  color: var(--wb-primary-fg);
  display: inline-grid;
  place-items: center;
  flex: none;
  transition: filter 0.14s ease, opacity 0.14s ease;
}

.rc-send-btn:hover:not(:disabled) {
  filter: brightness(1.08);
}

/* Centered Empty State Onboarding Card (critical requirement) */
.rc-empty-wrap {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  overflow-y: auto;
}

.rc-empty-card {
  width: min(380px, 100%);
  padding: 26px 24px;
  border-radius: 16px;
  background: var(--wb-surface-1);
  box-shadow: var(--wb-shadow);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 12px;
}

.rc-empty-emblem {
  width: 48px;
  height: 48px;
  border-radius: 14px;
  background: color-mix(in srgb, var(--wb-primary) 14%, var(--wb-surface-2));
  color: var(--wb-primary);
  display: inline-grid;
  place-items: center;
}

.rc-empty-card h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 800;
  color: var(--wb-fg);
}

.rc-empty-card p {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--wb-muted-fg);
}

.rc-empty-actions {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin-top: 4px;
}

.rc-empty-actions .rc-pill-btn {
  width: 100%;
  padding: 9px 14px;
  border-radius: 10px;
}

.rc-empty-footnote {
  font-size: 11px;
  color: var(--wb-subtle-fg);
  margin-top: 2px;
}

/* ==========================================================================
   Serve Hub (Desktop Daemon capability only)
   ========================================================================== */

.rc-serve-header {
  flex: none;
  padding: 11px 16px;
  background: var(--wb-surface-1);
  box-shadow: inset 0 -1px 0 var(--wb-line);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.rc-serve-title-wrap {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.rc-serve-title-wrap h3 {
  margin: 0;
  font-size: 14px;
  font-weight: 800;
}

.rc-serve-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 14px 16px 20px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.rc-serve-card {
  background: var(--wb-surface-1);
  border-radius: 12px;
  padding: 14px 16px;
  box-shadow: var(--wb-shadow);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.rc-serve-card-hd {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rc-serve-card-hd h4 {
  margin: 0;
  font-size: 13px;
  font-weight: 800;
  color: var(--wb-fg);
}

.rc-qr-grid {
  display: grid;
  grid-template-columns: 152px minmax(0, 1fr);
  gap: 14px;
  align-items: start;
}

.rc-qr-box {
  background: #ffffff;
  padding: 8px;
  border-radius: 10px;
  display: grid;
  place-items: center;
  box-shadow: var(--wb-shadow);
}

.rc-qr-box svg {
  width: 136px;
  height: 136px;
  display: block;
}

.rc-qr-details {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.rc-qr-caption {
  font-size: 11.5px;
  color: var(--wb-muted-fg);
  line-height: 1.45;
}

.rc-url-well {
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--wb-well);
  font-family: var(--wb-mono);
  font-size: 10.5px;
  line-height: 1.45;
  color: var(--wb-fg);
  word-break: break-all;
  max-height: 66px;
  overflow-y: auto;
}

.rc-btn-row {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.rc-field-block {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding-top: 8px;
  box-shadow: inset 0 1px 0 var(--wb-line);
}

.rc-field-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11px;
  font-weight: 700;
  color: var(--wb-muted-fg);
}

.rc-input-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.rc-text-input {
  flex: 1;
  border: 0;
  border-radius: 8px;
  background: var(--wb-well);
  padding: 7px 10px;
  font-size: 11.5px;
  font-family: var(--wb-mono);
  color: var(--wb-fg);
}

.rc-text-input.sans {
  font-family: var(--wb-sans);
}

.rc-worker-meta {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.rc-worker-url-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  align-self: flex-start;
  padding: 5px 10px;
  border-radius: 8px;
  background: var(--wb-surface-2);
  font-family: var(--wb-mono);
  font-size: 11.5px;
  color: var(--wb-primary);
}

.rc-worker-steps {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-wrap: wrap;
  font-size: 10.5px;
  font-family: var(--wb-mono);
  color: var(--wb-muted-fg);
}

.rc-step-tag {
  padding: 2px 6px;
  border-radius: 5px;
  background: var(--wb-surface-2);
}

.rc-step-tag.done {
  color: var(--wb-ok);
  background: color-mix(in srgb, var(--wb-ok) 12%, var(--wb-surface-2));
}

.rc-probe-line {
  font-size: 11px;
  font-family: var(--wb-mono);
  color: var(--wb-muted-fg);
}


.rc-serve-main {display:flex;flex-direction:column;overflow:hidden;min-height:0;background:var(--wb-bg)}
.rc-serve-sidebar {display:flex;flex-direction:column;gap:8px}
.rc-serve-sidebar h3 {font-size:11px;font-weight:800;color:var(--wb-muted-fg)}
.rc-serve-card h3 {font-size:13px;font-weight:800}
.rc-serve-card {flex:none;gap:10px;padding:14px 16px}
.rc-pairing-card {display:grid;grid-template-columns:136px minmax(0,1fr);align-items:start;gap:10px 14px}
.rc-pairing-card h3 {grid-column:1}
.rc-pairing-card > .rc-badge {justify-self:end}
.rc-serve-qr {grid-column:1;grid-row:2 / span 3;display:grid;place-items:center;padding:8px;background:#fff;border-radius:10px}
.rc-serve-qr svg {width:120px;height:120px;max-width:100%}
.rc-serve-uri {grid-column:2;resize:none;font:10.5px/1.45 ui-monospace,monospace;min-height:66px}
.rc-pairing-card > button {grid-column:2}
.rc-pairing-card > .rc-serve-hint {grid-column:1 / -1}
.rc-pwa-origin {display:flex;flex-direction:column;gap:8px}
.rc-pwa-error {color:var(--wb-fail);font-size:12px;overflow-wrap:anywhere}
.rc-pwa-origin label {font-size:12px;font-weight:700}
.rc-pwa-origin-row {display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.rc-pwa-origin-row input {flex:1;min-width:140px}
.rc-serve-probe-detail,.rc-serve-hint,.rc-serve-meta,.rc-pwa-effective {font-size:11px;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-serve-progress,.rc-serve-worker-url {font:11px/1.5 ui-monospace,monospace;overflow-wrap:anywhere}
.rc-serve-link {color:var(--wb-primary);overflow-wrap:anywhere}
.rc-serve-actions {display:flex;gap:6px;flex-wrap:wrap}
.rc-serve-devices,.rc-serve-sessions {display:flex;flex-direction:column;gap:6px}
.rc-serve-device,.rc-serve-session {padding:8px;border-radius:8px;background:var(--wb-surface-2);display:flex;flex-direction:column;gap:6px}
.rc-serve-session label {display:flex;align-items:center;gap:6px}
.rc-switch {appearance:none;-webkit-appearance:none;cursor:pointer;border:0;margin:0;width:34px!important;height:20px;min-width:34px;padding:0}
.rc-switch::after {pointer-events:none}
.rc-switch:focus-visible {outline:1.5px solid var(--wb-primary)}
.rc-serve-advanced {padding-top:8px}
.rc-serve-advanced summary {cursor:pointer;color:var(--wb-muted-fg);font-size:11px;margin-bottom:8px}
.rc-serve-advanced .rc-input {margin-bottom:6px}
.rc-hold-btn {position:relative;overflow:hidden;padding:6px 9px;border-radius:8px;color:var(--wb-fail)!important;background:color-mix(in srgb,var(--wb-fail) 14%,transparent)!important;touch-action:none;user-select:none;font-size:11px!important}
.rc-hold-btn::before {content:"";position:absolute;inset:0;background:var(--wb-fail);opacity:.28;transform:scaleX(0);transform-origin:left;pointer-events:none}
.rc-holding::before {animation:rc-hold-fill 1500ms linear forwards}
@keyframes rc-hold-fill {to {transform:scaleX(1)}}
@container (max-width:430px) {.rc-pairing-card {grid-template-columns:1fr}.rc-pairing-card > * {grid-column:1;grid-row:auto}}

`;

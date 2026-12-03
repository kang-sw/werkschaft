const css = `
.rc-root,[data-theme="dark"] .rc-root,.rc-root[data-theme="dark"] {
 --wb-bg:#141518;--wb-surface-0:#111216;--wb-surface-1:#1e2024;--wb-surface-2:#24262b;--wb-surface-3:#2b2d32;--wb-surface-4:#32353d;
 --wb-fg:#e7e7e4;--wb-muted-fg:#a2a6ad;--wb-subtle-fg:#767b84;--wb-accent:#7aa2ff;--wb-accent-fg:#0c1424;--wb-danger:#f0797e;--wb-success:#56d364;--wb-warn:#e0a36c;
 color-scheme:dark;
}
[data-theme="light"] .rc-root,.rc-root[data-theme="light"] {
 --wb-bg:#f3f3f0;--wb-surface-0:#e7e7e2;--wb-surface-1:#fff;--wb-surface-2:#f8f8f6;--wb-surface-3:#e9e8e3;--wb-surface-4:#dedee3;
 --wb-fg:#1b1d21;--wb-muted-fg:#5f646b;--wb-subtle-fg:#7b8088;--wb-accent:#2b62d9;--wb-accent-fg:#fff;--wb-danger:#c0262d;--wb-success:#2ea043;--wb-warn:#a35f00;
 color-scheme:light;
}
.rc-root {width:100%;height:100%;min-width:0;min-height:0;position:relative;color:var(--wb-fg);background:var(--wb-bg);font:13px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;overflow:hidden;border-radius:12px;isolation:isolate}
.rc-root *,.rc-root *::before,.rc-root *::after {box-sizing:border-box;min-width:0}
.rc-root [hidden] {display:none!important}
.rc-root button,.rc-root input,.rc-root textarea {font:inherit;color:inherit}
.rc-root button {border:0;cursor:pointer;background:transparent}
.rc-root button:disabled {opacity:.5;cursor:default}
.rc-root button:focus-visible,.rc-root input:focus-visible,.rc-root textarea:focus-visible,.rc-root summary:focus-visible {outline:2px solid var(--wb-accent);outline-offset:1px}
.rc-root h2,.rc-root h3,.rc-root p {margin:0}
.rc-shell {display:grid;grid-template-columns:52px 260px minmax(0,1fr);width:100%;height:100%;overflow:hidden}
.rc-icon-rail {display:flex;flex-direction:column;justify-content:space-between;align-items:center;padding:10px 6px;background:var(--wb-surface-0);gap:8px}
.rc-rail-group {display:flex;flex-direction:column;gap:8px}
.rc-rail-btn {position:relative;width:40px;height:46px;padding:0;display:flex;flex-direction:column;align-items:center;justify-content:center;border-radius:12px;color:var(--wb-muted-fg)!important;font-size:10px!important;font-weight:700!important}
.rc-rail-glyph {font-size:17px;line-height:1.3}
.rc-root button:hover {background:var(--wb-surface-3)}
.rc-rail-btn[aria-pressed="true"] {background:var(--wb-surface-1);color:var(--wb-accent)!important}
.rc-unread-pill {position:absolute;right:1px;top:0;padding:0 4px;border-radius:999px;font-size:10px;background:var(--wb-accent);color:var(--wb-accent-fg);font-variant-numeric:tabular-nums}
.rc-serve-dot,.rc-ab-remote-dot {width:7px;height:7px;position:absolute;right:0;top:2px;border-radius:50%;background:var(--wb-success)}
.rc-mid-col {background:var(--wb-surface-2);display:flex;flex-direction:column;overflow:hidden}
.rc-mid-header,.rc-chat-header {padding:10px;display:flex;gap:6px;flex-wrap:wrap;align-items:center;justify-content:space-between;background:var(--wb-surface-2)}
.rc-mid-title {font-size:13px;font-weight:700}
.rc-mid-scroll,.rc-list-pane {overflow-y:auto;overflow-x:hidden;min-height:0;flex:1;padding:8px;display:flex;flex-direction:column;gap:6px}
.rc-list-pane {padding:0}
.rc-stack {display:flex;flex-direction:column;gap:6px}
.rc-row {display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.rc-chip-btn,.rc-root .rc-primary {padding:5px 9px;border-radius:999px;font-size:11px!important;font-weight:600!important;background:var(--wb-surface-3);white-space:normal;overflow-wrap:anywhere}
.rc-root .rc-primary {background:color-mix(in srgb,var(--wb-accent) 16%,var(--wb-surface-1));color:var(--wb-accent)}
.rc-root .rc-danger-btn {padding:5px 9px;border-radius:999px;font-size:11px!important;font-weight:600!important;background:color-mix(in srgb,var(--wb-danger) 14%,var(--wb-surface-1));color:var(--wb-danger);white-space:normal;overflow-wrap:anywhere}
.rc-root .rc-danger-btn:hover:not(:disabled) {background:color-mix(in srgb,var(--wb-danger) 22%,var(--wb-surface-1))}
.rc-conv-item {position:relative;display:flex;flex-direction:column;gap:3px;width:100%;text-align:left;padding:10px;border-radius:12px;flex-shrink:0}
.rc-conv-item[aria-current="true"] {background:var(--wb-surface-1);box-shadow:0 2px 6px #0002}
.rc-conv-name {font-size:12.5px;font-weight:700}
.rc-conv-context,.rc-conv-preview {font-size:11px;color:var(--wb-muted-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;width:100%}
.rc-conv-preview {color:var(--wb-subtle-fg)}
.rc-conv-top {display:flex;justify-content:space-between;gap:6px;align-items:center;width:100%}
.rc-badge {padding:1px 6px;border-radius:999px;background:var(--wb-surface-3);color:var(--wb-muted-fg);font-size:10px;white-space:nowrap;font-variant-numeric:tabular-nums}
.rc-stopped {opacity:.62}
.rc-section-label {font-size:11px;color:var(--wb-subtle-fg);padding:8px 6px 2px}
.rc-ab-host {background:var(--wb-surface-1);border-radius:12px;overflow:hidden;flex-shrink:0}
.rc-ab-toggle {width:100%;padding:10px;text-align:left;font-weight:700!important}
.rc-ab-list {padding:4px 6px 8px;display:flex;flex-direction:column;gap:3px}
.rc-ab-session-row {width:100%;text-align:left;padding:8px;border-radius:8px;background:var(--wb-surface-3)!important;display:flex;flex-direction:column;gap:3px}
.rc-ab-line1 {display:flex;gap:6px;align-items:center;width:100%}
.rc-ab-label {flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12px;font-weight:700}
.rc-ab-line2 {display:flex;gap:4px;align-items:center;color:var(--wb-muted-fg);font-size:11px;overflow:hidden;white-space:nowrap;padding-left:26px}
.rc-meta-text {overflow:hidden;text-overflow:ellipsis}
.rc-meta-icon {width:12px;height:12px;fill:none;stroke:currentColor;stroke-width:1.5;flex-shrink:0}
.rc-hb {position:relative;display:inline-flex;align-items:center;justify-content:center;flex-shrink:0;width:21px;height:16px;font-size:9px;font-weight:700;border-radius:4px;background:var(--wb-surface-4);color:var(--wb-muted-fg)}
.rc-ab-remote-dot {top:auto;bottom:-2px;right:-2px;box-shadow:0 0 0 1px var(--wb-surface-3)}
.rc-chat-col {display:flex;flex-direction:column;overflow:hidden;background:var(--wb-bg);position:relative}
.rc-chat-header {background:var(--wb-bg);padding:10px 14px;flex-shrink:0}
.rc-chat-heading {flex:1}
.rc-chat-title {font-size:14px;font-weight:700;overflow-wrap:anywhere}
.rc-chat-subtitle {font-size:11px;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-member-bar {display:flex;gap:6px;flex-wrap:wrap;width:100%}
.rc-member-pill {display:inline-flex;align-items:center;gap:5px;max-width:100%;background:var(--wb-surface-1);padding:3px 8px;border-radius:999px;font-size:11px;box-shadow:0 2px 6px #0002}
.rc-member-text {max-width:230px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-member-remove {border-radius:50%;padding:0 3px}
.rc-messages {display:flex;flex-direction:column;gap:10px;padding:14px;overflow-y:auto;overflow-x:hidden;min-height:0;flex:1;overflow-anchor:auto}
.rc-msg-row {max-width:86%;display:flex;flex-direction:column;gap:4px;align-self:flex-start;contain:style;flex-shrink:0;padding:9px 12px;border-radius:12px;background:var(--wb-surface-2);white-space:pre-wrap;overflow-wrap:anywhere;font-size:12.5px}
.rc-msg-row::before {content:attr(data-meta);font-size:10.5px;color:var(--wb-subtle-fg);font-variant-numeric:tabular-nums;white-space:normal}
.rc-msg-row::after {content:attr(data-receipt);font-size:10.5px;color:var(--wb-warn);white-space:normal}
.rc-msg-human {align-self:flex-end;background:color-mix(in srgb,var(--wb-accent) 18%,var(--wb-surface-1))}
.rc-msg-system,.rc-msg-divider {align-self:center;max-width:95%;color:var(--wb-muted-fg);font-size:11px;text-align:center}
.rc-msg-meta {font-size:10.5px;color:var(--wb-subtle-fg);overflow-wrap:anywhere;font-variant-numeric:tabular-nums}
.rc-msg-bubble {padding:9px 12px;border-radius:12px;background:var(--wb-surface-2);white-space:pre-wrap;overflow-wrap:anywhere;font-size:12.5px}
.rc-msg-human .rc-msg-bubble {background:color-mix(in srgb,var(--wb-accent) 18%,var(--wb-surface-1))}
.rc-msg-divider .rc-msg-bubble {background:transparent}
.rc-msg-receipt {font-size:10.5px;color:var(--wb-warn);overflow-wrap:anywhere}
.rc-flush-bar,.rc-loop-banner {padding:9px 14px;background:color-mix(in srgb,var(--wb-accent) 14%,transparent);display:flex;gap:6px;flex-wrap:wrap;align-items:center;font-size:12px;flex-shrink:0}
.rc-loop-banner {background:color-mix(in srgb,var(--wb-warn) 14%,transparent)}
.rc-composer {padding:10px 14px 12px;display:flex;gap:8px;align-items:flex-end;flex-shrink:0}
.rc-input {width:100%;border:0;border-radius:8px;background:var(--wb-surface-3);padding:9px 10px;min-width:0;resize:vertical}
.rc-composer-input {flex:1;min-height:38px;max-height:110px;resize:none}
.rc-send-btn {padding:9px 15px;border-radius:12px;background:var(--wb-accent)!important;color:var(--wb-accent-fg)!important}
.rc-empty {padding:20px;color:var(--wb-muted-fg);text-align:center}
.rc-new-room-dropzone {padding:12px 10px;text-align:center;border:1.5px dashed var(--wb-accent);border-radius:12px;background:color-mix(in srgb,var(--wb-accent) 14%,transparent);color:var(--wb-accent);font-size:12px}
.rc-drop-sub {display:block;font-size:11px;overflow-wrap:anywhere}
.rc-drop-hover {background:color-mix(in srgb,var(--wb-accent) 20%,var(--wb-surface-1))!important}
.rc-conv-drop-cue {display:none;font-size:10px;color:var(--wb-accent)}
.rc-drop-hover .rc-conv-drop-cue {display:block}
.rc-chat-col.rc-drop-hover::after {content:"";position:absolute;inset:6px;border:2px dashed var(--wb-accent);pointer-events:none;border-radius:12px}
.rc-serve-card {display:flex;flex-direction:column;gap:8px;background:var(--wb-surface-1);padding:10px;border-radius:12px;flex-shrink:0}
.rc-serve-card h3 {font-size:12px;font-weight:700}
.rc-serve-advanced {display:flex;flex-direction:column;gap:8px}
.rc-serve-advanced summary {cursor:pointer;font-size:11px;color:var(--wb-muted-fg);margin-bottom:8px}
.rc-serve-advanced .rc-input {margin-bottom:6px}
.rc-serve-progress {font-size:11px;overflow-wrap:anywhere}
.rc-serve-probe-detail,.rc-serve-hint {font-size:11px;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-serve-worker-url {font:11px/1.4 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;overflow-wrap:anywhere}
.rc-serve-worker-pill {display:inline-block;align-self:flex-start;padding:4px 8px;border-radius:8px;background:var(--wb-surface-3);font:11.5px/1.4 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;color:var(--wb-fg);overflow-wrap:anywhere}
.rc-serve-actions {display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.rc-serve-link {color:var(--wb-accent);overflow-wrap:anywhere}
.rc-serve-qr {display:flex;justify-content:center;padding:6px;background:#fff;border-radius:8px}
.rc-serve-qr svg {width:132px;height:132px;max-width:100%}
.rc-serve-uri {font:10.5px/1.4 ui-monospace,monospace;overflow-wrap:anywhere}
.rc-serve-device,.rc-serve-session {display:flex;flex-direction:column;gap:6px;padding:8px;border-radius:8px;background:var(--wb-surface-3)}
.rc-serve-devices,.rc-serve-sessions {display:flex;flex-direction:column;gap:6px}
.rc-serve-meta {font-size:10.5px;color:var(--wb-subtle-fg);overflow-wrap:anywhere}
.rc-serve-session label {display:flex;align-items:center;justify-content:space-between;gap:6px}
.rc-hold-btn {position:relative;overflow:hidden;padding:6px 9px;border-radius:8px;color:var(--wb-danger)!important;background:color-mix(in srgb,var(--wb-danger) 14%,transparent)!important;touch-action:none;user-select:none;font-size:11px!important}
.rc-hold-btn::before {content:"";position:absolute;inset:0;background:var(--wb-danger);opacity:.28;transform:scaleX(0);transform-origin:left;pointer-events:none}
.rc-holding::before {animation:rc-hold-fill 1500ms linear forwards}
@keyframes rc-hold-fill {to {transform:scaleX(1)}}
.rc-mobile-back {display:none}
.rc-root[data-mode="mobile"] {border-radius:0}
.rc-root[data-mode="mobile"] .rc-shell {grid-template-columns:52px minmax(0,1fr)}
.rc-root[data-mode="mobile"] .rc-mobile-back {display:inline-flex}
.rc-root[data-mode="mobile"] [data-pane="list"] .rc-chat-col,.rc-root[data-mode="mobile"] [data-pane="chat"] .rc-mid-col {display:none}
.rc-root[data-mode="mobile"] .rc-chat-header {padding:10px}
.rc-root[data-mode="mobile"] .rc-composer {padding:8px;gap:5px}
.rc-root[data-mode="mobile"] .rc-send-btn {padding:9px}
.rc-modal-backdrop {position:absolute;inset:0;z-index:80;background:#0a0c10a0;display:flex;align-items:center;justify-content:center;padding:12px}
.rc-modal-card {width:min(460px,100%);max-height:90%;overflow:auto;background:var(--wb-surface-1);box-shadow:0 18px 46px #0006;border-radius:16px;padding:16px;display:flex;flex-direction:column;gap:12px}
.rc-modal-head {display:flex;align-items:center;justify-content:space-between;gap:6px}
.rc-modal-title {font-size:15px}
.rc-modal-card video {width:100%;max-height:180px}
.rc-modal-pick {display:flex;gap:6px;align-items:center;padding:8px;border-radius:8px;background:var(--wb-surface-3)}
.rc-modal-pick input {flex-shrink:0}
.rc-modal-error {color:var(--wb-danger);font-size:12px;overflow-wrap:anywhere}
.rc-modal-notice {color:var(--wb-muted-fg);font-size:12px;overflow-wrap:anywhere}
.rc-modal-actions {display:flex;align-items:center;justify-content:flex-end;gap:8px;flex-wrap:wrap}
.rc-modal-download {color:var(--wb-accent)}
.rc-toast {position:absolute;bottom:12px;left:12px;right:12px;z-index:100;background:var(--wb-surface-3);border-radius:12px;padding:10px;display:flex;align-items:center;justify-content:space-between;gap:6px;box-shadow:0 2px 8px #0005;overflow-wrap:anywhere}
@media(prefers-reduced-motion:reduce) {.rc-holding::before {transform:scaleX(1);opacity:.28} .rc-root *,.rc-root *::before,.rc-root *::after {animation:none!important;transition:none!important}}
`;

export function injectRemoteChatStyles(doc: Document): void {
  if (doc.getElementById("ws-remote-chat-styles")) return;
  const style = doc.createElement("style");
  style.id = "ws-remote-chat-styles";
  style.textContent = css;
  doc.head.append(style);
}

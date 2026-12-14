import { serveCSS } from "./ui-styles-serve.ts";
import { mobileCSS } from "./ui-styles-mobile.ts";
import { approverCSS } from "./ui-styles-approver.ts";
import { meshCSS } from "./ui-styles-mesh.ts";
import { roomsCSS } from "./ui-styles-rooms.ts";
import { attachmentsCSS } from "./ui-styles-attachments.ts";

export const css = `
.rc-forward-controls {display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.rc-root .rc-forward-stop {padding:7px 14px;border-radius:8px;background:color-mix(in srgb,var(--wb-fail) 16%,var(--wb-card));color:var(--wb-fg);font-weight:700}
.rc-forward-stop[aria-pressed="true"] {background:color-mix(in srgb,var(--wb-ok) 16%,var(--wb-card))}
.rc-forward-controls [aria-pressed="true"].rc-chip-btn {background:color-mix(in srgb,var(--wb-primary) 18%,var(--wb-card))}

.rc-avatar[data-host-colored="true"],.rc-badge[data-host-colored="true"],.rc-member-pill .rc-hb {background:color-mix(in srgb,var(--rc-host-color) 20%,var(--wb-card));color:var(--wb-fg)}
.rc-member-pill[data-host-colored="true"] {background:color-mix(in srgb,var(--rc-host-color) 14%,var(--wb-card))}
.rc-msg-row[data-host-colored="true"] .rc-msg-meta,.rc-ab-host[data-host-colored="true"] .rc-ab-toggle {color:color-mix(in srgb,var(--rc-host-color) 65%,var(--wb-fg))}
.rc-member-spinner {width:11px;height:11px;flex:none;border-radius:50%;border:2px solid color-mix(in srgb,var(--rc-host-color) 25%,transparent);border-top-color:var(--wb-fg);animation:rc-member-spin 1s linear infinite;contain:layout style;will-change:transform}
@keyframes rc-member-spin {to {transform:rotate(1turn)}}
.rc-root[data-motion-paused="true"] .rc-member-spinner {animation-play-state:paused}
@media(prefers-reduced-motion:reduce) {.rc-member-spinner {animation:none}}
.rc-host-colors {padding:0 10px 8px;font-size:11px}
.rc-host-colors summary {cursor:pointer;color:var(--wb-muted-fg)}
.rc-color-swatches {display:flex;flex-wrap:wrap;gap:5px;padding:8px 0}
.rc-root .rc-color-swatch {width:22px;height:22px;border-radius:50%;background:var(--rc-swatch)}
.rc-color-swatch[aria-pressed="true"] {box-shadow:0 0 0 2px var(--wb-fg)}
.rc-color-custom {display:flex;align-items:center;gap:6px}
.rc-color-custom input {width:32px;height:25px;padding:0;border:0}

.rc-root,[data-theme="dark"] .rc-root,.rc-root[data-theme="dark"] {
 --wb-avatar-cutout:#111216;--wb-avatar-ring-mix:#fff;--wb-avatar-ring-cutout:#1e2024;--wb-bg:#141518;--wb-surface-0:#111216;--wb-surface-1:#1e2024;--wb-surface-2:#24262b;--wb-surface-3:#2b2d32;--wb-surface-4:#32353d;
 --wb-fg:#e7e7e4;--wb-muted-fg:#a2a6ad;--wb-subtle-fg:#767b84;--wb-accent:#7aa2ff;--wb-accent-fg:#0c1424;--wb-danger:#f0797e;--wb-success:#6cc39a;--wb-primary:#7aa2ff;--wb-primary-fg:#0c1424;--wb-ok:#6cc39a;--wb-fail:#f0797e;--wb-warn:#e0a36c;
 --wb-well:#16181c;
 color-scheme:dark;
}
[data-theme="light"] .rc-root,.rc-root[data-theme="light"] {
 --wb-avatar-cutout:#fff;--wb-avatar-ring-mix:#111216;--wb-avatar-ring-cutout:#fff;--wb-bg:#f3f3f0;--wb-surface-0:#e7e7e2;--wb-surface-1:#fff;--wb-surface-2:#f6f6f3;--wb-surface-3:#e9e8e3;--wb-surface-4:#dcdce0;
 --wb-fg:#1b1d21;--wb-muted-fg:#5f646b;--wb-subtle-fg:#7b8088;--wb-accent:#2b62d9;--wb-accent-fg:#fff;--wb-danger:#c0262d;--wb-success:#1d7348;--wb-warn:#c27a00;--wb-primary:#2b62d9;--wb-primary-fg:#fff;--wb-ok:#1d7348;--wb-fail:#c0262d;
 --wb-well:#ecece8;
 color-scheme:light;
}
.rc-markdown {white-space:normal;overflow-wrap:anywhere;font-size:13px;line-height:1.62}
.rc-root {touch-action:pan-y;overscroll-behavior:none}
.rc-root pre,.rc-root table,.rc-member-bar,.rc-att-chips,.rc-att-tray {touch-action:pan-x pan-y}
.rc-markdown>* {margin:0}
.rc-markdown>*+* {margin-top:.6em}
.rc-markdown p+p {margin-top:.7em}
.rc-markdown h1,.rc-markdown h2,.rc-markdown h3,.rc-markdown h4 {line-height:1.3;font-weight:800;letter-spacing:-.005em}
.rc-markdown h1 {font-size:17px;margin-top:.9em}
.rc-markdown h2 {font-size:15.5px;margin-top:.85em}
.rc-markdown h3 {font-size:14px;margin-top:.8em}
.rc-markdown h4 {font-size:13px;color:var(--wb-muted-fg);margin-top:.7em}
.rc-markdown>:first-child {margin-top:0}
.rc-markdown hr {height:1px;border:0;margin:.9em 0;background:color-mix(in srgb,var(--wb-fg) 12%,transparent)}
.rc-markdown blockquote {margin-left:0;margin-right:0;padding:2px 0 2px 10px;color:var(--wb-muted-fg);box-shadow:inset 2px 0 0 color-mix(in srgb,var(--wb-accent) 45%,transparent)}
.rc-markdown ul,.rc-markdown ol {padding-left:1.35em}
.rc-markdown li {margin:.2em 0}
.rc-markdown li>ul,.rc-markdown li>ol {margin:.15em 0 0}
.rc-markdown ul {list-style:disc}
.rc-markdown ul ul {list-style:circle}
.rc-markdown ul ul ul {list-style:square}
.rc-markdown li::marker {color:var(--wb-subtle-fg)}
.rc-markdown pre {max-width:100%;overflow-x:auto;padding:9px 11px;border-radius:8px;background:var(--wb-wash);font:11.5px/1.5 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;white-space:pre}
.rc-markdown code {font:.88em ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;padding:1px 5px;border-radius:5px;background:var(--wb-wash);color:color-mix(in srgb,var(--wb-fg) 82%,var(--wb-accent))}
.rc-markdown strong code {font-weight:700}
.rc-markdown pre code {padding:0;background:transparent;color:inherit;font:inherit;border-radius:0}
.rc-markdown a {color:var(--wb-accent);text-decoration:underline;text-underline-offset:2px;text-decoration-thickness:1px}
.rc-working {padding:6px 16px;color:var(--wb-muted-fg)}
.rc-working-dots {display:inline-block;margin-left:8px;animation:rc-thinking 1.2s steps(3,end) infinite}
@keyframes rc-thinking {50% {opacity:.25}}
.rc-root[data-motion-paused="true"] .rc-working-dots {animation-play-state:paused}
@media(prefers-reduced-motion:reduce) {.rc-working-dots {animation:none}}
.rc-shell,.rc-chat-col,.rc-mid-col {min-height:0}
.rc-root {width:100%;height:100%;min-width:0;min-height:0;position:relative;color:var(--wb-fg);background:var(--wb-bg);font:13px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;overflow:hidden;border-radius:12px;isolation:isolate}
.rc-root *,.rc-root *::before,.rc-root *::after {box-sizing:border-box;min-width:0}
.rc-root [hidden] {display:none!important}
.rc-root button,.rc-root input,.rc-root textarea {font:inherit;color:inherit}
.rc-root button {border:0;cursor:pointer;background:transparent}
.rc-root button:disabled {opacity:.5;cursor:default}
.rc-root button:focus-visible,.rc-root input:focus-visible,.rc-root textarea:focus-visible,.rc-root summary:focus-visible {outline:2px solid var(--wb-accent);outline-offset:1px}
.rc-root h2,.rc-root h3,.rc-root p {margin:0}
.rc-shell {display:grid;grid-template-columns:58px 248px minmax(0,1fr);width:100%;height:100%;overflow:hidden}
.rc-icon-rail {display:flex;flex-direction:column;justify-content:space-between;align-items:center;padding:10px 6px;background:var(--wb-surface-0);gap:8px}
.rc-rail-group {display:flex;flex-direction:column;gap:8px}
.rc-rail-btn {position:relative;width:48px;min-height:46px;height:auto;padding:4px 2px;line-height:1.18;word-break:keep-all;overflow-wrap:break-word;text-align:center;display:flex;flex-direction:column;align-items:center;justify-content:center;border-radius:12px;color:var(--wb-muted-fg)!important;font-size:10px!important;font-weight:700!important}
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
.rc-conv-name {flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12.5px;font-weight:700}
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
.rc-chat-heading {flex:1;min-width:0}
.rc-chat-title {font-size:14px;font-weight:700;overflow-wrap:anywhere}
.rc-chat-subtitle {font-size:11px;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-member-bar {display:flex;gap:6px;flex-wrap:wrap;width:100%}
.rc-member-pill {display:inline-flex;align-items:center;gap:5px;max-width:100%;background:var(--wb-surface-1);padding:3px 8px;border-radius:999px;font-size:11px;box-shadow:0 2px 6px #0002}
.rc-member-text {max-width:230px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-member-remove {border-radius:50%;padding:0 3px}
.rc-messages {display:flex;flex-direction:column;gap:10px;padding:14px;overflow-y:auto;overflow-x:hidden;min-height:0;flex:1;overflow-anchor:auto}
.rc-msg-row {max-width:86%;min-width:0;display:flex;flex-direction:column;align-items:flex-start;gap:3px;align-self:flex-start;contain:style;flex-shrink:0;overflow-wrap:anywhere;font-size:12.5px}
.rc-msg-human {align-self:flex-end;align-items:flex-end}
.rc-msg-system,.rc-msg-divider {align-self:center;align-items:center;max-width:95%;color:var(--wb-muted-fg);font-size:11px;text-align:center}
.rc-msg-head {display:flex;flex-direction:column;gap:1px;min-width:0;max-width:100%;padding:0 4px;user-select:none;-webkit-user-select:none}
.rc-msg-human .rc-msg-head,.rc-msg-human .rc-msg-receipt {align-items:flex-end;text-align:right}
.rc-msg-path {display:block;max-width:100%;font-size:10px;line-height:1.3;color:var(--wb-muted-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.rc-msg-meta {display:block;max-width:100%;font-size:10.5px;line-height:1.4;color:var(--wb-subtle-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;font-variant-numeric:tabular-nums}
.rc-msg-path[hidden],.rc-msg-receipt[hidden] {display:none}
.rc-msg-bubble {display:flex;flex-direction:column;gap:4px;max-width:100%;min-width:0;padding:9px 12px;border-radius:12px;background:var(--wb-surface-2);white-space:pre-wrap;overflow-wrap:anywhere;font-size:12.5px}
.rc-msg-human .rc-msg-bubble {background:color-mix(in srgb,var(--wb-accent) 18%,var(--wb-surface-1))}
.rc-msg-receipt {max-width:100%;padding:0 4px;font-size:10px;line-height:1.3;color:var(--wb-warn);overflow-wrap:anywhere;user-select:none;-webkit-user-select:none}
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
.rc-ibtn {
  width: 28px;
  height: 28px;
  border-radius: 7px;
  display: inline-grid;
  place-items: center;
  color: var(--wb-muted-fg);
  flex: none;
  transition: background 0.14s ease, color 0.14s ease;
}

.rc-ibtn:hover {
  background: var(--wb-surface-3);
  color: var(--wb-fg);
}

.rc-ibtn[aria-pressed="true"] {
  background: color-mix(in srgb, var(--wb-primary) 16%, transparent);
  color: var(--wb-primary);
}

.rc-avatar {
  position: relative;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  flex: none;
  display: inline-grid;
  place-items: center;
  font-size: 13px;
  font-weight: 800;
  background: color-mix(in srgb, var(--wb-primary) 15%, var(--wb-surface-2));
  color: var(--wb-primary);
}

.rc-avatar.is-svg {
  background: none;
  border-radius: 0;
  color: inherit;
}

.rc-avatar.is-svg > .rc-av-svg { display: block; flex: none; }

.rc-ab-avatar { width: 24px; height: 24px; }

.rc-avatar.is-group {
  background: color-mix(in srgb, var(--wb-ok) 15%, var(--wb-surface-2));
  color: var(--wb-ok);
}

.rc-avatar.sm {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  font-size: 11.5px;
}

.rc-avatar-status {
  position: absolute;
  right: -1px;
  bottom: -1px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--wb-ok);
  box-shadow: 0 0 0 2px var(--wb-surface-1);
}

.rc-avatar-status.busy {
  background: var(--wb-warn);
}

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

.rc-gap-text strong::after {content:" — ";font-weight:400;color:var(--wb-muted-fg)}

.rc-gap-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex: none;
}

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

.rc-root .rc-composer-input:focus,
.rc-root .rc-composer-input:focus-visible {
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


.rc-root {--wb-card:var(--wb-surface-1);--wb-muted:var(--wb-surface-3);--wb-radius:12px;--wb-shadow:0 1px 2px rgb(0 0 0 / .3),0 2px 8px rgb(0 0 0 / .15);--wb-shadow-hi:0 2px 4px rgb(0 0 0 / .4),0 8px 22px rgb(0 0 0 / .25);--wb-line:color-mix(in srgb,var(--wb-fg) 12%,transparent);--wb-wash:color-mix(in srgb,var(--wb-fg) 6%,transparent)}
[data-theme="light"] .rc-root {--wb-shadow:0 1px 2px rgb(0 0 0 / .14),0 2px 6px rgb(0 0 0 / .06);--wb-shadow-hi:0 2px 4px rgb(0 0 0 / .16),0 6px 18px rgb(0 0 0 / .1)}
.rc-icon,.rc-icon-fallback {width:20px;height:20px;display:inline-block;flex:none;vertical-align:middle}
.rc-icon-fallback {width:16px;height:16px}
.rc-root .rc-ibtn {padding:0;background:transparent}
.rc-root .rc-ibtn:hover {background:var(--wb-surface-3)}
.rc-drawer-close {position:absolute;top:10px;right:10px;z-index:30;width:28px;height:28px;padding:0;border-radius:8px;background:var(--wb-surface-2)!important;color:var(--wb-muted-fg)!important;font-size:22px!important;line-height:1}
[data-has-close="true"] .rc-chat-header,[data-has-close="true"] .rc-serve-header {padding-right:48px}
.rc-rail-btn {border-radius:10px;gap:3px;font-size:9.5px!important}
.rc-rail-group {gap:6px}
.rc-rail-btn[aria-pressed="true"] {background:color-mix(in srgb,var(--wb-primary) 14%,var(--wb-surface-1))}
.rc-mid-header {height:48px;flex:none;flex-wrap:nowrap;padding:0 10px 0 14px}
.rc-mid-title {font-size:13.5px;font-weight:800}
.rc-mid-scroll {padding:4px 8px 10px}
.rc-row {flex-wrap:nowrap}
.rc-chip-btn,.rc-root .rc-primary,.rc-root .rc-danger-btn {border-radius:8px;padding:7px 12px}
.rc-conv-item {border-radius:10px;padding:9px 10px;flex-direction:row;gap:9px}
.rc-conv-body {display:flex;flex-direction:column;gap:2px;flex:1;min-width:0}
.rc-conv-item[aria-current="true"] {box-shadow:none;background:color-mix(in srgb,var(--wb-primary) 13%,var(--wb-surface-1))}
.rc-chat-header {display:flex;flex-direction:column;align-items:stretch;gap:8px;background:var(--wb-surface-1);padding:10px 14px;flex-wrap:nowrap}
.rc-chat-hd-row {display:flex;align-items:center;gap:8px;min-width:0}
.rc-chat-heading {min-width:0}
.rc-connection-dot {width:8px;height:8px;flex:none;border-radius:50%;background:var(--wb-muted-fg, #888)}
.rc-connection-dot[data-state="connected"] {background:var(--wb-ok, #22c55e)}
.rc-connection-dot[data-state="reconnecting"] {background:var(--wb-warn, #eab308);animation:rc-connection-pulse 1.8s ease-in-out infinite}
@keyframes rc-connection-pulse {50% {opacity:.45}}
@media (prefers-reduced-motion:reduce) {.rc-connection-dot[data-state="reconnecting"] {animation:none}}
.rc-chat-hd-actions {display:flex;align-items:center;gap:2px;flex:none}
.rc-chat-title,.rc-chat-subtitle {overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-chat-title {font-size:13.5px;font-weight:800}
.rc-chat-subtitle {font-size:11px}
.rc-member-pill {background:var(--wb-surface-2);box-shadow:none;padding:2px 7px 2px 4px}
.rc-messages {padding:18px 16px 24px;gap:16px}
.rc-msg-row {max-width:82%;line-height:1.5}
.rc-msg-bubble {padding:9px 13px;border-radius:14px;border-top-left-radius:4px;background:var(--wb-surface-1);box-shadow:var(--wb-shadow)}
.rc-msg-human .rc-msg-bubble {border-top-left-radius:14px;border-top-right-radius:4px;background:color-mix(in srgb,var(--wb-primary) 18%,var(--wb-surface-1))}
.rc-msg-system .rc-msg-bubble {border-radius:999px;padding:4px 11px;background:var(--wb-surface-2);box-shadow:none}
.rc-msg-row.rc-msg-divider,.rc-msg-row.rc-msg-gap {border-radius:999px;padding:4px 11px;background:var(--wb-surface-2);box-shadow:none}
.rc-msg-bubble.rc-msg-md {white-space:normal}
.rc-split-row :is(.rc-msg-bubble,.rc-view-slot)+:is(.rc-msg-bubble,.rc-view-slot) {margin-top:3px}
.rc-root .rc-msg-row.rc-view-row {align-self:stretch;max-width:100%}
.rc-view-slot {display:block;width:100%;flex:none}
.rc-view-frame {display:block;border:0;width:calc(100% + 8px);margin:-2px -4px -8px;border-radius:0;background:transparent;color-scheme:normal}
.rc-new-room-dropzone {border:0;border-radius:10px;background:color-mix(in srgb,var(--wb-primary) 14%,var(--wb-surface-1))}
.rc-ab-session-row {background:transparent!important}
.rc-ab-session-row:hover {background:var(--wb-surface-3)!important}
.rc-list-empty {margin:auto 8px;padding:20px 12px;display:flex;flex-direction:column;align-items:center;gap:8px;text-align:center;color:var(--wb-muted-fg);font-size:11.5px}
.rc-empty {flex:1;display:flex;align-items:center;justify-content:center;padding:24px;overflow:auto}
.rc-empty-emblem {flex:none}
.rc-root .rc-empty-actions button {width:100%;border-radius:10px;padding:9px 14px}
.rc-composer-well {width:100%}
.rc-root .rc-composer-input {background:transparent;padding:4px 0;min-height:24px;max-height:108px;border-radius:0;resize:none;outline:0}
.rc-root .rc-send-btn {padding:0;border-radius:9px;width:34px;height:34px}
.rc-root .rc-modal-card {border-radius:var(--wb-radius);box-shadow:var(--wb-shadow-hi)}
.rc-modal-card fieldset {border:0}
.rc-modal-card button {flex-shrink:0}
.rc-guidance,.rc-sw-notice {padding:10px 12px;border-radius:10px;background:color-mix(in srgb,var(--wb-warn) 13%,var(--wb-surface-1));font-size:11.5px;line-height:1.5}
.rc-guidance {display:flex;flex-direction:column;gap:8px}
.rc-modal-actions {justify-content:flex-start}

.rc-root .rc-empty-actions .rc-primary {background:var(--wb-primary);color:var(--wb-primary-fg);font-weight:700}
.rc-root .rc-empty-actions .rc-primary:hover:not(:disabled) {filter:brightness(1.08);background:var(--wb-primary)}
.rc-root .rc-empty-actions button:not(.rc-primary) {background:var(--wb-surface-2);color:var(--wb-fg);font-weight:600}
.rc-root .rc-empty-actions button:not(.rc-primary):hover:not(:disabled) {background:var(--wb-surface-3)}
.rc-activity-badges {display:inline-flex;align-items:center;gap:4px;flex-shrink:0}
.rc-activity-badges[hidden],.rc-activity-badge[hidden] {display:none}
.rc-activity-badge {display:inline-flex;align-items:center;gap:3px;border:0;border-radius:999px;padding:1px 6px;font-size:10.5px;line-height:1.35;font-weight:600;white-space:nowrap;font-variant-numeric:tabular-nums}
.rc-activity-badges.is-compact .rc-activity-badge {padding:1px 5px;font-size:10px;gap:2px}
.rc-activity-badge .rc-icon {width:11px;height:11px;flex-shrink:0}
.rc-activity-badges.is-compact .rc-activity-badge .rc-icon {width:10px;height:10px}
.rc-activity-badge.is-subagents {background:color-mix(in srgb,var(--wb-accent) 13%,transparent);color:var(--wb-accent)}
.rc-activity-badge.is-bgtasks {background:color-mix(in srgb,var(--wb-fg) 9%,transparent);color:var(--wb-muted-fg)}
` + serveCSS + mobileCSS + approverCSS + meshCSS + roomsCSS + attachmentsCSS;

export function injectRemoteChatStyles(doc: Document): void {
  if (doc.getElementById("ws-remote-chat-styles")) return;
  const style = doc.createElement("style");
  style.id = "ws-remote-chat-styles";
  style.textContent = css;
  doc.head.append(style);
}

export const roomsCSS = `
.rc-room-mode {display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px;font-size:11.5px}
.rc-room-mode-label {padding:3px 9px;border-radius:999px;background:var(--wb-surface-2);color:var(--wb-muted-fg);font-weight:600}
.rc-room-mode[data-mode="daemon"] .rc-room-mode-label {background:color-mix(in srgb,var(--wb-primary) 14%,var(--wb-surface-2));color:var(--wb-fg)}
.rc-room-mode-note {flex-basis:100%;margin:0;color:var(--wb-muted-fg);line-height:1.45;overflow-wrap:anywhere}
.rc-msg-badge {display:inline-block;align-self:flex-start;margin-top:5px;padding:2px 8px;border-radius:999px;background:color-mix(in srgb,var(--wb-warn) 14%,var(--wb-surface-2));color:var(--wb-fg);font-size:10.5px;font-weight:600;line-height:1.35;white-space:normal;overflow-wrap:anywhere}
.rc-msg-row[data-path]:not([data-path=""]) {margin-top:14px}
.rc-msg-row .rc-msg-path {position:absolute;left:4px;bottom:calc(100% + 19px);width:max-content;min-width:calc(100% - 4px);max-width:min(320px,70vw);font-size:10px;line-height:1.3;font-weight:500;color:var(--wb-muted-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.rc-msg-gap {color:var(--wb-subtle-fg);background:transparent;box-shadow:none;font-style:italic}
.rc-conv-muted {display:inline-grid;flex:none;place-items:center;color:var(--wb-subtle-fg)}
.rc-conv-muted .rc-icon {width:13px;height:13px}
.rc-settings-subheading {margin:4px 0 0;font-size:11px;font-weight:800;color:var(--wb-muted-fg)}
.rc-push-preview {display:flex;flex-direction:column;gap:4px;padding:3px;background:var(--wb-surface-2);border-radius:10px}
.rc-root .rc-push-option {display:flex;flex-direction:column;align-items:flex-start;gap:2px;padding:8px 12px;border-radius:8px;text-align:left;font-size:12.5px;font-weight:600;color:var(--wb-muted-fg)}
.rc-push-option-desc {font-size:11px;font-weight:400;line-height:1.4;overflow-wrap:anywhere}
.rc-root .rc-push-option[aria-checked="true"] {background:var(--wb-surface-1);color:var(--wb-primary);box-shadow:var(--wb-shadow)}
.rc-chat-header[data-group="true"] {position:relative;padding:4px 10px;gap:0}
.rc-chat-header[data-group="true"] .rc-chat-hd-row {height:40px;flex-wrap:nowrap}
.rc-chat-header[data-group="true"] .rc-avatar,.rc-chat-header[data-group="true"] .rc-chat-subtitle {display:none}
.rc-chat-header[data-group="true"] .rc-chat-heading {flex:1;overflow:hidden}
.rc-root .rc-room-trigger {display:flex;align-items:center;gap:5px;min-width:0;max-width:100%;padding:0;background:transparent;border:0;color:inherit;text-align:left}
.rc-room-trigger:disabled {opacity:1}
.rc-room-trigger .rc-chat-title {margin:0}
.rc-room-chevron {color:var(--wb-muted-fg);font-size:11px}
.rc-root .rc-room-status {flex:none;white-space:nowrap;padding:3px 7px;border:0;border-radius:999px;font-size:10px;color:var(--wb-muted-fg);background:var(--wb-surface-2)}
.rc-room-status[data-state="daemon"] {color:var(--wb-ok)}
.rc-room-status[data-state="unlimited"],.rc-room-status[data-warning="true"] {color:var(--wb-warn)}
.rc-root .rc-room-status[data-state="stopped"] {color:var(--wb-fail);background:color-mix(in srgb,var(--wb-fail) 12%,var(--wb-card))}
.rc-room-panel-backdrop {position:absolute;inset:100% 0 auto;height:calc(100dvh - 48px);z-index:60;background:#0003}
.rc-room-panel {margin:4px 8px 0 auto;width:min(420px,calc(100% - 16px));max-height:min(70dvh,600px);overflow:auto;overscroll-behavior:contain;padding:12px;border:0;border-radius:12px;background:var(--wb-card);box-shadow:var(--wb-shadow-hi)}
.rc-room-section {display:flex;flex-direction:column;gap:8px;margin:8px 0 16px}
.rc-room-section h4 {margin:0;font-size:11px;color:var(--wb-muted-fg)}
.rc-room-panel .rc-member-bar {display:flex;flex-direction:column;flex-wrap:nowrap;max-height:none;overflow:visible}
.rc-room-panel .rc-member-pill {display:flex;border-radius:8px;padding:8px;box-shadow:none}
.rc-room-panel .rc-member-text {flex:1;max-width:none;white-space:normal;overflow-wrap:anywhere}
.rc-room-panel .rc-member-remove {flex:none;min-width:28px;min-height:28px}
.rc-room-panel .rc-forward-controls {display:flex;flex-wrap:nowrap}
.rc-room-close {float:right}
.rc-flush-bar,.rc-loop-banner,.rc-gap-banner {padding:4px 10px;gap:6px;flex-wrap:nowrap;min-width:0;font-size:11px}
.rc-flush-bar button,.rc-loop-banner button {white-space:nowrap;padding:4px 7px}
.rc-flush-bar>span,.rc-loop-title,.rc-gap-text {min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-mobile-shell .rc-gap-banner {margin:4px 10px 0;flex-wrap:nowrap;align-items:center}
.rc-mobile-shell .rc-gap-text {min-width:0}
.rc-gap-text span {white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
`;

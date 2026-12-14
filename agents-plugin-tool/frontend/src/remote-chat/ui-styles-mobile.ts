export const mobileCSS = `

.rc-mobile-back,.rc-chat-more,.rc-mob-tabbar {display:none}
.rc-tablet-sw-notice {position:absolute;z-index:20;bottom:12px;right:12px;width:min(320px,calc(100% - 320px));display:flex;align-items:center;gap:6px}
.rc-root[data-layout="mobile"] .rc-tablet-sw-notice {display:none}
.rc-settings {display:flex;flex-direction:column;gap:12px}
.rc-settings-group {background:var(--wb-surface-1);border-radius:12px;padding:12px 14px;display:flex;flex-direction:column;gap:10px;box-shadow:var(--wb-shadow)}
.rc-settings-heading {font-size:11px;font-weight:800;color:var(--wb-muted-fg)}
.rc-setting-row {display:flex;align-items:center;justify-content:space-between;gap:8px}
.rc-settings-theme {display:grid;grid-template-columns:repeat(2,1fr);gap:4px;padding:3px;background:var(--wb-surface-2);border-radius:10px}
.rc-settings-theme button {padding:7px 12px;border-radius:8px;font-size:12.5px;font-weight:600;color:var(--wb-muted-fg)}
.rc-settings-theme button[aria-pressed="true"] {background:var(--wb-surface-1);color:var(--wb-primary);box-shadow:var(--wb-shadow)}
.rc-diag {font-size:11px;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-paired-pcs {display:flex;flex-direction:column;gap:6px}
.rc-paired-pc {padding:8px;border-radius:8px;background:var(--wb-surface-2)}
.rc-root[data-layout="mobile"] {border-radius:0}
.rc-mobile-shell {position:relative;display:block;width:100%;height:100%;overflow:hidden;background:var(--wb-bg)}
.rc-mobile-shell .rc-icon-rail {display:none}
.rc-mobile-shell .rc-mid-col {position:absolute;inset:0;display:flex;background:var(--wb-bg)}
.rc-mobile-shell .rc-mid-header {height:48px;background:var(--wb-surface-1);padding:0 12px 0 16px}
.rc-mobile-shell .rc-mid-title {font-size:16px;font-weight:800}
.rc-mobile-shell .rc-mid-scroll {padding:8px 10px 14px}
.rc-mobile-shell .rc-mob-tabbar {display:grid;grid-template-columns:repeat(3,1fr);flex:none;height:calc(56px + env(safe-area-inset-bottom));padding:4px 12px calc(2px + env(safe-area-inset-bottom));background:var(--wb-surface-1)}
.rc-mob-tabbar .rc-rail-btn {width:100%;height:46px;font-size:10px!important}
.rc-mobile-shell .rc-mob-chat-screen {position:absolute;inset:0;z-index:5;transform:translateX(100%);visibility:hidden;transition:transform .24s cubic-bezier(.22,.8,.22,1);background:var(--wb-bg)}
.rc-mobile-shell[data-pane="chat"] .rc-mob-chat-screen {transform:translateX(0);visibility:visible}
.rc-mobile-shell[data-pane="chat"] .rc-mid-col {visibility:hidden;pointer-events:none}
.rc-mobile-shell .rc-mobile-back,.rc-mobile-shell .rc-chat-more {display:inline-grid}
.rc-mobile-shell .rc-chat-header {padding:8px 10px 8px 6px;min-height:52px}
.rc-mobile-shell .rc-chat-hd-actions {display:none}
.rc-mobile-shell .rc-chat-title {font-size:14px}
.rc-mobile-shell .rc-chat-subtitle {font-size:10.5px}
.rc-mobile-shell .rc-composer {padding:8px 10px calc(10px + env(safe-area-inset-bottom))}
.rc-mobile-shell .rc-gap-banner {margin:8px 10px 0;gap:6px;flex-wrap:wrap}
.rc-mobile-shell .rc-gap-text {min-width:160px}
.rc-mobile-shell .rc-member-bar {max-height:56px;overflow:auto}
.rc-mobile-shell .rc-empty {padding:14px}
.rc-mobile-shell .rc-empty-card {padding:22px 18px}
.rc-mobile-shell .rc-serve-main {position:absolute;inset:0;z-index:6}
@media (max-width:767px) {.rc-root[data-layout="mobile"] .rc-modal-backdrop {align-items:flex-end;padding:10px 10px calc(10px + env(safe-area-inset-bottom))}.rc-mobile-shell .rc-msg-row {max-width:96%}.rc-mobile-shell .rc-msg-human {max-width:88%}}
.rc-mobile-shell .rc-messages {padding:12px 10px 14px;gap:12px}
@media(prefers-reduced-motion:reduce) {.rc-mobile-shell .rc-mob-chat-screen {transition:none}.rc-holding::before {transform:scaleX(1)}}

.rc-root .rc-settings-group > button:not(.rc-primary),.rc-root .rc-setting-row button:not(.rc-primary) {background:var(--wb-surface-2);color:var(--wb-fg);border-radius:9px;padding:8px 14px;font-size:12.5px;font-weight:600}
.rc-root .rc-settings-group > button:not(.rc-primary):hover:not(:disabled),.rc-root .rc-setting-row button:not(.rc-primary):hover:not(:disabled) {background:var(--wb-surface-3)}
`;

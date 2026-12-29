export const attachmentsCSS = `
.rc-att-list {display:flex;flex-direction:column;gap:6px;margin-top:6px;white-space:normal}
.rc-att-card {display:flex;align-items:center;gap:8px;min-width:0;max-width:min(320px,100%);padding:7px 9px;border-radius:10px;background:var(--wb-surface-2);color:var(--wb-fg);font-size:11.5px}
.rc-att-card[data-kind="image"]:is([data-state="idle"],[data-state="loading"],[data-state="image"]) {flex-direction:column;align-items:stretch;padding:4px;gap:4px}
.rc-att-card[data-state="expired"],.rc-att-card[data-state="rejected"],.rc-att-card[data-state="unavailable"] {background:color-mix(in srgb,var(--wb-warn) 12%,var(--wb-surface-2))}
.rc-att-card > .rc-icon {flex:none;color:var(--wb-muted-fg)}
.rc-root .rc-att-image {position:relative;display:block;padding:0;border-radius:8px;overflow:hidden;background:var(--wb-surface-3);cursor:zoom-in;line-height:0}
.rc-att-image img {display:block;max-width:100%;max-height:240px;width:auto;height:auto;object-fit:contain;margin:0 auto}
.rc-root .rc-att-placeholder {min-height:72px;flex:auto;cursor:default;display:flex;align-items:center;justify-content:center}
.rc-att-card[data-kind="image"]:is([data-state="idle"],[data-state="loading"]) > .rc-att-info {flex:none}
.rc-att-placeholder img {position:absolute;inset:0;width:100%;height:100%;max-height:none;object-fit:cover;filter:blur(8px);transform:scale(1.08);opacity:.75}
.rc-att-placeholder .rc-att-status {position:relative;padding:3px 8px;border-radius:999px;background:var(--wb-surface-1);line-height:1.4}
.rc-att-info {display:flex;flex-direction:column;gap:1px;min-width:0;flex:1}
.rc-att-name {font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-att-meta {font-size:10.5px;color:var(--wb-subtle-fg);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-att-card[data-kind="image"] > .rc-att-info {padding:0 4px 2px}
.rc-att-actions {display:inline-flex;align-items:center;gap:6px;flex:none;flex-wrap:wrap;justify-content:flex-end}
.rc-att-status {font-size:10.5px;color:var(--wb-muted-fg);white-space:normal;overflow-wrap:anywhere}
.rc-att-card[data-state="expired"] .rc-att-status,.rc-att-card[data-state="rejected"] .rc-att-status,.rc-att-card[data-state="unavailable"] .rc-att-status {color:var(--wb-warn)}
.rc-root .rc-att-download {display:inline-flex;align-items:center;justify-content:center;color:var(--wb-primary)}
.rc-composer {flex-wrap:wrap}
.rc-composer > .rc-composer-well {flex:1 1 0;min-width:0}
.rc-att-tray {flex:1 0 100%;display:flex;flex-direction:column;gap:6px;min-width:0}
.rc-att-chips {display:flex;flex-wrap:wrap;gap:6px}
.rc-att-chips:empty {display:none}
.rc-att-chip {display:inline-flex;align-items:center;gap:6px;max-width:min(260px,100%);padding:4px 4px 4px 6px;border-radius:10px;background:var(--wb-surface-2);font-size:11.5px}
.rc-att-chip > .rc-icon {flex:none;color:var(--wb-muted-fg)}
.rc-att-chip-thumb {width:32px;height:32px;flex:none;border-radius:6px;object-fit:cover;background:var(--wb-surface-3)}
.rc-root .rc-att-remove {flex:none}
.rc-att-progress {font-size:11px;color:var(--wb-muted-fg)}
.rc-att-error {margin:0;font-size:11px;line-height:1.45;color:var(--wb-danger);white-space:pre-line;overflow-wrap:anywhere}
.rc-root .rc-att-button {flex:none;align-self:flex-end}
.rc-root .rc-att-button:disabled {opacity:.45;cursor:not-allowed}
.rc-chat-col.rc-file-drop::after {content:"";position:absolute;inset:6px;border:2px dashed var(--wb-primary);border-radius:12px;pointer-events:none;background:color-mix(in srgb,var(--wb-primary) 8%,transparent)}
.rc-root .rc-modal-card.rc-lightbox-card {width:min(960px,100%);max-height:94%}
.rc-lightbox {display:flex;flex-direction:column;gap:8px;min-height:0}
.rc-lightbox-bar {display:flex;gap:6px;align-items:center;justify-content:flex-end;flex-wrap:wrap}
.rc-lightbox-download {display:inline-flex;align-items:center;gap:4px;text-decoration:none;color:var(--wb-fg)}
.rc-lightbox-stage {touch-action:none;user-select:none;-webkit-user-select:none;overflow:hidden;max-height:72vh;border-radius:10px;background:var(--wb-surface-2);display:flex;align-items:center;justify-content:center;min-height:120px}
.rc-lightbox-img {display:block;cursor:zoom-in}
.rc-lightbox-img {max-width:100%;max-height:70vh;object-fit:contain}
.rc-lightbox[data-zoom="actual"] .rc-lightbox-img {cursor:grab}
.rc-lightbox-stage .rc-att-status {margin:0;padding:20px}
.rc-root[data-mode="mobile"].rc-lightbox-open {border-radius:0}
.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop {align-items:stretch;padding:0}
/* The standalone mount pads the entire chat for the safe area. Extend only the stage behind it. */
#rc-pwa-root > .rc-root[data-mode="mobile"].rc-lightbox-open {overflow:visible}
#rc-pwa-root > .rc-root[data-mode="mobile"] .rc-lightbox-backdrop {inset:calc(0px - env(safe-area-inset-top)) calc(0px - env(safe-area-inset-right)) calc(0px - env(safe-area-inset-bottom)) calc(0px - env(safe-area-inset-left))}
.rc-root[data-mode="mobile"] .rc-modal-card.rc-lightbox-card {position:relative;width:100%;height:100%;max-height:none;padding:0;gap:0;border-radius:0;box-shadow:none;overflow:hidden}
.rc-root[data-mode="mobile"] .rc-lightbox-card > .rc-modal-error:empty {display:none}
.rc-root[data-mode="mobile"] .rc-lightbox {position:absolute;inset:0;display:block}
.rc-root[data-mode="mobile"] .rc-lightbox-stage {width:100%;height:100%;min-height:0;max-height:none;border-radius:0}
.rc-root[data-mode="mobile"] .rc-lightbox-img {flex:none;max-width:100%;max-height:100%}
.rc-root[data-mode="mobile"] .rc-lightbox-card .rc-modal-head,
.rc-root[data-mode="mobile"] .rc-lightbox-bar {position:absolute;z-index:1;left:0;right:0;padding:8px calc(12px + env(safe-area-inset-right)) 8px calc(12px + env(safe-area-inset-left));background:color-mix(in srgb,var(--wb-surface-1) 90%,transparent)}
.rc-root[data-mode="mobile"] .rc-lightbox-card .rc-modal-head {top:0;padding-top:calc(8px + env(safe-area-inset-top))}
.rc-root[data-mode="mobile"] .rc-lightbox-card .rc-modal-title {overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-root[data-mode="mobile"] .rc-lightbox-bar {bottom:0;padding-bottom:calc(8px + env(safe-area-inset-bottom));justify-content:center}
.rc-root[data-mode="mobile"] .rc-lightbox-card .rc-chip-btn {min-height:44px;max-width:100%;background:var(--wb-surface-3)}
.rc-apv-banner {flex:none;margin:10px 14px 0;padding:8px 10px 8px 12px;border-radius:10px;background:color-mix(in srgb,var(--wb-primary) 13%,var(--wb-surface-1));display:flex;align-items:center;gap:9px;font-size:11.5px;line-height:1.45;color:var(--wb-fg)}
.rc-apv-banner > .rc-icon {flex:none;color:var(--wb-primary)}
.rc-apv-banner-text {flex:1;min-width:0;font-weight:600}
.rc-list-pane > .rc-apv-banner {margin:8px 8px 0}
.rc-root[data-layout="tablet"] .rc-list-pane > .rc-apv-banner {display:none}
.rc-apv-panel {display:flex;flex-direction:column;gap:8px}
.rc-apv-list {display:flex;flex-direction:column;gap:8px}
.rc-apv-card {display:flex;flex-direction:column;gap:6px;padding:10px 12px;border-radius:12px;background:var(--wb-surface-2);font-size:12px;line-height:1.45}
.rc-apv-card.is-resolved {opacity:.8}
.rc-apv-card.is-resolved .rc-apv-files,.rc-apv-card.is-resolved .rc-apv-preview,.rc-apv-card.is-resolved .rc-apv-expiry {display:none}
.rc-apv-card p {margin:0;overflow-wrap:anywhere}
.rc-apv-head {display:flex;align-items:center;gap:8px}
.rc-apv-route {display:flex;flex-wrap:wrap;align-items:center;gap:4px;flex:1;min-width:0}
.rc-apv-pc {padding:2px 8px;border-radius:999px;background:color-mix(in srgb,var(--rc-host-color,var(--wb-primary)) 22%,var(--wb-card));color:var(--wb-fg);font-size:11px;font-weight:700;max-width:160px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rc-apv-arrow {color:var(--wb-muted-fg)}
.rc-apv-status {flex:none;font-size:10.5px;font-weight:700;color:var(--wb-muted-fg)}
.rc-apv-card[data-status="pending_approval"] .rc-apv-status {color:var(--wb-warn)}
.rc-apv-card[data-status="approved"] .rc-apv-status,.rc-apv-card[data-status="delivered"] .rc-apv-status {color:var(--wb-primary)}
.rc-apv-card[data-status="denied"] .rc-apv-status,.rc-apv-card[data-status="failed"] .rc-apv-status {color:var(--wb-danger)}
.rc-apv-sessions,.rc-apv-room,.rc-apv-expiry,.rc-apv-outcome {color:var(--wb-muted-fg);font-size:11px}
.rc-apv-preview {padding:6px 8px;border-radius:8px;background:var(--wb-surface-1);white-space:pre-wrap;max-height:6.5em;overflow:hidden}
.rc-apv-files {list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:4px}
.rc-apv-file {display:flex;align-items:center;gap:8px;min-width:0;padding:4px 6px;border-radius:8px;background:var(--wb-surface-1)}
.rc-apv-file > .rc-icon {flex:none;color:var(--wb-muted-fg)}
.rc-apv-thumb {width:36px;height:36px;flex:none;border-radius:6px;object-fit:cover}
.rc-root .rc-apv-sha {flex:none;max-width:45%;padding:2px 6px;border-radius:6px;background:var(--wb-surface-3);font-family:ui-monospace,monospace;font-size:10px!important;color:var(--wb-muted-fg);overflow-wrap:anywhere;text-align:left}
.rc-apv-actions {display:flex;gap:6px;justify-content:flex-end}
.rc-apv-actions button:disabled {opacity:.55;cursor:progress}
.rc-apv-error {color:var(--wb-danger)!important;font-size:11px}
@media (max-width:767px) {
.rc-root[data-layout="mobile"] .rc-att-card {max-width:100%}
.rc-root[data-layout="mobile"] .rc-att-image img {max-height:200px}
.rc-root[data-layout="mobile"] .rc-att-chip {max-width:100%}
.rc-root[data-layout="mobile"] .rc-apv-actions button {flex:1;padding:9px 12px}
.rc-root[data-layout="mobile"] .rc-apv-sha {max-width:100%}
.rc-root[data-layout="mobile"] .rc-apv-file {flex-wrap:wrap}
}
`;

export const roomsCSS = `
.rc-room-mode {display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px;font-size:11.5px}
.rc-room-mode-label {padding:3px 9px;border-radius:999px;background:var(--wb-surface-2);color:var(--wb-muted-fg);font-weight:600}
.rc-room-mode[data-mode="daemon"] .rc-room-mode-label {background:color-mix(in srgb,var(--wb-primary) 14%,var(--wb-surface-2));color:var(--wb-fg)}
.rc-room-mode-note {flex-basis:100%;margin:0;color:var(--wb-muted-fg);line-height:1.45;overflow-wrap:anywhere}
.rc-msg-badge {display:inline-block;align-self:flex-start;margin-top:5px;padding:2px 8px;border-radius:999px;background:color-mix(in srgb,var(--wb-warn) 14%,var(--wb-surface-2));color:var(--wb-fg);font-size:10.5px;font-weight:600;line-height:1.35;white-space:normal;overflow-wrap:anywhere}
.rc-msg-gap {color:var(--wb-subtle-fg);background:transparent;box-shadow:none;font-style:italic}
`;

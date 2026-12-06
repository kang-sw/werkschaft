export const meshCSS = `
.rc-mesh-card {display:flex;flex-direction:column;gap:10px}
.rc-mesh-card [hidden],.rc-mesh-pause [hidden] {display:none!important}
.rc-mesh-state {display:flex;flex-wrap:wrap;align-items:center;gap:8px;margin:0}
.rc-mesh-list {display:flex;flex-direction:column;gap:6px}
.rc-mesh-breaker {display:flex;flex-wrap:wrap;align-items:center;gap:6px 10px;padding:6px 10px;border-radius:8px;background:var(--wb-surface-2);font-size:12.5px;overflow-wrap:anywhere}
.rc-mesh-breaker > :first-child {flex:1 1 12em}
.rc-mesh-pause {padding:8px 10px;border-radius:10px;background:var(--wb-surface-1)}
.rc-mesh-notices {position:absolute;top:12px;left:12px;right:12px;z-index:99;display:flex;flex-direction:column;gap:6px;pointer-events:none}
.rc-mesh-notices[hidden] {display:none}
.rc-mesh-notice {position:static;pointer-events:auto;background:var(--wb-surface-3);font-size:12.5px;line-height:1.45}
`;

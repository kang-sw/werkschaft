// The classic bundle exposes these synchronous entry points on window.WsSessionControls.
export { mount, permissionCount } from "./lib/session-controls-panel.ts";
export { composer, rail, ownerFor } from "./lib/session-controls-live.ts";
export { createDraft } from "./lib/session-controls-draft.ts";

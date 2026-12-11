// Entry of the session telemetry modal: the context bar (context-bar-morph.ts)
// dispatches SESSION_USAGE_OPEN_EVENT, and this module opens a dialog with the
// session tree's token usage (GET /s/{id}/usage, recursive over descendants).
// The dialog lives on <body>, outside #r-ctx, so SSE swaps of the context bar
// keep it open with its range, scroll, and focus. Its harness -> model table
// is View D's (WsUsage.tokenViewD in usage-token-view-d.js), so both surfaces
// format and sort identically. One fetch per open; no polling.
import { mount } from "./lib/session-usage-modal.ts";

export { mount } from "./lib/session-usage-modal.ts";

mount(document);

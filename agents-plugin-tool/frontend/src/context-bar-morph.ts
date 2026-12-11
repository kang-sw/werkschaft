// Entry of the session page's morphing context bar (lib/context-bar-morph.ts),
// loaded as a module after the page's classic scripts. All labels arrive
// server-rendered in #r-ctx, so the controller needs no translation table.
import { mount } from "./lib/context-bar-morph.ts";

export { mount } from "./lib/context-bar-morph.ts";
export { SESSION_USAGE_OPEN_EVENT } from "./lib/session-usage-events.ts";

mount(document);

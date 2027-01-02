// Entry of the conversation whiteboard panel preview overflow-gating module
// (lib/wbupdate-preview-overflow.ts), loaded as a standalone ES module by the
// session page outside dashboardScriptFiles.
import { mount } from "./lib/wbupdate-preview-overflow.ts";

export { isOverflowing, mount } from "./lib/wbupdate-preview-overflow.ts";

if (typeof document !== "undefined") mount(document);

// Entry of the top bar's live branch diff (lib/topbar-git-diff.ts), loaded
// as a module by the session page after its classic scripts, so the page's
// translation table (window.wsT) is in place.
import { mount } from "./lib/topbar-git-diff.ts";

export { diffParts, diffTitle, mount, readGitData } from "./lib/topbar-git-diff.ts";

declare global {
  interface Window { wsT: (key: string, ...args: (string | number)[]) => string }
}

mount(document, (key, ...args) => window.wsT(key, ...args));

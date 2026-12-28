// The top bar's live branch diff: beside the head region's branch pill it
// draws what the daemon's git read of the session root found, from the git
// region's hidden data carrier (#gitdata, gitbadge.go). It reads no git and
// polls nothing: every change arrives as a region swap on the page's stream,
// which the observers below follow. The indicator patches by key, so a swap
// that changes nothing it shows writes nothing (each write refits the strip,
// rail.js topFit); a clean, in-sync tree with no operation in progress takes
// it out of the strip.

export interface GitDiffData {
  upstream: string;
  ahead: number;
  behind: number;
  staged: number;
  modified: number;
  untracked: number;
  conflicted: number;
  added: number;
  deleted: number;
  op: string;
}

export interface DiffPart {
  cls: string;
  text: string;
}

export type Translate = (key: string, ...args: (string | number)[]) => string;

const count = (el: Element, name: string): number => {
  const n = Number(el.getAttribute(name));
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
};

// readGitData reads the carrier of an ok read; any other state (pending,
// failed, norepo) or no carrier at all shows nothing.
export function readGitData(el: Element | null): GitDiffData | null {
  if (!el || el.getAttribute("data-state") !== "ok") return null;
  return {
    upstream: el.getAttribute("data-upstream") || "",
    ahead: count(el, "data-ahead"),
    behind: count(el, "data-behind"),
    staged: count(el, "data-staged"),
    modified: count(el, "data-modified"),
    untracked: count(el, "data-untracked"),
    conflicted: count(el, "data-conflicted"),
    added: count(el, "data-add"),
    deleted: count(el, "data-del"),
    op: el.getAttribute("data-op") || "",
  };
}

// diffParts is the indicator's content in its fixed order, every zero
// omitted: +added -deleted lines, *edited files (unstaged and staged
// entries; an unmerged one counts as unstaged), ?untracked, ↑ahead,
// ↓behind, then the operation in progress and the unmerged count as pills.
export function diffParts(d: GitDiffData): DiffPart[] {
  const parts: DiffPart[] = [];
  const push = (n: number, cls: string, text: string): void => {
    if (n > 0) parts.push({ cls, text });
  };
  push(d.added, "gd-add", "+" + d.added);
  push(d.deleted, "gd-del", "-" + d.deleted);
  push(d.modified + d.staged, "gd-edit", "*" + (d.modified + d.staged));
  push(d.untracked, "gd-new", "?" + d.untracked);
  push(d.ahead, "gd-ahead", "↑" + d.ahead);
  push(d.behind, "gd-behind", "↓" + d.behind);
  if (d.op) parts.push({ cls: "gd-op", text: d.op });
  push(d.conflicted, "gd-op gd-conflict", "conflict " + d.conflicted);
  return parts;
}

// diffTitle is the indicator's hover text: the line counts, the file
// breakdown, the operation and conflicts, and the upstream standing, one
// per line, each only when it has something to say.
export function diffTitle(d: GitDiffData, t: Translate): string {
  const lines: string[] = [];
  if (d.added || d.deleted) lines.push(t("js.git.wt.lines", d.added, d.deleted));
  const files = d.staged + d.modified + d.untracked;
  if (files) lines.push(t("js.git.wt.aria", files, d.staged, d.modified, d.untracked));
  if (d.op) lines.push(d.op);
  if (d.conflicted) lines.push("conflict " + d.conflicted);
  if (d.upstream && (d.ahead || d.behind)) lines.push(d.upstream + " " + t("js.git.ref.ab", d.ahead, d.behind));
  return lines.join("\n");
}

const worktreeKeyOf = (el: Element | null): string => {
  const value = el?.getAttribute("data-worktree-key") ?? "";
  return value.trim() ? value : "";
};

const mounted = new WeakMap<Document, () => void>();

// mount installs the indicator in doc's head region and returns its
// teardown. A document without the head and git regions (the IDE shell,
// which mirrors a frame's head with the indicator in it; the index) gets
// nothing. While #gitdata is pending, the last displayed indicator is held
// only for an exact nonempty match of data-worktree-key; any mismatch,
// missing/blank identity, clean ok, failed, norepo, or missing branch/carrier
// clears and invalidates the hold immediately.
export function mount(doc: Document, t: Translate): () => void {
  const existing = mounted.get(doc);
  if (existing) return existing;
  const head = doc.getElementById("r-head"), git = doc.getElementById("r-git");
  if (!head || !git) return () => {};
  const el = doc.createElement("span");
  el.className = "tph tph-gdiff";
  let key = "";
  let worktreeKey = "";
  // The shell mirrors head.innerHTML, so keep the join on the pill itself.
  // A matching pending read retains both the parts and their visibility.
  let joined: Element | null = null;
  let visibility = "wide";
  const place = (branch: Element | null): void => {
    if (joined !== branch) {
      joined?.removeAttribute("data-gdiff");
      joined = branch;
    }
    if (!branch) return;
    if (branch.getAttribute("data-gdiff") !== visibility) branch.setAttribute("data-gdiff", visibility);
    if (branch.nextElementSibling !== el) branch.after(el);
  };
  const clear = (): void => {
    worktreeKey = "";
    place(null);
    if (el.parentNode) el.remove();
  };
  const sync = (): void => {
    const branch = head.querySelector(":scope > .tph-branch");
    const carrier = git.querySelector("#gitdata");
    if (!branch || !carrier) {
      clear();
      return;
    }
    const carrierKey = worktreeKeyOf(carrier);
    if (carrier.getAttribute("data-state") === "pending") {
      if (!worktreeKey || carrierKey !== worktreeKey) {
        clear();
        return;
      }
      place(branch);
      return;
    }
    const data = readGitData(carrier);
    const parts = data ? diffParts(data) : [];
    if (!data || !parts.length) {
      clear();
      return;
    }
    visibility = data.modified || data.staged || data.op || data.conflicted ? "all" : "wide";
    place(branch);
    worktreeKey = carrierKey;
    const title = diffTitle(data, t);
    const next = parts.map(p => p.cls + "\u0000" + p.text).join("\u0001") + "\u0002" + title;
    if (next === key) return;
    key = next;
    el.replaceChildren(...parts.map(p => {
      const b = doc.createElement("b");
      b.className = p.cls;
      b.textContent = p.text;
      return b;
    }));
    el.title = title;
  };
  // A head swap replaces the region's children (the pill with them), a git
  // swap the carrier; an in-place attribute patch of the carrier counts too.
  const observer = new MutationObserver(sync);
  observer.observe(head, { childList: true });
  observer.observe(git, { childList: true, subtree: true, attributes: true });
  sync();
  const destroy = (): void => {
    observer.disconnect();
    clear();
    mounted.delete(doc);
  };
  mounted.set(doc, destroy);
  return destroy;
}

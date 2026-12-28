import test from "node:test";
import assert from "node:assert/strict";
import { diffParts, diffTitle, mount, readGitData } from "./lib/topbar-git-diff.ts";
import type { GitDiffData, Translate } from "./lib/topbar-git-diff.ts";

// A fake DOM just wide enough for the module: elements with attributes,
// ordered children and the sibling walks the indicator uses, plus a
// MutationObserver stub whose callbacks a test fires by hand after a swap.
class FakeEl {
  tagName = "";
  id = "";
  className = "";
  textContent = "";
  title = "";
  parentNode: FakeEl | null = null;
  children: FakeEl[] = [];
  attrs = new Map<string, string>();
  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }
  setAttribute(name: string, value: string): void {
    this.attrs.set(name, value);
  }
  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }
  append(...kids: FakeEl[]): void {
    for (const kid of kids) {
      kid.remove();
      kid.parentNode = this;
      this.children.push(kid);
    }
  }
  replaceChildren(...kids: FakeEl[]): void {
    for (const kid of this.children) kid.parentNode = null;
    this.children = [];
    this.append(...kids);
  }
  remove(): void {
    const p = this.parentNode;
    if (!p) return;
    p.children.splice(p.children.indexOf(this), 1);
    this.parentNode = null;
  }
  after(node: FakeEl): void {
    const p = this.parentNode!;
    node.remove();
    node.parentNode = p;
    p.children.splice(p.children.indexOf(this) + 1, 0, node);
  }
  get nextElementSibling(): FakeEl | null {
    const p = this.parentNode;
    return p ? p.children[p.children.indexOf(this) + 1] ?? null : null;
  }
  walk(): FakeEl[] {
    return this.children.flatMap(c => [c, ...c.walk()]);
  }
  querySelector(sel: string): FakeEl | null {
    if (sel === ":scope > .tph-branch") return this.children.find(c => c.className.split(" ").includes("tph-branch")) ?? null;
    if (sel.startsWith("#")) return this.walk().find(c => c.id === sel.slice(1)) ?? null;
    throw new Error("unsupported selector " + sel);
  }
}

const observers: (() => void)[] = [];
let observed = 0;
class FakeObserver {
  cb: () => void;
  constructor(cb: () => void) {
    this.cb = cb;
    observers.push(cb);
  }
  observe(): void {
    observed++;
  }
  disconnect(): void {
    observers.splice(observers.indexOf(this.cb), 1);
  }
}
(globalThis as { MutationObserver?: unknown }).MutationObserver = FakeObserver;
const fire = (): void => observers.forEach(cb => cb());

const el = (tag: string, props: Partial<Pick<FakeEl, "id" | "className">> = {}, attrs: Record<string, string> = {}): FakeEl => {
  const e = new FakeEl();
  e.tagName = tag;
  Object.assign(e, props);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  return e;
};

function page(attrs: Record<string, string>) {
  const head = el("div", { id: "r-head" }), git = el("div", { id: "r-git" });
  const branch = el("span", { className: "tph tph-branch" });
  head.append(el("span", { className: "tph tph-dir" }), branch, el("span", { className: "tph tph-tail" }));
  const data = el("span", { id: "gitdata" }, { "data-state": "ok", ...attrs });
  git.append(data);
  const all = [head, git];
  const doc = {
    getElementById: (id: string) => all.find(e => e.id === id) ?? null,
    createElement: (tag: string) => el(tag),
  } as unknown as Document;
  const indicator = (): FakeEl | null => head.children.find(c => c.className === "tph tph-gdiff") ?? null;
  return { doc, head, git, branch, data, indicator };
}

const t: Translate = (key, ...args) => key + "(" + args.join(",") + ")";
const data = (over: Partial<GitDiffData> = {}): GitDiffData => ({
  upstream: "", ahead: 0, behind: 0, staged: 0, modified: 0, untracked: 0, conflicted: 0, added: 0, deleted: 0, op: "", ...over,
});
const texts = (e: FakeEl | null): string[] => (e ? e.children.map(c => c.className + ":" + c.textContent) : []);

test("parts keep their fixed order and drop every zero", () => {
  const full = data({ added: 12, deleted: 3, modified: 2, staged: 1, untracked: 4, ahead: 5, behind: 6, op: "merging", conflicted: 2 });
  assert.deepEqual(diffParts(full).map(p => p.text), ["+12", "-3", "*3", "?4", "↑5", "↓6", "merging", "conflict 2"]);
  assert.deepEqual(diffParts(full).map(p => p.cls), ["gd-add", "gd-del", "gd-edit", "gd-new", "gd-ahead", "gd-behind", "gd-op", "gd-op gd-conflict"]);
  assert.deepEqual(diffParts(data({ staged: 2, behind: 1 })).map(p => p.text), ["*2", "↓1"]);
  assert.deepEqual(diffParts(data({ op: "rebasing" })), [{ cls: "gd-op", text: "rebasing" }]);
  assert.deepEqual(diffParts(data()), []);
});

test("the carrier reads only an ok state and clamps junk to zero", () => {
  const ok = el("span", {}, { "data-state": "ok", "data-modified": "2", "data-add": "7", "data-del": "-1", "data-ahead": "x", "data-op": "bisecting" });
  assert.deepEqual(readGitData(ok as unknown as Element), data({ modified: 2, added: 7, op: "bisecting" }));
  for (const state of ["pending", "failed", "norepo"]) {
    assert.equal(readGitData(el("span", {}, { "data-state": state, "data-modified": "3" }) as unknown as Element), null);
  }
  assert.equal(readGitData(null), null);
});

test("the tooltip breaks down lines, files, operation and upstream standing", () => {
  assert.equal(diffTitle(data({ added: 4, deleted: 1, staged: 1, modified: 2, untracked: 3, op: "merging", conflicted: 1, upstream: "origin/main", ahead: 2 }), t),
    "js.git.wt.lines(4,1)\njs.git.wt.aria(6,1,2,3)\nmerging\nconflict 1\norigin/main js.git.ref.ab(2,0)");
  assert.equal(diffTitle(data({ upstream: "origin/main" }), t), "");
  assert.equal(diffTitle(data({ behind: 1 }), t), "");
});

test("mount draws beside the branch pill, hides a clean tree and follows live swaps", () => {
  const p = page({ "data-upstream": "origin/main", "data-modified": "1", "data-add": "3", "data-ahead": "2" });
  const destroy = mount(p.doc, t);
  assert.equal(observed, 2);
  assert.equal(p.branch.nextElementSibling, p.indicator());
  assert.deepEqual(texts(p.indicator()), ["gd-add:+3", "gd-edit:*1", "gd-ahead:↑2"]);
  assert.equal(p.indicator()!.title, "js.git.wt.lines(3,0)\njs.git.wt.aria(1,0,1,0)\norigin/main js.git.ref.ab(2,0)");
  assert.equal(mount(p.doc, t), destroy, "a second mount reuses the first");

  // An in-place patch of the carrier redraws; an unchanged one writes nothing.
  p.data.setAttribute("data-conflicted", "1");
  p.data.setAttribute("data-op", "merging");
  fire();
  assert.deepEqual(texts(p.indicator()), ["gd-add:+3", "gd-edit:*1", "gd-ahead:↑2", "gd-op:merging", "gd-op gd-conflict:conflict 1"]);
  const first = p.indicator()!.children[0];
  fire();
  assert.equal(p.indicator()!.children[0], first);

  // A clean, in-sync tree takes the indicator out of the strip.
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-upstream": "origin/main" }));
  fire();
  assert.equal(p.indicator(), null);
  assert.equal(p.head.children.length, 3);

  // A git swap with new counts brings it back.
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-untracked": "2", "data-behind": "1" }));
  fire();
  assert.deepEqual(texts(p.indicator()), ["gd-new:?2", "gd-behind:↓1"]);

  // A head swap replaces the pill; the indicator follows the new one.
  const branch = el("span", { className: "tph tph-branch" });
  p.head.replaceChildren(branch, el("span", { className: "tph tph-tail" }));
  fire();
  assert.equal(branch.nextElementSibling, p.indicator());
  assert.deepEqual(texts(p.indicator()), ["gd-new:?2", "gd-behind:↓1"]);

  // A failed read or a head without a pill shows nothing.
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "failed" }));
  fire();
  assert.equal(p.indicator(), null);
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-staged": "1" }));
  p.head.replaceChildren(el("span", { className: "tph tph-tail" }));
  fire();
  assert.equal(p.indicator(), null);

  destroy();
  assert.equal(observers.length, 0);
});

test("mount reattaches the same indicator across matching pending head and git swaps", (ctx) => {
  const p = page({ "data-worktree-key": "key-a", "data-modified": "1" });
  const destroy = mount(p.doc, t);
  ctx.after(destroy);
  const indicator = p.indicator()!;
  const firstPart = indicator.children[0];
  const branch = el("span", { className: "tph tph-branch" });
  p.head.replaceChildren(branch, el("span", { className: "tph tph-tail" }));
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "pending", "data-worktree-key": "key-a" }));

  fire();
  assert.equal(p.indicator(), indicator, "pending keeps the existing indicator node");
  assert.equal(indicator.children[0], firstPart, "pending does not rebuild indicator children");
  assert.equal(branch.nextElementSibling, indicator, "the indicator follows the replacement branch");
  assert.equal(p.branch.getAttribute("data-gdiff"), null);
  assert.equal(branch.getAttribute("data-gdiff"), "all");
});

test("branch joins only the widths that show its current diff, including after a head swap", (ctx) => {
  const p = page({ "data-add": "2", "data-del": "1", "data-ahead": "3", "data-behind": "1", "data-untracked": "4" });
  const destroy = mount(p.doc, t);
  ctx.after(destroy);
  assert.equal(p.branch.getAttribute("data-gdiff"), "wide");
  for (const name of ["modified", "staged", "op", "conflicted"]) {
    p.data.setAttribute("data-" + name, name === "op" ? "merging" : "1");
    fire();
    assert.equal(p.branch.getAttribute("data-gdiff"), "all", name);
    p.data.removeAttribute("data-" + name);
    fire();
    assert.equal(p.branch.getAttribute("data-gdiff"), "wide", name);
  }
  const branch = el("span", { className: "tph tph-branch" });
  p.head.replaceChildren(branch);
  fire();
  assert.equal(p.branch.getAttribute("data-gdiff"), null);
  assert.equal(branch.getAttribute("data-gdiff"), "wide");
  assert.equal(branch.nextElementSibling, p.indicator());
  destroy();
  assert.equal(branch.getAttribute("data-gdiff"), null);
  assert.equal(p.indicator(), null);
});

test("mount replaces counts and rebinds an unchanged ok identity", (ctx) => {
  const p = page({ "data-worktree-key": "key-a", "data-modified": "1" });
  const destroy = mount(p.doc, t);
  ctx.after(destroy);
  const indicator = p.indicator()!;

  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-worktree-key": "key-a", "data-modified": "2" }));
  fire();
  assert.equal(p.indicator(), indicator);
  assert.deepEqual(texts(indicator), ["gd-edit:*2"], "updated counts replace the displayed content");

  // The content stays byte-for-byte the same, but the identity must still
  // rebind so a later pending carrier for key-b cannot clear or hold wrongly.
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-worktree-key": "key-b", "data-modified": "2" }));
  fire();
  p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "pending", "data-worktree-key": "key-b" }));
  fire();
  assert.equal(p.indicator(), indicator, "same counts still retain the indicator for the new identity");
});

test("mount clears every invalid carrier and never resurrects stale counts", (ctx) => {
  const p = page({ "data-worktree-key": "key-a", "data-modified": "1" });
  const destroy = mount(p.doc, t);
  ctx.after(destroy);
  const show = (): void => {
    p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "ok", "data-worktree-key": "key-a", "data-modified": "1" }));
    fire();
    assert.ok(p.indicator(), "fixture restores a displayed badge");
  };
  const clearAndCheckPending = (carrier: FakeEl | null): void => {
    if (carrier) p.git.replaceChildren(carrier); else p.git.replaceChildren();
    fire();
    assert.equal(p.indicator(), null, "invalid carrier clears immediately");
    assert.equal(p.branch.getAttribute("data-gdiff"), null);
    p.git.replaceChildren(el("span", { id: "gitdata" }, { "data-state": "pending", "data-worktree-key": "key-a" }));
    fire();
    assert.equal(p.indicator(), null, "a later pending carrier cannot resurrect cleared counts");
  };

  clearAndCheckPending(el("span", { id: "gitdata" }, { "data-state": "pending", "data-worktree-key": "key-b" }));
  show();
  clearAndCheckPending(el("span", { id: "gitdata" }, { "data-state": "pending" }));
  show();
  clearAndCheckPending(el("span", { id: "gitdata" }, { "data-state": "pending", "data-worktree-key": "   " }));
  show();
  clearAndCheckPending(el("span", { id: "gitdata" }, { "data-state": "failed", "data-worktree-key": "key-a" }));
  show();
  clearAndCheckPending(el("span", { id: "gitdata" }, { "data-state": "ok", "data-worktree-key": "key-a" }));
  show();
  clearAndCheckPending(null);
});

test("a document without the head and git regions gets nothing", () => {
  const doc = { getElementById: () => null, createElement: () => assert.fail("no element for a shell") } as unknown as Document;
  const before = observers.length;
  mount(doc, t)();
  assert.equal(observers.length, before);
});

import assert from "node:assert/strict";
import test from "node:test";

import {
  buildProjectSelectionBody,
  formatCopiedDate,
  renderLegacyCopyNotice,
} from "./settings-project-notice.ts";

type Listener = () => void;

class FakeEl {
  tagName: string;
  className = "";
  textContent = "";
  hidden = false;
  disabled = false;
  type = "";
  dataset: Record<string, string> = {};
  attrs: Record<string, string> = {};
  children: FakeEl[] = [];
  listeners: Record<string, Listener[]> = {};
  ownerDocument: FakeDoc;

  constructor(tag: string, doc: FakeDoc) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
  }

  setAttribute(k: string, v: string): void {
    this.attrs[k] = v;
    if (k.startsWith("data-")) {
      const camel = k.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
      this.dataset[camel] = v;
    }
  }

  getAttribute(k: string): string | null {
    return Object.prototype.hasOwnProperty.call(this.attrs, k) ? (this.attrs[k] ?? null) : null;
  }

  append(...nodes: FakeEl[]): void {
    this.children.push(...nodes);
  }

  replaceChildren(...nodes: FakeEl[]): void {
    this.children = [...nodes];
  }

  addEventListener(type: string, fn: Listener): void {
    (this.listeners[type] ??= []).push(fn);
  }

  click(): void {
    if (this.disabled) return;
    for (const fn of this.listeners.click ?? []) fn();
  }

  find(attr: string): FakeEl | null {
    if (Object.prototype.hasOwnProperty.call(this.attrs, attr)) return this;
    if (attr.startsWith("data-")) {
      const camel = attr.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
      if (Object.prototype.hasOwnProperty.call(this.dataset, camel)) return this;
    }
    for (const child of this.children) {
      const hit = child.find(attr);
      if (hit) return hit;
    }
    return null;
  }
}

class FakeDoc {
  createElement(tag: string): FakeEl {
    return new FakeEl(tag, this);
  }
}

const tr = (key: string, ...args: readonly unknown[]): string =>
  args.length ? `${key}:${args.join("|")}` : key;

test("formatCopiedDate normalizes ISO timestamps to YYYY-MM-DD", () => {
  assert.equal(formatCopiedDate("2026-12-04T10:15:30Z"), "2026-12-04");
  assert.equal(formatCopiedDate("2026-12-04"), "2026-12-04");
  assert.equal(formatCopiedDate(""), "");
});

test("buildProjectSelectionBody always targets project scope with context", () => {
  assert.deepEqual(
    buildProjectSelectionBody({ scope: "project", target: "ws-1", context: { worktree: "wt-1", session: "s-1" } }),
    { scope: "project", target: "ws-1", context: { worktree: "wt-1", session: "s-1" } },
  );
  assert.deepEqual(
    buildProjectSelectionBody({ scope: "project", target: "ws-2" }),
    { scope: "project", target: "ws-2", context: { worktree: "", session: "" } },
  );
});

test("hides notice outside project scope or when legacy_copy is absent", () => {
  const doc = new FakeDoc();
  const host = doc.createElement("div");
  renderLegacyCopyNotice({
    host: host as unknown as HTMLElement,
    legacyCopy: { source: "/old/project.json", copied_at: "2026-12-04T00:00:00Z" },
    scope: "global",
    selection: { scope: "global" },
    tr,
    request: async () => ({}),
    statusText: (c) => c,
    onResolved: () => {},
  });
  assert.equal(host.hidden, true);
  assert.equal(host.children.length, 0);
});

test("Clear requires confirmation, supports cancel, and posts /api/config/project/clear", async () => {
  const doc = new FakeDoc();
  const host = doc.createElement("div");
  const calls: Array<{ path: string; body: Record<string, unknown> }> = [];
  let resolved = 0;

  renderLegacyCopyNotice({
    host: host as unknown as HTMLElement,
    legacyCopy: { source: "/cache/ws/project.json", copied_at: "2026-12-04T09:00:00Z" },
    scope: "project",
    selection: { scope: "project", target: "ws-abc", context: { worktree: "wt-1", session: "" } },
    tr,
    request: async (path, body) => {
      calls.push({ path, body });
      return { ok: true };
    },
    statusText: (c) => "err:" + c,
    onResolved: () => { resolved++; },
  });

  assert.equal(host.hidden, false);
  assert.equal(host.find("data-legacy-copy-source")?.textContent, "/cache/ws/project.json");
  assert.equal(host.find("data-legacy-copy-date")?.dataset.legacyCopyDate, "2026-12-04");

  // First click enters confirmation without issuing a request.
  host.find("data-legacy-copy-clear")?.click();
  assert.equal(calls.length, 0);
  assert.ok(host.find("data-legacy-copy-clear-confirm"));

  // Cancel returns to initial actions.
  host.find("data-legacy-copy-clear-cancel")?.click();
  assert.equal(host.find("data-legacy-copy-clear-confirm"), null);
  assert.ok(host.find("data-legacy-copy-clear"));

  // Confirm posts clear and triggers onResolved.
  host.find("data-legacy-copy-clear")?.click();
  host.find("data-legacy-copy-clear-confirm")?.click();
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(calls, [{
    path: "/api/config/project/clear",
    body: { scope: "project", target: "ws-abc", context: { worktree: "wt-1", session: "" } },
  }]);
  assert.equal(resolved, 1);
});

test("Keep posts /api/config/project/keep and surfaces errors inline on failure", async () => {
  const doc = new FakeDoc();
  const host = doc.createElement("div");
  let failOnce = true;
  const calls: string[] = [];
  let resolved = 0;

  renderLegacyCopyNotice({
    host: host as unknown as HTMLElement,
    legacyCopy: { source: "/cache/ws/project.json", copied_at: "2026-12-04T09:00:00Z" },
    scope: "project",
    selection: { scope: "project", target: "ws-xyz" },
    tr,
    request: async (path) => {
      calls.push(path);
      if (failOnce) {
        failOnce = false;
        throw { code: "forbidden" };
      }
      return { ok: true };
    },
    statusText: (c) => "status:" + c,
    onResolved: () => { resolved++; },
  });

  host.find("data-legacy-copy-keep")?.click();
  await new Promise((r) => setImmediate(r));
  assert.equal(resolved, 0);
  const errNode = host.find("data-legacy-copy-error");
  assert.equal(errNode?.hidden, false);
  assert.equal(errNode?.textContent, "status:forbidden");

  // Retry succeeds and resolves.
  host.find("data-legacy-copy-keep")?.click();
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(calls, ["/api/config/project/keep", "/api/config/project/keep"]);
  assert.equal(resolved, 1);
});

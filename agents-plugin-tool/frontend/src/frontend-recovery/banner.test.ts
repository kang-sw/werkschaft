import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";
import { transformSync } from "esbuild";

const script = transformSync(readFileSync(new URL("./banner.ts", import.meta.url), "utf8"),
  { loader: "ts", target: "es2022" }).code;
const height = "--dash-banner-height";
const cardId = "ws-recovery-banner";
const hostId = "ws-recovery-banner-host";

// Keep text nodes in childNodes so a text-only stream notice still occupies its host.
class TestNode extends EventTarget {
  id = "";
  className = "";
  hidden = false;
  parentNode: TestNode | null = null;
  childNodes: TestNode[] = [];
  attributes = new Map<string, string>();
  data: string | undefined;

  get firstChild(): TestNode | null { return this.childNodes[0] ?? null; }
  get lastChild(): TestNode | null { return this.childNodes.at(-1) ?? null; }
  get children() { return this.childNodes.filter(child => child.data === undefined); }
  get isConnected(): boolean { return this.id === "root" || !!this.parentNode?.isConnected; }
  get textContent(): string { return this.data ?? this.childNodes.map(child => child.textContent).join(""); }
  set textContent(value: string) {
    for (const child of [...this.childNodes]) child.remove();
    if (value) this.appendChild(Object.assign(new TestNode(), { data: value }));
  }
  setAttribute(key: string, value: string) { this.attributes.set(key, value); }
  getAttribute(key: string) { return this.attributes.get(key) ?? null; }
  hasAttribute(key: string) { return this.attributes.has(key); }
  removeAttribute(key: string) { this.attributes.delete(key); }
  appendChild(child: TestNode) {
    child.remove();
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }
  remove() {
    if (!this.parentNode) return;
    const siblings = this.parentNode.childNodes;
    siblings.splice(siblings.indexOf(this), 1);
    this.parentNode = null;
  }
  find(id: string): TestNode | null {
    if (this.id === id) return this;
    for (const child of this.children) {
      const match = child.find(id);
      if (match) return match;
    }
    return null;
  }
}

function fixture() {
  const properties = new Map<string, string>();
  const root = Object.assign(new TestNode(), {
    id: "root", style: { setProperty: properties.set.bind(properties), removeProperty: properties.delete.bind(properties) },
  });
  const body = root.appendChild(new TestNode());
  const dash = body.appendChild(new TestNode());
  dash.id = "dash-banner";
  dash.hidden = true;
  const get = (id: string) => root.find(id);
  const document = { documentElement: root, body, createElement: () => new TestNode(), getElementById: get };
  const window = { document } as { document: typeof document; top?: object;
    WsFrontendRecoveryBanner?: { show(): void; dismiss(): void; isVisible(): boolean } };
  window.top = window;
  let resize: (size: number) => void = () => assert.fail("no ResizeObserver");
  let mutate: () => void = () => assert.fail("no MutationObserver");
  const observing = new Set<object>();
  class Observer {
    observe(target: TestNode) { assert.equal(target, dash); observing.add(this); }
    disconnect() { observing.delete(this); }
  }
  class ResizeObserver extends Observer {
    constructor(callback: (entries: { borderBoxSize: { blockSize: number }[] }[]) => void) {
      super();
      resize = blockSize => callback([{ borderBoxSize: [{ blockSize }] }]);
    }
  }
  class MutationObserver extends Observer {
    constructor(callback: () => void) { super(); mutate = callback; }
  }
  runInNewContext(script, { window, ResizeObserver, MutationObserver });
  function streamSpacing() {
    dash.hidden = false;
    root.setAttribute("data-dash-banner", "");
    properties.set(height, "57px");
  }
  function checkSpacing() {
    assert.equal(dash.hidden, false);
    assert.equal(root.hasAttribute("data-dash-banner"), true);
    assert.equal(properties.get(height), "57px");
  }
  return { root, dash, get, properties, observing, streamSpacing, checkSpacing, banner: window.WsFrontendRecoveryBanner!,
    resize: (size: number) => resize(size), mutate: () => mutate() };
}

test("an empty dashboard host tracks height and releases its own spacing on dismiss", () => {
  const f = fixture();
  f.banner.show();
  assert.equal(f.banner.isVisible(), true);
  assert.equal(f.dash.firstChild?.id, cardId);
  assert.equal(f.get(hostId), null);
  assert.equal(f.observing.size, 2);
  f.resize(41.5);
  assert.equal(f.root.hasAttribute("data-dash-banner"), true);
  assert.equal(f.properties.get(height), "42px");
  f.banner.dismiss();
  assert.equal(f.observing.size, 0);
  assert.equal(f.dash.firstChild, null);
  assert.equal(f.dash.hidden, true);
  assert.equal(f.dash.hasAttribute("data-ws-recovery"), false);
  assert.equal(f.root.hasAttribute("data-dash-banner"), false);
  assert.equal(f.properties.has(height), false);
});

test("occupied and text-only hosts retain the stream notice, listener and spacing", () => {
  for (const textOnly of [false, true]) {
    const f = fixture();
    f.streamSpacing();
    f.dash.textContent = "Update available";
    let clicks = 0;
    if (!textOnly) f.dash.appendChild(new TestNode()).addEventListener("click", () => clicks++);
    const notice = f.dash.firstChild, original = f.dash.lastChild;
    f.banner.show();
    assert.equal(f.banner.isVisible(), true);
    assert.equal(f.get(hostId)?.className, "ws-rb-host");
    assert.equal(f.get(hostId)?.firstChild?.id, cardId);
    assert.equal(f.dash.firstChild, notice);
    assert.equal(f.dash.lastChild, original);
    assert.equal(f.observing.size, 0);
    f.checkSpacing();
    f.banner.dismiss();
    assert.equal(f.get(hostId), null);
    assert.equal(f.dash.firstChild, notice);
    assert.equal(f.dash.lastChild, original);
    assert.equal(f.dash.textContent, "Update available");
    f.checkSpacing();
    if (!textOnly) {
      f.dash.lastChild!.dispatchEvent(new Event("click"));
      assert.equal(clicks, 1);
    }
  }
});

test("stream takeover keeps new spacing through stale resize and dismissal before observer delivery", () => {
  for (const mode of ["replace", "append", "observer"]) {
    const f = fixture();
    f.banner.show();
    f.resize(40);
    if (mode === "append") f.dash.appendChild(Object.assign(new TestNode(), { data: "Next notice" }));
    else f.dash.textContent = "Next notice";
    f.streamSpacing();
    f.resize(99);
    f.checkSpacing();
    if (mode !== "observer") f.banner.dismiss();
    f.mutate();
    assert.equal(f.observing.size, 0);
    assert.equal(f.banner.isVisible(), false);
    assert.equal(f.dash.hasAttribute("data-ws-recovery"), false);
    assert.equal(f.dash.textContent, "Next notice");
    f.checkSpacing();
  }
});

test("replacing the dashboard host itself transfers spacing to the new notice", () => {
  const f = fixture();
  f.banner.show();
  const parent = f.dash.parentNode!;
  f.dash.remove();
  const replacement = parent.appendChild(new TestNode());
  replacement.id = "dash-banner";
  replacement.textContent = "New dashboard notice";
  f.properties.set(height, "65px");
  f.resize(42);
  f.banner.dismiss();
  assert.equal(f.get("dash-banner"), replacement);
  assert.equal(replacement.textContent, "New dashboard notice");
  assert.equal(f.properties.get(height), "65px");
  assert.equal(f.root.hasAttribute("data-dash-banner"), true);
});

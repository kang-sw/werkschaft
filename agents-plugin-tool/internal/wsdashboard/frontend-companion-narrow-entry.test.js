const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const assets = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

// A deliberately small DOM double: just what the companion stage and messenger touch.
function fakeElement(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(), className: "", id: "", title: "", textContent: "", value: "", type: "",
    hidden: false, disabled: false, tabIndex: 0, rows: 1, scrollHeight: 28, scrollTop: 0, clientHeight: 300,
    offsetWidth: 160, offsetHeight: 32, children: [], dataset: {}, attrs: {}, listeners: {}, ownerDocument: doc,
    style: { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; } },
    classList: {
      add(...n) { el.className = [...new Set([...el.className.split(/\s+/).filter(Boolean), ...n])].join(" "); },
      remove(...n) { el.className = el.className.split(/\s+/).filter(c => c && !n.includes(c)).join(" "); },
      contains(n) { return el.className.split(/\s+/).includes(n); }
    },
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k.startsWith("data-")) this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(v);
    },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(type, fn, opts) {
      (this.listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { this.listeners[type] = this.listeners[type].filter(f => f !== fn); });
    },
    dispatchEvent(event) { for (const fn of [...(this.listeners[event.type] || [])]) fn(event); },
    append(...items) { this.children.push(...items); },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    replaceChildren(...items) { this.children = [...items]; },
    remove() { this.removed = true; },
    setPointerCapture() {},
    getContext() { return null; },
    getBoundingClientRect() { return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    all() { return this.children.flatMap(c => [c, ...(c && typeof c.all === "function" ? c.all() : [])]); },
    contains(other) { return other === this || this.all().includes(other); },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    focus() { this.focused = true; }
  };
  return el;
}

function fakeDoc(extra = {}) {
  const listeners = {};
  const doc = {
    hidden: false,
    body: null,
    documentElement: { dataset: { rid: "s1" }, classList: { contains: () => false }, hasAttribute: () => false, getAttribute: () => null },
    getElementById: () => null,
    createElement: tag => fakeElement(tag, doc),
    createElementNS: (_ns, tag) => fakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener(type, fn, opts) {
      (listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { listeners[type] = listeners[type].filter(f => f !== fn); });
    },
    ...extra
  };
  doc.body = fakeElement("body", doc);
  doc.dispatch = event => { for (const fn of [...(listeners[event.type] || [])]) fn(event); };
  return doc;
}

function loadCompanion({ document, window: winExtra = {}, ...globals }) {
  const win = { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {}, removeEventListener() {}, ...winExtra };
  const context = vm.createContext({
    URLSearchParams, AbortController, setTimeout, clearTimeout, document, performance: { now: () => 0 },
    ...globals, window: win
  });
  context.globalThis = context;
  const launcherBundle = path.join(__dirname, "assets", "generated", "companion-launcher-classic.mjs");
  if (fs.existsSync(launcherBundle)) {
    vm.runInContext(fs.readFileSync(launcherBundle, "utf8"), context);
  }
  for (const name of ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "messenger-host", "stage-signals", "stage-geometry", "stage-layout", "stage", "messenger-md", "messenger-control", "messenger"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }
  return { C: context.window.WsCompanion, M: context.window.WsCompanionMessenger, context };
}

const tick = () => new Promise(r => setImmediate(r));
const snapshot = (extra = {}) => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [], ...extra });

test("below 1600px the avatar stage without a VRM uses the floating entry to open and close the messenger", async () => {
  const doc = fakeDoc();
  const errors = [];
  const { C, M } = loadCompanion({
    document: doc,
    window: {
      innerWidth: 1200,
      innerHeight: 800,
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", landmarks: {}, events: [] }) }
    },
    console: { ...console, error: (...a) => errors.push(a.join(" ")) },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    wsT: k => k,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    fetch: async url => url === "/api/companion/brain"
      ? { ok: false, status: 404, json: async () => ({}) }
      : { ok: true, status: 200, json: async () => snapshot({ unreadClient: 0 }) }
  });

  const stage = C.mount({ pack: "", preset: "" }, () => {}, () => {});
  await tick();
  const root = doc.body.children.find(el => el.className === "ws-companion");
  // The entry is its own body child (dashboard-companion-messenger-host.js), not inside the stage.
  const box = doc.body.children.find(el => el.className === "ws-companion-entry");
  const entry = box?.all().find(el => el.id === "companion-narrow-entry");
  const character = root.all().find(el => el.className === "ws-companion-character");
  const laptop = root.all().find(el => el.className === "ws-companion-laptop-hit");
  assert.ok(entry && character && laptop, "the narrow entry mounts with the stage");
  assert.equal(root.all().some(el => el.id === "companion-chat-btn"), false, "no dock chat button: the docked body is the rail trigger");
  assert.equal(entry.tagName, "BUTTON");
  assert.equal(entry.className, "ws-companion-narrow-entry");
  assert.equal(entry.getAttribute("aria-controls"), "companion-messenger");
  assert.equal(box.dataset.place, "float", "without a docked body the entry uses the float place");
  assert.equal(entry.getAttribute("aria-label"), "Open messenger", "the body_open label (tOr fallback for an untranslated key)");
  assert.equal(entry.title, "", "no native title: the hover pill carries the label");
  const tip = entry.all().find(el => el.className === "ws-companion-fab-tip");
  assert.equal(tip.textContent, "Open messenger");

  // Emulate the floating entry near the lower-left and open the popup above it.
  entry.getBoundingClientRect = () => ({ left: 12, top: 690, right: 56, bottom: 734, width: 44, height: 44 });
  assert.equal(M.isOpen(), false);
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  await tick();
  assert.equal(M.isOpen(), true, "clicking the narrow entry opens the messenger");
  assert.equal(entry.getAttribute("aria-expanded"), "true");
  assert.equal(entry.getAttribute("aria-label"), "Close messenger", "the label follows the open state");
  assert.equal(tip.textContent, "Close messenger");
  assert.equal(character.getAttribute("aria-expanded"), "true", "the body mirrors the open state");
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  const popTop = parseInt(popup.style.top, 10);
  const popHeight = parseInt(popup.style.height, 10);
  assert.equal(popup.style.left, "12px");
  assert.equal(popup.style.width, "360px", "floating popup keeps its preferred width");
  assert.ok(popTop >= 12 && popTop + popHeight <= 690 - 10,
    "the popup opens above the lower-left launcher clear of the button");

  // The same trigger's pointerdown must not close the popup before its click toggles it.
  doc.dispatch({ type: "pointerdown", target: entry });
  assert.equal(M.isOpen(), true);
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.equal(M.isOpen(), false, "a second click closes it again");
  assert.equal(entry.getAttribute("aria-expanded"), "false");

  // Without a docked VRM body the narrow entry is the trigger Escape refocuses.
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.equal(M.isOpen(), true);
  entry.focused = false;
  doc.dispatch({ type: "keydown", key: "Escape", defaultPrevented: false, preventDefault() {} });
  assert.equal(M.isOpen(), false);
  assert.equal(entry.focused, true, "Escape returns focus to the narrow entry");
  assert.notEqual(character.focused, true);

  // Unread state mirrors onto the entry.
  stage.phoneState({ seq: 2, state: "laptop_ambient", posture: "laptop", unreadClient: 4, unreadAgent: 0 });
  const badge = entry.all().find(el => el.className === "ws-companion-unread");
  assert.equal(entry.dataset.unread, "1");
  assert.equal(badge.hidden, false);
  assert.equal(badge.textContent, "4");

  stage.dispose();
  assert.equal(root.removed, true, "disabling the companion removes the stage");
  assert.equal(box.removed, true, "and its entry");
  assert.deepEqual(errors, [], "no console errors");
});

test("avatar level without a pack: the stage docks the same Variant A entry in the wide rail slot and never asks for packs or the VRM runtime", async () => {
  const rail = fakeElement("aside", null);
  const slot = fakeElement("div", null);
  slot.id = "rail-companion-slot";
  slot.hidden = true;
  rail.append(slot);
  rail.querySelector = sel => (sel === "#rail-companion-slot" ? slot : null);
  const doc = fakeDoc({ getElementById: id => (id === "rail" ? rail : null) });
  const fetches = [];
  const { C } = loadCompanion({
    document: doc,
    window: {
      innerWidth: 1680,
      innerHeight: 960,
      matchMedia: q => ({ matches: q.includes("min-width: 1600px"), addEventListener() {}, removeEventListener() {} }),
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", landmarks: {}, events: [] }) }
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    wsT: k => k,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    fetch: async url => { fetches.push(String(url)); return { ok: false, status: 404, json: async () => ({}) }; }
  });
  const stage = C.mount({ level: "avatar", enabled: true, pack: "", preset: "" }, () => {}, () => {});
  await tick();
  const box = slot.children.find(el => el.className === "ws-companion-entry");
  assert.ok(box, "the entry rides #rail-companion-slot");
  assert.equal(box.dataset.place, "rail");
  assert.equal(slot.hidden, false);
  assert.equal(rail.dataset.companionDock, "rail-slot");
  assert.equal(rail.style.getPropertyValue("--companion-slot"), "58px");
  const gear = box.children.find(el => el.className === "ws-companion-entry-gear");
  assert.equal(gear.hidden, false, "the settings gear rides beside the icon to pick a pack");
  assert.equal(stage.debugState().entry, "rail");
  assert.equal(stage.debugState().renderer, "none");
  assert.deepEqual(fetches.filter(u => u.includes("/api/companion/packs") || u.includes("vrm-runtime")), [], "no pack catalog or VRM runtime request");
  stage.dispose();
  assert.equal(slot.hidden, true, "dispose hands the slot back");
  assert.equal(slot.dataset.companionEntry, undefined, "the entry's slot marker is dropped");
});

test("entry CSS: rail footer and floating launcher use a borderless tonal 44px icon", () => {
  const css = assets("dashboard-companion-messenger-host.css");
  const base = css.match(/\n\.ws-companion-narrow-entry \{([^}]*)\}/);
  assert.ok(base, "base rule exists");
  assert.match(base[1], /border:\s*0/);
  assert.doesNotMatch(base[1], /border:\s*1px/);
  assert.match(base[1], /background:\s*var\(--companion-fab-bg\)/, "translucent Material Blue surface");
  assert.match(base[1], /width:\s*44px/);
  assert.match(base[1], /height:\s*44px/);
  assert.match(base[1], /border-radius:\s*50%/);
  assert.doesNotMatch(css, /1px solid/, "no outer 1px borders");
  assert.doesNotMatch(css, /data-place="top"/, "the retired top-chrome place has no CSS rule");
  const floating = css.match(/\.ws-companion-entry\[data-place="float"\] \{([^}]*)\}/);
  assert.ok(floating, "floating place rule");
  assert.match(floating[1], /left:\s*max\(12px, env\(safe-area-inset-left\)\)/);
  assert.match(floating[1], /bottom:\s*calc\(var\(--botbar-h, 26px\)/);
  assert.match(css, /\.ws-companion-entry\[data-place="hidden"\],\s*\.ws-companion-entry\[data-place="hidden"\] \.ws-companion-narrow-entry \{ display: none; \}/, "hidden (a docked VRM body is the trigger): the icon itself reports display none");
  assert.match(css, /\.ws-companion-entry\[data-place="float"\] \.ws-companion-entry-gear \{ display: none; \}/,
    "both auxiliary controls (gear and remote) stay hidden in floating mode");
  assert.match(css, /:root\[data-companion-dragging\] \.frames,\s*:root\[data-companion-dragging\] \.ws-cm-frame \{\s*pointer-events:\s*none !important;\s*\}/,
    "dragging shields iframes from swallowing pointer events");
  const gear = css.match(/\n\.ws-companion-entry-gear \{([^}]*)\}/);
  assert.match(gear[1], /width:\s*22px/);
  assert.match(gear[1], /opacity:\s*\.22/, "quiet at rest, revealed on hover");
  assert.match(css, /\.ws-companion-entry:hover \.ws-companion-entry-gear/);
  assert.match(css, /\.ws-companion-narrow-entry:is\(:hover, :focus-visible\) \.ws-companion-fab-tip \{ opacity: 1; \}/);
  assert.match(css, /\.ws-companion-narrow-entry \.ws-companion-unread \{[^}]*font-size:\s*9px/, "scoped smaller unread badge");
  assert.match(css, /@media \(prefers-reduced-motion: reduce\) \{\s*\.ws-companion-narrow-entry, \.ws-companion-fab-tip, \.ws-companion-entry-gear \{ transition: none; \}/);
  assert.doesNotMatch(assets("dashboard-companion.css"), /\n\.ws-companion-narrow-entry \{/, "the old bottom-right chip rules are gone");
  const rail = assets("dashboard-rail-overlays.css");
  assert.match(rail, /@media \(max-width: 1599\.98px\) \{\s*\.rail \.rail-companion-slot \{ display: none !important; \}/,
    "the rail slot stays hidden below 1600px outside Home, so the floating entry is used");
});

test("docked rail CSS: only data-body-hit hands the silhouette the pointer; the dock keeps just the gear", () => {
  const css = assets("dashboard-companion.css");
  const passthrough = css.indexOf('.ws-companion[data-dock="rail-slot"] .ws-companion-hit,\n.ws-companion[data-dock="rail-slot"] .ws-companion-character {');
  assert.ok(passthrough >= 0, "the docked hit shell and body stay pass-through by default");
  const bodyHit = css.match(/\.ws-companion\[data-dock="rail-slot"\]\[data-body-hit="1"\] \.ws-companion-character,\s*\.ws-companion\[data-dock="rail-slot"\]\[data-body-hit="1"\] \.ws-companion-character:active \{([^}]*)\}/);
  assert.ok(bodyHit, "body-hit rule exists");
  assert.ok(css.indexOf(bodyHit[0]) > passthrough, "the body-hit rule follows (and out-specifies) the pass-through rule");
  assert.match(bodyHit[1], /pointer-events:\s*auto/);
  assert.match(bodyHit[1], /cursor:\s*pointer/);
  const gear = css.match(/\n\.ws-companion-gear \{([^}]*)\}/);
  assert.match(gear[1], /pointer-events:\s*auto/, "the gear stays clickable");
  assert.doesNotMatch(css, /\.ws-companion-dock \.ws-companion-unread/, "the dock corner badge gave way to the laptop unread pop");
  assert.match(css, /\n\.ws-companion-unread \{[^}]*pointer-events:\s*none/, "the narrow entry badge stays passive");
});

function mountMessenger(fetchImpl) {
  const doc = fakeDoc({ documentElement: { getAttribute: () => null } });
  const { M } = loadCompanion({
    document: doc,
    window: { location: { origin: "http://192.0.2.1:43210" } }
  });
  const fetchLog = [];
  M.mount({
    document: doc,
    getAnchorRect: () => ({ left: 12, top: 720, right: 48, bottom: 756, width: 36, height: 36 }),
    fetch: async (url, init) => { fetchLog.push(url); return fetchImpl(url, init); }
  });
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  const find = fn => popup.all().find(fn);
  return {
    M, popup, fetchLog,
    fallback: find(el => el.className === "ws-cm-brain-fallback"),
    retry: find(el => el.dataset?.action === "retry-brain"),
    wrap: find(el => el.className === "ws-cm-brain-wrap"),
    threadCalls: () => fetchLog.filter(u => u.startsWith("/api/companion/phone/"))
  };
}

const readyBrain = { ok: true, status: 200, json: async () => ({ ready: true, replyId: "lan-brain-1", harness: "codex", model: "gpt", personaName: "Mika" }) };

test("messenger LAN brain: an authenticated viewer mounts the Brain frame and never touches the loopback phone routes", async () => {
  const h = mountMessenger(async url => url === "/api/companion/brain" ? readyBrain : { ok: false, status: 403, json: async () => ({}) });
  h.M.open();
  await tick();
  await tick();
  assert.equal(h.popup.dataset.mode, "brain");
  assert.equal(h.wrap.children[0].getAttribute("src"), "/s/lan-brain-1?frame=1&compact=1");
  assert.deepEqual(h.threadCalls(), [], "no /api/companion/phone/* request beside the Brain");
  h.M.dispose();
});

for (const status of [401, 403]) {
  test(`messenger LAN brain: a ${status} shows the retry panel instead of silently falling back to /api/companion/phone/*`, async () => {
    let allow = false;
    const h = mountMessenger(async url => {
      if (url !== "/api/companion/brain") return { ok: false, status: 403, json: async () => ({}) };
      return allow ? readyBrain : { ok: false, status, json: async () => ({ error: "forbidden" }) };
    });
    h.M.open();
    await tick();
    await tick();
    assert.equal(h.popup.dataset.mode, "legacy");
    assert.equal(h.fallback.hidden, false, "the retry panel is visible");
    assert.equal(h.wrap.hidden, true);
    assert.deepEqual(h.threadCalls(), [], "refusal must not trigger the dead phone thread/mark-read routes");
    assert.deepEqual(h.fetchLog, ["/api/companion/brain"]);

    // Reopening while still refused repeats only the Brain handshake.
    h.M.close();
    h.M.open();
    await tick();
    await tick();
    assert.deepEqual(h.threadCalls(), []);

    // Authenticating and retrying mounts the Brain.
    allow = true;
    h.retry.dispatchEvent({ type: "click" });
    await tick();
    await tick();
    assert.equal(h.popup.dataset.mode, "brain");
    assert.deepEqual(h.threadCalls(), []);
    h.M.dispose();
  });
}

test("messenger Brain handshake: pending body stays empty and 404 shows unavailable with Retry", async () => {
  let finish;
  const pending = new Promise(resolve => { finish = resolve; });
  let retry = false;
  const h = mountMessenger(async () => retry ? readyBrain : pending);
  h.M.open();
  assert.deepEqual(h.fetchLog, ["/api/companion/brain"]);
  const assertEmpty = () => {
    for (const cls of ["ws-cm-thread", "ws-cm-composer", "ws-cm-typing", "ws-cm-tier1-strip"])
      assert.equal(h.popup.all().some(el => el.className === cls), false, cls);
  };
  assertEmpty();
  assert.equal(h.wrap.hidden, true);
  assert.equal(h.fallback.hidden, true);
  finish({ ok: false, status: 404, json: async () => ({}) });
  await tick();
  await tick();
  assertEmpty();
  assert.equal(h.fallback.hidden, false);
  assert.equal(h.retry.hidden, false);
  assert.equal(h.wrap.hidden, true);
  assert.deepEqual(h.threadCalls(), []);
  retry = true;
  h.retry.dispatchEvent({ type: "click" });
  await tick();
  await tick();
  assert.equal(h.popup.dataset.mode, "brain");
  assert.equal(h.fallback.hidden, true);
  assert.deepEqual(h.fetchLog, ["/api/companion/brain", "/api/companion/brain", "/agents/lan-brain-1"]);
  h.M.dispose();
});

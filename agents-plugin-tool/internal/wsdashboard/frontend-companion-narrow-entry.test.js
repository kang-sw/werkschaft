const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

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
  for (const name of ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "stage-signals", "stage-layout", "stage", "messenger-md", "messenger-control", "messenger"]) {
    vm.runInContext(assets(`dashboard-companion-${name}.js`), context);
  }
  return { C: context.window.WsCompanion, M: context.window.WsCompanionMessenger, context };
}

const tick = () => new Promise(r => setImmediate(r));
const snapshot = (extra = {}) => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [], ...extra });

test("below 1600px the companion stage ships a quiet messenger entry that opens and closes the messenger", async () => {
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
  const entry = root.all().find(el => el.id === "companion-narrow-entry");
  const character = root.all().find(el => el.className === "ws-companion-character");
  const laptop = root.all().find(el => el.className === "ws-companion-laptop-hit");
  assert.ok(entry && character && laptop, "the narrow entry mounts with the stage");
  assert.equal(root.all().some(el => el.id === "companion-chat-btn"), false, "no dock chat button: the docked body is the rail trigger");
  assert.equal(entry.tagName, "BUTTON");
  assert.equal(entry.className, "ws-companion-narrow-entry");
  assert.equal(entry.getAttribute("aria-controls"), "companion-messenger");
  assert.ok(entry.getAttribute("aria-label"), "the entry is labelled");
  assert.equal(entry.title, "Open companion messenger", "the entry reuses the open label (tOr fallback for an untranslated key)");
  assert.equal(entry.title, laptop.title, "the entry and laptop hit share the localized open label");

  // CSS shows the entry below 1600px: emulate that layout box.
  entry.getBoundingClientRect = () => ({ left: 1152, top: 724, right: 1188, bottom: 760, width: 36, height: 36 });
  assert.equal(M.isOpen(), false);
  entry.dispatchEvent({ type: "click", stopPropagation() {} });
  await tick();
  assert.equal(M.isOpen(), true, "clicking the narrow entry opens the messenger");
  assert.equal(entry.getAttribute("aria-expanded"), "true");
  assert.equal(character.getAttribute("aria-expanded"), "true", "the body mirrors the open state");
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  assert.ok(parseInt(popup.style.left, 10) + parseInt(popup.style.width, 10) <= 1152,
    `the popup anchors beside the entry without covering it (left=${popup.style.left} width=${popup.style.width})`);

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
  assert.equal(root.removed, true, "disabling the companion removes the stage together with its entry");
  assert.deepEqual(errors, [], "no console errors");
});

test("narrow entry CSS: hidden by default, shown only below 1600px (or a collapsed rail), borderless tonal chip", () => {
  const css = assets("dashboard-companion.css");
  const base = css.match(/\n\.ws-companion-narrow-entry \{([^}]*)\}/);
  assert.ok(base, "base rule exists");
  assert.match(base[1], /display:\s*none/);
  assert.match(base[1], /border:\s*0/);
  assert.doesNotMatch(base[1], /border:\s*1px/);
  assert.match(base[1], /background:\s*var\(--companion-fab-bg\)/, "same translucent Material Blue surface as the rail FAB");
  assert.match(base[1], /width:\s*44px/);
  assert.match(base[1], /height:\s*44px/);
  assert.match(css, /@media \(max-width: 1599\.98px\) \{\s*\.ws-companion-narrow-entry \{ display: grid; \}\s*\}/);
  assert.match(css, /:root\[data-rail-collapsed="true"\] \.ws-companion-narrow-entry \{ display: grid; \}/);
  assert.match(css, /\.ws-companion:not\(\[data-dock="rail-slot"\]\) \.ws-companion-narrow-entry \{ display: grid; \}/,
    "a wide rail without a docked VRM body still shows the entry");
  assert.doesNotMatch(css, /ws-companion-chat-btn/, "the dock chat button styles are gone");
  const small = css.match(/@media \(max-width: 1099\.98px\) \{\s*\.ws-companion-narrow-entry \{([^}]*)\}/);
  assert.ok(small, "the one-column layout moves the chip off the bottom-right composer corner");
  assert.match(small[1], /top:\s*calc\(var\(--toph, 36px\)/);
  assert.match(small[1], /bottom:\s*auto/);
  assert.match(css, /\.ws-companion-narrow-entry \.ws-companion-unread \{[^}]*font-size:\s*9px/, "scoped smaller unread badge");
  assert.match(css, /@media \(prefers-reduced-motion: reduce\) \{\s*\.ws-companion-narrow-entry \{ transition: none; \}/);
  const rail = assets("dashboard-rail.css");
  assert.match(rail, /@media \(max-width: 1599\.98px\) \{\s*\.rail \.rail-companion-slot \{ display: none !important; \}/,
    "the rail slot stays hidden below 1600px, which is why the entry exists");
});

test("docked rail CSS: only data-body-hit hands the silhouette the pointer; the dock keeps just the gear and a passive badge", () => {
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
  const badge = css.match(/\n\.ws-companion-dock \.ws-companion-unread \{([^}]*)\}/);
  assert.ok(badge, "dock corner unread badge rule");
  assert.match(badge[1], /position:\s*static/);
  assert.match(css, /\n\.ws-companion-unread \{[^}]*pointer-events:\s*none/, "the badge is passive");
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

test("messenger Brain handshake: the legacy phone thread loads only after a 404 handshake, exactly once", async () => {
  const h = mountMessenger(async url => url === "/api/companion/brain"
    ? { ok: false, status: 404, json: async () => ({}) }
    : { ok: true, status: 200, json: async () => snapshot() });
  h.M.open();
  assert.deepEqual(h.fetchLog, ["/api/companion/brain"], "the thread request waits for the handshake");
  await tick();
  await tick();
  assert.equal(h.fetchLog[0], "/api/companion/brain");
  assert.equal(h.threadCalls().filter(u => u.includes("thread")).length, 1);
  h.M.dispose();
});

// Settings -> About panel: identity on open, notices only on explicit expand,
// debounced block filter, retry, and abort/drop on teardown.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-about.js"), "utf8");

const NOTICES = [
  "# Third-Party Software Notices\n\nIntro.\n\n",
  "## 1. Go modules\n\n",
  "### github.com/google/uuid v1.6.0\n\nBSD-3-Clause\n\nCopyright Google.\n\n",
  "### github.com/yuin/goldmark v1.8.7\n\nMIT License\n\nCopyright Yusuke.\n"
].join("");

function makeNode(tag, cls, text) {
  const attrs = {};
  const listeners = {};
  const n = {
    tagName: tag.toUpperCase(), className: cls || "", textContent: text !== undefined ? String(text) : "",
    value: "", type: "", placeholder: "", href: "", target: "", rel: "", id: "", tabIndex: -1,
    disabled: false, hidden: false, children: [], attrs, listeners,
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    dispatch(ev) { for (const fn of (listeners[ev] || [])) fn({type: ev, target: n}); },
    append(...kids) { this.children.push(...kids); },
    replaceChildren(...kids) { this.children = [...kids]; }
  };
  return n;
}

function findAll(root, pred, out = []) {
  if (!root || typeof root !== "object") return out;
  if (pred(root)) out.push(root);
  for (const child of (root.children || [])) findAll(child, pred, out);
  return out;
}
const byClass = (root, cls) => findAll(root, n => String(n.className).split(" ").includes(cls))[0];
const byAttr = (root, attr) => findAll(root, n => Object.prototype.hasOwnProperty.call(n.attrs || {}, attr))[0];

const flush = async () => { for (let i = 0; i < 6; i++) await new Promise(resolve => setImmediate(resolve)); };

function load(handlers) {
  const calls = [];
  const timers = new Map();
  let nextTimer = 1;
  const win = {};
  const ctx = {
    window: win,
    AbortController,
    setTimeout(fn) { const id = nextTimer++; timers.set(id, fn); return id; },
    clearTimeout(id) { timers.delete(id); },
    fetch(url, opts) {
      const call = {url, signal: opts && opts.signal};
      calls.push(call);
      const handler = handlers[url];
      if (!handler) throw new Error("unexpected fetch " + url);
      return handler(call);
    }
  };
  vm.runInNewContext(source, ctx);
  const tr = (key, ...args) => args.length ? key + ":" + args.join(",") : key;
  const panel = win.WsSettingsAbout.create({
    el: makeNode,
    button(cls, text, handler) { const b = makeNode("button", cls, text); if (handler) b.addEventListener("click", handler); return b; },
    append(parent, ...kids) { parent.append(...kids); return parent; },
    tr
  });
  return {
    panel, calls,
    runTimers() { const fns = [...timers.values()]; timers.clear(); fns.forEach(fn => fn()); },
    pendingTimers: () => timers.size
  };
}

const ABOUT = {name: "Werkschaft", version: "0.57.0", license: "Apache-2.0", repository_url: "https://github.com/kang-sw/werkschaft", notices_url: "/api/about/notices", notices_bytes: 553000};
const okJSON = body => async () => ({ok: true, status: 200, json: async () => body});
const okText = body => async () => ({ok: true, status: 200, text: async () => body});

test("create fetches nothing; open fetches only /api/about and renders identity", async () => {
  const h = load({"/api/about": okJSON(ABOUT)});
  assert.equal(h.calls.length, 0, "no fetch at page load");
  h.panel.open();
  await flush();
  assert.deepEqual(h.calls.map(c => c.url), ["/api/about"]);
  const root = h.panel.element;
  assert.equal(byClass(root, "about-name").textContent, "Werkschaft");
  assert.equal(byClass(root, "about-pill").textContent, "v0.57.0");
  assert.equal(byClass(root, "about-badge").textContent, "Apache-2.0");
  const link = byClass(root, "about-link");
  assert.equal(link.href, "https://github.com/kang-sw/werkschaft");
  assert.equal(link.target, "_blank");
  assert.equal(link.rel, "noopener noreferrer");
  assert.equal(byClass(root, "about-note").textContent, "js.settings.about.license_note:Apache-2.0");
  assert.equal(byClass(root, "about-size").textContent, "js.settings.about.notices_size:540");
  assert.equal(byClass(root, "about-notices-body").hidden, true, "notices collapsed by default");
  // Re-opening reuses the identity payload.
  h.panel.open();
  await flush();
  assert.equal(h.calls.length, 1);
});

test("expanding fetches the notices once and the debounced filter keeps whole heading blocks", async () => {
  const h = load({"/api/about": okJSON(ABOUT), "/api/about/notices": okText(NOTICES)});
  h.panel.open();
  await flush();
  const root = h.panel.element;
  const toggle = byAttr(root, "data-about-notices-toggle");
  toggle.dispatch("click");
  assert.equal(toggle.getAttribute("aria-expanded"), "true");
  assert.equal(byClass(root, "about-status").textContent, "js.settings.about.notices_loading");
  await flush();
  assert.deepEqual(h.calls.map(c => c.url), ["/api/about", "/api/about/notices"]);
  const text = byAttr(root, "data-about-notices-text");
  assert.equal(text.textContent, NOTICES);
  assert.equal(text.hidden, false);
  assert.equal(byClass(root, "about-count").textContent, "js.settings.about.filter_count:4,4");

  const filter = byAttr(root, "data-about-filter");
  filter.value = "MIT";
  filter.dispatch("input");
  filter.value = "mit license";
  filter.dispatch("input");
  assert.equal(text.textContent, NOTICES, "no filtering before the debounce fires");
  assert.equal(h.pendingTimers(), 1, "keystrokes coalesce into one pending filter");
  h.runTimers();
  assert.equal(text.textContent, "### github.com/yuin/goldmark v1.8.7\n\nMIT License\n\nCopyright Yusuke.\n");
  assert.equal(byClass(root, "about-count").textContent, "js.settings.about.filter_count:1,4");

  filter.value = "no-such-package";
  filter.dispatch("input");
  h.runTimers();
  assert.equal(text.textContent, "js.settings.about.filter_empty");
  assert.equal(byClass(root, "about-count").textContent, "js.settings.about.filter_count:0,4");

  // Collapse and re-expand reuses the text while the section stays open.
  toggle.dispatch("click");
  toggle.dispatch("click");
  await flush();
  assert.equal(h.calls.length, 2);
});

test("teardown aborts an in-flight notices request and drops the text", async () => {
  let release;
  const h = load({
    "/api/about": okJSON(ABOUT),
    "/api/about/notices": call => new Promise((resolve, reject) => {
      release = () => resolve({ok: true, status: 200, text: async () => NOTICES});
      call.signal.addEventListener("abort", () => reject(Object.assign(new Error("aborted"), {name: "AbortError"})));
    })
  });
  h.panel.open();
  await flush();
  const root = h.panel.element;
  byAttr(root, "data-about-notices-toggle").dispatch("click");
  await flush();
  const noticesCall = h.calls[1];
  assert.equal(noticesCall.signal.aborted, false);
  h.panel.teardown();
  assert.equal(noticesCall.signal.aborted, true, "leaving the section aborts the request");
  release();
  await flush();
  assert.equal(byAttr(root, "data-about-notices-text").textContent, "");
  assert.equal(byClass(root, "about-notices-body").hidden, true);
  assert.equal(byAttr(root, "data-about-notices-toggle").getAttribute("aria-expanded"), "false");
  assert.equal(byClass(root, "about-status").textContent, "", "an aborted request shows no error");
});

test("a heading-like line inside a fenced license body does not split the package block", async () => {
  const fenced = [
    "## Deps\n\n",
    "### example.com/pkg v1.0.0\n\nBSD-2-Clause\n\n```text\n",
    "# The BSD 2-Clause License\n\nzzfencedword redistribution terms.\n```\n\n",
    "### example.com/other v2.0.0\n\nMIT\n"
  ].join("");
  const h = load({"/api/about": okJSON(ABOUT), "/api/about/notices": okText(fenced)});
  h.panel.open();
  await flush();
  const root = h.panel.element;
  byAttr(root, "data-about-notices-toggle").dispatch("click");
  await flush();
  assert.equal(byClass(root, "about-count").textContent, "js.settings.about.filter_count:3,3");
  const filter = byAttr(root, "data-about-filter");
  filter.value = "zzfencedword";
  filter.dispatch("input");
  h.runTimers();
  const text = byAttr(root, "data-about-notices-text");
  assert.ok(text.textContent.startsWith("### example.com/pkg v1.0.0"));
  assert.ok(text.textContent.includes("# The BSD 2-Clause License"));
  assert.equal(byClass(root, "about-count").textContent, "js.settings.about.filter_count:1,3");
});

test("teardown during the in-flight /api/about request aborts it and a later open refetches", async () => {
  let first = true;
  const h = load({
    "/api/about": call => {
      if (!first) return okJSON(ABOUT)();
      first = false;
      return new Promise((resolve, reject) => {
        call.signal.addEventListener("abort", () => reject(Object.assign(new Error("aborted"), {name: "AbortError"})));
      });
    }
  });
  h.panel.open();
  await flush();
  const firstCall = h.calls[0];
  assert.equal(firstCall.signal.aborted, false);
  h.panel.teardown();
  assert.equal(firstCall.signal.aborted, true, "leaving the section aborts the identity request");
  await flush();
  const root = h.panel.element;
  assert.equal(findAll(root, n => n.attrs && n.attrs.role === "alert").length, 0, "abort shows no error");
  h.panel.open();
  await flush();
  assert.deepEqual(h.calls.map(c => c.url), ["/api/about", "/api/about"]);
  assert.equal(byClass(root, "about-name").textContent, "Werkschaft");
});

test("teardown after a completed load drops the cached text so re-expanding refetches", async () => {
  const h = load({"/api/about": okJSON(ABOUT), "/api/about/notices": okText(NOTICES)});
  h.panel.open();
  await flush();
  const root = h.panel.element;
  byAttr(root, "data-about-notices-toggle").dispatch("click");
  await flush();
  const filter = byAttr(root, "data-about-filter");
  filter.value = "uuid";
  filter.dispatch("input");
  h.panel.teardown();
  assert.equal(h.pendingTimers(), 0, "teardown cancels the pending filter");
  assert.equal(filter.value, "");
  assert.equal(byAttr(root, "data-about-notices-text").textContent, "");
  h.panel.open();
  byAttr(root, "data-about-notices-toggle").dispatch("click");
  await flush();
  assert.deepEqual(h.calls.map(c => c.url), ["/api/about", "/api/about/notices", "/api/about/notices"]);
});

test("identity and notices failures show an alert with a working retry", async () => {
  let aboutOK = false, noticesOK = false;
  const h = load({
    "/api/about": async () => aboutOK ? {ok: true, status: 200, json: async () => ABOUT} : {ok: false, status: 500},
    "/api/about/notices": async () => noticesOK ? {ok: true, status: 200, text: async () => NOTICES} : {ok: false, status: 500}
  });
  h.panel.open();
  await flush();
  const root = h.panel.element;
  const info = byAttr(root, "data-about-info");
  const alert = findAll(info, n => n.attrs && n.attrs.role === "alert")[0];
  assert.equal(alert.textContent, "js.settings.about.error");
  aboutOK = true;
  byClass(info, "about-retry").dispatch("click");
  await flush();
  assert.equal(byClass(root, "about-name").textContent, "Werkschaft");

  byAttr(root, "data-about-notices-toggle").dispatch("click");
  await flush();
  const status = byClass(byClass(root, "about-notices"), "about-status");
  assert.equal(status.textContent, "js.settings.about.notices_error");
  assert.equal(status.getAttribute("role"), "alert");
  const retry = byClass(byClass(root, "about-notices"), "about-retry");
  assert.equal(retry.hidden, false);
  noticesOK = true;
  retry.dispatch("click");
  await flush();
  assert.equal(byAttr(root, "data-about-notices-text").textContent, NOTICES);
  assert.equal(retry.hidden, true);
});

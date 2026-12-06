// Settings > Appearance ShaderPack dev folder row: list, add, remove, reload,
// feed refresh only after a successful write, and inline errors.
const test = require("node:test"), assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm"), path = require("node:path");

const PREFIX = "js.settings.appearance.shader_dev.";
const source = fs.readFileSync(path.join(__dirname, "../assets/dashboard-settings-appearance-shader-dev.js"), "utf8");

class Node {
  constructor(tag, cls, text) {
    this.tag = tag; this.className = cls || ""; this.textContent = text === undefined ? "" : String(text);
    this.children = []; this.attrs = {}; this.dataset = {}; this.listeners = {};
    this.hidden = false; this.disabled = false; this.value = ""; this.focused = false;
  }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  focus() { this.focused = true; }
  all() { return this.children.flatMap(c => [c, ...c.all()]); }
  querySelectorAll(tag) { return this.all().filter(n => n.tag === tag); }
  find(cls) { return this.all().find(n => n.className.split(" ").includes(cls)); }
  findAll(cls) { return this.all().filter(n => n.className.split(" ").includes(cls)); }
  click() { if (this.listeners.click) return this.listeners.click({type: "click"}); }
}

function deferred() {
  let resolve; const promise = new Promise(r => { resolve = r; });
  return {promise, resolve};
}

function reply(status, body) {
  return {ok: status >= 200 && status < 300, status, json: async () => body};
}

function harness({initial = reply(200, {folders: []}), feed = true} = {}) {
  const calls = [], queue = [], refreshes = [];
  const fetch = (url, opts) => {
    calls.push({url, method: opts.method, body: opts.body === undefined ? undefined : JSON.parse(opts.body), opts});
    const next = queue.shift();
    if (!next) throw new Error("unexpected fetch " + opts.method + " " + url);
    return Promise.resolve(typeof next === "function" ? next() : next);
  };
  queue.push(initial);
  const win = {};
  if (feed) win.WsShaderPackFeed = {refresh() { refreshes.push(calls.length); return Promise.resolve(); }};
  vm.runInNewContext(source, {window: win, fetch, Promise, Error, JSON, String, Array});
  const ctx = {
    el: (tag, cls, text) => new Node(tag, cls, text),
    button(cls, text, handler) { const b = new Node("button", cls, text); b.type = "button"; if (handler) b.addEventListener("click", handler); return b; },
    tr: k => (k.startsWith(PREFIX) ? k.slice(PREFIX.length) : k) + "|{0}",
    getSnapshot: () => ({entries: []})
  };
  const row = win.WsSettingsAppearanceShaderDev.create(ctx);
  const root = row.element;
  return {
    win, row, root, calls, queue, refreshes,
    find: cls => root.find(cls),
    folders: () => root.findAll("shader-dev-folder").map(li => ({
      path: li.find("shader-dev-path").textContent,
      id: li.find("shader-dev-id")?.textContent,
      error: li.find("shader-dev-folder-error")?.textContent,
      remove: li.find("shader-dev-remove")
    })),
    submit(value) {
      root.find("shader-dev-path-input").value = value;
      let prevented = false;
      root.find("shader-dev-add").listeners.submit({preventDefault() { prevented = true; }});
      return prevented;
    }
  };
}

const settle = async () => { for (let i = 0; i < 10; i++) await new Promise(setImmediate); };

test("searchEntries returns one static Appearance entry pointing at the card", () => {
  const h = harness();
  const entries = h.win.WsSettingsAppearanceShaderDev.searchEntries(k => "T:" + k);
  assert.equal(entries.length, 1);
  assert.deepEqual({...entries[0]}, {kind: "static", key: "", target: "appearance-shader-dev", section: "appearance",
    label: "T:" + PREFIX + "title", description: "T:" + PREFIX + "description", keywords: "T:" + PREFIX + "search_keywords"});
  assert.equal(h.root.dataset.settingsSearchTarget, "appearance-shader-dev");
  assert.equal(h.root.getAttribute("aria-labelledby"), "settings-shader-dev-title");
});

test("the initial GET lists folders with their pack id or load error and never refreshes the feed", async () => {
  const h = harness({initial: reply(200, {folders: [{path: "/w/alpha", id: "alpha"}, {path: "/w/beta", error: "manifest missing"}, {nope: 1}]})});
  assert.equal(h.find("shader-dev-empty").textContent, "loading|{0}");
  await settle();
  assert.deepEqual(h.calls.map(c => [c.method, c.url]), [["GET", "/api/scenery/packs/dev"]]);
  assert.equal(h.calls[0].opts.credentials, "same-origin");
  assert.equal(h.calls[0].opts.cache, "no-store");
  const rows = h.folders();
  assert.deepEqual(rows.map(r => [r.path, r.id, r.error]), [
    ["/w/alpha", "pack_id|alpha", undefined],
    ["/w/beta", undefined, "folder_error|manifest missing"]
  ]);
  assert.equal(rows[0].remove.getAttribute("aria-label"), "remove_label|/w/alpha");
  assert.equal(h.find("shader-dev-empty").hidden, true);
  assert.equal(h.find("shader-dev-failure").hidden, true);
  assert.deepEqual(h.refreshes, []);
});

test("an empty list shows the empty hint", async () => {
  const h = harness();
  await settle();
  assert.equal(h.find("shader-dev-empty").hidden, false);
  assert.equal(h.find("shader-dev-empty").textContent, "empty|{0}");
});

test("add posts the trimmed path, renders the returned list, and refreshes the feed only after the write succeeds", async () => {
  const h = harness();
  await settle();
  const pending = deferred();
  h.queue.push(() => pending.promise);
  assert.equal(h.submit("  /w/gamma  "), true);
  await settle();
  const post = h.calls[1];
  assert.deepEqual([post.method, post.url, post.body], ["POST", "/api/scenery/packs/dev", {path: "/w/gamma"}]);
  assert.equal(post.opts.headers["Content-Type"], "application/json");
  assert.equal(post.opts.credentials, "same-origin");
  assert.equal(h.find("shader-dev-path-input").disabled, true, "controls lock while the write is in flight");
  assert.deepEqual(h.refreshes, [], "no refresh before the daemon answers");
  pending.resolve(reply(200, {folders: [{path: "/w/gamma", id: "gamma"}]}));
  await settle();
  assert.deepEqual(h.folders().map(r => r.path), ["/w/gamma"]);
  assert.equal(h.calls.length, 2, "the POST answer carries the list; no extra GET");
  assert.deepEqual(h.refreshes, [2]);
  assert.equal(h.find("shader-dev-message").textContent, "added|{0}");
  assert.equal(h.find("shader-dev-path-input").value, "");
  assert.equal(h.find("shader-dev-path-input").disabled, false);
});

test("an empty path is refused inline without a request", async () => {
  const h = harness();
  await settle();
  h.submit("   ");
  await settle();
  assert.equal(h.calls.length, 1);
  assert.equal(h.find("shader-dev-failure").hidden, false);
  assert.equal(h.find("shader-dev-failure").textContent, "path_required|{0}");
  assert.equal(h.find("shader-dev-path-input").focused, true);
  assert.deepEqual(h.refreshes, []);
});

test("remove deletes the folder by path and refreshes the feed", async () => {
  const h = harness({initial: reply(200, {folders: [{path: "/w/alpha", id: "alpha"}, {path: "/w/beta", id: "beta"}]})});
  await settle();
  h.queue.push(reply(200, {folders: [{path: "/w/beta", id: "beta"}]}));
  h.folders()[0].remove.click();
  await settle();
  assert.deepEqual([h.calls[1].method, h.calls[1].url, h.calls[1].body], ["DELETE", "/api/scenery/packs/dev", {path: "/w/alpha"}]);
  assert.deepEqual(h.folders().map(r => r.path), ["/w/beta"]);
  assert.equal(h.find("shader-dev-message").textContent, "removed|{0}");
  assert.deepEqual(h.refreshes, [2]);
});

test("reload now posts the reload route, re-reads the list, then refreshes the feed", async () => {
  const h = harness({initial: reply(200, {folders: [{path: "/w/alpha", error: "bad"}]})});
  await settle();
  h.queue.push(reply(200, {ok: true}), reply(200, {folders: [{path: "/w/alpha", id: "alpha"}]}));
  h.find("shader-dev-reload").click();
  await settle();
  assert.deepEqual(h.calls.slice(1).map(c => [c.method, c.url]), [["POST", "/api/scenery/packs/reload"], ["GET", "/api/scenery/packs/dev"]]);
  assert.equal(h.calls[1].body, undefined);
  assert.deepEqual(h.folders().map(r => r.id), ["pack_id|alpha"]);
  assert.equal(h.find("shader-dev-message").textContent, "reloaded|{0}");
  assert.deepEqual(h.refreshes, [3]);
});

test("refused writes render inline and leave the feed alone", async () => {
  const h = harness({initial: reply(200, {folders: [{path: "/w/alpha", id: "alpha"}]})});
  await settle();
  const failure = h.find("shader-dev-failure");

  h.queue.push(reply(403, {error: "cross-origin write refused"}));
  h.submit("/w/new");
  await settle();
  assert.equal(failure.hidden, false);
  assert.equal(failure.getAttribute("role"), "alert");
  assert.equal(failure.textContent, "same_origin|{0}");
  assert.equal(h.find("shader-dev-path-input").value, "/w/new", "the typed path survives a refusal");

  h.queue.push(reply(404, {}));
  h.folders()[0].remove.click();
  await settle();
  assert.equal(failure.textContent, "local_only|{0}");
  assert.deepEqual(h.folders().map(r => r.path), ["/w/alpha"], "the list is untouched by a refused write");

  h.queue.push(reply(500, {error: "folder is not a directory"}));
  h.submit("/w/file.txt");
  await settle();
  assert.equal(failure.textContent, "error|folder is not a directory");

  h.queue.push(() => Promise.reject(new Error("network down")));
  h.find("shader-dev-reload").click();
  await settle();
  assert.equal(failure.textContent, "error|network down");
  assert.equal(h.find("shader-dev-message").textContent, "");
  assert.deepEqual(h.refreshes, []);

  h.queue.push(reply(200, {folders: []}));
  h.folders()[0].remove.click();
  await settle();
  assert.equal(failure.hidden, true, "the next success clears the inline error");
  assert.deepEqual(h.refreshes, [6]);
});

test("a 404 on the first read marks the row unavailable and disables its controls", async () => {
  const h = harness({initial: reply(404, {error: "not found"})});
  await settle();
  assert.equal(h.find("shader-dev-empty").textContent, "unavailable|{0}");
  assert.equal(h.find("shader-dev-path-input").disabled, true);
  assert.equal(h.find("shader-dev-add-button").disabled, true);
  assert.equal(h.find("shader-dev-reload").disabled, true);
  assert.equal(h.find("shader-dev-failure").hidden, true);
});

test("a rejected or missing feed never turns a successful write into an error", async () => {
  const h = harness();
  h.win.WsShaderPackFeed.refresh = () => Promise.reject(new Error("offline"));
  await settle();
  h.queue.push(reply(200, {folders: [{path: "/w/a", id: "a"}]}));
  h.submit("/w/a");
  await settle();
  assert.equal(h.find("shader-dev-failure").hidden, true);
  assert.equal(h.find("shader-dev-message").textContent, "added|{0}");

  const bare = harness({feed: false});
  await settle();
  bare.queue.push(reply(200, {folders: []}));
  bare.find("shader-dev-reload").click();
  bare.queue.push(reply(200, {folders: []}));
  await settle();
  assert.equal(bare.find("shader-dev-message").textContent, "reloaded|{0}");
});
